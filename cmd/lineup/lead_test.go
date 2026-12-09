package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/scheduler"
)

// projectSpy is a Tracker with the Project of each ref in projects. Any
// other ref is no match. A set err fails each read.
type projectSpy struct {
	spyTracker
	refs     *[]string
	projects map[string]scheduler.Project
	err      error
}

func (p projectSpy) Project(_ context.Context, ref string) (scheduler.Project, error) {
	*p.refs = append(*p.refs, p.name+" "+ref)
	if p.err != nil {
		return scheduler.Project{}, p.err
	}
	if pr, ok := p.projects[ref]; ok {
		return pr, nil
	}
	none := map[string]error{scheduler.KindLinear: linear.ErrNoProject, scheduler.KindGitHub: github.ErrNoProject}[p.name]
	return scheduler.Project{}, fmt.Errorf("%w is named %q", none, ref)
}

func (p projectSpy) ProjectsOn() bool { return true }

func (p projectSpy) CreateProject(_ context.Context, np scheduler.NewProject) (scheduler.Project, error) {
	*p.refs = append(*p.refs, p.name+" create "+np.Name)
	return scheduler.Project{ID: "new", Name: np.Name}, nil
}

func (p projectSpy) CompleteProject(_ context.Context, pr scheduler.Project) error {
	*p.refs = append(*p.refs, p.name+" complete "+pr.ID)
	return nil
}

const (
	linearBilling = "https://linear.app/acme/project/billing-3f2a1b9c8d7e"
	githubDocs    = "https://github.com/users/octo/projects/1"
)

// projectMux has Billing and Payments in Linear, and Docs and Payments on
// GitHub. linearErr and githubErr fail each read of that Tracker.
func projectMux(refs *[]string, linearErr, githubErr error) trackerMux {
	var calls []string
	return trackerMux{kinds: map[string]issueTracker{
		scheduler.KindLinear: projectSpy{spyTracker{name: "linear", calls: &calls}, refs, map[string]scheduler.Project{
			"Billing":     {ID: "p-billing", Name: "Billing", URL: linearBilling},
			linearBilling: {ID: "p-billing", Name: "Billing", URL: linearBilling},
			"Payments":    {ID: "p-payments", Name: "Payments", URL: "https://linear.app/acme/project/payments-1a2b3c4d5e6f"},
		}, linearErr},
		scheduler.KindGitHub: projectSpy{spyTracker{name: "github", calls: &calls}, refs, map[string]scheduler.Project{
			"Docs":     {ID: "PVT_docs", Name: "Docs", URL: githubDocs},
			githubDocs: {ID: "PVT_docs", Name: "Docs", URL: githubDocs},
			"PVT_docs": {ID: "PVT_docs", Name: "Docs", URL: githubDocs},
			"Payments": {ID: "PVT_payments", Name: "Payments", URL: "https://github.com/users/octo/projects/2"},
		}, githubErr},
		scheduler.KindLocal: spyTracker{name: "local", calls: &calls},
	}}
}

// A Project URL or a GitHub node ID names its Tracker, so only that Tracker
// reads it. A name goes to each Tracker with Projects, and the one match
// wins (PROD-PROJ-019, ARCH-TRACK-007).
func TestTheMuxRoutesAProjectRefToItsTracker(t *testing.T) {
	for _, c := range []struct {
		kind, ref, wantKind, wantID string
		wantRefs                    []string
	}{
		{"", githubDocs, scheduler.KindGitHub, "PVT_docs", []string{"github " + githubDocs}},
		{"", "PVT_docs", scheduler.KindGitHub, "PVT_docs", []string{"github PVT_docs"}},
		{"", linearBilling, scheduler.KindLinear, "p-billing", []string{"linear " + linearBilling}},
		{"", "Billing", scheduler.KindLinear, "p-billing", []string{"linear Billing", "github Billing"}},
		{"", "Docs", scheduler.KindGitHub, "PVT_docs", []string{"linear Docs", "github Docs"}},
		{scheduler.KindGitHub, "Payments", scheduler.KindGitHub, "PVT_payments", []string{"github Payments"}},
		{scheduler.KindLinear, "Payments", scheduler.KindLinear, "p-payments", []string{"linear Payments"}},
	} {
		var refs []string
		p, err := projectMux(&refs, nil, nil).Project(context.Background(), c.kind, c.ref)
		if err != nil || p.Kind != c.wantKind || p.ID != c.wantID || !slices.Equal(refs, c.wantRefs) {
			t.Errorf("Project(%q, %q) = %+v, %v, reads %q; want %s %s, reads %q", c.kind, c.ref, p, err, refs, c.wantKind, c.wantID, c.wantRefs)
		}
	}
}

// A name that more than one Tracker holds reads nothing and lists the URLs.
// A name that no Tracker holds gives the error of each (PROD-PROJ-019).
func TestTheMuxRefusesANameInTwoTrackersOrInNone(t *testing.T) {
	var refs []string
	mux := projectMux(&refs, nil, nil)
	_, err := mux.Project(context.Background(), "", "Payments")
	if err == nil || !strings.Contains(err.Error(), "https://linear.app/acme/project/payments-1a2b3c4d5e6f, https://github.com/users/octo/projects/2") {
		t.Errorf("a name in both Trackers: err = %v", err)
	}
	_, err = mux.Project(context.Background(), "", "Nothing")
	if !errors.Is(err, linear.ErrNoProject) || !errors.Is(err, github.ErrNoProject) {
		t.Errorf("a name in no Tracker: err = %v, want the no match of each", err)
	}
}

// A read that no Tracker matches is scheduler.ErrNoProject, and its text is
// the no match of each Tracker. A failed read, and a mux with no Tracker
// of Projects, keep that apart (ARCH-TRACK-007).
func TestTheMuxNamesAReadWithNoMatch(t *testing.T) {
	var refs []string
	_, err := projectMux(&refs, nil, nil).Project(context.Background(), "", "Nothing")
	if want := "no Linear Project is named \"Nothing\"\nno GitHub Project is named \"Nothing\""; !errors.Is(err, scheduler.ErrNoProject) || err.Error() != want {
		t.Errorf("a name in no Tracker: err = %q, want %q and ErrNoProject", err, want)
	}
	_, err = projectMux(&refs, nil, nil).Project(context.Background(), scheduler.KindGitHub, "Nothing")
	if !errors.Is(err, scheduler.ErrNoProject) || !errors.Is(err, github.ErrNoProject) {
		t.Errorf("a GitHub read of no Project: err = %v, want ErrNoProject", err)
	}
	_, err = projectMux(&refs, errors.New("linear: 503"), nil).Project(context.Background(), "", "Nothing")
	if err == nil || errors.Is(err, scheduler.ErrNoProject) {
		t.Errorf("a failed read: err = %v, want no ErrNoProject", err)
	}
	var calls []string
	local := trackerMux{kinds: map[string]issueTracker{scheduler.KindLocal: spyTracker{name: "local", calls: &calls}}}
	if p, err := local.Project(context.Background(), "", "Nothing"); !errors.Is(err, scheduler.ErrNoProject) || p.ID != "" {
		t.Errorf("no Tracker of Projects: %+v, %v, want ErrNoProject", p, err)
	}
}

// The mux creates a Project in the Tracker of the Kind, and lists the
// Trackers whose Projects are on (PROD-PROJ-023, PROD-PROJ-024).
func TestTheMuxCreatesAProjectInTheTrackerOfTheKind(t *testing.T) {
	var refs []string
	mux := projectMux(&refs, nil, nil)
	p, err := mux.CreateProject(context.Background(), scheduler.KindGitHub, scheduler.NewProject{Name: "Search", Repo: "octo/site"})
	if err != nil || p.Kind != scheduler.KindGitHub || !slices.Equal(refs, []string{"github create Search"}) {
		t.Errorf("create = %+v, %v, calls %q", p, err, refs)
	}
	if _, err := mux.CreateProject(context.Background(), scheduler.KindLocal, scheduler.NewProject{Name: "Search"}); err == nil || !strings.Contains(err.Error(), "has no Projects") {
		t.Errorf("a local create: err = %v", err)
	}
	if on := mux.ProjectsOn(context.Background()); !slices.Equal(on, []string{scheduler.KindLinear, scheduler.KindGitHub}) {
		t.Errorf("ProjectsOn = %q, want linear and github", on)
	}
}

// A Tracker whose Projects are off is no match, so the match of the other
// Tracker wins, and its error shows when nothing matches. Any other error
// fails the read, as the Tracker could hold the name too (ARCH-TRACK-007).
func TestTheMuxSkipsATrackerWhoseProjectsAreOff(t *testing.T) {
	var refs []string
	off := offError{errors.New("gh lacks the project scope, which GitHub Projects need: run `gh auth refresh -s project`")}
	mux := projectMux(&refs, nil, off)
	if p, err := mux.Project(context.Background(), "", "Billing"); err != nil || p.Kind != scheduler.KindLinear {
		t.Errorf("Billing with GitHub off = %+v, %v", p, err)
	}
	if _, err := mux.Project(context.Background(), "", "Nothing"); err == nil || !strings.Contains(err.Error(), "gh auth refresh -s project") ||
		!errors.Is(err, linear.ErrNoProject) {
		t.Errorf("no match with GitHub off: err = %v", err)
	}
	if _, err := mux.Project(context.Background(), "", githubDocs); err == nil || !strings.Contains(err.Error(), "gh auth refresh -s project") {
		t.Errorf("a GitHub URL with GitHub off: err = %v", err)
	}
	mux = projectMux(&refs, errors.New("linear: 503"), nil)
	if _, err := mux.Project(context.Background(), "", "Docs"); err == nil || !strings.Contains(err.Error(), "linear: 503") {
		t.Errorf("Docs with a Linear failure: err = %v, want the failure", err)
	}
}

// The close in Project done completes the Project in its own Tracker. The
// Local Tracker has no Project (PROD-PROJ-001, PROD-PROJ-014).
func TestTheMuxCompletesAProjectInItsTracker(t *testing.T) {
	var refs []string
	mux := projectMux(&refs, nil, nil)
	for _, p := range []scheduler.Project{{Kind: scheduler.KindLinear, ID: "p-billing"}, {Kind: scheduler.KindGitHub, ID: "PVT_docs"}} {
		if err := mux.CompleteProject(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"linear complete p-billing", "github complete PVT_docs"}; !slices.Equal(refs, want) {
		t.Errorf("completes %q, want %q", refs, want)
	}
	if err := mux.CompleteProject(context.Background(), scheduler.Project{Kind: scheduler.KindLocal, ID: "x"}); err == nil || !strings.Contains(err.Error(), "has no Projects") {
		t.Errorf("a local Project: err = %v", err)
	}
	if _, err := mux.Project(context.Background(), scheduler.KindLocal, "Billing"); err == nil || !strings.Contains(err.Error(), "has no Projects") {
		t.Errorf("a local Project read: err = %v", err)
	}
}

// fakeProjectGH is gh with the given scopes and the GitHub Project Docs. It
// logs the arguments of each call, one line for each.
func fakeProjectGH(t *testing.T, scopes string) (*github.Client, string) {
	t.Helper()
	dir := t.TempDir()
	bin, log, reply := filepath.Join(dir, "gh"), filepath.Join(dir, "calls"), filepath.Join(dir, "project.json")
	project := `{"data":{"owner":{"project":{"id":"PVT_docs","title":"Docs","url":"https://github.com/users/octo/projects/1","readme":"## Goal\nDocs.",
"repositories":{"nodes":[{"nameWithOwner":"octo/site"}]},"items":{"pageInfo":{"hasNextPage":false},"nodes":[
{"content":{"__typename":"Issue","number":1,"state":"OPEN","stateReason":null,"repository":{"nameWithOwner":"octo/api"},"blockedBy":{"nodes":[
  {"number":2,"state":"CLOSED","stateReason":"COMPLETED","repository":{"nameWithOwner":"octo/api"}},
  {"number":3,"state":"CLOSED","stateReason":"NOT_PLANNED","repository":{"nameWithOwner":"octo/api"}},
  {"number":4,"state":"CLOSED","stateReason":"DUPLICATE","repository":{"nameWithOwner":"octo/api"}}]}}}]}}}}}`
	script := "#!/bin/sh\n(IFS='|'; printf '%s|' \"$@\") | tr '\\n' ' ' >> " + log + "\necho >> " + log + "\ncase \"$*\" in\n" +
		"'api -i user') printf 'HTTP/2.0 200 OK\\r\\nX-Oauth-Scopes: " + scopes + "\\r\\n\\r\\n{}\\n' ;;\n" +
		"'api graphql'*) cat " + reply + " ;;\n" +
		"*) echo \"unexpected: $*\" >&2; exit 1 ;;\nesac\n"
	if err := os.WriteFile(reply, []byte(project), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &github.Client{Bin: bin}, log
}

// lineup reads a GitHub Project only when GitHub is a Tracker and gh holds
// the project scope. Its readme is the Brief, and an Issue closed as not
// planned or as a duplicate ended with no merge (PROD-PROJ-003,
// PROD-PROJ-004, PROD-PROJ-007, PROD-TRACK-003).
func TestTheGitHubTrackerReadsAProjectOnlyWithTheProjectScope(t *testing.T) {
	ctx := context.Background()
	var off offError
	gh, log := fakeProjectGH(t, "project, repo")
	dir := t.TempDir()
	_, err := githubTracker{c: gh, stateDir: dir}.Project(ctx, githubDocs)
	if !errors.As(err, &off) || !strings.Contains(err.Error(), "lineup login github") {
		t.Fatalf("GitHub not a Tracker: err = %v", err)
	}
	if calls, _ := os.ReadFile(log); len(calls) != 0 {
		t.Errorf("a read while GitHub is not a Tracker ran gh: %q", calls)
	}
	if err := github.SaveTracker(dir, "octo"); err != nil {
		t.Fatal(err)
	}
	noScope, noScopeLog := fakeProjectGH(t, "read:project, repo")
	_, err = githubTracker{c: noScope, stateDir: dir}.Project(ctx, githubDocs)
	if !errors.As(err, &off) || !strings.Contains(err.Error(), "gh auth refresh -s project") {
		t.Fatalf("no project scope: err = %v", err)
	}
	if calls, _ := os.ReadFile(noScopeLog); string(calls) != "api|-i|user|\n" {
		t.Errorf("a read with no project scope ran %q", calls)
	}

	p, err := githubTracker{c: gh, stateDir: dir}.Project(ctx, githubDocs)
	if err != nil {
		t.Fatal(err)
	}
	want := scheduler.Project{Kind: scheduler.KindGitHub, ID: "PVT_docs", Name: "Docs", URL: githubDocs, Brief: "## Goal\nDocs.",
		Repos: []string{"octo/api", "octo/site"},
		Issues: []scheduler.ProjectIssue{{Identifier: "octo/api#1", State: scheduler.IssueOpen, BlockedBy: []scheduler.Dependency{
			{Identifier: "octo/api#2", State: scheduler.IssueCompleted},
			{Identifier: "octo/api#3", State: scheduler.IssueCanceled},
			{Identifier: "octo/api#4", State: scheduler.IssueCanceled},
		}}}}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("Project =\n%+v\nwant\n%+v", p, want)
	}

	// PROD-PROJ-014: the close in Project done closes the GitHub Project.
	if err := (githubTracker{c: gh, stateDir: dir}).CompleteProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	if last := lines[len(lines)-1]; !strings.Contains(last, "updateProjectV2") || !strings.HasSuffix(last, "|id=PVT_docs|") {
		t.Errorf("the close ran %q", last)
	}
}

// GitHub's Projects are on once GitHub is a Tracker, also while gh lacks
// the project scope. Then the create names the scope, and it creates
// nothing (PROD-PROJ-004, PROD-PROJ-024).
func TestTheGitHubTrackerCreatesAProjectOnlyWithTheProjectScope(t *testing.T) {
	ctx := context.Background()
	np := scheduler.NewProject{Name: "Search", Repo: "octo/site"}
	gh, log := fakeProjectGH(t, "read:project, repo")
	dir := t.TempDir()
	tr := githubTracker{c: gh, stateDir: dir}
	var off offError
	if _, err := tr.CreateProject(ctx, np); !errors.As(err, &off) || !strings.Contains(err.Error(), "lineup login github") {
		t.Fatalf("GitHub not a Tracker: err = %v", err)
	}
	if tr.ProjectsOn() {
		t.Error("GitHub's Projects are on before GitHub is a Tracker")
	}
	if err := github.SaveTracker(dir, "octo"); err != nil {
		t.Fatal(err)
	}
	if !tr.ProjectsOn() {
		t.Error("GitHub's Projects are off while GitHub is a Tracker")
	}
	if _, err := tr.CreateProject(ctx, np); err == nil || !strings.Contains(err.Error(), "project scope") || !strings.Contains(err.Error(), "gh auth refresh -s project") {
		t.Fatalf("no project scope: err = %v", err)
	}
	if calls, _ := os.ReadFile(log); string(calls) != "api|-i|user|\n" {
		t.Errorf("a create with no project scope ran %q", calls)
	}
}

// A run reads a duplicate as an Issue that ended with no merge (PROD-PROJ-007).
func TestALinearStateMapsToTheStateOfARun(t *testing.T) {
	for typ, want := range map[string]scheduler.IssueState{
		"triage": scheduler.IssueOpen, "backlog": scheduler.IssueOpen, "unstarted": scheduler.IssueOpen, "started": scheduler.IssueOpen,
		"completed": scheduler.IssueCompleted, "canceled": scheduler.IssueCanceled, "duplicate": scheduler.IssueCanceled,
	} {
		if got := issueState(typ); got != want {
			t.Errorf("%s: %s, want %s", typ, got, want)
		}
	}
}

// The Repos of a Project are the checkouts of its teams' Repos, each once, by
// Repo key, and a team key matches in any case (PROD-PROJ-017).
func TestTheReposOfAProjectComeFromItsTeams(t *testing.T) {
	s := newSharedTeam(t)
	if got := s.p.ReposForTeams([]string{"eng", "PD"}); !slices.Equal(got, []string{s.backend, s.data}) {
		t.Fatalf("ReposForTeams(eng, PD) = %v, want backend, data", got)
	}
	if got := s.p.ReposForTeams([]string{"OPS"}); len(got) != 0 {
		t.Fatalf("a team on no Repo gave %v", got)
	}
}

// A Lead starts with the model of Shaping and the skill grilling. Its prompt
// names each Repo by key, its own first, and its command adds each other Repo
// (ARCH-HARNESS-010, PROD-PROJ-002, PROD-PROJ-017).
func TestALeadGetsTheShapingSettingsAndItsRepos(t *testing.T) {
	claudeOnPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	data := gitCheckout(t, filepath.Join(home, "code", "acme", "data"), "git@github.com:acme/data.git")
	web := gitCheckout(t, filepath.Join(home, "code", "acme", "web"), "git@github.com:acme/web.git")
	p := harnessPort{cfg: loadConfig(t, "roots = [\"~/code\"]\n[defaults.stage.shaping]\nmodel = \"s\"\n")}
	spec := scheduler.WorkerSpec{Task: "LEAD-1", Kind: lifecycle.KindLead, Stage: lifecycle.Shaping, Repo: data, Repos: []string{web},
		Name: "◆ LEAD-1 Billing", Conversation: "0b6f8f0e-3c1a-4b8e-9d2f-5a7c1e4b9d20",
		Project: &scheduler.Project{Kind: scheduler.KindLinear, Workspace: "acme", ID: "p-1", Name: "Billing",
			URL: "https://linear.app/acme/project/billing-3f2a1b9c8d7e", TeamKeys: []string{"ENG"}}}
	prompt, err := p.Prompt(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/grilling ", "Slug ID: 3f2a1b9c8d7e\n", "Workspace: acme\n", "- acme/data: " + data + "\n- acme/web: " + web + "\n"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	argv, _, err := p.Command(context.Background(), spec, prompt)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(argv, "--model"); i < 0 || argv[i+1] != "s" {
		t.Errorf("argv = %q, want the model of Shaping", argv)
	}
	var dirs []string
	for _, a := range argv {
		if d, ok := strings.CutPrefix(a, "--add-dir="); ok {
			dirs = append(dirs, d)
		}
	}
	if !slices.Equal(dirs, []string{web}) {
		t.Errorf("added dirs %q, want only %s", dirs, web)
	}
}

// The Lead of a GitHub Project gets the owner and the number of the Project
// from its URL, and the gh tools in place of the linear ones
// (PROD-PROJ-001, PROD-PROJ-013).
func TestAGitHubLeadGetsItsProjectAndTheGitHubTools(t *testing.T) {
	claudeOnPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	data := gitCheckout(t, filepath.Join(home, "code", "acme", "data"), "git@github.com:acme/data.git")
	p := harnessPort{cfg: loadConfig(t, "roots = [\"~/code\"]\n")}
	spec := scheduler.WorkerSpec{Task: "LEAD-1", Kind: lifecycle.KindLead, Stage: lifecycle.Shaping, Repo: data,
		Name: "◆ LEAD-1 Billing", Conversation: "0b6f8f0e-3c1a-4b8e-9d2f-5a7c1e4b9d20",
		Project: &scheduler.Project{Kind: scheduler.KindGitHub, ID: "PVT_kwHOAbpLvs4BVl8T", Name: "Billing",
			URL: "https://github.com/orgs/acme/projects/3"}}
	prompt, err := p.Prompt(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if want := "GitHub Project: Billing\nURL: https://github.com/orgs/acme/projects/3\nProject ID: PVT_kwHOAbpLvs4BVl8T\nNumber: 3\nOwner: acme\n"; !strings.Contains(prompt, want) {
		t.Errorf("prompt lacks %q:\n%s", want, prompt)
	}
	argv, _, err := p.Command(context.Background(), spec, prompt)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, "Bash(gh issue create:*)") || strings.Contains(joined, "Bash(linear:*)") {
		t.Errorf("argv = %q, want the gh tools and no linear", argv)
	}
}

// --over-threshold is the user's yes to a shape past the projects threshold,
// before or after the Project (PROD-LIFE-003).
func TestShapeOverThresholdSendsTheYes(t *testing.T) {
	want := scheduler.Request{Op: "shape", Text: "Payments", OverThreshold: true}
	for _, args := range [][]string{{"--over-threshold", "Payments"}, {"Payments", "--over-threshold"}} {
		sched, got := fakeScheduler(t, map[string]scheduler.Response{
			"shape": dataReply(t, scheduler.TaskView{ID: "LEAD-2", Repo: "web", Title: "Payments"}),
		})
		if err := cmdShape(sched, args, io.Discard); err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		if reqs := got(); len(reqs) != 1 || !reflect.DeepEqual(reqs[0], want) {
			t.Errorf("%q: requests %+v, want %+v", args, reqs, want)
		}
	}
}

func TestShapeTakesTheProjectAndTheRepoInAnyOrder(t *testing.T) {
	want := scheduler.Request{Op: "shape", Text: "Billing", Repo: "web"}
	for _, args := range [][]string{{"Billing", "--repo", "web"}, {"--repo", "web", "Billing"}} {
		sched, got := fakeScheduler(t, map[string]scheduler.Response{
			"shape": dataReply(t, scheduler.TaskView{ID: "LEAD-1", Repo: "web", Title: "Billing"}),
		})
		var out bytes.Buffer
		if err := cmdShape(sched, args, &out); err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		if reqs := got(); len(reqs) != 1 || !reflect.DeepEqual(reqs[0], want) {
			t.Errorf("%q: requests %+v, want %+v", args, reqs, want)
		}
		if want := "LEAD-1 started in web: Billing\n"; out.String() != want {
			t.Errorf("%q: out %q, want %q", args, out.String(), want)
		}
	}
	sched, got := fakeScheduler(t, nil)
	for _, args := range [][]string{{}, {"Billing", "Payments"}, {"Billing", "--bogus"}, {"--over-threshold"},
		{"--tracker", "linear", "Billing"}, {"Billing", "--team", "ENG"}} {
		if err := cmdShape(sched, args, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("lineup shape %q: %v, want the usage", args, err)
		}
	}
	if n := len(got()); n != 0 {
		t.Fatalf("a usage error sent %d requests", n)
	}
}

// --new sends the name, the Repo, the Tracker, and the team, and the output
// names the new Project before the Lead (PROD-PROJ-023).
func TestShapeNewSendsTheNewProjectAndPrintsIt(t *testing.T) {
	want := scheduler.Request{Op: "shape", Text: "Search", Repo: "data", New: true, Kind: "github", Team: "ENG"}
	res := scheduler.ShapeResult{TaskView: scheduler.TaskView{ID: "LEAD-3", Repo: "data", Title: "Search"},
		Created: &scheduler.Project{Kind: scheduler.KindGitHub, Name: "Search", URL: "https://github.com/users/octo/projects/9"}}
	sched, got := fakeScheduler(t, map[string]scheduler.Response{"shape": dataReply(t, res)})
	var out bytes.Buffer
	if err := cmdShape(sched, []string{"--new", "--tracker", "github", "--team", "ENG", "Search", "--repo", "data"}, &out); err != nil {
		t.Fatal(err)
	}
	if reqs := got(); len(reqs) != 1 || !reflect.DeepEqual(reqs[0], want) {
		t.Errorf("requests %+v, want %+v", reqs, want)
	}
	if want := "Created the GitHub Project Search: https://github.com/users/octo/projects/9\nLEAD-3 started in data: Search\n"; out.String() != want {
		t.Errorf("out %q, want %q", out.String(), want)
	}
}

// PROD-PROJ-007, PROD-PROJ-008: lineup run starts the run of a Project, and
// --stop stops it. The flag can come before or after the Project.
func TestRunStartsAndStopsTheRunOfAProject(t *testing.T) {
	for _, c := range []struct {
		args []string
		want scheduler.Request
		out  string
	}{
		{[]string{"Billing"}, scheduler.Request{Op: "run", Text: "Billing"}, "Running Billing (LEAD-1).\n"},
		{[]string{"--stop", "Billing"}, scheduler.Request{Op: "run-stop", Text: "Billing"}, "Stopped Billing (LEAD-1).\n"},
		{[]string{"LEAD-1", "--stop"}, scheduler.Request{Op: "run-stop", Text: "LEAD-1"}, "Stopped Billing (LEAD-1).\n"},
	} {
		reply := dataReply(t, scheduler.TaskView{ID: "LEAD-1", Title: "Billing"})
		sched, got := fakeScheduler(t, map[string]scheduler.Response{"run": reply, "run-stop": reply})
		var out bytes.Buffer
		if err := cmdRun(sched, c.args, &out); err != nil {
			t.Fatalf("%q: %v", c.args, err)
		}
		if reqs := got(); len(reqs) != 1 || !reflect.DeepEqual(reqs[0], c.want) {
			t.Errorf("%q: requests %+v, want %+v", c.args, reqs, c.want)
		}
		if out.String() != c.out {
			t.Errorf("%q: out %q, want %q", c.args, out.String(), c.out)
		}
	}
	sched, got := fakeScheduler(t, nil)
	for _, args := range [][]string{{}, {"Billing", "Payments"}, {"Billing", "--over-threshold"}, {"--stop"}} {
		if err := cmdRun(sched, args, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("lineup run %q: %v, want the usage", args, err)
		}
	}
	if n := len(got()); n != 0 {
		t.Fatalf("a usage error sent %d requests", n)
	}
}
