package lifecycle

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrUnknownTask means that no Task on the Board has the ID.
var ErrUnknownTask = errors.New("unknown task")

// NotAllowedError is a user signal that does not fit the Task's Stage.
type NotAllowedError struct {
	Signal string
	Stage  Stage
}

// Error names the Signal and the Stage, for example "pr-merge is not allowed
// in In review".
func (e *NotAllowedError) Error() string {
	return fmt.Sprintf("%s is not allowed in %s", e.Signal, e.Stage)
}

// Budgets holds a count for each Loop budget of a Task.
type Budgets struct {
	CIDebug    int `json:"ci_debug"`
	Responding int `json:"responding"`
	// ReviewCycles is how many Responding rounds a low review bot score can
	// start. It is apart from Responding, which people's reviews spend.
	ReviewCycles int `json:"review_cycles"`
}

// Policy is the resolved configuration that a Task keeps from its start.
type Policy struct {
	Budgets Budgets    `json:"budgets"`
	Bar     LandingBar `json:"bar"`
}

// UnmarshalJSON also reads a Policy from before the Landing bar, which kept
// the review bot gate in gate. It gets the zero LandingBar with that gate.
func (p *Policy) UnmarshalJSON(b []byte) error {
	type policy Policy
	var old struct {
		policy
		Gate *ReviewGate `json:"gate"`
	}
	if err := json.Unmarshal(b, &old); err != nil {
		return err
	}
	*p = Policy(old.policy)
	if p.Bar.Bot == nil {
		p.Bar.Bot = old.Gate
	}
	return nil
}

// ReviewGate keeps a PR in CI running until a review bot scores its head
// commit. A score below MinScore starts a Responding round.
type ReviewGate struct {
	Bot      string `json:"bot"`   // the bot's name in the configuration, for example greptile
	Title    string `json:"title"` // the bot's name for people, for example Greptile
	MinScore int    `json:"min_score"`
	TopScore int    `json:"top_score"`
}

// ScoreText names a score of the bot, for example "Greptile 4/5".
func (g ReviewGate) ScoreText(n int) string { return fmt.Sprintf("%s %d/%d", g.Title, n, g.TopScore) }

// ReviewCycle is a Responding round that the review bot started: a low score,
// or open bot threads on a score that passes.
type ReviewCycle struct {
	ReviewGate
	Score int
}

// Task is the lifecycle state of one Task: its Kind, Stage, flag, and
// budgets, and the latest Standing of its PR. The Scheduler saves it in the
// Record of the Task.
type Task struct {
	ID string `json:"id"`
	// Kind is build in a Task from before review Tasks.
	Kind Kind `json:"kind,omitempty"`
	// Queue is the review queue that added a review Task, or "".
	Queue      string  `json:"queue,omitempty"`
	Stage      Stage   `json:"stage"`
	Flag       Reason  `json:"flag,omitempty"`
	FlagDetail string  `json:"flag_detail,omitempty"`
	Outcome    Outcome `json:"outcome,omitempty"`
	Policy     Policy  `json:"policy"`
	// Left is what remains of each Loop budget.
	Left Budgets `json:"left"`
	// BotScore is the review bot's score when a review cycle started this
	// Responding round. It is nil for a round that people started.
	BotScore *int `json:"bot_score,omitempty"`
	// Standing is the Task's PR measured against its Landing bar at the
	// latest poll. enter keeps it, so the next Worker's prompt can read it.
	Standing Standing `json:"standing,omitzero"`
	// BarFlag is true when the Standing set the budget spent flag. The next
	// pr-seen clears such a flag once its gap closes. A budget spent on a
	// review edge stays until the user acts.
	BarFlag bool `json:"bar_flag,omitempty"`
	// Taken is the time of the newest Feedback that a Responding round for
	// people took. Feedback after it is new. It is nil in a Task stored
	// before lineup read Feedback, and its first poll sets it, so that the
	// comments of an older PR do not count as new.
	Taken *time.Time `json:"taken,omitempty"`
	// Take is true when a Responding round for people started, and the next
	// poll has not set Taken yet. A review edge starts a round before the
	// poll's pr-seen, so the facts of that pr-seen are the ones the round takes.
	Take bool `json:"take,omitempty"`
	// NextCheck is when a QA Task in QA waiting checks again, and Deadline is
	// when it stops waiting for a verdict (PROD-QA-008).
	NextCheck time.Time `json:"next_check,omitzero"`
	Deadline  time.Time `json:"deadline,omitzero"`
	// Verdict is the QA Worker's last word: the reason of its wait, its
	// summary, its findings, or the fix Issue.
	Verdict string `json:"verdict,omitempty"`
}

// ReviewCycle is the review cycle that the Task is in, or nil.
func (t *Task) ReviewCycle() *ReviewCycle {
	if t.BotScore == nil || t.Policy.Bar.Bot == nil {
		return nil
	}
	return &ReviewCycle{*t.Policy.Bar.Bot, *t.BotScore}
}

// Group is the Board group of the Task. A flag puts a Task that has not
// ended in Needs you, except a question that waits for its Lead.
func (t *Task) Group() Group {
	if t.Stage == Done {
		return GroupDone
	}
	switch t.Flag {
	case "":
		return stages[t.Stage].group
	case ReasonAskedLead:
		return GroupWaiting
	}
	return GroupNeedsYou
}

// Board holds the Tasks by their ID, and the thresholds that limit their
// starts.
type Board struct {
	Thresholds Thresholds
	Tasks      map[string]*Task
}

// Add puts a build Task on the Board and starts it in Working. At the build
// threshold, it refuses the Task unless yes is the user's yes, and the Board
// then holds nothing new (ARCH-LIFE-005). The Task's PR has no Feedback yet,
// so each comment counts as new.
func (b *Board) Add(id string, p Policy, yes bool) (*Task, []Effect, error) {
	if err := b.Check(ThresholdBuild); err != nil && !yes {
		return nil, nil, err
	}
	t := newTask(id, KindBuild, p)
	b.Tasks[id] = t
	return t, []Effect{TrackerStatus{"started"}, PromptWorker{Working}}, nil
}

// AddReview puts a review Task on the Board and starts it in Reviewing. queue
// is "" for a review that the user asked for. At the review threshold, it
// refuses the Task unless yes is the user's yes, and the Board then holds
// nothing new. A queue's fill never has a yes (ARCH-REVIEW-002).
func (b *Board) AddReview(id, queue string, p Policy, yes bool) (*Task, []Effect, error) {
	if err := b.Check(ThresholdReview); err != nil && !yes {
		return nil, nil, err
	}
	t := newTask(id, KindReview, p)
	t.Queue = queue
	b.Tasks[id] = t
	return t, []Effect{PromptWorker{Reviewing}}, nil
}

// AddQA puts a QA Task on the Board in QA waiting, due now. deadline ends
// its wait for a verdict. QA waiting does not count, so no threshold refuses it.
func (b *Board) AddQA(id string, p Policy, now, deadline time.Time) *Task {
	t := newTask(id, KindQA, p)
	t.Stage, t.NextCheck, t.Deadline = QAWaiting, now, deadline
	b.Tasks[id] = t
	return t
}

// AddLead puts the Lead Task of a Project on the Board and starts it in
// Shaping (PROD-PROJ-002). At the projects threshold, it refuses the Lead
// unless yes is the user's yes, and the Board then holds nothing new
// (PROD-LIFE-003). lineup writes no Tracker status for a Lead. A Lead has no
// PR, so it has no budget and no Landing bar.
func (b *Board) AddLead(id string, yes bool) (*Task, []Effect, error) {
	if err := b.Check(ThresholdProjects); err != nil && !yes {
		return nil, nil, err
	}
	t := newTask(id, KindLead, Policy{})
	b.Tasks[id] = t
	return t, []Effect{PromptWorker{Shaping}}, nil
}

func newTask(id string, k Kind, p Policy) *Task {
	return &Task{ID: id, Kind: k, Stage: k.FirstStage(), Policy: p, Left: p.Budgets, Taken: &time.Time{}}
}

// Apply moves the Task by one Signal and returns the Effects to execute. A
// Worker or GitHub Signal that does not fit the Stage changes nothing.
func (b *Board) Apply(id string, s Signal) ([]Effect, error) {
	t, ok := b.Tasks[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownTask, id)
	}
	notAllowed := &NotAllowedError{Signal: s.Name(), Stage: t.Stage}

	switch s := s.(type) {
	case PRMerge:
		if t.Stage != ReadyToLand {
			return nil, notAllowed
		}
		return []Effect{Merge{}}, nil

	case TaskClosed:
		if t.Stage == Done {
			return []Effect{Cleanup{}}, nil
		}
		switch t.Kind {
		case KindBuild:
			return append([]Effect{Cleanup{}}, t.finish(OutcomeClosed)...), nil
		case KindLead:
			// The user's close of a Lead in Project done also completes the
			// Project in the Tracker (PROD-PROJ-014).
			if t.Stage == ProjectDone {
				return append(t.finish(OutcomeClosed), CompleteProject{}), nil
			}
		case KindReview:
			if s.Skipped {
				return t.finish(OutcomeSkipped), nil
			}
		}
		return t.finish(OutcomeClosed), nil

	case RunProject:
		switch t.Stage {
		case SplitReady:
			t.runTo(Running)
			return nil, nil
		case Running:
			return nil, nil
		}
		return nil, notAllowed

	case StopRun:
		if t.Stage != Running {
			return nil, notAllowed
		}
		t.runTo(SplitReady)
		return nil, nil

	case RunSeen:
		if t.Stage != Running {
			return nil, nil
		}
		return t.runSeen(s), nil

	case TabClosed:
		if t.Stage == Done {
			return []Effect{Cleanup{}}, nil
		}
		t.lostTab(s)
		return nil, nil

	case TabOpened:
		if t.Flag == ReasonTabClosed || t.Flag.Transient() {
			t.flag("", "")
		}
		return nil, nil

	case Rerun:
		if !s.Stage.Agent() || !t.Kind.Has(s.Stage) || t.Stage == Done {
			return nil, notAllowed
		}
		effects := t.startAgent(s.Stage)
		// enter drops the bot score, so a rerun of Responding is a round for people.
		t.Take = s.Stage == Responding
		return effects, nil

	case PRMerged:
		if t.Stage == Done || !endsAtMerge.has(t.Kind) {
			return nil, nil
		}
		return t.finish(OutcomeMerged), nil

	case QADue:
		if t.Stage != QAWaiting || t.Flag != "" && t.Flag != ReasonThreshold {
			return nil, nil
		}
		var over *OverThresholdError
		if errors.As(b.Check(ThresholdQA), &over) {
			t.flag(ReasonThreshold, fmt.Sprintf("qa %d/%d", over.Count, over.Threshold))
			return nil, nil
		}
		return t.startAgent(Verifying), nil

	case QAWait, QAPass, QAFail:
		if t.Kind != KindQA || t.Stage == Done {
			return nil, notAllowed
		}
		return t.verdict(s), nil

	case QAAccept, QAFixFiled, QARecheck:
		if t.Stage != QAFailed {
			return nil, notAllowed
		}
		switch s := s.(type) {
		case QAAccept:
			return t.finish(OutcomeAccepted), nil
		case QAFixFiled:
			t.Verdict = "fix filed: " + s.Issue
			return t.finish(OutcomeFixFiled), nil
		case QARecheck:
			t.Deadline = s.Deadline
			return t.startAgent(Verifying), nil
		}
	}

	if !t.Stage.Started() {
		return nil, nil
	}
	return t.observe(s), nil
}

// observe applies a Worker or GitHub Signal to a started Task.
func (t *Task) observe(s Signal) []Effect {
	switch s := s.(type) {
	case WorkerStatus:
		switch s.State {
		case "working":
			if t.Flag.Transient() {
				t.flag("", "")
			}
		case "blocked":
			reason := Reason(s.Kind)
			if !reason.Transient() || reason == ReasonError {
				reason = ReasonQuestion
			}
			t.flag(reason, s.Detail)
		case "error":
			t.flag(ReasonError, s.Detail)
		}

	case AskedLead:
		if t.Kind == KindBuild && (t.Flag == "" || t.Flag.Transient()) {
			t.flag(ReasonAskedLead, s.Question)
		}

	case LeadAnswered:
		if t.Flag == ReasonAskedLead {
			t.flag("", "")
		}

	case WorkerExited:
		if s.Code != 0 && t.Stage.Agent() {
			t.flag(ReasonError, fmt.Sprintf("exit code %d", s.Code))
		}

	case SetupFailed:
		t.flag(ReasonSetupFailed, s.Detail)

	case WorkerDone:
		if !t.Stage.Agent() {
			return nil
		}
		if !s.ContractMet {
			if t.answered() {
				t.enter(CIRunning)
				return nil
			}
			if t.Flag != ReasonQuestion && t.Flag != ReasonAskedLead && t.Flag != ReasonDrafts && t.Flag != ReasonTabClosed {
				t.flag(ReasonStopped, s.Detail)
			}
			return nil
		}
		if next, ok := afterContract[t.Stage]; ok {
			t.enter(next)
		}

	case PROpen:
		if t.Stage == Working && t.Flag == ReasonStopped {
			t.enter(CIRunning)
		}

	case Pushed:
		if t.Stage == CIDebug || t.Stage == Responding {
			t.enter(CIRunning)
		}

	case PRSeen:
		if t.Kind != KindBuild {
			return nil
		}
		if t.Flag == ReasonPRClosed {
			t.flag("", "")
		}
		t.measure(s.Facts)
		if !t.settles() {
			return nil
		}
		effects := routes[t.Standing.Next()](t)
		if t.Take {
			t.measure(s.Facts)
		}
		return effects

	case ReviewAdditionalAuthors:
		if t.Stage == InReview {
			return t.spend(respondingLoop, "")
		}

	case ReviewCommented, ReviewChangesRequested:
		if t.Stage == InReview || t.Stage == ReadyToLand {
			return t.spend(respondingLoop, "")
		}

	case ReviewBotLate:
		if head := t.Standing.Head; t.Stage == CIRunning && t.Standing.Next() == GapScoreDue {
			t.flag(ReasonNoBotReview, fmt.Sprintf("%s did not score %s", t.Policy.Bar.Bot.Title, head[:min(7, len(head))]))
		}

	case PromptStalled:
		if t.Stage == s.Stage && t.Flag == "" {
			t.flag(ReasonWorkerSilent, fmt.Sprintf("the %s prompt waits: the Worker has sent no status", s.Stage))
		}

	case PRReviewed:
		if t.Kind == KindReview {
			return t.finish(OutcomeReviewed)
		}

	case QAExpired:
		if t.Stage == QAWaiting {
			t.enter(QAFailed)
			t.Verdict = s.Detail
		}

	case PRClosed:
		if t.Kind == KindReview {
			return t.finish(OutcomeClosed)
		}
		if t.Kind == KindBuild && t.Flag == "" {
			detail := "closed without a merge"
			if s.Number != 0 {
				detail = fmt.Sprintf("#%d %s", s.Number, detail)
			}
			t.flag(ReasonPRClosed, detail)
		}
	}
	return nil
}

// verdict applies the QA Worker's verdict. A wait never passes the deadline.
func (t *Task) verdict(s Signal) []Effect {
	switch s := s.(type) {
	case QAWait:
		t.enter(QAWaiting)
		t.NextCheck, t.Verdict = s.Until, s.Reason
		if !t.Deadline.IsZero() && t.NextCheck.After(t.Deadline) {
			t.NextCheck = t.Deadline
		}
	case QAPass:
		t.Verdict = s.Summary
		return t.finish(OutcomePassed)
	case QAFail:
		t.enter(QAFailed)
		t.Verdict = s.Findings
	}
	return nil
}

// measure keeps the PR's Standing. A round that started takes the Feedback
// that the facts hold.
func (t *Task) measure(f PRFacts) {
	t.Standing = t.Policy.Bar.Measure(f)
	if t.Taken == nil || t.Take {
		taken := latest(f)
		t.Taken, t.Take = &taken, false
	}
	t.Standing.Comments = t.Policy.Bar.newFeedback(f, *t.Taken)
}

// lostTab flags a Task in a Stage that needs the Worker, when the Worker has
// no tab. A flag that the Worker's own state set gives way, because that
// Worker is gone, and so does a run flag, which the next run step sets
// again once the tab is back. Any other flag stays, because it holds without
// a Worker.
func (t *Task) lostTab(s TabClosed) {
	if !t.Stage.NeedsWorker() || t.Flag != "" && !t.Flag.Transient() && t.Flag != ReasonTabClosed && !t.RunFlag() {
		return
	}
	var detail string
	if s.Waits {
		detail = t.Stage.String() + " waits for the Worker"
	}
	t.flag(ReasonTabClosed, detail)
}

// RunFlag reports whether the Task is a Lead whose run set its flag. On a
// Lead, only the run sets threshold and dependency closed, and only the run
// clears them. A QA check that waits sets threshold on its own Task, which
// is no run flag (PROD-LIFE-023).
func (t *Task) RunFlag() bool {
	return t.Kind == KindLead && (t.Flag == ReasonThreshold || t.Flag == ReasonDependencyClosed)
}

// runTo moves a Lead out of Split ready or Running. A run flag goes, because
// only a running Project sets it. Any other flag stays, because the Lead's
// Worker or tab set it (PROD-PROJ-008).
func (t *Task) runTo(s Stage) {
	flag, detail, ofRun := t.Flag, t.FlagDetail, t.RunFlag()
	t.enter(s)
	if !ofRun {
		t.flag(flag, detail)
	}
}

// runSeen measures the facts of a run. A Project whose work is done moves
// the Lead to Project done, where the Lead shows its summary (PROD-PROJ-014).
// Else a closed dependency flags the Lead before a wait at the threshold
// does, and a run flag clears with its cause. A run flag never replaces a
// flag that the Lead's Worker or tab set (PROD-LIFE-014, PROD-LIFE-023).
func (t *Task) runSeen(s RunSeen) []Effect {
	if s.Done {
		t.runTo(ProjectDone)
		return []Effect{PromptWorker{ProjectDone}}
	}
	var want Reason
	var detail string
	switch {
	case s.Closed != "":
		want, detail = ReasonDependencyClosed, s.Closed
	case s.Waits != "":
		want, detail = ReasonThreshold, s.Waits
	}
	if t.Flag == "" || t.RunFlag() {
		t.flag(want, detail)
	}
	return nil
}

// afterContract is the Stage that a met Stage contract leads to. The other
// agent Stages move on when the poll sees their push.
var afterContract = map[Stage]Stage{
	Working:   CIRunning,
	Reviewing: ReviewReady,
	Shaping:   SplitReady,
}

// endsAtMerge are the Kinds whose Task a merge of its PR ends. A QA Task
// starts at a merge, and a Lead has no PR.
var endsAtMerge = build | review

// settles reports whether the Standing decides the Task's Stage. It does in
// the build Stages that wait on the PR, and in an agent Stage where the
// Standing spent a budget and so started no Worker.
func (t *Task) settles() bool {
	switch t.Stage {
	case CIRunning, InReview, ReadyToLand:
		return true
	}
	return t.Stage.Agent() && t.Flag == ReasonBudgetSpent && t.BarFlag
}

// routes moves a Task to where the first gap of its Standing leads. A Task
// that is there already does not change, so a repeated pr-seen changes nothing.
var routes = [...]func(*Task) []Effect{
	NoGap:       (*Task).land,
	GapConflict: func(t *Task) []Effect { return t.spend(respondingLoop, t.why()) },
	GapFailed:   func(t *Task) []Effect { return t.spend(ciDebugLoop, t.why()) },
	GapPending:  func(t *Task) []Effect { return t.hold("") },
	GapDraft:    func(t *Task) []Effect { return t.hold(ReasonDraft) },
	GapScoreDue: func(t *Task) []Effect { return t.hold(ReasonNoBotReview) },
	GapScoreLow: (*Task).reviewCycle,
	GapThreads:  (*Task).answer,
	GapComments: func(t *Task) []Effect { return t.spend(respondingLoop, t.why()) },
	GapApproval: (*Task).await,
}

func (t *Task) why() string { return t.Policy.Bar.Explain(t.Standing) }

// hold keeps the Task in CI running, or moves it there. keep is the PR flag
// that the gap supports. A draft gets its flag. A head that the bot has not
// scored keeps the flag that review-bot-late set. hold clears a PR flag that
// the gap does not support.
func (t *Task) hold(keep Reason) []Effect {
	if t.Stage != CIRunning {
		t.enter(CIRunning)
	}
	switch {
	case keep == ReasonDraft:
		t.flag(ReasonDraft, "")
	case t.Flag == keep:
	case t.Flag == ReasonDraft || t.Flag == ReasonNoBotReview:
		t.flag("", "")
	}
	return nil
}

// answer starts a Responding round for the open review threads. A round for
// bot threads alone, on a score that passes, is a review cycle. Unread
// threads can be people's, so they start a Responding round.
func (t *Task) answer() []Effect {
	if o := t.Standing.Threads; o.People == 0 && !o.Unread && t.Standing.Score != nil {
		return t.reviewCycle()
	}
	return t.spend(respondingLoop, t.why())
}

func (t *Task) await() []Effect {
	if t.Stage == InReview {
		return nil
	}
	t.enter(InReview)
	return []Effect{TrackerStatus{"in_review"}}
}

// land enters Ready to land. The Responding budget is per review, so a fresh
// review gets it back.
func (t *Task) land() []Effect {
	if t.Stage == ReadyToLand {
		return nil
	}
	t.enter(ReadyToLand)
	t.Left.Responding = t.Policy.Budgets.Responding
	return nil
}

// answered reports whether a Responding round that pushed nothing did its
// work: a poll saw the PR, the bar holds threads, no thread, conflict, or low
// score is open, and no comment is new. The zero bar ignores threads, so its
// Tasks keep the stopped flag.
func (t *Task) answered() bool {
	s := t.Standing
	return t.Stage == Responding && s.Head != "" && t.Policy.Bar.Threads != IgnoredThreads &&
		!s.Threads.Open() && !s.Conflict && !s.ScoreLow && s.Comments == 0
}

// loop is a Loop budget and the agent Stage that spends it.
type loop struct {
	stage Stage
	left  func(*Budgets) *int
	unit  string // one turn of the loop, in a flag detail
	// takes is true when the loop's prompt names people's Feedback, so that
	// the round takes it.
	takes bool
}

var (
	ciDebugLoop     = loop{CIDebug, func(b *Budgets) *int { return &b.CIDebug }, "attempt", false}
	respondingLoop  = loop{Responding, func(b *Budgets) *int { return &b.Responding }, "round", true}
	reviewCycleLoop = loop{Responding, func(b *Budgets) *int { return &b.ReviewCycles }, "cycle", false}
)

// spend enters the loop's agent Stage. With budget left it starts a Worker.
// With none left it flags the Task and starts nothing. why is the gap that
// spends the budget, or "" for a review edge. It goes in the flag detail, for
// example "2 open threads (1 bot) after 3 rounds".
func (t *Task) spend(l loop, why string) []Effect {
	left := l.left(&t.Left)
	if *left > 0 {
		*left--
		effects := t.startAgent(l.stage)
		t.Take = l.takes
		return effects
	}
	t.enter(l.stage)
	detail := l.stage.String()
	if why != "" {
		detail = why + " after " + count(*l.left(&t.Policy.Budgets), l.unit)
	}
	t.flag(ReasonBudgetSpent, detail)
	t.BarFlag = why != ""
	return nil
}

// reviewCycle starts a Responding round that spends the review cycle budget,
// not the Responding budget: for a low review bot score, or for open bot
// threads on a score that passes.
func (t *Task) reviewCycle() []Effect {
	effects := t.spend(reviewCycleLoop, t.why())
	score := *t.Standing.Score
	t.BotScore = &score
	return effects
}

func (t *Task) startAgent(stage Stage) []Effect {
	t.enter(stage)
	return []Effect{PromptWorker{stage}}
}

// finish ends the Task. A review Task and a Lead have no Tracker status to
// write. A QA Task tells the Tracker only of a pass (PROD-QA-009, PROD-QA-010).
func (t *Task) finish(o Outcome) []Effect {
	t.enter(Done)
	t.Outcome = o
	switch t.Kind {
	case KindReview, KindLead:
		// A review ends in the user's review, or in a PR that nobody can
		// review any more, so its tab has nothing left to show. A Lead ends
		// only at the user's close.
		return []Effect{Cleanup{}}
	case KindQA:
		switch o {
		case OutcomeClosed:
			return []Effect{Cleanup{}}
		case OutcomePassed, OutcomeAccepted:
			return []Effect{TrackerStatus{"qa_passed"}, Cleanup{WhenIdle: true}}
		}
		return []Effect{Cleanup{WhenIdle: true}}
	}
	if o == OutcomeMerged {
		return []Effect{TrackerStatus{string(o)}, StartQA{}}
	}
	return []Effect{TrackerStatus{string(o)}}
}

func (t *Task) enter(s Stage) {
	t.Stage = s
	t.flag("", "")
	t.BotScore = nil
}

func (t *Task) flag(r Reason, detail string) {
	t.Flag, t.FlagDetail, t.BarFlag = r, detail, false
}
