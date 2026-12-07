package board

import (
	"cmp"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// This file holds the group headings of the Board, its two views, and the
// layout of their sections.

const (
	groupNeedsYou = "Needs you"
	groupFollowUp = "Follow-up"
	groupDone     = "Done"
	// noProject is the section of the Project view that holds the rows with
	// no Project.
	noProject = "No Project"
	// headingPrefix starts the selection key of a heading, and morePrefix the
	// key of a more line. No Task or Issue ID has either.
	headingPrefix = "group:"
	morePrefix    = "more:"
	// teamRows is the most rows that an open Team shows above its more line
	// (PROD-BOARD-024).
	teamRows = 10
)

// headingKey is the selection key of the heading of group g.
func headingKey(g string) string { return headingPrefix + g }

// headingName returns the group that a heading's selection key names.
func headingName(id string) (string, bool) { return strings.CutPrefix(id, headingPrefix) }

// moreKey is the selection key of the more line of group g.
func moreKey(g string) string { return morePrefix + g }

// moreName returns the group that a more line's selection key names.
func moreName(id string) (string, bool) { return strings.CutPrefix(id, morePrefix) }

// sections is the order of the sections, which ones are closed or out of
// sight, and which ones show every row past their limit. It starts as the
// [board] table says. A key press changes it for this run only.
type sections struct {
	order  []string
	closed map[string]bool
	hidden map[string]bool
	full   map[string]bool
}

func newSections(b config.Board) sections {
	if len(b.Order) == 0 {
		b = config.DefaultBoard()
	}
	set := func(groups []string) map[string]bool {
		s := map[string]bool{}
		for _, g := range groups {
			s[g] = true
		}
		return s
	}
	return sections{order: b.Order, closed: set(b.Collapsed), hidden: set(b.Hidden), full: map[string]bool{}}
}

// view is how the Board groups its rows: the Task view by group, and the
// Project view by Project (PROD-BOARD-028).
type view int

const (
	viewTask view = iota
	viewProject
)

// viewNames name the views in the header, and viewKeys in the view file.
var (
	viewNames = [...]string{viewTask: "Task view", viewProject: "Project view"}
	viewKeys  = [...]string{viewTask: "task", viewProject: "project"}
)

func (v view) String() string { return viewNames[v] }

// other is the view that v switches to.
func (v view) other() view { return 1 - v }

// viewFile is what the view file holds.
type viewFile struct {
	View string `json:"view"`
}

// readView is the view that the file at path keeps. No path, no file, and a
// broken file keep the Task view.
func readView(path string) view {
	var f viewFile
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &f) != nil || f.View != viewKeys[viewProject] {
		return viewTask
	}
	return viewProject
}

type viewSavedMsg struct{ err error }

// saveView keeps the view in the view file, so that the next Board opens on
// it (PROD-BOARD-028).
func (m Model) saveView() tea.Cmd {
	path, f := m.opts.ViewFile, viewFile{View: viewKeys[m.view]}
	if path == "" {
		return nil
	}
	return func() tea.Msg { return viewSavedMsg{config.WriteJSON(path, f)} }
}

// word is the status word of a row in the Project view. The rows of a
// Project sort in the order of the words (PROD-BOARD-029).
type word int

const (
	wordNeedsYou word = iota
	wordWorking
	wordWaiting
	wordQA
	wordBlocked
	wordNext
	wordDone
)

var wordTexts = [...]string{"needs you", "working", "waiting", "QA", "blocked", "next", "done"}

func (w word) String() string { return wordTexts[w] }

// taskWord is the word of a Task row, by its group in the Task view and its
// Kind.
func taskWord(t scheduler.TaskView) word {
	switch {
	case inNeedsYou(t):
		return wordNeedsYou
	case t.Group == groupDone || t.Group == groupFollowUp:
		return wordDone
	case t.Kind == lifecycle.KindQA:
		return wordQA
	case t.Group == lifecycle.GroupWorking.String():
		return wordWorking
	}
	return wordWaiting
}

// issueWord is the word of an Issue row.
func issueWord(r issueRow) word {
	if len(r.Blockers) > 0 {
		return wordBlocked
	}
	return wordNext
}

// placement is where the rows go on the screen: the sections in screen
// order, the row IDs of each section in screen order, and the section of each
// row. setBoard makes it.
type placement struct {
	order []string
	rows  map[string][]string
	at    map[string]string
}

// place puts the row id last in section s.
func (p *placement) place(s, id string) {
	p.rows[s] = append(p.rows[s], id)
	p.at[id] = s
}

// taskPlacement puts each row in its group, the groups in the order of the
// [board] table, and the Task rows of a group before its Issue rows.
func (m Model) taskPlacement() placement {
	p := placement{order: m.lay.order, rows: map[string][]string{}, at: map[string]string{}}
	for _, t := range m.tasks {
		p.place(t.Group, t.ID)
	}
	for _, r := range m.issues {
		p.place(r.Group, r.ID)
	}
	return p
}

// projectPlacement puts each row that the Task view lists in the section of
// its Project, and each row with no Project in No Project, last. A row of a
// hidden group shows only under a filter, as in the Task view. The sections
// with more rows that need the user come first, then the names in any case.
// The rows of a section sort by their word, a Lead first among equals, and
// then in their order in the Task view (PROD-BOARD-029).
func (m Model) projectPlacement(tasks placement) placement {
	type row struct {
		id, project string
		w           word
		lead        bool
	}
	projects := m.rowProjects()
	of := map[string]row{}
	for _, t := range m.tasks {
		of[t.ID] = row{t.ID, projects[t.ID], taskWord(t), t.Kind == lifecycle.KindLead}
	}
	for _, r := range m.issues {
		of[r.ID] = row{r.ID, projects[r.ID], issueWord(r), false}
	}
	var rows []row
	for _, g := range tasks.order {
		if !m.listed(g) {
			continue
		}
		for _, id := range tasks.rows[g] {
			rows = append(rows, of[id])
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int {
		return cmp.Or(cmp.Compare(a.w, b.w), cmp.Compare(last(!a.lead), last(!b.lead)))
	})
	p := placement{rows: map[string][]string{}, at: map[string]string{}}
	needs := map[string]int{}
	for _, r := range rows {
		s := cmp.Or(r.project, noProject)
		p.place(s, r.id)
		if r.w == wordNeedsYou {
			needs[s]++
		}
	}
	p.order = slices.SortedFunc(maps.Keys(p.rows), func(a, b string) int {
		return cmp.Or(cmp.Compare(last(a == noProject), last(b == noProject)), cmp.Compare(needs[b], needs[a]), byName(a, b))
	})
	return p
}

// rowProjects maps the ID of each Task row and Issue row to the name of its
// Project. A Task with no Project of its own takes the Project of its Linear
// Issue, and a QA Task the Project of its build Task. A row with no Project
// maps to "" (PROD-BOARD-029).
func (m Model) rowProjects() map[string]string {
	projects := map[string]string{}
	names := m.mine.projectNames()
	for _, t := range m.tasks {
		project := cmp.Or(t.Project, names[t.ID])
		// A QA Task's ID is QA- and its build Task's ID.
		if build, ok := strings.CutPrefix(t.ID, "QA-"); ok && t.Kind == lifecycle.KindQA {
			project = cmp.Or(project, names[build])
		}
		projects[t.ID] = project
	}
	for _, r := range m.issues {
		if r.lin != nil && r.lin.Project != nil {
			projects[r.ID] = r.lin.Project.Name
		}
	}
	return projects
}

// last is 1 for true and 0 for false, so that a sort on it puts true last.
func last(b bool) int {
	if b {
		return 1
	}
	return 0
}

// byName orders names in any case, and then by case, so that the order is
// total.
func byName(a, b string) int {
	return cmp.Or(cmp.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
}

// rank is the place of group g in the order.
func (l sections) rank(g string) int { return slices.Index(l.order, g) }

// withClosed returns l with group g closed or open. A close gives the group
// its limit back. l stays as it was.
func (l sections) withClosed(g string, closed bool) sections {
	l.closed = maps.Clone(l.closed)
	l.closed[g] = closed
	if closed {
		l.full = maps.Clone(l.full)
		delete(l.full, g)
	}
	return l
}

// withFull returns l with group g showing every row. l stays as it was.
func (l sections) withFull(g string) sections {
	l.full = maps.Clone(l.full)
	l.full[g] = true
	return l
}

// withHidden returns l with group g hidden or shown. l stays as it was.
func (l sections) withHidden(g string, hidden bool) sections {
	l.hidden = maps.Clone(l.hidden)
	l.hidden[g] = hidden
	return l
}
