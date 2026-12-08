package board

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"pgregory.net/rapid"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/localissues"
	"github.com/gclunies/lineup/internal/scheduler"
)

// repoBoard is a Board in the Repo view, 120 columns wide and 40 high, with
// ENG-1 selected. In data, Billing holds ENG-1 and ENG-2, which needs the
// user, audit holds AUD-2, and ENG-9 has no Project. In web, Billing holds
// WEB-1, and the local Issue LOCAL-1 and the merged WEB-2 have no Project.
// The Issue rows ENG-4 of Billing and LOCAL-2 have no Repo. AH-86 in data
// and AH-87 in snowcap are ad hoc build Tasks, and QA-AH-86 is the QA Task
// of AH-86. order is the repo_order of the [board] table.
func repoBoard(t *testing.T, order ...string) Model {
	t.Helper()
	adHoc := func(t scheduler.TaskView) scheduler.TaskView {
		t.AdHoc = true
		return t
	}
	merged := tv("WEB-2", lifecycle.Done, "web", "Move the pin", "#7 merged", time.Hour)
	merged.Outcome = string(lifecycle.OutcomeMerged)
	qa := adHoc(tv("QA-AH-86", lifecycle.QAWaiting, "data", "Rename the env var", "", time.Hour))
	qa.Kind = lifecycle.KindQA
	v := scheduler.BoardView{Thresholds: builds(4, 5), Tasks: []scheduler.TaskView{
		tv("ENG-1", lifecycle.Working, "data", "Draft the invoice", "", time.Hour),
		tv("ENG-2", lifecycle.ReadyToLand, "data", "Ship the invoice", "#2 ✓ approved · ready to land", time.Hour),
		tv("AUD-2", lifecycle.Working, "data", "Log the access", "", time.Hour),
		tv("ENG-9", lifecycle.Working, "data", "Tidy the logs", "", time.Hour),
		tv("WEB-1", lifecycle.Working, "web", "Fix the map", "", time.Hour),
		merged,
		adHoc(tv("AH-86", lifecycle.Working, "data", "Rename the env var", "", time.Hour)),
		qa,
		adHoc(tv("AH-87", lifecycle.Working, "snowcap", "Clean the grants", "", time.Hour)),
	}}
	m := newModel(&fakeClient{}, v)
	m.opts.Board.RepoOrder = order
	m.width, m.height = 120, 40
	m.layout()
	web := localIssue(1, localissues.Todo)
	web.Repo = "/src/web"
	m = feed(m, mineIssuesMsg{ws: acme, live: true, issues: []linear.Issue{
		inProject("ENG-1", "Billing", "started"), inProject("ENG-2", "Billing", "started"), inProject("AUD-2", "audit", "started"),
		inProject("WEB-1", "Billing", "started"), inProject("ENG-4", "Billing", "unstarted"),
	}}, mineLocalMsg{issues: []localissues.Issue{web, localIssue(2, localissues.Todo)}})
	m, _ = press(m, "v", "v")
	m.sel = "ENG-1"
	return m
}

// outline is the rows on screen, one entry for each line: a Repo line and a
// heading as they show, and a row by its ID.
func outline(m Model) []string {
	var out []string
	for _, l := range m.rowLines(m.width, m.bodyHeight()) {
		_, heading := headingName(l.id)
		if _, repo := repoName(l.id); heading || repo || l.id == "" {
			out = append(out, strings.TrimRight(ansi.Strip(l.text), " "))
			continue
		}
		out = append(out, l.id)
	}
	return out
}

// The Repo view shows each Repo once, in alphabetical order, and No Repo
// after them. Each Repo line counts the rows under it. Under each Repo, each
// Project with rows in that Repo has its own group, with only those rows, so
// Billing shows under data, web, and No Repo. The groups of a Repo sort as in
// the Project view. Each ad hoc Task and its QA Task show in the Ad hoc group
// of their Repo, last in that Repo, so snowcap, which holds only an ad hoc
// Task, has its own line (PROD-BOARD-039, PROD-BOARD-041).
func TestTheRepoViewGroupsTheProjectsByRepo(t *testing.T) {
	m := repoBoard(t)
	if h := ansi.Strip(m.header()); !strings.HasPrefix(h, " lineup   Repo view  ") {
		t.Fatalf("header %q, want lineup and then Repo view", h)
	}
	if got := outline(m); !slices.Equal(got, repoOutline) {
		t.Fatalf("the Repo view shows\n%s\nwant\n%s\n\n%s", strings.Join(got, "\n"), strings.Join(repoOutline, "\n"), screen(m))
	}
	for id, w := range map[string]string{"ENG-2": "needs you", "ENG-1": "working", "LOCAL-1": "next", "WEB-2": "done", "QA-AH-86": "QA"} {
		if got := wordOf(t, m, id); got != w {
			t.Errorf("%s shows %q, want %q", id, got, w)
		}
	}
}

// repoOutline is the outline of repoBoard (PROD-BOARD-039).
var repoOutline = []string{
	" data 6",
	"   Billing · 0/2 merged", "ENG-2", "ENG-1",
	"   audit · 0/1 merged", "AUD-2",
	"   No Project 1", "ENG-9",
	"   Ad hoc 2", "AH-86", "QA-AH-86",
	" snowcap 1",
	"   Ad hoc 1", "AH-87",
	" web 3",
	"   Billing · 0/1 merged", "WEB-1",
	"   No Project 2", "LOCAL-1", "WEB-2",
	" No Repo 2",
	"   Billing · 0/1 merged", "ENG-4",
	"   No Project 1", "LOCAL-2",
}

// A Linear Issue row that takes the Repo of its Project shows under the line
// of that Repo, not under No Repo, so ENG-4 of Billing joins Billing in data
// (PROD-BOARD-043).
func TestARowWithTheRepoOfItsProjectShowsUnderThatRepo(t *testing.T) {
	m := feed(repoBoard(t), mineRoutesMsg{routes: RepoRoutes{Projects: map[string]string{"p-Billing": "acme/data"}}})
	want := slices.Concat([]string{
		" data 7",
		"   Billing · 0/3 merged", "ENG-2", "ENG-1", "ENG-4",
	}, repoOutline[4:20], []string{
		" No Repo 1",
		"   No Project 1", "LOCAL-2",
	})
	if got := outline(m); !slices.Equal(got, want) {
		t.Fatalf("the Repo view shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// j stops on a Repo line: it goes from the last row of a Repo to the line of
// the next Repo, and then to the first heading under it. The strip on a Repo
// line names the Repo and counts its rows, and the strip on a heading names
// the Repo and the Project (PROD-BOARD-013, PROD-BOARD-039, PROD-BOARD-041).
func TestJStopsOnTheRepoLine(t *testing.T) {
	m := repoBoard(t)
	m.sel = "AH-87"
	m, _ = press(m, "j")
	if m.sel != repoKey("web") {
		t.Fatalf("j from AH-87 selects %q, want the line of web", m.sel)
	}
	if f := footerAt(m, 120); !strings.Contains(f, "\n web\n 3 rows\n enter close   j/k move") {
		t.Fatalf("the strip on the Repo line:\n%s", f)
	}
	if out := screen(m); !strings.Contains(out, "\n▸web 3") {
		t.Fatalf("the selected Repo line does not show:\n%s", out)
	}
	m, _ = press(m, "j")
	if m.sel != headingKey("web › Billing") {
		t.Fatalf("j from the line of web selects %q, want the heading of Billing in web", m.sel)
	}
	if f := footerAt(m, 120); !strings.Contains(f, "\n web › Billing\n 1 row\n") {
		t.Fatalf("the strip on the heading:\n%s", f)
	}
	if out := screen(m); !strings.Contains(out, "\n▸  Billing · 0/1 merged") {
		t.Fatalf("the selected heading does not show:\n%s", out)
	}
	m, _ = press(m, "enter")
	if out := screen(m); strings.Contains(out, "WEB-1") || !strings.Contains(out, "▸  Billing · 0/1 merged …") {
		t.Fatalf("enter did not close Billing in web:\n%s", out)
	}
	if got := rowsOf(m, "data › Billing"); !slices.Equal(got, []string{"ENG-2", "ENG-1"}) {
		t.Fatalf("closing Billing in web changed Billing in data to %v", got)
	}
	if m, _ = press(m, "G"); m.sel != "LOCAL-2" {
		t.Fatalf("G selects %q, want the last row", m.sel)
	}
	if m, _ = press(m, "g"); m.sel != repoKey("data") {
		t.Fatalf("g selects %q, want the line of data", m.sel)
	}
}

// enter on a Repo line closes the Repo for this run: its line adds " …" and
// hides every heading and row under it, and the other Repos stay as they
// were. A second enter opens it, and each group under it keeps its own state,
// so Billing, which the user closed before, stays closed and audit stays open
// (PROD-BOARD-041).
func TestEnterOnARepoLineClosesAndOpensTheRepo(t *testing.T) {
	m := repoBoard(t)
	m.sel = headingKey("data › Billing")
	m, _ = press(m, "enter", "k")
	if m.sel != repoKey("data") {
		t.Fatalf("k from the heading of Billing in data selects %q, want the line of data", m.sel)
	}
	m, _ = press(m, "enter")
	closed := append([]string{"▸data 6 …"}, repoOutline[11:]...)
	if got := outline(m); !slices.Equal(got, closed) {
		t.Fatalf("enter on the line of data shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(closed, "\n"))
	}
	if f := footerAt(m, 120); !strings.Contains(f, "\n data\n 6 rows\n enter open   j/k move") {
		t.Fatalf("the strip on the closed Repo line:\n%s", f)
	}
	t.Logf("the Repo view with data closed:\n%s", screen(m))
	m, _ = press(m, "enter")
	open := append([]string{"▸data 6", "   Billing · 0/2 merged …"}, repoOutline[4:]...)
	if got := outline(m); !slices.Equal(got, open) {
		t.Fatalf("a second enter shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(open, "\n"))
	}
}

// withDoneRepos is repoBoard with two more merged build Tasks: ENG-3 of
// Billing in data, which the Tracker holds open, so it is in Follow-up, and
// OPS-1 in Done, the only row of ops.
func withDoneRepos(m Model) Model {
	v := m.board
	followUp := tv("ENG-3", lifecycle.Done, "data", "Bill the trial", "#3 merged", time.Hour)
	ops := tv("OPS-1", lifecycle.Done, "ops", "Rotate the keys", "#4 merged", time.Hour)
	followUp.Outcome, ops.Outcome = string(lifecycle.OutcomeMerged), string(lifecycle.OutcomeMerged)
	v.Tasks = append(slices.Clone(v.Tasks), followUp, ops)
	issues := append(slices.Clone(m.mine.lin[acme.ID]), inProject("ENG-3", "Billing", "started"))
	return feed(m, boardMsg(v), mineIssuesMsg{ws: acme, live: true, issues: issues})
}

// d hides each row with the word done in the Repo view: ENG-3 of Follow-up,
// and WEB-2 and OPS-1 of Done. ops, whose rows are all done, has no line.
// Billing in data keeps its merged count, and each Repo line and No Project
// count only the rows that show. A second d shows every row again
// (PROD-BOARD-044).
func TestDHidesEachDoneRowInTheRepoView(t *testing.T) {
	m := withDoneRepos(repoBoard(t))
	all := slices.Concat([]string{
		" data 7", "   Billing · 1/3 merged", "ENG-2", "ENG-1", "ENG-3",
	}, repoOutline[4:11], []string{
		" ops 1", "   No Project 1", "OPS-1",
	}, repoOutline[11:])
	if got := outline(m); !slices.Equal(got, all) {
		t.Fatalf("before d the Repo view shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(all, "\n"))
	}
	m, _ = press(m, "d")
	hidden := slices.Concat([]string{
		" data 6", "   Billing · 1/3 merged", "ENG-2", "ENG-1",
	}, repoOutline[4:14], []string{
		" web 2", "   Billing · 0/1 merged", "WEB-1", "   No Project 1", "LOCAL-1",
	}, repoOutline[20:])
	if got := outline(m); !slices.Equal(got, hidden) {
		t.Fatalf("after d the Repo view shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(hidden, "\n"))
	}
	for _, id := range []string{"ENG-3", "WEB-2", "OPS-1", repoKey("ops"), headingKey("ops › No Project")} {
		if slices.Contains(m.rowIDs(), id) {
			t.Errorf("%s is a stop after d: %v", id, m.rowIDs())
		}
	}
	m, _ = press(m, "d")
	if got := outline(m); !slices.Equal(got, all) {
		t.Fatalf("after a second d the Repo view shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(all, "\n"))
	}
}

// When d hides the selected done row, or the line or a heading of ops, whose
// rows are all done, the selection goes to the first row (PROD-BOARD-005,
// PROD-BOARD-044).
func TestDMovesTheSelectionOffAHiddenDoneRowInTheRepoView(t *testing.T) {
	for _, sel := range []string{"ENG-3", "OPS-1", repoKey("ops"), headingKey("ops › No Project")} {
		m := withDoneRepos(repoBoard(t))
		m.sel = sel
		if m, _ = press(m, "d"); m.sel != "ENG-2" {
			t.Errorf("d on %s selects %q, want the first row ENG-2:\n%s", sel, m.sel, screen(m))
		}
	}
}

// The filter finds a done row that d hides, under the line of its Repo
// (PROD-BOARD-015, PROD-BOARD-044).
func TestTheFilterFindsAHiddenDoneRowInTheRepoView(t *testing.T) {
	m := withDoneRepos(repoBoard(t))
	m, _ = press(m, "d", "/", "rotate")
	if got, want := outline(m), []string{" ops 1", "   No Project 1", "OPS-1"}; !slices.Equal(got, want) {
		t.Fatalf("the filter shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A tap on a Repo line closes and opens the Repo, as enter does, and opens no
// menu (PROD-BOARD-041).
func TestATapOnARepoLineClosesAndOpensTheRepo(t *testing.T) {
	m := repoBoard(t)
	m, _ = tap(t, m, " web 3")
	if m.sel != repoKey("web") || len(m.menu.items) > 0 || shows(m, "WEB-1") || !shows(m, "▸web 3 …") {
		t.Fatalf("a tap on the line of web selects %q with the menu %v:\n%s", m.sel, m.menu.items, screen(m))
	}
	if !shows(m, "ENG-1") || !shows(m, "LOCAL-2") {
		t.Fatalf("closing web hid the rows of another Repo:\n%s", screen(m))
	}
	m, _ = tap(t, m, "▸web 3 …")
	if !shows(m, "WEB-1") || !shows(m, "LOCAL-1") || shows(m, "web 3 …") {
		t.Fatalf("a second tap did not open web:\n%s", screen(m))
	}
}

// When a closed Repo hides the selected row, the selection goes to the line
// of that Repo. Here the user closes data, selects ENG-1 in the Task view, and
// comes back to the Repo view (PROD-BOARD-041).
func TestAClosedRepoMovesTheSelectionToItsLine(t *testing.T) {
	m := repoBoard(t)
	m.sel = repoKey("data")
	m, _ = press(m, "enter", "v")
	m.sel = "ENG-1"
	m, _ = press(m, "v", "v")
	if m.sel != repoKey("data") || !shows(m, "▸data 6 …") {
		t.Fatalf("the selection is %q, want the line of the closed data:\n%s", m.sel, screen(m))
	}
}

// Under the filter, every Repo with a match shows open, also a closed one, and
// its line counts the matches. j and k skip the Repo lines and the headings
// (PROD-BOARD-015).
func TestTheFilterOpensEveryRepoWithAMatch(t *testing.T) {
	m := repoBoard(t)
	m.sel = repoKey("data")
	m, _ = press(m, "enter", "/", "invoice")
	if got, want := outline(m), []string{" data 2", "   Billing · 0/2 merged", "ENG-2", "ENG-1"}; !slices.Equal(got, want) {
		t.Fatalf("the filter shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if ids := m.rowIDs(); !slices.Equal(ids, []string{"ENG-2", "ENG-1"}) {
		t.Fatalf("the stops under the filter are %v, want the matching rows", ids)
	}
}

// repo_order puts web before data, and snowcap, whose only row is an ad hoc
// Task, before data too. A listed Repo with no rows shows nothing, and No Repo
// stays last (PROD-BOARD-040).
func TestRepoOrderPutsTheListedReposFirst(t *testing.T) {
	for _, c := range []struct {
		order []string
		want  []string
	}{
		{[]string{"gone", "web"}, slices.Concat(repoOutline[14:20], repoOutline[:14], repoOutline[20:])},
		{[]string{"snowcap"}, slices.Concat(repoOutline[11:14], repoOutline[:11], repoOutline[14:])},
	} {
		if got := outline(repoBoard(t, c.order...)); !slices.Equal(got, c.want) {
			t.Errorf("repo_order %v shows\n%s\nwant\n%s", c.order, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}
}

// An ad hoc Task with no Repo shows under No Repo, in its Ad hoc group, last
// (PROD-BOARD-039).
func TestAnAdHocTaskWithNoRepoShowsUnderNoRepo(t *testing.T) {
	m := repoBoard(t)
	v := m.board
	loose := tv("AH-88", lifecycle.Working, "", "Try the idea", "", time.Hour)
	loose.AdHoc = true
	v.Tasks = append(slices.Clone(v.Tasks), loose)
	m = feed(m, boardMsg(v))
	want := slices.Concat(repoOutline[:20], []string{" No Repo 3"}, repoOutline[21:], []string{"   Ad hoc 1", "AH-88"})
	if got := outline(m); !slices.Equal(got, want) {
		t.Fatalf("the Repo view shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// enter on the Ad hoc heading of a Repo closes and opens that group only, as
// on any heading, and the strip names the Repo and Ad hoc. When the closed
// group hides the selected row, the selection goes to its heading. Here the
// user closes Ad hoc in data, selects AH-86 in the Task view, and comes back
// (PROD-BOARD-005, PROD-BOARD-039).
func TestEnterOnAnAdHocHeadingClosesAndOpensIt(t *testing.T) {
	m := repoBoard(t)
	m.sel = "ENG-9"
	m, _ = press(m, "j")
	if f := footerAt(m, 120); !strings.Contains(f, "\n data › Ad hoc\n 2 rows\n enter close   j/k move") {
		t.Fatalf("j from ENG-9 selects %q, want the Ad hoc heading of data with its strip:\n%s", m.sel, f)
	}
	head := m.sel
	m, _ = press(m, "enter")
	closed := slices.Concat(repoOutline[:8], []string{"▸  Ad hoc 2 …"}, repoOutline[11:])
	if got := outline(m); !slices.Equal(got, closed) {
		t.Fatalf("enter on the Ad hoc heading of data shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(closed, "\n"))
	}
	m, _ = press(m, "v")
	m.sel = "AH-86"
	m, _ = press(m, "v", "v")
	if m.sel != head || !shows(m, "▸  Ad hoc 2 …") {
		t.Fatalf("the selection is %q, want the heading of the closed Ad hoc in data:\n%s", m.sel, screen(m))
	}
	m, _ = press(m, "enter")
	open := slices.Concat(repoOutline[:8], []string{"▸  Ad hoc 2"}, repoOutline[9:])
	if got := outline(m); !slices.Equal(got, open) {
		t.Fatalf("a second enter shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(open, "\n"))
	}
}

// A narrow pane shows the same lines, each cut to the width.
func TestTheRepoViewFitsANarrowPane(t *testing.T) {
	wide := repoBoard(t)
	narrow := feed(wide, tea.WindowSizeMsg{Width: 60, Height: 40})
	if got, want := outline(narrow), outline(wide); !slices.Equal(got, want) {
		t.Fatalf("60 columns show\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, l := range strings.Split(screen(narrow), "\n") {
		if lipgloss.Width(l) > 60 {
			t.Fatalf("a line is wider than 60 columns: %q", l)
		}
	}
	t.Logf("the Repo view in 120 columns:\n%s", screen(wide))
	t.Logf("the Repo view in 60 columns:\n%s", screen(narrow))
}

// A capture in the Repo view opens the group and the Repo where the new
// local Issue lands, and selects the new row (PROD-BOARD-005,
// PROD-BOARD-041).
func TestNInTheRepoViewOpensTheGroupAndTheRepoOfTheNewRow(t *testing.T) {
	e, _ := captureEnv(t)
	e.m = feed(e.m, boardMsg(fixture()))
	e.press("v", "v")
	e.m.sel = headingKey("No Repo › No Project")
	e.press("enter")
	e.m.sel = repoKey("No Repo")
	e.press("enter")
	if out := screen(e.m); strings.Contains(out, "LOCAL-1") || e.m.sel != repoKey("No Repo") || !strings.Contains(out, "▸No Repo 3 …") {
		t.Fatalf("enter did not close No Project and then No Repo:\n%s", out)
	}
	e.press("n", "Retry failed loads", "enter")
	if out := screen(e.m); e.m.sel != "LOCAL-2" || !strings.Contains(out, "Retry failed loads") {
		t.Fatalf("selection %q, want the new row LOCAL-2 on screen:\n%s", e.m.sel, out)
	}
}

// For any rows and any repo_order, the Repo view lists the rows that the
// Project view lists, each once. Each row shows under the line of its Repo,
// or of No Repo. An ad hoc row shows in the Ad hoc group of that Repo, which
// is the last group of the Repo, and no other row does, also of a Project
// named Ad hoc. The Repos show once each: the Repos of repo_order in its
// order, then the other Repos in alphabetical order, then No Repo
// (PROD-BOARD-039, PROD-BOARD-040).
func TestTheRepoViewListsTheRowsOfTheProjectView(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		stages := []lifecycle.Stage{lifecycle.Working, lifecycle.CIRunning, lifecycle.ReadyToLand, lifecycle.Done, lifecycle.QAWaiting, lifecycle.Shaping}
		projects := []string{"", "Billing", "billing", "No Project", "Ad hoc"}
		repos := []string{"", "data", "Data", "web"}
		want := map[string]string{} // the Repo that each row shows under
		adHocRows := map[string]bool{}
		var tasks []scheduler.TaskView
		var lin []linear.Issue
		for i := range rapid.IntRange(0, 10).Draw(t, "tasks") {
			task := tv(fmt.Sprintf("ENG-%d", i), rapid.SampledFrom(stages).Draw(t, "stage"), rapid.SampledFrom(repos).Draw(t, "Task repo"), "t", "", 0)
			task.Kind = rapid.SampledFrom([]lifecycle.Kind{lifecycle.KindBuild, lifecycle.KindQA, lifecycle.KindLead, lifecycle.KindReview}).Draw(t, "kind")
			task.AdHoc = (task.Kind == lifecycle.KindBuild || task.Kind == lifecycle.KindQA) && rapid.Bool().Draw(t, "ad hoc")
			want[task.ID], adHocRows[task.ID] = cmp.Or(task.Repo, "No Repo"), task.AdHoc
			switch p := rapid.SampledFrom(projects).Draw(t, "Task project"); {
			case task.AdHoc:
			case task.Kind == lifecycle.KindLead:
				task.Project = p
			case p != "":
				lin = append(lin, inProject(task.ID, p, rapid.SampledFrom([]string{"started", "unstarted"}).Draw(t, "Task state")))
			}
			tasks = append(tasks, task)
		}
		for i := range rapid.IntRange(0, 5).Draw(t, "Issues") {
			is := mineIssue(fmt.Sprintf("APP-%d", i), rapid.SampledFrom([]string{"unstarted", "backlog"}).Draw(t, "Issue state"), 1)
			if p := rapid.SampledFrom(projects).Draw(t, "Issue project"); p != "" {
				is.Project = &linear.Project{Name: p}
			}
			lin = append(lin, is)
			want[is.Identifier] = "No Repo"
		}
		var loc []localissues.Issue
		for i := range rapid.IntRange(0, 5).Draw(t, "local Issues") {
			is := localIssue(i+1, rapid.SampledFrom([]localissues.Status{localissues.Todo, localissues.Backlog}).Draw(t, "local status"))
			want[is.ID()] = "No Repo"
			if r := rapid.SampledFrom(repos).Draw(t, "local repo"); r != "" {
				is.Repo, want[is.ID()] = "/src/"+r, r
			}
			loc = append(loc, is)
		}
		hidden := rapid.SliceOfDistinct(rapid.SampledFrom([]string{"Follow-up", "Backlog", "Up next", "Working", "Waiting", "Done"}), func(g string) string { return g }).Draw(t, "hidden")
		order := rapid.SliceOfDistinct(rapid.SampledFrom([]string{"data", "Data", "web", "gone", "No Repo"}), func(r string) string { return r }).Draw(t, "repo order")
		m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: tasks})
		m.opts.Board.RepoOrder = order
		m.height = 1000
		m.mine.lin[acme.ID] = lin
		m.mine.loc = loc
		m.lay = newSections(config.Board{Order: config.DefaultBoard().Order, Hidden: hidden})
		m.setBoard(m.board)
		rows := func(m Model) []string {
			return slices.DeleteFunc(m.rowIDs(), func(id string) bool {
				_, heading := headingName(id)
				_, repo := repoName(id)
				return heading || repo
			})
		}
		m, _ = press(m, "v")
		inProjects := rows(m)
		m, _ = press(m, "v")
		inRepos := rows(m)
		if !slices.Equal(slices.Sorted(slices.Values(inRepos)), slices.Sorted(slices.Values(inProjects))) {
			t.Fatalf("the Repo view lists %v, want the rows %v of the Project view", inRepos, inProjects)
		}
		if len(inRepos) == 0 {
			return
		}
		var repoLines []string
		under, inAdHoc := "", false
		for _, l := range m.rowLines(m.width, m.bodyHeight()) {
			g, heading := headingName(l.id)
			r, repo := repoName(l.id)
			switch {
			case heading && inAdHoc:
				t.Fatalf("the group %q shows after Ad hoc in %s:\n%s", g, under, screen(m))
			case heading:
				inAdHoc = g == adHocKey(under)
			case repo:
				under, inAdHoc = r, false
				repoLines = append(repoLines, r)
			case under != want[l.id]:
				t.Fatalf("%s shows under %q, want %q:\n%s", l.id, under, want[l.id], screen(m))
			case inAdHoc != adHocRows[l.id]:
				t.Fatalf("%s shows in Ad hoc: %v, want %v:\n%s", l.id, inAdHoc, adHocRows[l.id], screen(m))
			}
		}
		named := slices.DeleteFunc(slices.Clone(repoLines), func(r string) bool { return r == "No Repo" })
		if i := slices.Index(repoLines, "No Repo"); i >= 0 && i != len(repoLines)-1 {
			t.Fatalf("No Repo is not the last Repo in %v", repoLines)
		}
		listed := slices.DeleteFunc(slices.Clone(order), func(r string) bool { return !slices.Contains(named, r) })
		rest := named[len(listed):]
		if !slices.Equal(named[:len(listed)], listed) || slices.ContainsFunc(rest, func(r string) bool { return slices.Contains(order, r) }) ||
			!slices.IsSortedFunc(rest, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }) ||
			len(slices.Compact(slices.Sorted(slices.Values(repoLines)))) != len(repoLines) {
			t.Fatalf("the Repos show as %v, want each once, the Repos of %v first and then the rest in alphabetical order", repoLines, order)
		}
	})
}

// indentLine is one line of the rows on screen in the Repo view, stripped of
// its escape codes: a heading, a Repo line, or a row by its ID.
type indentLine struct {
	id, text      string
	heading, repo bool
}

func indentLines(m Model) []indentLine {
	var out []indentLine
	for _, l := range m.rowLines(m.width, m.bodyHeight()) {
		_, heading := headingName(l.id)
		_, repo := repoName(l.id)
		out = append(out, indentLine{l.id, ansi.Strip(l.text), heading, repo})
	}
	return out
}

// textCell is the cell where the text of the stripped line l starts, after
// its blanks and its marker.
func textCell(l string) int { return lipgloss.Width(l) - lipgloss.Width(strings.TrimLeft(l, " ▸")) }

// fieldsOf is each run of text on the stripped row line l and the cell where
// it starts. Two blanks end a run, and the marker and the mark count as blanks.
func fieldsOf(l string) (cells []int, texts []string) {
	l = strings.NewReplacer("▸", " ", "✓", " ").Replace(l)
	for _, ix := range regexp.MustCompile(`\S+( \S+)*`).FindAllStringIndex(l, -1) {
		cells, texts = append(cells, lipgloss.Width(l[:ix[0]])), append(texts, l[ix[0]:ix[1]])
	}
	return cells, texts
}

// In the Repo view, each row shows one level in from the heading of its
// group: its ID starts 2 cells right of the heading's name. The marker ▸ of
// the selected row shows in the column of the name, and the mark ✓ in the
// next cell. Each heading is under a Repo line and keeps its name in cell 3
// (PROD-BOARD-039).
func TestEachRowShowsOneLevelInFromItsHeading(t *testing.T) {
	m := repoBoard(t)
	m.sel = "LOCAL-1"
	m, _ = press(m, "space")
	m.sel = "ENG-1"
	head, rows := -1, 0
	for _, l := range indentLines(m) {
		switch {
		case l.repo:
			head = -1
		case l.heading:
			if head = textCell(l.text); head != 3 {
				t.Errorf("the heading %q shows its name in cell %d, want 3", l.text, head)
			}
		case l.id != "":
			rows++
			if got := cellOf(l.text, l.id); got != head+2 {
				t.Errorf("%s starts in cell %d, want %d, 2 right of its heading:\n%s", l.id, got, head+2, screen(m))
			}
		}
	}
	if rows != 12 {
		t.Fatalf("%d rows show, want 12:\n%s", rows, screen(m))
	}
	sel, marked := lineOf(t, screen(m), "ENG-1 "), lineOf(t, screen(m), "LOCAL-1 ")
	if got := cellOf(sel, "▸"); got != 3 {
		t.Errorf("the marker of ENG-1 shows in cell %d, want 3, the name of its heading: %q", got, sel)
	}
	if got := cellOf(marked, "✓"); got != 4 {
		t.Errorf("the mark of LOCAL-1 shows in cell %d, want 4, after the marker: %q", got, marked)
	}
	t.Logf("the Repo view in 120 columns:\n%s", screen(m))
}

// The status word of every row in the Repo view starts in one column, in a
// wide pane and in a narrow one. A narrow pane cuts the titles and shows each
// ID and status word in full (PROD-BOARD-023, PROD-BOARD-039).
func TestTheRepoViewShowsTheStatusWordsInOneColumn(t *testing.T) {
	wide := repoBoard(t)
	words := map[string]string{}
	for _, width := range []int{120, 60, 40} {
		m := feed(wide, tea.WindowSizeMsg{Width: width, Height: 40})
		col, cut := -1, false
		for _, l := range indentLines(m) {
			if l.heading || l.repo || l.id == "" {
				continue
			}
			cells, texts := fieldsOf(l.text)
			if len(texts) < 3 || texts[0] != l.id {
				t.Fatalf("at %d columns, the row %s shows %q, want its ID, its title, and its status word", width, l.id, l.text)
			}
			if col < 0 {
				col = cells[2]
			}
			if cells[2] != col {
				t.Errorf("at %d columns, the status word of %s starts in cell %d, want %d:\n%s", width, l.id, cells[2], col, screen(m))
			}
			if w, ok := words[l.id]; ok && texts[2] != w {
				t.Errorf("at %d columns, %s shows the status word %q, want %q", width, l.id, texts[2], w)
			}
			words[l.id] = texts[2]
			cut = cut || strings.HasSuffix(texts[1], "…")
		}
		if width == 40 && !cut {
			t.Errorf("at %d columns no title is cut:\n%s", width, screen(m))
		}
		t.Logf("the Repo view in %d columns:\n%s", width, screen(m))
	}
}

// The Task view and the Project view show each heading's name in cell 1 and
// each row's ID in cell 3. The more line of Team starts its text in cell 3
// too (PROD-BOARD-024, PROD-BOARD-039).
func TestTheTaskAndProjectViewsKeepTheirIndent(t *testing.T) {
	m, _ := press(repoBoard(t), "v")
	for _, view := range []string{"Task view", "Project view"} {
		rows := 0
		for _, l := range indentLines(m) {
			switch {
			case l.heading:
				if got := textCell(l.text); got != 1 {
					t.Errorf("in the %s, the heading %q shows its name in cell %d, want 1", view, l.text, got)
				}
			case l.id != "":
				rows++
				if got := cellOf(l.text, l.id); got != 3 {
					t.Errorf("in the %s, %s starts in cell %d, want 3:\n%s", view, l.id, got, screen(m))
				}
			}
		}
		if rows == 0 {
			t.Fatalf("the %s shows no row:\n%s", view, screen(m))
		}
		m, _ = press(m, "v")
	}
	e := bigTeam(t, 15)
	if l := lineOf(t, screen(e.m), "+ 5 more rows"); cellOf(l, "+") != 3 {
		t.Errorf("the more line of Team %q starts in cell %d, want 3", l, cellOf(l, "+"))
	}
}
