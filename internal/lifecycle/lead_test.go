package lifecycle

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func leadIn(stage Stage) (*Board, *Task) {
	b := NewBoard(nil)
	t, _, _ := b.AddLead("LEAD-1", false)
	t.Stage = stage
	return b, t
}

// PROD-PROJ-002: a Lead starts in Shaping, and the build threshold does not
// count it (PROD-LIFE-003).
func TestALeadStartsInShapingOutsideTheBuildCount(t *testing.T) {
	b := NewBoard(Thresholds{ThresholdBuild: 1})
	b.Add("T", policy, false)
	task, effects, err := b.AddLead("LEAD-1", false)
	if err != nil {
		t.Fatal(err)
	}
	if task.Kind != KindLead || task.Stage != Shaping || task.Group() != GroupWorking {
		t.Fatalf("task %+v in group %s, want a lead in Shaping in Working", task, task.Group())
	}
	if want := []Effect{PromptWorker{Shaping}}; !reflect.DeepEqual(effects, want) {
		t.Fatalf("effects %#v, want %#v", effects, want)
	}
	if n := b.Count(ThresholdBuild); n != 1 {
		t.Fatalf("build %d, want only the build Task", n)
	}
	if _, _, err := b.Add("T2", policy, false); !overThreshold(err, ThresholdBuild) {
		t.Fatalf("add past the build threshold = %v, want over threshold", err)
	}
}

// PROD-LIFE-003: projects counts the started Leads. A Lead at the threshold
// asks first, and the ask leaves the Board as it was. The yes starts it, and
// a Lead's close frees its count.
func TestTheProjectsThresholdCountsTheStartedLeads(t *testing.T) {
	b := NewBoard(Thresholds{ThresholdProjects: 1})
	b.Add("T", policy, false)
	if _, _, err := b.AddLead("LEAD-1", false); err != nil {
		t.Fatal(err)
	}
	if n := b.Count(ThresholdProjects); n != 1 {
		t.Fatalf("projects %d, want only the Lead", n)
	}
	_, _, err := b.AddLead("LEAD-2", false)
	var over *OverThresholdError
	if !errors.As(err, &over) || err.Error() != "over threshold: projects 1/1" || over.Question() != "2 Projects, threshold 1. Start anyway?" {
		t.Fatalf("a Lead at the threshold: err = %v, want over threshold: projects 1/1", err)
	}
	if _, ok := b.Tasks["LEAD-2"]; ok || len(b.Tasks) != 2 {
		t.Fatalf("the refused Lead left %d Tasks", len(b.Tasks))
	}
	if _, _, err := b.AddLead("LEAD-2", true); err != nil {
		t.Fatalf("a Lead with the yes: %v", err)
	}
	if n := b.Count(ThresholdProjects); n != 2 {
		t.Fatalf("projects %d after the yes, want 2", n)
	}
	b.Apply("LEAD-1", TaskClosed{})
	if n := b.Count(ThresholdProjects); n != 1 {
		t.Fatalf("projects %d after a close, want 1", n)
	}
}

// PROD-PROJ-006, PROD-PROJ-018.
func TestLeadTransitions(t *testing.T) {
	cases := []struct {
		name    string
		from    Stage
		signal  Signal
		to      Stage
		flag    Reason
		effects []Effect
	}{
		{"the Brief and the split move it to Split ready", Shaping, WorkerDone{ContractMet: true}, SplitReady, "", nil},
		{"a stop without them flags it", Shaping, WorkerDone{Detail: "which Repo?"}, Shaping, ReasonStopped, nil},
		{"a rerun shapes again", SplitReady, Rerun{Shaping}, Shaping, "", []Effect{PromptWorker{Shaping}}},
		{"a close ends it and writes nothing to the Tracker", Shaping, TaskClosed{}, Done, "", []Effect{Cleanup{}}},
		{"a close in Split ready ends it", SplitReady, TaskClosed{}, Done, "", []Effect{Cleanup{}}},
		{"a merge does not end a Lead", Shaping, PRMerged{}, Shaping, "", nil},
		{"a PR signal does not move a Lead", SplitReady, PRSeen{PRFacts{Head: "h"}}, SplitReady, "", nil},
		{"a closed tab in Split ready sets no flag", SplitReady, TabClosed{}, SplitReady, "", nil},
		{"a closed tab in Shaping flags it", Shaping, TabClosed{}, Shaping, ReasonTabClosed, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, task := leadIn(c.from)
			effects, err := b.Apply(task.ID, c.signal)
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if task.Stage != c.to || task.Flag != c.flag {
				t.Errorf("stage %s flag %q, want %s and %q", task.Stage, task.Flag, c.to, c.flag)
			}
			if !reflect.DeepEqual(effects, c.effects) {
				t.Errorf("effects = %#v, want %#v", effects, c.effects)
			}
		})
	}
}

// PROD-PROJ-006: the user owns Split ready, so it shows in Needs you.
func TestSplitReadyNeedsTheUser(t *testing.T) {
	_, task := leadIn(SplitReady)
	if task.Group() != GroupNeedsYou || SplitReady.Agent() || !Shaping.Agent() {
		t.Fatalf("Split ready in %s, agent %v; Shaping agent %v", task.Group(), SplitReady.Agent(), Shaping.Agent())
	}
}

func TestALeadRerunsOnlyShaping(t *testing.T) {
	for _, s := range []Stage{Working, Reviewing, Verifying} {
		b, task := leadIn(Shaping)
		if _, err := b.Apply(task.ID, Rerun{s}); err == nil {
			t.Errorf("a Lead took a rerun of %s", s)
		}
	}
	if !KindLead.FirstStage().StartsWorker() || KindLead.FirstStage() != Shaping {
		t.Fatalf("first stage %s", KindLead.FirstStage())
	}
}

// PROD-PROJ-007, PROD-PROJ-008: the run moves a Lead from Split ready to
// Running, and a second run changes nothing. The stop moves it back to Split
// ready. Each fails in any other Stage, so the user learns why.
func TestRunAndStopMoveALead(t *testing.T) {
	cases := []struct {
		name   string
		from   Stage
		signal Signal
		to     Stage
		err    string
	}{
		{"a run of Split ready starts the run", SplitReady, RunProject{}, Running, ""},
		{"a second run changes nothing", Running, RunProject{}, Running, ""},
		{"a run of Shaping fails", Shaping, RunProject{}, Shaping, "run is not allowed in Shaping"},
		{"a run of Project done fails", ProjectDone, RunProject{}, ProjectDone, "run is not allowed in Project done"},
		{"a stop moves it back to Split ready", Running, StopRun{}, SplitReady, ""},
		{"a stop of Split ready fails", SplitReady, StopRun{}, SplitReady, "run-stop is not allowed in Split ready"},
		{"a stop of Shaping fails", Shaping, StopRun{}, Shaping, "run-stop is not allowed in Shaping"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, task := leadIn(c.from)
			effects, err := b.Apply(task.ID, c.signal)
			if got := fmt.Sprint(err); c.err == "" && err != nil || c.err != "" && !strings.Contains(got, c.err) {
				t.Fatalf("err = %v, want %q", err, c.err)
			}
			if task.Stage != c.to || len(effects) != 0 {
				t.Errorf("stage %s effects %#v, want %s and none", task.Stage, effects, c.to)
			}
		})
	}
	for _, s := range []Signal{RunProject{}, StopRun{}} {
		b := NewBoard(nil)
		task, _, _ := b.Add("ENG-1", policy, false)
		if _, err := b.Apply(task.ID, s); err == nil {
			t.Errorf("a build Task took %s", s.Name())
		}
	}
}

// PROD-PROJ-006: Lineup owns Running, so a Lead there waits, and the user
// owns Project done.
func TestRunningWaitsAndProjectDoneNeedsTheUser(t *testing.T) {
	_, running := leadIn(Running)
	_, done := leadIn(ProjectDone)
	if running.Group() != GroupWaiting || done.Group() != GroupNeedsYou {
		t.Fatalf("Running in %s, Project done in %s", running.Group(), done.Group())
	}
	if Running.Agent() || ProjectDone.Agent() || !Running.NeedsWorker() || ProjectDone.NeedsWorker() {
		t.Fatalf("Running agent %v needs worker %v; Project done agent %v needs worker %v",
			Running.Agent(), Running.NeedsWorker(), ProjectDone.Agent(), ProjectDone.NeedsWorker())
	}
}

// PROD-PROJ-007, PROD-LIFE-022, PROD-LIFE-023: the facts of each run step set
// the Lead's run flag. A closed dependency comes before a wait at the
// threshold, and the flag clears when its cause goes.
func TestRunSeenSetsAndClearsTheRunFlag(t *testing.T) {
	closed := "ENG-7 closed with no merge: ENG-9 waits"
	waits := "build 5/5: ENG-9 waits"
	steps := []struct {
		seen   RunSeen
		flag   Reason
		detail string
	}{
		{RunSeen{}, "", ""},
		{RunSeen{Waits: waits}, ReasonThreshold, waits},
		{RunSeen{Waits: waits}, ReasonThreshold, waits},
		{RunSeen{Closed: closed, Waits: waits}, ReasonDependencyClosed, closed},
		{RunSeen{Closed: closed}, ReasonDependencyClosed, closed},
		{RunSeen{Waits: waits}, ReasonThreshold, waits},
		{RunSeen{}, "", ""},
	}
	b, task := leadIn(Running)
	for i, s := range steps {
		effects, err := b.Apply(task.ID, s.seen)
		if err != nil || len(effects) != 0 {
			t.Fatalf("step %d: effects %#v err %v", i, effects, err)
		}
		if task.Stage != Running || task.Flag != s.flag || task.FlagDetail != s.detail {
			t.Fatalf("step %d: stage %s flag %q %q, want Running and %q %q", i, task.Stage, task.Flag, task.FlagDetail, s.flag, s.detail)
		}
	}
}

// PROD-LIFE-014: a run flag never replaces a flag that the Lead's Worker or
// tab set, and a question replaces a run flag.
func TestARunFlagGivesWayToTheWorkersFlags(t *testing.T) {
	for _, r := range []Reason{ReasonTabClosed, ReasonQuestion, ReasonStopped} {
		b, task := leadIn(Running)
		task.Flag, task.FlagDetail = r, "the Worker's"
		b.Apply(task.ID, RunSeen{Closed: "ENG-7 closed with no merge: ENG-9 waits"})
		b.Apply(task.ID, RunSeen{})
		if task.Flag != r || task.FlagDetail != "the Worker's" {
			t.Errorf("%s: flag %q %q after run steps", r, task.Flag, task.FlagDetail)
		}
	}
	b, task := leadIn(Running)
	b.Apply(task.ID, RunSeen{Waits: "build 5/5: ENG-9 waits"})
	b.Apply(task.ID, WorkerStatus{State: "blocked", Kind: "question", Detail: "which Repo?"})
	if task.Flag != ReasonQuestion {
		t.Fatalf("a question in Running: flag %q", task.Flag)
	}
}

// PROD-PROJ-008: the stop and the run drop a run flag and keep any other.
func TestRunAndStopDropOnlyTheRunFlag(t *testing.T) {
	b, task := leadIn(Running)
	b.Apply(task.ID, RunSeen{Waits: "build 5/5: ENG-9 waits"})
	b.Apply(task.ID, StopRun{})
	if task.Stage != SplitReady || task.Flag != "" {
		t.Fatalf("after the stop: stage %s flag %q", task.Stage, task.Flag)
	}
	task.Flag = ReasonQuestion
	b.Apply(task.ID, RunProject{})
	if task.Stage != Running || task.Flag != ReasonQuestion {
		t.Fatalf("after the run: stage %s flag %q, want Running and the question", task.Stage, task.Flag)
	}
}

// PROD-PROJ-008, PROD-LIFE-015: the Lead answers for a running Project, so a
// lost tab in Running flags it, in place of a run flag. The next run step
// sets the run flag again once the tab is back.
func TestALostTabInRunningFlagsTheLead(t *testing.T) {
	b, task := leadIn(Running)
	waits := RunSeen{Waits: "build 5/5: ENG-9 waits"}
	b.Apply(task.ID, waits)
	b.Apply(task.ID, TabClosed{})
	if task.Stage != Running || task.Flag != ReasonTabClosed {
		t.Fatalf("stage %s flag %q, want Running and tab closed", task.Stage, task.Flag)
	}
	b.Apply(task.ID, waits)
	if task.Flag != ReasonTabClosed {
		t.Fatalf("a run step replaced tab closed with %q", task.Flag)
	}
	b.Apply(task.ID, TabOpened{})
	if task.Flag != "" {
		t.Fatalf("the restored tab left flag %q", task.Flag)
	}
	b.Apply(task.ID, waits)
	if task.Flag != ReasonThreshold {
		t.Fatalf("the step after the restore set flag %q, want threshold", task.Flag)
	}
	b, task = leadIn(ProjectDone)
	b.Apply(task.ID, TabClosed{})
	if task.Flag != "" {
		t.Fatalf("a lost tab in Project done set flag %q", task.Flag)
	}
}

// PROD-PROJ-014: a done Project moves the Lead to Project done, where its
// Worker writes the summary. A repeat changes nothing.
func TestADoneProjectMovesTheLeadToProjectDone(t *testing.T) {
	b, task := leadIn(Running)
	b.Apply(task.ID, RunSeen{Waits: "build 5/5: ENG-9 waits"})
	effects, err := b.Apply(task.ID, RunSeen{Done: true})
	if err != nil || task.Stage != ProjectDone || task.Flag != "" {
		t.Fatalf("stage %s flag %q err %v, want Project done and no flag", task.Stage, task.Flag, err)
	}
	if want := []Effect{PromptWorker{ProjectDone}}; !reflect.DeepEqual(effects, want) {
		t.Fatalf("effects %#v, want %#v", effects, want)
	}
	for _, s := range []Signal{RunSeen{Done: true}, RunSeen{Waits: "build 5/5: ENG-9 waits"}} {
		if effects, _ := b.Apply(task.ID, s); len(effects) != 0 || task.Stage != ProjectDone || task.Flag != "" {
			t.Fatalf("%#v in Project done: effects %#v stage %s flag %q", s, effects, task.Stage, task.Flag)
		}
	}
	for _, st := range []Stage{Shaping, SplitReady} {
		b, task := leadIn(st)
		if effects, _ := b.Apply(task.ID, RunSeen{Done: true}); len(effects) != 0 || task.Stage != st {
			t.Errorf("RunSeen in %s: effects %#v stage %s", st, effects, task.Stage)
		}
	}
}

// PROD-PROJ-014: only the user's close in Project done completes the
// Project in the Tracker.
func TestOnlyACloseInProjectDoneCompletesTheProject(t *testing.T) {
	for _, st := range []Stage{Shaping, SplitReady, Running, ProjectDone} {
		b, task := leadIn(st)
		effects, err := b.Apply(task.ID, TaskClosed{})
		want := []Effect{Cleanup{}}
		if st == ProjectDone {
			want = append(want, CompleteProject{})
		}
		if err != nil || task.Stage != Done || task.Outcome != OutcomeClosed || !reflect.DeepEqual(effects, want) {
			t.Errorf("close in %s: stage %s outcome %q effects %#v err %v, want Done closed %#v", st, task.Stage, task.Outcome, effects, err, want)
		}
	}
}
