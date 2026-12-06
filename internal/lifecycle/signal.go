package lifecycle

import "time"

// Signal is an observed event or a user action. Each concrete type is one kind
// from the spec's transition table, and Name returns the spec's name for it.
type Signal interface {
	Name() string
	signal()
}

// User signals. Apply returns an error when one does not fit the Task's Stage.

type PRMerge struct{}

// TaskClosed is the user's close. It ends a Task that has not ended, and it
// cleans up a Done Task that kept its tab. Skipped is the user's skip of the
// PR that a review Task reviews. It ends the Task with the outcome skipped, so
// that the Task no longer holds its PR out of a queue.
type TaskClosed struct{ Skipped bool }

// Rerun is the Orchestrator's override that types the prompt for Stage into the
// Task's Worker again.
type Rerun struct{ Stage Stage }

// RunProject is the user's lineup run of a Lead's Project. It moves a Lead
// in Split ready to Running, and a Lead in Running stays, so a second run
// resumes nothing twice (PROD-PROJ-007).
type RunProject struct{}

// StopRun is the user's lineup run --stop. It moves a Lead in Running back
// to Split ready, where the user runs the Project again (PROD-PROJ-008).
type StopRun struct{}

// Worker signals.

// WorkerDone means the Worker reported done. The Scheduler checks the Stage
// contract first and sets ContractMet. Detail is the Worker's last line, which
// a stop shows as its flag detail.
type WorkerDone struct {
	ContractMet bool
	Detail      string
}

// WorkerStatus is a program status other than done: working, blocked, or error.
type WorkerStatus struct {
	State  string // working, blocked, error, or idle
	Kind   string // for blocked: permission, question, or auth
	Detail string
}

// TabClosed means the Task's tab is gone: the user closed it, or Rex lost it. A
// Done Task then cleans up. A Task in an agent Stage gets the tab closed flag,
// and a Task in a Stage that waits for others changes nothing. Waits is true
// when the Stage's prompt waits for a Worker that has no tab.
type TabClosed struct{ Waits bool }

// TabOpened means the user restored the Task's Worker in a tab. The old
// Worker's flags go, such as tab closed.
type TabOpened struct{}

// AskedLead is a build Task of a running Project whose Worker asked a
// question that goes to the Project's Lead first (PROD-PROJ-010).
type AskedLead struct{ Question string }

// LeadAnswered means the Lead's answer reached the Worker as a steer.
type LeadAnswered struct{}

type WorkerExited struct{ Code int }
type SetupFailed struct{ Detail string }

// QA signals (ARCH-QA-003, ARCH-QA-004).

// QADue is the Scheduler's clock: the next check of a QA Task in QA waiting
// has come. The reducer refuses it at the qa threshold.
type QADue struct{}

// QAExpired is the Scheduler's clock: a QA Task in QA waiting reached its
// deadline with no verdict. Detail is the note, for example "no verdict
// after 48h".
type QAExpired struct{ Detail string }

// QAWait is the Worker's verdict that the change has not run yet. The next
// check is Until, and at most the Task's deadline.
type QAWait struct {
	Until  time.Time
	Reason string
}

// QAPass is the Worker's verdict that the change ran and meets the Issue.
type QAPass struct{ Summary string }

// QAFail is the Worker's verdict that the change ran and misses the Issue.
type QAFail struct{ Findings string }

// QAAccept is the user's accept of a failed QA check.
type QAAccept struct{}

// QARecheck is the user's Check again: a check now, with a new deadline.
type QARecheck struct{ Deadline time.Time }

// QAFixFiled is the user's fix: the Scheduler filed the fix Issue Issue.
type QAFixFiled struct{ Issue string }

// RunSeen is a level, not an edge. Each run step of a Lead in Running sends
// it with the facts of the run: Done when the Project's work merged and
// passed QA, Closed for a dependency that closed with no merge, and Waits
// for an Issue that waits at the build threshold. A repeat changes nothing
// (ARCH-LIFE-011).
type RunSeen struct {
	Done          bool
	Closed, Waits string
}

// GitHub signals.

type PROpen struct{}
type Pushed struct{}

// PRSeen is a level, not an edge. Each poll of an open PR sends it with the
// PR's current facts, after the poll's edge Signals. A repeat changes nothing.
type PRSeen struct{ Facts PRFacts }

// ReviewBotLate is the Scheduler's timer: the Task has been in CI running
// long enough that a review bot that reviews the head would have scored it.
type ReviewBotLate struct{}

// PromptStalled is the Scheduler's timer: the prompt for Stage has waited too
// long on a Worker that has never reported a program status.
type PromptStalled struct{ Stage Stage }

type ReviewCommented struct{}
type ReviewChangesRequested struct{}
type ReviewAdditionalAuthors struct{}
type PRMerged struct{}

// Review signals. Each is a level, not an edge: the Scheduler computes it from
// the reviewed PR's current state on each full poll.

// PRReviewed means the user submitted a review after the Task was added. A
// pending review is not submitted.
type PRReviewed struct{}

// PRClosed means the PR closed without a merge. Number is the PR's number, or
// 0 when the sender does not know it.
type PRClosed struct{ Number int }

func (PRMerge) Name() string                 { return "pr-merge" }
func (TaskClosed) Name() string              { return "task-closed" }
func (TabClosed) Name() string               { return "tab-closed" }
func (TabOpened) Name() string               { return "tab-opened" }
func (Rerun) Name() string                   { return "rerun" }
func (RunProject) Name() string              { return "run" }
func (StopRun) Name() string                 { return "run-stop" }
func (RunSeen) Name() string                 { return "run-seen" }
func (WorkerDone) Name() string              { return "done" }
func (WorkerStatus) Name() string            { return "status" }
func (WorkerExited) Name() string            { return "exited" }
func (AskedLead) Name() string               { return "asked-lead" }
func (LeadAnswered) Name() string            { return "lead-answered" }
func (SetupFailed) Name() string             { return "setup-failed" }
func (PROpen) Name() string                  { return "pr-open" }
func (Pushed) Name() string                  { return "pushed" }
func (PRSeen) Name() string                  { return "pr-seen" }
func (ReviewCommented) Name() string         { return "review-commented" }
func (ReviewChangesRequested) Name() string  { return "review-changes-requested" }
func (ReviewAdditionalAuthors) Name() string { return "review-additional-authors" }
func (PRMerged) Name() string                { return "pr-merged" }
func (ReviewBotLate) Name() string           { return "review-bot-late" }
func (PromptStalled) Name() string           { return "prompt-stalled" }
func (PRReviewed) Name() string              { return "pr-reviewed" }
func (PRClosed) Name() string                { return "pr-closed" }
func (QADue) Name() string                   { return "qa-due" }
func (QAExpired) Name() string               { return "qa-expired" }
func (QAWait) Name() string                  { return "qa-wait" }
func (QAPass) Name() string                  { return "qa-pass" }
func (QAFail) Name() string                  { return "qa-fail" }
func (QAAccept) Name() string                { return "qa-accept" }
func (QARecheck) Name() string               { return "qa-recheck" }
func (QAFixFiled) Name() string              { return "qa-fix-filed" }

func (PRMerge) signal()                 {}
func (TaskClosed) signal()              {}
func (TabClosed) signal()               {}
func (TabOpened) signal()               {}
func (Rerun) signal()                   {}
func (RunProject) signal()              {}
func (StopRun) signal()                 {}
func (RunSeen) signal()                 {}
func (WorkerDone) signal()              {}
func (WorkerStatus) signal()            {}
func (WorkerExited) signal()            {}
func (AskedLead) signal()               {}
func (LeadAnswered) signal()            {}
func (SetupFailed) signal()             {}
func (PROpen) signal()                  {}
func (Pushed) signal()                  {}
func (PRSeen) signal()                  {}
func (ReviewCommented) signal()         {}
func (ReviewChangesRequested) signal()  {}
func (ReviewAdditionalAuthors) signal() {}
func (PRMerged) signal()                {}
func (ReviewBotLate) signal()           {}
func (PromptStalled) signal()           {}
func (PRReviewed) signal()              {}
func (PRClosed) signal()                {}
func (QADue) signal()                   {}
func (QAExpired) signal()               {}
func (QAWait) signal()                  {}
func (QAPass) signal()                  {}
func (QAFail) signal()                  {}
func (QAAccept) signal()                {}
func (QARecheck) signal()               {}
func (QAFixFiled) signal()              {}

// Effect is work the Scheduler must do after a transition, in order.
type Effect interface{ effect() }

// PromptWorker gives the Task's one Worker the prompt of Stage. It opens the
// Worker first when the Task has none.
type PromptWorker struct{ Stage Stage }

type Merge struct{}

// Cleanup closes the Task's tab if it has one, removes its worktree, and
// removes the Repo session when it is empty. WhenIdle waits until the Worker
// stops working, so a QA Worker that passed can finish its turn.
type Cleanup struct{ WhenIdle bool }

// TrackerStatus writes the mapped Tracker status for a lifecycle event:
// started, in_review, merged, closed, or qa_passed.
type TrackerStatus struct{ Event string }

// StartQA adds the QA Task of a build Task that merged, when its Repo has QA
// on (ARCH-QA-002).
type StartQA struct{}

// CompleteProject marks a Lead's Project completed in its Tracker, after
// the user's close in Project done (PROD-PROJ-014).
type CompleteProject struct{}

func (PromptWorker) effect()    {}
func (Merge) effect()           {}
func (Cleanup) effect()         {}
func (TrackerStatus) effect()   {}
func (StartQA) effect()         {}
func (CompleteProject) effect() {}
