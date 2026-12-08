package board

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

var (
	teal    = lipgloss.Color("#5fb3ad")
	pink    = lipgloss.Color("#f3a3b5")
	gray    = lipgloss.Color("#9aa3ad")
	dim     = lipgloss.NewStyle().Foreground(gray)
	bold    = lipgloss.NewStyle().Bold(true)
	good    = lipgloss.NewStyle().Foreground(teal)
	bad     = lipgloss.NewStyle().Foreground(pink)
	selRow  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#e3f1ef")).Background(lipgloss.Color("#23403d"))
	headRow = lipgloss.NewStyle().Foreground(teal).Bold(true)
)

// View draws the Board on the alternate screen, with mouse clicks and the
// scroll wheel on (PROD-BOARD-014).
func (m Model) View() tea.View {
	v := tea.NewView(m.screen())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m Model) screen() string {
	if m.mode == modeHelp {
		return boardHelp
	}
	foot := m.footer()
	h := m.bodyHeight()
	var top []string
	var body string
	switch {
	case len(m.menu.items) > 0:
		body = m.menuView()
	case m.mode == modeDests:
		body = m.destList()
	case m.mode == modeSkill:
		body = m.skillPicker()
	case m.mode == modeRepo:
		body = m.repoPicker()
	case m.mode == modeStatus:
		body = m.statusPicker()
	case m.detail:
		body = m.vp.View()
	default:
		if l := m.filterLine(); l != "" {
			top, h = []string{l}, max(h-1, 1)
		}
		body = m.rows(m.width, h)
	}
	lines := strings.Split(body, "\n")
	if len(lines) > h && !m.detail {
		lines = m.window(lines, h)
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return m.header() + "\n" + dim.Render(strings.Repeat("─", max(m.width, 1))) + "\n" +
		strings.Join(append(top, lines[:h]...), "\n") + "\n" + foot
}

// bodyHeight is the number of lines between the header rule and the footer.
func (m Model) bodyHeight() int { return max(m.height-2-lipgloss.Height(m.footer()), 1) }

// window keeps the selected row on screen.
func (m Model) window(lines []string, h int) []string {
	start := windowStart(lines, h)
	return lines[start : start+h]
}

// windowStart is the first of the h lines that window keeps.
func windowStart(lines []string, h int) int {
	at := 0
	for i, l := range lines {
		if strings.Contains(l, "▸") {
			at = i
		}
	}
	return windowAt(at, len(lines), h)
}

// windowAt is the first of the h lines, out of n, that keep line sel on
// screen near the middle. It is 0 when the n lines fit.
func windowAt(sel, n, h int) int { return max(min(sel-h/2, n-h), 0) }

// header shows lineup, the name of the view, and the alerts at the left, and
// the live state at the right (PROD-BOARD-001). The live state ends with the
// count of each kind that has a threshold, pink past the threshold. A narrow
// header drops the other live items from the start, and it always keeps the
// counts (PROD-BOARD-009).
func (m Model) header() string {
	left := " " + bold.Render("lineup") + "   " + dim.Render(m.view.String())
	if m.board.ReviewsPaused {
		left += "   " + bad.Render("reviews paused")
	}
	if !m.online {
		left += "   " + bad.Render("scheduler offline, showing cache: run lineup restart")
	}
	live := []string{good.Render("●") + fmt.Sprintf(" %d working", inGroup(m.board.Tasks, lifecycle.GroupWorking))}
	if n := inGroup(m.board.OfKind(lifecycle.KindReview).Tasks, lifecycle.GroupNeedsYou); n > 0 {
		live = append(live, fmt.Sprintf("+%d in reviews", n))
	}
	switch n := len(m.board.ReviewsWait); {
	case n == 1:
		live = append(live, "1 review waits")
	case n > 1:
		live = append(live, fmt.Sprintf("%d reviews wait", n))
	}
	live = append(live, fmt.Sprintf("%d done since yesterday", m.doneSinceYesterday()))
	var counts []string
	for _, t := range m.board.Thresholds {
		switch {
		case t.Over():
			counts = append(counts, bad.Render(t.String()))
		case t.Threshold > 0:
			counts = append(counts, t.String())
		}
	}
	for {
		right := strings.Join(append(slices.Clone(live), counts...), dim.Render(" · "))
		gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
		if gap >= 2 || len(live) == 0 || len(counts) == 0 && len(live) == 1 {
			return ansi.Truncate(left+strings.Repeat(" ", max(gap, 2))+right, m.width, "…")
		}
		live = live[1:]
	}
}

func inGroup(tasks []scheduler.TaskView, g lifecycle.Group) int {
	n := 0
	for _, t := range tasks {
		if t.Group == g.String() {
			n++
		}
	}
	return n
}

// doneSinceYesterday counts the Tasks that reached Done since 00:00
// yesterday, local time.
func (m Model) doneSinceYesterday() int {
	y, mo, d := m.opts.Now().Local().Date()
	since := time.Date(y, mo, d-1, 0, 0, 0, 0, time.Local)
	n := 0
	for _, at := range m.board.Done {
		if !at.Before(since) {
			n++
		}
	}
	return n
}

func inNeedsYou(t scheduler.TaskView) bool { return t.Group == lifecycle.GroupNeedsYou.String() }

// onBoard reports whether the Board lists the Task: a build Task, a QA Task,
// or a Lead, and never a review Task (PROD-BOARD-001).
func onBoard(t scheduler.TaskView) bool { return t.Kind != lifecycle.KindReview }

// footer is the mode's footer. A config problem adds its own line above it.
func (m Model) footer() string {
	f := m.modeFooter()
	if m.opts.ConfigErr == "" {
		return f
	}
	return ansi.Truncate(bad.Render(" "+m.opts.ConfigErr), m.width, "…") + "\n" + f
}

func (m Model) modeFooter() string {
	var s string
	switch m.mode {
	case modeBox:
		lines := strings.Split(m.boxFooter(), "\n")
		for i, l := range lines {
			lines[i] = ansi.Truncate(l, m.width, "…")
		}
		return strings.Join(lines, "\n")
	case modeDests:
		s = dim.Render(" type to filter  up/down move  enter pick  esc back")
	case modeSkill:
		s = dim.Render(" type a skill  up/down move  enter start  esc cancel")
	case modeRepo:
		s = dim.Render(" type to filter  up/down move  enter pick  esc cancel")
		// The status of the starts before the pick shows above the keys.
		if m.status != "" {
			return ansi.Truncate(m.message(), m.width, "…") + "\n" + ansi.Truncate(s, m.width, "…")
		}
	case modeStatus:
		s = dim.Render(" j/k move  enter set the status  esc cancel")
	case modeFilter:
		s = dim.Render(" type to filter by ID and title  up/down move  enter keep  esc clear")
	case modeConfirm:
		s = bad.Render(" " + m.pendingAsk + "? (y/n)")
	case modeThreshold:
		s = bad.Render(" " + m.pendingOver.Question() + " (y/n)")
	case modeNormal:
		switch {
		case len(m.menu.items) > 0:
			s = dim.Render(" tap an action, or j/k and enter   esc back")
		case !m.detail:
			return m.strip()
		case m.status != "":
			s = m.message()
		default:
			s = hintBar(m.width, m.boardHints())
		}
	}
	return ansi.Truncate(s, m.width, "…")
}

// message is the Board message, in the bad style when it is an error.
func (m Model) message() string {
	if m.statusE {
		return bad.Render(" " + m.status)
	}
	return good.Render(" " + m.status)
}

// strip is the footer under the rows: a rule, the title and the facts of the
// selection, the Board message while it is set, and the key hints. The title
// and the facts wrap, so that they show in full.
func (m Model) strip() string {
	w := max(m.width-1, 1)
	lines := []string{dim.Render(" " + strings.Repeat("─", w))}
	wrap := func(s string, style lipgloss.Style) {
		if s == "" {
			return
		}
		for _, l := range strings.Split(ansi.Wrap(s, w, ""), "\n") {
			lines = append(lines, style.Render(" "+l))
		}
	}
	title, facts := m.selection()
	wrap(title, bold)
	wrap(facts, lipgloss.NewStyle())
	if m.status != "" {
		lines = append(lines, ansi.Truncate(m.message(), m.width, "…"))
	}
	lines = append(lines, ansi.Truncate(hintBar(m.width, m.boardHints()), m.width, "…"))
	return strings.Join(lines, "\n")
}

// selection is the title and the facts that the strip shows for the selected
// row or heading. Both are empty when nothing is selected.
func (m Model) selection() (title, facts string) {
	join := func(fs ...string) string {
		return strings.Join(slices.DeleteFunc(fs, func(f string) bool { return f == "" }), " · ")
	}
	rows := func(count string) string {
		if count == "1" {
			return "1 row"
		}
		return count + " rows"
	}
	// On a heading under a Repo line, the strip names the Repo and the
	// heading (PROD-BOARD-039).
	if g, ok := headingName(m.sel); ok {
		name := m.place.name(g)
		if r := m.place.repo[g]; r != "" {
			name = r + repoSep + name
		}
		return name, rows(m.countText(g, len(m.place.rows[g])))
	}
	// On a Repo line, the strip shows the Repo and its row count
	// (PROD-BOARD-041).
	if r, ok := repoName(m.sel); ok {
		return r, rows(strconv.Itoa(m.place.repoRows(r)))
	}
	if g, ok := moreName(m.sel); ok {
		n := len(m.place.rows[g])
		return g, moreRows(n - m.limit(g, n))
	}
	if r, ok := m.currentIssue(); ok {
		return scheduler.PlainTitle(r.Title), join(boardID(r.ID), r.Group, r.Repo, r.note())
	}
	t, ok := m.current()
	if !ok {
		return "", ""
	}
	// The note can name the PR, as in "pr closed: #5226 closed without a merge".
	pr := fmt.Sprintf("#%d", t.PRNumber)
	if t.PRNumber == 0 || slices.Contains(strings.FieldsFunc(t.Note, func(r rune) bool { return r != '#' && !unicode.IsDigit(r) }), pr) {
		pr = ""
	}
	// setBoard put a Follow-up row's Tracker state in the place of its note.
	var kept string
	if t.Group == groupFollowUp {
		kept = t.WorktreeNote
	}
	// The skill shows here also when its column does not (PROD-BOARD-007).
	return scheduler.PlainTitle(t.Title), join(boardID(t.ID), t.Stage, t.Repo, skillName(t), pr, t.Note, kept)
}

// countText is the count n that the heading of group g shows. A Team list
// that reached the read's cap adds + (PROD-BOARD-025).
func (m Model) countText(g string, n int) string {
	s := strconv.Itoa(n)
	if m.view == viewTask && g == groupTeam && m.mine.teamCapped() {
		s += "+"
	}
	return s
}

// moreRows names the n rows that a more line hides.
func moreRows(n int) string {
	if n == 1 {
		return "1 more row"
	}
	return fmt.Sprintf("%d more rows", n)
}

type hint struct{ key, does string }

// hintBar shows the keys that work now. It drops hints from the end to fit
// the width, and it always keeps the last hint, "? all keys".
func hintBar(width int, hints []hint) string {
	render := func(h hint) string { return good.Render(h.key) + dim.Render(" "+h.does) }
	last := render(hints[len(hints)-1])
	s := " "
	for _, h := range hints[:len(hints)-1] {
		next := s + render(h) + "   "
		if lipgloss.Width(next+last) > width {
			break
		}
		s = next
	}
	return s + last
}

// boardHints lists the keys for the selected Task, most useful first.
func (m Model) boardHints() []hint {
	// d hides or shows Done in the Task view, and each done row in the
	// Project view and the Repo view (PROD-BOARD-044).
	done := "hide Done"
	if m.lay.hidden[groupDone] {
		done = "show Done"
	}
	if m.view != viewTask {
		done = strings.ToLower(done)
	}
	tail := []hint{{"v", m.view.next().String()}, {"d", done}, {"R", "refresh now"}, {"ctrl+q", "quit"}, {"?", "all keys"}}
	if m.query() != "" {
		tail = append([]hint{{"n", "new Issue"}}, tail...)
	} else {
		tail = append([]hint{{"n", "new Issue"}, {"/", "filter"}}, tail...)
	}
	switch {
	case m.preview != "":
		tail = append([]hint{{"esc", "close the preview"}}, tail...)
	case m.query() != "":
		tail = append([]hint{{"esc", "clear the filter"}}, tail...)
	case len(m.markedRows()) > 0:
		tail = append([]hint{{"esc", "clear marks"}}, tail...)
	}
	if m.detail {
		return []hint{{"esc", "back"}, {"j/k", "scroll"}, {"?", "all keys"}}
	}
	hs := m.rowActions()
	if len(hs) == 0 {
		return tail
	}
	return append(append(hs, hint{"j/k", "move"}), tail...)
}

// rowActions lists the keys that act on the selected row, most useful first.
// The footer hints and the menu that a tap opens both show them. While Issue
// rows are marked, shift+enter starts them from every row, and its hint
// comes first (PROD-BOARD-031).
func (m Model) rowActions() []hint {
	hs := m.ownActions()
	if n := len(m.markedRows()); n > 0 {
		hs = slices.DeleteFunc(hs, func(h hint) bool { return h.key == "shift+enter" })
		hs = append([]hint{{"shift+enter", fmt.Sprintf("start %d marked", n)}}, hs...)
	}
	return hs
}

// stepName is the Title of the choice as the footer and the y/n question
// name it, as in merge the PR.
func stepName(c scheduler.Choice) string { return strings.ToLower(c.Title[:1]) + c.Title[1:] }

// ownActions lists the keys that act on the selected row itself.
func (m Model) ownActions() []hint {
	toggle := func(open bool) []hint {
		if open {
			return []hint{{"enter", "close"}}
		}
		return []hint{{"enter", "open"}}
	}
	if g, ok := headingName(m.sel); ok {
		return toggle(m.open(g))
	}
	if r, ok := repoName(m.sel); ok {
		return toggle(m.repoOpen(r))
	}
	if _, ok := moreName(m.sel); ok {
		return []hint{{"enter", "show all"}}
	}
	if r, ok := m.currentIssue(); ok {
		hs := slices.Clone(issueKinds[r.Kind].keys)
		for i := range hs {
			if hs[i].key == "space" && m.marked[r.ID] {
				hs[i].does = "unmark"
			}
		}
		return hs
	}
	t, ok := m.current()
	if !ok {
		return nil
	}
	var hs []hint
	ch, hasStep := scheduler.NextStep(t)
	switch {
	case hasStep:
		hs = append(hs, hint{"shift+enter", stepName(ch)})
	case t.Live:
		hs = append(hs, hint{"shift+enter", "go to the Worker"})
	case restorable(t):
		hs = append(hs, hint{"shift+enter", "restore the Worker"})
	}
	hs = append(hs, hint{"enter", "details"})
	switch {
	case m.preview != "":
		hs = append(hs, hint{"p", "close the preview"})
	case t.Live:
		hs = append(hs, hint{"p", "preview"})
	}
	switch {
	case t.PRURL != "":
		hs = append(hs, hint{"o", "open the PR"})
	case t.IssueURL != "":
		hs = append(hs, hint{"o", "open the Issue"})
	}
	if t.StageKey == lifecycle.Done.Key() && !t.Tab {
		return append(hs, hint{"x", "archive"})
	}
	return append(hs, hint{"x", "close"})
}

func (m Model) rows(w, h int) string {
	var texts []string
	for _, l := range m.rowLines(w, h) {
		texts = append(texts, l.text)
	}
	return strings.Join(texts, "\n")
}

// rowLine is one line of the Task rows: a heading, a row, a Repo line, or a
// note. id is the key of a heading or a Repo line, or the row's ID, and empty
// for a note.
type rowLine struct{ id, text string }

// column is one column of a row. A drop of 0 never drops. A narrow row drops
// the lowest rank first.
type column struct {
	drop  int
	task  func(Model, scheduler.TaskView) string
	issue func(issueRow) string
}

const (
	colID = iota
	colTitle
	colStatus
	colTail
	colRepo
	colSkill
	numCols
)

var columns = [numCols]column{
	colID:     {task: func(_ Model, t scheduler.TaskView) string { return boardID(t.ID) }, issue: func(r issueRow) string { return boardID(r.ID) }},
	colTitle:  {task: func(_ Model, t scheduler.TaskView) string { return scheduler.PlainTitle(t.Title) }, issue: func(r issueRow) string { return scheduler.PlainTitle(r.Title) }},
	colStatus: {task: func(_ Model, t scheduler.TaskView) string { return taskStatus(t) }, issue: issueRow.status},
	colTail:   {drop: 3, task: func(m Model, t scheduler.TaskView) string { return m.age(t) }, issue: issueRow.priorityText},
	colRepo:   {drop: 2, task: func(_ Model, t scheduler.TaskView) string { return t.Repo }, issue: func(r issueRow) string { return r.Repo }},
	colSkill:  {drop: 1, task: func(_ Model, t scheduler.TaskView) string { return skillName(t) }, issue: func(issueRow) string { return "" }},
}

// skillName is the Task's skill without its plugin, as in poteto-mode for
// kit:poteto-mode.
func skillName(t scheduler.TaskView) string { return t.Skill[strings.LastIndex(t.Skill, ":")+1:] }

const (
	// titleWant is the title width that the optional columns must leave before
	// they show, and titleMin the width that a narrow row cuts the title to.
	titleWant = 25
	titleMin  = 12
)

// stageWord is the status word of a Task row, by its Stage key.
var stageWord = map[string]string{
	lifecycle.Working.Key():     "working",
	lifecycle.CIRunning.Key():   "CI running",
	lifecycle.CIDebug.Key():     "CI debug",
	lifecycle.InReview.Key():    "in review",
	lifecycle.Responding.Key():  "responding",
	lifecycle.ReadyToLand.Key(): "ready",
	lifecycle.Done.Key():        "done",
	lifecycle.Reviewing.Key():   "reviewing",
	lifecycle.ReviewReady.Key(): "review ready",
	lifecycle.QAWaiting.Key():   "QA waiting",
	lifecycle.Verifying.Key():   "verifying",
	lifecycle.QAFailed.Key():    "QA failed",
	lifecycle.Shaping.Key():     "shaping",
	lifecycle.SplitReady.Key():  "split ready",
	lifecycle.Running.Key():     "running",
	lifecycle.ProjectDone.Key(): "project done",
}

// flagWord is the status word of a flag whose Reason does not read as one.
// Any other flag shows its Reason, such as threshold or dependency closed on a
// Lead (PROD-BOARD-030).
var flagWord = map[string]string{
	string(lifecycle.ReasonPRClosed):    "PR closed",
	string(lifecycle.ReasonNoBotReview): "bot late",
}

// taskStatus is the status word of a Task row: the flag of a Task in Needs
// you or of a Task whose question waits for its Lead (PROD-BOARD-030), the
// short Tracker state of a Task in Follow-up, which setBoard puts in its
// note, and the Stage of any other Task.
func taskStatus(t scheduler.TaskView) string {
	switch {
	case inNeedsYou(t) && t.Flag != "", t.Flag == string(lifecycle.ReasonAskedLead):
		return cmp.Or(flagWord[t.Flag], t.Flag)
	case t.Group == groupFollowUp:
		return trackerWord(t.Note)
	}
	return cmp.Or(stageWord[t.StageKey], t.Stage)
}

// trackerWordMax is the most cells that a Follow-up row's status word takes.
const trackerWordMax = 12

// trackerWord is the status word of a Tracker state, as in code review for
// Waiting for Code Review. It lowercases each word that is not all capitals.
// A word wider than trackerWordMax drops one lead of waitLeads, and a word
// still too wide is cut with … (PROD-BOARD-027).
func trackerWord(state string) string {
	words := strings.Fields(state)
	for i, w := range words {
		if w != strings.ToUpper(w) {
			words[i] = strings.ToLower(w)
		}
	}
	s := strings.Join(words, " ")
	if lipgloss.Width(s) > trackerWordMax {
		for _, lead := range waitLeads {
			if rest, ok := strings.CutPrefix(s, lead); ok {
				s = rest
				break
			}
		}
	}
	return ansi.Truncate(s, trackerWordMax, "…")
}

// waitLeads are the leads of a Tracker state that say the Issue waits for
// what follows them.
var waitLeads = []string{"waiting for ", "ready for ", "in "}

// boardID is the ID that the ID column shows. A GitHub ID drops its owner,
// because the Repo column names the repository.
func boardID(id string) string {
	if _, _, err := github.ParseIssueID(id); err != nil {
		return id
	}
	_, short, _ := strings.Cut(id, "/")
	return short
}

// cellRow is a Task or Issue row before it is laid out. An alert row shows
// its status in the bad style, and a marked row shows ✓ after its marker
// (PROD-BOARD-031).
type cellRow struct {
	id                   string
	cells                [numCols]string
	faded, alert, marked bool
}

// columnWidths fits the columns to the rows on screen. Each column is as wide
// as its widest cell, and an optional column that fewer than half the rows
// fill takes no cells (PROD-BOARD-023). It drops columns until the title gets
// titleWant cells, and the title then takes the rest. A narrow row cuts the
// title down to titleMin.
func columnWidths(w int, rows []cellRow) [numCols]int {
	var ws, filled [numCols]int
	for _, r := range rows {
		for i, c := range r.cells {
			ws[i] = max(ws[i], lipgloss.Width(c))
			if c != "" {
				filled[i]++
			}
		}
	}
	for i, c := range columns {
		if c.drop > 0 && 2*filled[i] < len(rows) {
			ws[i] = 0
		}
	}
	// The marker takes 3 cells, and 2 cells sit between columns.
	share := func() int {
		n, rest := 0, 0
		for i, cw := range ws {
			if cw > 0 {
				n++
				if i != colTitle {
					rest += cw
				}
			}
		}
		return w - 3 - rest - 2*(n-1)
	}
	for rank := 1; rank < numCols && share() < titleWant; rank++ {
		for i, c := range columns {
			if c.drop == rank {
				ws[i] = 0
			}
		}
	}
	ws[colTitle] = max(share(), titleMin)
	return ws
}

// rowLines is the h lines of the Task rows that keep the selection on screen.
// The columns fit the rows among those lines only (PROD-BOARD-023).
func (m Model) rowLines(w, h int) []rowLine {
	// entry is a heading, a row of an open group, the more line under the
	// rows that the group's limit shows, or a Repo line, with its rowLine id.
	// heading is the group name of a heading, and empty for a row. count is
	// the row count of a heading or a Repo line. more is the count of the rows
	// that a more line hides, and 0 for any other entry. label is the Repo of
	// a Repo line, and empty for any other entry. indent is the cells that a
	// section under a Repo line adds before its heading, its rows, and its
	// more line (PROD-BOARD-039).
	type entry struct {
		id, heading, label  string
		count, more, indent int
		row                 cellRow
	}
	tasks := map[string]scheduler.TaskView{}
	for _, t := range m.tasks {
		tasks[t.ID] = t
	}
	issues := map[string]issueRow{}
	for _, is := range m.issues {
		issues[is.ID] = is
	}
	// cells lays out the Task or Issue row id. The Project view and the Repo
	// view show the row's plain word, and they fade a done row too
	// (PROD-BOARD-029).
	cells := func(id string) cellRow {
		r := cellRow{id: id}
		var w word
		if t, ok := tasks[id]; ok {
			r.faded, r.alert, w = t.Group == groupDone, inNeedsYou(t), taskWord(t)
			for i, c := range columns {
				r.cells[i] = c.task(m, t)
			}
		} else {
			is := issues[id]
			r.faded, r.alert, r.marked, w = is.Group == groupBacklog || len(is.Blockers) > 0, len(is.Blockers) > 0, m.marked[is.ID], issueWord(is)
			for i, c := range columns {
				r.cells[i] = c.issue(is)
			}
		}
		if m.view != viewTask {
			r.cells[colStatus], r.faded = w.String(), r.faded || w == wordDone
		}
		return r
	}
	// tally is what the heading of section g with n rows shows after the
	// name. A Project counts its merged build Tasks among its build Tasks and
	// Issue rows, as in Billing · 3/5 merged, and shows no count without them
	// (PROD-BOARD-029). The count holds the done rows that d hides
	// (PROD-BOARD-044). Any other heading counts the rows that show: a group
	// of the Task view, No Project, and Ad hoc in a Repo.
	tally := func(g string, n int) string {
		if m.view == viewTask || m.place.name(g) == noProject || m.view == viewRepo && g == adHocKey(m.place.repo[g]) {
			return " " + m.countText(g, n)
		}
		merged, total := 0, 0
		for _, id := range slices.Concat(m.place.rows[g], m.place.hidden[g]) {
			t, isTask := tasks[id]
			switch {
			case !isTask:
				total++
			case t.Kind == lifecycle.KindBuild:
				total++
				if t.Outcome == string(lifecycle.OutcomeMerged) {
					merged++
				}
			}
		}
		if total == 0 {
			return ""
		}
		return fmt.Sprintf(" · %d/%d merged", merged, total)
	}
	var entries []entry
	repo := ""
	for _, g := range m.place.order {
		ids := m.place.rows[g]
		if len(ids) == 0 || !m.shown(g) {
			continue
		}
		// A Repo line shows once, above the first section of its Repo, and a
		// closed Repo hides its sections (PROD-BOARD-039, PROD-BOARD-041).
		r := m.place.repo[g]
		if r != "" && r != repo {
			entries = append(entries, entry{id: repoKey(r), label: r, count: m.place.repoRows(r)})
		}
		repo = r
		if !m.repoOpen(r) {
			continue
		}
		indent := 0
		if r != "" {
			indent = 2
		}
		rows := make([]cellRow, len(ids))
		for i, id := range ids {
			rows[i] = cells(id)
		}
		entries = append(entries, entry{id: headingKey(g), heading: g, count: len(rows), indent: indent})
		if m.open(g) {
			k := m.limit(g, len(rows))
			for _, r := range rows[:k] {
				entries = append(entries, entry{id: r.id, row: r, indent: indent})
			}
			// A row past the limit is no entry, so it fits no column (PROD-BOARD-023).
			if k < len(rows) {
				entries = append(entries, entry{id: moreKey(g), more: len(rows) - k, indent: indent})
			}
		}
	}
	sel := slices.IndexFunc(entries, func(e entry) bool { return e.id == m.sel })
	start := windowAt(max(sel, 0), len(entries), h)
	entries = entries[start:min(start+h, len(entries))]
	var onScreen []cellRow
	maxIndent := 0
	for _, e := range entries {
		if e.heading == "" && e.more == 0 && e.label == "" {
			onScreen, maxIndent = append(onScreen, e.row), max(maxIndent, e.indent)
		}
	}
	// A row with less indent takes the difference in its title, so the status
	// words show in one column (PROD-BOARD-023, PROD-BOARD-039).
	ws := columnWidths(w-maxIndent, onScreen)
	// Each cell gets its own style, because the reset of an inner style ends an
	// outer one.
	row := func(r cellRow, indent int) string {
		style, marker := lipgloss.NewStyle(), " "
		switch {
		case r.id == m.sel:
			style, marker = selRow, "▸"
		case r.faded:
			style = dim
		}
		mark := style.Render(" ")
		if r.marked {
			mark = good.Inherit(style).Render("✓")
		}
		var parts []string
		for i, c := range r.cells {
			if ws[i] == 0 {
				continue
			}
			cs, cw := style, ws[i]
			if i == colStatus && r.alert {
				cs = bad.Inherit(style)
			}
			if i == colTitle {
				cw += maxIndent - indent
			}
			parts = append(parts, cs.Render(pad(c, cw)))
		}
		return ansi.Truncate(style.Render(strings.Repeat(" ", indent)+" "+marker)+mark+strings.Join(parts, style.Render("  ")), w, "…")
	}
	// headLine is the line of a heading or a Repo line, with the selection
	// key id: the name, the count in the dim style, and the mark of a closed
	// group or Repo (PROD-BOARD-003, PROD-BOARD-041).
	headLine := func(id, name, count string, open bool) string {
		if !open {
			count += " …"
		}
		if m.sel != id {
			return ansi.Truncate(headRow.Render(" "+name)+dim.Render(count), w, "…")
		}
		name = "▸" + name
		return ansi.Truncate(selRow.Render(name)+dim.Inherit(selRow).Render(pad(count, max(w-lipgloss.Width(name), 0))), w, "…")
	}
	heading := func(g string, n, indent int) string {
		return headLine(headingKey(g), strings.Repeat(" ", indent)+m.place.name(g), tally(g, n), m.open(g))
	}
	// A more line counts the n rows that it hides, in the dim style.
	more := func(id string, n, indent int) string {
		lead, text := strings.Repeat(" ", indent), "+ "+moreRows(n)
		if m.sel != id {
			return ansi.Truncate(dim.Render(lead+"   "+text), w, "…")
		}
		return selRow.Render(pad(lead+" ▸ "+text, w))
	}
	var out []rowLine
	for _, e := range entries {
		switch {
		case e.label != "":
			out = append(out, rowLine{e.id, headLine(e.id, e.label, " "+strconv.Itoa(e.count), m.repoOpen(e.label))})
		case e.heading != "":
			out = append(out, rowLine{e.id, heading(e.heading, e.count, e.indent)})
		case e.more > 0:
			out = append(out, rowLine{e.id, more(e.id, e.more, e.indent)})
		default:
			out = append(out, rowLine{e.id, row(e.row, e.indent)})
		}
	}
	switch {
	case len(m.tasks)+len(m.issues) > 0:
	case m.query() != "":
		out = append(out, rowLine{"", dim.Render(" no row matches the filter")})
	default:
		out = append(out, rowLine{"", dim.Render(" no Tasks")})
	}
	return out
}

// row is one line of a picker or a list, with the marker when it is selected.
func (m Model) row(sel bool, text string) string {
	if !sel {
		return ansi.Truncate("   "+text, m.width, "…")
	}
	return selRow.Render(pad(" ▸ "+text, m.width))
}

func pad(s string, w int) string {
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
}

func (m Model) age(t scheduler.TaskView) string {
	if t.Since.IsZero() {
		return ""
	}
	now := m.opts.Now()
	d := now.Sub(t.Since)
	if t.StageKey == lifecycle.Done.Key() && t.Since.Local().YearDay() == now.Local().YearDay() && d < 24*time.Hour {
		return "today"
	}
	return ago(d)
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

const boardHelp = `
 lineup board keys

 Move
   j k          move the selection; down and up do the same
   g G          go to the first row, or to the last row
   /            filter the rows by ID and title; enter keeps the filter
   esc          go back: close the preview, clear the filter, then the
                marks, or leave the detail pane

 Act
   enter        look: show the ticket of a Task or an Issue, open or close
                a group or a Repo
   shift+enter  run the next step: start an Issue after the skill pick,
                the first choice of a Task that needs you, or else go to
                the Worker or restore it; a choice that changes something
                asks y/n first
   x            close the Task, or archive a Done Task, after y/n
   o            open the PR or the Issue; a local Issue opens in $EDITOR
   n            capture a new Issue; tab picks a Linear team or Project
   space        mark or unmark an Issue row; shift+enter then starts every
                marked Issue with one skill pick
   s            change the status of a Linear or local Issue

 View
   p            open or close the live preview of the Worker's screen
   d            show or hide Done, or each done row of the Project view
                and the Repo view
   v            show the next view: the Task view, then the Project view,
                then the Repo view

 App
   ?            this help
   ctrl+q       quit
   R            refresh now: poll GitHub for every started Task

   tap a row       a menu of its actions; tap one to run it
   tap a heading   open or close the group
   tap a Repo      open or close the Repo
   wheel           move the selection

 press any key to go back
`
