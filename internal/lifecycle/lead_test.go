package lifecycle

import (
	"reflect"
	"testing"
)

func leadIn(stage Stage) (*Board, *Task) {
	b := NewBoard(nil)
	t, _ := b.AddLead("LEAD-1")
	t.Stage = stage
	return b, t
}

// PROD-PROJ-002: a Lead starts in Shaping, and the build threshold does not
// count it (PROD-LIFE-003).
func TestALeadStartsInShapingOutsideTheBuildCount(t *testing.T) {
	b := NewBoard(Thresholds{ThresholdBuild: 1})
	b.Add("T", policy, false)
	task, effects := b.AddLead("LEAD-1")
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
