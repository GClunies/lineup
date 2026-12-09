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
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/scheduler"
)

// This file holds the group headings of the Board, its three views, and the
// layout of their sections.

const (
	groupNeedsYou = "Needs you"
	groupFollowUp = "Follow-up"
	groupDone     = "Done"
	// noProject is the section of the rows with no Project, in the Project
	// view and under each Repo line of the Repo view.
	noProject = "No Project"
	// noRepo is the Repo line of the Repo view above the rows with no Repo,
	// adHoc the name of the section of the ad hoc Tasks under each Repo line,
	// and repoSep the part of a section key between the Repo and the Project
	// (PROD-BOARD-039).
	noRepo  = "No Repo"
	adHoc   = "Ad hoc"
	repoSep = " › "
	// headingPrefix starts the selection key of a heading, repoPrefix the key
	// of a Repo line, and morePrefix the key of a more line. No Task or Issue
	// ID has any of them, so a Repo and a Project of one name keep apart keys.
	headingPrefix = "group:"
	repoPrefix    = "repo:"
	morePrefix    = "more:"
	// teamRows is the most rows that an open Team shows above its more line
	// (PROD-BOARD-024).
	teamRows = 10
)

// headingKey is the selection key of the heading of group g.
func headingKey(g string) string { return headingPrefix + g }

// headingName returns the group that a heading's selection key names.
func headingName(id string) (string, bool) { return strings.CutPrefix(id, headingPrefix) }

// repoKey is the selection key of the line of Repo r.
func repoKey(r string) string { return repoPrefix + r }

// adHocKey is the section of the ad hoc Tasks of Repo r in the Repo view. Its
// Project part is empty, which no other section has, so a Project with the
// name Ad hoc keeps a section of its own (PROD-BOARD-039).
func adHocKey(r string) string { return r + repoSep }

// repoName returns the Repo that a Repo line's selection key names.
func repoName(id string) (string, bool) { return strings.CutPrefix(id, repoPrefix) }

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

// view is how the Board groups its rows: the Task view by group, the
// Project view by Project, and the Repo view by Repo and then by Project
// (PROD-BOARD-028, PROD-BOARD-039).
type view int

const (
	viewTask view = iota
	viewProject
	viewRepo
)

// viewNames name the views in the header, and viewKeys in the view file.
var (
	viewNames = [...]string{viewTask: "Task view", viewProject: "Project view", viewRepo: "Repo view"}
	viewKeys  = [...]string{viewTask: "task", viewProject: "project", viewRepo: "repo"}
)

func (v view) String() string { return viewNames[v] }

// next is the view that v switches to (PROD-BOARD-028).
func (v view) next() view { return (v + 1) % view(len(viewNames)) }

// viewFile is what the view file holds.
type viewFile struct {
	View string `json:"view"`
}

// readView is the view that the file at path keeps. No path, no file, a
// broken file, and a file that names no view keep the Task view.
func readView(path string) view {
	var f viewFile
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &f) == nil {
		if i := slices.Index(viewKeys[:], f.View); i >= 0 {
			return view(i)
		}
	}
	return viewTask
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

// word is the status word of a row in the Project view and the Repo view.
// The rows of a section sort in the order of the words (PROD-BOARD-045).
type word int

const (
	wordNeedsYou word = iota
	wordWorking
	wordWaiting
	wordQA
	wordNext
	wordBlocked
	wordDone
)

var wordTexts = [...]string{wordNeedsYou: "needs you", wordWorking: "working", wordWaiting: "waiting", wordQA: "QA",
	wordNext: "next", wordBlocked: "blocked", wordDone: "done"}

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
// order, the row IDs of each section in screen order, the section of each
// row, the Repo line above each section of the Repo view, or "" for none
// (PROD-BOARD-039), and the row IDs that each section hides
// (PROD-BOARD-044). setBoard makes it.
type placement struct {
	order  []string
	rows   map[string][]string
	at     map[string]string
	repo   map[string]string
	hidden map[string][]string
}

// name is the name that the heading of section s shows. A section under a
// Repo line shows its Project only, or Ad hoc.
func (p placement) name(s string) string {
	if r := p.repo[s]; r != "" {
		return cmp.Or(strings.TrimPrefix(s, r+repoSep), adHoc)
	}
	return s
}

// repoRows is the count of the rows under the line of Repo r
// (PROD-BOARD-041).
func (p placement) repoRows(r string) int {
	n := 0
	for s, sr := range p.repo {
		if sr == r {
			n += len(p.rows[s])
		}
	}
	return n
}

// place puts the row id last in section s.
func (p *placement) place(s, id string) {
	p.rows[s] = append(p.rows[s], id)
	p.at[id] = s
}

// put puts the listed row r last in section s, or among the rows that s
// hides. A section whose rows are all hidden has no rows, so it does not
// show (PROD-BOARD-044).
func (p *placement) put(s string, r listedRow) {
	if r.hidden {
		p.hidden[s] = append(p.hidden[s], r.id)
		return
	}
	p.place(s, r.id)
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

// listedRow is a row that the Task view lists, as the Project view and the
// Repo view place it. issue is the Issue row behind it, and nil for a Task
// row. stage is the Stage of a Task row, past every Stage for a key that does
// not parse, and the same for each Issue row. A hidden row is a done row while
// Done is hidden: its section counts it but does not show it (PROD-BOARD-044).
type listedRow struct {
	id, project, repo   string
	w                   word
	stage               lifecycle.Stage
	issue               *issueRow
	lead, adHoc, hidden bool
}

// listedRows are the rows that the Task view lists, and the rows of a hidden
// Done. A row of any other hidden group shows only under a filter, as in the
// Task view. While Done is hidden, each row with the word done is hidden,
// those of Follow-up too, and under a filter the matches show
// (PROD-BOARD-044). The rows sort by their word (PROD-BOARD-045). Among the
// Task rows of one word, a Lead comes first, then the order of the Stages in
// the lifecycle (PROD-BOARD-046). The Issue rows of one word sort in the order
// of the work (PROD-BOARD-045). Rows that tie keep their order in the Task
// view.
func (m Model) listedRows(tasks placement) []listedRow {
	projects := m.rowProjects()
	of := map[string]listedRow{}
	for _, t := range m.tasks {
		of[t.ID] = listedRow{id: t.ID, project: projects[t.ID], repo: t.Repo, w: taskWord(t), stage: stageOf(t), lead: t.Kind == lifecycle.KindLead, adHoc: t.AdHoc}
	}
	for i, r := range m.issues {
		of[r.ID] = listedRow{id: r.ID, project: projects[r.ID], repo: r.Repo, w: issueWord(r), issue: &m.issues[i]}
	}
	hideDone := !m.listed(groupDone)
	var rows []listedRow
	for _, g := range tasks.order {
		if g != groupDone && !m.listed(g) {
			continue
		}
		for _, id := range tasks.rows[g] {
			r := of[id]
			r.hidden = hideDone && r.w == wordDone
			rows = append(rows, r)
		}
	}
	slices.SortStableFunc(rows, func(a, b listedRow) int {
		return cmp.Or(cmp.Compare(a.w, b.w), cmp.Compare(last(!a.lead), last(!b.lead)), cmp.Compare(a.stage, b.stage), byWork(a.issue, b.issue))
	})
	return rows
}

// stageOf is the Stage of the Task row t, past every Stage for a key that
// does not parse.
func stageOf(t scheduler.TaskView) lifecycle.Stage {
	st, err := lifecycle.ParseStage(t.StageKey)
	if err != nil {
		return lifecycle.Stage(len(lifecycle.Stages()))
	}
	return st
}

// byLifecycle orders the Task rows a and b of one group of the Task view: a
// Lead first, then the order of their Stages in the lifecycle
// (PROD-BOARD-046).
func byLifecycle(a, b scheduler.TaskView) int {
	return cmp.Or(cmp.Compare(last(a.Kind != lifecycle.KindLead), last(b.Kind != lifecycle.KindLead)), cmp.Compare(stageOf(a), stageOf(b)))
}

// byWork orders the Issue rows a and b in the order of the work: a lower
// dependency level first, so that a row shows above each row that it blocks,
// then priority, and then natural ID. The URL only makes the order total. A
// Task row ties (PROD-BOARD-045).
func byWork(a, b *issueRow) int {
	if a == nil || b == nil {
		return 0
	}
	return cmp.Or(
		cmp.Compare(a.Level, b.Level),
		cmp.Compare(linear.PriorityRank(a.Priority), linear.PriorityRank(b.Priority)),
		natural(a.ID, b.ID),
		strings.Compare(a.URL, b.URL),
	)
}

// projectPlacement puts each listed row in the section of its Project, and
// each row with no Project in No Project (PROD-BOARD-029).
func (m Model) projectPlacement(tasks placement) placement {
	p := placement{rows: map[string][]string{}, at: map[string]string{}, hidden: map[string][]string{}}
	needs := map[string]int{}
	for _, r := range m.listedRows(tasks) {
		s := cmp.Or(r.project, noProject)
		p.put(s, r)
		if r.w == wordNeedsYou {
			needs[s]++
		}
	}
	p.order = slices.SortedFunc(maps.Keys(p.rows), func(a, b string) int { return byProject(a, b, needs[a], needs[b]) })
	return p
}

// repoPlacement puts each listed row under the line of its Repo, or of No
// Repo: an ad hoc row in the Ad hoc section of that Repo, and any other row in
// the section of its Project there. The Repos of repo_order come first in its
// order, the other Repos follow by name, and No Repo comes after them. The
// sections of a Repo sort as in the Project view, and Ad hoc comes last
// (PROD-BOARD-039, PROD-BOARD-040).
func (m Model) repoPlacement(tasks placement) placement {
	p := placement{rows: map[string][]string{}, at: map[string]string{}, repo: map[string]string{}, hidden: map[string][]string{}}
	needs := map[string]int{}
	for _, r := range m.listedRows(tasks) {
		repo := cmp.Or(r.repo, noRepo)
		s := adHocKey(repo)
		if !r.adHoc {
			s = repo + repoSep + cmp.Or(r.project, noProject)
		}
		p.repo[s] = repo
		p.put(s, r)
		if r.w == wordNeedsYou {
			needs[s]++
		}
	}
	listed := m.opts.Board.RepoOrder
	rank := func(r string) int {
		if i := slices.Index(listed, r); i >= 0 {
			return i
		}
		return len(listed)
	}
	p.order = slices.SortedFunc(maps.Keys(p.rows), func(a, b string) int {
		ra, rb := p.repo[a], p.repo[b]
		return cmp.Or(cmp.Compare(last(ra == noRepo), last(rb == noRepo)), cmp.Compare(rank(ra), rank(rb)), byName(ra, rb),
			cmp.Compare(last(a == adHocKey(ra)), last(b == adHocKey(rb))), byProject(p.name(a), p.name(b), needs[a], needs[b]))
	})
	return p
}

// byProject orders the sections of the Projects a and b, with na and nb rows
// that need the user. No Project comes last, and a section with more rows
// that need the user comes first, then the names in any case
// (PROD-BOARD-029).
func byProject(a, b string, na, nb int) int {
	return cmp.Or(cmp.Compare(last(a == noProject), last(b == noProject)), cmp.Compare(nb, na), byName(a, b))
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
