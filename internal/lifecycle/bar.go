package lifecycle

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// LandingBar is what a build Task's PR must meet for the Task to be in Ready
// to land. A Task keeps the bar that it had at Intake.
//
// The zero LandingBar is the bar from before the Landing bar: every check
// gates, threads never gate, and every requested reviewer must approve. A Task
// stored before the Landing bar decodes to it and keeps those rules.
type LandingBar struct {
	Checks    CheckRule    `json:"checks"`
	Threads   ThreadRule   `json:"threads"`
	Approvals ApprovalRule `json:"approvals"`
	// Bot is the review bot gate, or nil for a Repo with no [review_bot] table.
	Bot *ReviewGate `json:"bot,omitempty"`
}

// CheckRule says which checks of a PR gate its Landing bar.
type CheckRule uint8

// The CheckRules.
const (
	AllChecks      CheckRule = iota // every check gates
	RequiredChecks                  // the base branch's required checks gate
)

// ThreadRule says when a review thread no longer keeps a PR from its
// Landing bar.
type ThreadRule uint8

// The ThreadRules.
const (
	IgnoredThreads  ThreadRule = iota // threads never gate
	ResolvedThreads                   // each thread is resolved
	RepliedThreads                    // each thread is resolved, and the user replied in each thread that someone else opened
)

// ApprovalRule says which reviews must approve a PR.
type ApprovalRule uint8

// The ApprovalRules.
const (
	RequestedApprovals ApprovalRule = iota // the required reviews and every open review request
	RequiredApprovals                      // the reviews that the base branch requires
)

// One list per rule gives both its text and its parse, so they cannot drift.
var (
	checkRuleNames    = []string{AllChecks: "all", RequiredChecks: "required"}
	threadRuleNames   = []string{IgnoredThreads: "ignored", ResolvedThreads: "resolved", RepliedThreads: "replied"}
	approvalRuleNames = []string{RequestedApprovals: "requested", RequiredApprovals: "required"}
)

// CheckRuleNames returns the names of the CheckRules, in their order.
func CheckRuleNames() []string { return slices.Clone(checkRuleNames) }

// ThreadRuleNames returns the names of the ThreadRules, in their order.
func ThreadRuleNames() []string { return slices.Clone(threadRuleNames) }

// ApprovalRuleNames returns the names of the ApprovalRules, in their order.
func ApprovalRuleNames() []string { return slices.Clone(approvalRuleNames) }

// String returns the name of the rule in the configuration, for example all.
func (r CheckRule) String() string { return checkRuleNames[r] }

// String returns the name of the rule in the configuration, for example replied.
func (r ThreadRule) String() string { return threadRuleNames[r] }

// String returns the name of the rule in the configuration, for example required.
func (r ApprovalRule) String() string { return approvalRuleNames[r] }

// MarshalText saves the rule by its name.
func (r CheckRule) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// MarshalText saves the rule by its name.
func (r ThreadRule) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// MarshalText saves the rule by its name.
func (r ApprovalRule) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// UnmarshalText reads a rule by its name. An unknown name is an error.
func (r *CheckRule) UnmarshalText(b []byte) error { return parseRule(r, checkRuleNames, b) }

// UnmarshalText reads a rule by its name. An unknown name is an error.
func (r *ThreadRule) UnmarshalText(b []byte) error { return parseRule(r, threadRuleNames, b) }

// UnmarshalText reads a rule by its name. An unknown name is an error.
func (r *ApprovalRule) UnmarshalText(b []byte) error { return parseRule(r, approvalRuleNames, b) }

func parseRule[R ~uint8](r *R, names []string, b []byte) error {
	i := slices.Index(names, string(b))
	if i < 0 {
		return fmt.Errorf("%q is not one of %s", b, strings.Join(names, ", "))
	}
	*r = R(i)
	return nil
}

// PRFacts is what one poll saw on a build Task's PR. The GitHub adapter builds
// it. Only LandingBar.Measure reads it.
type PRFacts struct {
	Head     string
	Draft    bool
	Conflict bool
	// Checks holds each check on Head. It also holds each required check that
	// GitHub has not made on Head yet, as pending.
	Checks []Check
	// ChecksDue is true when Head has no checks and the base branch has some.
	// GitHub makes a push's checks a few seconds after the push.
	ChecksDue bool
	// Score is the review bot's score for Head. It is nil until the bot scores
	// Head, and for a PR that no bot gates.
	Score   *int
	Threads []Thread
	// ThreadsOver is true when the PR has more review threads than the poll
	// reads.
	ThreadsOver bool
	// Feedback holds the time of each comment that a person other than the
	// user wrote outside a review thread: a comment in the PR conversation,
	// or a review with a body or a request for changes.
	Feedback []time.Time
	// Decision is GitHub's reviewDecision. It counts only the reviews that
	// the base branch requires.
	Decision Decision
	// Requested counts the open review requests, required or not.
	Requested int
	// Reviewed is true when a person other than the user reviewed the PR.
	// ChangesRequested is true when such a person's latest review, or GitHub's
	// decision, requests changes. Neither gates. They are for the text.
	Reviewed, ChangesRequested bool
}

// Check is one check of the head commit of a PR.
type Check struct {
	Name     string
	State    CheckState
	Required bool // the base branch's rules require it
}

// CheckState is the state of a Check.
type CheckState uint8

// The CheckStates.
const (
	CheckPending CheckState = iota
	CheckPassed
	CheckFailed
)

// Thread is one review thread of a PR.
type Thread struct {
	Bot      bool // a bot account opened it
	Mine     bool // the user opened it. Workers post as the user.
	Resolved bool
	Replied  bool // the user wrote a comment after the first one
}

// Decision is GitHub's review decision on a PR.
type Decision uint8

// The Decisions.
const (
	DecisionNone     Decision = iota // the base branch requires no review
	DecisionRequired                 // REVIEW_REQUIRED
	DecisionApproved                 // APPROVED
	DecisionChanges                  // CHANGES_REQUESTED
)

// Standing is a PR measured against a Landing bar. The reducer keeps the
// latest one on the Task. The zero Standing meets every bar.
type Standing struct {
	Head     string   `json:"head,omitempty"`
	Conflict bool     `json:"conflict,omitempty"`
	Failed   []string `json:"failed,omitempty"` // the gating checks that failed. CI debug fixes these.
	// Pending counts the gating checks that run or that GitHub has not made
	// yet. It is at least 1 when the head's checks are due.
	Pending  int  `json:"pending,omitempty"`
	Draft    bool `json:"draft,omitempty"`
	ScoreDue bool `json:"score_due,omitempty"` // a bot gates the PR and has not scored Head
	// Score is the review bot's score for Head, or nil. ScoreLow is true when
	// it is below the minimum.
	Score    *int        `json:"score,omitempty"`
	ScoreLow bool        `json:"score_low,omitempty"`
	Threads  OpenThreads `json:"threads,omitzero"`
	// Comments counts the Feedback that no Responding round has taken yet.
	Comments int `json:"comments,omitempty"`
	// Unapproved is true when the reviews that the bar asks for have not
	// approved. Review keeps GitHub's decision for the text.
	Unapproved bool     `json:"unapproved,omitempty"`
	Review     Decision `json:"review,omitempty"`
	// Reviewed and Changes keep PRFacts' Reviewed and ChangesRequested.
	Reviewed bool `json:"reviewed,omitempty"`
	Changes  bool `json:"changes,omitempty"`
	// Optional lists the optional checks that failed. People see them, and
	// nothing acts on them.
	Optional []string `json:"optional,omitempty"`
}

// OpenThreads counts the review threads that the bar's rule does not count as
// done, by who opened them.
type OpenThreads struct {
	Bot    int `json:"bot,omitempty"`
	People int `json:"people,omitempty"`
	// Unread is true when the PR has threads past the ones that the poll
	// reads. lineup cannot tell who opened them or whether they are done, so
	// they keep the bar unmet.
	Unread bool `json:"unread,omitempty"`
}

// Total counts the open threads.
func (o OpenThreads) Total() int { return o.Bot + o.People }

// Open reports whether the threads keep the bar unmet: a thread is open, or
// the PR has threads that the poll did not read.
func (o OpenThreads) Open() bool { return o.Total() > 0 || o.Unread }

// Measure applies the bar to one poll's facts.
func (b LandingBar) Measure(f PRFacts) Standing {
	s := Standing{Head: f.Head, Conflict: f.Conflict, Draft: f.Draft, Review: f.Decision, Reviewed: f.Reviewed, Changes: f.ChangesRequested}
	noneRequired := !slices.ContainsFunc(f.Checks, func(c Check) bool { return c.Required })
	for _, c := range f.Checks {
		gates := b.Checks == AllChecks || c.Required || noneRequired
		switch {
		case gates && c.State == CheckFailed:
			s.Failed = addName(s.Failed, c.Name)
		case gates && c.State == CheckPending:
			s.Pending++
		case c.State == CheckFailed:
			s.Optional = addName(s.Optional, c.Name)
		}
	}
	if f.ChecksDue {
		s.Pending = max(s.Pending, 1)
	}
	if g := b.Bot; g != nil {
		s.Score = f.Score
		s.ScoreDue = f.Score == nil
		s.ScoreLow = f.Score != nil && *f.Score < g.MinScore
	}
	for _, t := range f.Threads {
		done := b.Threads == IgnoredThreads || t.Resolved && (b.Threads == ResolvedThreads || t.Mine || t.Replied)
		switch {
		case done:
		case t.Bot:
			s.Threads.Bot++
		default:
			s.Threads.People++
		}
	}
	s.Threads.Unread = f.ThreadsOver && b.Threads != IgnoredThreads
	required := f.Decision == DecisionRequired || f.Decision == DecisionChanges
	s.Unapproved = required || b.Approvals == RequestedApprovals && f.Decision != DecisionApproved && f.Requested > 0
	return s
}

// newFeedback counts the Feedback that came after taken. With
// IgnoredThreads, people's comments gate no more than their threads do.
func (b LandingBar) newFeedback(f PRFacts, taken time.Time) int {
	if b.Threads == IgnoredThreads {
		return 0
	}
	n := 0
	for _, at := range f.Feedback {
		if at.After(taken) {
			n++
		}
	}
	return n
}

// latest is the time of the newest Feedback, or the zero time.
func latest(f PRFacts) time.Time {
	var out time.Time
	for _, at := range f.Feedback {
		if at.After(out) {
			out = at
		}
	}
	return out
}

// reviewStates lists where a PR can stand with its reviewers, strongest first.
// The first row that holds decides the text on the board.
var reviewStates = []struct {
	icon, word string
	has        func(Standing) bool
}{
	{"✗", "changes requested", func(s Standing) bool { return s.Review == DecisionChanges || s.Changes }},
	{"✓", "approved", func(s Standing) bool { return s.Review == DecisionApproved }},
	{"●", "commented", func(s Standing) bool { return s.Reviewed }},
	{"○", "no review yet", func(Standing) bool { return true }},
}

// ReviewState says where a PR stands with its reviewers, for example
// "✓ approved".
func (s Standing) ReviewState() string {
	for _, r := range reviewStates {
		if r.has(s) {
			return r.icon + " " + r.word
		}
	}
	return ""
}

func addName(names []string, name string) []string {
	if slices.Contains(names, name) {
		return names
	}
	return append(names, name)
}

// Gap is one way a PR falls short of its Landing bar.
type Gap uint8

// The Gaps, in the order of gaps.
const (
	NoGap       Gap = iota // the PR meets the bar
	GapConflict            // the PR has a merge conflict
	GapFailed              // a gating check failed
	GapPending             // a gating check runs, or is due
	GapDraft               // the PR is a draft
	GapScoreDue            // the review bot has not scored the head
	GapScoreLow            // the score is below the minimum
	GapThreads             // a review thread is open
	GapComments            // Feedback is new
	GapApproval            // the reviews that the bar asks for have not approved
)

// gaps lists each Gap in the order in which a Task closes them. The first gap
// that a Standing has decides the Stage of a Task that waits on its PR. An
// optional check that failed is no gap. why is the gap's text for people.
var gaps = []struct {
	gap Gap
	has func(Standing) bool
	why func(LandingBar, Standing) string
}{
	{GapConflict, func(s Standing) bool { return s.Conflict }, func(LandingBar, Standing) string { return "conflict" }},
	{GapFailed, func(s Standing) bool { return len(s.Failed) > 0 }, func(_ LandingBar, s Standing) string { return strings.Join(s.Failed, ", ") + " failed" }},
	{GapPending, func(s Standing) bool { return s.Pending > 0 }, func(_ LandingBar, s Standing) string { return count(s.Pending, "check") + " pending" }},
	{GapDraft, func(s Standing) bool { return s.Draft }, func(LandingBar, Standing) string { return "draft" }},
	{GapScoreDue, func(s Standing) bool { return s.ScoreDue }, func(b LandingBar, _ Standing) string { return "waiting for " + b.Bot.Title }},
	{GapScoreLow, func(s Standing) bool { return s.ScoreLow }, func(b LandingBar, s Standing) string { return b.Bot.ScoreText(*s.Score) }},
	{GapThreads, func(s Standing) bool { return s.Threads.Open() }, func(_ LandingBar, s Standing) string { return s.Threads.String() }},
	{GapComments, func(s Standing) bool { return s.Comments > 0 }, func(_ LandingBar, s Standing) string { return count(s.Comments, "new comment") }},
	{GapApproval, func(s Standing) bool { return s.Unapproved }, func(_ LandingBar, s Standing) string {
		if s.Review == DecisionChanges {
			return "changes requested"
		}
		return "needs approval"
	}},
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// String counts the threads for people, for example "2 open threads (1 bot)".
func (o OpenThreads) String() string {
	if o.Unread && o.Total() == 0 {
		return "more threads than lineup reads"
	}
	text := count(o.Total(), "open thread")
	if o.Bot > 0 {
		text += fmt.Sprintf(" (%d bot)", o.Bot)
	}
	if o.Unread {
		text += ", and more threads than lineup reads"
	}
	return text
}

// Has reports whether the PR has the gap g.
func (s Standing) Has(g Gap) bool {
	for _, r := range gaps {
		if r.gap == g {
			return r.has(s)
		}
	}
	return false
}

// Next is the first gap in the order of gaps, or NoGap when the PR meets the bar.
func (s Standing) Next() Gap {
	for _, r := range gaps {
		if r.has(s) {
			return r.gap
		}
	}
	return NoGap
}

// Met reports whether the PR meets the bar.
func (s Standing) Met() bool { return s.Next() == NoGap }

// Explain is the text of the first gap, or "" when the PR meets the bar.
func (b LandingBar) Explain(s Standing) string { return b.why(s.Next(), s) }

// Blocker is the text of the first gap, except the approval gap. ReviewState
// already says that one. It is "" when no other gap holds.
func (b LandingBar) Blocker(s Standing) string {
	if s.Next() == GapApproval {
		return ""
	}
	return b.Explain(s)
}

// Item is one line of the bar's checklist, for people.
type Item struct {
	Gap  Gap // NoGap when the PR meets the item
	Text string
}

// Checklist lists what the bar holds, in the order of gaps. The two check gaps
// share one line. A conflict and a draft show only when the PR has them. The
// list leaves out what the bar does not hold, for example the score with no
// bot, or threads with IgnoredThreads.
func (b LandingBar) Checklist(s Standing) []Item {
	var out []Item
	item := func(met string, gs ...Gap) {
		for _, g := range gs {
			if s.Has(g) {
				out = append(out, Item{g, b.why(g, s)})
				return
			}
		}
		if met != "" {
			out = append(out, Item{NoGap, met})
		}
	}
	item("", GapConflict)
	item(map[CheckRule]string{AllChecks: "checks passed", RequiredChecks: "required checks passed"}[b.Checks], GapFailed, GapPending)
	item("", GapDraft)
	if b.Bot != nil {
		met := ""
		if s.Score != nil {
			met = b.Bot.ScoreText(*s.Score)
		}
		item(met, GapScoreDue, GapScoreLow)
	}
	if b.Threads != IgnoredThreads {
		item("review threads done", GapThreads)
		item("comments answered", GapComments)
	}
	approved := map[ApprovalRule]string{RequestedApprovals: "reviews approved", RequiredApprovals: "required reviews approved"}[b.Approvals]
	if s.Review == DecisionNone {
		approved = "no review required"
	}
	item(approved, GapApproval)
	return out
}

func (b LandingBar) why(g Gap, s Standing) string {
	for _, r := range gaps {
		if r.gap == g {
			return r.why(b, s)
		}
	}
	return ""
}
