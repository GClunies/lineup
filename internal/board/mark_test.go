package board

import (
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/scheduler"
)

// markEnv is startEnv with every group open and a build count of n out of 5.
// The work view shows ENG-20 in Backlog, then ENG-9 and LOCAL-1 in Up next.
func markEnv(t *testing.T, n int) *workEnv {
	t.Helper()
	e := startEnv(t, "kit:test-first")
	e.m = openAll(feed(e.m, boardMsg(scheduler.BoardView{Thresholds: builds(n, 5)})))
	return e
}

// mark selects each row and presses space on it.
func (e *workEnv) mark(ids ...string) {
	for _, id := range ids {
		e.m.sel = id
		e.press("space")
	}
}

// markedOnScreen lists the rows that show ✓, in screen order.
func markedOnScreen(m Model) []string {
	var ids []string
	for _, l := range strings.Split(bodyOf(m), "\n") {
		if _, rest, ok := strings.Cut(l, "✓"); ok {
			ids = append(ids, strings.Fields(rest)[0])
		}
	}
	return ids
}

// space marks the selected Issue row, and again unmarks it. A marked row
// shows ✓ after the marker. space on a Task row does nothing (PROD-BOARD-031).
func TestSpaceMarksAndUnmarksTheSelectedIssueRow(t *testing.T) {
	e := markEnv(t, 0)
	e.mark("ENG-9")
	if got := markedOnScreen(e.m); !slices.Equal(got, []string{"ENG-9"}) {
		t.Fatalf("marked rows %v, want ENG-9:\n%s", got, screen(e.m))
	}
	if l := lineOf(t, screen(e.m), "ENG-9"); !strings.Contains(l, "▸✓ENG-9") {
		t.Fatalf("the selected marked row %q, want ✓ after the marker", l)
	}
	e.mark("LOCAL-1", "ENG-9")
	if got := markedOnScreen(e.m); !slices.Equal(got, []string{"LOCAL-1"}) {
		t.Fatalf("marked rows %v, want LOCAL-1 after a second space on ENG-9:\n%s", got, screen(e.m))
	}
	e.m = feed(e.m, boardMsg(fixture()))
	e.mark("ENG-601")
	if got := markedOnScreen(e.m); !slices.Equal(got, []string{"LOCAL-1"}) || len(e.sched.calls) != 0 {
		t.Fatalf("space on a Task row: marked rows %v, ops %v, want no change", got, e.sched.ops())
	}
}

// esc clears the filter first, and then every mark (PROD-BOARD-031).
func TestEscClearsTheFilterThenTheMarks(t *testing.T) {
	e := markEnv(t, 0)
	e.mark("ENG-20", "ENG-9")
	e.press("/", "ENG-9", "enter", "esc")
	if v := screen(e.m); strings.Contains(v, "/ ENG-9") || !slices.Equal(markedOnScreen(e.m), []string{"ENG-20", "ENG-9"}) {
		t.Fatalf("the first esc must clear only the filter:\n%s", v)
	}
	e.press("esc")
	if got := markedOnScreen(e.m); len(got) != 0 || e.m.status != "marks cleared" {
		t.Fatalf("marked rows %v, status %q, want no marks and marks cleared", got, e.m.status)
	}
}

// The footer names space on an Issue row, as unmark on a marked one, and esc
// while rows are marked. The help lists space.
func TestTheFooterAndTheHelpNameTheMarkKeys(t *testing.T) {
	e := markEnv(t, 0)
	e.mark("ENG-9")
	hints := func(sel string) string {
		e.m.sel = sel
		lines := strings.Split(footerAt(e.m, 200), "\n")
		return lines[len(lines)-1]
	}
	for sel, want := range map[string]string{"ENG-9": "space unmark", "LOCAL-1": "space mark"} {
		if h := hints(sel); !strings.Contains(h, want) || !strings.Contains(h, "esc clear marks") {
			t.Errorf("%s: hints %q, want %q and esc clear marks", sel, h, want)
		}
	}
	e.press("esc")
	if h := hints("ENG-9"); strings.Contains(h, "esc") {
		t.Errorf("hints %q, want no esc with no mark", h)
	}
	e.press("?")
	if v := e.m.View(); !strings.Contains(v, "   space    mark or unmark an Issue row") {
		t.Fatalf("the help does not list space:\n%s", v)
	}
}

// A tap on an Issue row offers mark, and a tap on mark marks the row
// (PROD-BOARD-014).
func TestATappedMarkMarksTheRow(t *testing.T) {
	e := markEnv(t, 0)
	m, _ := tap(t, e.m, "ENG-9")
	m, cmd := tap(t, m, "mark")
	m = drain(m, cmd)
	if got := markedOnScreen(m); !slices.Equal(got, []string{"ENG-9"}) {
		t.Fatalf("marked rows %v, want ENG-9:\n%s", got, screen(m))
	}
	if m, _ = tap(t, m, "ENG-9"); !shows(m, "unmark") {
		t.Fatalf("the menu of a marked row has no unmark:\n%s", screen(m))
	}
}
