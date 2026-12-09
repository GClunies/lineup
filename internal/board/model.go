// Package board is the terminal Board: a bubbletea view of the Scheduler's
// BoardView. It never writes the store. Every socket call runs in a tea.Cmd.
package board

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/markdown"
	"github.com/gclunies/lineup/internal/scheduler"
)

// Client is the part of scheduler.Client that the Board uses.
type Client interface {
	Do(req scheduler.Request, out any) error
	Watch(f func(scheduler.BoardView) bool) error
}

// Options are the hooks that the caller wires in.
type Options struct {
	// StartSkills are the skills that the skill picker offers when shift+enter
	// starts a Task from an Issue row. Empty offers only "just go".
	StartSkills []string
	// Notify shows one line as a desktop toast. It fires when a build Task
	// reaches Ready to land or Done, and for the free slot hint
	// (PROD-BOARD-019). Any other build Task in Needs you gets no toast,
	// because Status reports it. A review Task gives no alert.
	Notify func(text string)
	// Status reports how many build Tasks, QA Tasks, and Leads are in Needs
	// you (PROD-BOARD-018). It fires once at start. It fires again when the
	// set of those Tasks changes: a Task joins or leaves the group, or a Task
	// in it changes its Stage or its flag. Init and Update call it, so the
	// reports keep the order of the views. It must not block. A nil Status
	// reports nothing.
	Status func(n int)
	// Open opens a URL. The default runs `open`.
	Open func(url string) error
	// Client replaces the socket client, for tests.
	Client Client
	// Now is the clock. Nil uses time.Now.
	Now func() time.Time
	// Linear holds the calls to Linear. Tests replace them.
	Linear Linear
	// GitHub holds the calls to GitHub for the GitHub Issue rows.
	GitHub GitHub
	// Repos lists the checkouts that the Repo picker offers for an Issue of the
	// Kind: the checkouts whose Tracker is the Kind.
	Repos func(kind string) []string
	// LocalIssues is the Local Tracker folder that the work view reads,
	// whatever local_tracker says. Empty reads no local Issues.
	LocalIssues string
	// Teams are the Linear team keys whose unassigned Issues show in Team.
	// Empty reads none.
	Teams []string
	// TeamRepos lists the Repo keys, owner/repo, whose teams list holds the
	// Linear team key. Nil lists none.
	TeamRepos func(teamKey string) []string
	// RepoRoutes reads the Repo that the user picked for each Linear Project
	// and the Repos whose Tracker is Linear. The Board reads it with the
	// Issue rows and after a pick in its Repo picker. Nil reads none.
	RepoRoutes func() (RepoRoutes, error)
	// LocalPrefixes are the Repo prefixes of the Local Issues, besides local.
	LocalPrefixes []string
	// Destinations is destinations.json in the state folder. It keeps the
	// last Destinations that the user picked. Empty keeps them for this run.
	Destinations string
	// ViewFile is board-view.json in the state folder. It keeps the view that
	// v picked across restarts (PROD-BOARD-028). Empty keeps it for this run.
	ViewFile string
	// Board is the layout of the sections. The zero value is the default.
	Board config.Board
	// ConfigErr is a problem with the config file. The Board shows it on its
	// own line until it quits, whatever other status shows.
	ConfigErr string
	// Preview is the Rex layer that p opens over the Board's tab. Nil means
	// that the Board runs outside Rex and has no preview (PROD-BOARD-038).
	Preview Preview
}

type mode int

const (
	modeNormal mode = iota
	modeConfirm
	modeThreshold // the start anyway question of an add past a threshold
	modeHelp
	modeBox    // the capture box
	modeDests  // the capture box's Destination list
	modeSkill  // the skill picker that shift+enter opens on an Issue row
	modeRepo   // the Repo picker, when the Issue has no Repo mapping
	modeStatus // the status list that s opens on an Issue row
	modeFilter // typing the work view's filter
)

type (
	boardMsg  scheduler.BoardView
	onlineMsg bool
	opMsg     struct {
		label, task string
		note        string // follows "ok" in the status line
		err         error
		// start is the launch of a start, which the threshold question sends
		// again.
		start launch
	}
	previewMsg struct{ err error }
	detailMsg  struct {
		gen  int
		text string
	}
)

// Model is the state of the Board, as a bubbletea model. Update returns a
// new Model for each message, and View paints it. New builds one.
type Model struct {
	opts   Options
	client Client

	board   scheduler.BoardView
	tasks   []scheduler.TaskView // the Task rows, in group order
	issues  []issueRow           // the Issue rows of the work view, in group order
	sel     string               // the ID of the selected Task or Issue row, or a heading's key
	view    view                 // the view that shows
	lay     sections             // the Task view's order of the groups, and which are closed or hidden
	proj    sections             // the closed sections of the Project view and the Repo view
	place   placement            // where the rows of the view go on the screen
	online  bool
	status  string
	statusE bool

	mode          mode
	pending       []launch // the starts that the threshold question is about
	pendingOver   *lifecycle.OverThresholdError
	pendingReq    scheduler.Request // the request that a yes to the y/n question sends
	pendingAsk    string            // what the y/n question asks, as in close ENG-601
	width, height int

	menu  menu // the actions that a tap on a row opens; empty when closed
	mouse bool // the last input was the mouse, so a prompt opens as a menu

	preview string // the Task whose Worker the preview layer shows, or "" when it is closed

	detail    bool
	detailGen int
	vp        viewport.Model
	md        *markdown.Renderer // renders an Issue's description in the detail pane

	lin        linearClients
	mine       mine
	box        captureBox
	dests      destinations
	st         starter
	pick       issueRow        // the Issue row that the status list is about
	marked     map[string]bool // the IDs of the marked Issue rows (PROD-BOARD-031)
	repoClosed map[string]bool // the Repos that are closed for this run, apart from the sections under them (PROD-BOARD-041)
	sl         statusList
	filter     textinput.Model // the work view's filter
	unfiltered string          // the selection when the filter opened
	want       string          // the row to select once it loads, such as a new local Issue

	alerted  map[string]string // Task ID to the Attention that last toasted
	reported map[string]string // Task ID to the Attention of each build Task, QA Task, and Lead in Needs you that the last Status report counted
}

// New builds a Model that paints from the given view.
func New(v scheduler.BoardView, opts Options) Model {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Open == nil {
		opts.Open = func(u string) error { return exec.Command("open", u).Start() }
	}
	if opts.Repos == nil {
		opts.Repos = func(string) []string { return nil }
	}
	m := Model{opts: opts, client: opts.Client, width: 100, height: 30, vp: newDetailPane(), md: markdown.New(true), marked: map[string]bool{}, repoClosed: map[string]bool{}}
	m.lin = newLinearClients(opts.Linear)
	m.st = starter{skillIn: newInput("skill: "), repoIn: newInput("repo: ")}
	m.filter = newInput("/ ")
	m.mine = mine{lin: map[string][]linear.Issue{}, team: map[string][]linear.Issue{}, wss: map[string]linear.Workspace{}, fresh: map[string]bool{}}
	m.box = captureBox{title: newInput("new issue: "), filter: newInput("> ")}
	m.box.title.CharLimit = 250
	m.lay = newSections(opts.Board)
	m.proj = sections{closed: map[string]bool{}}
	m.view = readView(opts.ViewFile)
	m.dests = destinations{linear: map[string][]destination{}, errs: map[string]string{}}
	m.setBoard(v)
	m.alerted = map[string]string{}
	scheduler.Alerts(m.alerted, v) // what is on the Board now is not news
	m.reported = needsYouNow(v)    // Init reports it
	return m
}

func (m *Model) setBoard(v scheduler.BoardView) {
	m.board = v
	m.tasks = nil
	own := slices.DeleteFunc(slices.Clone(v.Tasks), func(t scheduler.TaskView) bool { return !onBoard(t) })
	// Follow-up holds only build Task rows: open is keyed by Issue ID, which
	// is a build Task's own ID, and a QA Task's ID adds QA- (PROD-BOARD-002).
	open := m.mine.openStates()
	for i, t := range own {
		if st, ok := open[t.ID]; ok && t.StageKey == lifecycle.Done.Key() {
			own[i].Group, own[i].Note = groupFollowUp, st
		}
	}
	for _, g := range m.lay.order {
		start := len(m.tasks)
		for _, t := range own {
			if t.Group == g {
				m.tasks = append(m.tasks, t)
			}
		}
		if g == lifecycle.GroupWorking.String() || g == lifecycle.GroupWaiting.String() {
			slices.SortStableFunc(m.tasks[start:], byLifecycle)
		}
	}
	m.issues = m.issueRows(v.Tasks)
	if q := m.query(); q != "" {
		m.tasks = matching(q, m.tasks, func(t scheduler.TaskView) string { return t.ID + "  " + t.Title })
		m.issues = matching(q, m.issues, func(r issueRow) string { return r.ID + "  " + r.Title })
	}
	m.place = m.taskPlacement()
	switch m.view {
	case viewProject:
		m.place = m.projectPlacement(m.place)
	case viewRepo:
		m.place = m.repoPlacement(m.place)
	}
	m.keepSelection()
}

// keepSelection picks a new selection when the old one is not on the screen.
// The row to select opens its section and its Repo when it lands there, as a
// new local Issue does after a capture (PROD-BOARD-005, PROD-BOARD-041).
func (m *Model) keepSelection() {
	if s := m.place.at[m.want]; s != "" {
		*m.secs() = m.secs().withClosed(s, false)
		m.closeRepo(m.place.repo[s], false)
	}
	ids := m.rowIDs()
	if m.want != "" && slices.Contains(ids, m.want) {
		m.sel, m.want = m.want, ""
	}
	if !slices.Contains(ids, m.sel) && len(ids) > 0 {
		m.sel = m.fallback(ids)
	}
}

// fallback picks the selection when the old one is gone. A row that a closed
// Repo now hides selects that Repo's line (PROD-BOARD-041). A row that a
// closed group now hides selects that group's heading, and a row that the
// limit of an open group now hides selects its more line (PROD-BOARD-005).
// Any other loss selects the first Task or Issue row, or else the first
// heading or Repo line.
func (m Model) fallback(ids []string) string {
	if g := m.place.at[m.sel]; g != "" {
		if r := m.place.repo[g]; !m.repoOpen(r) {
			return repoKey(r)
		}
		if m.shown(g) && !m.open(g) {
			return headingKey(g)
		}
		if slices.Contains(ids, moreKey(g)) {
			return moreKey(g)
		}
	}
	for _, id := range ids {
		if m.place.at[id] != "" {
			return id
		}
	}
	return ids[0]
}

// secs is the state of the sections of the view that shows. The Task view
// keeps its own, and the Project view and the Repo view share theirs, so a
// Project named Done never closes the Task view's Done.
func (m *Model) secs() *sections {
	if m.view != viewTask {
		return &m.proj
	}
	return &m.lay
}

// open reports whether the group shows its rows. Under a filter every
// group with a match shows them.
func (m Model) open(g string) bool { return m.query() != "" || !m.secs().closed[g] }

// shown reports whether the group shows at all. Under a filter every group
// with a match shows, a hidden one too.
func (m Model) shown(g string) bool { return m.query() != "" || !m.secs().hidden[g] }

// repoOpen reports whether Repo r shows its sections. Under a filter every
// Repo with a match shows them (PROD-BOARD-015).
func (m Model) repoOpen(r string) bool { return m.query() != "" || !m.repoClosed[r] }

// listed reports whether the rows of the Task view's group g are on the
// Board, in either view. A hidden group lists its rows only under a filter.
func (m Model) listed(g string) bool { return m.query() != "" || !m.lay.hidden[g] }

// limit is how many of the n rows of open group g show. An open Team of the
// Task view shows at most teamRows until the user asks for every row, and the
// filter shows every match (PROD-BOARD-024).
func (m Model) limit(g string, n int) int {
	if m.view == viewTask && g == groupTeam && !m.lay.full[g] && m.query() == "" {
		return min(n, teamRows)
	}
	return n
}

// rowIDs lists the selection stops in screen order. A Repo of the Repo view
// has its line above its first section, and a closed Repo hides its sections
// (PROD-BOARD-041). Each shown group with a row has its heading, except the
// Task view's Needs you, and then its rows when it is open, up to its limit
// and then its more line (PROD-BOARD-013). Under a filter the stops are the
// matching rows only.
func (m Model) rowIDs() []string {
	var ids []string
	repo := ""
	for _, g := range m.place.order {
		rows := m.place.rows[g]
		if len(rows) == 0 || !m.shown(g) {
			continue
		}
		r := m.place.repo[g]
		if r != "" && r != repo && m.query() == "" {
			ids = append(ids, repoKey(r))
		}
		repo = r
		if !m.repoOpen(r) {
			continue
		}
		if (m.view != viewTask || g != groupNeedsYou) && m.query() == "" {
			ids = append(ids, headingKey(g))
		}
		if m.open(g) {
			k := m.limit(g, len(rows))
			ids = append(ids, rows[:k]...)
			if k < len(rows) {
				ids = append(ids, moreKey(g))
			}
		}
	}
	return ids
}

// toggleGroup opens the group if it is closed, and closes it if it is open.
func (m Model) toggleGroup(g string) Model {
	s := m.secs()
	*s = s.withClosed(g, m.open(g))
	return m
}

// toggleRepo opens Repo r if it is closed, and closes it if it is open, for
// this run only (PROD-BOARD-041).
func (m Model) toggleRepo(r string) Model {
	m.closeRepo(r, m.repoOpen(r))
	return m
}

// closeRepo closes or opens Repo r. The set is a new map, so an older copy of
// the Model keeps its own.
func (m *Model) closeRepo(r string, closed bool) {
	m.repoClosed = maps.Clone(m.repoClosed)
	m.repoClosed[r] = closed
}

// showAll shows every row of group g for this run, and selects the first row
// that its limit hid (PROD-BOARD-024).
func (m Model) showAll(g string) Model {
	ids := m.place.rows[g]
	m.sel = ids[m.limit(g, len(ids))]
	m.lay = m.lay.withFull(g)
	return m
}

// toggleDone hides Done if it shows, and shows it, open, if it is hidden.
// While Done is hidden, the Project view and the Repo view hide each row
// with the word done (PROD-BOARD-044).
func (m Model) toggleDone() Model {
	hide := !m.lay.hidden[groupDone]
	m.lay = m.lay.withHidden(groupDone, hide)
	if !hide {
		m.lay = m.lay.withClosed(groupDone, false)
	}
	m.setBoard(m.board)
	return m
}

// switchView shows the next view, and keeps it in the view file
// (PROD-BOARD-028).
func (m Model) switchView() (tea.Model, tea.Cmd) {
	m.view = m.view.next()
	m.setBoard(m.board)
	return m, m.saveView()
}

// restorable reports whether open gives the Task a Worker: a started Task
// with no live Worker, or a Done build Task with no tab, which resumes in its
// kept worktree or read-only in the main checkout.
func restorable(t scheduler.TaskView) bool {
	st, err := lifecycle.ParseStage(t.StageKey)
	return err == nil && !t.Live && (st.Started() || st == lifecycle.Done && t.Kind == lifecycle.KindBuild && !t.Tab)
}

func (m Model) current() (scheduler.TaskView, bool) {
	for _, t := range m.tasks {
		if t.ID == m.sel {
			return t, true
		}
	}
	return scheduler.TaskView{}, false
}

// Init reports the Tasks that need the user, loads the Issue rows, and
// fetches them again every minute.
func (m Model) Init() tea.Cmd {
	m.sendStatus()
	return tea.Batch(m.loadMine(), tickMine())
}

// Update handles msg, then shows the selected Task row in the open preview.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	return next.(Model).followPreview(cmd)
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
	case boardMsg:
		v := scheduler.BoardView(msg)
		m.online = true
		m.setBoard(v)
		if now := needsYouNow(v); !maps.Equal(now, m.reported) {
			m.reported = now
			m.sendStatus()
		}
		return m, m.toasts(v)
	case onlineMsg:
		m.online = bool(msg)
	case opMsg:
		return m.afterOp(msg)
	case previewMsg:
		if msg.err != nil {
			m.setStatus("preview: "+msg.err.Error(), true)
			if m.preview != "" {
				m.preview = ""
				return m, m.showPreview("")
			}
		}
	case detailMsg:
		return m.afterDetail(msg)
	case statusesMsg:
		return m.openStatuses(msg), nil
	case viewSavedMsg:
		if msg.err != nil {
			m.setStatus("Board view: "+msg.err.Error(), true)
		}
	case tea.KeyPressMsg:
		m.mouse = false
		return m.key(msg)
	case tea.MouseMsg:
		return m.mouseMsg(msg)
	case tea.PasteMsg:
		return m.paste(msg), nil
	default:
		if m2, cmd, ok := m.startMsg(msg); ok {
			return m2, cmd
		}
		if m2, cmd, ok := m.mineMsg(msg); ok {
			return m2, cmd
		}
		if m2, cmd, ok := m.boxMsg(msg); ok {
			return m2, cmd
		}
	}
	return m, nil
}

// newDetailPane cuts each long line at its edge and does not scroll sideways.
func newDetailPane() viewport.Model {
	vp := viewport.New(viewport.WithWidth(100), viewport.WithHeight(28))
	vp.SetHorizontalStep(0)
	return vp
}

// newInput is a text input with the prompt and no styles.
func newInput(prompt string) textinput.Model {
	in := textinput.New()
	in.Prompt = prompt
	in.SetStyles(textinput.Styles{})
	return in
}

// paste gives pasted text to the text input that has the focus.
func (m Model) paste(msg tea.PasteMsg) Model {
	switch m.mode {
	case modeBox:
		m.box.title, _ = m.box.title.Update(msg)
	case modeDests:
		m.box.filter, _ = m.box.filter.Update(msg)
		m.box.cur = 0
	case modeSkill:
		m.st.skillIn, _ = m.st.skillIn.Update(msg)
		m.st.skCur = 0
	case modeRepo:
		m.st.repoIn, _ = m.st.repoIn.Update(msg)
		m.st.repoCur = 0
	case modeFilter:
		m.filter, _ = m.filter.Update(msg)
		m.setBoard(m.board)
	}
	return m
}

func (m *Model) layout() {
	m.vp.SetWidth(m.width)
	m.vp.SetHeight(max(m.height-3, 1))
}

func (m Model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	// ctrl+q quits in every mode, and no other key quits (PROD-BOARD-036).
	if k == "ctrl+q" {
		return m, tea.Quit
	}
	if len(m.menu.items) > 0 {
		return m.menuKey(msg)
	}
	switch m.mode {
	case modeHelp:
		m.mode = modeNormal
		return m, nil
	case modeConfirm:
		m.mode = modeNormal
		if k == "y" {
			return m, m.op(m.pendingReq.Op, m.pendingReq)
		}
		m.setStatus(m.pendingReq.Op+" cancelled", false)
		return m, nil
	case modeThreshold:
		return m.thresholdKey(k)
	case modeBox:
		return m.boxKey(msg)
	case modeDests:
		return m.destKey(msg)
	case modeSkill:
		return m.skillKey(msg)
	case modeRepo:
		return m.repoKey(msg)
	case modeStatus:
		return m.statusKey(msg)
	case modeFilter:
		return m.filterKey(msg)
	}

	// A status message stays until the next key, then the key hints come back.
	m.status = ""
	if k == "?" {
		m.mode = modeHelp
		return m, nil
	}
	return m.boardKey(msg)
}

// boardKey handles the keys of the Task and Issue rows. The space bar is the
// key space.
func (m Model) boardKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k == " " {
		k = "space"
	}
	if m.detail {
		if k == "esc" {
			m.detail = false
			m.detailGen++
			return m, nil
		}
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd
	}
	// While Issue rows are marked, shift+enter starts them from every row
	// (PROD-BOARD-031).
	if k == "shift+enter" {
		if rows := m.markedRows(); len(rows) > 0 {
			return m.pickSkill(rows)
		}
	}
	if r, isRow := m.currentIssue(); isRow && r.takes(k) {
		return m.issueKey(r, k)
	}
	t, ok := m.current()
	switch k {
	case "j", "down":
		return m.move(1), nil
	case "k", "up":
		return m.move(-1), nil
	case "g", "G":
		if ids := m.rowIDs(); len(ids) > 0 {
			m.sel = ids[0]
			if k == "G" {
				m.sel = ids[len(ids)-1]
			}
		}
	case "d":
		return m.toggleDone(), nil
	case "v":
		return m.switchView()
	case "/":
		return m.startFilter()
	case "esc":
		switch {
		case m.preview != "":
			m.preview = ""
			return m, m.showPreview("")
		case m.query() != "":
			return m.clearFilter(), nil
		case len(m.markedRows()) > 0:
			m.marked = map[string]bool{}
			m.setStatus("marks cleared", false)
		}
	case "R":
		return m, m.op("refresh", scheduler.Request{Op: "poll"})
	case "n":
		return m.openBox()
	case "p":
		return m.togglePreview(t, ok)
	case "enter":
		if g, isHeading := headingName(m.sel); isHeading {
			return m.toggleGroup(g), nil
		}
		if r, isRepo := repoName(m.sel); isRepo {
			return m.toggleRepo(r), nil
		}
		if g, isMore := moreName(m.sel); isMore {
			return m.showAll(g), nil
		}
		if ok {
			return m.showTask(t)
		}
	case "shift+enter":
		if ok {
			return m.nextStep(t)
		}
	case "x":
		switch {
		case !ok:
		case t.StageKey != lifecycle.Done.Key():
			m = m.ask(scheduler.Request{Op: "close", Task: t.ID}, "close "+t.ID)
		case t.Tab:
			m = m.ask(scheduler.Request{Op: "close", Task: t.ID}, "close "+t.ID+"'s tab and worktree")
		default:
			m = m.ask(scheduler.Request{Op: "archive", Task: t.ID}, "archive "+t.ID)
		}
	case "o":
		if ok {
			if u := cmp.Or(t.PRURL, t.IssueURL); u != "" {
				open := m.opts.Open
				return m, func() tea.Msg { return opMsg{label: "open", err: open(u)} }
			}
			m.setStatus("no URL for "+t.ID, true)
		}
	}
	return m, nil
}

// move moves the selection d stops down, or up for a negative d, and stops
// at the ends.
func (m Model) move(d int) Model {
	ids := m.rowIDs()
	if i := slices.Index(ids, m.sel); i >= 0 && i+d >= 0 && i+d < len(ids) {
		m.sel = ids[i+d]
	}
	return m
}

// nextStep runs the next step of the Task t. A step that changes something
// asks yes or no first, and any other step opens the tab. A Task with no
// next step goes to its Worker, or restores it (PROD-BOARD-035).
func (m Model) nextStep(t scheduler.TaskView) (tea.Model, tea.Cmd) {
	ch, ok := scheduler.NextStep(t)
	if !ok {
		if t.Live || restorable(t) {
			return m, m.openTask(t.ID)
		}
		return m, nil
	}
	req, err := ch.Request(t, "")
	switch {
	case err != nil:
		m.setStatus(err.Error(), true)
	case ch.Asks:
		m = m.ask(req, stepName(ch)+" for "+t.ID)
	default:
		return m, m.openTask(req.Task)
	}
	return m, nil
}

// ask asks yes or no before it sends req. question names what req does, as
// in close ENG-601.
func (m Model) ask(req scheduler.Request, question string) Model {
	m.mode, m.pendingReq, m.pendingAsk = modeConfirm, req, question
	return m
}

// issueKey handles a key that the Issue row r takes, as issueKinds lists it.
func (m Model) issueKey(r issueRow, k string) (tea.Model, tea.Cmd) {
	switch k {
	case "shift+enter":
		return m.pickSkill([]issueRow{r})
	case "enter":
		return m.showIssue(r)
	case "space":
		m.marked = maps.Clone(m.marked)
		if m.marked[r.ID] {
			delete(m.marked, r.ID)
		} else {
			m.marked[r.ID] = true
		}
	case "s":
		return m, m.loadStatuses(r)
	case "o":
		return m, m.tracker(r).open()
	}
	return m, nil
}

// thresholdKey answers the question of a start past a threshold. y sends the
// starts again with the yes, and any other key starts nothing (PROD-LIFE-003,
// PROD-BOARD-032). A Repo picker that the question cut off opens again.
func (m Model) thresholdKey(k string) (tea.Model, tea.Cmd) {
	m.mode = modeNormal
	var cmd tea.Cmd
	if k == "y" {
		ls := slices.Clone(m.pending)
		for i := range ls {
			ls[i].add.OverThreshold = true
		}
		m, cmd = m.send(ls)
	} else {
		m.setStatus("start cancelled", false)
	}
	m, open := m.queueRepo()
	return m, tea.Batch(cmd, open)
}

func (m Model) afterOp(msg opMsg) (tea.Model, tea.Cmd) {
	what := msg.label
	if msg.task != "" {
		what += " " + msg.task
	}
	switch {
	case msg.err == nil:
		ok := what + " ok"
		if msg.note != "" {
			ok += " · " + msg.note
		}
		m.setStatus(ok, false)
		if msg.label == "start" || msg.label == "edit" || msg.label == "status" {
			return m, m.loadMine()
		}
	case msg.label == "start" && errors.As(msg.err, &m.pendingOver):
		m.mode, m.pending = modeThreshold, []launch{msg.start}
		return m.withPromptMenu(), nil
	default:
		m.setStatus(what+": "+msg.err.Error(), true)
	}
	return m, nil
}

func (m Model) afterDetail(msg detailMsg) (tea.Model, tea.Cmd) {
	if msg.gen == m.detailGen && m.detail {
		m.vp.SetContent(msg.text)
	}
	return m, nil
}

func (m *Model) setStatus(s string, isErr bool) { m.status, m.statusE = s, isErr }

func (m Model) op(label string, req scheduler.Request) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		return opMsg{label: label, task: req.Task, err: c.Do(req, nil)}
	}
}

func (m Model) openTask(id string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		var res scheduler.OpenResult
		err := c.Do(scheduler.Request{Op: "open", Task: id}, &res)
		return opMsg{label: "open", task: id, note: string(res.Action), err: err}
	}
}

// togglePreview closes the open preview, or opens it on the Worker of the
// Task row t. A row with no live Worker, or a Board outside Rex, opens none
// and says why (PROD-BOARD-038).
func (m Model) togglePreview(t scheduler.TaskView, isTask bool) (tea.Model, tea.Cmd) {
	switch {
	case m.preview != "":
		m.preview = ""
	case !isTask:
		return m, nil
	case m.opts.Preview == nil:
		m.setStatus("the preview needs Rex", true)
		return m, nil
	case !t.Live:
		m.setStatus(t.ID+" has no live Worker to preview", true)
		return m, nil
	default:
		m.preview = t.ID
	}
	return m, m.showPreview(m.preview)
}

// followPreview shows the selected Task row in the open preview, however the
// selection moved. A heading or an Issue row keeps the last Task
// (PROD-BOARD-038).
func (m Model) followPreview(cmd tea.Cmd) (tea.Model, tea.Cmd) {
	if t, ok := m.current(); ok && m.preview != "" && t.ID != m.preview {
		m.preview = t.ID
		return m, tea.Batch(cmd, m.showPreview(t.ID))
	}
	return m, cmd
}

// showPreview tells the preview to show the Task's Worker, or no layer for
// "", and returns the command that converges the layer on it. Want runs
// here, in key order. Bubbletea runs commands in any order, and each Sync
// converges on the last Want, so a quick p p leaves no layer open.
func (m Model) showPreview(task string) tea.Cmd {
	p := m.opts.Preview
	p.Want(task)
	return func() tea.Msg { return previewMsg{p.Sync()} }
}

// toasts is the command that toasts v: one line for each build Task that
// reached Ready to land or Done, then the free slot hint. Any other Task in Needs you
// gets no toast, because the status record reports it. The Alerts call still
// records its Attention, so the Task toasts when it reaches Done.
func (m Model) toasts(v scheduler.BoardView) tea.Cmd {
	alerts := slices.DeleteFunc(scheduler.Alerts(m.alerted, v), func(t scheduler.TaskView) bool { return inNeedsYou(t) && !t.ReadyToLand() })
	var texts []string
	for _, t := range alerts {
		texts = append(texts, t.AlertText())
	}
	if hint := m.slotHint(v, alerts); hint != "" {
		texts = append(texts, hint)
	}
	if m.opts.Notify == nil || len(texts) == 0 {
		return nil
	}
	return func() tea.Msg {
		for _, s := range texts {
			m.opts.Notify(s)
		}
		return nil
	}
}

// needsYouNow maps the ID of each build Task, QA Task, and Lead of v in
// Needs you to its Attention, which holds the Stage and the flag
// (PROD-BOARD-018). A Task that changes its reason is a new entry, even when
// the count stays the same.
func needsYouNow(v scheduler.BoardView) map[string]string {
	now := map[string]string{}
	for _, t := range v.Tasks {
		if onBoard(t) && inNeedsYou(t) {
			now[t.ID] = t.Attention()
		}
	}
	return now
}

// sendStatus gives Status the count of the build Tasks, QA Tasks, and Leads
// in Needs you that the last report named. Init and Update call it themselves, not through a command.
// Bubbletea runs each command on its own goroutine, so two reports in a row can
// reach the terminal in the wrong order, and the record then keeps the older
// count.
func (m Model) sendStatus() {
	if m.opts.Status != nil {
		m.opts.Status(len(m.reported))
	}
}

// slotHint names the first Up next row when a build Task in alerts reached Done
// and the build count of v is below its threshold (PROD-BOARD-020). It never
// starts the Issue. The rows come from
// issueRows, not m.issues, so the filter never hides the hint.
func (m Model) slotHint(v scheduler.BoardView, alerts []scheduler.TaskView) string {
	build := v.Threshold(lifecycle.ThresholdBuild)
	free := build.Threshold - build.Count
	if free <= 0 || !slices.ContainsFunc(alerts, func(t scheduler.TaskView) bool {
		return t.Kind == lifecycle.KindBuild && t.StageKey == lifecycle.Done.Key()
	}) {
		return ""
	}
	for _, r := range m.issueRows(v.Tasks) {
		if r.Group != groupUpNext {
			continue
		}
		slots := "slots"
		if free == 1 {
			slots = "slot"
		}
		return fmt.Sprintf("%d %s free, next %s: %s", free, slots, r.ID, r.Title)
	}
	return ""
}
