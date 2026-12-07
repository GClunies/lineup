package board

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/localissues"
	"github.com/gclunies/lineup/internal/scheduler"
)

var epoch = time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)

type fakeClient struct {
	mu    sync.Mutex
	calls []scheduler.Request
	// errs is the error of the next call of an op, by the op, or by the op
	// and the Issue, as in "add ENG-9".
	errs    map[string]error
	capture string
	review  scheduler.ReviewResult // the answer to each review op
	open    scheduler.OpenResult   // the answer to each open op
}

func (f *fakeClient) Do(req scheduler.Request, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, req)
	for _, k := range []string{req.Op + " " + req.Issue, req.Op} {
		if err := f.errs[k]; err != nil {
			delete(f.errs, k)
			return err
		}
	}
	switch req.Op {
	case "capture":
		*(out.(*string)) = f.capture
	case "show":
		*(out.(*scheduler.TaskDetail)) = scheduler.TaskDetail{TaskView: scheduler.TaskView{ID: req.Task, Stage: "Working"}, Branch: "b"}
	case "review":
		*(out.(*scheduler.ReviewResult)) = f.review
	case "open":
		*(out.(*scheduler.OpenResult)) = f.open
	}
	return nil
}
func (f *fakeClient) Watch(func(scheduler.BoardView) bool) error { return nil }

func (f *fakeClient) ops() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var s []string
	for _, c := range f.calls {
		s = append(s, c.Op)
	}
	return s
}

var groupOf = map[lifecycle.Stage]string{
	lifecycle.Working: "Working", lifecycle.CIRunning: "Waiting", lifecycle.CIDebug: "Working",
	lifecycle.InReview: "Waiting", lifecycle.Responding: "Working", lifecycle.ReadyToLand: "Needs you",
	lifecycle.Done: "Done", lifecycle.Reviewing: "Working", lifecycle.ReviewReady: "Needs you",
	lifecycle.QAWaiting: "Waiting", lifecycle.Verifying: "Working", lifecycle.QAFailed: "Needs you",
	lifecycle.Shaping: "Working", lifecycle.SplitReady: "Needs you",
	lifecycle.Running: "Waiting", lifecycle.ProjectDone: "Needs you",
}

func tv(id string, st lifecycle.Stage, repo, title, note string, age time.Duration) scheduler.TaskView {
	return scheduler.TaskView{ID: id, Title: title, Repo: repo, Stage: st.String(), StageKey: st.Key(),
		Group: groupOf[st], Note: note, Since: epoch.Add(-age), Live: true}
}

// builds is the threshold counts of a Board with n build Tasks started and a
// build threshold of max, and no other threshold.
func builds(n, max int) []scheduler.ThresholdView {
	return []scheduler.ThresholdView{{Kind: lifecycle.ThresholdProjects}, {Kind: lifecycle.ThresholdBuild, Count: n, Threshold: max},
		{Kind: lifecycle.ThresholdReview}, {Kind: lifecycle.ThresholdQA}}
}

func fixture() scheduler.BoardView {
	flagged := tv("ENG-588", lifecycle.Working, "data", "Backfill events", "permission: Bash(make deploy)", 3*time.Minute)
	flagged.Flag, flagged.Group = "permission", "Needs you"
	question := tv("ENG-590", lifecycle.Working, "data", "Add billing model", "question", 12*time.Minute)
	question.Flag, question.Group = "question", "Needs you"
	done := tv("ENG-560", lifecycle.Done, "data", "Rename config options", "#4601 merged", 2*time.Hour)
	done.Outcome = "merged"
	return scheduler.BoardView{Thresholds: builds(4, 5), Tasks: []scheduler.TaskView{
		tv("ENG-601", lifecycle.Working, "data", "Drop legacy views", "", 0),
		done,
		tv("ENG-571", lifecycle.InReview, "data", "Rate limit login", "#4636 ● commented · 1 open thread", 26*time.Hour),
		tv("WEB-12", lifecycle.Responding, "web", "Fix map tooltip", "#4650 ○ no review yet · answering review", 5*time.Minute),
		flagged,
		question,
		tv("ENG-592", lifecycle.CIDebug, "data", "Fix flaky test", "#4655 ○ no review yet · fixing CI", time.Minute),
	}}
}

const (
	urlLogs = "https://github.com/umbrella/data/pull/4945"
	urlBase = "https://github.com/umbrella/data/pull/4955"
)

// rtv is a review Task.
func rtv(id string, st lifecycle.Stage, title, url string, age time.Duration) scheduler.TaskView {
	t := tv(id, st, "data", title, "", age)
	t.Kind, t.PRURL, t.ReviewHead = lifecycle.KindReview, url, "h1"
	return t
}

func newModel(c Client, v scheduler.BoardView) Model {
	m := New(v, Options{Client: c, Now: func() time.Time { return epoch }})
	m.online = true
	m.width, m.height = 100, 30
	m.layout()
	return m
}

func press(m Model, keys ...string) (Model, tea.Cmd) {
	var cmd tea.Cmd
	for _, k := range keys {
		var t tea.Model
		msg := tea.KeyPressMsg{Text: k}
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "shift+tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "left":
			msg = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "shift+enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift}
		case "ctrl+q":
			msg = tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl}
		case "ctrl+c":
			msg = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
		}
		t, cmd = m.Update(msg)
		m = t.(Model)
	}
	return m, cmd
}

// run executes a Cmd and feeds its message back, as the tea runtime does.
func run(m Model, cmd tea.Cmd) Model {
	if cmd == nil {
		return m
	}
	msg := cmd()
	if _, ok := msg.(tea.BatchMsg); ok {
		return m
	}
	t, _ := m.Update(msg)
	return t.(Model)
}

func TestGroupOrderAndSelection(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	var ids []string
	for _, x := range m.tasks {
		ids = append(ids, x.ID)
	}
	if !slices.Equal(ids[:2], []string{"ENG-588", "ENG-590"}) || ids[2] != "ENG-601" || ids[3] != "WEB-12" || ids[5] != "ENG-571" || ids[6] != "ENG-560" {
		t.Fatalf("order = %v", ids)
	}
	if m.sel != "ENG-588" {
		t.Fatalf("initial selection = %s", m.sel)
	}
	m, _ = press(m, "j", "j")
	if m.sel != headingKey("Working") {
		t.Fatalf("after jj = %s, want the Working heading", m.sel)
	}
	m, _ = press(m, "j")
	if m.sel != "ENG-601" {
		t.Fatalf("after jjj = %s", m.sel)
	}
	m, _ = press(m, "k", "k")
	if m.sel != "ENG-590" {
		t.Fatalf("after kk = %s", m.sel)
	}
	m, _ = press(m, "k", "k", "k")
	if m.sel != "ENG-588" {
		t.Fatalf("k clamps at the top, got %s", m.sel)
	}
}

func TestSelectionSurvivesUpdate(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	m, _ = press(m, "j")
	v := fixture()
	v.Tasks = append(v.Tasks, tv("ENG-100", lifecycle.Working, "data", "New", "", 0))
	t2, _ := m.Update(boardMsg(v))
	if got := t2.(Model).sel; got != "ENG-590" {
		t.Fatalf("selection moved to %s", got)
	}
}

func TestKeyGating(t *testing.T) {
	cases := []struct {
		sel, key, op string
	}{
		{"ENG-590", "a", ""},
		{"WEB-12", "s", ""},
		{"WEB-12", "m", ""},
		{"ENG-590", "m", ""},
		{"ENG-590", "enter", "open"},
	}
	for _, c := range cases {
		f := &fakeClient{}
		m := newModel(f, fixture())
		m.sel = c.sel
		_, cmd := press(m, c.key)
		if c.op == "" {
			if cmd != nil {
				t.Errorf("%s on %s: want no call", c.key, c.sel)
			}
			continue
		}
		if cmd == nil {
			t.Errorf("%s on %s: want %s", c.key, c.sel, c.op)
			continue
		}
		cmd()
		if got := f.ops(); len(got) != 1 || got[0] != c.op {
			t.Errorf("%s on %s: ops = %v, want %s", c.key, c.sel, got, c.op)
		}
	}
}

func TestMergeOnReadyToLand(t *testing.T) {
	v := fixture()
	v.Tasks = append(v.Tasks, tv("ENG-700", lifecycle.ReadyToLand, "data", "Ship", "#1", time.Minute))
	f := &fakeClient{}
	m := newModel(f, v)
	m.sel = "ENG-700"
	_, cmd := press(m, "m")
	cmd()
	if got := f.ops(); !slices.Equal(got, []string{"merge"}) {
		t.Fatalf("ops = %v", got)
	}
}

func TestCloseNeedsConfirm(t *testing.T) {
	f := &fakeClient{}
	m := newModel(f, fixture())
	m, cmd := press(m, "x")
	if cmd != nil || m.mode != modeConfirm {
		t.Fatal("x should only ask")
	}
	m, cmd = press(m, "n")
	if cmd != nil || len(f.calls) != 0 {
		t.Fatal("n must not close")
	}
	m, _ = press(m, "x")
	_, cmd = press(m, "y")
	cmd()
	if got := f.ops(); !slices.Equal(got, []string{"close"}) {
		t.Fatalf("ops = %v", got)
	}
}

func TestXArchivesADoneTask(t *testing.T) {
	f := &fakeClient{}
	m := newModel(f, fixture())
	m.sel = "ENG-560"
	if !strings.Contains(ansi.Strip(m.footer()), "archive") {
		t.Fatalf("footer = %q, want the archive hint", m.footer())
	}
	m, _ = press(m, "x")
	if !strings.Contains(ansi.Strip(m.footer()), "archive ENG-560? (y/n)") {
		t.Fatalf("footer = %q", m.footer())
	}
	_, cmd := press(m, "y")
	cmd()
	if f.calls[0].Op != "archive" || f.calls[0].Task != "ENG-560" {
		t.Fatalf("calls = %+v", f.calls)
	}
}

func TestXClosesTheTabOfADoneTask(t *testing.T) {
	f := &fakeClient{}
	v := fixture()
	for i := range v.Tasks {
		if v.Tasks[i].ID == "ENG-560" {
			v.Tasks[i].Tab = true
		}
	}
	m := newModel(f, v)
	m.sel = "ENG-560"
	if !strings.Contains(ansi.Strip(m.footer()), "x close") {
		t.Fatalf("footer = %q, want the close hint", m.footer())
	}
	m, _ = press(m, "x")
	if !strings.Contains(ansi.Strip(m.footer()), "close ENG-560's tab and worktree? (y/n)") {
		t.Fatalf("footer = %q", m.footer())
	}
	_, cmd := press(m, "y")
	cmd()
	if len(f.calls) != 1 || f.calls[0].Op != "close" || f.calls[0].Task != "ENG-560" {
		t.Fatalf("calls = %+v, want one close", f.calls)
	}
}

func TestNOnTheCloseOfADoneTaskKeepsTheTab(t *testing.T) {
	f := &fakeClient{}
	v := fixture()
	for i := range v.Tasks {
		v.Tasks[i].Tab = v.Tasks[i].ID == "ENG-560"
	}
	m := newModel(f, v)
	m.sel = "ENG-560"
	m, _ = press(m, "x")
	m, cmd := press(m, "n")
	if cmd != nil || len(f.calls) != 0 || !strings.Contains(ansi.Strip(m.footer()), "close cancelled") {
		t.Fatalf("n sent %+v, footer %q, want nothing sent", f.calls, m.footer())
	}
}

// A count past its threshold is pink, and a count at its threshold is not
// (PROD-BOARD-009).
func TestACountPastItsThresholdIsPinkAndOffline(t *testing.T) {
	v := fixture()
	v.Thresholds = builds(6, 5)
	m := newModel(&fakeClient{}, v)
	m.width = 160
	if h := m.header(); !strings.Contains(h, bad.Render("build 6/5")) {
		t.Errorf("header %q lacks build 6/5 in pink", h)
	}
	m.board.Thresholds = builds(5, 5)
	if h := m.header(); !strings.Contains(ansi.Strip(h), "build 5/5") || strings.Contains(h, bad.Render("build 5/5")) {
		t.Errorf("header %q, want build 5/5 not in pink", h)
	}
	m.online = false
	if !strings.Contains(m.header(), "scheduler offline") {
		t.Error("offline header")
	}
}

func TestTheHeaderShowsThatReviewsArePaused(t *testing.T) {
	for _, paused := range []bool{false, true} {
		v := fixture()
		v.ReviewsPaused = paused
		m := newModel(&fakeClient{}, v)
		m.width = 200
		if got := strings.HasPrefix(ansi.Strip(m.header()), " lineup   Task view   reviews paused  "); got != paused {
			t.Errorf("paused %v: the header %q shows reviews paused: %v", paused, ansi.Strip(m.header()), got)
		}
	}
}

// The work view lists and counts only build Tasks. A build Task in Ready to
// land toasts its PR, and a review Task in Review ready gives no alert and no
// count.
func TestTheWorkViewHoldsOnlyBuildTasks(t *testing.T) {
	var toasts []string
	log := &statusLog{}
	v := fixture()
	v.Tasks = append(v.Tasks, rtv("R-3", lifecycle.Reviewing, "data#7 Fix the tooltip", urlBase, time.Hour))
	m := New(v, Options{Client: &fakeClient{}, Notify: func(s string) { toasts = append(toasts, s) }, Status: log.record})
	m.width, m.height = 160, 30
	if out := m.View().Content; strings.Contains(out, "R-3") || headingCount(ansi.Strip(out), "Working") != 3 {
		t.Fatalf("the work board shows the review Task:\n%s", out)
	}
	m, _ = press(m, "j", "j", "j", "j", "j", "j", "j")
	if m.sel == "R-3" {
		t.Fatal("j reached the review Task")
	}

	v.Tasks[len(v.Tasks)-1] = rtv("R-3", lifecycle.ReviewReady, "data#7 Fix the tooltip", urlBase, 0)
	v.Tasks[2] = tv("ENG-571", lifecycle.ReadyToLand, "data", "Rate limit login", "#4636 ✓ approved · ready to land", 0)
	show(m, v)
	if want := []string{"ENG-571 #4636 ✓ approved · ready to land | Rate limit login"}; !slices.Equal(toasts, want) {
		t.Fatalf("toasts %q, want %q", toasts, want)
	}
	if got, want := log.take(), []int{3}; !slices.Equal(got, want) {
		t.Fatalf("the Board reported %v, want %v: ENG-571 joins the 2 build Tasks that need the user, and R-3 does not count", got, want)
	}
}

func TestAgeAndRows(t *testing.T) {
	m := openAll(newModel(&fakeClient{}, fixture()))
	out := ansi.Strip(m.View().Content)
	for _, w := range []string{"Needs you 2", "Working 3", "Waiting 1", "Done 1", "12m", "1d", "today", "done"} {
		if !strings.Contains(out, w) {
			t.Errorf("view lacks %q", w)
		}
	}
}

func TestTheHeaderNamesTheViewAndADigitDoesNothing(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	if h := ansi.Strip(m.header()); !strings.HasPrefix(h, " lineup   Task view  ") || !strings.HasSuffix(h, "build 4/5") {
		t.Fatalf("header %q, want lineup and the view, then the live state that ends with the build count", h)
	}
	for _, k := range []string{"1", "2", "3"} {
		before := m.View().Content
		var cmd tea.Cmd
		m, cmd = press(m, k)
		if cmd != nil || m.View().Content != before {
			t.Fatalf("%s changed the screen or ran a command:\n%s", k, m.View().Content)
		}
	}
}

func TestPreviewRefreshes(t *testing.T) {
	f := &fakeClient{capture: "worker screen"}
	m := newModel(f, fixture())
	m, cmd := press(m, "p")
	m = run(m, cmd)
	if !strings.Contains(m.View().Content, "worker screen") {
		t.Fatal("preview missing")
	}
	if _, cmd := m.Update(captureTick(m.previewGen)); cmd == nil {
		t.Fatal("tick must refetch")
	}
	if _, cmd := m.Update(captureTick(m.previewGen - 1)); cmd != nil {
		t.Fatal("stale tick must stop")
	}
	m, _ = press(m, "p")
	if _, cmd := m.Update(captureTick(m.previewGen)); cmd != nil {
		t.Fatal("tick after close must stop")
	}
}

func TestEventsDetailForOtherTasks(t *testing.T) {
	f := &fakeClient{}
	m := newModel(f, fixture())
	m.sel = "WEB-12"
	m, cmd := press(m, "f")
	m = run(m, cmd)
	if got := f.ops(); !slices.Equal(got, []string{"show"}) || !strings.Contains(m.View().Content, "WEB-12") {
		t.Fatalf("ops = %v", got)
	}
	m, _ = press(m, "f")
	if m.detail {
		t.Fatal("f toggles back")
	}
}

// The detail pane cuts a line wider than the screen at its edge, and the
// keys that move sideways do nothing there.
func TestTheDetailPaneCutsALongLineAndDoesNotScrollSideways(t *testing.T) {
	m := newModel(&fakeClient{}, fixture())
	m.sel = "WEB-12"
	m, _ = press(m, "f")
	m = feed(m, detailMsg{gen: m.detailGen, text: "start " + strings.Repeat("x", 200) + " end"})
	before := ansi.Strip(m.View().Content)
	if !strings.Contains(before, "start x") || strings.Contains(before, "end") {
		t.Fatalf("the detail pane does not cut the long line:\n%s", before)
	}
	for _, k := range []string{"l", "right", "h", "left"} {
		if m, _ = press(m, k); ansi.Strip(m.View().Content) != before {
			t.Fatalf("%s moved the detail pane:\n%s", k, ansi.Strip(m.View().Content))
		}
	}
}

func TestRPollsNow(t *testing.T) {
	f := &fakeClient{}
	m, cmd := press(newModel(f, fixture()), "R")
	m = run(m, cmd)
	if got := f.ops(); !slices.Equal(got, []string{"poll"}) {
		t.Fatalf("R sent %v, want poll", got)
	}
	if l := footerAt(m, 100); !strings.Contains(l, "refresh ok") {
		t.Fatalf("status line = %q", l)
	}
}

func TestZoomHook(t *testing.T) {
	n := 0
	m := newModel(&fakeClient{}, fixture())
	m.opts.Zoom = func() { n++ }
	press(m, "z")
	if n != 1 {
		t.Fatal("zoom hook")
	}
}

func cacheFixture(n int) scheduler.BoardView {
	groups := []lifecycle.Stage{lifecycle.ReadyToLand, lifecycle.Working, lifecycle.InReview, lifecycle.Responding, lifecycle.Done}
	v := scheduler.BoardView{Thresholds: builds(20, 8)}
	for i := 0; i < n; i++ {
		v.Tasks = append(v.Tasks, tv(fmt.Sprintf("ENG-%d", 500+i), groups[i%len(groups)], "data", fmt.Sprintf("A task title number %d", i), "note text", time.Duration(i)*time.Minute))
	}
	return v
}

func writeCache(tb testing.TB, n int) string {
	p := filepath.Join(tb.TempDir(), "board.json")
	raw, _ := json.Marshal(cacheFixture(n))
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		tb.Fatal(err)
	}
	return p
}

// mineFixture is n Issue rows: Linear Issues in Up next and Backlog, half of
// them blocked by the one before, and n/2 local Issues.
func mineFixture(n int) []tea.Msg {
	var lin []linear.Issue
	var loc []localissues.Issue
	types := []string{"unstarted", "backlog", "triage"}
	for i := range n / 2 {
		is := mineIssue(fmt.Sprintf("ENG-%d", 1000+i), types[i%len(types)], i%5)
		if i%2 == 1 {
			is.Blockers = []linear.Ref{{ID: "id-" + fmt.Sprintf("ENG-%d", 999+i), Identifier: fmt.Sprintf("ENG-%d", 999+i)}}
		}
		lin = append(lin, is)
		loc = append(loc, localIssue(i+1, []localissues.Status{localissues.Todo, localissues.Backlog}[i%2]))
	}
	return []tea.Msg{mineIssuesMsg{ws: acme, issues: lin, live: true}, mineLocalMsg{issues: loc}}
}

func firstPaint(path string, mine []tea.Msg) {
	v, _ := LoadCache(path)
	m := feed(New(v, Options{Client: &fakeClient{}}), mine...)
	m.width, m.height = 120, 40
	_ = m.View()
}

func BenchmarkFirstPaint(b *testing.B) {
	path := writeCache(b, 50)
	b.ResetTimer()
	mine := mineFixture(200)
	for i := 0; i < b.N; i++ {
		firstPaint(path, mine)
	}
}

func BenchmarkKeypress(b *testing.B) {
	m := newModel(&fakeClient{}, cacheFixture(50))
	m.width, m.height = 120, 40
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t, _ := m.Update(tea.KeyPressMsg{Text: "j"})
		m = t.(Model)
		_ = m.View()
		if i%10 == 9 {
			m.sel = m.tasks[0].ID
		}
	}
}

// fastest returns the shortest of n runs of f. Machine load only adds time to
// a run, so the shortest run holds the cost of f and a real slowdown raises it.
func fastest(n int, f func()) time.Duration {
	best := time.Duration(math.MaxInt64)
	for range n {
		s := time.Now()
		f()
		best = min(best, time.Since(s))
	}
	return best
}

func TestSpeedBudget(t *testing.T) {
	path := writeCache(t, 50)
	mine := mineFixture(200)
	if got := len(feed(New(scheduler.BoardView{}, Options{Client: &fakeClient{}}), mine...).issues); got != 200 {
		t.Fatalf("the fixture makes %d Issue rows, want 200", got)
	}
	if got := fastest(21, func() { firstPaint(path, mine) }); got > 100*time.Millisecond {
		t.Errorf("first paint fastest of 21 %v, budget 100ms", got)
	} else {
		t.Logf("first paint fastest of 21 %v", got)
	}
	m := feed(newModel(&fakeClient{}, cacheFixture(50)), mine...)
	m.width, m.height = 120, 40
	key := tea.KeyPressMsg{Text: "j"}
	if got := fastest(101, func() {
		t2, _ := m.Update(key)
		m = t2.(Model)
		_ = m.View()
	}); got > 16*time.Millisecond {
		t.Errorf("keypress render fastest of 101 %v, budget 16ms", got)
	} else {
		t.Logf("keypress render fastest of 101 %v", got)
	}
}

// footerAt is every line under the rows at the width, as the user sees it.
func footerAt(m Model, width int) string {
	m.width = width
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	return strings.Join(lines[2+m.bodyHeight():], "\n")
}

// bodyOf is the screen above the footer: the header and the rows.
func bodyOf(m Model) string {
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	return strings.Join(lines[:2+m.bodyHeight()], "\n")
}

// The footer names the keys that work on the selected Task, and "? all keys"
// stays on screen at any width.
func TestFooterShowsTheKeysForTheSelection(t *testing.T) {
	v := fixture()
	v.Tasks = append(v.Tasks,
		tv("ENG-700", lifecycle.ReadyToLand, "data", "Ship", "#1", time.Minute))
	m := newModel(&fakeClient{}, v)
	cases := []struct {
		sel       string
		want, not []string
	}{
		{"ENG-700", []string{"m merge"}, []string{"s start"}},
		{"ENG-601", []string{"x close"}, []string{"s start", "m merge"}},
		{"ENG-560", []string{"f details"}, []string{"x close", "s start"}},
	}
	for _, c := range cases {
		m.sel = c.sel
		for _, w := range []int{60, 80, 160} {
			f := footerAt(m, w)
			if !strings.HasSuffix(f, "? all keys") {
				t.Errorf("%s at %d: no \"? all keys\": %q", c.sel, w, f)
			}
			for _, s := range c.not {
				if strings.Contains(f, s) {
					t.Errorf("%s at %d: %q must not show: %q", c.sel, w, s, f)
				}
			}
		}
		for _, s := range c.want {
			if f := footerAt(m, 80); !strings.Contains(f, s) {
				t.Errorf("%s at 80: %q missing: %q", c.sel, s, f)
			}
		}
	}
}

// The message of an action shows above the key hints, so both show at once.
// The next key clears the message.
func TestTheMessageShowsWithTheHintsUntilTheNextKey(t *testing.T) {
	f := &fakeClient{}
	m := exampleBoard()
	m.client, m.sel = f, "AH-64"
	m, cmd := press(m, "enter")
	m = run(m, cmd)
	if got := f.ops(); !slices.Equal(got, []string{"open"}) {
		t.Fatalf("enter sent %v, want open", got)
	}
	lines := strings.Split(footerAt(m, 95), "\n")
	if n := len(lines); n < 2 || lines[n-2] != " open AH-64 ok" || !strings.HasSuffix(lines[n-1], "? all keys") {
		t.Fatalf("the strip must show the message, then the hints:\n%s", strings.Join(lines, "\n"))
	}
	m, _ = press(m, "k")
	if f := footerAt(m, 95); strings.Contains(f, "open AH-64 ok") || !strings.HasSuffix(f, "? all keys") {
		t.Fatalf("the next key must clear the message and keep the hints:\n%s", f)
	}
}

func viewAt(m Model, w int) string {
	m.width = w
	m.layout()
	return ansi.Strip(openAll(m).View().Content)
}

func lineOf(t *testing.T, out, s string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, s) {
			return l
		}
	}
	t.Fatalf("no line holds %q:\n%s", s, out)
	return ""
}

func cellOf(line, s string) int {
	i := strings.Index(line, s)
	if i < 0 {
		return -1
	}
	return lipgloss.Width(line[:i])
}

func narrowBoard() Model {
	review := tv("ENG-801", lifecycle.InReview, "data-platform", "Rate limit the login endpoint", "#4636 ✗ changes requested · 2 open threads", 5*time.Hour)
	review.Skill = "kit:poteto-mode"
	work := tv("WEB-12", lifecycle.Responding, "web", "Fix map tooltip", "#4650 ○ no review yet · answering review", 5*time.Minute)
	work.Skill = "diagnosing-bugs"
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(2, 5), Tasks: []scheduler.TaskView{review, work}})
	return feed(m, mineIssuesMsg{ws: linear.Workspace{ID: "w1", Name: "Crexi"}, live: true,
		issues: []linear.Issue{mineIssue("ENG-900", "unstarted", 2)}})
}

func TestANarrowRowKeepsTheIDTitleAndStatusOnTheLeft(t *testing.T) {
	for _, w := range []int{60, 85} {
		out := viewAt(narrowBoard(), w)
		for _, id := range []string{"ENG-801", "WEB-12"} {
			if l := lineOf(t, out, id); lipgloss.Width(l) > w {
				t.Errorf("width %d: %s row is %d cells wide: %q", w, id, lipgloss.Width(l), l)
			}
		}
		l := lineOf(t, out, "ENG-801")
		var at []int
		for _, s := range []string{"ENG-801", "Rate limit", "in review"} {
			c := cellOf(l, s)
			if c < 0 {
				t.Fatalf("width %d: row lacks %q: %q", w, s, l)
			}
			at = append(at, c)
		}
		if !slices.IsSorted(at) {
			t.Errorf("width %d: ID, title, status must run left to right, got cells %v: %q", w, at, l)
		}
	}
}

func TestARowShowsItsStatusWordAndNoFlagMark(t *testing.T) {
	v := narrowBoard().board
	drafts := scheduler.TaskView{ID: "ENG-700", Title: "Retry loads", Stage: "Responding", StageKey: "responding", Group: "Needs you",
		Flag: "drafts", FlagDetail: "2 replies to approve", Note: "drafts: 2 replies to approve", Skill: "poteto-mode"}
	v.Tasks = append(v.Tasks, drafts)
	for _, w := range []int{60, 85, 200} {
		out := viewAt(newModel(&fakeClient{}, v), w)
		for id, word := range map[string]string{"ENG-801": "in review", "WEB-12": "responding", "ENG-700": "drafts"} {
			l := lineOf(t, out, id)
			if !strings.Contains(l, word) || strings.Contains(l, "⚑") || lipgloss.Width(l) > w {
				t.Errorf("width %d: the %s row must show %q, no flag mark, and fit: %q", w, id, word, l)
			}
		}
		if l := lineOf(t, out, "ENG-700"); strings.Contains(l, "2 replies to approve") {
			t.Errorf("width %d: the drafts row must show its status, not its note: %q", w, l)
		}
	}
}

func landingBoard() Model {
	v := narrowBoard().board
	land := tv("ENG-810", lifecycle.ReadyToLand, "data-platform", "Freeze the legacy pricing tables", "#5084 ✓ approved · ready to land", 37*time.Minute)
	land.Group, land.Skill = "Needs you", "poteto-mode"
	drafts := tv("ENG-811", lifecycle.Responding, "data-platform", "Remove the kyp_v3 dependency", "drafts: 2 replies to approve", 37*time.Minute)
	drafts.Flag, drafts.FlagDetail, drafts.Group, drafts.Skill = "drafts", "2 replies to approve", "Needs you", "poteto-mode"
	long := tv("ENG-812", lifecycle.InReview, "data-platform", "Retire the v15 search tasks", "#5200 ✓ approved · 2 checks pending · optional failed: lint, e2e", 37*time.Minute)
	long.Skill = "poteto-mode"
	v.Tasks = append(v.Tasks, land, drafts, long)
	return newModel(&fakeClient{}, v)
}

func TestTheTitleTakesTheCellsThatTheOtherColumnsLeave(t *testing.T) {
	out := viewAt(landingBoard(), 85)
	for id, title := range map[string]string{"ENG-810": "Freeze the legacy pricing tables", "ENG-811": "Remove the kyp_v3 dependency",
		"ENG-812": "Retire the v15 search tasks", "ENG-801": "Rate limit the login endpoint"} {
		if l := lineOf(t, out, id); !strings.Contains(l, title) {
			t.Errorf("at 85 columns the %s row must show its title in full: %q", id, l)
		}
	}
}

func TestEachRowShowsItsStatusAtSixtyColumns(t *testing.T) {
	out := viewAt(landingBoard(), 60)
	for id, word := range map[string]string{"ENG-810": "ready", "ENG-811": "drafts", "ENG-812": "in review"} {
		if l := lineOf(t, out, id); !strings.Contains(l, word) || lipgloss.Width(l) > 60 {
			t.Errorf("%s row must show %q and fit in 60 cells: %q", id, word, l)
		}
	}
}

func TestAWideRowAlsoShowsTheAgeTheRepoAndTheSkill(t *testing.T) {
	l := lineOf(t, viewAt(narrowBoard(), 200), "ENG-801")
	for _, s := range []string{"Rate limit the login endpoint", "in review", "5h", "data-platform", "poteto-mode"} {
		if !strings.Contains(l, s) {
			t.Errorf("row lacks %q: %q", s, l)
		}
	}
	if strings.Contains(l, "kit:") {
		t.Errorf("the row must show the skill's short name in its own column: %q", l)
	}
}

func TestNarrowingDropsTheSkillThenTheRepoThenTheAge(t *testing.T) {
	m := narrowBoard()
	var skillShown, repoNotSkill, ageNotRepo bool
	for w := 60; w <= 200; w++ {
		l := lineOf(t, viewAt(m, w), "ENG-801")
		skill, repo, age := strings.Contains(l, "poteto-mode"), strings.Contains(l, "data-platform"), strings.Contains(l, "5h")
		if skill && !repo || repo && !age {
			t.Fatalf("width %d keeps a column that drops first (skill %v, repo %v, age %v): %q", w, skill, repo, age, l)
		}
		repoNotSkill = repoNotSkill || repo && !skill
		ageNotRepo = ageNotRepo || age && !repo
		skillShown = skillShown || skill
	}
	if !skillShown || !repoNotSkill || !ageNotRepo {
		t.Errorf("each column must show at some width: skill %v, repo without skill %v, age without repo %v", skillShown, repoNotSkill, ageNotRepo)
	}
}

func TestAnIssueRowsTitleIsNotPushedRightByALongTaskState(t *testing.T) {
	out := viewAt(narrowBoard(), 85)
	if c := cellOf(lineOf(t, out, "ENG-900"), "Title of ENG-900"); c < 0 || c > 32 {
		t.Errorf("the Issue title starts at cell %d, want at most 32:\n%s", c, out)
	}
}

func TestTheBoardToastsEachNewAlertOnce(t *testing.T) {
	var toasts []string
	m := New(fixture(), Options{Client: &fakeClient{}, Notify: func(s string) { toasts = append(toasts, s) }})
	send := func(v scheduler.BoardView) {
		t2, cmd := m.Update(boardMsg(v))
		m = t2.(Model)
		if cmd != nil {
			cmd()
		}
	}
	send(fixture())
	if len(toasts) != 0 {
		t.Fatalf("the view the Board opened on toasted %q", toasts)
	}
	v := fixture()
	merged := tv("ENG-571", lifecycle.Done, "data", "Rate limit login", "#4636 merged", 0)
	merged.Outcome = "merged"
	v.Tasks[2] = merged
	send(v)
	send(v)
	if want := []string{"ENG-571 #4636 merged | Rate limit login"}; !slices.Equal(toasts, want) {
		t.Fatalf("toasts %q, want %q", toasts, want)
	}
}

// A Task that needs the user for a flag has no toast, because Status reports
// it. A PR that is ready to land toasts once, with the Task and the PR. The
// toast that a Task earns when it ends stays, also for a Task that needed the
// user before.
func TestOnlyReadyToLandAndDoneToast(t *testing.T) {
	var toasts []string
	m := New(fixture(), Options{Client: &fakeClient{}, Notify: func(s string) { toasts = append(toasts, s) }})

	landing := tv("ENG-571", lifecycle.ReadyToLand, "data", "Rate limit login", "#4636 ✓ approved · ready to land", 0)
	failed := tv("WEB-12", lifecycle.Responding, "web", "Fix map tooltip", "error: exit code 1", time.Minute)
	failed.Flag, failed.Group = "error", "Needs you"
	v := fixture()
	v.Tasks[2], v.Tasks[3] = landing, failed
	m = show(m, v)
	m = show(m, v)
	if want := []string{"ENG-571 #4636 ✓ approved · ready to land | Rate limit login"}; !slices.Equal(toasts, want) {
		t.Fatalf("toasts %q, want only the PR that is ready to land, once", toasts)
	}
	toasts = nil

	flagged := landing
	flagged.Flag = "pr closed"
	v.Tasks[2] = flagged
	m = show(m, v)
	if len(toasts) != 0 {
		t.Fatalf("a flagged Task in Ready to land toasted %q", toasts)
	}

	merged := tv("ENG-571", lifecycle.Done, "data", "Rate limit login", "#4636 merged", 0)
	merged.Outcome = "merged"
	v.Tasks[2] = merged
	show(m, v)
	if want := []string{"ENG-571 #4636 merged | Rate limit login"}; !slices.Equal(toasts, want) {
		t.Fatalf("toasts %q, want %q", toasts, want)
	}
}

func TestTheHeaderCountsTheReviewTasksThatNeedYou(t *testing.T) {
	flagged := func(id string) scheduler.TaskView {
		r := rtv(id, lifecycle.Reviewing, "data#7 Fix the tooltip", urlBase, time.Hour)
		r.Flag, r.Group = "question", "Needs you"
		return r
	}
	header := func(v scheduler.BoardView) string {
		m := New(v, Options{Client: &fakeClient{}})
		m.width = 200
		return ansi.Strip(m.header())
	}
	v := fixture()
	v.Tasks = append(v.Tasks, flagged("R-3"), flagged("R-5"), rtv("R-4", lifecycle.Reviewing, "data#8 Fix the map", urlBase, time.Hour))
	if h := header(v); !strings.Contains(h, "+2 in reviews") {
		t.Errorf("header %q, want the 2 review Tasks that need you", h)
	}
	quiet := fixture()
	quiet.Tasks = append(quiet.Tasks, rtv("R-4", lifecycle.Reviewing, "data#8 Fix the map", urlBase, time.Hour))
	if h := header(quiet); strings.Contains(h, "in reviews") {
		t.Errorf("no review Task needs you, but the header shows a count: %q", h)
	}
}

// headerBoard is a Board at 9:00 local time on 23 Nov 2026, 80 columns wide.
// 6 build Tasks of a threshold of 12 are started, and 4 review Tasks of a
// threshold of 3. A build Task and a review Task work, 2 build Tasks and 3 review Tasks need the user, and 4
// Tasks reached Done since 00:00 yesterday and 1 before.
func headerBoard() Model {
	day := func(d, h, min int) time.Time { return time.Date(2026, 11, d, h, min, 0, 0, time.Local) }
	v := scheduler.BoardView{Thresholds: []scheduler.ThresholdView{{Kind: lifecycle.ThresholdProjects},
		{Kind: lifecycle.ThresholdBuild, Count: 6, Threshold: 12}, {Kind: lifecycle.ThresholdReview, Count: 4, Threshold: 3}, {Kind: lifecycle.ThresholdQA}},
		Done: []time.Time{day(21, 23, 59), day(22, 0, 0), day(22, 13, 0), day(23, 0, 30), day(23, 8, 0)},
		Tasks: []scheduler.TaskView{
			tv("ENG-1", lifecycle.Working, "data", "Backfill events", "", time.Hour),
			rtv("pr-2", lifecycle.Reviewing, "data#2 Fix the map", urlBase, time.Hour),
			tv("ENG-3", lifecycle.ReadyToLand, "data", "Ship", "#3", time.Hour),
			tv("ENG-4", lifecycle.ReadyToLand, "data", "Ship more", "#4", time.Hour),
			rtv("pr-5", lifecycle.ReviewReady, "data#5 Fix the tooltip", urlBase, time.Hour),
			rtv("pr-6", lifecycle.ReviewReady, "data#6 Fix the legend", urlBase, time.Hour),
			rtv("pr-7", lifecycle.ReviewReady, "data#7 Fix the axis", urlBase, time.Hour),
		}}
	m := New(v, Options{Client: &fakeClient{}, Now: func() time.Time { return day(23, 9, 0) }})
	m.online, m.width = true, 80
	return m
}

// The header shows lineup and the view at the left and the live state at the
// right, which ends with the counts of the kinds that have a threshold. A
// narrow header drops the other live items from the start, keeps every count,
// and then cuts (PROD-BOARD-001, PROD-BOARD-009).
func TestTheHeaderShowsTheLiveStateAtTheRight(t *testing.T) {
	gap := func(n int) string { return strings.Repeat(" ", n) }
	const left = " lineup   Task view"
	for _, c := range []struct {
		width int
		want  string
	}{
		{100, left + gap(3) + "● 2 working · +3 in reviews · 4 done since yesterday · build 6/12 · review 4/3"},
		{99, left + gap(2) + "● 2 working · +3 in reviews · 4 done since yesterday · build 6/12 · review 4/3"},
		{98, left + gap(15) + "+3 in reviews · 4 done since yesterday · build 6/12 · review 4/3"},
		{84, left + gap(17) + "4 done since yesterday · build 6/12 · review 4/3"},
		{68, left + gap(26) + "build 6/12 · review 4/3"},
		{44, left + gap(2) + "build 6/12 · review 4/3"},
		{37, left + "  build 6/12 · re…"},
	} {
		m := headerBoard()
		m.width = c.width
		h := m.header()
		if got := ansi.Strip(h); got != c.want {
			t.Errorf("at %d columns the header is\n%q, want\n%q", c.width, got, c.want)
		}
		if w := lipgloss.Width(h); w != c.width {
			t.Errorf("at %d columns the header is %d cells wide", c.width, w)
		}
	}
}

// The header counts the reviews that wait at the review threshold, after the
// review Tasks that need the user. A narrow header drops it as it drops the
// other live items (PROD-BOARD-009, PROD-REVIEW-020).
func TestTheHeaderCountsTheReviewsThatWait(t *testing.T) {
	gap := func(n int) string { return strings.Repeat(" ", n) }
	const left = " lineup   Task view"
	wait := scheduler.WaitingReview{Queue: "team", URL: "https://github.com/acme/data/pull/9", Repo: "acme/data", Number: 9, Title: "Fix the legend"}
	for _, c := range []struct {
		waiting, width int
		want           string
	}{
		{2, 116, left + gap(2) + "● 2 working · +3 in reviews · 2 reviews wait · 4 done since yesterday · build 6/12 · review 4/3"},
		{2, 86, left + gap(2) + "2 reviews wait · 4 done since yesterday · build 6/12 · review 4/3"},
		{2, 85, left + gap(18) + "4 done since yesterday · build 6/12 · review 4/3"},
		{1, 116, left + gap(2) + "● 2 working · +3 in reviews · 1 review waits · 4 done since yesterday · build 6/12 · review 4/3"},
		{0, 116, left + gap(19) + "● 2 working · +3 in reviews · 4 done since yesterday · build 6/12 · review 4/3"},
	} {
		m := headerBoard()
		m.width = c.width
		for range c.waiting {
			m.board.ReviewsWait = append(m.board.ReviewsWait, wait)
		}
		if got := ansi.Strip(m.header()); got != c.want {
			t.Errorf("%d waiting at %d columns: the header is\n%q, want\n%q", c.waiting, c.width, got, c.want)
		}
	}
}

func TestTheHeaderCountsTheTasksDoneSinceMidnightYesterday(t *testing.T) {
	m := headerBoard()
	if h := ansi.Strip(m.header()); !strings.Contains(h, " 4 done since yesterday ") {
		t.Errorf("on 23 Nov the header is %q, want 4 Tasks done since 00:00 on 22 Nov", h)
	}
	m.opts.Now = func() time.Time { return time.Date(2026, 11, 24, 0, 0, 0, 0, time.Local) }
	if h := ansi.Strip(m.header()); !strings.Contains(h, " 2 done since yesterday ") {
		t.Errorf("at 00:00 on 24 Nov the header is %q, want 2 Tasks done since 00:00 on 23 Nov", h)
	}
}

func TestTheHeaderKeepsItsAlertsAtEightyColumns(t *testing.T) {
	const paused, offline = "reviews paused", "scheduler offline, showing cache: run lineup restart"
	for _, c := range []struct {
		paused, offline bool
		want            string
	}{
		{true, false, " lineup   Task view   " + paused + strings.Repeat(" ", 21) + "build 6/12 · review 4/3"},
		{false, true, " lineup   Task view   " + offline + "  bui…"},
		{true, true, " lineup   Task view   " + paused + "   scheduler offline, showing cache: run li…"},
	} {
		m := headerBoard()
		m.board.ReviewsPaused, m.online = c.paused, !c.offline
		if got := ansi.Strip(m.header()); got != c.want {
			t.Errorf("paused %v, offline %v: the header is\n%q, want\n%q", c.paused, c.offline, got, c.want)
		}
	}
}

func TestTheBoardToastsTheFirstUpNextIssueWhenASlotFrees(t *testing.T) {
	upNext := mineIssuesMsg{ws: acme, live: true, issues: []linear.Issue{
		mineIssue("ENG-620", "backlog", 1), mineIssue("ENG-611", "unstarted", 2), mineIssue("ENG-612", "unstarted", 3),
	}}
	upNext.issues[1].Title = "Move the retry job"
	landing := tv("ENG-571", lifecycle.ReadyToLand, "data", "Rate limit login", "#4636 ✓ approved · ready to land", 0)
	landing.Group = "Needs you"
	done := tv("ENG-571", lifecycle.Done, "data", "Rate limit login", "#4636", 0)
	done.Outcome = "merged"
	review := rtv("R-3", lifecycle.Reviewing, "data#7 Fix the tooltip", urlBase, time.Hour)
	board := func(started int, tasks ...scheduler.TaskView) scheduler.BoardView {
		v := fixture()
		v.Thresholds = builds(started, 5)
		v.Tasks = append(v.Tasks[:2:2], tasks...)
		return v
	}
	for _, c := range []struct {
		name         string
		issues       bool
		before, then scheduler.BoardView
		want         string
	}{
		{"a free slot names the first Up next row", true,
			board(4, landing, review), board(3, done, review), "2 slots free, next ENG-611: Move the retry job"},
		{"one free slot", true,
			board(5, landing, review), board(4, done, review), "1 slot free, next ENG-611: Move the retry job"},
		{"no free slot", true, board(5, landing, review), board(5, done, review), ""},
		{"no Up next row", false, board(4, landing, review), board(3, done, review), ""},
	} {
		var toasts []string
		m := New(c.before, Options{Client: &fakeClient{}, Notify: func(s string) { toasts = append(toasts, s) }})
		if c.issues {
			m = feed(m, upNext)
		}
		send := func(v scheduler.BoardView) {
			t2, cmd := m.Update(boardMsg(v))
			m = t2.(Model)
			if cmd != nil {
				cmd()
			}
		}
		send(c.before)
		send(c.then)
		send(c.then)
		var hints []string
		for _, s := range toasts {
			if strings.Contains(s, "free, next") {
				hints = append(hints, s)
			}
		}
		var want []string
		if c.want != "" {
			want = []string{c.want}
		}
		if !slices.Equal(hints, want) {
			t.Errorf("%s: slot toasts %q, want %q (all toasts %q)", c.name, hints, want, toasts)
		}
		if len(toasts) == 0 {
			t.Errorf("%s: the Task that reached Done made no toast", c.name)
		}
	}
}

func TestOneSlotToastForSeveralDoneTasks(t *testing.T) {
	var toasts []string
	v := fixture()
	m := New(v, Options{Client: &fakeClient{}, Notify: func(s string) { toasts = append(toasts, s) }})
	m = feed(m, mineIssuesMsg{ws: acme, live: true, issues: []linear.Issue{mineIssue("ENG-611", "unstarted", 2)}})
	then := fixture()
	then.Thresholds = builds(2, 5)
	for _, i := range []int{3, 6} {
		then.Tasks[i].Stage, then.Tasks[i].StageKey, then.Tasks[i].Group = lifecycle.Done.String(), lifecycle.Done.Key(), groupOf[lifecycle.Done]
		then.Tasks[i].Outcome = "merged"
		then.Tasks[i].Note = "merged"
	}
	_, cmd := m.Update(boardMsg(then))
	cmd()
	if want := []string{
		"WEB-12 merged | Fix map tooltip",
		"ENG-592 merged | Fix flaky test",
		"3 slots free, next ENG-611: Title of ENG-611",
	}; !slices.Equal(toasts, want) {
		t.Fatalf("toasts %q, want %q", toasts, want)
	}
}

func TestTheDetailPaneShowsTheLandingBar(t *testing.T) {
	d := scheduler.TaskDetail{
		TaskView: scheduler.TaskView{ID: "ENG-590", Title: "Add billing model", Stage: "Responding",
			Flag: "budget spent", FlagDetail: "2 open threads (1 bot) after 3 rounds"},
		Branch: "ada/eng-590-billing", Bar: []string{"✓ required checks passed", "✗ 2 open threads (1 bot)"},
	}
	want := "ENG-590  Add billing model\nResponding  ada/eng-590-billing\n⚑ budget spent 2 open threads (1 bot) after 3 rounds\n" +
		"Landing bar\n  ✓ required checks passed\n  ✗ 2 open threads (1 bot)\nusage  unknown\n\n"
	if got := formatDetail(d); got != want {
		t.Errorf("detail %q, want %q", got, want)
	}
}

func TestTheDetailPaneShowsTheUsage(t *testing.T) {
	d := scheduler.TaskDetail{
		TaskView: scheduler.TaskView{ID: "ah-64", Title: "Explore the ideas", Stage: "Working",
			Usage: &scheduler.Usage{Input: 268, Output: 83615, CacheWrite: 634187, CacheRead: 22427257, AgentSeconds: 18752}},
		Branch: "lineup/ah-64-explore",
	}
	want := "ah-64  Explore the ideas\nWorking  lineup/ah-64-explore\n" +
		"tokens  output 83.6k · input 268 · cache write 634k · cache read 22.4M\nagent time  5h 12m\n\n"
	if got := formatDetail(d); got != want {
		t.Errorf("detail %q, want %q", got, want)
	}
}

func TestEnterRestoresAClosedWorker(t *testing.T) {
	f := &fakeClient{open: scheduler.OpenResult{Action: scheduler.OpenRestored}}
	v := fixture()
	closed := tv("ENG-700", lifecycle.Working, "data", "Backfill events", "tab closed", time.Minute)
	closed.Live, closed.Flag = false, "tab closed"
	v.Tasks = append(v.Tasks, closed)
	m := newModel(f, v)
	m.sel = "ENG-700"
	if !strings.Contains(ansi.Strip(m.footer()), "enter restore the Worker") || strings.Contains(ansi.Strip(m.footer()), "go to the Worker") {
		t.Fatalf("footer = %q, want the restore hint", m.footer())
	}
	m2, cmd := press(m, "enter")
	if cmd == nil {
		t.Fatal("enter sent nothing")
	}
	m2 = run(m2, cmd)
	if len(f.calls) != 1 || f.calls[0].Op != "open" || f.calls[0].Task != "ENG-700" {
		t.Fatalf("calls = %+v, want one open of ENG-700", f.calls)
	}
	if m2.status != "open ENG-700 ok · restored" {
		t.Fatalf("status = %q", m2.status)
	}
}

// A Done build Task with no tab keeps its conversation, in its kept worktree
// or read-only in the main checkout, so enter restores its Worker.
func TestEnterRestoresTheWorkerOfADoneBuildTaskWithNoTab(t *testing.T) {
	f := &fakeClient{open: scheduler.OpenResult{Action: scheduler.OpenRestored}}
	v := fixture()
	kept := tv("ENG-702", lifecycle.Done, "data", "Add billing model", "#42 merged · worktree until Nov 14", time.Hour)
	kept.Live, kept.Outcome = false, "merged"
	review := rtv("pr-7", lifecycle.Done, "Fix the tooltip", urlBase, time.Hour)
	review.Live = false
	v.Tasks = append(v.Tasks, kept, review)
	m := newModel(f, v)
	m.sel = "pr-7"
	if strings.Contains(ansi.Strip(m.footer()), "restore the Worker") {
		t.Fatalf("footer = %q, want no restore for a Done review", m.footer())
	}
	m.sel = "ENG-702"
	if !strings.Contains(ansi.Strip(m.footer()), "enter restore the Worker") || !strings.Contains(ansi.Strip(m.footer()), "x archive") {
		t.Fatalf("footer = %q, want the restore and archive hints", m.footer())
	}
	m2, cmd := press(m, "enter")
	if cmd == nil {
		t.Fatal("enter sent nothing")
	}
	run(m2, cmd)
	if len(f.calls) != 1 || f.calls[0].Op != "open" || f.calls[0].Task != "ENG-702" {
		t.Fatalf("calls = %+v, want one open of ENG-702", f.calls)
	}
}

func TestEnterOnALiveWorkerOffersTheWorker(t *testing.T) {
	f := &fakeClient{}
	m := newModel(f, fixture())
	m.sel = "ENG-590"
	if !strings.Contains(ansi.Strip(m.footer()), "enter go to the Worker") || strings.Contains(ansi.Strip(m.footer()), "restore the Worker") {
		t.Fatalf("footer = %q, want the go-to hint", m.footer())
	}
}

// idBoard has two Working Tasks with short IDs and a Done Task with a GitHub
// ID, 95 columns wide.
func idBoard() Model {
	done := tv("GClunies/lineup#108", lifecycle.Done, "lineup", "Show only main checkouts as Repos", "#127 merged", 2*time.Hour)
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(2, 5), Tasks: []scheduler.TaskView{
		tv("AH-63", lifecycle.Working, "lineup", "setup and brainstorming session", "", 24*time.Hour),
		tv("AH-64", lifecycle.Working, "lineup", "Start a sessions to explore the ideas and UI here", "", 5*time.Hour),
		done,
	}})
	m.width = 95
	return m
}

// idCells is the width of the ID column on the row that shows id, read as the
// cells from the ID to the title.
func idCells(t *testing.T, out, id, title string) int {
	t.Helper()
	l := lineOf(t, out, id)
	return cellOf(l, title) - cellOf(l, id) - 2
}

func TestTheIDColumnFitsTheRowsOnScreen(t *testing.T) {
	closed := screen(withClosed(idBoard(), "Done"))
	if got := idCells(t, closed, "AH-64", "Start a sessions"); got != 5 {
		t.Errorf("with Done closed the ID column is %d cells, want 5:\n%s", got, closed)
	}
	if l := lineOf(t, closed, "AH-64"); !strings.Contains(l, "Start a sessions to explore the ideas and UI here") {
		t.Errorf("the title must take the cells that the ID column frees: %q", l)
	}

	open := screen(openAll(idBoard()))
	if got := idCells(t, open, "lineup#108", "Show only"); got != 10 {
		t.Errorf("with Done open the ID column is %d cells, want 10 for lineup#108:\n%s", got, open)
	}
	if strings.Contains(open, "GClunies/") {
		t.Errorf("the ID column must show a GitHub ID without its owner:\n%s", open)
	}

	filtered, _ := press(openAll(idBoard()), "/", "ah-")
	if out := screen(filtered); idCells(t, out, "AH-64", "Start a sessions") != 5 {
		t.Errorf("a filter that hides lineup#108 must narrow the ID column to 5 cells:\n%s", out)
	}
}
