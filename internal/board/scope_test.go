package board

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/scheduler"
)

// scopeView holds the Task rows of scopeBoard: ENG-1 in data, ENG-2 in web,
// OPS-1 in Infra, and ENG-3 with no Repo.
func scopeView() scheduler.BoardView {
	return scheduler.BoardView{Thresholds: builds(3, 5), Tasks: []scheduler.TaskView{
		tv("ENG-1", lifecycle.Working, "data", "Draft the invoice", "", time.Hour),
		tv("ENG-2", lifecycle.InReview, "web", "Draft the map", "", time.Hour),
		tv("OPS-1", lifecycle.Working, "Infra", "Rotate the keys", "", time.Hour),
		tv("ENG-3", lifecycle.Working, "", "Plan the quarter", "", time.Hour),
	}}
}

// scopeBoard is a Board in the Task view, 120 columns wide and 40 high, with
// the Task rows of scopeView. Up next holds the GitHub Issues data#7 and
// api#3, and the Linear Issue ENG-9 with no Repo.
func scopeBoard(t *testing.T) Model {
	t.Helper()
	m := newModel(&fakeClient{}, scopeView())
	m.width, m.height = 120, 40
	m.layout()
	gh := func(repo string, n int, title string) github.OwnIssue {
		return github.OwnIssue{Issue: github.Issue{Repo: repo, Number: n, Title: title, State: "OPEN"}}
	}
	return feed(m,
		mineGitHubMsg{issues: []github.OwnIssue{gh("acme/data", 7, "Index the events"), gh("acme/api", 3, "Rate limit the API")}},
		mineIssuesMsg{ws: acme, live: true, issues: []linear.Issue{mineIssue("ENG-9", "unstarted", 2)}})
}

// screenRows lists the IDs of the Task rows and Issue rows on screen, in
// name order.
func screenRows(m Model) []string {
	var ids []string
	for _, l := range m.rowLines(m.width, m.bodyHeight()) {
		_, heading := headingName(l.id)
		_, more := moreName(l.id)
		if l.id != "" && !heading && !more {
			ids = append(ids, l.id)
		}
	}
	slices.Sort(ids)
	return ids
}

// wantRows fails unless the rows on screen are want, in any order.
func wantRows(t *testing.T, m Model, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := screenRows(m); !slices.Equal(got, want) {
		t.Fatalf("rows %v, want %v:\n%s", got, want, screen(m))
	}
}

// headerScope is the scope that the header names, or "" when it names none.
func headerScope(m Model) string {
	_, rest, ok := strings.Cut(ansi.Strip(m.header()), "scope: ")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "  ")
	return name
}

// The right arrow steps the scope of the Task view from all through each
// Repo with a row, in name order in any case, and back to all. The left
// arrow steps back. Only the Task rows and Issue rows of the scope show, and
// a row with no Repo shows only under all (PROD-BOARD-034).
func TestTheArrowsStepTheTaskViewThroughEachRepo(t *testing.T) {
	m := scopeBoard(t)
	m.sel = "acme/data#7"
	all := []string{"ENG-1", "ENG-2", "OPS-1", "ENG-3", "acme/data#7", "acme/api#3", "ENG-9"}
	wantRows(t, m, all...)
	steps := []struct {
		key, scope string
		rows       []string
	}{
		{"right", "api", []string{"acme/api#3"}},
		{"right", "data", []string{"ENG-1", "acme/data#7"}},
		{"right", "Infra", []string{"OPS-1"}},
		{"right", "web", []string{"ENG-2"}},
		{"right", "", all},
		{"left", "web", []string{"ENG-2"}},
		{"left", "Infra", []string{"OPS-1"}},
	}
	for _, s := range steps {
		m, _ = press(m, s.key)
		if got := headerScope(m); got != s.scope {
			t.Fatalf("%s: scope %q, want %q", s.key, got, s.scope)
		}
		wantRows(t, m, s.rows...)
	}
}

// In the Project view the arrows step through each Project with a row, in
// name order in any case. No Project is no stop, and only the section of the
// scope shows (PROD-BOARD-034).
func TestTheArrowsStepTheProjectViewThroughEachProject(t *testing.T) {
	m := projectBoard(t)
	all := headings(m)
	for _, want := range []string{"audit · 0/1 merged", "Billing · 1/5 merged", "Cache · 0/1 merged", "Payments · 0/2 merged", "Search"} {
		m, _ = press(m, "right")
		if got := headings(m); !slices.Equal(got, []string{want}) {
			t.Fatalf("headings %q, want %q alone:\n%s", got, want, screen(m))
		}
	}
	m, _ = press(m, "right")
	if got := headings(m); !slices.Equal(got, all) || headerScope(m) != "" {
		t.Fatalf("headings %q, scope %q after the last Project, want all of %q", got, headerScope(m), all)
	}
	m, _ = press(m, "left", "left", "left", "left")
	if got := headerScope(m); got != "Billing" {
		t.Fatalf("scope %q, want Billing", got)
	}
	wantRows(t, m, "ENG-2", "LEAD-1", "ENG-1", "QA-ENG-3", "ENG-5", "ENG-4", "ENG-3")
}

// The header names the scope after the view while the scope is set, and it
// names none under all (PROD-BOARD-034).
func TestTheHeaderNamesTheScopeOnlyWhileItIsSet(t *testing.T) {
	m := scopeBoard(t)
	if h := ansi.Strip(m.header()); strings.Contains(h, "scope") {
		t.Fatalf("the header names a scope under all: %q", h)
	}
	m, _ = press(m, "right", "right")
	if h := ansi.Strip(m.header()); !strings.HasPrefix(h, " lineup   Task view   scope: data  ") {
		t.Fatalf("header %q, want the view and then scope: data", h)
	}
	m, _ = press(m, "left", "left")
	if h := ansi.Strip(m.header()); strings.Contains(h, "scope") {
		t.Fatalf("the header names a scope after the step back to all: %q", h)
	}
}

// Each heading counts only the rows of the scope, and a group with no row in
// the scope has no heading (PROD-BOARD-003, PROD-BOARD-034).
func TestAHeadingCountsOnlyTheRowsOfTheScope(t *testing.T) {
	m := scopeBoard(t)
	out := screen(m)
	if headingCount(out, "Up next") != 3 || headingCount(out, "Working") != 3 || headingCount(out, "Waiting") != 1 {
		t.Fatalf("under all, want Up next 3, Working 3, and Waiting 1:\n%s", out)
	}
	m, _ = press(m, "right", "right")
	out = screen(m)
	if headingCount(out, "Up next") != 1 || headingCount(out, "Working") != 1 || hasHeading(out, "Waiting") {
		t.Fatalf("in data, want Up next 1, Working 1, and no Waiting:\n%s", out)
	}
}

// The filter narrows the rows inside the scope. The arrows step through the
// scopes of the matches, and esc clears the filter and keeps the scope
// (PROD-BOARD-015, PROD-BOARD-034).
func TestTheFilterNarrowsTheRowsInsideTheScope(t *testing.T) {
	m := scopeBoard(t)
	m, _ = press(m, "right", "right", "/")
	for _, r := range "draft" {
		m, _ = press(m, string(r))
	}
	m, _ = press(m, "enter")
	wantRows(t, m, "ENG-1")
	m, _ = press(m, "right")
	if got := headerScope(m); got != "web" {
		t.Fatalf("scope %q under the filter, want web, the next scope with a match", got)
	}
	wantRows(t, m, "ENG-2")
	m, _ = press(m, "esc")
	if got := headerScope(m); got != "web" || m.query() != "" {
		t.Fatalf("esc left scope %q and filter %q, want web and no filter", got, m.query())
	}
	wantRows(t, m, "ENG-2")
}

// Each view keeps its own scope across v and a new view of the Scheduler
// (PROD-BOARD-028, PROD-BOARD-034).
func TestEachViewKeepsItsOwnScope(t *testing.T) {
	m := projectBoard(t)
	m, _ = press(m, "right", "right", "v")
	if got := headerScope(m); got != "" {
		t.Fatalf("the Task view took scope %q from the Project view", got)
	}
	m, _ = press(m, "right", "right")
	if got := headerScope(m); got != "data" {
		t.Fatalf("Task view scope %q, want data", got)
	}
	m, _ = press(m, "v")
	m = feed(m, boardMsg(m.board))
	if got := headerScope(m); got != "Billing" || !slices.Equal(headings(m), []string{"Billing · 1/5 merged"}) {
		t.Fatalf("Project view scope %q, headings %q, want Billing alone", got, headings(m))
	}
	m, _ = press(m, "v")
	if got := headerScope(m); got != "data" {
		t.Fatalf("Task view scope %q after v, want data", got)
	}
	if out := screen(m); strings.Contains(out, "WEB-1") || !strings.Contains(out, "ENG-1") {
		t.Fatalf("the data scope does not show just the data rows:\n%s", out)
	}
}

// A scope whose rows are gone stays set and shows no row, and the next step
// starts from all (PROD-BOARD-034).
func TestAScopeWithNoRowStaysUntilTheUserStepsIt(t *testing.T) {
	m := scopeBoard(t)
	m, _ = press(m, "left")
	v := scopeView()
	v.Tasks = slices.DeleteFunc(v.Tasks, func(t scheduler.TaskView) bool { return t.ID == "ENG-2" })
	m = feed(m, boardMsg(v))
	if got := headerScope(m); got != "web" {
		t.Fatalf("scope %q after its last row left, want web", got)
	}
	wantRows(t, m)
	m, _ = press(m, "right")
	if got := headerScope(m); got != "api" {
		t.Fatalf("scope %q, want api, the first scope after all", got)
	}
}

// In the detail pane the arrows leave the scope as it is (PROD-BOARD-012).
func TestTheArrowsLeaveTheScopeInTheDetailPane(t *testing.T) {
	m := scopeBoard(t)
	m.sel = "ENG-1"
	m, _ = press(m, "f", "right", "left", "left", "f")
	if got := headerScope(m); got != "" || m.detail {
		t.Fatalf("scope %q, detail %v, want all and the rows back", got, m.detail)
	}
}

// The footer and the help name the arrows (PROD-BOARD-013).
func TestTheFooterAndTheHelpNameTheArrows(t *testing.T) {
	m := scopeBoard(t)
	if f := footerAt(m, 200); !strings.Contains(f, "v Project view   ←/→ scope   z agent") {
		t.Fatalf("footer %q, want the arrows after v", f)
	}
	m, _ = press(m, "?")
	if out := screen(m); !strings.Contains(out, "   ← →      step the scope: all, then each Repo") {
		t.Fatalf("help lacks the arrows:\n%s", out)
	}
}
