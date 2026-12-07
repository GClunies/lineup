package board

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gclunies/lineup/internal/lifecycle"
)

// lineWith is the screen line that shows text, as the user sees it.
func lineWith(t *testing.T, m Model, text string) int {
	t.Helper()
	for i, l := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if strings.Contains(l, text) {
			return i
		}
	}
	t.Fatalf("no line shows %q:\n%s", text, ansi.Strip(m.View().Content))
	return -1
}

func tapAt(m Model, x, y int) (Model, tea.Cmd) {
	t, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	return t.(Model), cmd
}

// tap taps the line that shows text, near its left end.
func tap(t *testing.T, m Model, text string) (Model, tea.Cmd) {
	t.Helper()
	return tapAt(m, 4, lineWith(t, m, text))
}

func wheel(m Model, b tea.MouseButton) Model {
	t, _ := m.Update(tea.MouseWheelMsg{X: 4, Y: 5, Button: b})
	return t.(Model)
}

func shows(m Model, text string) bool { return strings.Contains(ansi.Strip(m.View().Content), text) }

func TestATapOnATaskRowOpensItsActionsAndATapRunsOne(t *testing.T) {
	f := &fakeClient{}
	m := newModel(f, fixture())
	m, _ = tap(t, m, "ENG-592")
	if m.sel != "ENG-592" {
		t.Fatalf("selection = %s, want the tapped row", m.sel)
	}
	for _, s := range []string{"go to the Worker", "preview", "details", "close", "back"} {
		if !shows(m, s) {
			t.Errorf("the menu has no %q:\n%s", s, ansi.Strip(m.View().Content))
		}
	}
	if shows(m, "merge") || shows(m, "Rate limit login") {
		t.Errorf("the menu shows an action or a row that is not ENG-592's:\n%s", ansi.Strip(m.View().Content))
	}
	m, cmd := tap(t, m, "go to the Worker")
	m = run(m, cmd)
	if got := f.ops(); !slices.Equal(got, []string{"open"}) || f.calls[0].Task != "ENG-592" {
		t.Fatalf("ops = %v %+v, want open ENG-592", got, f.calls)
	}
	if !shows(m, "Rate limit login") {
		t.Fatalf("the rows did not come back after the pick:\n%s", ansi.Strip(m.View().Content))
	}
}

func TestBackClosesTheMenuAndRunsNothing(t *testing.T) {
	f := &fakeClient{}
	m := newModel(f, fixture())
	m, _ = tap(t, m, "ENG-592")
	m, cmd := tap(t, m, "back")
	m = run(m, cmd)
	if len(f.calls) != 0 || !shows(m, "Rate limit login") {
		t.Fatalf("back ran %v or left the menu open:\n%s", f.ops(), ansi.Strip(m.View().Content))
	}
	m, _ = tap(t, m, "ENG-592")
	m, _ = press(m, "esc")
	if !shows(m, "Rate limit login") {
		t.Fatal("esc did not close the menu")
	}
}

func TestATapOnAHeadingOpensOrClosesTheGroup(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	if shows(m, "ENG-560") {
		t.Fatal("Done starts closed")
	}
	m, _ = tap(t, m, "Done 1")
	if !shows(m, "ENG-560") {
		t.Fatalf("a tap on Done did not open it:\n%s", ansi.Strip(m.View().Content))
	}
	m, _ = tap(t, m, "Done 1")
	if shows(m, "ENG-560") {
		t.Fatal("a second tap on Done did not close it")
	}
}

func TestATapFindsTheRowUnderTheFilterLine(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	m, _ = press(m, "/", "F", "i", "x", "enter")
	if !shows(m, "Fix flaky test") || shows(m, "Rate limit login") {
		t.Fatalf("the filter did not apply:\n%s", ansi.Strip(m.View().Content))
	}
	m, _ = tap(t, m, "Fix flaky test")
	if m.sel != "ENG-592" || !shows(m, "go to the Worker") {
		t.Fatalf("selection = %s, want ENG-592 with its menu", m.sel)
	}
}

func TestATapFindsTheRowOnAScrolledList(t *testing.T) {
	v := fixture()
	for i := range 40 {
		v.Tasks = append(v.Tasks, tv(fmt.Sprintf("ENG-%d", 800+i), lifecycle.Working, "data", fmt.Sprintf("Job %d", i), "", time.Minute))
	}
	m := newModel(&fakeClient{}, v)
	m.height = 15
	for m.sel != "ENG-830" {
		m, _ = press(m, "j")
	}
	if shows(m, "ENG-588") {
		t.Fatal("the list did not scroll")
	}
	m, _ = tap(t, m, "ENG-827")
	if m.sel != "ENG-827" {
		t.Fatalf("selection = %s, want ENG-827", m.sel)
	}
}

func TestATapBelowTheRowsDoesNothing(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	m, _ = tapAt(m, 4, m.height-3)
	if m.sel != "ENG-588" || !shows(m, "Rate limit login") {
		t.Fatalf("a tap on an empty line changed the Board: sel %s", m.sel)
	}
}

func TestATapOnThePreviewDoesNothing(t *testing.T) {
	f := &fakeClient{capture: "worker screen"}
	m := newModel(f, fixture())
	m, cmd := press(m, "p")
	m = run(m, cmd)
	m, _ = tapAt(m, m.width-5, lineWith(t, m, "ENG-592"))
	if m.sel != "ENG-588" || !shows(m, "ENG-571") {
		t.Fatalf("a tap on the preview changed the Board: sel %s", m.sel)
	}
}

func TestTheWheelMovesTheSelection(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	m = wheel(m, tea.MouseWheelDown)
	if m.sel != "ENG-590" {
		t.Fatalf("wheel down: selection = %s, want ENG-590", m.sel)
	}
	m = wheel(m, tea.MouseWheelUp)
	if m.sel != "ENG-588" {
		t.Fatalf("wheel up: selection = %s, want ENG-588", m.sel)
	}
}

func TestATappedCloseAsksYesOrNoByTap(t *testing.T) {
	f := &fakeClient{}
	m := newModel(f, fixture())
	m, _ = tap(t, m, "ENG-592")
	m, _ = tap(t, m, "close")
	if !shows(m, "yes, close ENG-592") || !shows(m, "no, keep it") {
		t.Fatalf("no yes and no to tap:\n%s", ansi.Strip(m.View().Content))
	}
	m, cmd := tap(t, m, "no, keep it")
	m = run(m, cmd)
	if len(f.calls) != 0 {
		t.Fatalf("no ran %v", f.ops())
	}
	m, _ = tap(t, m, "ENG-592")
	m, _ = tap(t, m, "close")
	m, cmd = tap(t, m, "yes, close ENG-592")
	run(m, cmd)
	if got := f.ops(); !slices.Equal(got, []string{"close"}) || f.calls[0].Task != "ENG-592" {
		t.Fatalf("ops = %v, want close ENG-592", got)
	}
}

// The skill picker takes keys, so the threshold question opens as a menu
// only when the user uses the mouse again before the add fails
// (PROD-BOARD-014).
func TestAStartPastAThresholdAsksByTapAfterTheMouse(t *testing.T) {
	for _, c := range []struct {
		tap string
		yes bool
	}{{"start anyway", true}, {"do not start", false}} {
		e := startEnv(t)
		e.sched.errs["add"] = &lifecycle.OverThresholdError{Kind: lifecycle.ThresholdBuild, Count: 5, Threshold: 5}
		e.press("s")
		m, cmd := press(e.m, "enter")
		m = run(wheel(m, tea.MouseWheelDown), cmd)
		if !shows(m, "6 build Tasks, threshold 5. Start anyway?") || !shows(m, "start anyway") || !shows(m, "do not start") {
			t.Fatalf("no threshold question to tap:\n%s", ansi.Strip(m.View().Content))
		}
		m, cmd = tap(t, m, c.tap)
		m = run(m, cmd)
		last := e.sched.calls[len(e.sched.calls)-1]
		if c.yes && (len(e.sched.calls) != 2 || !last.OverThreshold || last.Issue != "ENG-9") {
			t.Fatalf("%s: calls = %+v, want the add of ENG-9 with the yes", c.tap, e.sched.calls)
		}
		if !c.yes && (len(e.sched.calls) != 1 || m.status != "start cancelled") {
			t.Fatalf("%s: calls = %+v, status %q, want no other add", c.tap, e.sched.calls, m.status)
		}
	}
}

func TestATapOnTheDetailPaneGoesBack(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	m, _ = tap(t, m, "ENG-592")
	m, cmd := tap(t, m, "details")
	m = run(m, cmd)
	if !m.detail {
		t.Fatal("details did not open the detail pane")
	}
	m, _ = tapAt(m, 4, 5)
	if m.detail {
		t.Fatal("a tap on the detail pane did not go back")
	}
}
