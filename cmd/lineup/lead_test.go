package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// projectSpy is a Linear Tracker with one Project.
type projectSpy struct {
	spyTracker
	refs *[]string
}

func (p projectSpy) Project(_ context.Context, ref string) (scheduler.Project, error) {
	*p.refs = append(*p.refs, ref)
	return scheduler.Project{ID: "p-1", Name: "Billing"}, nil
}

func (p projectSpy) CompleteProject(_ context.Context, pr scheduler.Project) error {
	*p.refs = append(*p.refs, "complete "+pr.ID)
	return nil
}

// A Project comes from Linear when the request names no Tracker. lineup
// shapes no GitHub Project yet (PROD-PROJ-001, ARCH-TRACK-001).
func TestTheMuxReadsAProjectOnlyFromLinear(t *testing.T) {
	var calls, refs []string
	mux := trackerMux{kinds: map[string]issueTracker{
		scheduler.KindLinear: projectSpy{spyTracker{name: "linear", calls: &calls}, &refs},
		scheduler.KindGitHub: spyTracker{name: "github", calls: &calls},
	}}
	p, err := mux.Project(context.Background(), "", "Billing")
	if err != nil || p.Kind != scheduler.KindLinear || p.ID != "p-1" || !slices.Equal(refs, []string{"Billing"}) {
		t.Fatalf("Project = %+v %v, refs %v", p, err, refs)
	}
	if _, err := mux.Project(context.Background(), scheduler.KindGitHub, "octo/1"); err == nil || !strings.Contains(err.Error(), "only a Linear Project") {
		t.Fatalf("a GitHub Project: err = %v", err)
	}
	// PROD-PROJ-014: the close in Project done completes the Project in its
	// own Tracker.
	if err := mux.CompleteProject(context.Background(), scheduler.Project{ID: "p-1"}); err != nil || !slices.Equal(refs, []string{"Billing", "complete p-1"}) {
		t.Fatalf("CompleteProject: %v, refs %v", err, refs)
	}
	if err := mux.CompleteProject(context.Background(), scheduler.Project{Kind: scheduler.KindGitHub, ID: "octo/1"}); err == nil || !strings.Contains(err.Error(), "only a Linear Project") {
		t.Fatalf("a GitHub Project: err = %v", err)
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
	for _, args := range [][]string{{}, {"Billing", "Payments"}, {"Billing", "--bogus"}, {"--over-threshold"}} {
		if err := cmdShape(sched, args, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("lineup shape %q: %v, want the usage", args, err)
		}
	}
	if n := len(got()); n != 0 {
		t.Fatalf("a usage error sent %d requests", n)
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
