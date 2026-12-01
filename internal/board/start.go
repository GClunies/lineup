package board

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gclunies/lineup/internal/scheduler"
)

// This file holds the start that s opens on an Issue row: the skill picker,
// then the Repo picker when the Issue has no Repo mapping or fits more than
// one Repo, then the add, which starts the Task.

const (
	// noSkill is the first row of the skill picker.
	noSkill   = "just go"
	noMapping = "no Repo mapping"
)

// starter is the state of the skill picker and the Repo picker. The Model's
// pick is the Issue row that they start.
type starter struct {
	skillIn textinput.Model
	skCur   int
	skill   string // the skill chosen for the start that waits on the Repo picker
	repoIn  textinput.Model
	repoCur int
	repos   []string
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
		row   issueRow
		skill string
		// repos are the Repos to pick from. nil lists every Repo of the
		// row's Kind.
		repos []string
	}
	reposMsg struct{ repos []string }
	// notSetUpMsg names a Repo with no [repos."owner/repo"] table, by its key.
	notSetUpMsg string
)

// startRow opens the skill picker for an Issue row.
func (m Model) startRow(r issueRow) (tea.Model, tea.Cmd) {
	m.mode, m.pick = modeSkill, r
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
		return m, m.startTask(m.pick, "", rows[st.skCur])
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
		m.mode = modeNormal
		st.repoIn.Blur()
		m.setStatus("start cancelled", false)
	case "down", "ctrl+n":
		st.repoCur = max(min(st.repoCur+1, len(vis)-1), 0)
	case "up", "ctrl+p":
		st.repoCur = max(st.repoCur-1, 0)
	case "enter":
		if st.repoCur >= len(vis) {
			return m, nil
		}
		r, repo := m.pick, st.repos[vis[st.repoCur]]
		m.mode = modeNormal
		st.repoIn.Blur()
		tr, start := m.tracker(r), m.startTask(r, repo, st.skill)
		return m, func() tea.Msg {
			if err := tr.rememberRepo(repo); err != nil {
				return opMsg{label: "remember Repo", task: r.ID, err: err}
			}
			return start()
		}
	default:
		var cmd tea.Cmd
		st.repoIn, cmd = st.repoIn.Update(msg)
		st.repoCur = 0
		return m, cmd
	}
	return m, nil
}

// startTask adds the Issue as a Task with its skill, if any, and the add
// starts the Task. An empty repo lets the Scheduler choose. Without a mapping,
// the Repo picker opens. A Repo that is not set up starts nothing.
func (m Model) startTask(r issueRow, repo, skill string) tea.Cmd {
	req := scheduler.Request{Op: "add", Issue: r.ID, Kind: r.Kind, Repo: repo}
	if skill != "" {
		req.Set = map[string]string{"skill": skill}
	}
	start, need := m.add(req), needRepoMsg{row: r, skill: skill}
	return func() tea.Msg {
		msg := start().(opMsg)
		if msg.err != nil {
			if _, key, ok := strings.Cut(msg.err.Error(), scheduler.ErrNotSetUp.Error()+": "); ok {
				return notSetUpMsg(key)
			}
		}
		var ask *scheduler.RepoAsk
		switch {
		case repo != "" || msg.err == nil:
		case errors.As(msg.err, &ask):
			need.repos = ask.Repos
			return need
		case strings.Contains(msg.err.Error(), noMapping):
			return need
		}
		return msg
	}
}

// add sends the add of a start. Its opMsg keeps the add, so that the
// threshold question can send it again.
func (m Model) add(req scheduler.Request) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		var v scheduler.TaskView
		err := c.Do(req, &v)
		return opMsg{label: "start", task: firstNonEmpty(v.ID, req.Issue), note: req.Set["skill"], add: req, err: err}
	}
}

func (m Model) loadRepos() tea.Cmd {
	f, kind := m.opts.Repos, m.pick.Kind
	return func() tea.Msg { return reposMsg{repos: f(kind)} }
}

// startMsg handles the messages of the start. ok is false for any other message.
func (m Model) startMsg(msg tea.Msg) (Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case needRepoMsg:
		m.mode, m.pick, m.st.skill = modeRepo, msg.row, msg.skill
		m.st.repoIn.SetValue("")
		m.st.repoCur, m.st.repos = 0, msg.repos
		if msg.repos != nil {
			return m, m.st.repoIn.Focus(), true
		}
		return m, tea.Batch(m.loadRepos(), m.st.repoIn.Focus()), true
	case reposMsg:
		m.st.repos, m.st.repoCur = msg.repos, 0
		return m, nil, true
	case notSetUpMsg:
		m.setStatus(string(msg)+" is not set up. Ask the Orchestrator to set it up", true)
		return m, nil, true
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
	lines := []string{" " + headRow.Render("Which skill for "+m.pick.ID+"?") + "  " + st.skillIn.View()}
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
	lines := []string{" " + headRow.Render("Which Repo for "+m.pick.ID+"?") + "  " + st.repoIn.View()}
	labels := repoLabels(st.repos)
	for i, v := range rank(st.repoIn.Value(), labels) {
		lines = append(lines, m.row(i == st.repoCur, labels[v]))
	}
	if len(st.repos) == 0 {
		lines = append(lines, dim.Render(" no git checkouts: add the folder that holds them to roots in the config"))
	}
	return strings.Join(lines, "\n")
}
