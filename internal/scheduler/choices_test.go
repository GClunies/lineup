package scheduler

import (
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
)

// Each Needs you reason, and a reason added later, has a choice
// (PROD-PALETTE-001).
func TestEveryReasonHasAChoice(t *testing.T) {
	reasons := []lifecycle.Reason{"a reason added later"}
	for r := range reasonChoices {
		reasons = append(reasons, r)
	}
	for _, r := range reasons {
		task := TaskView{ID: "T-1", Kind: lifecycle.KindBuild, StageKey: lifecycle.Working.Key(), Group: lifecycle.GroupNeedsYou.String(), Flag: string(r)}
		if len(Choices(task)) == 0 {
			t.Errorf("%s has no choice", r)
		}
	}
}

// stageChoices gives each user Stage its own list of choices, so each Stage
// in Needs you with no flag must have one.
func TestEachStageInNeedsYouWithNoFlagHasChoices(t *testing.T) {
	for _, s := range lifecycle.Stages() {
		in := false
		for _, kind := range []lifecycle.Kind{lifecycle.KindBuild, lifecycle.KindReview, lifecycle.KindQA, lifecycle.KindLead} {
			task := lifecycle.Task{Kind: kind, Stage: s}
			in = in || kind.Has(s) && task.Group() == lifecycle.GroupNeedsYou
		}
		if _, ok := stageChoices[s]; in != ok {
			t.Errorf("%s: in Needs you with no flag %v, has choices %v", s, in, ok)
		}
	}
}
