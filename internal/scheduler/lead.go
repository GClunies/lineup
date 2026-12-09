package scheduler

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gclunies/lineup/internal/brief"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// leadPrefix is the prefix of a Lead's ID, LEAD-<n> (PROD-PROJ-002).
const leadPrefix = "lead"

// projectSession is the label of a Project's Rex session (PROD-PROJ-015).
func projectSession(name string) string { return projectMark + name }

// projectMark starts the label of each Project's session. No Repo key, and
// neither the reviews session nor the qa session, starts with it.
const projectMark = "◆ "

// isProjectSession reports whether the session label is a Project's.
func isProjectSession(label string) bool { return strings.HasPrefix(label, projectMark) }

// treeSpot is the place of a Task tab in its Project's tree: a build Task or
// the QA Task under it, in the last group of the tree or not.
type treeSpot struct{ qa, last bool }

// treeBranches starts the label of each Task tab in a Project's session
// (PROD-PROJ-016). Rex trims each leading space of a label, so the branch of
// a QA Task in the last group starts with a zero-width space.
var treeBranches = map[treeSpot]string{
	{qa: false, last: false}: "├ ",
	{qa: false, last: true}:  "└ ",
	{qa: true, last: false}:  "│ └ ",
	{qa: true, last: true}:   "\u200b  └ ",
}

// projectTab is one tab of a Project's session: its Task, its window, and
// the label of its place in the tree.
type projectTab struct{ ID, Window, Label string }

// sessionLead is the Lead of the Project's session, or nil while the
// Project has none. A Lead that is not Done comes first. Only the loop calls
// it.
func (s *Scheduler) sessionLead(session string) *Record {
	var lead *Record
	for _, r := range s.list() {
		if r.Kind == lifecycle.KindLead && r.Session == session && (lead == nil || lead.Stage == lifecycle.Done) {
			lead = r
		}
	}
	return lead
}

// projectTabs is the tree of the Project's session in tab order: the Lead's
// tab, then each build Task of the session in the order of the split, each
// with its QA Task after it (PROD-PROJ-015). A build Task that is not in the
// split comes last, oldest first, and with no Lead each build Task is in
// that order. A Task counts while it has a tab in the session, and so does
// the Task opening, whose tab opens now. Only the loop calls it.
func (s *Scheduler) projectTabs(session, opening string) []projectTab {
	counts := func(r *Record) bool {
		return r != nil && r.Session == session && (r.WindowID != "" || r.ID == opening)
	}
	lead := s.sessionLead(session)
	var split []string
	if lead != nil {
		split = lead.Split
	}
	var builds []*Record
	for _, r := range s.recs {
		if r.Kind == lifecycle.KindBuild && r.Session == session {
			builds = append(builds, r)
		}
	}
	at := func(r *Record) int {
		if i := slices.Index(split, r.ID); i >= 0 {
			return i
		}
		return len(split)
	}
	slices.SortFunc(builds, func(a, b *Record) int {
		return cmp.Or(cmp.Compare(at(a), at(b)), a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	var groups [][]*Record
	for _, b := range builds {
		if g := slices.DeleteFunc([]*Record{b, s.recs[qaPrefix+b.ID]}, func(r *Record) bool { return !counts(r) }); len(g) > 0 {
			groups = append(groups, g)
		}
	}
	var tree []projectTab
	if counts(lead) {
		tree = append(tree, projectTab{lead.ID, lead.WindowID, lead.tabLabel("")})
	}
	for i, g := range groups {
		for _, r := range g {
			branch := treeBranches[treeSpot{qa: r.Kind == lifecycle.KindQA, last: i == len(groups)-1}]
			tree = append(tree, projectTab{r.ID, r.WindowID, r.tabLabel(branch)})
		}
	}
	return tree
}

// newTabLabel is the label of the Task's new tab. In a Project's session it
// starts with the Task's branch of the tree, with the new tab counted
// (PROD-PROJ-016). Only a lane calls it.
func (s *Scheduler) newTabLabel(r Record) string {
	label := r.tabLabel("")
	s.call(func() {
		rec, ok := s.recs[r.ID]
		if !ok || !isProjectSession(rec.Session) {
			return
		}
		for _, t := range s.projectTabs(rec.Session, r.ID) {
			if t.ID == r.ID {
				label = t.Label
			}
		}
	})
	return label
}

// layoutLater queues one layout step on the lane of the Project's session
// when its tree changed since the step that it queued last (ARCH-REX-013).
// Only the loop calls it.
func (s *Scheduler) layoutLater(session string) {
	tree := s.projectTabs(session, "")
	if slices.Equal(s.layouts[session], tree) {
		return
	}
	s.layouts[session] = tree
	s.enqueue(session, func(ctx context.Context) { s.layout(ctx, session) })
}

// layoutProjects queues the layout of each Project's session whose tree
// changed, so that a failed layout tries again. Only the loop calls it, at
// each tick.
func (s *Scheduler) layoutProjects() {
	for _, r := range s.recs {
		if isProjectSession(r.Session) {
			s.layoutLater(r.Session)
		}
	}
}

// layout converges the tabs of the Project's session on its tree
// (ARCH-REX-013). A failed Rex call logs a warning and forgets the tree, so
// the next tick tries again. Only a lane calls it.
func (s *Scheduler) layout(ctx context.Context, session string) {
	var tree []projectTab
	var id, lead string
	s.call(func() {
		if tree = s.projectTabs(session, ""); len(tree) > 0 {
			first := s.recs[tree[0].ID]
			id = first.SessionID
			if first.Kind == lifecycle.KindLead {
				lead = first.ID
			}
		}
	})
	if len(tree) == 0 {
		return
	}
	if err := s.arrange(ctx, id, lead, tree); err != nil {
		s.d.Log.Warn("lay out the tabs of the Project", "session", session, "err", err)
		s.call(func() { delete(s.layouts, session) })
	}
}

// arrange moves each tab of the tree that is out of place, and renames each
// tab whose label differs. The Lead's tab goes first, and each other tab
// right after the tab of the tree before it. With no Lead's tab, lead is ""
// and the first tab of the tree stays where it is. So each tab that lineup
// does not own stays where Rex leaves it. Only a lane calls it.
func (s *Scheduler) arrange(ctx context.Context, session, lead string, tree []projectTab) error {
	tabs, err := s.d.Rex.Tabs(ctx, session)
	if err != nil {
		return err
	}
	order, labels := make([]string, len(tabs)), map[string]string{}
	for i, t := range tabs {
		order[i], labels[t.WindowID] = t.WindowID, t.Label
	}
	after := ""
	for _, t := range tree {
		if !slices.Contains(order, t.Window) {
			continue
		}
		if want := moved(order, t.Window, after); (t.ID == lead || after != "") && !slices.Equal(want, order) {
			if err := s.d.Rex.MoveWindow(ctx, session, t.Window, after); err != nil {
				return err
			}
			order = want
		}
		if labels[t.Window] != t.Label {
			if err := s.d.Rex.RenameWindow(ctx, session, t.Window, t.Label); err != nil {
				return err
			}
		}
		after = t.Window
	}
	return nil
}

// moved is the order with the window right after the window after, or first
// when after is "", as Rex moves it.
func moved(order []string, window, after string) []string {
	out := slices.DeleteFunc(slices.Clone(order), func(w string) bool { return w == window })
	return slices.Insert(out, slices.Index(out, after)+1, window)
}

// ShapeResult is the Lead that a shape started, and the Project that it
// created for --new, else nil (PROD-PROJ-023).
type ShapeResult struct {
	TaskView
	Created *Project `json:"created,omitempty"`
}

// shape adds the Lead of the Project that req.Text names and starts it in
// Shaping (PROD-PROJ-002). With req.New, req.Text is the name of a Project
// that shape creates first, unless a Tracker holds a Project of the name
// (PROD-PROJ-023). The Repos of the Project are those of its Linear teams,
// or the checkouts of the repositories of its GitHub Project. The Lead runs
// in the main checkout of the Repo that req.Repo names, else of the first
// Repo by key, and it reads each other Repo (PROD-PROJ-017). Past the
// projects threshold it adds nothing unless req.OverThreshold is the user's
// yes (PROD-LIFE-003).
func (s *Scheduler) shape(ctx context.Context, req Request) (ShapeResult, error) {
	ref := strings.TrimSpace(req.Text)
	if ref == "" {
		return ShapeResult{}, errors.New("shape needs a Project: its name, its ID, or its URL")
	}
	var picked string
	if req.Repo != "" {
		var err error
		if picked, err = s.d.Config.ResolveRepo(req.Repo); err != nil {
			return ShapeResult{}, err
		}
	}
	var p Project
	var created bool
	var err error
	if req.New {
		p, created, err = s.newProject(ctx, req, ref, picked)
	} else {
		p, err = s.d.Tracker.Project(ctx, req.Kind, ref)
	}
	if err != nil {
		return ShapeResult{}, err
	}
	repos := s.d.Config.ReposForTeams(p.TeamKeys)
	for _, slug := range p.Repos {
		if repo, ok := s.d.Config.RepoForGitHub(slug); ok && !slices.Contains(repos, repo) {
			repos = append(repos, repo)
		}
	}
	if picked != "" {
		repos = append([]string{picked}, slices.DeleteFunc(repos, func(r string) bool { return r == picked })...)
	}
	if len(repos) == 0 {
		why := p.Name + " has no repository"
		switch {
		case len(p.TeamKeys) > 0:
			why = fmt.Sprintf("no Repo has a team of %s (%s) in its teams", p.Name, strings.Join(p.TeamKeys, ", "))
		case len(p.Repos) > 0:
			why = fmt.Sprintf("no checkout below the roots holds a repository of %s (%s)", p.Name, strings.Join(p.Repos, ", "))
		}
		return ShapeResult{}, fmt.Errorf("%s: name one with lineup shape <project> --repo <repo>", why)
	}
	// The user can edit the Brief, the Issues, and the repositories at any
	// time, so the Record keeps none of them (PROD-PROJ-003).
	p.Brief, p.Issues, p.Repos = "", nil, nil
	var res ShapeResult
	if created {
		made := p
		res.Created = &made
	}
	err = s.withLoop(func() error {
		if lead, ok := s.leadOf(p.ID); ok {
			return fmt.Errorf("%s already has its Lead %s: lineup open %s", p.Name, lead.ID, lead.ID)
		}
		t, effects, err := s.board.AddLead(s.nextLeadID(), req.OverThreshold)
		if err != nil {
			return err
		}
		r := &Record{
			ID: t.ID, Title: p.Name, Repo: repos[0], LeadRepos: repos[1:],
			Session: projectSession(p.Name), Project: &p, CreatedAt: s.now(), StageSince: s.now(),
		}
		r.RepoLabel = repoLabel(r.Repo, s.repos())
		r.Task = *t
		s.board.Tasks[r.ID] = &r.Task
		s.recs[r.ID] = r
		s.transition(r, store.Event{Signal: "shape", Detail: p.URL}, effects)
		res.TaskView = r.view()
		return nil
	})
	return res, err
}

// newProject is the Project of the name for lineup shape --new in the Repo:
// the one Project of the name in a Tracker, else a new empty Project.
// created reports that lineup created it. Past the projects threshold it
// creates nothing unless req.OverThreshold is the user's yes
// (PROD-PROJ-023, PROD-LIFE-003).
func (s *Scheduler) newProject(ctx context.Context, req Request, name, repo string) (p Project, created bool, err error) {
	if repo == "" {
		return Project{}, false, errors.New("a new Project needs its Repo: pass --repo <repo>")
	}
	// A Project of the name, or a failed read, creates nothing. So a second
	// shape --new, after a Lead that did not start, takes the Project of
	// the first.
	if p, err = s.d.Tracker.Project(ctx, "", name); !errors.Is(err, ErrNoProject) {
		return p, false, err
	}
	kind, np, err := s.newProjectIn(ctx, req, name, repo)
	if err != nil {
		return Project{}, false, err
	}
	if err := s.withLoop(func() error { return s.board.Check(lifecycle.ThresholdProjects) }); err != nil && !req.OverThreshold {
		return Project{}, false, err
	}
	p, err = s.d.Tracker.CreateProject(ctx, kind, np)
	return p, err == nil, err
}

// newProjectIn picks the Tracker of a new Project in the Repo: req.Kind,
// else the Repo's own Tracker when it is Linear or GitHub, else the one
// Tracker whose Projects are on (PROD-PROJ-024). A new Linear Project takes
// a team of the Repo (PROD-PROJ-032), and a new GitHub Project links to the
// repository of the Repo (PROD-PROJ-023).
func (s *Scheduler) newProjectIn(ctx context.Context, req Request, name, repo string) (string, NewProject, error) {
	key, kind := s.d.Config.RepoTracker(repo)
	switch {
	case req.Kind != "":
		kind = req.Kind
	case kind == KindLinear || kind == KindGitHub:
	default:
		switch on := s.d.Tracker.ProjectsOn(ctx); len(on) {
		case 0:
			return "", NewProject{}, errors.New("a Project needs Linear or GitHub: sign in with lineup login, or with lineup login github")
		case 1:
			kind = on[0]
		default:
			return "", NewProject{}, errors.New("Linear and GitHub are both on: pass --tracker linear or --tracker github")
		}
	}
	switch kind {
	case KindLinear:
		team, err := newProjectTeam(key, req.Team, s.d.Config.Teams(key))
		return kind, NewProject{Name: name, Team: team}, err
	case KindGitHub:
		// A Repo with no GitHub origin has the key local/<folder>.
		if strings.HasPrefix(key, "local/") {
			return "", NewProject{}, fmt.Errorf("%s has no GitHub repository, so a new GitHub Project cannot link to it", key)
		}
		return kind, NewProject{Name: name, Repo: key}, nil
	}
	return "", NewProject{}, fmt.Errorf("--tracker takes linear or github, not %s", kind)
}

// newProjectTeam is the Linear team of a new Project in the Repo key: the
// team of the Repo that flag names, with case ignored, else the Repo's one
// team (PROD-PROJ-032).
func newProjectTeam(key, flag string, teams []string) (string, error) {
	list := strings.Join(teams, ", ")
	switch {
	case len(teams) == 0:
		return "", fmt.Errorf("%s has no Linear teams, so a new Linear Project has no team: set teams in [repos.%q], on the Repo tab of lineup config", key, key)
	case flag != "":
		if i := slices.IndexFunc(teams, func(t string) bool { return strings.EqualFold(t, flag) }); i >= 0 {
			return teams[i], nil
		}
		return "", fmt.Errorf("%s is not a team of %s: pass --team with one of %s", flag, key, list)
	case len(teams) > 1:
		return "", fmt.Errorf("%s has more than one Linear team: pass --team with one of %s", key, list)
	}
	return teams[0], nil
}

// leadOf is the Lead of the Project that is not Done. One Lead serves one
// Project (PROD-PROJ-002). Only the loop calls it.
func (s *Scheduler) leadOf(project string) (*Record, bool) {
	for _, r := range s.list() {
		if r.Kind == lifecycle.KindLead && r.Stage != lifecycle.Done && r.Project != nil && r.Project.ID == project {
			return r, true
		}
	}
	return nil, false
}

// nextLeadID is LEAD-<n>, with n one more than the highest n of a Lead ID in
// the store (PROD-PROJ-002). Only the loop calls it.
func (s *Scheduler) nextLeadID() string {
	hi := 0
	for id := range s.recs {
		if p, n, ok := SplitID(id); ok && p == leadPrefix {
			hi = max(hi, n)
		}
	}
	return fmt.Sprintf("%s-%d", strings.ToUpper(leadPrefix), hi+1)
}

// setupLead readies a Lead in its lane: it trusts the main checkout of the
// Lead's Repo, which is its folder. A Lead edits no file, so it has no
// worktree (PROD-PROJ-013).
func (s *Scheduler) setupLead(ctx context.Context, r Record) bool {
	if err := s.d.Harness.Prepare(ctx, r.Repo, r.Repo); err != nil {
		s.setupFailed(r.ID, err.Error())
		return false
	}
	return true
}

// shaped reads the Lead's Project and reports whether the contract output of
// Shaping is in the Tracker: a Brief with each of its headings in order, and
// one or more Issues (PROD-PROJ-018). Only a lane calls it.
func (s *Scheduler) shaped(ctx context.Context, p Project) (bool, error) {
	cur, err := s.d.Tracker.Project(ctx, p.Kind, p.ID)
	if err != nil {
		return false, err
	}
	return brief.Complete(cur.Brief) && len(cur.Issues) > 0, nil
}
