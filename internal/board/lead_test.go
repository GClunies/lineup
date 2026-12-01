package board

import (
	"strings"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// The Board lists a Lead in the group of its Stage: Shaping in Working, and
// Split ready in Needs you (PROD-PROJ-006).
func TestTheBoardListsALeadInTheGroupOfItsStage(t *testing.T) {
	for _, c := range []struct {
		st          lifecycle.Stage
		group, word string
	}{
		{lifecycle.Shaping, "Working", "shaping"},
		{lifecycle.SplitReady, "Needs you", "split ready"},
	} {
		task := tv("LEAD-1", c.st, "api", "Billing", "", time.Hour)
		task.Kind = lifecycle.KindLead
		m := openAll(newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: []scheduler.TaskView{task}}))
		out := screen(m)
		if headingCount(out, c.group) != 1 {
			t.Errorf("%s: want LEAD-1 in %s:\n%s", c.st, c.group, out)
		}
		if l := lineOf(t, out, "LEAD-1"); !strings.Contains(l, "  "+c.word) {
			t.Errorf("%s: the row %q lacks the status word %q", c.st, l, c.word)
		}
	}
}
