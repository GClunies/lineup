package lifecycle

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func seen(f PRFacts) Signal { return PRSeen{f} }

var anySignal = rapid.OneOf(rapid.SampledFrom([]Signal{
	PRMerge{}, TaskClosed{}, TaskClosed{Skipped: true},
	Rerun{Working}, Rerun{CIDebug}, Rerun{Responding}, Rerun{Reviewing},
	WorkerDone{ContractMet: true}, WorkerDone{ContractMet: false},
	WorkerStatus{State: "working"}, WorkerStatus{State: "blocked", Kind: "permission"}, WorkerStatus{State: "error"},
	WorkerExited{Code: 0}, WorkerExited{Code: 1}, SetupFailed{},
	PROpen{}, Pushed{}, ReviewCommented{}, ReviewChangesRequested{}, ReviewAdditionalAuthors{}, PRMerged{},
	PRReviewed{}, PRClosed{}, ReviewBotLate{}, TabClosed{}, TabClosed{Waits: true}, TabOpened{},
	Rerun{Verifying}, Rerun{Shaping}, QADue{}, QAExpired{}, QAWait{}, QAPass{}, QAFail{}, QAAccept{}, QARecheck{}, QAFixFiled{},
}), rapid.SampledFrom(runSignals), rapid.Map(anyFacts, seen))

// runSignals are the user's run and stop, and the facts of a run step.
var runSignals = []Signal{
	RunProject{}, StopRun{}, RunSeen{}, RunSeen{Done: true},
	RunSeen{Closed: "ENG-7 closed with no merge: ENG-9 waits"}, RunSeen{Waits: "build 5/5: ENG-9 waits"},
	RunSeen{Closed: "ENG-7 closed with no merge: ENG-9 waits", Waits: "build 5/5: ENG-9 waits"},
}

// spending are the facts of a PR whose first gap spends a Loop budget under
// every bar: a conflict, and a required check that failed.
var spending = []Signal{
	PRSeen{PRFacts{Head: "h", Conflict: true}},
	PRSeen{PRFacts{Head: "h", Checks: []Check{{Name: "test", State: CheckFailed, Required: true}}}},
}

// failure is what a Worker that never succeeds, and a world that keeps
// rejecting its work, sends for a Task in each Stage. Only the Loop budgets
// stop it, except in a Stage that needs the Worker, where a closed tab flags the
// Task at once.
func failure(t *rapid.T, s Stage, pushes bool) Signal {
	switch s {
	case CIRunning:
		return rapid.SampledFrom(spending).Draw(t, "ci")
	case InReview:
		return rapid.SampledFrom(append([]Signal{ReviewCommented{}, ReviewChangesRequested{}, ReviewAdditionalAuthors{}}, spending...)).Draw(t, "review")
	case CIDebug, Responding:
		if pushes {
			return Pushed{}
		}
	case QAWaiting:
		return QAExpired{}
	}
	return TabClosed{}
}

// queues are the review queues of a random Board. "" is a review with no queue.
var queues = []string{"", "q1", "q2"}

// randomBoard mixes build Tasks with review, QA, and Lead Tasks. The review
// and qa thresholds are 0, none, to 2, so some queue adds must fail, and the
// build threshold refuses a build add without the user's yes. ids are the
// Tasks that the Board took.
func randomBoard(t *rapid.T) (*Board, []string) {
	b, ids, _ := randomBoardWithYeses(t)
	return b, ids
}

// randomBoardWithYeses is randomBoard, and yeses holds each build Task and
// each Lead that started past its threshold with the user's yes.
func randomBoardWithYeses(t *rapid.T) (*Board, []string, map[string]bool) {
	b := NewBoard(Thresholds{
		ThresholdProjects: rapid.IntRange(0, 2).Draw(t, "projects"),
		ThresholdBuild:    rapid.IntRange(1, 4).Draw(t, "build"),
		ThresholdReview:   rapid.IntRange(0, 2).Draw(t, "review"),
		ThresholdQA:       rapid.IntRange(0, 2).Draw(t, "qa"),
	})
	yeses := map[string]bool{}
	var ids []string
	n := rapid.IntRange(1, 8).Draw(t, "tasks")
	for i := 0; i < n || len(ids) == 0; i++ {
		id := fmt.Sprintf("T%d", i)
		p := Policy{
			Budgets: Budgets{
				CIDebug:    rapid.IntRange(0, 3).Draw(t, "ci"),
				Responding: rapid.IntRange(0, 3).Draw(t, "resp"),
			},
			Bar: anyBar.Draw(t, "bar"),
		}
		if p.Bar.Bot != nil {
			p.Budgets.ReviewCycles = rapid.IntRange(0, 3).Draw(t, "cycles")
		}
		var err error
		switch rapid.IntRange(0, 3).Draw(t, "kind") {
		case 3:
			past, yes := atThreshold(b, ThresholdProjects), rapid.Bool().Draw(t, "yes")
			_, _, err = b.AddLead(id, yes)
			yeses[id] = past && yes
		case 0:
			_, _, err = b.AddReview(id, rapid.SampledFrom(queues).Draw(t, "queue"), p)
		case 1:
			b.AddQA(id, p, time.Time{}, time.Time{})
		default:
			past, yes := atThreshold(b, ThresholdBuild), rapid.Bool().Draw(t, "yes")
			_, _, err = b.Add(id, p, yes)
			yeses[id] = past && yes
		}
		var over *OverThresholdError
		switch {
		case err == nil:
			ids = append(ids, id)
		case !errors.As(err, &over):
			t.Fatal(err)
		}
	}
	return b, ids, yeses
}

// atThreshold reports whether the Board holds the threshold of k or more.
func atThreshold(b *Board, k ThresholdKind) bool {
	max := b.Thresholds[k]
	return max > 0 && b.Count(k) >= max
}

// overThreshold reports whether err refuses a start past the threshold of k.
func overThreshold(err error, k ThresholdKind) bool {
	var over *OverThresholdError
	return errors.As(err, &over) && over.Kind == k
}

// gapsOn each add one gap to a PR that meets every bar. A bar with no bot
// ignores the score gaps, and a bar that ignores threads ignores the thread gaps.
var gapsOn = []func(*PRFacts){
	func(f *PRFacts) { f.Conflict = true },
	func(f *PRFacts) { f.Checks = append(f.Checks, Check{Name: "enable", State: CheckFailed}) },
	func(f *PRFacts) {
		f.Checks = append(f.Checks, Check{Name: "enable", State: CheckPending, Required: true})
	},
	func(f *PRFacts) { f.Draft = true },
	func(f *PRFacts) { f.Score = nil },
	func(f *PRFacts) { low := 0; f.Score = &low },
	func(f *PRFacts) { f.Threads = append(f.Threads, Thread{Bot: true}) },
	func(f *PRFacts) { f.Threads = append(f.Threads, Thread{}) },
	func(f *PRFacts) { f.Decision = DecisionRequired },
	func(f *PRFacts) {
		f.Feedback = append(slices.Clone(f.Feedback), time.Date(2026, 11, 21, 12, len(f.Feedback), 0, 0, time.UTC))
	},
}

func withGap(f PRFacts, add func(*PRFacts)) PRFacts {
	f.Checks, f.Threads = slices.Clone(f.Checks), slices.Clone(f.Threads)
	add(&f)
	return f
}

// nearFacts draws a PR that meets every bar but for a few gaps, so that each
// gap is often the first one.
var nearFacts = rapid.Custom(func(t *rapid.T) PRFacts {
	f := passingFacts.Draw(t, "passing")
	for range rapid.IntRange(0, 2).Draw(t, "gaps") {
		f = withGap(f, rapid.SampledFrom(gapsOn).Draw(t, "gap"))
	}
	return f
})

// barSignal favors the Signals that carry a Task to CI running and past its
// Landing bar. With anySignal alone, a run reaches Ready to land rarely.
var barSignal = rapid.OneOf(anySignal, rapid.SampledFrom([]Signal{
	WorkerDone{ContractMet: true}, Pushed{},
}), rapid.Map(passingFacts, seen), rapid.Map(nearFacts, seen))

// step applies one random Signal to the Task and fails on an error that no
// caller expects.
func step(t *rapid.T, b *Board, task *Task) (Signal, []Effect, error) {
	return stepFrom(t, b, task, anySignal)
}

func stepFrom(t *rapid.T, b *Board, task *Task, signals *rapid.Generator[Signal]) (Signal, []Effect, error) {
	s := signals.Draw(t, "signal")
	effects, err := b.Apply(task.ID, s)
	var na *NotAllowedError
	if err != nil && !errors.As(err, &na) && !overThreshold(err, ThresholdQA) {
		t.Fatal(err)
	}
	return s, effects, err
}

func anyTask(t *rapid.T, b *Board, ids []string) *Task {
	return b.Tasks[rapid.SampledFrom(ids).Draw(t, "task")]
}

// userStarts are the adds that the user asks for, by the kind that counts
// them and the Kind of their Task.
var userStarts = []struct {
	k    ThresholdKind
	kind Kind
	add  func(b *Board, id string, yes bool) error
}{
	{ThresholdBuild, KindBuild, func(b *Board, id string, yes bool) error { _, _, err := b.Add(id, policy, yes); return err }},
	{ThresholdProjects, KindLead, func(b *Board, id string, yes bool) error { _, _, err := b.AddLead(id, yes); return err }},
}

// ARCH-LIFE-009: the started build Tasks never pass the build threshold
// without the user's yes, and the started Leads never pass the projects
// threshold without it (PROD-LIFE-003). The test keeps the yeses itself. Adds
// come between the Signals, so an add can meet a threshold that a Task's end
// freed.
func TestAThresholdNeverPassesWithoutAYes(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids, yeses := randomBoardWithYeses(t)
		for i := range rapid.IntRange(0, 200).Draw(t, "steps") {
			if rapid.Bool().Draw(t, "add") {
				s := rapid.SampledFrom(userStarts).Draw(t, "start")
				id, before, past, held := fmt.Sprintf("N%d", i), b.Count(s.k), atThreshold(b, s.k), len(b.Tasks)
				yes := rapid.Bool().Draw(t, "yes")
				err := s.add(b, id, yes)
				if refused := past && !yes; refused != (err != nil) {
					t.Fatalf("an add with %s %d, threshold %d, yes %v: err %v", s.k, before, b.Thresholds[s.k], yes, err)
				}
				if err != nil && (!overThreshold(err, s.k) || len(b.Tasks) != held) {
					t.Fatalf("a refused add: err %v, %d Tasks, want over threshold and %d Tasks", err, len(b.Tasks), held)
				}
				yeses[id] = err == nil && past
			} else {
				b.Apply(rapid.SampledFrom(ids).Draw(t, "task"), anySignal.Draw(t, "signal"))
			}
			for _, s := range userStarts {
				without := 0
				for id, task := range b.Tasks {
					if task.Kind == s.kind && task.Stage.Started() && !yeses[id] {
						without++
					}
				}
				if max := b.Thresholds[s.k]; max > 0 && without > max {
					t.Fatalf("%d started %s Tasks without a yes, %s threshold %d", without, s.kind, s.k, max)
				}
			}
		}
	})
}

func TestEveryStartedTaskEndsInDoneOrNeedsYou(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		for range rapid.IntRange(0, 100).Draw(t, "steps") {
			step(t, b, anyTask(t, b, ids))
		}
		// Budgets total at most 3+3 per Stage visit, so a bounded number of
		// failures must reach the user.
		const bound = 60
		for _, id := range ids {
			task := b.Tasks[id]
			if !task.Stage.Started() {
				continue
			}
			pushes := rapid.Bool().Draw(t, "pushes bad fixes")
			for step := 0; task.Group() != GroupNeedsYou && task.Group() != GroupDone; step++ {
				if step == bound {
					t.Fatalf("%s still in %s after %d failures", id, task.Stage, bound)
				}
				if _, err := b.Apply(id, failure(t, task.Stage, pushes)); err != nil && !overThreshold(err, ThresholdQA) {
					t.Fatal(err)
				}
			}
		}
	})
}

func TestAQueueReviewNeverPassesTheReviewThreshold(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		max := b.Thresholds[ThresholdReview]
		for i := range rapid.IntRange(0, 200).Draw(t, "steps") {
			if rapid.Bool().Draw(t, "add") {
				held := len(b.Tasks)
				_, _, err := b.AddReview(fmt.Sprintf("N%d", i), rapid.SampledFrom(queues).Draw(t, "queue"), policy)
				if err != nil && (!overThreshold(err, ThresholdReview) || len(b.Tasks) != held) {
					t.Fatalf("a refused review add: err %v, %d Tasks, want over threshold and %d Tasks", err, len(b.Tasks), held)
				}
			} else {
				step(t, b, anyTask(t, b, ids))
			}
			if max > 0 && b.Count(ThresholdReview) > max {
				t.Fatalf("%d started queue reviews, threshold %d", b.Count(ThresholdReview), max)
			}
		}
	})
}

func TestReviewQAAndLeadTasksNeverChangeTheBuildCount(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		for range rapid.IntRange(0, 200).Draw(t, "steps") {
			task := anyTask(t, b, ids)
			before := b.Count(ThresholdBuild)
			if _, err := b.Apply(task.ID, anySignal.Draw(t, "signal")); err == nil && task.Kind != KindBuild && b.Count(ThresholdBuild) != before {
				t.Fatalf("a %s signal moved the build count %d->%d", task.Kind, before, b.Count(ThresholdBuild))
			}
		}
	})
}

func TestEachKindStaysInItsOwnStages(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		for range rapid.IntRange(0, 200).Draw(t, "steps") {
			task := anyTask(t, b, ids)
			s, _, _ := step(t, b, task)
			if !task.Kind.Has(task.Stage) {
				t.Fatalf("%s Task %s entered %s after %s", task.Kind, task.ID, task.Stage, s.Name())
			}
		}
	})
}

// A Lead writes to its Tracker itself, so lineup writes nothing for it
// (PROD-PROJ-013), except that the user's close in Project done marks its
// Project completed (PROD-PROJ-014).
func TestReviewAndLeadTasksGetNoEffectThatWritesOutside(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		for range rapid.IntRange(0, 200).Draw(t, "steps") {
			task := anyTask(t, b, ids)
			from := task.Stage
			s, effects, _ := step(t, b, task)
			if task.Kind == KindBuild || task.Kind == KindQA {
				if slices.Contains(effects, Effect(CompleteProject{})) {
					t.Fatalf("%s Task %s got CompleteProject from %s", task.Kind, task.ID, s.Name())
				}
				continue
			}
			for _, e := range effects {
				switch e.(type) {
				case Merge, TrackerStatus, StartQA:
					t.Fatalf("%s Task %s got %#v from %s", task.Kind, task.ID, e, s.Name())
				case CompleteProject:
					if _, closed := s.(TaskClosed); task.Kind != KindLead || !closed || from != ProjectDone {
						t.Fatalf("%s Task %s got CompleteProject from %s in %s", task.Kind, task.ID, s.Name(), from)
					}
				}
			}
		}
	})
}

// A run step is a level: a second run-seen with the same facts changes
// nothing (ARCH-LIFE-011).
func TestASecondRunSeenChangesNothing(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		for range rapid.IntRange(0, 100).Draw(t, "steps") {
			step(t, b, anyTask(t, b, ids))
		}
		task := anyTask(t, b, ids)
		s := rapid.SampledFrom(runSignals[2:]).Draw(t, "seen")
		b.Apply(task.ID, s)
		before := *task
		effects, err := b.Apply(task.ID, s)
		if err != nil || len(effects) != 0 || !reflect.DeepEqual(*task, before) {
			t.Fatalf("a second %#v: effects %#v err %v, task %+v, want %+v", s, effects, err, *task, before)
		}
	})
}

// A Review ready Task, and so its slot, stays until the PR or the user ends
// the review. No Worker signal moves it.
func TestAReviewReadyTaskLeavesOnlyByThePROrTheUser(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, task := reviewIn(ReviewReady, rapid.SampledFrom(queues).Draw(t, "queue"))
		for task.Stage == ReviewReady {
			s, _, _ := step(t, b, task)
			if task.Stage == ReviewReady {
				continue
			}
			switch s.(type) {
			case PRReviewed, PRMerged, PRClosed, TaskClosed, Rerun:
			default:
				t.Fatalf("%s left Review ready for %s", s.Name(), task.Stage)
			}
		}
	})
}

// A build Task is in Ready to land only while its Standing has no gap. Only a
// pr-seen whose facts meet the Task's bar moves it there, so no override and
// no Worker skips the bar.
func TestOnlyAPRThatMeetsTheBarIsReadyToLand(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		for range rapid.IntRange(0, 200).Draw(t, "steps") {
			task := anyTask(t, b, ids)
			from := task.Stage
			s, _, _ := stepFrom(t, b, task, barSignal)
			if task.Stage != ReadyToLand {
				continue
			}
			if !task.Standing.Met() {
				t.Fatalf("%s is in Ready to land with %q", task.ID, task.Policy.Bar.Explain(task.Standing))
			}
			seen, ok := s.(PRSeen)
			if !ok && from != ReadyToLand {
				t.Fatalf("%s entered Ready to land from %s on %s", task.ID, from, s.Name())
			}
			if ok && !meets(task.Policy.Bar, seen.Facts) {
				t.Fatalf("%s is in Ready to land after facts %+v that miss bar %+v", task.ID, seen.Facts, task.Policy.Bar)
			}
		}
	})
}

func TestAnOptionalCheckNeverStartsCIDebug(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		for range rapid.IntRange(0, 200).Draw(t, "steps") {
			task := anyTask(t, b, ids)
			s, effects, _ := stepFrom(t, b, task, barSignal)
			seen, ok := s.(PRSeen)
			if ok && slices.Contains(effects, Effect(PromptWorker{CIDebug})) && !plainGaps(task.Policy.Bar, seen.Facts)[GapFailed] {
				t.Fatalf("%s started CI debug on facts %+v with no gating check failed under %+v", task.ID, seen.Facts, task.Policy.Bar)
			}
		}
	})
}

// Each poll repeats pr-seen, so a repeat must change nothing. Each reachable
// Task gets a PR with each single gap, and one random PR.
func TestASecondPRSeenChangesNothing(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		for range rapid.IntRange(0, 100).Draw(t, "steps") {
			stepFrom(t, b, anyTask(t, b, ids), barSignal)
		}
		task := anyTask(t, b, ids)
		if rapid.Bool().Draw(t, "to CI running") {
			b.Apply(task.ID, WorkerDone{ContractMet: true})
		}
		passing := passingFacts.Draw(t, "passing")
		facts := []PRFacts{passing, anyFacts.Draw(t, "facts")}
		for _, add := range gapsOn {
			facts = append(facts, withGap(passing, add))
		}
		saved, _ := json.Marshal(task)
		for _, f := range facts {
			var c Task
			if err := json.Unmarshal(saved, &c); err != nil {
				t.Fatal(err)
			}
			one := NewBoard(nil)
			one.Tasks[c.ID] = &c
			if _, err := one.Apply(c.ID, PRSeen{f}); err != nil {
				t.Fatal(err)
			}
			before := c
			effects, err := one.Apply(c.ID, PRSeen{f})
			if err != nil || effects != nil || !reflect.DeepEqual(c, before) {
				t.Fatalf("second pr-seen of %+v: effects %v err %v\nbefore %+v\nafter  %+v", f, effects, err, before, c)
			}
		}
	})
}

func TestReviewCyclesNeverPassTheirBudget(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		rounds := map[string]int{}
		for range rapid.IntRange(0, 200).Draw(t, "steps") {
			task := anyTask(t, b, ids)
			s, effects, _ := stepFrom(t, b, task, barSignal)
			if _, ok := s.(PRSeen); ok && slices.Contains(effects, Effect(PromptWorker{Responding})) && task.BotScore != nil {
				rounds[task.ID]++
			}
			if rounds[task.ID] > task.Policy.Budgets.ReviewCycles || task.Left.ReviewCycles < 0 {
				t.Fatalf("%s started %d review cycles with a budget of %d, %d left", task.ID, rounds[task.ID], task.Policy.Budgets.ReviewCycles, task.Left.ReviewCycles)
			}
		}
	})
}

// Only the clock's qa-due starts a check by itself. A rerun and Check again
// are the user's, so they can pass the qa threshold (PROD-QA-007).
func TestADueCheckNeverPassesTheQAThreshold(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		max := b.Thresholds[ThresholdQA]
		for range rapid.IntRange(0, 200).Draw(t, "steps") {
			task := anyTask(t, b, ids)
			before := b.Count(ThresholdQA)
			s, _, err := step(t, b, task)
			if _, due := s.(QADue); due && err == nil && max > 0 && b.Count(ThresholdQA) > before && b.Count(ThresholdQA) > max {
				t.Fatalf("qa-due put %d QA Tasks in Verifying, threshold %d", b.Count(ThresholdQA), max)
			}
		}
	})
}

// A QA Task writes outside lineup only the Tracker event qa_passed (ARCH-QA-001).
func TestQATasksWriteOnlyAQAPass(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b, ids := randomBoard(t)
		for range rapid.IntRange(0, 200).Draw(t, "steps") {
			task := anyTask(t, b, ids)
			s, effects, _ := step(t, b, task)
			if task.Kind != KindQA {
				continue
			}
			for _, e := range effects {
				switch e := e.(type) {
				case Merge, StartQA:
					t.Fatalf("QA Task %s got %#v from %s", task.ID, e, s.Name())
				case TrackerStatus:
					if e.Event != "qa_passed" {
						t.Fatalf("QA Task %s wrote %q from %s", task.ID, e.Event, s.Name())
					}
				}
			}
		}
	})
}
