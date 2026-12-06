package scheduler

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// runningTask runs Billing with the one Issue ENG-7, and returns the tab of
// the Lead and the tab of ENG-7's live Worker. The Lead is done, so it is
// idle.
func (h *harness) runningTask() (lead, worker tab) {
	h.t.Helper()
	lead = h.shaping()
	h.tr.mu.Lock()
	h.tr.brief, h.tr.issues = skillBrief(), []ProjectIssue{openIssue("ENG-7")}
	h.tr.mu.Unlock()
	h.status(lead.BlockID, "done")
	h.waitStage("LEAD-1", lifecycle.SplitReady)
	if _, err := h.run(Request{Op: "run", Text: "Billing"}); err != nil {
		h.t.Fatal(err)
	}
	h.rex.exits(h.waitTab("wt ada/eng-7"), 0)
	worker = h.waitTab("claude working")
	eventually(h.t, "a live ENG-7", func() bool { return h.task("ENG-7").Live })
	return lead, worker
}

func (h *harness) answer(id, heading, text string) error {
	_, err := h.s.Handle(context.Background(), Request{Op: "answer", Task: id, Cite: heading, Text: text})
	return err
}

// PROD-PROJ-010, PROD-WORKER-007: the question of a running Project's Worker
// goes to its idle Lead, and the Task shows asked Lead in Waiting. The Lead's
// answer cites a heading of the Brief, and it reaches the Worker as a
// recorded steer. lineup refuses a heading that the Brief does not hold.
func TestAWorkerOfARunningProjectAsksItsLeadFirst(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	lead, worker := h.runningTask()
	if err := h.ask("ENG-7", "Bill monthly or yearly?"); err != nil {
		t.Fatal(err)
	}
	if v := h.task("ENG-7"); v.Flag != "asked Lead" || v.Group != "Waiting" || v.Note != "asked Lead: Bill monthly or yearly?" {
		t.Fatalf("ENG-7 after its ask = %+v", v)
	}
	h.waitTyped(lead.BlockID, "question ENG-7: Bill monthly or yearly?")

	err := h.answer("ENG-7", "Pricing", "Monthly.")
	if want := `"Pricing" is not a heading of the Brief of Billing. Its headings are Goal, Non-goals, Done when, Decisions, Constraints, A PR I would reject, Checks, Skill`; err == nil || err.Error() != want {
		t.Fatalf("an answer with no heading of the Brief: err = %v, want %s", err, want)
	}
	if got := h.rex.typedInto(worker.BlockID); len(got) != 0 {
		t.Fatalf("the refused answer typed %q into the Worker", got)
	}
	if err := h.answer("eng-7", " decisions ", "Monthly."); err != nil {
		t.Fatal(err)
	}
	steer := "Your Lead answers from the Brief, under Decisions: Monthly."
	h.waitTyped(worker.BlockID, steer)
	if v := h.task("ENG-7"); v.Flag != "" || v.Group != "Working" {
		t.Fatalf("ENG-7 after the answer = %+v", v)
	}
	events, err := h.st.Events("ENG-7")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(events, func(e store.Event) bool { return e.Signal == steerSignal && e.Detail == steer }) {
		t.Fatalf("events %+v, want the answer as a steer", events)
	}
	if err := h.answer("ENG-7", "Decisions", "Monthly."); err == nil || err.Error() != "ENG-7 has no question for its Lead" {
		t.Fatalf("a second answer: err = %v", err)
	}
}

// PROD-PROJ-010, PROD-PROJ-011: lineup types a Worker's question only into an
// idle Lead with no question of its own for the user. The Lead's question
// about a Worker names the Worker, and the user's answer in the Lead's tab
// lets the next question through.
func TestAQuestionWaitsForTheLeadToBeIdle(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	lead, _ := h.runningTask()
	h.status(lead.BlockID, "working")
	if err := h.ask("ENG-7", "Bill monthly?"); err != nil {
		t.Fatal(err)
	}
	h.still("LEAD-1", lifecycle.Running)
	if got := h.rex.typedInto(lead.BlockID); len(got) != 0 {
		t.Fatalf("typed %q into a busy Lead", got)
	}
	h.status(lead.BlockID, "idle")
	h.waitTyped(lead.BlockID, "question ENG-7: Bill monthly?")

	if _, err := h.s.Handle(context.Background(), Request{Op: "ask", Task: "LEAD-1", About: "ENG-9", Text: "Monthly?"}); err == nil {
		t.Fatal("a question about a Task that is not on the Board passed")
	}
	if _, err := h.s.Handle(context.Background(), Request{Op: "ask", Task: "LEAD-1", About: "eng-7", Text: "Bill monthly or yearly?"}); err != nil {
		t.Fatal(err)
	}
	if v := h.task("LEAD-1"); v.Flag != "question" || v.About != "ENG-7" || v.Group != "Needs you" || v.Stage != "Running" {
		t.Fatalf("Lead after its question = %+v", v)
	}
	if v := h.task("ENG-7"); v.Flag != "asked Lead" {
		t.Fatalf("ENG-7 = %+v, want its question to wait for the Lead", v)
	}
	h.status(lead.BlockID, "working")
	if v := h.task("LEAD-1"); v.Flag != "" || v.About != "" {
		t.Fatalf("Lead after the user's answer = %+v", v)
	}
	if err := h.ask("LEAD-1", "Add an Issue for refunds?"); err != nil {
		t.Fatal(err)
	}
	if v := h.task("LEAD-1"); v.About != "" {
		t.Fatalf("a question of the plan names the Worker %s", v.About)
	}
}

// PROD-WORKER-007: a question for a Lead that stops running goes to the user.
func TestAQuestionForALeadThatStopsGoesToTheUser(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	lead, _ := h.runningTask()
	h.status(lead.BlockID, "working")
	h.ask("ENG-7", "Bill monthly?")
	if _, err := h.run(Request{Op: "run-stop", Text: "Billing"}); err != nil {
		t.Fatal(err)
	}
	h.waitFlag("ENG-7", "question", "Bill monthly?")
	if v := h.task("ENG-7"); v.Group != "Needs you" {
		t.Fatalf("ENG-7 = %+v", v)
	}
	if err := h.ask("ENG-7", "Bill yearly?"); err != nil {
		t.Fatal(err)
	}
	if v := h.task("ENG-7"); v.Flag != "question" {
		t.Fatalf("the ask of a stopped run = %+v, want a question for the user", v)
	}
}

// PROD-PROJ-012: a plan change stops no started Task, so an Issue that
// leaves the Project keeps its Task.
func TestAnIssueThatLeavesTheProjectKeepsItsTask(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.runningTask()
	h.setIssues(openIssue("ENG-8"))
	h.waitTask("ENG-8")
	if v := h.task("ENG-7"); v.Stage != "Working" || !v.Live {
		t.Fatalf("ENG-7 after it left the Project = %+v", v)
	}
}
