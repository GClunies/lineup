package board

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// This file holds the start that s opens on an Issue row, or on the rows
// that space marks: the skill picker, then the Repo picker when an Issue has
// no Repo mapping or fits more than one Repo, then the add, which starts the
// Task.

const (
	// noSkill is the first row of the skill picker.
	noSkill   = "just go"
	noMapping = "no Repo mapping"
)

// starter is the state of the skill picker and the Repo picker.
type starter struct {
	skillIn textinput.Model
	skCur   int
	rows    []issueRow // the Issue rows that the skill picker starts
	repoIn  textinput.Model
	repoCur int
	repos   []string
	// queue holds each start that waits on the Repo picker, in turn. The
	// Repo picker is about the first.
	queue []needRepoMsg
}

// launch is the add of one Issue row. The Repo picker and the threshold
// question carry it forward, with its skill.
type launch struct {
	row issueRow
	add scheduler.Request
}

func newLaunch(r issueRow, skill string) launch {
	l := launch{row: r, add: scheduler.Request{Op: "add", Issue: r.ID, Kind: r.Kind}}
	if skill != "" {
		l.add.Set = map[string]string{"skill": skill}
	}
	return l
}

func newStarter() starter {
	si := textinput.New()
	si.Prompt = "skill: "
	ri := textinput.New()
	ri.Prompt = "repo: "
	for _, x := range []*textinput.Model{&si, &ri} {
		x.Cursor.SetMode(cursor.CursorStatic)
	}
	return starter{skillIn: si, repoIn: ri}
}

type (
	needRepoMsg struct {
		launch launch
		// repos are the Repos to pick from. nil lists every Repo of the
		// row's Kind.
		repos []string
	}
	reposMsg struct{ repos []string }
	// notSetUpMsg names a Repo with no [repos."owner/repo"] table, by its
	// key, and the Issue that it did not start.
	notSetUpMsg struct{ issue, repo string }
	// batchMsg holds what the start of each launch of a batch returned, in
	// Board order.
	batchMsg []tea.Msg
)

// pickSkill opens the skill picker for the Issue rows: the selected row, or
// the marked rows (PROD-BOARD-016).
func (m Model) pickSkill(rows []issueRow) (tea.Model, tea.Cmd) {
	m.mode, m.st.rows = modeSkill, rows
	m.st.skCur = 0
	m.st.skillIn.SetValue("")
	return m, m.st.skillIn.Focus()
}

func (m Model) skillKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := &m.st
	rows := skillRows(st.skillIn.Value(), m.opts.StartSkills)
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.mode = modeNormal
		st.skillIn.Blur()
		m.setStatus("start cancelled", false)
	case "down", "ctrl+n":
		st.skCur = min(st.skCur+1, len(rows)-1)
	case "up", "ctrl+p":
		st.skCur = max(st.skCur-1, 0)
	case "enter":
		m.mode = modeNormal
		st.skillIn.Blur()
		return m.startRows(rows[st.skCur])
	default:
		var cmd tea.Cmd
		st.skillIn, cmd = st.skillIn.Update(msg)
		st.skCur = 0
		return m, cmd
	}
	return m, nil
}

func (m Model) repoKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := &m.st
	vis := rank(st.repoIn.Value(), repoLabels(st.repos))
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.setStatus("start "+st.queue[0].launch.row.ID+" cancelled", false)
		return m.nextRepo()
	case "down", "ctrl+n":
		st.repoCur = max(min(st.repoCur+1, len(vis)-1), 0)
	case "up", "ctrl+p":
		st.repoCur = max(st.repoCur-1, 0)
	case "enter":
		if st.repoCur >= len(vis) {
			return m, nil
		}
		l := st.queue[0].launch
		l.add.Repo = st.repos[vis[st.repoCur]]
		tr, start := m.tracker(l.row), m.startTask(l)
		m2, next := m.nextRepo()
		return m2, tea.Batch(func() tea.Msg {
			if err := tr.rememberRepo(l.add.Repo); err != nil {
				return opMsg{label: "remember Repo", task: l.row.ID, err: err}
			}
			return start()
		}, next)
	default:
		var cmd tea.Cmd
		st.repoIn, cmd = st.repoIn.Update(msg)
		st.repoCur = 0
		return m, cmd
	}
	return m, nil
}

// startRows starts the skill picker's rows with the skill. One row sends its
// add, and the Scheduler judges the threshold. Several rows ask first, once,
// when they would take the build count past its threshold, because a no must
// start none of them (PROD-BOARD-032).
func (m Model) startRows(skill string) (tea.Model, tea.Cmd) {
	ls := make([]launch, len(m.st.rows))
	for i, r := range m.st.rows {
		ls[i] = newLaunch(r, skill)
	}
	b := m.board.Threshold(lifecycle.ThresholdBuild)
	if len(ls) > 1 && b.Threshold > 0 && b.Count+len(ls) > b.Threshold {
		// Count is the count before the last start, so the question names
		// the count after every start.
		m.mode, m.pending = modeThreshold, ls
		m.pendingOver = &lifecycle.OverThresholdError{Kind: lifecycle.ThresholdBuild, Count: b.Count + len(ls) - 1, Threshold: b.Threshold}
		return m.withPromptMenu(), nil
	}
	return m.send(ls)
}

// send starts the launches, and the marks clear. Several launches send their
// adds one after the other, in Board order, so that no two adds race, and
// return one batchMsg.
func (m Model) send(ls []launch) (Model, tea.Cmd) {
	m.marked = map[string]bool{}
	starts := make([]tea.Cmd, len(ls))
	for i, l := range ls {
		starts[i] = m.startTask(l)
	}
	if len(starts) == 1 {
		return m, starts[0]
	}
	return m, func() tea.Msg {
		b := make(batchMsg, len(starts))
		for i, start := range starts {
			b[i] = start()
		}
		return b
	}
}

// afterBatch reports the starts of a batch in one status line, and the Issue
// rows load again when one started. Then the Repo picker opens for each Issue
// that needs a Repo, in turn (PROD-BOARD-033).
func (m Model) afterBatch(b batchMsg) (Model, tea.Cmd) {
	var ok, failed []string
	var note string
	var needs []needRepoMsg
	for _, msg := range b {
		switch msg := msg.(type) {
		case opMsg:
			if msg.err != nil {
				failed = append(failed, msg.task+": "+msg.err.Error())
			} else {
				ok, note = append(ok, msg.task), msg.note
			}
		case notSetUpMsg:
			failed = append(failed, msg.issue+": "+msg.repo+" is not set up")
		case needRepoMsg:
			needs = append(needs, msg)
		}
	}
	parts := failed
	if len(ok) > 0 {
		started := strings.Join(ok, ", ") + " ok"
		if note != "" {
			started += " · " + note
		}
		parts = append([]string{started}, failed...)
	}
	if len(parts) > 0 {
		m.setStatus("start "+strings.Join(parts, "; "), len(failed) > 0)
	}
	var load tea.Cmd
	if len(ok) > 0 {
		load = m.loadMine()
	}
	m, open := m.queueRepo(needs...)
	return m, tea.Batch(load, open)
}

// startTask sends the add of the launch, which starts the Task. An empty
// Repo lets the Scheduler choose. Without a mapping, the Repo picker opens. A
// Repo that is not set up starts nothing. Its opMsg keeps the launch, so that
// the threshold question can send it again.
func (m Model) startTask(l launch) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		var v scheduler.TaskView
		err := c.Do(l.add, &v)
		msg := opMsg{label: "start", task: firstNonEmpty(v.ID, l.row.ID), note: l.add.Set["skill"], start: l, err: err}
		if err != nil {
			if _, key, ok := strings.Cut(err.Error(), scheduler.ErrNotSetUp.Error()+": "); ok {
				return notSetUpMsg{issue: l.row.ID, repo: key}
			}
		}
		var ask *scheduler.RepoAsk
		switch {
		case l.add.Repo != "" || err == nil:
		case errors.As(err, &ask):
			return needRepoMsg{launch: l, repos: ask.Repos}
		case strings.Contains(err.Error(), noMapping):
			return needRepoMsg{launch: l}
		}
		return msg
	}
}

// markedRows are the marked Issue rows, in Board order. They come from every
// Issue row, so the filter hides none, and a row that a Task now holds drops
// out (PROD-BOARD-031).
func (m Model) markedRows() []issueRow {
	if len(m.marked) == 0 {
		return nil
	}
	return slices.DeleteFunc(m.issueRows(m.board.Tasks), func(r issueRow) bool { return !m.marked[r.ID] })
}

func (m Model) loadRepos(kind string) tea.Cmd {
	f := m.opts.Repos
	return func() tea.Msg { return reposMsg{repos: f(kind)} }
}

// queueRepo adds the starts to the Repo picker's queue, and opens the picker
// on the first unless it is open.
func (m Model) queueRepo(needs ...needRepoMsg) (Model, tea.Cmd) {
	m.st.queue = append(m.st.queue, needs...)
	if m.mode == modeRepo || len(m.st.queue) == 0 {
		return m, nil
	}
	return m.openRepo()
}

// nextRepo closes the Repo picker on its Issue, and opens it on the next
// start in the queue.
func (m Model) nextRepo() (Model, tea.Cmd) {
	m.st.queue = m.st.queue[1:]
	if len(m.st.queue) > 0 {
		return m.openRepo()
	}
	m.mode = modeNormal
	m.st.repoIn.Blur()
	return m, nil
}

func (m Model) openRepo() (Model, tea.Cmd) {
	next := m.st.queue[0]
	m.mode = modeRepo
	m.st.repoIn.SetValue("")
	m.st.repoCur, m.st.repos = 0, next.repos
	if next.repos != nil {
		return m, m.st.repoIn.Focus()
	}
	return m, tea.Batch(m.loadRepos(next.launch.row.Kind), m.st.repoIn.Focus())
}

// startMsg handles the messages of the start. ok is false for any other message.
func (m Model) startMsg(msg tea.Msg) (Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case needRepoMsg:
		m2, cmd := m.queueRepo(msg)
		return m2, cmd, true
	case reposMsg:
		m.st.repos, m.st.repoCur = msg.repos, 0
		return m, nil, true
	case notSetUpMsg:
		m.setStatus(msg.repo+" is not set up. Ask the Orchestrator to set it up", true)
		return m, nil, true
	case batchMsg:
		m2, cmd := m.afterBatch(msg)
		return m2, cmd, true
	}
	return m, nil, false
}

// skillRows lists the skill picker's rows for the typed text. An empty row
// starts with no skill. Typed text filters the listed skills, and a name that
// is not listed becomes its own row.
func skillRows(typed string, listed []string) []string {
	q := strings.TrimPrefix(strings.TrimSpace(typed), "/")
	if q == "" {
		return append([]string{""}, listed...)
	}
	var rows []string
	for _, i := range rank(q, listed) {
		rows = append(rows, listed[i])
	}
	if !slices.Contains(listed, q) {
		rows = append(rows, q)
	}
	return rows
}

func repoLabels(repos []string) []string {
	home, _ := os.UserHomeDir()
	out := make([]string, len(repos))
	for i, r := range repos {
		out[i] = strings.Replace(r, home, "~", 1)
	}
	return out
}

func (m Model) skillPicker() string {
	st := m.st
	what := st.rows[0].ID
	if len(st.rows) > 1 {
		what = fmt.Sprintf("%d Issues", len(st.rows))
	}
	lines := []string{" " + headRow.Render("Which skill for "+what+"?") + "  " + st.skillIn.View()}
	for i, s := range skillRows(st.skillIn.Value(), m.opts.StartSkills) {
		if s == "" {
			s = noSkill
		}
		lines = append(lines, m.row(i == st.skCur, s))
	}
	return strings.Join(lines, "\n")
}

func (m Model) repoPicker() string {
	st := m.st
	lines := []string{" " + headRow.Render("Which Repo for "+st.queue[0].launch.row.ID+"?") + "  " + st.repoIn.View()}
	labels := repoLabels(st.repos)
	for i, v := range rank(st.repoIn.Value(), labels) {
		lines = append(lines, m.row(i == st.repoCur, labels[v]))
	}
	if len(st.repos) == 0 {
		lines = append(lines, dim.Render(" no git checkouts: add the folder that holds them to roots in the config"))
	}
	return strings.Join(lines, "\n")
}
