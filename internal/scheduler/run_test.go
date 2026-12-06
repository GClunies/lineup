package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// skillBrief is a full Brief whose Skill section names tdd.
func skillBrief() string {
	return strings.Replace(fullBrief(), "## Skill\ntext", "## Skill\n`/tdd` for each Task.", 1)
}

func openIssue(id string, blockedBy ...Dependency) ProjectIssue {
	return ProjectIssue{Identifier: id, State: IssueOpen, BlockedBy: blockedBy}
}

func (h *harness) setIssues(issues ...ProjectIssue) {
	h.tr.mu.Lock()
	defer h.tr.mu.Unlock()
	h.tr.issues = issues
}

// splitReady shapes Billing with the issues and waits for Split ready.
func (h *harness) splitReady(issues ...ProjectIssue) {
	h.t.Helper()
	w := h.shaping()
	h.tr.mu.Lock()
	h.tr.brief, h.tr.issues = skillBrief(), issues
	h.tr.mu.Unlock()
	h.status(w.BlockID, "done")
	h.waitStage("LEAD-1", lifecycle.SplitReady)
}

func (h *harness) run(req Request) (TaskView, error) {
	v, err := h.s.Handle(context.Background(), req)
	if err != nil {
		return TaskView{}, err
	}
	return v.(TaskView), nil
}

// has reports whether a Task holds the ID.
func (h *harness) has(id string) bool {
	var ok bool
	h.s.call(func() { _, ok = h.s.recs[id] })
	return ok
}

func (h *harness) waitTask(id string) {
	h.t.Helper()
	eventually(h.t, "the Task "+id, func() bool { return h.has(id) })
}

func (h *harness) waitFlag(id, flag, detail string) {
	h.t.Helper()
	eventually(h.t, id+" flagged "+flag+": "+detail, func() bool {
		v := h.task(id)
		return v.Flag == flag && v.FlagDetail == detail
	})
}

// never checks that no Task holds the ID over several steps.
func (h *harness) never(id string) {
	h.t.Helper()
	h.still("LEAD-1", h.leadStage())
	if h.has(id) {
		h.t.Fatalf("the run started %s", id)
	}
}

func (h *harness) leadStage() lifecycle.Stage {
	st, _ := lifecycle.ParseStage(h.task("LEAD-1").StageKey)
	return st
}

func branchOf(id string) PRKey {
	return PRKey{Repo: buildKey.Repo, Branch: "ada/" + strings.ToLower(id)}
}

// PROD-PROJ-007: the run starts each Issue with no open dependency, with the
// skill of the Brief, and records its Lead. A later Issue starts when its
// last dependency merges. Each Task shows the Lead's Project, also when the
// Tracker names no Project for the Issue (PROD-BOARD-029).
func TestARunStartsEachIssueWhenItsDependenciesMerge(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.splitReady(openIssue("ENG-7"), openIssue("ENG-8", Dependency{"ENG-7", IssueOpen}), openIssue("ENG-9"))
	v, err := h.run(Request{Op: "run", Text: "billing"})
	if err != nil || v.ID != "LEAD-1" || v.Stage != "Running" || v.Group != "Waiting" {
		t.Fatalf("run = %+v, %v", v, err)
	}
	h.waitTask("ENG-7")
	h.waitTask("ENG-9")
	for _, id := range []string{"ENG-7", "ENG-9"} {
		if v := h.task(id); v.Stage != "Working" || v.Skill != "tdd" || v.Project != "Billing" {
			t.Errorf("%s = %+v, want Working in Billing with the skill tdd", id, v)
		}
		var lead string
		h.s.call(func() { lead = h.s.recs[id].Lead })
		if lead != "LEAD-1" {
			t.Errorf("%s has the Lead %q", id, lead)
		}
	}
	h.never("ENG-8")
	h.waitTab("wt ada/eng-7")
	h.merge(branchOf("ENG-7"), 7)
	h.waitStage("ENG-7", lifecycle.Done)
	h.waitTask("ENG-8")
	if v := h.task("LEAD-1"); v.Stage != "Running" || v.Flag != "" {
		t.Fatalf("Lead = %+v, want Running with no flag", v)
	}
}

// PROD-PROJ-007: a dependency that ends closed with no merge flags the Lead
// with the Issue, and the flag clears with its cause.
func TestAClosedDependencyFlagsTheLead(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.splitReady(ProjectIssue{Identifier: "ENG-7", State: IssueCanceled}, openIssue("ENG-8", Dependency{"ENG-7", IssueCanceled}))
	h.run(Request{Op: "run", Text: "Billing"})
	h.waitFlag("LEAD-1", "dependency closed", "ENG-7 closed with no merge: ENG-8 waits")
	if v := h.task("LEAD-1"); v.Group != "Needs you" || v.Stage != "Running" {
		t.Fatalf("Lead = %+v", v)
	}
	h.never("ENG-8")
	h.setIssues(ProjectIssue{Identifier: "ENG-7", State: IssueCanceled}, openIssue("ENG-8"))
	h.waitTask("ENG-8")
	h.waitFlag("LEAD-1", "", "")
}

// PROD-LIFE-022: past the build threshold the run waits and flags the Lead
// with the count and the Issue. The yes starts that Issue once, and a
// count that drops starts the next one with no ask.
func TestARunWaitsAtTheBuildThreshold(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.do(Request{Op: "threshold", Key: "build", Value: "1"})
	h.splitReady(openIssue("ENG-7"), openIssue("ENG-8"), openIssue("ENG-9"))
	h.run(Request{Op: "run", Text: "Billing"})
	h.waitFlag("LEAD-1", "threshold", "build 1/1: ENG-8 waits")
	h.never("ENG-8")
	if _, err := h.run(Request{Op: "run", Text: "LEAD-1", OverThreshold: true}); err != nil {
		t.Fatal(err)
	}
	h.waitTask("ENG-8")
	h.waitFlag("LEAD-1", "threshold", "build 2/1: ENG-9 waits")
	h.never("ENG-9")
	if adds := slices.DeleteFunc(h.events("ENG-8"), func(s string) bool { return s != "add" }); len(adds) != 1 {
		t.Fatalf("ENG-8 events %v, want one add", h.events("ENG-8"))
	}
	h.do(Request{Op: "close", Task: "ENG-7"})
	h.waitFlag("LEAD-1", "threshold", "build 1/1: ENG-9 waits")
	h.do(Request{Op: "close", Task: "ENG-8"})
	h.waitTask("ENG-9")
	h.waitFlag("LEAD-1", "", "")
}

// PROD-PROJ-008: the stop starts no more Issues and moves the Lead back to
// Split ready, and the run resumes. The user's close of the Lead stops the
// run too.
func TestTheStopAndTheCloseOfTheLeadEndTheStarts(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.do(Request{Op: "threshold", Key: "build", Value: "1"})
	h.splitReady(openIssue("ENG-7"), openIssue("ENG-8"), openIssue("ENG-9"))
	h.run(Request{Op: "run", Text: "Billing"})
	h.waitFlag("LEAD-1", "threshold", "build 1/1: ENG-8 waits")
	v, err := h.run(Request{Op: "run-stop", Text: "Billing"})
	if err != nil || v.Stage != "Split ready" || v.Flag != "" {
		t.Fatalf("stop = %+v, %v", v, err)
	}
	if _, err := h.run(Request{Op: "run-stop", Text: "Billing"}); err == nil || !strings.Contains(err.Error(), "not allowed in Split ready") {
		t.Fatalf("a second stop: %v", err)
	}
	h.do(Request{Op: "close", Task: "ENG-7"})
	h.never("ENG-8")
	h.run(Request{Op: "run", Text: "Billing"})
	h.waitTask("ENG-8")
	h.waitFlag("LEAD-1", "threshold", "build 1/1: ENG-9 waits")

	h.do(Request{Op: "close", Task: "LEAD-1"})
	h.do(Request{Op: "close", Task: "ENG-8"})
	h.never("ENG-9")
	h.tr.mu.Lock()
	defer h.tr.mu.Unlock()
	if len(h.tr.completed) != 0 {
		t.Fatalf("a close before Project done completed %v", h.tr.completed)
	}
}

// PROD-PROJ-007: a run of a Lead that is not in Split ready says why, and a
// Project with no Lead names the shape.
func TestARunNeedsALeadInSplitReady(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	if _, err := h.run(Request{Op: "run", Text: "Billing"}); err == nil || err.Error() != "Billing has no Lead: lineup shape Billing" {
		t.Fatalf("a run with no Lead: %v", err)
	}
	h.shaping()
	if _, err := h.run(Request{Op: "run", Text: "LEAD-1"}); err == nil || !strings.Contains(err.Error(), "run is not allowed in Shaping") {
		t.Fatalf("a run in Shaping: %v", err)
	}
}

// PROD-PROJ-007: the run takes a new Issue of the Project at the next step.
func TestARunStartsANewIssueOfTheProject(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.splitReady(openIssue("ENG-7"))
	h.run(Request{Op: "run", Text: "Billing"})
	h.waitTask("ENG-7")
	h.setIssues(openIssue("ENG-7"), openIssue("ENG-8"))
	h.waitTask("ENG-8")
}

// PROD-PROJ-014: a Project is done when its Issues merged and its QA Tasks
// ended. The Lead then gets the summary prompt with the results, and its
// close marks the Project completed.
func TestAProjectIsDoneWhenItsWorkMergedAndItsQAEnded(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) { d.Config = qaConfig{} })
	h.splitReady(openIssue("ENG-7"))
	h.run(Request{Op: "run", Text: "Billing"})
	h.waitTask("ENG-7")
	h.waitTab("wt ada/eng-7")
	h.merge(branchOf("ENG-7"), 7)
	h.waitStage("ENG-7", lifecycle.Done)
	h.waitTask("QA-ENG-7")
	h.still("LEAD-1", lifecycle.Running)
	h.do(Request{Op: "close", Task: "QA-ENG-7"})
	h.waitStage("LEAD-1", lifecycle.ProjectDone)
	if v := h.task("LEAD-1"); v.Group != "Needs you" || v.Note != "project done" {
		t.Fatalf("Lead = %+v", v)
	}
	var spec WorkerSpec
	eventually(t, "the Project done prompt", func() bool {
		h.hn.mu.Lock()
		defer h.hn.mu.Unlock()
		for _, w := range h.hn.specs {
			if w.Task == "LEAD-1" && w.Stage == lifecycle.ProjectDone {
				spec = w
				return true
			}
		}
		return false
	})
	if want := []string{"ENG-7 Add billing model: merged, PR https://github.com/acme/data/pull/7, QA closed"}; !slices.Equal(spec.Results, want) {
		t.Fatalf("results %q, want %q", spec.Results, want)
	}
	h.do(Request{Op: "close", Task: "LEAD-1"})
	h.tr.mu.Lock()
	defer h.tr.mu.Unlock()
	if !slices.Equal(h.tr.completed, []string{"p-billing"}) {
		t.Fatalf("completed %v, want p-billing", h.tr.completed)
	}
}

// PROD-PROJ-009: the Working prompt of a Task that a run started carries the
// Brief. A Task that the user added gets none.
func TestTheWorkingPromptOfARunTaskCarriesTheBrief(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.splitReady(openIssue("ENG-7"))
	h.run(Request{Op: "run", Text: "Billing"})
	h.rex.exits(h.waitTab("wt ada/eng-7"), 0)
	h.waitTab("claude working")
	h.do(Request{Op: "add", Issue: "ENG-1"})
	h.rex.exits(h.waitTab("wt ada/eng-1-billing"), 0)
	eventually(t, "two Working prompts", func() bool { return len(h.workingSpecs()) == 2 })
	for _, w := range h.workingSpecs() {
		if want := map[string]string{"ENG-7": skillBrief(), "ENG-1": ""}[w.Task]; w.Brief != want {
			t.Errorf("%s: Brief %q, want %q", w.Task, w.Brief, want)
		}
	}
}

func (h *harness) workingSpecs() []WorkerSpec {
	h.hn.mu.Lock()
	defer h.hn.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(h.hn.specs), func(w WorkerSpec) bool { return w.Stage != lifecycle.Working })
}

// PROD-PROJ-008: a restart flags a running Lead whose tab is gone, in place
// of its run flag.
func TestRecoveryFlagsARunningLeadWithNoTab(t *testing.T) {
	seed := func(st *store.Store) {
		stage := lifecycle.Shaping
		r := Record{
			Task:  lifecycle.Task{ID: "LEAD-1", Kind: lifecycle.KindLead, Stage: lifecycle.Running, Flag: lifecycle.ReasonThreshold, FlagDetail: "build 5/5: ENG-9 waits"},
			Title: "Billing", Repo: "/repos/acme/data", Session: "◆ Billing",
			Project:     &Project{Kind: KindLinear, ID: "p-billing", Name: "Billing"},
			WorkerStage: &stage, Conversation: "conv-lead",
			SessionID: "session:◆ Billing", WindowID: "window:gone", BlockID: "block:gone", Job: JobWorker,
		}
		data, _ := json.Marshal(r)
		st.Save(r.ID, data, nil)
	}
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), seed)
	h.waitFlag("LEAD-1", "tab closed", "")
	if v := h.task("LEAD-1"); v.Stage != "Running" {
		t.Fatalf("Lead = %+v", v)
	}
}

// A start that fails for a reason other than a threshold sets no flag, and
// the Lead keeps one event of it for each run.
func TestAFailedStartIsAnEventOfTheLead(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) { d.Config = noRepoConfig{} })
	h.splitReady(openIssue("ENG-7"))
	h.run(Request{Op: "run", Text: "Billing"})
	eventually(t, "the run-failed event", func() bool { return slices.Contains(h.events("LEAD-1"), runFailedSignal) })
	h.still("LEAD-1", lifecycle.Running)
	if v := h.task("LEAD-1"); v.Flag != "" {
		t.Fatalf("Lead = %+v, want no flag", v)
	}
	if n := len(slices.DeleteFunc(h.events("LEAD-1"), func(s string) bool { return s != runFailedSignal })); n != 1 {
		t.Fatalf("%d run-failed events, want 1", n)
	}
}

// noRepoConfig maps no Issue to a Repo.
type noRepoConfig struct{ fakeConfig }

func (noRepoConfig) RepoForIssue(context.Context, Issue) (string, error) {
	return "", errors.New("no Repo mapping: ENG has no Repo")
}
