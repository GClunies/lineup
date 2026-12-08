package board

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/scheduler"
)

// exampleBoard is the Board of the example in Issue 123, 95 columns wide.
// AH-63 waits for the user because its Worker stopped, and AH-64 works.
func exampleBoard() Model {
	stopped := tv("AH-63", lifecycle.Working, "lineup", "setup and brainstorming session", "stopped", 24*time.Hour)
	stopped.Flag, stopped.Group = "stopped", "Needs you"
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(2, 5), Tasks: []scheduler.TaskView{
		stopped,
		tv("AH-64", lifecycle.Working, "lineup", "Start a sessions to explore the ideas and UI here", "", 5*time.Hour),
	}})
	m.width = 95
	return m
}

// blockedBoard is exampleBoard with two Up next Issues. ENG-901 waits on ENG-900.
func blockedBoard() Model {
	return feed(exampleBoard(), mineIssuesMsg{ws: linear.Workspace{ID: "w1", Name: "Crexi"}, live: true,
		issues: []linear.Issue{mineIssue("ENG-900", "unstarted", 2), mineIssue("ENG-901", "unstarted", 2, "ENG-900")}})
}

func TestEachRowShowsItsStatusWordInItsOwnColumn(t *testing.T) {
	out := screen(exampleBoard())
	stopped, working := lineOf(t, out, "AH-63"), lineOf(t, out, "AH-64")
	at := cellOf(stopped, "stopped")
	if at < 0 || cellOf(working, "working") != at {
		t.Fatalf("each row must show its status word, both at one cell:\n%s", out)
	}
	if title := at - cellOf(working, "Start a sessions") - 2; title < 45 {
		t.Errorf("the title gets %d cells at 95 columns, want at least 45:\n%s", title, out)
	}
	for _, l := range []string{stopped, working} {
		if lipgloss.Width(l) > 95 {
			t.Errorf("the row is %d cells wide at 95 columns: %q", lipgloss.Width(l), l)
		}
	}
}

// statusOf is the status word on the row of task, alone on a Board. The Task
// has no age, no Repo, and no skill, so the word ends the row.
func statusOf(t *testing.T, task scheduler.TaskView) string {
	t.Helper()
	l := strings.TrimSpace(lineOf(t, viewAt(newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: []scheduler.TaskView{task}}), 100), task.ID))
	fields := regexp.MustCompile(`\s{2,}`).Split(l, -1)
	return fields[len(fields)-1]
}

func TestEveryStageAndFlagHasAStatusOfAtMostTwoWords(t *testing.T) {
	stages := map[lifecycle.Stage]string{
		lifecycle.Working: "working", lifecycle.CIRunning: "CI running", lifecycle.CIDebug: "CI debug",
		lifecycle.InReview: "in review", lifecycle.Responding: "responding", lifecycle.ReadyToLand: "ready", lifecycle.Done: "done",
		lifecycle.Reviewing: "reviewing", lifecycle.ReviewReady: "review ready",
		lifecycle.QAWaiting: "QA waiting", lifecycle.Verifying: "verifying", lifecycle.QAFailed: "QA failed",
		lifecycle.Shaping: "shaping", lifecycle.SplitReady: "split ready",
		lifecycle.Running: "running", lifecycle.ProjectDone: "project done",
	}
	flags := map[lifecycle.Reason]string{
		lifecycle.ReasonQuestion: "question", lifecycle.ReasonPermission: "permission", lifecycle.ReasonAuth: "auth",
		lifecycle.ReasonError: "error", lifecycle.ReasonSetupFailed: "setup failed", lifecycle.ReasonStopped: "stopped",
		lifecycle.ReasonBudgetSpent: "budget spent", lifecycle.ReasonTabClosed: "tab closed", lifecycle.ReasonWorkerSilent: "worker silent",
		lifecycle.ReasonDraft: "draft", lifecycle.ReasonNoBotReview: "bot late", lifecycle.ReasonDrafts: "drafts",
		lifecycle.ReasonPRClosed: "PR closed", "worker lost": "worker lost",
		lifecycle.ReasonThreshold: "threshold", lifecycle.ReasonDependencyClosed: "dependency closed",
	}
	check := func(name string, task scheduler.TaskView, want string) {
		got := statusOf(t, task)
		if got != want {
			t.Errorf("%s: the row shows %q, want %q", name, got, want)
		}
		if n := len(strings.Fields(got)); n > 2 {
			t.Errorf("%s: %q is %d words, want at most 2", name, got, n)
		}
	}
	for _, st := range lifecycle.Stages() {
		want, ok := stages[st]
		if !ok {
			t.Errorf("the test has no status word for the Stage %s", st)
			continue
		}
		check(st.String(), scheduler.TaskView{ID: "ENG-1", Title: "Job", Stage: st.String(), StageKey: st.Key(), Group: groupOf[st]}, want)
	}
	for r, want := range flags {
		check("flag "+string(r), scheduler.TaskView{ID: "ENG-1", Title: "Job", Stage: lifecycle.Working.String(), StageKey: lifecycle.Working.Key(),
			Group: "Needs you", Flag: string(r), Note: string(r) + ": what happened"}, want)
	}
}

func TestANeedsYouRowShowsItsReasonAndNotItsNote(t *testing.T) {
	v := exampleBoard().board
	closed := tv("AH-65", lifecycle.InReview, "lineup", "Retry failed loads", "pr closed: #5226 closed without a merge", time.Hour)
	closed.Flag, closed.Group, closed.PRNumber = "pr closed", "Needs you", 5226
	v.Tasks = append(v.Tasks, closed)
	m := newModel(&fakeClient{}, v)
	m.width, m.sel = 95, "AH-65"
	out := screen(m)
	if l := lineOf(t, out, "AH-65"); !strings.Contains(l, "PR closed") || strings.Contains(l, "closed without") {
		t.Errorf("the row must show PR closed and not the note: %q", l)
	}
	if f := footerAt(m, 95); !strings.Contains(f, "pr closed: #5226 closed without a merge") || strings.Count(f, "#5226") != 1 {
		t.Errorf("the strip must show the note in full and name the PR once:\n%s", f)
	}
}

func TestABlockedIssueRowShowsBlockedAndTheStripNamesTheBlockers(t *testing.T) {
	m := blockedBoard()
	m.sel = "ENG-901"
	out := screen(m)
	if l := lineOf(t, out, "ENG-901"); !strings.Contains(l, "blocked") || strings.Contains(l, "blocked by") {
		t.Errorf("the blocked row must show blocked and not its blockers: %q", l)
	}
	if l := lineOf(t, out, "ENG-900"); !strings.Contains(l, "up next") {
		t.Errorf("the Up next row must show up next: %q", l)
	}
	if f := footerAt(m, 95); !strings.Contains(f, "\n ENG-901 · Up next · blocked by ENG-900\n") {
		t.Errorf("the strip must name the blockers:\n%s", f)
	}
}

// strip is the lines of the strip under the rows of m at the width.
func strip(m Model, w int) []string { return strings.Split(footerAt(m, w), "\n") }

func TestTheStripShowsTheSelectedRowsTitleAndFacts(t *testing.T) {
	m := exampleBoard()
	m.sel = "AH-64"
	want := []string{
		" " + strings.Repeat("─", 94),
		" Start a sessions to explore the ideas and UI here",
		" AH-64 · Working · lineup",
	}
	got := strip(m, 95)
	if !slices.Equal(got[:len(got)-1], want) || !strings.HasSuffix(got[len(got)-1], "? all keys") {
		t.Fatalf("strip:\n%s\nwant:\n%s\nthen the hints", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestTheStripNamesThePROnceAndShowsTheNote(t *testing.T) {
	review := tv("ENG-801", lifecycle.InReview, "data-platform", "Rate limit the login endpoint", "#4636 ✗ changes requested · 2 open threads", 5*time.Hour)
	review.PRNumber = 4636
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: []scheduler.TaskView{review}})
	m.sel = "ENG-801"
	if got := strip(m, 100); len(got) < 3 || got[2] != " ENG-801 · In review · data-platform · #4636 ✗ changes requested · 2 open threads" {
		t.Errorf("strip %q, want the ID, the Stage, the Repo, and the note, which names the PR", got)
	}
}

func TestTheStripWrapsALongTitleAndNoteAtSixtyColumns(t *testing.T) {
	v := landingBoard().board
	long := tv("ENG-813", lifecycle.Working, "data-platform", "Move the nightly export job off the legacy pricing tables and onto the new views", "", time.Hour)
	v.Tasks = append(v.Tasks, long)
	m := newModel(&fakeClient{}, v)
	for id, want := range map[string]string{
		"ENG-812": "#5200 ✓ approved · 2 checks pending · optional failed: lint, e2e",
		"ENG-813": "Move the nightly export job off the legacy pricing tables and onto the new views",
	} {
		m.sel = id
		lines := strip(m, 60)
		for _, l := range lines {
			if lipgloss.Width(l) > 60 || strings.Contains(l, "…") {
				t.Errorf("%s: a strip line is cut or wider than 60 cells: %q", id, l)
			}
		}
		if text := strings.Join(strings.Fields(strings.Join(lines, " ")), " "); !strings.Contains(text, want) {
			t.Errorf("%s: the strip must show %q in full:\n%s", id, want, strings.Join(lines, "\n"))
		}
	}
}

func TestOnAHeadingTheStripCountsTheRows(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	for g, want := range map[string][]string{"Working": {" Working", " 3 rows"}, "Done": {" Done", " 1 row"}} {
		m.sel = headingKey(g)
		if got := strip(m, 100); len(got) < 3 || !slices.Equal(got[1:3], want) {
			t.Errorf("on the %s heading the strip shows %q, want %q", g, got, want)
		}
	}
}

func TestWithNoRowTheStripShowsTheRuleAndTheHints(t *testing.T) {
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5)})
	got := strip(m, 60)
	if len(got) != 2 || got[0] != " "+strings.Repeat("─", 59) || !strings.HasSuffix(got[1], "? all keys") {
		t.Errorf("strip %q, want the rule and the hints", got)
	}
}

// A status is a word, so it reads with color off, as NO_COLOR sets it. With
// color on, a row that needs the user shows its word in pink.
func TestAStatusIsAWordWithAndWithoutColor(t *testing.T) {
	words := map[string]string{"AH-63": "stopped", "AH-64": "working", "ENG-900": "up next", "ENG-901": "blocked"}
	for _, p := range []colorprofile.Profile{colorprofile.Ascii, colorprofile.TrueColor} {
		var out strings.Builder
		if _, err := (&colorprofile.Writer{Forward: &out, Profile: p}).WriteString(blockedBoard().View().Content); err != nil {
			t.Fatal(err)
		}
		raw := out.String()
		if colored := strings.Contains(raw, "\x1b[38;"); colored != (p != colorprofile.Ascii) {
			t.Fatalf("profile %v: the screen has color codes: %v", p, colored)
		}
		for id, word := range words {
			l := lineOf(t, raw, id)
			at := strings.Index(l, word)
			if at < 0 {
				t.Errorf("profile %v: the %s row lacks %q: %q", p, id, word, l)
				continue
			}
			if p == colorprofile.Ascii {
				continue
			}
			if alert, last := id == "AH-63" || id == "ENG-901", lastSGR(l[:at]); strings.Contains(last, pinkSGR) != alert {
				t.Errorf("the %s row shows %q in %q, want pink %v", id, word, last, alert)
			}
		}
	}
}

// pinkSGR is the true color code of pink.
const pinkSGR = "38;2;243;163;181"

// lastSGR is the parameters of the last escape code in s, the style of what
// comes after s.
func lastSGR(s string) string {
	codes := regexp.MustCompile(`\x1b\[([0-9;]*)m`).FindAllStringSubmatch(s, -1)
	if len(codes) == 0 {
		return ""
	}
	return codes[len(codes)-1][1]
}

// A QA check that waits at the qa threshold needs the user, so its row
// shows threshold in pink (PROD-QA-007).
func TestAHeldQACheckShowsThresholdInPink(t *testing.T) {
	held := scheduler.TaskView{ID: "QA-ENG-1", Kind: lifecycle.KindQA, Title: "Check billing", Stage: lifecycle.QAWaiting.String(),
		StageKey: lifecycle.QAWaiting.Key(), Group: lifecycle.GroupNeedsYou.String(), Flag: string(lifecycle.ReasonThreshold), FlagDetail: "qa 2/2", Note: "threshold: qa 2/2"}
	working := scheduler.TaskView{ID: "AH-64", Title: "Fix the map", Stage: lifecycle.Working.String(), StageKey: lifecycle.Working.Key(), Group: lifecycle.GroupWorking.String()}
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: []scheduler.TaskView{held, working}})
	m.width, m.sel = 100, "AH-64"
	m.layout()
	l := lineOf(t, openAll(m).View().Content, "QA-ENG-1")
	at := strings.Index(l, "threshold")
	if at < 0 || !strings.Contains(lastSGR(l[:at]), pinkSGR) {
		t.Fatalf("the held row %q does not show threshold in pink", l)
	}
}

// bandCells is one entry for each cell of a rendered line: true when the cell
// has a background color.
func bandCells(line string) []bool {
	var cells []bool
	bg := false
	for len(line) > 0 {
		if strings.HasPrefix(line, "\x1b[") {
			end := strings.IndexByte(line, 'm')
			ps := strings.Split(line[2:end], ";")
			for i := 0; i < len(ps); i++ {
				switch p := ps[i]; {
				case p == "" || p == "0" || p == "49":
					bg = false
				case p == "48" || p == "38" || p == "58":
					bg = bg || p == "48"
					if i+1 < len(ps) && ps[i+1] == "5" {
						i += 2
					} else if i+1 < len(ps) && ps[i+1] == "2" {
						i += 4
					}
				case len(p) == 2 && p[0] == '4' && p[1] <= '7', len(p) == 3 && strings.HasPrefix(p, "10"):
					bg = true
				}
			}
			line = line[end+1:]
			continue
		}
		r, size := utf8.DecodeRuneInString(line)
		for range lipgloss.Width(string(r)) {
			cells = append(cells, bg)
		}
		line = line[size:]
	}
	return cells
}

// The selected row, heading, Repo line, or menu item carries a background
// over the whole width, the marker and the last cell included. Other rows
// have none (PROD-BOARD-010).
func TestTheSelectionHasABackgroundOverTheFullWidth(t *testing.T) {
	at := func(m Model, w int, sel string) Model {
		m.width, m.sel = w, sel
		return m
	}
	menu, _ := tap(t, at(exampleBoard(), 95, "AH-64"), "AH-63")
	marked := markEnv(t, 0)
	marked.mark("ENG-9")
	for _, c := range []struct {
		name   string
		m      Model
		marked string // a text on the selected line
		other  string // a text on a line that is not selected
	}{
		{"a Task row", at(exampleBoard(), 95, "AH-64"), "AH-64", "AH-63"},
		{"a row that needs the user", at(exampleBoard(), 95, "AH-63"), "AH-63", "AH-64"},
		{"a row cut to fit 30 columns", at(exampleBoard(), 30, "AH-64"), "AH-64", "AH-63"},
		{"a heading", at(exampleBoard(), 95, headingKey("Working")), "Working 1", "AH-64"},
		{"a Repo line", at(repoBoard(t), 95, repoKey("web")), "web 3", "WEB-1"},
		{"a menu item", menu, "▸ open the tab", "details"},
		{"a marked Issue row", marked.m, "ENG-9", "LOCAL-1"},
	} {
		raw := strings.Split(c.m.View().Content, "\n")
		var sel, other string
		for _, l := range raw {
			switch s := ansi.Strip(l); {
			case sel == "" && strings.Contains(s, c.marked):
				sel = l
			case other == "" && strings.Contains(s, c.other):
				other = l
			}
		}
		if sel == "" || other == "" {
			t.Fatalf("%s: no line holds %q or %q:\n%s", c.name, c.marked, c.other, ansi.Strip(c.m.View().Content))
		}
		if !strings.Contains(ansi.Strip(sel), "▸") {
			t.Errorf("%s: the selected line has no marker: %q", c.name, ansi.Strip(sel))
		}
		cells := bandCells(sel)
		if len(cells) != c.m.width {
			t.Errorf("%s: the selected line is %d cells wide, want %d: %q", c.name, len(cells), c.m.width, ansi.Strip(sel))
		}
		for i, on := range cells {
			if !on {
				t.Errorf("%s: cell %d of the selected line has no background: %q", c.name, i, sel)
				break
			}
		}
		if slices.Contains(bandCells(other), true) {
			t.Errorf("%s: a line that is not selected has a background: %q", c.name, other)
		}
	}
}

// A title shows as one line with no URL in the row, the strip, and the menu
// of a tap.
func TestARowShowsItsTitleAsOneLineWithNoURL(t *testing.T) {
	adHoc := tv("AH-64", lifecycle.Working, "lineup", "Start a sessions to explore the ideas and UI here:\n- https:/", "", 5*time.Hour)
	issue := mineIssue("ENG-900", "unstarted", 2)
	issue.Title = "Read the notes at https://x.com/abc\nand more"
	m := feed(newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: []scheduler.TaskView{adHoc}}),
		mineIssuesMsg{ws: linear.Workspace{ID: "w1", Name: "Crexi"}, live: true, issues: []linear.Issue{issue}})
	for id, want := range map[string]string{"AH-64": "Start a sessions to explore the ideas and UI here", "ENG-900": "Read the notes at"} {
		m.sel = id
		out := screen(m)
		if l := lineOf(t, out, id); !strings.Contains(l, want) || strings.Contains(l, "http") || strings.Contains(l, want+":") {
			t.Errorf("%s: row %q, want the title %q", id, l, want)
		}
		if got := strip(m, 100); len(got) < 2 || got[1] != " "+want {
			t.Errorf("%s: strip %q, want the title %q", id, got, want)
		}
		menu, _ := tap(t, m, id)
		if got := strings.Split(screen(menu), "\n")[2]; got != " "+id+"  "+want {
			t.Errorf("%s: the menu title is %q, want %q", id, got, id+"  "+want)
		}
	}
}

// A Follow-up row below the screen does not widen the status column. Its
// Tracker state is a long Linear state name, and Follow-up is the last group,
// below 40 Up next rows (PROD-BOARD-023).
func TestARowOffScreenDoesNotWidenTheStatusColumn(t *testing.T) {
	waiting := lissue("PD-714", "Ship the QA build", "Waiting for Code Review")
	waiting.State.Type = "started"
	mine := []linear.Issue{waiting}
	for i := 1; i <= 40; i++ {
		mine = append(mine, mineIssue(fmt.Sprintf("PD-%d", i), "unstarted", 2))
	}
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: []scheduler.TaskView{shipped("PD-714")}})
	m.lay = newSections(config.Board{Order: []string{"Needs you", "Backlog", "Team", "Up next", "Working", "Waiting", "Done", "Follow-up"}})
	m = feed(m, mineIssuesMsg{ws: acme, live: true, issues: mine})
	m.sel = "PD-1"
	out := viewAt(m, 100)
	if strings.Contains(out, "PD-714") {
		t.Fatalf("PD-714 must be below the screen:\n%s", out)
	}
	// The priority column starts 2 cells after the status column ends.
	if l := lineOf(t, out, "PD-1 "); cellOf(l, "▂▄▆")-cellOf(l, "up next") != len("up next")+2 {
		t.Errorf("the status column must fit up next, the widest status on screen: %q", l)
	}
	m.sel = "PD-714"
	out = viewAt(m, 100)
	if l := lineOf(t, out, "PD-714"); !strings.Contains(l, "code review") {
		t.Fatalf("the PD-714 row must show its short Tracker state: %q", l)
	}
	if l := lineOf(t, out, "PD-40 "); cellOf(l, "▂▄▆")-cellOf(l, "up next") != len("code review")+2 {
		t.Errorf("with PD-714 on screen the status column must be 11 cells: %q\n%s", l, out)
	}
}

// issueBoard is the Board of the example in Issue 157 under teamRepos.
// PD-688 is the one row with a skill. PD-704 and PD-248 are Linear rows of
// team PD, and snowcap#101 is a GitHub row with no priority.
func issueBoard(teamRepos func(string) []string) Model {
	draft := tv("PD-688", lifecycle.CIRunning, "data",
		"DE - Collapse sale transactions within 30 days into one headline sale in the property record stream", "draft", 9*24*time.Hour)
	draft.Flag, draft.Group, draft.Skill, draft.PRNumber = "draft", "Needs you", "pstack:poteto-mode", 5136
	upNext := mineIssue("PD-704", "unstarted", 2)
	upNext.Title, upNext.Team = "Auto calculate cap rate if broker marks the listing as NNN", linear.Team{ID: "t2", Key: "PD"}
	team := teamIssue("PD-248", "backlog", 3)
	team.Title, team.Unblocked = "Pipeline: Lambda Container Execution", true
	snowcap := github.OwnIssue{Issue: github.Issue{Repo: "datacoves/snowcap", Number: 101,
		Title: "Docs generator: make docs drops pages and links", State: "OPEN"}}
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(1, 5), Tasks: []scheduler.TaskView{draft}})
	m.opts.Teams, m.opts.TeamRepos = []string{"PD"}, teamRepos
	return feed(m, mineIssuesMsg{ws: acme, live: true, issues: []linear.Issue{upNext}},
		mineIssuesMsg{ws: acme, live: true, team: true, issues: []linear.Issue{team}},
		mineGitHubMsg{issues: []github.OwnIssue{snowcap}})
}

// At 109 columns the status column fits unblocked, the skill of the one row
// that has one shows only in the strip, and the title gets the rest
// (PROD-BOARD-023, PROD-BOARD-007).
func TestTheColumnsFitTheirWordsAndTheTitleGetsTheRest(t *testing.T) {
	m := issueBoard(nil)
	m.sel = "PD-688"
	out := viewAt(m, 109)
	for _, id := range []string{"PD-688", "PD-704", "snowcap#101", "PD-248"} {
		l := lineOf(t, out, id)
		if lipgloss.Width(l) > 109 {
			t.Errorf("the %s row is %d cells wide at 109 columns: %q", id, lipgloss.Width(l), l)
		}
		if strings.Contains(l, "poteto-mode") {
			t.Errorf("the skill fills 1 of 4 rows, so its column must not show: %q", l)
		}
	}
	l := lineOf(t, out, "PD-688")
	status, age := cellOf(l, "draft"), cellOf(l, "9d")
	if status < 0 || age-status != len("unblocked")+2 {
		t.Errorf("the status column must be 9 cells, as wide as unblocked: %q\n%s", l, out)
	}
	if title := status - cellOf(l, "DE - Collapse") - 2; title < 60 {
		t.Errorf("the title gets %d cells at 109 columns, want at least 60: %q", title, l)
	}
	if !strings.Contains(l, "data") {
		t.Errorf("the Repo column shows on half the rows, so it must show: %q", l)
	}
	if f := footerAt(m, 109); !strings.Contains(f, "\n PD-688 · CI running · data · poteto-mode · #5136 · draft\n") {
		t.Errorf("the strip must name the skill after the Repo:\n%s", f)
	}
}

// A Linear row names the Repo of its team when the team maps to exactly one
// Repo, and none when it maps to two (PROD-ISSUE-001).
func TestALinearRowNamesTheOneRepoOfItsTeam(t *testing.T) {
	for _, c := range []struct {
		name  string
		repos []string
		want  bool
	}{
		{"one Repo", []string{"crexi/data"}, true},
		{"two Repos", []string{"crexi/data", "crexi/web"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := viewAt(issueBoard(func(team string) []string {
				if team == "PD" {
					return c.repos
				}
				return nil
			}), 109)
			for _, id := range []string{"PD-704", "PD-248"} {
				if l := lineOf(t, out, id); strings.HasSuffix(strings.TrimRight(l, " "), "  data") != c.want {
					t.Errorf("the %s row names data %v, want %v: %q", id, !c.want, c.want, l)
				}
			}
		})
	}
}

// GitHub rows have no priority, so the priority column takes no cells and the
// Repo follows the status word (PROD-BOARD-023).
func TestAColumnThatNoRowFillsTakesNoCells(t *testing.T) {
	own := func(n int) github.OwnIssue {
		return github.OwnIssue{Issue: github.Issue{Repo: "datacoves/snowcap", Number: n, Title: fmt.Sprintf("Docs page %d", n), State: "OPEN"}}
	}
	m := feed(newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5)}), mineGitHubMsg{issues: []github.OwnIssue{own(101), own(102)}})
	out := viewAt(m, 100)
	for _, id := range []string{"snowcap#101", "snowcap#102"} {
		if l := lineOf(t, out, id); !strings.HasSuffix(strings.TrimRight(l, " "), "up next  snowcap") {
			t.Errorf("the %s row must show its Repo 2 cells after its status: %q", id, l)
		}
	}
}

// routeEnv is a work view of acme whose My Issues are issues, with team PD on
// the Repos of pd and the Project picks and Linear Repos of *routes, which the
// hook reads at each call.
func routeEnv(t *testing.T, pd []string, routes *RepoRoutes, issues ...linear.Issue) *workEnv {
	t.Helper()
	e := newWorkEnv(t, acme)
	e.m.opts.TeamRepos = func(team string) []string {
		if team == "PD" {
			return pd
		}
		return nil
	}
	e.m.opts.RepoRoutes = func() (RepoRoutes, error) { return *routes, nil }
	e.api.issues = issues
	e.m = drain(e.m, e.m.loadMine())
	return e
}

// pdIssue is a PD Issue in Up next, in the Billing Project p1.
func pdIssue(id string) linear.Issue {
	is := mineIssue(id, "unstarted", 2)
	is.Team = linear.Team{ID: "t2", Key: "PD"}
	return is
}

// rowRepo is the Repo that the row of id names on screen, or "".
func rowRepo(t *testing.T, m Model, id string) string {
	t.Helper()
	fields := strings.Fields(lineOf(t, screen(m), id+" "))
	for _, repo := range []string{"backend", "data", "web"} {
		if fields[len(fields)-1] == repo {
			return repo
		}
	}
	return ""
}

// A Linear row whose team is on two Repos, or on none, names the Repo that a
// start takes from its Repo line, its repo label, or its Project
// (PROD-ISSUE-001).
func TestALinearRowNamesTheRepoThatAStartTakes(t *testing.T) {
	two := []string{"crexi/backend", "crexi/data"}
	linearRepos := []string{"crexi/backend", "crexi/data", "crexi/web"}
	for _, c := range []struct {
		name    string
		pd      []string
		project string
		issue   func(linear.Issue) linear.Issue
		want    string
	}{
		{"a Repo line", two, "", func(is linear.Issue) linear.Issue { is.Description = "Fix it.\n\nRepo: crexi/data"; return is }, "data"},
		{"a repo label", two, "", func(is linear.Issue) linear.Issue { is.Labels = []string{"repo:data"}; return is }, "data"},
		{"the Project's Repo", two, "crexi/data", func(is linear.Issue) linear.Issue { return is }, "data"},
		{"a Repo line beats the Project", two, "crexi/backend", func(is linear.Issue) linear.Issue { is.Description = "Repo: crexi/data"; return is }, "data"},
		{"a Project's Repo that the team is not on", two, "crexi/web", func(is linear.Issue) linear.Issue { return is }, ""},
		{"nothing", two, "", func(is linear.Issue) linear.Issue { return is }, ""},
		{"a team on no Repo and a Repo line", nil, "", func(is linear.Issue) linear.Issue { is.Description = "Repo: crexi/web"; return is }, "web"},
		{"a team on no Repo and the Project's Repo", nil, "crexi/data", func(is linear.Issue) linear.Issue { return is }, "data"},
	} {
		t.Run(c.name, func(t *testing.T) {
			routes := RepoRoutes{Projects: map[string]string{}, Linear: linearRepos}
			if c.project != "" {
				routes.Projects["p1"] = c.project
			}
			e := routeEnv(t, c.pd, &routes, c.issue(pdIssue("PD-1")))
			if got := rowRepo(t, e.m, "PD-1"); got != c.want {
				t.Fatalf("PD-1 names %q, want %q:\n%s", got, c.want, screen(e.m))
			}
		})
	}
}

// A new pick reaches the Board at the next minute tick, with no new Model
// (PROD-BOARD-043).
func TestANewProjectPickMovesTheRowAtTheTick(t *testing.T) {
	routes := RepoRoutes{Projects: map[string]string{}}
	e := routeEnv(t, []string{"crexi/backend", "crexi/data"}, &routes, pdIssue("PD-1"))
	if got := rowRepo(t, e.m, "PD-1"); got != "" {
		t.Fatalf("PD-1 names %q before the pick, want none", got)
	}
	routes = RepoRoutes{Projects: map[string]string{"p1": "crexi/data"}}
	_, cmd := e.m.Update(mineTick{})
	e.m = drain(e.m, cmd().(tea.BatchMsg)[0])
	if got := rowRepo(t, e.m, "PD-1"); got != "data" {
		t.Fatalf("PD-1 names %q after the tick, want data:\n%s", got, screen(e.m))
	}
}

// A failed read of the Project picks names itself in the status line and keeps
// the last picks. The next good read clears the line.
func TestAFailedReadOfTheProjectPicksKeepsTheLastPicks(t *testing.T) {
	routes := RepoRoutes{Projects: map[string]string{"p1": "crexi/data"}}
	e := routeEnv(t, []string{"crexi/backend", "crexi/data"}, &routes, pdIssue("PD-1"))
	e.m.opts.RepoRoutes = func() (RepoRoutes, error) { return RepoRoutes{}, errors.New("repos.json: bad JSON") }
	e.m = drain(e.m, e.m.loadRoutes())
	if e.m.status != "Project Repos: repos.json: bad JSON" || !e.m.statusE || rowRepo(t, e.m, "PD-1") != "data" {
		t.Fatalf("status %q error %v, PD-1 names %q, want the error and data", e.m.status, e.m.statusE, rowRepo(t, e.m, "PD-1"))
	}
	e.m.opts.RepoRoutes = func() (RepoRoutes, error) { return routes, nil }
	e.m = drain(e.m, e.m.loadRoutes())
	if e.m.status != "" {
		t.Fatalf("status %q after a good read, want none", e.m.status)
	}
}

// A pick in the Repo picker moves the other rows of its Project at once, also
// when the start fails (PROD-BOARD-043).
func TestARepoPickMovesTheOtherRowsOfItsProject(t *testing.T) {
	e, _ := mineEnv(t)
	e.m.opts.RepoRoutes = func() (RepoRoutes, error) {
		r := RepoRoutes{Projects: map[string]string{}}
		for id, path := range e.remem {
			r.Projects[id] = "acme/" + filepath.Base(path)
		}
		return r, nil
	}
	e.m = openAll(e.m)
	e.m.sel = "ENG-9"
	if got := rowRepo(t, e.m, "ENG-20"); got != "" {
		t.Fatalf("ENG-20 names %q before the pick, want none", got)
	}
	e.sched.errs["add"] = errors.New(noMapping + " for ENG-9: pass a repo")
	e.press("shift+enter", "enter")
	if e.m.mode != modeRepo {
		t.Fatalf("mode %d, status %q, want the Repo picker", e.m.mode, e.m.status)
	}
	e.sched.errs["add"] = errors.New("repo not set up: acme/data")
	e.press("enter")
	if e.remem["p1"] != "/Users/g/repos/acme/data" {
		t.Fatalf("remembered %v, want acme/data for Billing", e.remem)
	}
	if got := rowRepo(t, e.m, "ENG-20"); got != "data" {
		t.Fatalf("ENG-20 names %q after the pick, want data:\n%s", got, screen(e.m))
	}
}
