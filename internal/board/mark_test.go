package board

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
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

// addsOf lists the adds that the Scheduler got, in order.
func addsOf(e *workEnv) []scheduler.Request {
	return slices.DeleteFunc(slices.Clone(e.sched.calls), func(c scheduler.Request) bool { return c.Op != "add" })
}

func issuesOf(adds []scheduler.Request) []string {
	var ids []string
	for _, c := range adds {
		ids = append(ids, c.Issue)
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
	if v := screen(e.m); strings.Contains(v, "/ ENG-9") || !slices.Equal(markedOnScreen(e.m), []string{"ENG-9", "ENG-20"}) {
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
	if v := e.m.View().Content; !strings.Contains(v, "   space        mark or unmark an Issue row") {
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

// While rows are marked, shift+enter on any row opens the skill picker once.
// The pick starts every marked Issue with that skill, in Board order, and the
// marks clear (PROD-BOARD-031).
func TestShiftEnterWithMarkedRowsStartsEveryMarkedIssueWithOneSkillPick(t *testing.T) {
	for _, sel := range []string{"ENG-9", "ENG-20", headingKey("Up next")} {
		e := markEnv(t, 0)
		e.mark("LOCAL-1", "ENG-20")
		e.m.sel = sel
		e.press("shift+enter")
		if v := screen(e.m); !strings.Contains(v, "Which skill for 2 Issues?") {
			t.Fatalf("shift+enter on %s: want the skill picker for the 2 marked Issues:\n%s", sel, v)
		}
		e.press("down", "enter")
		adds := addsOf(e)
		if got := issuesOf(adds); len(e.sched.calls) != 2 || !slices.Equal(got, []string{"LOCAL-1", "ENG-20"}) {
			t.Fatalf("shift+enter on %s: ops %v adds %v, want the adds of LOCAL-1, then ENG-20", sel, e.sched.ops(), got)
		}
		for _, c := range adds {
			if !maps.Equal(c.Set, map[string]string{"skill": "kit:test-first"}) || c.OverThreshold {
				t.Errorf("shift+enter on %s: add %+v, want the skill kit:test-first and no yes", sel, c)
			}
		}
		if got := markedOnScreen(e.m); len(got) != 0 {
			t.Errorf("shift+enter on %s: marked rows %v after the start, want none", sel, got)
		}
		if want := "start LOCAL-1, ENG-20 ok · kit:test-first"; e.m.status != want || e.m.statusE {
			t.Errorf("shift+enter on %s: status %q, want %q", sel, e.m.status, want)
		}
	}
}

// While rows are marked, the footer and the tap menu of every row name the
// start of the marked rows first (PROD-BOARD-031).
func TestEveryRowNamesTheStartOfTheMarkedRows(t *testing.T) {
	e := markEnv(t, 0)
	e.m = feed(e.m, boardMsg(fixture()))
	e.mark("ENG-20", "ENG-9")
	for _, sel := range []string{"ENG-9", "LOCAL-1", "ENG-601", headingKey("Up next")} {
		e.m.sel = sel
		lines := strings.Split(footerAt(e.m, 200), "\n")
		if h := lines[len(lines)-1]; !strings.HasPrefix(h, " shift+enter start 2 marked   ") || strings.Count(h, "shift+enter") != 1 {
			t.Errorf("%s: hints %q, want shift+enter start 2 marked first and once", sel, h)
		}
	}
	if m, _ := tap(t, e.m, "ENG-601"); !shows(m, "start 2 marked") {
		t.Fatalf("the menu of a Task row has no start of the marked rows:\n%s", screen(m))
	}
}

// Marked rows that would take the build count past its threshold ask once,
// before any add. y starts every marked Issue with the yes, and any other key
// starts none and keeps the marks (PROD-BOARD-032).
func TestAStartOfMarkedRowsPastTheThresholdAsksOnce(t *testing.T) {
	ask := func(t *testing.T) *workEnv {
		t.Helper()
		e := markEnv(t, 4)
		e.mark("ENG-20", "ENG-9")
		e.press("shift+enter", "enter")
		if f := footerAt(e.m, 100); len(e.sched.calls) != 0 || !strings.Contains(f, "6 build Tasks, threshold 5. Start anyway? (y/n)") {
			t.Fatalf("ops %v, footer %q, want no add and the question", e.sched.ops(), f)
		}
		return e
	}
	e := ask(t)
	e.press("y")
	adds := addsOf(e)
	if got := issuesOf(adds); len(e.sched.calls) != 2 || !slices.Equal(got, []string{"ENG-9", "ENG-20"}) {
		t.Fatalf("y: ops %v adds %v, want the adds of ENG-9, then ENG-20", e.sched.ops(), got)
	}
	for _, c := range adds {
		if !c.OverThreshold {
			t.Errorf("y: add %+v, want the yes", c)
		}
	}
	if got := markedOnScreen(e.m); len(got) != 0 {
		t.Errorf("y: marked rows %v, want none", got)
	}
	for _, k := range []string{"n", "esc"} {
		e := ask(t)
		e.press(k)
		if got := markedOnScreen(e.m); len(e.sched.calls) != 0 || e.m.status != "start cancelled" || !slices.Equal(got, []string{"ENG-9", "ENG-20"}) {
			t.Errorf("%s: ops %v, status %q, marked rows %v, want no add, start cancelled, and both marks", k, e.sched.ops(), e.m.status, got)
		}
	}
}

// Marked rows that take the build count up to its threshold start with no
// question.
func TestMarkedRowsUpToTheThresholdStartWithNoQuestion(t *testing.T) {
	e := markEnv(t, 3)
	e.mark("ENG-20", "ENG-9")
	e.press("shift+enter", "enter")
	adds := addsOf(e)
	if len(adds) != 2 || adds[0].OverThreshold || adds[1].OverThreshold || e.m.mode != modeNormal {
		t.Fatalf("adds %+v, mode %d, want two adds with no yes and no question", adds, e.m.mode)
	}
}

// The marked Issues with a Repo mapping start first. Then the Repo picker
// opens for each marked Issue with no mapping, in turn. esc skips only that
// Issue, and a pick sends its add with the skill (PROD-BOARD-033).
func TestTheRepoPickerOpensForEachMarkedIssueWithNoRepoMappingInTurn(t *testing.T) {
	e := markEnv(t, 0)
	e.sched.errs["add ENG-20"] = errors.New(noMapping + " for ENG-20: pass a repo")
	e.sched.errs["add LOCAL-1"] = errors.New(noMapping + " for LOCAL-1: pass a repo")
	e.mark("ENG-20", "ENG-9", "LOCAL-1")
	e.press("shift+enter", "down", "enter")
	if got := issuesOf(addsOf(e)); !slices.Equal(got, []string{"ENG-9", "LOCAL-1", "ENG-20"}) {
		t.Fatalf("adds %v, want one add of each marked Issue", got)
	}
	if v := screen(e.m); !strings.Contains(v, "Which Repo for LOCAL-1?") || !strings.Contains(v, "start ENG-9 ok · kit:test-first") {
		t.Fatalf("want the Repo picker for LOCAL-1 under the start of ENG-9:\n%s", v)
	}
	e.press("esc")
	if v := screen(e.m); !strings.Contains(v, "Which Repo for ENG-20?") || !strings.Contains(v, "start LOCAL-1 cancelled") {
		t.Fatalf("esc must skip only LOCAL-1:\n%s", v)
	}
	e.press("enter")
	c := lastAdd(t, e)
	if len(addsOf(e)) != 4 || c.Issue != "ENG-20" || c.Repo != "/Users/g/repos/acme/data" || c.Set["skill"] != "kit:test-first" || e.m.mode != modeNormal {
		t.Fatalf("adds %v, last %+v, mode %d, want the add of ENG-20 with the Repo and the skill, then the keys back", issuesOf(addsOf(e)), c, e.m.mode)
	}
}

// The Repo pick of a marked Issue after the yes to the threshold question
// sends the yes too.
func TestARepoPickAfterTheYesSendsTheYes(t *testing.T) {
	e := markEnv(t, 4)
	e.sched.errs["add ENG-20"] = errors.New(noMapping + " for ENG-20: pass a repo")
	e.mark("ENG-20", "ENG-9")
	e.press("shift+enter", "enter", "y")
	if v := screen(e.m); !strings.Contains(v, "Which Repo for ENG-20?") {
		t.Fatalf("want the Repo picker for ENG-20:\n%s", v)
	}
	e.press("enter")
	if c := lastAdd(t, e); len(addsOf(e)) != 3 || c.Issue != "ENG-20" || c.Repo == "" || !c.OverThreshold {
		t.Fatalf("adds %v, last %+v, want the add of ENG-20 with the Repo and the yes", issuesOf(addsOf(e)), c)
	}
}

// The status names each start that failed, with its error, after the starts
// that worked, in the error style.
func TestTheStartOfMarkedRowsNamesEachFailure(t *testing.T) {
	e := markEnv(t, 0)
	e.sched.errs["add ENG-9"] = errors.New("boom")
	e.sched.errs["add LOCAL-1"] = errors.New("repo not set up: acme/data")
	e.mark("ENG-20", "ENG-9", "LOCAL-1")
	e.press("shift+enter", "enter")
	if want := "start ENG-20 ok; ENG-9: boom; LOCAL-1: acme/data is not set up"; e.m.status != want || !e.m.statusE {
		t.Fatalf("status %q error %v, want %q in the error style", e.m.status, e.m.statusE, want)
	}
}

// A marked row that the filter hides still starts (PROD-BOARD-031).
func TestAMarkedRowThatTheFilterHidesStillStarts(t *testing.T) {
	e := markEnv(t, 0)
	e.mark("ENG-9", "LOCAL-1")
	e.press("/", "ENG-9", "enter")
	if strings.Contains(bodyOf(e.m), "LOCAL-1") {
		t.Fatalf("the filter shows LOCAL-1:\n%s", screen(e.m))
	}
	e.press("shift+enter", "enter")
	if got := issuesOf(addsOf(e)); !slices.Equal(got, []string{"ENG-9", "LOCAL-1"}) {
		t.Fatalf("adds %v, want ENG-9 and the hidden LOCAL-1", got)
	}
}

// A marked Issue that a Task now holds is no row, so it drops out of the
// start.
func TestAMarkedIssueThatATaskHoldsDropsOut(t *testing.T) {
	e := markEnv(t, 0)
	e.mark("ENG-9", "LOCAL-1")
	e.m = feed(e.m, boardMsg(scheduler.BoardView{Thresholds: builds(1, 5),
		Tasks: []scheduler.TaskView{tv("ENG-9", lifecycle.Working, "data", "Title of ENG-9", "", 0)}}))
	e.m.sel = "ENG-20"
	e.press("shift+enter")
	if v := screen(e.m); !strings.Contains(v, "Which skill for LOCAL-1?") {
		t.Fatalf("want the skill picker for LOCAL-1 only:\n%s", v)
	}
	e.press("enter")
	if got := issuesOf(addsOf(e)); !slices.Equal(got, []string{"LOCAL-1"}) {
		t.Fatalf("adds %v, want LOCAL-1 only", got)
	}
}
