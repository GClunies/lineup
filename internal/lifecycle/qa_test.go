package lifecycle

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

var (
	qaNow      = time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	qaDeadline = qaNow.Add(48 * time.Hour)
)

func qaIn(stage Stage) (*Board, *Task) {
	b := NewBoard(nil)
	t := b.AddQA("QA-T", policy, qaNow, qaDeadline)
	t.Stage = stage
	return b, t
}

func TestAQATaskStartsInQAWaitingDueNow(t *testing.T) {
	b, task := qaIn(QAWaiting)
	if task.Kind != KindQA || task.NextCheck != qaNow || task.Deadline != qaDeadline || b.Count(ThresholdQA) != 0 {
		t.Fatalf("task %+v, qa %d", task, b.Count(ThresholdQA))
	}
}

// PROD-QA-005, PROD-QA-008, PROD-QA-009, PROD-QA-010, PROD-QA-012.
func TestQATransitions(t *testing.T) {
	ended := []Effect{TrackerStatus{"qa_passed"}, Cleanup{WhenIdle: true}}
	cases := []struct {
		name    string
		from    Stage
		signal  Signal
		to      Stage
		effects []Effect
		outcome Outcome
		verdict string
	}{
		{"a due check starts the Worker", QAWaiting, QADue{}, Verifying, []Effect{PromptWorker{Verifying}}, "", ""},
		{"a due check in Verifying changes nothing", Verifying, QADue{}, Verifying, nil, "", ""},
		{"a wait goes back to QA waiting", Verifying, QAWait{Until: qaNow.Add(time.Hour), Reason: "the DAG has not run"}, QAWaiting, nil, "", "the DAG has not run"},
		{"a pass ends the Task and tells the Tracker", Verifying, QAPass{Summary: "1 row each"}, Done, ended, OutcomePassed, "1 row each"},
		{"a fail waits for the user", Verifying, QAFail{Findings: "3 duplicates"}, QAFailed, nil, "", "3 duplicates"},
		{"a steered Worker can pass in QA waiting", QAWaiting, QAPass{Summary: "ok"}, Done, ended, OutcomePassed, "ok"},
		{"a steered Worker can wait in QA failed", QAFailed, QAWait{Until: qaNow}, QAWaiting, nil, "", ""},
		{"the deadline fails the wait", QAWaiting, QAExpired{Detail: "no verdict after 48h"}, QAFailed, nil, "", "no verdict after 48h"},
		{"the deadline does not stop a check", Verifying, QAExpired{Detail: "no verdict after 48h"}, Verifying, nil, "", ""},
		{"accept ends the Task as a pass", QAFailed, QAAccept{}, Done, ended, OutcomeAccepted, ""},
		{"a fix Issue ends the Task", QAFailed, QAFixFiled{Issue: "ENG-13"}, Done, []Effect{Cleanup{WhenIdle: true}}, OutcomeFixFiled, "fix filed: ENG-13"},
		{"check again starts the Worker", QAFailed, QARecheck{Deadline: qaDeadline.Add(time.Hour)}, Verifying, []Effect{PromptWorker{Verifying}}, "", ""},
		{"a rerun starts a check at once", QAWaiting, Rerun{Verifying}, Verifying, []Effect{PromptWorker{Verifying}}, "", ""},
		{"a close writes nothing to the Tracker", QAWaiting, TaskClosed{}, Done, []Effect{Cleanup{}}, OutcomeClosed, ""},
		{"a merge of the PR does not end a QA Task", QAWaiting, PRMerged{}, QAWaiting, nil, "", ""},
		{"a closed PR does not flag a QA Task", QAWaiting, PRClosed{Number: 5}, QAWaiting, nil, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, task := qaIn(c.from)
			effects, err := b.Apply(task.ID, c.signal)
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if task.Stage != c.to || task.Outcome != c.outcome || task.Verdict != c.verdict || task.Flag != "" {
				t.Errorf("stage %s, outcome %q, verdict %q, flag %q; want %s, %q, %q, no flag", task.Stage, task.Outcome, task.Verdict, task.Flag, c.to, c.outcome, c.verdict)
			}
			if !reflect.DeepEqual(effects, c.effects) {
				t.Errorf("effects = %#v, want %#v", effects, c.effects)
			}
		})
	}
}

func TestAWaitNeverPassesTheDeadline(t *testing.T) {
	b, task := qaIn(Verifying)
	b.Apply(task.ID, QAWait{Until: qaDeadline.Add(time.Hour)})
	if task.NextCheck != qaDeadline {
		t.Fatalf("next check %v, want the deadline %v", task.NextCheck, qaDeadline)
	}
}

func TestCheckAgainSetsTheNewDeadline(t *testing.T) {
	b, task := qaIn(QAFailed)
	later := qaDeadline.Add(24 * time.Hour)
	b.Apply(task.ID, QARecheck{Deadline: later})
	if task.Deadline != later {
		t.Fatalf("deadline %v, want %v", task.Deadline, later)
	}
}

// PROD-QA-005: a done with no verdict is a missing contract result.
func TestADoneInVerifyingWithNoVerdictStops(t *testing.T) {
	b, task := qaIn(Verifying)
	b.Apply(task.ID, WorkerDone{Detail: "I looked"})
	if task.Stage != Verifying || task.Flag != ReasonStopped {
		t.Fatalf("stage %s flag %q, want Verifying and stopped", task.Stage, task.Flag)
	}
}

// PROD-QA-006: a lost tab shows only when a check needs the Worker.
func TestALostTabInQAWaitingSetsNoFlag(t *testing.T) {
	b, task := qaIn(QAWaiting)
	b.Apply(task.ID, TabClosed{})
	if task.Flag != "" {
		t.Fatalf("flag %q, want none", task.Flag)
	}
	b.Apply(task.ID, QADue{})
	b.Apply(task.ID, TabClosed{Waits: true})
	if task.Stage != Verifying || task.Flag != ReasonTabClosed {
		t.Fatalf("stage %s flag %q, want Verifying and tab closed", task.Stage, task.Flag)
	}
}

func TestAFlaggedQATaskStartsNoCheck(t *testing.T) {
	b, task := qaIn(QAWaiting)
	b.Apply(task.ID, WorkerStatus{State: "blocked", Kind: "question", Detail: "which table?"})
	if effects, err := b.Apply(task.ID, QADue{}); err != nil || effects != nil || task.Stage != QAWaiting {
		t.Fatalf("effects %v err %v stage %s, want nothing", effects, err, task.Stage)
	}
}

// PROD-QA-007: a check that comes due past the qa threshold waits with the
// flag threshold and the count. A second qa-due changes nothing, and the
// user's rerun starts the check past the threshold.
func TestTheQAThresholdHoldsADueCheck(t *testing.T) {
	b := NewBoard(Thresholds{ThresholdQA: 1})
	first := b.AddQA("QA-A", policy, qaNow, qaDeadline)
	second := b.AddQA("QA-B", policy, qaNow, qaDeadline)
	if _, err := b.Apply(first.ID, QADue{}); err != nil {
		t.Fatal(err)
	}
	effects, err := b.Apply(second.ID, QADue{})
	if err != nil || effects != nil || second.Stage != QAWaiting || second.Flag != ReasonThreshold || second.FlagDetail != "qa 1/1" || second.Group() != GroupNeedsYou {
		t.Fatalf("effects %v err %v, task %+v, want QA waiting with the flag threshold: qa 1/1", effects, err, second)
	}
	held := *second
	if effects, err := b.Apply(second.ID, QADue{}); err != nil || effects != nil || !reflect.DeepEqual(*second, held) {
		t.Fatalf("a second qa-due changed %+v to %+v, effects %v err %v", held, *second, effects, err)
	}
	effects, err = b.Apply(second.ID, Rerun{Verifying})
	if err != nil || second.Stage != Verifying || second.Flag != "" || !reflect.DeepEqual(effects, []Effect{PromptWorker{Verifying}}) {
		t.Fatalf("the user's rerun: effects %v err %v, stage %s flag %q, want Verifying with no flag", effects, err, second.Stage, second.Flag)
	}
}

// PROD-LIFE-014: the flag threshold stays through the Worker's own Signals,
// and the next qa-due after the count drops starts the check and clears it.
func TestAHeldCheckStartsWhenTheQACountDrops(t *testing.T) {
	b := NewBoard(Thresholds{ThresholdQA: 1})
	first := b.AddQA("QA-A", policy, qaNow, qaDeadline)
	second := b.AddQA("QA-B", policy, qaNow, qaDeadline)
	b.Apply(first.ID, QADue{})
	b.Apply(second.ID, QADue{})
	for _, s := range []Signal{WorkerStatus{State: "working"}, TabOpened{}, TabClosed{}, WorkerExited{Code: 0}} {
		if b.Apply(second.ID, s); second.Flag != ReasonThreshold {
			t.Fatalf("%s: flag %q, want threshold", s.Name(), second.Flag)
		}
	}
	b.Apply(first.ID, QAFail{Findings: "the column is empty"})
	effects, err := b.Apply(second.ID, QADue{})
	if err != nil || second.Stage != Verifying || second.Flag != "" || !reflect.DeepEqual(effects, []Effect{PromptWorker{Verifying}}) {
		t.Fatalf("effects %v err %v, stage %s flag %q, want the check started", effects, err, second.Stage, second.Flag)
	}
}

func TestNoQAThresholdHoldsNoCheck(t *testing.T) {
	b := NewBoard(nil)
	for _, id := range []string{"QA-A", "QA-B", "QA-C"} {
		b.AddQA(id, policy, qaNow, qaDeadline)
		if _, err := b.Apply(id, QADue{}); err != nil {
			t.Fatal(err)
		}
	}
	if b.Count(ThresholdQA) != 3 {
		t.Fatalf("qa %d, want 3", b.Count(ThresholdQA))
	}
}

func TestQAVerdictsAndChoicesRefuseOtherStages(t *testing.T) {
	cases := []struct {
		name   string
		task   func() (*Board, *Task)
		signal Signal
	}{
		{"a pass on a build Task", func() (*Board, *Task) { return taskIn(Working) }, QAPass{}},
		{"a wait on a Done QA Task", func() (*Board, *Task) { return qaIn(Done) }, QAWait{}},
		{"an accept in Verifying", func() (*Board, *Task) { return qaIn(Verifying) }, QAAccept{}},
		{"a fix in QA waiting", func() (*Board, *Task) { return qaIn(QAWaiting) }, QAFixFiled{Issue: "ENG-13"}},
		{"check again in Verifying", func() (*Board, *Task) { return qaIn(Verifying) }, QARecheck{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, task := c.task()
			var na *NotAllowedError
			if _, err := b.Apply(task.ID, c.signal); !errors.As(err, &na) {
				t.Fatalf("err %v, want NotAllowedError", err)
			}
		})
	}
}
