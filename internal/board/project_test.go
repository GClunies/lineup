package board

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"pgregory.net/rapid"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/localissues"
	"github.com/gclunies/lineup/internal/scheduler"
)

// inProject is a Linear Issue of the user's in the Project, in a state of type typ.
func inProject(id, project, typ string, blockedBy ...string) linear.Issue {
	is := mineIssue(id, typ, 2, blockedBy...)
	is.Project = &linear.Project{ID: "p-" + project, Name: project}
	return is
}

// projectBoard is a Board in the Project view, 120 columns wide and 40 high.
// Billing holds its Lead and the build Tasks ENG-1, ENG-2, and the merged
// ENG-3 in Follow-up, whose QA Task QA-ENG-3 waits, and the Issue rows ENG-4
// and ENG-5, which ENG-4 blocks. Payments holds two build Tasks that need the user,
// audit and Cache one Issue row each, and Search only its Lead. WEB-1 and
// LOCAL-1 have no Project.
func projectBoard(t *testing.T) Model {
	t.Helper()
	ready := tv("ENG-2", lifecycle.ReadyToLand, "data", "Ship the invoice", "#2 ✓ approved · ready to land", time.Hour)
	merged := tv("ENG-3", lifecycle.Done, "data", "Bill the trial", "#3 merged", time.Hour)
	merged.Outcome = string(lifecycle.OutcomeMerged)
	qa := tv("QA-ENG-3", lifecycle.QAWaiting, "data", "Bill the trial", "", time.Hour)
	qa.Kind = lifecycle.KindQA
	asks := tv("PAY-1", lifecycle.Working, "data", "Refund the card", "question", time.Hour)
	asks.Flag, asks.Group = "question", "Needs you"
	search := lead(lifecycle.Shaping)
	search.ID, search.Title, search.Project = "LEAD-2", "Search", "Search"
	v := scheduler.BoardView{Thresholds: builds(3, 5), Tasks: []scheduler.TaskView{
		tv("ENG-1", lifecycle.Working, "data", "Draft the invoice", "", time.Hour),
		lead(lifecycle.Shaping),
		ready, merged, qa, asks,
		tv("PAY-2", lifecycle.ReadyToLand, "data", "Charge the card", "#9 ✓ approved · ready to land", time.Hour),
		search,
		tv("WEB-1", lifecycle.Working, "web", "Fix the map", "", time.Hour),
	}}
	m := newModel(&fakeClient{}, v)
	m.width, m.height = 120, 40
	m.layout()
	m = feed(m, mineIssuesMsg{ws: acme, live: true, issues: []linear.Issue{
		inProject("ENG-1", "Billing", "started"), inProject("ENG-2", "Billing", "started"), inProject("ENG-3", "Billing", "started"), inProject("PAY-1", "Payments", "started"),
		inProject("PAY-2", "Payments", "started"), inProject("ENG-4", "Billing", "unstarted"), inProject("ENG-5", "Billing", "unstarted", "ENG-4"),
		inProject("AUD-1", "audit", "unstarted"), inProject("CAC-1", "Cache", "backlog"),
	}}, mineLocalMsg{issues: []localissues.Issue{localIssue(1, localissues.Todo)}})
	m, _ = press(m, "v")
	return m
}

// headings are the headings on screen, top to bottom, without the closed mark.
func headings(m Model) []string {
	var out []string
	for _, l := range m.rowLines(m.width, m.bodyHeight()) {
		if g, ok := headingName(l.id); ok && g != "" {
			out = append(out, strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(ansi.Strip(l.text), "▸")), " …"))
		}
	}
	return out
}

// rowsOf lists the row IDs on screen under the heading that starts with g, in screen order.
func rowsOf(m Model, g string) []string {
	var out []string
	in := false
	for _, l := range m.rowLines(m.width, m.bodyHeight()) {
		if h, ok := headingName(l.id); ok {
			in = h == g
			continue
		}
		if _, ok := repoName(l.id); ok {
			in = false
			continue
		}
		if in && l.id != "" {
			out = append(out, l.id)
		}
	}
	return out
}

// rowText is the line of the row id on screen, with its escape codes.
func rowText(t *testing.T, m Model, id string) string {
	t.Helper()
	for _, l := range m.rowLines(m.width, m.bodyHeight()) {
		if l.id == id {
			return l.text
		}
	}
	t.Fatalf("no row %s on screen:\n%s", id, screen(m))
	return ""
}

// wordOf is the status word on the row of id: its third cell.
func wordOf(t *testing.T, m Model, id string) string {
	t.Helper()
	l := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ansi.Strip(rowText(t, m, id))), "▸"))
	return regexp.MustCompile(`\s{2,}`).Split(l, -1)[2]
}

// v shows the next view, in the order Task view, Project view, Repo view,
// and then the Task view again, and the header names the view that shows.
// The footer names the view that v switches to (PROD-BOARD-001,
// PROD-BOARD-028).
func TestVSwitchesTheViewAndTheHeaderNamesIt(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	m.width = 160
	for _, want := range []struct{ shows, next string }{{"Task view", "Project view"}, {"Project view", "Repo view"}, {"Repo view", "Task view"}, {"Task view", "Project view"}} {
		if h := ansi.Strip(m.header()); !strings.HasPrefix(h, " lineup   "+want.shows+"  ") {
			t.Fatalf("header %q, want lineup and then %s", h, want.shows)
		}
		if f := footerAt(m, 160); !strings.Contains(f, "v "+want.next+"   d ") {
			t.Fatalf("footer %q, want v %s, then d", f, want.next)
		}
		m, _ = press(m, "v")
	}
}

// v writes the view to the view file, so a new Board opens on it. A broken
// file, a file that names no view, and no file open the Task view
// (PROD-BOARD-028).
func TestTheBoardKeepsTheViewAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board-view.json")
	open := func() Model { return New(fixture(), Options{Client: &fakeClient{}, ViewFile: path}) }
	if m := open(); m.view != viewTask {
		t.Fatalf("with no file the Board opens on %s, want the Task view", m.view)
	}
	for _, want := range []string{"Project view", "Repo view", "Task view"} {
		m, cmd := press(open(), "v")
		if cmd == nil {
			t.Fatal("v wrote no file")
		}
		if m = run(m, cmd); m.status != "" {
			t.Fatalf("the write failed: %s", m.status)
		}
		if again := open(); again.view.String() != want || !strings.Contains(ansi.Strip(again.header()), want) {
			t.Fatalf("a new Board opens on %s, want the %s", again.view, want)
		}
	}
	for _, data := range []string{"{", `{"view": "board"}`} {
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if again := open(); again.view != viewTask {
			t.Fatalf("the file %s opens %s, want the Task view", data, again.view)
		}
	}
}

// A failed write of the view file shows as the Board message, and the view
// still switches.
func TestAFailedWriteOfTheViewShowsAnError(t *testing.T) {
	dir := t.TempDir()
	m := New(fixture(), Options{Client: &fakeClient{}, ViewFile: filepath.Join(dir, "file", "board-view.json")})
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	m = run(press(m, "v"))
	if m.view != viewProject || !m.statusE || !strings.HasPrefix(m.status, "Board view: ") {
		t.Fatalf("view %s, status %q (error %v), want the Project view and the write error", m.view, m.status, m.statusE)
	}
}

// The Project view has one group for each Project. The Projects with more
// rows that need the user come first, then the names in any case, and No
// Project comes last. A heading counts the merged build Tasks of a Project
// among its build Tasks and Issue rows, and No Project counts its rows
// (PROD-BOARD-029).
func TestTheProjectViewGroupsTheRowsByProject(t *testing.T) {
	m := projectBoard(t)
	want := []string{"Payments · 0/2 merged", "Billing · 1/5 merged", "audit · 0/1 merged", "Cache · 0/1 merged", "Search", "No Project 2"}
	if got := headings(m); !slices.Equal(got, want) {
		t.Fatalf("headings %q, want %q:\n%s", got, want, screen(m))
	}
	if hasHeading(screen(m), "Needs you") || hasHeading(screen(m), "Working") {
		t.Fatalf("the Project view shows a group of the Task view:\n%s", screen(m))
	}
	if got := rowsOf(m, noProject); !slices.Equal(got, []string{"WEB-1", "LOCAL-1"}) {
		t.Fatalf("No Project holds %v, want WEB-1 and LOCAL-1", got)
	}
}

// A Task with no Project of its own takes the Project of its Linear Issue,
// and a QA Task takes the Project of its build Task (PROD-BOARD-029). The
// rows sort by their word (PROD-BOARD-045), and the Lead comes first among
// equals (PROD-BOARD-046).
func TestTheProjectViewSortsTheRowsByTheirWord(t *testing.T) {
	m := projectBoard(t)
	want := []string{"ENG-2", "LEAD-1", "ENG-1", "QA-ENG-3", "ENG-4", "ENG-5", "ENG-3"}
	if got := rowsOf(m, "Billing"); !slices.Equal(got, want) {
		t.Fatalf("Billing holds %v, want %v:\n%s", got, want, screen(m))
	}
	words := []string{"needs you", "working", "working", "QA", "next", "blocked", "done"}
	for i, id := range want {
		if got := wordOf(t, m, id); got != words[i] {
			t.Errorf("%s shows %q, want %q", id, got, words[i])
		}
	}
	for id, w := range map[string]string{"PAY-1": "needs you", "PAY-2": "needs you", "WEB-1": "working", "LOCAL-1": "next", "CAC-1": "next", "LEAD-2": "working"} {
		if got := wordOf(t, m, id); got != w {
			t.Errorf("%s shows %q, want %q", id, got, w)
		}
	}
}

// workBoard is a Board in the Task view, 120 columns wide and 40 high, with
// six Issues of Billing in Up next. ENG-3 blocks ENG-2, which blocks the
// urgent ENG-1. ENG-12 is urgent, ENG-9 and ENG-10 are high, ENG-3 is low,
// and these four have no blocker.
func workBoard(t *testing.T) Model {
	t.Helper()
	billing := func(id string, priority int, blockedBy ...string) linear.Issue {
		is := inProject(id, "Billing", "unstarted", blockedBy...)
		is.Priority = priority
		return is
	}
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5)})
	m.width, m.height = 120, 40
	m.layout()
	return feed(m, mineIssuesMsg{ws: acme, live: true, issues: []linear.Issue{
		billing("ENG-1", 1, "ENG-2"), billing("ENG-2", 2, "ENG-3"), billing("ENG-3", 4),
		billing("ENG-10", 2), billing("ENG-9", 2), billing("ENG-12", 1),
	}})
}

// In the Project view and the Repo view, each Issue row shows above each
// Issue row that it blocks, against the priority and the ID order: ENG-3,
// then ENG-2, then the urgent ENG-1. Rows with no dependency between them
// sort by priority, so the urgent ENG-12 comes first, and then by natural
// ID, so ENG-9 comes before ENG-10 (PROD-BOARD-045). The Task view keeps
// its own order, the rows with no open blocker first and then priority
// (PROD-ISSUE-007).
func TestTheRowsOfAProjectShowInTheOrderOfTheWork(t *testing.T) {
	m := workBoard(t)
	if got, want := rowsOf(m, groupUpNext), []string{"ENG-12", "ENG-9", "ENG-10", "ENG-3", "ENG-1", "ENG-2"}; !slices.Equal(got, want) {
		t.Fatalf("Up next holds %v in the Task view, want %v:\n%s", got, want, screen(m))
	}
	want := []string{"ENG-12", "ENG-9", "ENG-10", "ENG-3", "ENG-2", "ENG-1"}
	for _, c := range []struct {
		view    view
		section string
	}{{viewProject, "Billing"}, {viewRepo, noRepo + repoSep + "Billing"}} {
		if m, _ = press(m, "v"); m.view != c.view {
			t.Fatalf("v shows the %s, want the %s", m.view, c.view)
		}
		if got := rowsOf(m, c.section); !slices.Equal(got, want) {
			t.Fatalf("%s holds %v in the %s, want %v:\n%s", c.section, got, c.view, want, screen(m))
		}
	}
}

// In the Project view and the Repo view, the Lead comes first among the Task
// rows of one word, and the other Task rows follow the order of their Stages
// in the lifecycle, against their order in the Task view. A Stage that the
// Board does not know comes after each Stage that it knows (PROD-BOARD-046).
func TestTheTaskRowsOfOneWordShowInTheOrderOfTheLifecycle(t *testing.T) {
	task := func(id string, st lifecycle.Stage, kind lifecycle.Kind) scheduler.TaskView {
		task := tv(id, st, "data", "Title of "+id, "", time.Hour)
		task.Kind, task.Project = kind, "Billing"
		return task
	}
	asks := task("ENG-21", lifecycle.Working, lifecycle.KindBuild)
	asks.Flag, asks.Group = "question", "Needs you"
	unknown := task("ENG-18", lifecycle.InReview, lifecycle.KindBuild)
	unknown.StageKey = "new_stage"
	shaping := lead(lifecycle.Shaping)
	shaping.Repo = "data"
	// Each word lists its rows here against the order of the lifecycle.
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: []scheduler.TaskView{
		task("QA-ENG-23", lifecycle.QAFailed, lifecycle.KindQA), task("ENG-22", lifecycle.ReadyToLand, lifecycle.KindBuild), asks,
		task("ENG-11", lifecycle.Responding, lifecycle.KindBuild), task("ENG-12", lifecycle.CIDebug, lifecycle.KindBuild), task("ENG-13", lifecycle.Working, lifecycle.KindBuild), shaping,
		unknown, task("ENG-15", lifecycle.InReview, lifecycle.KindBuild), task("ENG-14", lifecycle.CIRunning, lifecycle.KindBuild),
		task("QA-ENG-17", lifecycle.Verifying, lifecycle.KindQA), task("QA-ENG-16", lifecycle.QAWaiting, lifecycle.KindQA),
	}})
	m.width, m.height = 120, 40
	m.layout()
	want := []string{"ENG-21", "ENG-22", "QA-ENG-23", "LEAD-1", "ENG-13", "ENG-12", "ENG-11", "ENG-14", "ENG-15", "ENG-18", "QA-ENG-16", "QA-ENG-17"}
	words := []string{"needs you", "needs you", "needs you", "working", "working", "working", "working", "waiting", "waiting", "waiting", "QA", "QA"}
	for _, c := range []struct {
		view    view
		section string
	}{{viewProject, "Billing"}, {viewRepo, "data" + repoSep + "Billing"}} {
		if m, _ = press(m, "v"); m.view != c.view {
			t.Fatalf("v shows the %s, want the %s", m.view, c.view)
		}
		if got := rowsOf(m, c.section); !slices.Equal(got, want) {
			t.Fatalf("%s holds %v in the %s, want %v:\n%s", c.section, got, c.view, want, screen(m))
		}
		for i, id := range want {
			if got := wordOf(t, m, id); got != words[i] {
				t.Errorf("%s shows %q in the %s, want %q", id, got, c.view, words[i])
			}
		}
	}
}

// For any acyclic graph of blockers among the Issues of one Project, with any
// IDs, priorities, and Issue groups, the Project view and the Repo view show
// each Issue once, and each Issue row above each Issue row that it blocks
// (PROD-BOARD-045).
func TestEachIssueRowShowsAboveTheRowsThatItBlocks(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 12).Draw(t, "Issues")
		numbers := make([]int, n)
		for i := range numbers {
			numbers[i] = i + 1
		}
		numbers = rapid.Permutation(numbers).Draw(t, "numbers")
		ids := make([]string, n)
		blocks := map[string][]string{} // the IDs of the Issues that each Issue blocks
		var lin []linear.Issue
		for i := range n {
			ids[i] = fmt.Sprintf("ENG-%d", numbers[i])
			// An Issue is blocked only by the Issues drawn before it, so the
			// graph has no cycle.
			var blockers []string
			if i > 0 {
				for _, b := range rapid.SliceOfNDistinct(rapid.IntRange(0, i-1), 0, i, rapid.ID[int]).Draw(t, "blockers") {
					blockers = append(blockers, ids[b])
					blocks[ids[b]] = append(blocks[ids[b]], ids[i])
				}
			}
			is := inProject(ids[i], "Billing", rapid.SampledFrom([]string{"unstarted", "backlog"}).Draw(t, "state"), blockers...)
			is.Priority = rapid.IntRange(0, 4).Draw(t, "priority")
			lin = append(lin, is)
		}
		m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5)})
		m.width, m.height = 120, 1000
		m.layout()
		m = feed(m, mineIssuesMsg{ws: acme, live: true, issues: lin})
		for _, c := range []struct {
			view    view
			section string
		}{{viewProject, "Billing"}, {viewRepo, noRepo + repoSep + "Billing"}} {
			if m, _ = press(m, "v"); m.view != c.view {
				t.Fatalf("v shows the %s, want the %s", m.view, c.view)
			}
			rows := rowsOf(m, c.section)
			if !slices.Equal(slices.Sorted(slices.Values(rows)), slices.Sorted(slices.Values(ids))) {
				t.Fatalf("%s holds %v in the %s, want each of %v once", c.section, rows, c.view, ids)
			}
			at := map[string]int{}
			for i, id := range rows {
				at[id] = i
			}
			for u, vs := range blocks {
				for _, v := range vs {
					if at[u] > at[v] {
						t.Fatalf("%s shows below %s, which it blocks, in the %s: %v", u, v, c.view, rows)
					}
				}
			}
		}
	})
}

// A row that needs the user and a blocked row show their word in pink, and a
// done row and a Backlog row fade (PROD-BOARD-029).
func TestTheProjectViewColorsTheWords(t *testing.T) {
	const pink, gray = "38;2;243;163;181", "38;2;154;163;173"
	sgr := regexp.MustCompile(`\x1b\[([0-9;]*)m`)
	m := projectBoard(t)
	m.sel = headingKey("Search")
	for _, c := range []struct {
		id, word    string
		pink, faded bool
	}{
		{"ENG-2", "needs you", true, false},
		{"ENG-5", "blocked", true, true},
		{"ENG-1", "working", false, false},
		{"ENG-3", "done", false, true},
		{"CAC-1", "next", false, true},
	} {
		l := rowText(t, m, c.id)
		at := strings.Index(l, c.word)
		if at < 0 {
			t.Fatalf("the %s row lacks %q: %q", c.id, c.word, l)
		}
		last := ""
		if codes := sgr.FindAllStringSubmatch(l[:at], -1); len(codes) > 0 {
			last = codes[len(codes)-1][1]
		}
		if strings.Contains(last, pink) != c.pink {
			t.Errorf("the %s row shows %q in %q, want pink %v", c.id, c.word, last, c.pink)
		}
		if faded := strings.Contains(l[:strings.Index(l, c.id)], gray); faded != c.faded {
			t.Errorf("the %s row fades %v, want %v: %q", c.id, faded, c.faded, l)
		}
	}
}

// The filter narrows the rows of the Project view, as it does in the Task
// view, and esc gives them back (PROD-BOARD-015, PROD-BOARD-028).
func TestTheFilterNarrowsTheProjectView(t *testing.T) {
	m := projectBoard(t)
	before := screen(m)
	m, _ = press(m, "/")
	for _, r := range "card" {
		m, _ = press(m, string(r))
	}
	if got := headings(m); !slices.Equal(got, []string{"Payments · 0/2 merged"}) {
		t.Fatalf("headings %q under the filter, want Payments alone:\n%s", got, screen(m))
	}
	if ids := m.rowIDs(); !slices.Equal(ids, []string{"PAY-1", "PAY-2"}) {
		t.Fatalf("stops %v, want the matches PAY-1 and PAY-2 and no heading", ids)
	}
	m, _ = press(m, "esc")
	if after := screen(m); after != before {
		t.Fatalf("esc did not give the rows back:\n%s\nwant\n%s", after, before)
	}
}

// withDone is projectBoard with two more merged build Tasks in Done: ENG-7,
// the only row of Ledger, and WEB-2, which has no Project.
func withDone(m Model) Model {
	v := m.board
	ledger := tv("ENG-7", lifecycle.Done, "data", "Close the books", "#7 merged", time.Hour)
	ledger.Outcome, ledger.Project = string(lifecycle.OutcomeMerged), "Ledger"
	web := tv("WEB-2", lifecycle.Done, "web", "Move the pin", "#8 merged", time.Hour)
	web.Outcome = string(lifecycle.OutcomeMerged)
	v.Tasks = append(slices.Clone(v.Tasks), ledger, web)
	return feed(m, boardMsg(v))
}

// d hides each row with the word done in the Project view: ENG-7 and WEB-2
// of Done, and ENG-3 of Follow-up. Ledger, whose rows are all done, hides
// with its heading. Billing keeps its merged count, and No Project counts
// only the rows that show. A second d shows every row again
// (PROD-BOARD-044).
func TestDHidesEachDoneRowInTheProjectView(t *testing.T) {
	m := withDone(projectBoard(t))
	m.sel = "ENG-1"
	all := []string{"Payments · 0/2 merged", "Billing · 1/5 merged", "audit · 0/1 merged", "Cache · 0/1 merged", "Ledger · 1/1 merged", "Search", "No Project 3"}
	billing := []string{"ENG-2", "LEAD-1", "ENG-1", "QA-ENG-3", "ENG-4", "ENG-5", "ENG-3"}
	if got := headings(m); !slices.Equal(got, all) {
		t.Fatalf("headings %q before d, want %q:\n%s", got, all, screen(m))
	}
	m, _ = press(m, "d")
	if got, want := headings(m), []string{"Payments · 0/2 merged", "Billing · 1/5 merged", "audit · 0/1 merged", "Cache · 0/1 merged", "Search", "No Project 2"}; !slices.Equal(got, want) {
		t.Fatalf("headings %q after d, want %q:\n%s", got, want, screen(m))
	}
	if got := rowsOf(m, "Billing"); !slices.Equal(got, billing[:6]) {
		t.Fatalf("Billing holds %v after d, want %v:\n%s", got, billing[:6], screen(m))
	}
	if got := rowsOf(m, noProject); !slices.Equal(got, []string{"WEB-1", "LOCAL-1"}) {
		t.Fatalf("No Project holds %v after d, want WEB-1 and LOCAL-1:\n%s", got, screen(m))
	}
	for _, id := range []string{"ENG-3", "ENG-7", "WEB-2", headingKey("Ledger")} {
		if slices.Contains(m.rowIDs(), id) {
			t.Errorf("%s is a stop after d: %v", id, m.rowIDs())
		}
	}
	m, _ = press(m, "d")
	if got := headings(m); !slices.Equal(got, all) {
		t.Fatalf("headings %q after a second d, want %q:\n%s", got, all, screen(m))
	}
	if got := rowsOf(m, "Billing"); !slices.Equal(got, billing) {
		t.Fatalf("Billing holds %v after a second d, want %v", got, billing)
	}
}

// When d hides the selected done row, or the heading of Ledger, whose rows
// are all done, the selection goes to the first row (PROD-BOARD-005,
// PROD-BOARD-044).
func TestDMovesTheSelectionOffAHiddenDoneRowInTheProjectView(t *testing.T) {
	for _, sel := range []string{"ENG-3", "ENG-7", headingKey("Ledger")} {
		m := withDone(projectBoard(t))
		m.sel = sel
		if m, _ = press(m, "d"); m.sel != "PAY-1" {
			t.Errorf("d on %s selects %q, want the first row PAY-1:\n%s", sel, m.sel, screen(m))
		}
	}
}

// The filter finds a done row that d hides, with its Project, and esc hides
// it again (PROD-BOARD-015, PROD-BOARD-044).
func TestTheFilterFindsAHiddenDoneRowInTheProjectView(t *testing.T) {
	m := withDone(projectBoard(t))
	m, _ = press(m, "d", "/", "books")
	if got := headings(m); !slices.Equal(got, []string{"Ledger · 1/1 merged"}) {
		t.Fatalf("headings %q under the filter, want Ledger alone:\n%s", got, screen(m))
	}
	if ids := m.rowIDs(); !slices.Equal(ids, []string{"ENG-7"}) {
		t.Fatalf("stops %v under the filter, want the match ENG-7", ids)
	}
	m, _ = press(m, "esc")
	if ids := m.rowIDs(); slices.Contains(ids, "ENG-7") || slices.Contains(ids, headingKey("Ledger")) {
		t.Fatalf("ENG-7 shows after esc cleared the filter: %v", ids)
	}
}

// The footer names d after v, by what the next d does: it hides or shows
// Done in the Task view, and each done row in the Project view and the Repo
// view (PROD-BOARD-005, PROD-BOARD-013, PROD-BOARD-044).
func TestTheFooterNamesD(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	for _, want := range []struct{ next, hide, show string }{
		{"Project view", "hide Done", "show Done"}, {"Repo view", "hide done", "show done"}, {"Task view", "hide done", "show done"},
	} {
		if f := footerAt(m, 250); !strings.Contains(f, "v "+want.next+"   d "+want.hide+"   R refresh now") {
			t.Fatalf("%s: footer %q, want d %s after v", m.view, f, want.hide)
		}
		m, _ = press(m, "d")
		if f := footerAt(m, 250); !strings.Contains(f, "v "+want.next+"   d "+want.show+"   R refresh now") {
			t.Fatalf("%s after d: footer %q, want d %s after v", m.view, f, want.show)
		}
		m, _ = press(m, "d", "v")
	}
}

// enter on a Project heading closes the Project and opens it again, and the
// Task view keeps its own groups: a Project named Done does not close the
// Task view's Done (PROD-BOARD-005, PROD-BOARD-028).
func TestEnterOnAProjectHeadingClosesAndOpensIt(t *testing.T) {
	m := projectBoard(t)
	m.sel = headingKey("Billing")
	m, _ = press(m, "enter")
	if out := screen(m); !strings.Contains(out, "▸Billing · 1/5 merged …") || strings.Contains(out, "ENG-4 ") {
		t.Fatalf("enter did not close Billing:\n%s", out)
	}
	if f := footerAt(m, 120); !strings.Contains(f, "\n Billing\n 7 rows\n") || !strings.Contains(f, "enter open") {
		t.Fatalf("the strip on the closed heading:\n%s", f)
	}
	m, _ = press(m, "enter")
	if out := screen(m); !strings.Contains(out, "ENG-4 ") {
		t.Fatalf("a second enter did not open Billing:\n%s", out)
	}

	done := tv("ENG-7", lifecycle.Working, "data", "Close the books", "", time.Hour)
	m = feed(newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: []scheduler.TaskView{done, fixture().Tasks[1]}}),
		mineIssuesMsg{ws: acme, live: true, issues: []linear.Issue{inProject("ENG-7", "Done", "started")}})
	m = openAll(m)
	m, _ = press(m, "v")
	m.sel = headingKey("Done")
	m, _ = press(m, "enter", "v", "v")
	if out := screen(m); !strings.Contains(out, "ENG-560") {
		t.Fatalf("closing the Project Done closed the Task view's Done:\n%s", out)
	}
}

// A capture in the Project view opens No Project, where the new local Issue
// lands, and selects the new row (PROD-BOARD-005).
func TestNInTheProjectViewOpensNoProjectAndSelectsTheNewRow(t *testing.T) {
	e, _ := captureEnv(t)
	e.m = feed(e.m, boardMsg(fixture()))
	e.press("v")
	e.m.sel = headingKey(noProject)
	e.press("enter")
	if out := screen(e.m); strings.Contains(out, "LOCAL-1") || !strings.Contains(out, "No Project 8 …") {
		t.Fatalf("enter did not close No Project:\n%s", out)
	}
	e.press("n", "Retry failed loads", "enter")
	if out := screen(e.m); e.m.sel != "LOCAL-2" || !strings.Contains(out, "Retry failed loads") {
		t.Fatalf("selection %q, want the new row LOCAL-2 on screen:\n%s", e.m.sel, out)
	}
}

// The keys of a row work the same in the Project view: enter shows a Task's
// ticket,
// and shift+enter on an Issue row opens the skill picker (PROD-BOARD-028).
func TestTheKeysOfARowWorkTheSameInTheProjectView(t *testing.T) {
	m := projectBoard(t)
	f := m.client.(*fakeClient)
	m.sel = "ENG-1"
	m, cmd := press(m, "enter")
	run(m, cmd)
	if got := f.ops(); !slices.Equal(got, []string{"ticket"}) {
		t.Fatalf("enter on ENG-1 sent %v, want ticket", got)
	}
	m, _ = press(m, "esc")
	m.sel = "ENG-4"
	if fs := footerAt(m, 120); !strings.Contains(fs, " ENG-4 · Up next") || !strings.Contains(fs, "shift+enter start") {
		t.Fatalf("the strip of ENG-4 in the Project view:\n%s", fs)
	}
	m, _ = press(m, "shift+enter")
	if m.mode != modeSkill {
		t.Fatalf("s on ENG-4 left mode %d, want the skill picker", m.mode)
	}
}

// v keeps the selected row when it is on screen in the next view, and
// selects the first row when it is not.
func TestVKeepsTheSelectedRow(t *testing.T) {
	m := projectBoard(t)
	m.sel = "ENG-5"
	for _, want := range []view{viewRepo, viewTask} {
		if m, _ = press(m, "v"); m.view != want || m.sel != "ENG-5" {
			t.Fatalf("view %s, selection %s, want the %s on ENG-5", m.view, m.sel, want)
		}
	}
	m.sel = headingKey("Working")
	m, _ = press(m, "v")
	if ids := m.rowIDs(); m.sel != ids[1] || ids[0] != headingKey("Payments") {
		t.Fatalf("selection %s, want the first row of %v", m.sel, ids)
	}
}

// For any rows, the Project view lists the rows that the Task view lists with
// every group open, each once, and No Project comes last. While Done is
// hidden, it leaves out the rows of Follow-up too.
func TestTheProjectViewListsTheRowsOfTheTaskView(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		stages := []lifecycle.Stage{lifecycle.Working, lifecycle.CIRunning, lifecycle.ReadyToLand, lifecycle.Done, lifecycle.QAWaiting, lifecycle.Shaping, lifecycle.SplitReady}
		projects := []string{"", "Billing", "billing", "Done", "No Project", "Team"}
		var tasks []scheduler.TaskView
		var lin []linear.Issue
		for i := range rapid.IntRange(0, 10).Draw(t, "tasks") {
			task := tv(fmt.Sprintf("ENG-%d", i), rapid.SampledFrom(stages).Draw(t, "stage"), "data", "t", "", 0)
			task.Kind = rapid.SampledFrom([]lifecycle.Kind{lifecycle.KindBuild, lifecycle.KindQA, lifecycle.KindLead, lifecycle.KindReview}).Draw(t, "kind")
			if p := rapid.SampledFrom(projects).Draw(t, "Task project"); task.Kind == lifecycle.KindLead {
				task.Project = p
			} else if p != "" {
				lin = append(lin, inProject(task.ID, p, rapid.SampledFrom([]string{"started", "unstarted"}).Draw(t, "Task state")))
			}
			tasks = append(tasks, task)
		}
		for i := range rapid.IntRange(0, 10).Draw(t, "Issues") {
			p := rapid.SampledFrom(projects).Draw(t, "Issue project")
			is := mineIssue(fmt.Sprintf("APP-%d", i), rapid.SampledFrom([]string{"unstarted", "backlog", "triage"}).Draw(t, "Issue state"), 1)
			if p != "" {
				is.Project = &linear.Project{Name: p}
			}
			lin = append(lin, is)
		}
		hidden := rapid.SliceOfDistinct(rapid.SampledFrom([]string{"Follow-up", "Backlog", "Up next", "Working", "Waiting", "Done"}), func(g string) string { return g }).Draw(t, "hidden")
		m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: tasks})
		m.mine.lin[acme.ID] = lin
		m.lay = newSections(config.Board{Order: config.DefaultBoard().Order, Hidden: hidden})
		m.setBoard(m.board)
		rows := func(m Model) []string {
			return slices.DeleteFunc(m.rowIDs(), func(id string) bool {
				_, heading := headingName(id)
				return heading
			})
		}
		want := rows(m)
		if slices.Contains(hidden, groupDone) {
			// While Done is hidden, the Project view hides each done row,
			// those of Follow-up too (PROD-BOARD-044).
			want = slices.DeleteFunc(want, func(id string) bool { return m.place.at[id] == groupFollowUp })
		}
		m, _ = press(m, "v")
		got := rows(m)
		if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
			t.Fatalf("the Project view lists %v, want the rows %v of the Task view", got, want)
		}
		if i := slices.Index(m.place.order, noProject); i >= 0 && i != len(m.place.order)-1 {
			t.Fatalf("No Project is not last in %v", m.place.order)
		}
	})
}
