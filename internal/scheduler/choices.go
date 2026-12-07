package scheduler

import (
	"fmt"
	"slices"

	"github.com/gclunies/lineup/internal/lifecycle"
)

// Choice is one answer to a Task in Needs you (PROD-PALETTE-001).
type Choice struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	TakesText bool   `json:"takes_text,omitempty"`
	// Asks is true when the choice changes something, so the Board asks yes
	// or no first.
	Asks bool `json:"-"`
	// inTab is true when the user makes the choice in the tab, so the Board's
	// next step opens the tab in its place.
	inTab bool
	req   func(t TaskView, text string) (Request, error)
}

// Request is the request that the choice sends for t. text is the user's
// words for a choice that takes text.
func (c Choice) Request(t TaskView, text string) (Request, error) { return c.req(t, text) }

// about is the builder of a choice that sends op about the Task itself.
func about(op string) func(TaskView, string) (Request, error) {
	return func(t TaskView, _ string) (Request, error) { return Request{Op: op, Task: t.ID}, nil }
}

var (
	openTab   = Choice{ID: "open", Title: "Open the tab", req: about("open")}
	restore   = Choice{ID: "open", Title: "Restore the Worker", req: about("open")}
	closeTask = Choice{ID: "close", Title: "Close the Task", Asks: true, req: about("close")}
	closeLead = Choice{ID: "close", Title: "Close the Lead", Asks: true, req: about("close")}
	runIt     = Choice{ID: "run", Title: "Run the Project", Asks: true, req: func(t TaskView, _ string) (Request, error) {
		return Request{Op: "run", Text: t.ID}, nil
	}}
	merge = Choice{ID: "merge", Title: "Merge the PR", Asks: true, req: about("merge")}
	rerun = Choice{ID: "rerun", Title: "Run the Stage again", Asks: true, req: func(t TaskView, _ string) (Request, error) {
		return Request{Op: "rerun", Task: t.ID, Stage: t.StageKey}, nil
	}}
	answer = Choice{ID: "answer", Title: "Answer here", TakesText: true, Asks: true, inTab: true, req: func(t TaskView, text string) (Request, error) {
		return Request{Op: "steer", Task: t.ID, Text: text}, nil
	}}
	workerTab = Choice{ID: "worker", Title: "Open the Worker's tab", req: func(t TaskView, _ string) (Request, error) {
		return Request{Op: "open", Task: t.About}, nil
	}}
	// The user starts the fix Issue as any Issue (PROD-QA-011).
	fix         = Choice{ID: "fix", Title: "Start a fix Task", Asks: true, inTab: true, req: about("qa-fix")}
	accept      = Choice{ID: "accept", Title: "Accept the result", Asks: true, req: about("qa-accept")}
	recheck     = Choice{ID: "recheck", Title: "Check again", Asks: true, req: about("qa-recheck")}
	startAnyway = Choice{ID: "start", Title: "Start anyway", Asks: true, req: startWaiting}
)

// startWaiting starts the work that waits at a threshold, past the threshold,
// because the user said yes: a QA check (PROD-QA-007), or the Issue that
// waits in a Lead's run (PROD-LIFE-022).
func startWaiting(t TaskView, _ string) (Request, error) {
	switch t.Kind {
	case lifecycle.KindQA:
		return Request{Op: "rerun", Task: t.ID, Stage: lifecycle.Verifying.Key()}, nil
	case lifecycle.KindLead:
		return Request{Op: "run", Text: t.ID, OverThreshold: true}, nil
	}
	return Request{}, fmt.Errorf("%s is a %s Task. Start anyway starts only a QA check or the run of a Lead", t.ID, t.Kind)
}

// ReasonChoices lists the choices for each Needs you reason in the order that
// lineup decide lists them, the default first.
var ReasonChoices = map[lifecycle.Reason][]Choice{
	lifecycle.ReasonTabClosed:   {restore, closeTask},
	lifecycle.ReasonQuestion:    {answer, openTab},
	lifecycle.ReasonStopped:     {openTab, closeTask},
	lifecycle.ReasonBudgetSpent: {rerun, openTab, closeTask},
	lifecycle.ReasonPRClosed:    {closeTask, openTab},
	lifecycle.ReasonSetupFailed: {openTab, closeTask},
	// A QA check or a Lead's run sets threshold, and only a run sets
	// dependency closed (PROD-PALETTE-009).
	lifecycle.ReasonThreshold:        {startAnyway, openTab},
	lifecycle.ReasonDependencyClosed: {openTab},
}

// StageChoices lists the choices for a Task in Needs you with no flag, by its
// Stage. Such a Task is in a user Stage: Ready to land, Review ready, QA
// failed, Split ready, or Project done (PROD-PALETTE-001, PROD-QA-010,
// PROD-PALETTE-009).
var StageChoices = map[lifecycle.Stage][]Choice{
	lifecycle.ReadyToLand: {merge, openTab},
	lifecycle.ReviewReady: {openTab, closeTask},
	lifecycle.QAFailed:    {fix, accept, recheck, openTab},
	lifecycle.SplitReady:  {runIt, openTab},
	lifecycle.ProjectDone: {closeLead, openTab},
}

// Choices lists the choices for t. A typed answer needs a Worker to read it.
// A Lead's question about a Worker also opens the Worker's tab
// (PROD-PALETTE-009).
func Choices(t TaskView) []Choice {
	cs, ok := ReasonChoices[lifecycle.Reason(t.Flag)]
	switch {
	case t.Flag == "":
		st, err := lifecycle.ParseStage(t.StageKey)
		if cs, ok = StageChoices[st]; err != nil || !ok {
			cs = []Choice{openTab}
		}
	case !ok:
		cs = []Choice{openTab}
	case t.About != "":
		cs = append(slices.Clone(cs), workerTab)
	}
	if t.Live {
		return cs
	}
	return slices.DeleteFunc(slices.Clone(cs), func(c Choice) bool { return c.TakesText })
}

// NextStep is the choice that the Board runs as the next step of t: its first
// choice, or Open the tab when the user makes the first choice in the tab. A
// Task that is not in Needs you has no next step (PROD-BOARD-035).
func NextStep(t TaskView) (Choice, bool) {
	if t.Group != lifecycle.GroupNeedsYou.String() {
		return Choice{}, false
	}
	if c := Choices(t)[0]; !c.inTab {
		return c, true
	}
	return openTab, true
}
