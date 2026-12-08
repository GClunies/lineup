package board

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// This file checks the keymap of the Board: each key of each group, on each
// row type, and the keys that the keymap removed (PROD-BOARD-012,
// PROD-BOARD-013, PROD-BOARD-016, PROD-BOARD-035, PROD-BOARD-036,
// PROD-BOARD-037).

// keymapKeys are the keys that the footer hints and the menu of a tap can
// name.
var keymapKeys = []string{"j/k", "g/G", "/", "esc", "enter", "shift+enter", "x", "o", "n", "space", "s", "p", "d", "v", "?", "ctrl+q", "R"}

// quits reports whether cmd, or a command in its batch, quits the program.
func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	switch msg := cmd().(type) {
	case tea.QuitMsg:
		return true
	case tea.BatchMsg:
		return slices.ContainsFunc(msg, quits)
	}
	return false
}

// needs is a Task in Needs you with the flag, and a live Worker when live is
// true.
func needs(id string, st lifecycle.Stage, flag string, live bool) scheduler.TaskView {
	t := tv(id, st, "data", "Title of "+id, flag, time.Minute)
	t.Group, t.Flag, t.Live = "Needs you", flag, live
	return t
}

// kind is t as a Task of kind k.
func kind(t scheduler.TaskView, k lifecycle.Kind) scheduler.TaskView {
	t.Kind = k
	return t
}

// allRows is mineEnv with every group open, the fixture Tasks, and ENG-700
// in Ready to land: a Task row of each sort, a Linear and a local Issue row,
// and the headings.
func allRows(t *testing.T) *workEnv {
	t.Helper()
	e, _ := mineEnv(t)
	v := fixture()
	v.Tasks = append(v.Tasks, tv("ENG-700", lifecycle.ReadyToLand, "data", "Ship the fix", "#1 ✓ approved · ready to land", time.Minute))
	e.m = openAll(feed(e.m, boardMsg(v)))
	e.m.width = 250
	return e
}

// ctrl+q quits in each mode: on the rows, in the help, the filter, each
// picker, the capture box, a question, a menu, and the detail pane
// (PROD-BOARD-036).
func TestCtrlQQuitsInEachMode(t *testing.T) {
	for _, md := range []mode{modeNormal, modeConfirm, modeThreshold, modeHelp, modeBox, modeDests, modeSkill, modeRepo, modeStatus, modeFilter} {
		m := newModel(&fakeClient{}, fixture())
		m.mode = md
		if _, cmd := press(m, "ctrl+q"); !quits(cmd) {
			t.Errorf("mode %d: ctrl+q does not quit", md)
		}
	}
	m := newModel(&fakeClient{}, fixture())
	m.menu = menu{title: "ENG-601", items: []hint{{"x", "close"}, {"", "back"}}}
	if _, cmd := press(m, "ctrl+q"); !quits(cmd) {
		t.Error("ctrl+q does not quit from a menu")
	}
	m = newModel(&fakeClient{}, fixture())
	m.detail = true
	if _, cmd := press(m, "ctrl+q"); !quits(cmd) {
		t.Error("ctrl+q does not quit from the detail pane")
	}
}

// q and ctrl+c quit in no mode (PROD-BOARD-036).
func TestQAndCtrlCDoNotQuit(t *testing.T) {
	for _, md := range []mode{modeNormal, modeHelp, modeSkill, modeRepo, modeStatus, modeFilter} {
		for _, k := range []string{"q", "ctrl+c"} {
			m := newModel(&fakeClient{}, fixture())
			m.mode = md
			if _, cmd := press(m, k); quits(cmd) {
				t.Errorf("mode %d: %s quits", md, k)
			}
		}
	}
}

// The removed keys change nothing on any row: no screen change, no call, and
// no command.
func TestTheRemovedKeysChangeNothing(t *testing.T) {
	e := allRows(t)
	for _, sel := range []string{"ENG-700", "ENG-601", "ENG-590", "ENG-560", "ENG-9", "LOCAL-1", headingKey("Working")} {
		for _, k := range []string{"m", "f", "c", "P", "z", "left", "right", "q", "ctrl+c"} {
			e.m.sel = sel
			before, calls := screen(e.m), len(e.sched.calls)
			m, cmd := press(e.m, k)
			if cmd != nil || screen(m) != before || len(e.sched.calls) != calls {
				t.Errorf("%s on %s changed the Board:\n%s", k, sel, screen(m))
			}
		}
	}
}

// j, k, down, and up move the selection one stop, g goes to the first stop,
// and G goes to the last (PROD-BOARD-013).
func TestTheMoveKeysMoveTheSelection(t *testing.T) {
	e := allRows(t)
	ids := e.m.rowIDs()
	e.press("G")
	if e.m.sel != ids[len(ids)-1] {
		t.Fatalf("G selects %s, want the last stop %s", e.m.sel, ids[len(ids)-1])
	}
	e.press("k", "up")
	if e.m.sel != ids[len(ids)-3] {
		t.Fatalf("k then up select %s, want %s", e.m.sel, ids[len(ids)-3])
	}
	e.press("g")
	if e.m.sel != ids[0] {
		t.Fatalf("g selects %s, want the first stop %s", e.m.sel, ids[0])
	}
	e.press("j", "down")
	if e.m.sel != ids[2] {
		t.Fatalf("j then down select %s, want %s", e.m.sel, ids[2])
	}
}

// enter on an Issue row opens its description at full screen, and esc goes
// back. It changes nothing (PROD-ISSUE-010).
func TestEnterOnAnIssueRowShowsItsDescriptionAndEscGoesBack(t *testing.T) {
	e, _ := mineEnv(t)
	e.m.sel = "ENG-9"
	e.press("enter")
	if v := screen(e.m); !strings.Contains(v, "Build the billing model.") {
		t.Fatalf("enter shows no description:\n%s", v)
	}
	if f := footerAt(e.m, 100); !strings.Contains(f, "esc back") {
		t.Fatalf("footer %q, want esc back", f)
	}
	e.press("esc")
	if v := screen(e.m); strings.Contains(v, "Build the billing model.") || !strings.Contains(v, "▸ ENG-9") {
		t.Fatalf("esc did not go back to the rows:\n%s", v)
	}
	if len(e.sched.calls) != 0 {
		t.Fatalf("enter on an Issue row sent %v", e.sched.ops())
	}
}

// enter on a Task row shows its ticket, also on a Task in Needs you, and esc
// goes back (PROD-BOARD-012).
func TestEnterOnATaskRowShowsItsTicket(t *testing.T) {
	gone := needs("ENG-701", lifecycle.Working, "tab closed", false)
	for _, task := range []scheduler.TaskView{tv("ENG-601", lifecycle.Working, "data", "Drop legacy views", "", 0), gone} {
		f := &fakeClient{}
		m := newModel(f, scheduler.BoardView{Thresholds: builds(1, 5), Tasks: []scheduler.TaskView{task}})
		m.sel = task.ID
		if h := footerAt(m, 250); !strings.Contains(h, "enter details") {
			t.Errorf("%s: footer %q, want enter details", task.ID, h)
		}
		m, cmd := press(m, "enter")
		m = run(m, cmd)
		if len(f.calls) != 1 || f.calls[0].Op != "ticket" || f.calls[0].Task != task.ID {
			t.Errorf("enter on %s sent %+v, want ticket %s", task.ID, f.calls, task.ID)
		}
		if v := screen(m); !strings.Contains(v, "Ticket of "+task.ID) {
			t.Errorf("enter on %s shows no ticket:\n%s", task.ID, v)
		}
		if f := footerAt(m, 100); !strings.Contains(f, "esc back") {
			t.Errorf("%s: footer %q, want esc back", task.ID, f)
		}
		m, _ = press(m, "esc")
		if v := screen(m); strings.Contains(v, "Ticket of "+task.ID) || !strings.Contains(v, "▸ "+task.ID) {
			t.Errorf("esc did not go back to the rows:\n%s", v)
		}
	}
}

// enter on a heading opens or closes its group (PROD-BOARD-005).
func TestEnterOnAHeadingOpensAndClosesTheGroup(t *testing.T) {
	e := groupEnv(t)
	e.m.sel = headingKey("Backlog")
	e.press("enter")
	if !e.m.open("Backlog") {
		t.Fatal("enter did not open Backlog")
	}
	e.press("enter")
	if e.m.open("Backlog") {
		t.Fatal("enter did not close Backlog")
	}
}

// shift+enter on an Issue row opens the skill picker, and the pick starts the
// Issue (PROD-BOARD-016).
func TestShiftEnterOnAnIssueRowStartsItAfterTheSkillPicker(t *testing.T) {
	e := startEnv(t, "kit:test-first")
	if f := footerAt(e.m, 250); !strings.Contains(f, "shift+enter start") {
		t.Fatalf("footer %q, want shift+enter start", f)
	}
	e.press("shift+enter")
	if e.m.mode != modeSkill || len(e.sched.calls) != 0 {
		t.Fatalf("mode %d, ops %v, want the skill picker and no op", e.m.mode, e.sched.ops())
	}
	e.press("enter")
	if a := lastAdd(t, e); a.Issue != "ENG-9" {
		t.Fatalf("add %+v, want ENG-9", a)
	}
}

// While Issue rows are marked, shift+enter on any row starts the marked
// Issues after one skill pick (PROD-BOARD-031).
func TestShiftEnterWithMarkedRowsStartsTheMarkedIssues(t *testing.T) {
	for _, sel := range []string{"ENG-9", "ENG-601", headingKey("Up next")} {
		e := markEnv(t, 0)
		v := fixture()
		v.Thresholds = builds(0, 5)
		e.m = openAll(feed(e.m, boardMsg(v)))
		e.mark("LOCAL-1", "ENG-20")
		e.m.sel = sel
		if f := footerAt(e.m, 250); !strings.Contains(f, "shift+enter start 2 marked") {
			t.Errorf("%s: footer %q, want shift+enter start 2 marked", sel, f)
		}
		e.press("shift+enter")
		if v := screen(e.m); !strings.Contains(v, "Which skill for 2 Issues?") {
			t.Errorf("%s: shift+enter opens no skill pick for the marks:\n%s", sel, v)
		}
	}
}

// shift+enter on a Task in Needs you runs the first choice of lineup decide.
// A choice that changes something asks yes or no first, and a choice that
// needs typed words, or the findings of a failed QA check, opens the tab.
// The footer names the next step (PROD-BOARD-035).
func TestShiftEnterRunsTheNextStepOfATask(t *testing.T) {
	lead := func(t scheduler.TaskView) scheduler.TaskView { return kind(t, lifecycle.KindLead) }
	qa := func(t scheduler.TaskView) scheduler.TaskView { return kind(t, lifecycle.KindQA) }
	for _, c := range []struct {
		name string
		task scheduler.TaskView
		hint string
		asks bool
		want scheduler.Request
	}{
		{"ready to land", tv("ENG-700", lifecycle.ReadyToLand, "data", "Ship", "#1", time.Minute), "merge the PR", true, scheduler.Request{Op: "merge", Task: "ENG-700"}},
		{"tab closed", needs("ENG-701", lifecycle.Working, "tab closed", false), "restore the Worker", false, scheduler.Request{Op: "open", Task: "ENG-701"}},
		{"question", needs("ENG-702", lifecycle.Working, "question", true), "open the tab", false, scheduler.Request{Op: "open", Task: "ENG-702"}},
		{"stopped", needs("ENG-703", lifecycle.Working, "stopped", true), "open the tab", false, scheduler.Request{Op: "open", Task: "ENG-703"}},
		{"setup failed", needs("ENG-704", lifecycle.Working, "setup failed", true), "open the tab", false, scheduler.Request{Op: "open", Task: "ENG-704"}},
		{"budget spent", needs("ENG-705", lifecycle.CIDebug, "budget spent", true), "run the Stage again", true, scheduler.Request{Op: "rerun", Task: "ENG-705", Stage: lifecycle.CIDebug.Key()}},
		{"pr closed", needs("ENG-706", lifecycle.InReview, "pr closed", true), "close the Task", true, scheduler.Request{Op: "close", Task: "ENG-706"}},
		{"threshold of a Lead", lead(needs("LEAD-1", lifecycle.Running, "threshold", true)), "start anyway", true, scheduler.Request{Op: "run", Text: "LEAD-1", OverThreshold: true}},
		{"threshold of a QA check", qa(needs("QA-ENG-5", lifecycle.QAWaiting, "threshold", false)), "start anyway", true, scheduler.Request{Op: "rerun", Task: "QA-ENG-5", Stage: lifecycle.Verifying.Key()}},
		{"split ready", lead(tv("LEAD-2", lifecycle.SplitReady, "data", "Billing", "", time.Minute)), "run the Project", true, scheduler.Request{Op: "run", Text: "LEAD-2"}},
		{"project done", lead(tv("LEAD-3", lifecycle.ProjectDone, "data", "Billing", "", time.Minute)), "close the Lead", true, scheduler.Request{Op: "close", Task: "LEAD-3"}},
		{"QA failed", qa(tv("QA-ENG-6", lifecycle.QAFailed, "data", "Check", "2 findings", time.Minute)), "open the tab", false, scheduler.Request{Op: "open", Task: "QA-ENG-6"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeClient{}
			m := newModel(f, scheduler.BoardView{Thresholds: builds(1, 5), Tasks: []scheduler.TaskView{c.task}})
			m.sel = c.task.ID
			if h := footerAt(m, 250); !strings.Contains(h, "shift+enter "+c.hint) {
				t.Fatalf("footer %q, want shift+enter %s", h, c.hint)
			}
			m, cmd := press(m, "shift+enter")
			m = drain(m, cmd)
			if c.asks {
				if len(f.calls) != 0 || !strings.Contains(footerAt(m, 250), "(y/n)") {
					t.Fatalf("shift+enter sent %v before a yes, footer %q", f.ops(), footerAt(m, 250))
				}
				m, cmd = press(m, "y")
				m = drain(m, cmd)
			}
			if len(f.calls) != 1 {
				t.Fatalf("calls %+v, want %+v", f.calls, c.want)
			}
			got := f.calls[0]
			if got.Op != c.want.Op || got.Task != c.want.Task || got.Text != c.want.Text || got.Stage != c.want.Stage || got.OverThreshold != c.want.OverThreshold {
				t.Fatalf("call %+v, want %+v", got, c.want)
			}
		})
	}
}

// A no to the question of a next step sends nothing (PROD-BOARD-035).
func TestANoToTheNextStepSendsNothing(t *testing.T) {
	f := &fakeClient{}
	m := newModel(f, scheduler.BoardView{Thresholds: builds(1, 5), Tasks: []scheduler.TaskView{tv("ENG-700", lifecycle.ReadyToLand, "data", "Ship", "#1", time.Minute)}})
	m.sel = "ENG-700"
	m, _ = press(m, "shift+enter", "n")
	if len(f.calls) != 0 || m.mode != modeNormal {
		t.Fatalf("a no sent %v, mode %d", f.ops(), m.mode)
	}
}

// shift+enter on a Task that does not need the user goes to its live Worker,
// and the footer says so (PROD-BOARD-035).
func TestShiftEnterOnATaskThatDoesNotNeedTheUserGoesToTheWorker(t *testing.T) {
	for _, st := range []lifecycle.Stage{lifecycle.Working, lifecycle.InReview, lifecycle.Done} {
		f := &fakeClient{}
		m := newModel(f, scheduler.BoardView{Thresholds: builds(1, 5), Tasks: []scheduler.TaskView{tv("ENG-601", st, "data", "Drop legacy views", "", 0)}})
		m.sel = "ENG-601"
		if h := footerAt(m, 250); !strings.Contains(h, "shift+enter go to the Worker") {
			t.Errorf("%s: footer %q, want shift+enter go to the Worker", st, h)
		}
		before := screen(m)
		m, cmd := press(m, "shift+enter")
		run(m, cmd)
		if screen(m) != before || len(f.calls) != 1 || f.calls[0].Op != "open" || f.calls[0].Task != "ENG-601" {
			t.Errorf("%s: shift+enter sent %+v, want open ENG-601", st, f.calls)
		}
	}
}

// shift+enter on a Task with no Worker to go to or restore does nothing, and
// the footer names no shift+enter (PROD-BOARD-035).
func TestShiftEnterOnATaskWithNoWorkerDoesNothing(t *testing.T) {
	done := tv("ENG-601", lifecycle.Done, "data", "Drop legacy views", "", 0)
	done.Live, done.Tab = false, true
	f := &fakeClient{}
	m := newModel(f, scheduler.BoardView{Thresholds: builds(1, 5), Tasks: []scheduler.TaskView{done}})
	m.sel = "ENG-601"
	if h := footerAt(m, 250); strings.Contains(h, "shift+enter") {
		t.Errorf("footer %q names shift+enter", h)
	}
	before := screen(m)
	m, cmd := press(m, "shift+enter")
	if cmd != nil || screen(m) != before || len(f.calls) != 0 {
		t.Errorf("shift+enter changed the Board, ops %v", f.ops())
	}
}

// s on an Issue row opens the status picker and starts no Task. s on a
// GitHub Issue row and on a Task row does nothing (PROD-ISSUE-010).
func TestSOpensTheStatusPickerAndStartsNothing(t *testing.T) {
	for _, id := range []string{"ENG-9", "LOCAL-1"} {
		e, _ := mineEnv(t)
		e.m.sel = id
		if f := footerAt(e.m, 250); !strings.Contains(f, "s status") {
			t.Errorf("%s: footer %q, want s status", id, f)
		}
		e.press("s")
		if e.m.mode != modeStatus || len(addsOf(e)) != 0 {
			t.Errorf("%s: mode %d, ops %v, want the status picker and no add", id, e.m.mode, e.sched.ops())
		}
	}
	g, _, _ := githubEnv(t)
	g.m.sel = "octo/sandbox#14"
	g.press("s")
	if g.m.mode != modeNormal || len(g.sched.calls) != 0 {
		t.Errorf("s on a GitHub row: mode %d, ops %v", g.m.mode, g.sched.ops())
	}
	e := allRows(t)
	e.m.sel = "ENG-601"
	e.press("s")
	if e.m.mode != modeNormal || len(e.sched.calls) != 0 {
		t.Errorf("s on a Task row: mode %d, ops %v", e.m.mode, e.sched.ops())
	}
}

// The footer hints of each row, and of the detail pane, name only the keys
// of the keymap (PROD-BOARD-013).
func TestTheFooterNamesOnlyTheKeysOfTheKeymap(t *testing.T) {
	e := allRows(t)
	check := func(where string) {
		for _, h := range e.m.boardHints() {
			if !slices.Contains(keymapKeys, h.key) {
				t.Errorf("%s: the footer names %q, which the keymap does not hold", where, h.key)
			}
		}
	}
	for _, id := range e.m.rowIDs() {
		e.m.sel = id
		check(id)
	}
	e.m.sel = "ENG-9"
	e.press("enter")
	check("the detail pane")
}

// The help groups the keys as Move, Act, View, and App, and names no removed
// key (PROD-BOARD-037).
func TestTheHelpListsTheKeymap(t *testing.T) {
	m, _ := press(newModel(&fakeClient{}, fixture()), "?")
	v := screen(m)
	// inOrder finds the first match of each text, so each text is a whole
	// line start: a key such as o also shows in the word Move.
	inOrder(t, v, "\n Move\n", "\n   j k ", "\n   g G ", "\n   / ", "\n   esc ", "\n Act\n", "\n   enter ", "\n   shift+enter ", "\n   x ", "\n   o ", "\n   n ", "\n   space ", "\n   s ",
		"\n View\n", "\n   p ", "\n   d ", "\n   v ", "\n App\n", "\n   ? ", "\n   ctrl+q ", "\n   R ")
	if l := regexp.MustCompile("(?m)^ +(m|f|c|P|z|q|← →) {2,}.*$").FindString(v); l != "" {
		t.Fatalf("the help names a removed key: %q", l)
	}
}

// A tap on a Task row offers its next step. A tap on it asks yes or no as a
// menu, and a tap on yes runs it (PROD-BOARD-014).
func TestATapOffersTheNextStep(t *testing.T) {
	f := &fakeClient{}
	m := newModel(f, scheduler.BoardView{Thresholds: builds(1, 5), Tasks: []scheduler.TaskView{tv("ENG-700", lifecycle.ReadyToLand, "data", "Ship", "#1", time.Minute)}})
	m, _ = tap(t, m, "ENG-700")
	if !shows(m, "merge the PR") {
		t.Fatalf("the menu offers no next step:\n%s", screen(m))
	}
	m, cmd := tap(t, m, "merge the PR")
	m = drain(m, cmd)
	if len(f.calls) != 0 {
		t.Fatalf("the tap merged with no question: %v", f.ops())
	}
	m, cmd = tap(t, m, "yes,")
	drain(m, cmd)
	if got := f.ops(); !slices.Equal(got, []string{"merge"}) {
		t.Fatalf("ops %v, want merge", got)
	}
}

// A tap on an Issue row offers start, details, and status (PROD-BOARD-014).
func TestATapOnAnIssueRowOffersStartAndDetails(t *testing.T) {
	e, _ := mineEnv(t)
	m, _ := tap(t, e.m, "ENG-9")
	for _, s := range []string{"start", "details", "status"} {
		if !shows(m, s) {
			t.Errorf("the menu has no %q:\n%s", s, screen(m))
		}
	}
	if shows(m, "promote") {
		t.Errorf("the menu offers promote:\n%s", screen(m))
	}
}
