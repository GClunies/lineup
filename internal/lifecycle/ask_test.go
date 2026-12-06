package lifecycle

import "testing"

// PROD-PROJ-010: a run Task's question to its Lead shows asked Lead in the
// Waiting group. A stop with no contract output keeps it, and the Lead's
// answer clears it.
func TestAQuestionToTheLeadWaitsInWaiting(t *testing.T) {
	b := NewBoard(nil)
	task, _, _ := b.Add("ENG-7", policy, false)
	if _, err := b.Apply("ENG-7", AskedLead{Question: "Bill monthly?"}); err != nil {
		t.Fatal(err)
	}
	if task.Flag != ReasonAskedLead || task.FlagDetail != "Bill monthly?" || task.Group() != GroupWaiting {
		t.Fatalf("task %+v in %s, want asked Lead in Waiting", task, task.Group())
	}
	b.Apply("ENG-7", WorkerDone{})
	if task.Flag != ReasonAskedLead || task.Stage != Working {
		t.Fatalf("a stop while the Lead answers left %+v", task)
	}
	b.Apply("ENG-7", LeadAnswered{})
	if task.Flag != "" || task.Group() != GroupWorking {
		t.Fatalf("task %+v in %s after the answer, want Working with no flag", task, task.Group())
	}
}

// The Worker's own return to working clears the question, as the user's
// answer in its tab does, and a lost tab replaces it.
func TestAQuestionToTheLeadGivesWayToTheWorkerAndTheTab(t *testing.T) {
	b := NewBoard(nil)
	task, _, _ := b.Add("ENG-7", policy, false)
	b.Apply("ENG-7", AskedLead{Question: "q"})
	b.Apply("ENG-7", WorkerStatus{State: "working"})
	if task.Flag != "" {
		t.Fatalf("working left the flag %q", task.Flag)
	}
	b.Apply("ENG-7", AskedLead{Question: "q"})
	b.Apply("ENG-7", TabClosed{})
	if task.Flag != ReasonTabClosed || task.Group() != GroupNeedsYou {
		t.Fatalf("a lost tab left %+v", task)
	}
}

// Only a build Task asks its Lead, and a flag that holds without the Worker
// stays. A LeadAnswered with no question changes nothing.
func TestOnlyAnOpenBuildTaskAsksItsLead(t *testing.T) {
	_, lead := leadIn(Running)
	b := &Board{Tasks: map[string]*Task{"LEAD-1": lead}}
	b.Apply("LEAD-1", AskedLead{Question: "q"})
	if lead.Flag != "" {
		t.Fatalf("a Lead got the flag %q", lead.Flag)
	}
	b = NewBoard(nil)
	task, _, _ := b.Add("ENG-7", policy, false)
	task.flag(ReasonBudgetSpent, "CI debug")
	b.Apply("ENG-7", AskedLead{Question: "q"})
	b.Apply("ENG-7", LeadAnswered{})
	if task.Flag != ReasonBudgetSpent {
		t.Fatalf("flag %q, want budget spent", task.Flag)
	}
}
