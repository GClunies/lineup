package scheduler

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// waitLabels waits until the session's tabs have the labels, in tab order.
func (h *harness) waitLabels(session string, want ...string) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		got := h.rex.labels(session)
		if slices.Equal(got, want) {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("session %s has the tabs %q, want %q", session, got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// arranged counts the tabs that lineup moved or renamed.
func (h *harness) arranged() int {
	h.rex.mu.Lock()
	defer h.rex.mu.Unlock()
	n := 0
	for _, c := range h.rex.calls {
		if strings.HasPrefix(c, "move ") || strings.HasPrefix(c, "rename ") {
			n++
		}
	}
	return n
}

// PROD-PROJ-015, PROD-PROJ-016: the Tasks of a run open in the session of the
// Project after the Lead's tab, in the order of the split, also when a later
// Issue starts first. Each label starts with its branch of the tree, and the
// Worker's name has none. A tree in place takes no more moves or renames.
func TestTheTasksOfARunOpenInTheSessionOfTheProjectInTheOrderOfTheSplit(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.splitReady(openIssue("ENG-7", Dependency{"ENG-6", IssueOpen}), openIssue("ENG-8"))
	h.run(Request{Op: "run", Text: "Billing"})
	h.waitLabels("◆ Billing", "◆ LEAD-1 Billing", "└ ENG-8 Add billing model")
	h.setIssues(openIssue("ENG-7", Dependency{"ENG-6", IssueCompleted}), openIssue("ENG-8"))
	h.waitLabels("◆ Billing", "◆ LEAD-1 Billing", "├ ENG-7 Add billing model", "└ ENG-8 Add billing model")

	h.rex.exits(h.waitTab("wt ada/eng-8"), 0)
	var name string
	eventually(t, "the Worker of ENG-8", func() bool {
		h.hn.mu.Lock()
		defer h.hn.mu.Unlock()
		for _, w := range h.hn.specs {
			if w.Task == "ENG-8" {
				name = w.Name
				return true
			}
		}
		return false
	})
	if name != "ENG-8 Add billing model" {
		t.Fatalf("Worker name %q, want the label with no branch", name)
	}
	h.waitLabels("◆ Billing", "◆ LEAD-1 Billing", "├ ENG-7 Add billing model", "└ ENG-8 Add billing model")
	n := h.arranged()
	time.Sleep(150 * time.Millisecond) // several polls
	if m := h.arranged(); m != n {
		t.Fatalf("lineup moved or renamed %d tabs of a tree in place", m-n)
	}
	if got := h.rex.labels("acme/data"); len(got) != 0 {
		t.Fatalf("the Repo session holds %q, want no tab", got)
	}
}

// PROD-PROJ-015, PROD-PROJ-016, PROD-QA-002: the QA Task of a Project's Task
// opens in the session of the Project, right after its build Task's tab,
// under its branch. A tab that closes renames the tabs beside it. A Task
// outside the Project keeps its Repo session, and its QA Task the qa session
// (PROD-TABS-002).
func TestAQATaskOfAProjectOpensUnderItsBuildTask(t *testing.T) {
	h, _ := newQA(t, qaConfig{})
	h.do(Request{Op: "add", Issue: "ENG-1"})
	h.splitReady(openIssue("ENG-7"), openIssue("ENG-8"))
	h.run(Request{Op: "run", Text: "Billing"})
	h.waitLabels("◆ Billing", "◆ LEAD-1 Billing", "├ ENG-7 Add billing model", "└ ENG-8 Add billing model")
	h.merge(branchOf("ENG-7"), 7)
	h.waitLabels("◆ Billing", "◆ LEAD-1 Billing", "├ ENG-7 Add billing model", "│ └ QA-ENG-7 Add billing model",
		"└ ENG-8 Add billing model")
	// Rex trims a leading space, so the two spaces follow a zero-width space.
	h.merge(branchOf("ENG-8"), 8)
	h.waitLabels("◆ Billing", "◆ LEAD-1 Billing", "├ ENG-7 Add billing model", "│ └ QA-ENG-7 Add billing model",
		"└ ENG-8 Add billing model", "\u200b  └ QA-ENG-8 Add billing model")

	h.rex.userCloses(h.waitTab("wt ada/eng-8"))
	h.waitLabels("◆ Billing", "◆ LEAD-1 Billing", "├ ENG-7 Add billing model", "│ └ QA-ENG-7 Add billing model",
		"\u200b  └ QA-ENG-8 Add billing model")
	h.do(Request{Op: "close", Task: "QA-ENG-8"})
	h.waitLabels("◆ Billing", "◆ LEAD-1 Billing", "└ ENG-7 Add billing model", "\u200b  └ QA-ENG-7 Add billing model")

	h.waitLabels("acme/data", "ENG-1 Add billing model")
	h.merge(buildKey, 42)
	h.waitLabels("qa", "QA-ENG-1 Add billing model")
}

// projectSeed stores the Lead of Billing in Split ready with no tab, and its
// Task ENG-7 with a live Worker.
func projectSeed(st *store.Store) {
	lead := Record{
		Task:  lifecycle.Task{ID: "LEAD-1", Kind: lifecycle.KindLead, Stage: lifecycle.SplitReady},
		Title: "Billing", Repo: "/repos/acme/data", Session: "◆ Billing", Split: []string{"ENG-7"},
		Project: &Project{Kind: KindLinear, ID: "p-billing", Name: "Billing"},
	}
	build := Record{
		Task:  lifecycle.Task{ID: "ENG-7", Stage: lifecycle.Working, Policy: testPolicy, Left: testPolicy.Budgets},
		Title: "Backfill events", Repo: "/repos/acme/data", RepoSlug: "acme/data", Session: "◆ Billing", Lead: "LEAD-1",
		Branch: "ada/eng-7", Worktree: "/wt/ENG-7", Conversation: "conv-ENG-7", SessionID: "session:◆ Billing",
		WindowID: "window:ENG-7", BlockID: "block:ENG-7", Job: JobWorker, WorkerStage: new(lifecycle.Working),
	}
	for _, r := range []Record{lead, build} {
		data, _ := json.Marshal(r)
		st.Save(r.ID, data, nil)
	}
}

// seedProjectTab is the live tab of ENG-7 in projectSeed, with the label of a
// Task outside a Project.
func seedProjectTab(d *Deps) {
	d.Rex.(*fakeRex).tabs = []*tab{{Window: Window{"session:◆ Billing", "window:ENG-7", "block:ENG-7"},
		label: "ENG-7 Backfill events", argv: []string{"claude"}, program: "working"}}
}

// PROD-TABS-014, PROD-PROJ-015, PROD-PROJ-016: a restart leaves the session of
// a Project's Task as it is, and lays out its tab.
func TestARestartKeepsAProjectTaskInTheSessionOfItsProject(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), projectSeed, seedProjectTab)
	h.waitLabels("◆ Billing", "└ ENG-7 Backfill events")
	h.rex.mu.Lock()
	renamed := slices.Clone(h.rex.renamed)
	h.rex.mu.Unlock()
	if len(renamed) != 0 {
		t.Fatalf("renamed the sessions %q, want none", renamed)
	}
	if r, _ := h.s.snapshot("ENG-7"); r.Session != "◆ Billing" || r.WindowID != "window:ENG-7" {
		t.Fatalf("ENG-7 session %q, tab %q, want the Project's session and its tab", r.Session, r.WindowID)
	}
}

// ARCH-REX-013: a layout whose read of the tabs fails changes nothing, and a
// later poll lays the tabs out.
func TestAFailedLayoutTriesAgainAtTheNextPoll(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), projectSeed, seedProjectTab, func(d *Deps) {
		d.Rex.(*fakeRex).tabsErr = errors.New("rex session inspect: cannot connect to the rex server")
	})
	time.Sleep(100 * time.Millisecond) // five polls
	if got := h.rex.labels("◆ Billing"); !slices.Equal(got, []string{"ENG-7 Backfill events"}) {
		t.Fatalf("tabs %q after a failed read", got)
	}
	h.rex.mu.Lock()
	h.rex.tabsErr = nil
	h.rex.mu.Unlock()
	h.waitLabels("◆ Billing", "└ ENG-7 Backfill events")
}
