package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/brief"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

func (h *harness) shape(project, repo string) TaskView {
	h.t.Helper()
	return h.do(Request{Op: "shape", Text: project, Repo: repo}).(ShapeResult).TaskView
}

// shaping shapes Billing and returns the Lead's tab once its Worker is live.
func (h *harness) shaping() tab {
	h.t.Helper()
	h.shape("Billing", "")
	w := h.waitTab("claude shaping")
	eventually(h.t, "a live Lead", func() bool { return h.task("LEAD-1").Live })
	return w
}

// writeProject leaves the Brief and the Issues in the fake Linear Project.
// Each Issue is open, with no blocker.
func (h *harness) writeProject(md string, issues ...string) {
	var ps []ProjectIssue
	for _, id := range issues {
		ps = append(ps, ProjectIssue{Identifier: id, State: IssueOpen})
	}
	h.tr.mu.Lock()
	defer h.tr.mu.Unlock()
	h.tr.brief, h.tr.issues = md, ps
}

// fullBrief has each heading of the Brief in order (PROD-PROJ-003).
func fullBrief() string {
	var b strings.Builder
	for _, h := range brief.Headings {
		b.WriteString("## " + h + "\ntext\n")
	}
	return b.String()
}

// The Lead runs in the main checkout of the first Repo of the Project's
// teams, in the Project's session, and it reads the other Repos
// (PROD-PROJ-002, PROD-PROJ-015, PROD-PROJ-016, PROD-PROJ-017).
func TestShapeStartsALeadInShapingInTheSessionOfTheProject(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	v := h.shape("Billing", "")
	if v.ID != "LEAD-1" || v.Kind != lifecycle.KindLead || v.Stage != "Shaping" || v.Group != "Working" || v.Title != "Billing" || v.Repo != "data" {
		t.Fatalf("shaped = %+v", v)
	}
	w := h.waitTab("claude shaping")
	if w.cwd != "/repos/acme/data" || w.label != "◆ LEAD-1 Billing" || w.SessionID != "session:◆ Billing" {
		t.Fatalf("Lead tab = %+v", w)
	}
	spec := h.lastSpec()
	if spec.Kind != lifecycle.KindLead || spec.Project == nil || spec.Project.ID != "p-billing" || spec.Project.Workspace != "acme" ||
		!slices.Equal(spec.Repos, []string{"/repos/acme/web"}) || spec.Worktree != "" {
		t.Fatalf("Lead spec = %+v, project %+v", spec, spec.Project)
	}
	h.hn.mu.Lock()
	trusted := slices.Clone(h.hn.trusted)
	h.hn.mu.Unlock()
	if !slices.Equal(trusted, []string{"/repos/acme/data"}) {
		t.Errorf("trusted %v, want only the main checkout", trusted)
	}
	if h.polls() != 0 {
		t.Errorf("a Lead polled GitHub %d times", h.polls())
	}
}

func TestShapeWithARepoRunsTheLeadThere(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.shape("Billing", "web")
	h.waitTab("claude shaping")
	if spec := h.lastSpec(); spec.Repo != "/repos/acme/web" || !slices.Equal(spec.Repos, []string{"/repos/acme/data"}) {
		t.Fatalf("Lead spec = %+v, want web first and data once", spec)
	}
}

func TestShapeOfAProjectWithNoRepoNamesTheRepoFlag(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.tr.teams = []string{"OPS"}
	if _, err := h.s.Handle(context.Background(), Request{Op: "shape", Text: "Billing"}); err == nil || !strings.Contains(err.Error(), "--repo") {
		t.Fatalf("err = %v, want one that names --repo", err)
	}
	if b := h.do(Request{Op: "ls"}).(BoardView); len(b.Tasks) != 0 {
		t.Fatalf("a refused shape added %+v", b.Tasks)
	}
	if v := h.shape("Billing", "notes"); v.ID != "LEAD-1" {
		t.Fatalf("shape --repo notes = %+v", v)
	}
	if spec := h.waitSpecs(1); spec.Repo != "/repos/acme/notes" || len(spec.Repos) != 0 {
		t.Fatalf("Lead spec = %+v", spec)
	}
}

// The Repos of a GitHub Project are the checkouts of its repositories, by
// key. A repository with no checkout below the roots is left out, and a
// Project with no checkout names --repo (PROD-PROJ-017).
func TestShapeOfAGitHubProjectTakesTheReposOfItsRepositories(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.tr.repos = []string{"acme/data", "acme/gone"}
	if v := h.shape("Billing", ""); v.ID != "LEAD-1" || v.Repo != "data" {
		t.Fatalf("shaped = %+v", v)
	}
	h.waitTab("claude shaping")
	if spec := h.lastSpec(); spec.Repo != "/repos/acme/data" || len(spec.Repos) != 0 || spec.Project == nil || spec.Project.Kind != KindGitHub {
		t.Fatalf("Lead spec = %+v, project %+v", spec, spec.Project)
	}

	h = newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.tr.repos = []string{"acme/data"}
	h.shape("Billing", "web")
	h.waitTab("claude shaping")
	if spec := h.lastSpec(); spec.Repo != "/repos/acme/web" || !slices.Equal(spec.Repos, []string{"/repos/acme/data"}) {
		t.Fatalf("Lead spec = %+v, want web first and data once", spec)
	}

	h = newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.tr.repos = []string{"acme/gone"}
	_, err := h.s.Handle(context.Background(), Request{Op: "shape", Text: "Billing"})
	if err == nil || !strings.Contains(err.Error(), "acme/gone") || !strings.Contains(err.Error(), "--repo") {
		t.Fatalf("err = %v, want one that names the repository and --repo", err)
	}
}

// One Lead serves one Project, so a second shape names it. A closed Lead
// frees the Project, and the next Lead takes the next ID (PROD-PROJ-002).
func TestASecondShapeOfTheProjectNamesItsLead(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.shape("Billing", "")
	h.waitTabRecorded("claude shaping", "LEAD-1")
	_, err := h.s.Handle(context.Background(), Request{Op: "shape", Text: "https://linear.app/acme/project/billing-3f2a1b9c8d7e"})
	if want := "Billing already has its Lead LEAD-1: lineup open LEAD-1"; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	h.do(Request{Op: "close", Task: "LEAD-1"})
	if v := h.task("LEAD-1"); v.Stage != "Done" || v.Tab {
		t.Fatalf("closed Lead = %+v", v)
	}
	if got := h.worktreesRemoved(); len(got) != 0 {
		t.Fatalf("closing a Lead removed %v", got)
	}
	if v := h.shape("Billing", ""); v.ID != "LEAD-2" {
		t.Fatalf("the next Lead = %+v, want LEAD-2", v)
	}
}

// Shaping ends when the Project holds the Brief and one or more Issues.
// Else the Lead stops (PROD-PROJ-018).
func TestShapingEndsWhenTheBriefAndTheSplitAreInTheTracker(t *testing.T) {
	for _, c := range []struct {
		name   string
		md     string
		issues []string
		stage  lifecycle.Stage
		flag   string
	}{
		{"the Brief and an Issue", fullBrief(), []string{"ENG-1"}, lifecycle.SplitReady, ""},
		{"no Issue", fullBrief(), nil, lifecycle.Shaping, "stopped"},
		{"a heading missing", strings.Replace(fullBrief(), "## Checks", "## Tests", 1), []string{"ENG-1"}, lifecycle.Shaping, "stopped"},
		{"no Brief", "", []string{"ENG-1"}, lifecycle.Shaping, "stopped"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
			w := h.shaping()
			h.writeProject(c.md, c.issues...)
			h.status(w.BlockID, "done")
			eventually(t, "the Lead read its Project", func() bool {
				v := h.task("LEAD-1")
				return v.Stage == c.stage.String() && v.Flag == c.flag && (c.flag != "" || c.stage != lifecycle.Shaping)
			})
			h.tr.mu.Lock()
			refs := slices.Clone(h.tr.projectRefs)
			h.tr.mu.Unlock()
			if !slices.Equal(refs, []string{"Billing", "p-billing"}) {
				t.Errorf("Project reads %v, want the ref and then the ID", refs)
			}
		})
	}
}

func TestALeadThatCannotReadItsProjectStaysAsItIs(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	w := h.shaping()
	h.tr.mu.Lock()
	h.tr.projectErr = errors.New("linear: 503")
	h.tr.mu.Unlock()
	h.status(w.BlockID, "done")
	h.still("LEAD-1", lifecycle.Shaping)
	if v := h.task("LEAD-1"); v.Flag != "" {
		t.Fatalf("Lead = %+v, want no flag", v)
	}
}

// A question keeps its flag when the Lead stops with no Brief.
func TestALeadsQuestionWaitsForTheUser(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	w := h.shaping()
	if err := h.ask("LEAD-1", "Bill monthly or yearly?"); err != nil {
		t.Fatal(err)
	}
	h.status(w.BlockID, "done")
	h.still("LEAD-1", lifecycle.Shaping)
	if v := h.task("LEAD-1"); v.Flag != "question" || v.Group != "Needs you" {
		t.Fatalf("Lead = %+v, want its question", v)
	}
}

// The build threshold does not count a Lead (PROD-LIFE-003).
func TestALeadNeverCountsTowardTheBuildThreshold(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.do(Request{Op: "threshold", Key: "build", Value: "1"})
	h.shape("Billing", "")
	if v := h.do(Request{Op: "add", Issue: "ENG-1"}).(TaskView); v.Stage != "Working" {
		t.Fatalf("a build Task beside a Lead = %+v", v)
	}
	if b := h.do(Request{Op: "ls"}).(BoardView); b.Threshold(lifecycle.ThresholdBuild).Count != 1 {
		t.Fatalf("build = %+v, want only the build Task", b.Threshold(lifecycle.ThresholdBuild))
	}
}

// A shape at the projects threshold asks first and leaves nothing: no Task
// and no event. The shape with the yes starts the Lead, and lineup threshold
// shows the count. A second shape of a Project with a Lead names its Lead,
// whatever the threshold (PROD-LIFE-003, PROD-PROJ-002).
func TestAShapeAtTheProjectsThresholdAsksAndLeavesNothing(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.do(Request{Op: "threshold", Key: "projects", Value: "1"})
	h.shape("Billing", "")
	_, err := h.s.Handle(context.Background(), Request{Op: "shape", Text: "Payments"})
	var over *lifecycle.OverThresholdError
	if !errors.As(err, &over) || err.Error() != "over threshold: projects 1/1" {
		t.Fatalf("shape at the threshold: err = %v, want over threshold: projects 1/1", err)
	}
	if ids := boardIDs(h.do(Request{Op: "ls"}).(BoardView)); !slices.Equal(ids, []string{"LEAD-1"}) {
		t.Fatalf("board = %v, want only LEAD-1", ids)
	}
	if events, err := h.st.Events("LEAD-2"); err != nil || len(events) != 0 {
		t.Fatalf("events of the refused shape = %v, %v, want none", events, err)
	}
	for _, yes := range []bool{false, true} {
		_, err := h.s.Handle(context.Background(), Request{Op: "shape", Text: "Billing", OverThreshold: yes})
		if err == nil || err.Error() != "Billing already has its Lead LEAD-1: lineup open LEAD-1" {
			t.Fatalf("a second shape of Billing, yes %v: err = %v, want its Lead", yes, err)
		}
	}
	v := h.do(Request{Op: "shape", Text: "Payments", OverThreshold: true}).(ShapeResult)
	if v.ID != "LEAD-2" || v.Stage != "Shaping" {
		t.Fatalf("shape with the yes = %+v, want LEAD-2 in Shaping", v)
	}
	if p := h.do(Request{Op: "ls"}).(BoardView).Threshold(lifecycle.ThresholdProjects); p.String() != "projects 2/1" || !p.Over() {
		t.Fatalf("projects = %+v, want 2/1 and over", p)
	}
}

// A Lead's view names its Project, and a Task's view names the Project of
// its Issue, so the Board can group them (PROD-BOARD-029). A Task with no
// Issue names none.
func TestTheViewOfATaskNamesItsProject(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	if v := h.shape("Billing", ""); v.Project != "Billing" {
		t.Fatalf("shaped = %+v, want the Project Billing", v)
	}
	withIssue := &Record{Task: lifecycle.Task{ID: "ENG-1"}, Issue: &Issue{Identifier: "ENG-1", ProjectID: "p1", ProjectName: "Billing"}}
	if v := withIssue.view(); v.Project != "Billing" {
		t.Fatalf("a Task of a Billing Issue names the Project %q", v.Project)
	}
	if v := (&Record{Task: lifecycle.Task{ID: "ENG-2"}}).view(); v.Project != "" {
		t.Fatalf("a Task with no Issue names the Project %q", v.Project)
	}
}

// shapeNew runs lineup shape --new with req, in a Tracker that holds no
// Project of any name.
func (h *harness) shapeNew(req Request) (ShapeResult, error) {
	h.t.Helper()
	h.tr.mu.Lock()
	if h.tr.projectErr == nil {
		h.tr.projectErr = fmt.Errorf("%w is named %q", ErrNoProject, req.Text)
	}
	h.tr.mu.Unlock()
	req.Op, req.New = "shape", true
	v, err := h.s.Handle(context.Background(), req)
	res, _ := v.(ShapeResult)
	return res, err
}

// creates is each CreateProject call so far.
func (h *harness) creates() []createCall {
	h.tr.mu.Lock()
	defer h.tr.mu.Unlock()
	return slices.Clone(h.tr.creates)
}

// refusedNew checks that a shape --new failed with an error that names each
// of want, and that it created no Project and added no Task.
func (h *harness) refusedNew(req Request, want ...string) {
	h.t.Helper()
	_, err := h.shapeNew(req)
	for _, w := range want {
		if err == nil || !strings.Contains(err.Error(), w) {
			h.t.Errorf("shape --new %+v: err = %v, want one that names %q", req, err, w)
		}
	}
	if got := h.creates(); len(got) != 0 {
		h.t.Errorf("shape --new %+v created %+v", req, got)
	}
	if b := h.do(Request{Op: "ls"}).(BoardView); len(b.Tasks) != 0 {
		h.t.Errorf("shape --new %+v added %+v", req, b.Tasks)
	}
}

// A new Linear Project belongs to the one team of the Repo, and its Lead
// starts in Shaping in the session of the new Project. The result names the
// new Project (PROD-PROJ-023, PROD-PROJ-032).
func TestShapeNewCreatesALinearProjectInTheTeamOfTheRepo(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	res, err := h.shapeNew(Request{Text: "Search", Repo: "data"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []createCall{{KindLinear, NewProject{Name: "Search", Team: "ENG"}}}; !slices.Equal(h.creates(), want) {
		t.Fatalf("creates %+v, want %+v", h.creates(), want)
	}
	if res.Created == nil || res.Created.Kind != KindLinear || res.Created.Name != "Search" || res.Created.URL != "https://linear.app/acme/project/new-9a8b7c6d5e4f" {
		t.Fatalf("created = %+v, want the new Linear Project", res.Created)
	}
	if res.ID != "LEAD-1" || res.Stage != "Shaping" || res.Repo != "data" || res.Project != "Search" {
		t.Fatalf("shaped = %+v", res.TaskView)
	}
	if ids := boardIDs(h.do(Request{Op: "ls"}).(BoardView)); !slices.Equal(ids, []string{"LEAD-1"}) {
		t.Fatalf("board = %v, want LEAD-1", ids)
	}
	if w := h.waitTab("claude shaping"); w.cwd != "/repos/acme/data" || w.SessionID != "session:◆ Search" {
		t.Fatalf("Lead tab = %+v", w)
	}
	if spec := h.lastSpec(); spec.Project == nil || spec.Project.ID != "p-new" {
		t.Fatalf("Lead spec project = %+v, want p-new", spec.Project)
	}
}

// A new GitHub Project links to the repository of the Repo (PROD-PROJ-023).
func TestShapeNewCreatesAGitHubProjectOfTheRepository(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	res, err := h.shapeNew(Request{Text: "Search", Repo: "issues"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []createCall{{KindGitHub, NewProject{Name: "Search", Repo: "acme/issues"}}}; !slices.Equal(h.creates(), want) {
		t.Fatalf("creates %+v, want %+v", h.creates(), want)
	}
	if res.Created == nil || res.Created.Kind != KindGitHub || res.ID != "LEAD-1" || res.Repo != "issues" {
		t.Fatalf("shaped = %+v, created %+v", res.TaskView, res.Created)
	}
}

// --tracker picks the Tracker. Else a Repo whose Tracker is Linear or GitHub
// gives it, else the one Tracker that is on. With both on or neither on,
// the command creates nothing (PROD-PROJ-024).
func TestShapeNewPicksTheTrackerOfTheNewProject(t *testing.T) {
	for _, c := range []struct {
		name string
		req  Request
		on   []string
		want createCall
	}{
		{"--tracker beats the Repo's Tracker", Request{Text: "Search", Repo: "data", Kind: KindGitHub}, nil, createCall{KindGitHub, NewProject{Name: "Search", Repo: "acme/data"}}},
		{"the Repo's Tracker beats the one that is on", Request{Text: "Search", Repo: "data"}, []string{KindGitHub}, createCall{KindLinear, NewProject{Name: "Search", Team: "ENG"}}},
		{"a local Repo takes the one that is on", Request{Text: "Search", Repo: "notes"}, []string{KindGitHub}, createCall{KindGitHub, NewProject{Name: "Search", Repo: "acme/notes"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
			h.tr.on = c.on
			if _, err := h.shapeNew(c.req); err != nil {
				t.Fatal(err)
			}
			if got := h.creates(); !slices.Equal(got, []createCall{c.want}) {
				t.Fatalf("creates %+v, want %+v", got, c.want)
			}
		})
	}
	for _, c := range []struct {
		name string
		req  Request
		on   []string
		want []string
	}{
		{"both on", Request{Text: "Search", Repo: "notes"}, []string{KindLinear, KindGitHub}, []string{"--tracker linear", "--tracker github"}},
		{"neither on", Request{Text: "Search", Repo: "notes"}, nil, []string{"needs Linear or GitHub", "lineup login", "lineup login github"}},
		{"a Tracker with no Projects", Request{Text: "Search", Repo: "data", Kind: KindLocal}, nil, []string{"--tracker takes linear or github"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
			h.tr.on = c.on
			h.refusedNew(c.req, c.want...)
		})
	}
}

// --team picks a team of the Repo, with case ignored. Without it, a Repo
// with more than one team, or with none, gets no new Linear Project
// (PROD-PROJ-032).
func TestShapeNewTakesATeamOfTheRepo(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	if _, err := h.shapeNew(Request{Text: "Search", Repo: "platform", Team: "ops"}); err != nil {
		t.Fatal(err)
	}
	if want := []createCall{{KindLinear, NewProject{Name: "Search", Team: "OPS"}}}; !slices.Equal(h.creates(), want) {
		t.Fatalf("creates %+v, want %+v", h.creates(), want)
	}
	for _, c := range []struct {
		name string
		req  Request
		want []string
	}{
		{"two teams and no --team", Request{Text: "Search", Repo: "platform"}, []string{"--team", "ENG, OPS"}},
		{"a team of another Repo", Request{Text: "Search", Repo: "platform", Team: "WEB"}, []string{"WEB is not a team of acme/platform", "ENG, OPS"}},
		{"no team", Request{Text: "Search", Repo: "bare"}, []string{"acme/bare has no Linear teams", "teams", "lineup config"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil).refusedNew(c.req, c.want...)
		})
	}
}

// localKeyConfig gives each Repo a key with no GitHub repository, and no
// Tracker.
type localKeyConfig struct{ fakeConfig }

func (localKeyConfig) RepoTracker(repo string) (string, string) {
	return "local/" + filepath.Base(repo), ""
}

// A Repo with no GitHub origin has no repository for a new GitHub Project.
func TestShapeNewMakesNoGitHubProjectForARepoWithNoRepository(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) { d.Config = localKeyConfig{} })
	h.tr.on = []string{KindGitHub}
	h.refusedNew(Request{Text: "Search", Repo: "scratch"}, "local/scratch has no GitHub repository")
}

// A Project of the name in a Tracker gets its Lead, and lineup creates no
// second Project. So a second shape --new converges (PROD-PROJ-023).
func TestShapeNewOfAProjectThatExistsCreatesNothing(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	res, err := h.s.Handle(context.Background(), Request{Op: "shape", New: true, Text: "Billing", Repo: "data"})
	if err != nil {
		t.Fatal(err)
	}
	if got := h.creates(); len(got) != 0 {
		t.Fatalf("creates %+v, want none", got)
	}
	if r := res.(ShapeResult); r.Created != nil || r.ID != "LEAD-1" || r.Project != "Billing" {
		t.Fatalf("shaped = %+v, created %+v, want the Lead of Billing and no new Project", r.TaskView, r.Created)
	}
	if spec := h.waitSpecs(1); spec.Project == nil || spec.Project.ID != "p-billing" {
		t.Fatalf("Lead spec = %+v, want the Project p-billing", spec)
	}
}

// A failed create starts no Lead and passes its error on unchanged. A read
// that fails for another reason than no match creates nothing.
func TestShapeNewThatCannotCreateStartsNoLead(t *testing.T) {
	scope := errors.New("gh lacks the project scope, which GitHub Projects need: run `gh auth refresh -s project`")
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.tr.createErr = scope
	if _, err := h.shapeNew(Request{Text: "Search", Repo: "issues"}); err != scope {
		t.Fatalf("err = %v, want the error of the create", err)
	}
	if b := h.do(Request{Op: "ls"}).(BoardView); len(b.Tasks) != 0 {
		t.Fatalf("a failed create added %+v", b.Tasks)
	}

	h = newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.tr.projectErr = errors.New("linear: 503")
	h.refusedNew(Request{Text: "Search", Repo: "data"}, "linear: 503")
}

// Past the projects threshold, shape --new creates nothing. The user's yes
// creates the Project and starts its Lead (PROD-LIFE-003).
func TestShapeNewAtTheProjectsThresholdCreatesNothing(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.do(Request{Op: "threshold", Key: "projects", Value: "1"})
	h.shape("Billing", "")
	_, err := h.shapeNew(Request{Text: "Search", Repo: "data"})
	var over *lifecycle.OverThresholdError
	if !errors.As(err, &over) || err.Error() != "over threshold: projects 1/1" {
		t.Fatalf("err = %v, want over threshold: projects 1/1", err)
	}
	if got := h.creates(); len(got) != 0 {
		t.Fatalf("creates %+v past the threshold", got)
	}
	res, err := h.shapeNew(Request{Text: "Search", Repo: "data", OverThreshold: true})
	if err != nil || res.ID != "LEAD-2" || len(h.creates()) != 1 {
		t.Fatalf("shape --new with the yes = %+v, %v, creates %+v", res.TaskView, err, h.creates())
	}
}

// A new Project needs its Repo (PROD-PROJ-023).
func TestShapeNewNeedsTheRepo(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.refusedNew(Request{Text: "Search"}, "--repo")
}

// seedLead stores LEAD-1 in Shaping. A Lead that had a Worker has its
// conversation and a tab that is gone now.
func seedLead(hadWorker bool) func(*store.Store) {
	return func(st *store.Store) {
		r := Record{
			Task:  lifecycle.Task{ID: "LEAD-1", Kind: lifecycle.KindLead, Stage: lifecycle.Shaping},
			Title: "Billing", Repo: "/repos/acme/data", Session: "◆ Billing",
			Project: &Project{Kind: KindLinear, ID: "p-billing", Name: "Billing"},
		}
		if hadWorker {
			stage := lifecycle.Shaping
			r.WorkerStage, r.Conversation = &stage, "conv-lead"
			r.SessionID, r.WindowID, r.BlockID, r.Job = "session:◆ Billing", "window:gone", "block:gone", JobWorker
		} else {
			stage := lifecycle.Shaping
			r.Pending = &stage
		}
		data, _ := json.Marshal(r)
		st.Save(r.ID, data, nil)
	}
}

// A Lead has no worktree. A restart flags a Lead whose tab is gone, and the
// user's open resumes its conversation with no new Shaping prompt. A Lead
// that never had a Worker gets its first one.
func TestRecoveryKeepsTheConversationOfALead(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), seedLead(true))
	eventually(t, "the tab closed flag", func() bool { return h.task("LEAD-1").Flag == "tab closed" })
	h.still("LEAD-1", lifecycle.Shaping)
	if n := h.tabs(); n != 0 {
		t.Fatalf("recovery opened %d tabs, want none until the user asks", n)
	}
	if res := h.open("LEAD-1"); res.Action != OpenRestored {
		t.Fatalf("open = %+v, want restored", res)
	}
	resumed := h.waitTab("claude --resume conv-lead")
	h.status(resumed.BlockID, "idle")
	time.Sleep(150 * time.Millisecond)
	if got := h.rex.typedInto(resumed.BlockID); len(got) != 0 {
		t.Fatalf("typed %q into the resumed Lead", got)
	}

	h2 := newHarness(t, filepath.Join(t.TempDir(), "state.db"), seedLead(false))
	if w := h2.waitTab("claude shaping"); w.cwd != "/repos/acme/data" {
		t.Fatalf("Lead tab = %+v", w)
	}
}
