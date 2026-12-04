package lifecycle

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func reviewIn(stage Stage, queue string) (*Board, *Task) {
	b := NewBoard(Thresholds{ThresholdReview: 1})
	t, _, _ := b.AddReview("R", queue, policy, false)
	t.Stage = stage
	return b, t
}

func TestReviewTransitions(t *testing.T) {
	ended := []Effect{Cleanup{}}
	cases := []struct {
		name    string
		from    Stage
		signal  Signal
		to      Stage
		flag    Reason
		effects []Effect
		outcome Outcome
	}{
		{"done with findings", Reviewing, WorkerDone{ContractMet: true}, ReviewReady, "", nil, ""},
		{"done without findings", Reviewing, WorkerDone{ContractMet: false}, Reviewing, ReasonStopped, nil, ""},
		{"reviewed while reviewing", Reviewing, PRReviewed{}, Done, "", ended, OutcomeReviewed},
		{"reviewed when ready", ReviewReady, PRReviewed{}, Done, "", ended, OutcomeReviewed},
		{"merged while reviewing", Reviewing, PRMerged{}, Done, "", ended, OutcomeMerged},
		{"merged when ready", ReviewReady, PRMerged{}, Done, "", ended, OutcomeMerged},
		{"closed while reviewing", Reviewing, PRClosed{}, Done, "", ended, OutcomeClosed},
		{"closed when ready", ReviewReady, PRClosed{}, Done, "", ended, OutcomeClosed},
		{"tab closed while reviewing", Reviewing, TabClosed{}, Reviewing, ReasonTabClosed, nil, ""},
		{"tab closed when ready", ReviewReady, TabClosed{}, ReviewReady, "", nil, ""},
		{"worker exits when ready", ReviewReady, WorkerExited{Code: 0}, ReviewReady, "", nil, ""},
		{"worker fails when ready", ReviewReady, WorkerExited{Code: 1}, ReviewReady, "", nil, ""},
		{"user closes while reviewing", Reviewing, TaskClosed{}, Done, "", ended, OutcomeClosed},
		{"user closes when ready", ReviewReady, TaskClosed{}, Done, "", ended, OutcomeClosed},
		{"user skips while reviewing", Reviewing, TaskClosed{Skipped: true}, Done, "", ended, OutcomeSkipped},
		{"user skips when ready", ReviewReady, TaskClosed{Skipped: true}, Done, "", ended, OutcomeSkipped},
		{"rerun the review", ReviewReady, Rerun{Reviewing}, Reviewing, "", []Effect{PromptWorker{Reviewing}}, ""},
		{"blocked when ready", ReviewReady, WorkerStatus{State: "blocked", Kind: "permission"}, ReviewReady, ReasonPermission, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, task := reviewIn(c.from, "")
			effects, err := b.Apply("R", c.signal)
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if task.Stage != c.to || task.Flag != c.flag || task.Outcome != c.outcome {
				t.Errorf("stage %s flag %q outcome %q, want %s %q %q", task.Stage, task.Flag, task.Outcome, c.to, c.flag, c.outcome)
			}
			if !reflect.DeepEqual(effects, c.effects) {
				t.Errorf("effects = %#v, want %#v", effects, c.effects)
			}
		})
	}
}

// refusesReview reports whether the Board refuses a review Task of the queue,
// with no yes, at the review threshold and holds nothing new.
func refusesReview(b *Board, id, queue string) bool {
	task, effects, err := b.AddReview(id, queue, policy, false)
	_, held := b.Tasks[id]
	var over *OverThresholdError
	return errors.As(err, &over) && over.Kind == ThresholdReview && task == nil && effects == nil && !held
}

// PROD-REVIEW-004: a review past the threshold starts only with the user's
// yes, and a review that the user asked for counts as a queue's review does.
func TestAReviewPastTheReviewThresholdStartsOnlyWithAYes(t *testing.T) {
	b := NewBoard(Thresholds{ThresholdReview: 1})
	first, effects, err := b.AddReview("R-1", "platform", policy, false)
	if err != nil || first.Stage != Reviewing || first.Kind != KindReview || !reflect.DeepEqual(effects, []Effect{PromptWorker{Reviewing}}) {
		t.Fatalf("first add: task %+v, effects %#v, err %v", first, effects, err)
	}
	for _, queue := range []string{"platform", ""} {
		if !refusesReview(b, "R-2", queue) {
			t.Fatalf("a review of queue %q past the threshold started with no yes", queue)
		}
	}
	asked, effects, err := b.AddReview("R-3", "", policy, true)
	if err != nil || asked.Stage != Reviewing || !reflect.DeepEqual(effects, []Effect{PromptWorker{Reviewing}}) || b.Count(ThresholdReview) != 2 {
		t.Fatalf("a review with the user's yes: %+v effects %#v err %v, review %d", asked, effects, err, b.Count(ThresholdReview))
	}
	b.Apply("R-1", PRReviewed{})
	if !refusesReview(b, "R-2", "platform") {
		t.Fatal("a queue review started while the user's review holds the threshold")
	}
	b.Apply("R-3", PRReviewed{})
	if second, _, err := b.AddReview("R-2", "platform", policy, false); err != nil || second.Stage != Reviewing {
		t.Fatalf("add after the count dropped: %+v err %v", second, err)
	}
}

// ARCH-REVIEW-002: one count holds the reviews of every queue and of the user.
func TestTheReviewThresholdCountsEveryQueue(t *testing.T) {
	b := NewBoard(Thresholds{ThresholdReview: 2})
	a, _, _ := b.AddReview("R-1", "first", policy, false)
	c, _, _ := b.AddReview("R-2", "", policy, false)
	if c == nil || b.Count(ThresholdReview) != 2 {
		t.Fatalf("a review with no queue: %+v, review %d, want 2", c, b.Count(ThresholdReview))
	}
	if !refusesReview(b, "R-3", "second") {
		t.Fatal("a review past the threshold started")
	}
	b.Apply("R-1", PRReviewed{})
	if a.Stage != Done {
		t.Fatalf("R-1 stage %s, want Done", a.Stage)
	}
	if full, _, err := b.AddReview("R-3", "second", policy, false); err != nil || full.Stage != Reviewing || c.Stage != Reviewing {
		t.Fatalf("add after the count dropped: %+v err %v", full, err)
	}
}

// The user can reopen a closed Review ready Worker, so the Task still counts
// while it has no Worker.
func TestAReviewReadyTaskCountsWithoutItsWorker(t *testing.T) {
	b := NewBoard(Thresholds{ThresholdReview: 1})
	ready, _, _ := b.AddReview("R-1", "platform", policy, false)
	b.Apply("R-1", WorkerDone{ContractMet: true})
	for _, s := range []Signal{TabClosed{}, WorkerExited{Code: 0}, WorkerExited{Code: 130}} {
		if effects, err := b.Apply("R-1", s); err != nil || effects != nil {
			t.Fatalf("%s: effects %v err %v", s.Name(), effects, err)
		}
		if ready.Stage != ReviewReady || ready.Group() != GroupNeedsYou || b.Count(ThresholdReview) != 1 {
			t.Fatalf("%s: stage %s group %s, review %d", s.Name(), ready.Stage, ready.Group(), b.Count(ThresholdReview))
		}
	}
	if !refusesReview(b, "R-2", "platform") {
		t.Fatal("a review started at the threshold")
	}
}

func TestReviewsNeverCountTowardBuild(t *testing.T) {
	b := NewBoard(Thresholds{ThresholdBuild: 1})
	b.Add("B-1", policy, false)
	for _, queue := range []string{"", "platform"} {
		review, _, err := b.AddReview("R-"+queue, queue, policy, false)
		if err != nil || review.Stage != Reviewing {
			t.Fatalf("review add at the build threshold: %+v err %v", review, err)
		}
	}
	if b.Count(ThresholdBuild) != 1 || b.Count(ThresholdReview) != 2 {
		t.Fatalf("build %d review %d, want the build Task and both reviews", b.Count(ThresholdBuild), b.Count(ThresholdReview))
	}
}

func TestEachKindRerunsOnlyItsOwnStages(t *testing.T) {
	cases := []struct {
		name  string
		kind  Kind
		stage Stage
		rerun Stage
	}{
		{"review into Working", KindReview, Reviewing, Working},
		{"review into CI debug", KindReview, ReviewReady, CIDebug},
		{"review into Responding", KindReview, Reviewing, Responding},
		{"build into Reviewing", KindBuild, CIRunning, Reviewing},
	}
	for _, c := range cases {
		b := NewBoard(nil)
		task, _, _ := b.Add("T", policy, false)
		task.Kind, task.Stage = c.kind, c.stage
		_, err := b.Apply("T", Rerun{c.rerun})
		var na *NotAllowedError
		if !errors.As(err, &na) || task.Stage != c.stage {
			t.Errorf("%s: stage %s err %v, want NotAllowedError", c.name, task.Stage, err)
		}
	}
}

func TestReviewTasksIgnoreBuildSignals(t *testing.T) {
	for _, stage := range []Stage{Reviewing, ReviewReady} {
		for _, s := range []Signal{PROpen{}, Pushed{}, failedCI, approved, needsReview, conflict, PRSeen{PRFacts{Draft: true}},
			ReviewCommented{}, ReviewChangesRequested{}, ReviewAdditionalAuthors{}} {
			b, task := reviewIn(stage, "")
			effects, err := b.Apply("R", s)
			if err != nil || effects != nil || task.Stage != stage {
				t.Errorf("%s in %s: stage %s effects %v err %v", s.Name(), stage, task.Stage, effects, err)
			}
		}
		b, task := reviewIn(stage, "")
		if _, err := b.Apply("R", PRMerge{}); err == nil || task.Stage != stage {
			t.Errorf("merge of a reviewed PR in %s: stage %s err %v", stage, task.Stage, err)
		}
	}
}

func TestBuildTasksIgnoreReviewSignals(t *testing.T) {
	for _, s := range []Signal{PRReviewed{}, PRClosed{}} {
		b, task := taskIn(InReview)
		if effects, err := b.Apply("T", s); err != nil || effects != nil || task.Stage != InReview {
			t.Errorf("%s: stage %s effects %v err %v", s.Name(), task.Stage, effects, err)
		}
	}
}

// A Record from before review Tasks has no kind, and it must load as a build Task.
func TestATaskSavesItsKindAndOldTasksAreBuilds(t *testing.T) {
	var old Task
	if err := json.Unmarshal([]byte(`{"id":"ENG-1","stage":"working"}`), &old); err != nil || old.Kind != KindBuild {
		t.Fatalf("old task kind %s err %v", old.Kind, err)
	}
	_, review := reviewIn(ReviewReady, "q")
	raw, _ := json.Marshal(review)
	var back Task
	if err := json.Unmarshal(raw, &back); err != nil || back.Kind != KindReview || back.Queue != "q" || back.Stage != ReviewReady {
		t.Fatalf("saved %s, loaded %+v, err %v", raw, back, err)
	}
}
