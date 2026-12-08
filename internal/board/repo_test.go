package board

import (
	"cmp"
	"fmt"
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
// of AH-86.
func repoBoard(t *testing.T) Model {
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
		if _, heading := headingName(l.id); heading || l.id == "" {
			out = append(out, strings.TrimRight(ansi.Strip(l.text), " "))
			continue
		}
		out = append(out, l.id)
	}
	return out
}

// The Repo view shows each Repo once, in alphabetical order, and No Repo
// after them. Under each Repo, each Project with rows in that Repo has its
// own group, with only those rows, so Billing shows under data, web, and No
// Repo. The groups of a Repo sort as in the Project view. The ad hoc Tasks
// and their QA Task show in Ad hoc, last, so snowcap, which holds only an ad
// hoc Task, has no line (PROD-BOARD-039).
func TestTheRepoViewGroupsTheProjectsByRepo(t *testing.T) {
	m := repoBoard(t)
	if h := ansi.Strip(m.header()); !strings.HasPrefix(h, " lineup   Repo view  ") {
		t.Fatalf("header %q, want lineup and then Repo view", h)
	}
	want := []string{
		" data",
		"   Billing · 0/2 merged", "ENG-2", "ENG-1",
		"   audit · 0/1 merged", "AUD-2",
		"   No Project 1", "ENG-9",
		" web",
		"   Billing · 0/1 merged", "WEB-1",
		"   No Project 2", "LOCAL-1", "WEB-2",
		" No Repo",
		"   Billing · 0/1 merged", "ENG-4",
		"   No Project 1", "LOCAL-2",
		" Ad hoc 3", "AH-86", "AH-87", "QA-AH-86",
	}
	if got := outline(m); !slices.Equal(got, want) {
		t.Fatalf("the Repo view shows\n%s\nwant\n%s\n\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), screen(m))
	}
	for id, w := range map[string]string{"ENG-2": "needs you", "ENG-1": "working", "LOCAL-1": "next", "WEB-2": "done", "QA-AH-86": "QA"} {
		if got := wordOf(t, m, id); got != w {
			t.Errorf("%s shows %q, want %q", id, got, w)
		}
	}
}

// A Repo line is no selection stop: j goes from the last row of a Repo to the
// first heading of the next Repo. The strip on a heading names the Repo and
// the Project (PROD-BOARD-013, PROD-BOARD-039).
func TestJSkipsTheRepoLine(t *testing.T) {
	m := repoBoard(t)
	m.sel = "ENG-9"
	m, _ = press(m, "j")
	if m.sel != headingKey("web › Billing") {
		t.Fatalf("j from ENG-9 selects %q, want the heading of Billing in web", m.sel)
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

// A capture in the Repo view opens the group where the new local Issue
// lands, and selects the new row (PROD-BOARD-005).
func TestNInTheRepoViewOpensTheGroupOfTheNewRow(t *testing.T) {
	e, _ := captureEnv(t)
	e.m = feed(e.m, boardMsg(fixture()))
	e.press("v", "v")
	e.m.sel = headingKey("No Repo › No Project")
	e.press("enter")
	if out := screen(e.m); strings.Contains(out, "LOCAL-1") {
		t.Fatalf("enter did not close No Project in No Repo:\n%s", out)
	}
	e.press("n", "Retry failed loads", "enter")
	if out := screen(e.m); e.m.sel != "LOCAL-2" || !strings.Contains(out, "Retry failed loads") {
		t.Fatalf("selection %q, want the new row LOCAL-2 on screen:\n%s", e.m.sel, out)
	}
}

// For any rows, the Repo view lists the rows that the Project view lists,
// each once. A row that is not ad hoc shows under the line of its Repo, or
// of No Repo, and an ad hoc row shows in Ad hoc. The Repos show once each, in
// alphabetical order, then No Repo, and Ad hoc comes last (PROD-BOARD-039).
func TestTheRepoViewListsTheRowsOfTheProjectView(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		stages := []lifecycle.Stage{lifecycle.Working, lifecycle.CIRunning, lifecycle.ReadyToLand, lifecycle.Done, lifecycle.QAWaiting, lifecycle.Shaping}
		projects := []string{"", "Billing", "billing", "No Project", "Ad hoc"}
		repos := []string{"", "data", "Data", "web"}
		want := map[string]string{} // the Repo that each row shows under, or Ad hoc
		var tasks []scheduler.TaskView
		var lin []linear.Issue
		for i := range rapid.IntRange(0, 10).Draw(t, "tasks") {
			task := tv(fmt.Sprintf("ENG-%d", i), rapid.SampledFrom(stages).Draw(t, "stage"), rapid.SampledFrom(repos).Draw(t, "Task repo"), "t", "", 0)
			task.Kind = rapid.SampledFrom([]lifecycle.Kind{lifecycle.KindBuild, lifecycle.KindQA, lifecycle.KindLead, lifecycle.KindReview}).Draw(t, "kind")
			task.AdHoc = (task.Kind == lifecycle.KindBuild || task.Kind == lifecycle.KindQA) && rapid.Bool().Draw(t, "ad hoc")
			want[task.ID] = cmp.Or(task.Repo, "No Repo")
			switch p := rapid.SampledFrom(projects).Draw(t, "Task project"); {
			case task.AdHoc:
				want[task.ID] = "Ad hoc"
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
		m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: tasks})
		m.height = 1000
		m.mine.lin[acme.ID] = lin
		m.mine.loc = loc
		m.lay = newSections(config.Board{Order: config.DefaultBoard().Order, Hidden: hidden})
		m.setBoard(m.board)
		rows := func(m Model) []string {
			return slices.DeleteFunc(m.rowIDs(), func(id string) bool {
				_, heading := headingName(id)
				return heading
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
		var repoLines, headings []string
		under := ""
		for _, l := range m.rowLines(m.width, m.bodyHeight()) {
			switch g, heading := headingName(l.id); {
			case heading:
				headings = append(headings, g)
				if g == adHoc {
					under = "Ad hoc"
				}
			case l.id == "":
				under = strings.TrimSpace(ansi.Strip(l.text))
				repoLines = append(repoLines, under)
			case under != want[l.id]:
				t.Fatalf("%s shows under %q, want %q:\n%s", l.id, under, want[l.id], screen(m))
			}
		}
		if i := slices.Index(headings, adHoc); i >= 0 && i != len(headings)-1 {
			t.Fatalf("Ad hoc is not the last group in %v", headings)
		}
		named := slices.DeleteFunc(slices.Clone(repoLines), func(r string) bool { return r == "No Repo" })
		if i := slices.Index(repoLines, "No Repo"); i >= 0 && i != len(repoLines)-1 {
			t.Fatalf("No Repo is not the last Repo in %v", repoLines)
		}
		if !slices.IsSortedFunc(named, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }) || len(slices.Compact(slices.Sorted(slices.Values(repoLines)))) != len(repoLines) {
			t.Fatalf("the Repos show as %v, want each once in alphabetical order", repoLines)
		}
	})
}
