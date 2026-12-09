package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/harness/claude"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/localissues"
	"github.com/gclunies/lineup/internal/rex"
	"github.com/gclunies/lineup/internal/route"
	"github.com/gclunies/lineup/internal/scheduler"
	"github.com/gclunies/lineup/internal/worktree"
)

// These adapters turn the internal packages into the Scheduler's ports.

type rexPort struct{ c *rex.Client }

func (p rexPort) EnsureSession(ctx context.Context, label string) (string, error) {
	return p.c.EnsureSession(ctx, label)
}

func (p rexPort) RenameSession(ctx context.Context, session, label string) error {
	return p.c.RenameSession(ctx, session, label)
}

func (p rexPort) NewWindow(ctx context.Context, session, label, cwd string, env map[string]string, argv []string, keep bool) (scheduler.Window, error) {
	w, err := p.c.NewWindow(ctx, session, label, cwd, env, argv, keep)
	return scheduler.Window(w), err
}

func (p rexPort) Split(ctx context.Context, session, block, cwd string, argv []string) (string, error) {
	return p.c.Split(ctx, session, block, cwd, argv)
}

func (p rexPort) NewBlock(ctx context.Context, session, block, cwd string, env map[string]string, argv []string) (string, error) {
	return p.c.NewBlock(ctx, session, block, cwd, env, argv)
}

func (p rexPort) CloseBlock(ctx context.Context, session, block string) error {
	return p.c.CloseBlock(ctx, session, block)
}

func (p rexPort) CloseWindow(ctx context.Context, session, window string) error {
	return p.c.CloseWindow(ctx, session, window)
}

func (p rexPort) Tabs(ctx context.Context, session string) ([]scheduler.Tab, error) {
	v, err := p.c.View(ctx, session)
	if err != nil {
		if rex.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []scheduler.Tab
	for _, w := range v.Windows {
		out = append(out, scheduler.Tab{WindowID: w.ID, Label: w.Label})
	}
	return out, nil
}

func (p rexPort) RenameWindow(ctx context.Context, session, window, label string) error {
	return p.c.RenameWindow(ctx, session, window, label)
}

func (p rexPort) MoveWindow(ctx context.Context, session, window, after string) error {
	return p.c.MoveWindow(ctx, session, window, after)
}

func (p rexPort) MoveWindowTo(ctx context.Context, session, window, to string) error {
	return p.c.MoveWindowTo(ctx, session, window, to)
}

func (p rexPort) DestroySession(ctx context.Context, session string) error {
	return p.c.DestroySession(ctx, session)
}

func (p rexPort) IdleShell(ctx context.Context, session, block string) (bool, error) {
	return p.c.IdleShell(ctx, session, block)
}

func (p rexPort) LastExit(ctx context.Context, session, block string) (int, bool, error) {
	return p.c.LastExit(ctx, session, block)
}

func (p rexPort) Blocks(ctx context.Context, session string) (map[string]bool, error) {
	live := map[string]bool{}
	if session == "" {
		return live, nil
	}
	v, err := p.c.View(ctx, session)
	if err != nil {
		if rex.IsNotFound(err) {
			return live, nil
		}
		return nil, err
	}
	for _, w := range v.Windows {
		for _, b := range w.BlockIDs {
			live[b] = true
		}
	}
	return live, nil
}

// Panes reads the process of each block in the tab. A block whose process
// Rex cannot read, for example one that closed since, keeps its label and has
// no program.
func (p rexPort) Panes(ctx context.Context, session, window string) ([]scheduler.Pane, error) {
	v, err := p.c.View(ctx, session)
	if err != nil {
		if rex.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []scheduler.Pane
	for _, w := range v.Windows {
		if w.ID != window {
			continue
		}
		for i, b := range w.BlockIDs {
			fg, _ := p.c.Foreground(ctx, session, b)
			out = append(out, scheduler.Pane{BlockID: b, Label: w.Labels[i], Program: fg.Name, Args: procArgs(fg.PID)})
		}
	}
	return out, nil
}

func (p rexPort) WindowOf(ctx context.Context, block string) (string, error) {
	return p.c.WindowOf(ctx, block)
}

func (p rexPort) ProgramStatus(ctx context.Context, session, block string) (scheduler.Status, error) {
	rs, err := p.c.ProgramStatus(ctx, session, block)
	if err != nil {
		return scheduler.Status{}, err
	}
	for _, r := range rs {
		if r.State != "" {
			return scheduler.Status{State: r.State, Kind: r.Kind, Msg: r.Msg}, nil
		}
	}
	return scheduler.Status{}, nil
}

func (p rexPort) Type(ctx context.Context, session, block, text string) error {
	return p.c.Type(ctx, session, block, claude.Input(text)...)
}

func (p rexPort) Focus(ctx context.Context, session, window, block string) error {
	if err := p.c.Focus(ctx, session, block); err != nil {
		return err
	}
	return p.c.Show(ctx, session, window)
}

func (p rexPort) Capture(ctx context.Context, session, block string) (string, error) {
	return p.c.Capture(ctx, session, block)
}

// rexEvents follows the Rex event stream and reconnects when it drops.
func rexEvents(ctx context.Context, c *rex.Client, log func(string, ...any)) <-chan scheduler.RexEvent {
	out := make(chan scheduler.RexEvent, 256)
	go func() {
		for ctx.Err() == nil {
			in, err := c.Events(ctx)
			if err != nil {
				log("rex events", "err", err)
				time.Sleep(time.Second)
				continue
			}
			for ev := range in {
				var se scheduler.RexEvent
				switch ev.Kind {
				case rex.ProgramStatusChanged:
					se = scheduler.RexEvent{Kind: scheduler.EvStatus, BlockID: ev.BlockID,
						Status: scheduler.Status{State: ev.Status.State, Kind: ev.Status.Kind, Msg: ev.Status.Msg}}
				case rex.ChildExited:
					se = scheduler.RexEvent{Kind: scheduler.EvExited, BlockID: ev.BlockID, ExitCode: ev.ExitCode}
				case rex.BlockClosed:
					se = scheduler.RexEvent{Kind: scheduler.EvClosed, BlockID: ev.BlockID}
				default:
					continue
				}
				out <- se
			}
			log("rex events", "err", "stream ended, reconnecting")
			time.Sleep(time.Second)
		}
	}()
	return out
}

type githubPort struct {
	c      *github.Client
	viewer string
}

func (p *githubPort) RepoSlug(ctx context.Context, repoPath string) (string, error) {
	cmd := exec.CommandContext(ctx, "gh", "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner")
	cmd.Dir = repoPath
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("gh repo view in %s: %w", repoPath, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (p *githubPort) Poll(ctx context.Context, keys []scheduler.PRKey) (map[scheduler.PRKey]scheduler.PRSnapshot, error) {
	gk := make([]github.Key, len(keys))
	for i, k := range keys {
		gk[i] = github.Key{Repo: k.Repo, Branch: k.Branch, Bot: k.Bot}
	}
	prs, err := p.c.Snapshot(ctx, gk)
	if err != nil {
		return nil, err
	}
	out := map[scheduler.PRKey]scheduler.PRSnapshot{}
	for k, pr := range prs {
		raw, err := json.Marshal(pr)
		if err != nil {
			return nil, err
		}
		out[scheduler.PRKey{Repo: k.Repo, Branch: k.Branch, Bot: k.Bot}] = scheduler.PRSnapshot{Number: pr.Number, URL: pr.URL, ClosedAt: pr.ClosedAt, Raw: raw,
			MergeCommit: pr.MergeCommit, MergedAt: pr.MergedAt}
	}
	return out, nil
}

func (p *githubPort) ReviewPRs(ctx context.Context, keys []scheduler.ReviewKey) (map[scheduler.ReviewKey]scheduler.ReviewSnapshot, error) {
	refs := make([]github.PRRef, len(keys))
	for i, k := range keys {
		refs[i] = github.PRRef{Repo: k.Repo, Number: k.Number}
	}
	prs, err := p.c.ReviewedPRs(ctx, p.viewer, refs)
	if err != nil {
		return nil, err
	}
	out := map[scheduler.ReviewKey]scheduler.ReviewSnapshot{}
	for ref, pr := range prs {
		out[scheduler.ReviewKey{Repo: ref.Repo, Number: ref.Number}] = scheduler.ReviewSnapshot{
			Repo: pr.Repo, Number: pr.Number, URL: pr.URL, Title: pr.Title, State: pr.State,
			Fork: pr.Fork, Head: pr.Head, Base: pr.Base, ReviewedAt: pr.ReviewedAt,
		}
	}
	return out, nil
}

func (p *githubPort) Signals(prev, cur *scheduler.PRSnapshot) []lifecycle.Signal {
	decode := func(s *scheduler.PRSnapshot) *github.PR {
		if s == nil {
			return nil
		}
		var pr github.PR
		if json.Unmarshal(s.Raw, &pr) != nil {
			return nil
		}
		return &pr
	}
	return github.Signals(decode(prev), decode(cur), p.viewer)
}

func (p *githubPort) Merge(ctx context.Context, repo string, n int) error {
	return p.c.Merge(ctx, repo, n)
}

func (p *githubPort) SearchPRs(ctx context.Context, searches []github.Search) (map[string][]github.PullRequest, error) {
	return p.c.SearchPRs(ctx, p.viewer, searches)
}

func (p *githubPort) TeamMembers(ctx context.Context, teams []string) (map[string][]string, error) {
	return p.c.TeamMembers(ctx, teams)
}

type worktreePort struct{ bin string }

func (p worktreePort) CreateArgv(repo, branch string) []string {
	return worktree.CreateArgv(p.bin, repo, branch)
}

func (p worktreePort) Path(ctx context.Context, repo, branch string) (string, error) {
	path, err := worktree.Path(ctx, p.bin, repo, branch)
	if err == nil && path == "" {
		err = fmt.Errorf("worktrunk made no worktree for %s", branch)
	}
	return path, err
}

func (p worktreePort) Remove(ctx context.Context, repo, branch, path string) error {
	err := worktree.Remove(ctx, p.bin, repo, branch, path)
	if errors.Is(err, worktree.ErrUncommitted) {
		return fmt.Errorf("%w: %w", scheduler.ErrUncommitted, err)
	}
	return err
}

func (p worktreePort) DiffBase(ctx context.Context, wt string) (string, error) {
	base, err := worktree.DiffBase(ctx, wt)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%w: %w", scheduler.ErrNoWorktree, err)
	}
	return base, err
}

func (p worktreePort) Changed(ctx context.Context, wt string) ([]string, error) {
	files, err := worktree.Changed(ctx, wt)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %w", scheduler.ErrNoWorktree, err)
	}
	return files, err
}

func (p worktreePort) AddReview(ctx context.Context, repo string, pr scheduler.ReviewPR) (string, error) {
	path := worktree.ReviewPath(repo, pr.Number)
	return path, worktree.AddReview(ctx, repo, path, pr.Number, pr.Base, pr.Head)
}

func (p worktreePort) RemoveReview(ctx context.Context, repo, path string, pr scheduler.ReviewPR) (bool, error) {
	return worktree.RemoveReview(ctx, repo, path, pr.Number)
}

func (p worktreePort) AddQA(ctx context.Context, repo string, number int, commit string) (string, error) {
	path := worktree.QAPath(repo, number)
	return path, worktree.AddQA(ctx, repo, path, commit)
}

func (p worktreePort) RemoveQA(ctx context.Context, repo, path string) (bool, error) {
	return worktree.RemoveQA(ctx, repo, path)
}

func (p worktreePort) Evict(ctx context.Context, repo, branch, path, task string) (string, error) {
	return worktree.Evict(ctx, p.bin, repo, branch, path, task)
}

func (p worktreePort) EvictDetached(ctx context.Context, repo, path, task string) (string, error) {
	return worktree.EvictDetached(ctx, repo, path, task)
}

type harnessPort struct {
	cfg     *config.Global
	tracker trackerMux
}

func (p harnessPort) Prepare(ctx context.Context, repo, wt string) error {
	dir, err := claude.ConfigDir(ctx, repo)
	if err != nil {
		return err
	}
	return claude.Trust(dir, wt)
}

func (p harnessPort) Prompt(ctx context.Context, w scheduler.WorkerSpec) (string, error) {
	res, err := p.cfg.Resolve(w.Repo, w.Overrides)
	if err != nil {
		return "", err
	}
	st := res.Stages[w.Stage]
	info := claude.TaskInfo{ID: w.Task, Ask: w.Text, PRURL: w.PRURL, Branch: w.Branch, Repo: w.Repo, PR: res.PR,
		ReviewCycle: w.ReviewCycle, Bar: w.Bar, Standing: w.Standing, Restart: w.Restart, Steers: w.Steers,
		Brief: w.Brief, Results: w.Results}
	if q := w.Question; q != nil {
		info.Question = &claude.QuestionInfo{Task: q.Task, Title: q.Title, Repo: q.Repo, Stage: q.Stage, Text: q.Text}
	}
	switch w.Kind {
	case lifecycle.KindReview:
		info.ReviewWorktree, info.Queue = w.Worktree, w.Queue
	case lifecycle.KindQA:
		info.QAWorktree, info.MergeCommit, info.MergedAt, info.Recheck = w.Worktree, w.MergeCommit, w.MergedAt, w.Recheck
	case lifecycle.KindLead:
		info.Project, info.LeadRepos = p.leadInfo(w)
	}
	if w.Issue != nil {
		info.IssueID, info.IssueTitle, info.IssueURL = w.Issue.Identifier, w.Issue.Title, w.Issue.URL
		info.Tracker = trackerNames[w.Issue.Tracker()]
		if w.Issue.Tracker() == scheduler.KindGitHub {
			info.Fixes = "Fixes " + w.Issue.Identifier
		}
		if d, err := p.tracker.Description(ctx, *w.Issue); err == nil {
			info.IssueDescription = d
		}
	}
	extra := ""
	if st.Command != "" {
		extra = "Run " + st.Command + " first."
	}
	return claude.Prompt(w.Stage, info, st.Skill, extra), nil
}

func (p harnessPort) Command(ctx context.Context, w scheduler.WorkerSpec, prompt string) ([]string, map[string]string, error) {
	res, err := p.cfg.Resolve(w.Repo, w.Overrides)
	if err != nil {
		return nil, nil, err
	}
	var addDirs []string
	switch w.Kind {
	case lifecycle.KindBuild:
	case lifecycle.KindLead:
		// A Lead reads the other Repos of its Project (PROD-PROJ-017).
		addDirs = w.Repos
	default:
		addDirs = []string{w.Worktree}
	}
	if prompt == "" && w.Conversation == "" {
		return nil, nil, fmt.Errorf("%s has no prompt and no conversation to resume", w.Stage)
	}
	dir, err := claude.ConfigDir(ctx, w.Repo)
	if err != nil {
		return nil, nil, err
	}
	var tracker string
	if w.Project != nil {
		tracker = w.Project.Kind
	}
	argv, env := claude.Command(res.Claude, dir, res.Stages[w.Kind.FirstStage()], w.Kind, tracker, w.Conversation, w.Name, prompt, w.ReadOnly, addDirs...)
	return argv, env, nil
}

// leadInfo is the Project of a Lead and its Repos by key, the Lead's own first.
func (p harnessPort) leadInfo(w scheduler.WorkerSpec) (*claude.ProjectInfo, []claude.RepoInfo) {
	var project *claude.ProjectInfo
	if pr := w.Project; pr != nil {
		project = &claude.ProjectInfo{Tracker: pr.Kind, ID: pr.ID, Name: pr.Name, URL: pr.URL, Workspace: pr.Workspace, Teams: pr.TeamKeys}
		_, project.SlugID, _ = linear.ParseProjectURL(pr.URL)
		if ref, ok := github.ParseProjectURL(pr.URL); ok {
			project.Owner, project.Number = ref.Owner, ref.Number
		}
	}
	var repos []claude.RepoInfo
	for _, path := range append([]string{w.Repo}, w.Repos...) {
		key, _ := p.cfg.RepoTracker(path)
		repos = append(repos, claude.RepoInfo{Key: key, Path: path})
	}
	return project, repos
}

// HasConversation reports true when it cannot look, so a resume still tries.
func (p harnessPort) HasConversation(ctx context.Context, w scheduler.WorkerSpec) bool {
	dir, err := claude.ConfigDir(ctx, w.Repo)
	if err != nil {
		return true
	}
	return claude.HasConversation(dir, w.Conversation)
}

// Usage runs direnv once for each Repo, not once for each Task, because each
// run loads the Repo's .envrc.
func (p harnessPort) Usage(ctx context.Context, ws []scheduler.WorkerSpec) []scheduler.DailyUsage {
	dirs := map[string]func() (string, error){}
	for _, w := range ws {
		if dirs[w.Repo] == nil {
			dirs[w.Repo] = sync.OnceValues(func() (string, error) { return claude.ConfigDir(ctx, w.Repo) })
		}
	}
	out := make([]scheduler.DailyUsage, len(ws))
	var wg sync.WaitGroup
	for i, w := range ws {
		if w.Conversation == "" {
			continue
		}
		wg.Go(func() {
			dir, err := dirs[w.Repo]()
			if err != nil {
				return
			}
			days, err := claude.ReadUsage(dir, w.Conversation, time.Local)
			if err != nil || days == nil {
				return
			}
			out[i] = scheduler.DailyUsage{}
			for day, u := range days {
				out[i][day] = scheduler.Usage{Input: u.Input, Output: u.Output, CacheWrite: u.CacheWrite, CacheRead: u.CacheRead,
					AgentSeconds: int64(u.AgentTime / time.Second)}
			}
		})
	}
	wg.Wait()
	return out
}

// issueTracker is one Tracker behind the mux.
type issueTracker interface {
	Lookup(ctx context.Context, identifier string) (scheduler.Issue, error)
	// Begin runs when the Task starts, for example to assign the Issue.
	Begin(ctx context.Context, is scheduler.Issue) error
	SetStatus(ctx context.Context, is scheduler.Issue, event string) error
	Description(ctx context.Context, is scheduler.Issue) (string, error)
	// Create files a fix Issue, assigned to the user, beside build, the
	// build Task's Issue. With no build Issue, it files it in the Repo of
	// the key repo.
	Create(ctx context.Context, build *scheduler.Issue, repo, title, description string) (scheduler.Issue, error)
}

// trackerMux is the Scheduler's Tracker port. It routes each call to the
// Tracker that the Issue's Kind names. prefixes are the Repo prefixes, so
// that an ID such as HOD-3 reads as a local Issue. fixTracker names the
// Tracker of an ad hoc build Task's fix Issue in a Repo key.
type trackerMux struct {
	kinds      map[string]issueTracker
	prefixes   []string
	fixTracker func(key string) (tracker, team string)
}

var trackerNames = map[string]string{scheduler.KindLinear: "Linear", scheduler.KindGitHub: "GitHub", scheduler.KindLocal: "local"}

func (m trackerMux) of(kind string) (issueTracker, error) {
	if t, ok := m.kinds[kind]; ok {
		return t, nil
	}
	return nil, fmt.Errorf("no %s Tracker", kind)
}

func (m trackerMux) Lookup(ctx context.Context, kind, identifier string) (scheduler.Issue, error) {
	if kind == "" {
		kind = scheduler.KindOf(identifier, m.prefixes)
	}
	t, err := m.of(kind)
	if err != nil {
		return scheduler.Issue{}, err
	}
	is, err := t.Lookup(ctx, identifier)
	is.Kind = kind
	return is, err
}

func (m trackerMux) Begin(ctx context.Context, is scheduler.Issue) error {
	t, err := m.of(is.Tracker())
	if err != nil {
		return err
	}
	return t.Begin(ctx, is)
}

func (m trackerMux) SetStatus(ctx context.Context, is scheduler.Issue, event string) error {
	t, err := m.of(is.Tracker())
	if err != nil {
		return err
	}
	return t.SetStatus(ctx, is, event)
}

func (m trackerMux) Description(ctx context.Context, is scheduler.Issue) (string, error) {
	t, err := m.of(is.Tracker())
	if err != nil {
		return "", err
	}
	return t.Description(ctx, is)
}

// CreateFix files the fix Issue in the Tracker of the build Task's Issue. An
// ad hoc build Task has none, so its fix Issue goes to the Repo Tracker
// (PROD-QA-011).
func (m trackerMux) CreateFix(ctx context.Context, build *scheduler.Issue, repo, title, description string) (scheduler.Issue, error) {
	var kind string
	if build != nil {
		kind = build.Tracker()
	} else {
		kind, _ = m.fixTracker(repo)
	}
	t, err := m.of(kind)
	if err != nil {
		return scheduler.Issue{}, err
	}
	is, err := t.Create(ctx, build, repo, title, description)
	is.Kind = kind
	return is, err
}

// projectTracker is a Tracker with Projects that lineup can shape and run.
// The error of Project wraps the ErrNoProject of the Tracker's package when
// the Tracker holds no Project of the ref, and it is an offError when the
// Projects of the Tracker are off.
type projectTracker interface {
	Project(ctx context.Context, ref string) (scheduler.Project, error)
	// ProjectsOn reports whether the Projects of the Tracker are on, for the
	// pick of the Tracker of a new Project (PROD-PROJ-024).
	ProjectsOn() bool
	CreateProject(ctx context.Context, np scheduler.NewProject) (scheduler.Project, error)
	CompleteProject(ctx context.Context, p scheduler.Project) error
}

// offError is the error of a Tracker whose Projects are off: Linear with no
// signed-in workspace, and GitHub before it is a Tracker or while gh lacks
// the project scope (ARCH-TRACK-007).
type offError struct{ error }

// projectKinds are the Trackers with Projects, in the order that a Project
// ref with no Kind asks them.
var projectKinds = []string{scheduler.KindLinear, scheduler.KindGitHub}

// projects is the Tracker of kind, when it has Projects. The Local Tracker
// has none (PROD-PROJ-001).
func (m trackerMux) projects(kind string) (projectTracker, error) {
	t, err := m.of(kind)
	if err != nil {
		return nil, err
	}
	pt, ok := t.(projectTracker)
	if !ok {
		return nil, fmt.Errorf("the %s Tracker has no Projects", cmp.Or(trackerNames[kind], kind))
	}
	return pt, nil
}

// projectKind is the Tracker that the form of a Project ref names: a GitHub
// Project URL or node ID names GitHub, and a Linear Project URL names
// Linear. A name, or the ID of a Linear Project, names none (ARCH-TRACK-007).
func projectKind(ref string) string {
	if _, ok := github.ParseProjectURL(ref); ok || github.IsProjectID(ref) {
		return scheduler.KindGitHub
	}
	if _, _, ok := linear.ParseProjectURL(ref); ok {
		return scheduler.KindLinear
	}
	return ""
}

// noMatch reports whether the error of a Tracker only says that it has no
// Project of the ref, or that its Projects are off.
func noMatch(err error) bool {
	var off offError
	return errors.As(err, &off) || errors.Is(err, linear.ErrNoProject) || errors.Is(err, github.ErrNoProject)
}

// noProject is the error of a Project read that no Tracker matched. It keeps
// the text of the errors of the Trackers, and it is scheduler.ErrNoProject.
type noProject struct{ error }

func (noProject) Is(target error) bool { return target == scheduler.ErrNoProject }
func (e noProject) Unwrap() error      { return e.error }

// Project reads the Project that ref names in the Tracker of kind. With no
// kind, the form of ref names the Tracker, else each Tracker with Projects
// reads ref, and exactly one match wins. A match in more than one Tracker,
// and an error other than no match, fails the read. With no match, the
// error joins the error of each Tracker (PROD-PROJ-019, ARCH-TRACK-007).
func (m trackerMux) Project(ctx context.Context, kind, ref string) (scheduler.Project, error) {
	if kind == "" {
		kind = projectKind(ref)
	}
	if kind != "" {
		pt, err := m.projects(kind)
		if err != nil {
			return scheduler.Project{}, err
		}
		p, err := pt.Project(ctx, ref)
		if noMatch(err) {
			err = noProject{err}
		}
		p.Kind = kind
		return p, err
	}
	var found []scheduler.Project
	var errs []error
	failed := false
	for _, kind := range projectKinds {
		pt, err := m.projects(kind)
		if err != nil {
			continue
		}
		p, err := pt.Project(ctx, ref)
		if err != nil {
			errs, failed = append(errs, err), failed || !noMatch(err)
			continue
		}
		p.Kind = kind
		found = append(found, p)
	}
	switch {
	case len(found) > 1:
		urls := make([]string, len(found))
		for i, p := range found {
			urls[i] = p.URL
		}
		return scheduler.Project{}, fmt.Errorf("%d Projects are named %q, so pass the URL of one: %s", len(found), ref, strings.Join(urls, ", "))
	case failed:
		return scheduler.Project{}, errors.Join(errs...)
	case len(found) == 0:
		if len(errs) == 0 {
			errs = append(errs, errors.New("no Tracker has Projects"))
		}
		return scheduler.Project{}, noProject{errors.Join(errs...)}
	}
	return found[0], nil
}

// ProjectsOn lists the Trackers whose Projects are on, in the order of
// projectKinds (PROD-PROJ-024).
func (m trackerMux) ProjectsOn(context.Context) []string {
	var on []string
	for _, kind := range projectKinds {
		if pt, err := m.projects(kind); err == nil && pt.ProjectsOn() {
			on = append(on, kind)
		}
	}
	return on
}

// CreateProject creates the empty Project in the Tracker of kind
// (PROD-PROJ-023).
func (m trackerMux) CreateProject(ctx context.Context, kind string, np scheduler.NewProject) (scheduler.Project, error) {
	pt, err := m.projects(kind)
	if err != nil {
		return scheduler.Project{}, err
	}
	p, err := pt.CreateProject(ctx, np)
	p.Kind = kind
	return p, err
}

// CompleteProject marks the Project completed in its own Tracker
// (PROD-PROJ-014).
func (m trackerMux) CompleteProject(ctx context.Context, p scheduler.Project) error {
	pt, err := m.projects(p.Kind)
	if err != nil {
		return err
	}
	return pt.CompleteProject(ctx, p)
}

type trackerPort struct{ cfg *config.Global }

// Project finds the Linear Project that ref names in the signed-in
// workspaces. Its overview is the Brief (PROD-PROJ-003). With no signed-in
// workspace, the Projects of Linear are off.
func (p *trackerPort) Project(ctx context.Context, ref string) (scheduler.Project, error) {
	wss, err := linear.Workspaces()
	if err != nil {
		return scheduler.Project{}, err
	}
	ws, d, err := linear.FindProject(ctx, wss, ref)
	if errors.Is(err, linear.ErrNotSignedIn) {
		return scheduler.Project{}, offError{err}
	}
	if err != nil {
		return scheduler.Project{}, err
	}
	out := scheduler.Project{Kind: scheduler.KindLinear, Workspace: ws.URLKey, ID: d.ID, Name: d.Name, URL: d.URL,
		TeamKeys: d.TeamKeys, Brief: d.Content}
	for _, is := range d.Issues {
		pi := scheduler.ProjectIssue{Identifier: is.Identifier, State: issueState(is.State)}
		for _, b := range is.BlockedBy {
			pi.BlockedBy = append(pi.BlockedBy, scheduler.Dependency{Identifier: b.Identifier, State: issueState(b.State)})
		}
		out.Issues = append(out.Issues, pi)
	}
	return out, nil
}

// ProjectsOn reports whether a Linear workspace is signed in.
func (p *trackerPort) ProjectsOn() bool {
	wss, err := linear.Workspaces()
	return err == nil && len(wss) > 0
}

// CreateProject creates the Linear Project in the signed-in workspace that
// has its team (PROD-PROJ-032).
func (p *trackerPort) CreateProject(ctx context.Context, np scheduler.NewProject) (scheduler.Project, error) {
	c, ws, team, err := p.team(ctx, np.Team)
	if err != nil {
		return scheduler.Project{}, err
	}
	d, err := c.CreateProject(ctx, np.Name, team.ID)
	if err != nil {
		return scheduler.Project{}, err
	}
	return scheduler.Project{Kind: scheduler.KindLinear, Workspace: ws.URLKey, ID: d.ID, Name: d.Name, URL: d.URL, TeamKeys: d.TeamKeys}, nil
}

// issueState maps the type of a Linear workflow state to the state that a
// run reads. A duplicate ends with no merge, as a canceled Issue does.
func issueState(stateType string) scheduler.IssueState {
	switch stateType {
	case "completed":
		return scheduler.IssueCompleted
	case "canceled", "duplicate":
		return scheduler.IssueCanceled
	}
	return scheduler.IssueOpen
}

// CompleteProject marks the Linear Project completed in the workspace that
// holds it (PROD-PROJ-014).
func (p *trackerPort) CompleteProject(ctx context.Context, pr scheduler.Project) error {
	wss, err := linear.Workspaces()
	if err != nil {
		return err
	}
	for _, ws := range wss {
		if strings.EqualFold(ws.URLKey, pr.Workspace) {
			return linear.NewClient(ws).CompleteProject(ctx, pr.ID)
		}
	}
	return fmt.Errorf("not signed in to the Linear workspace %s: run `lineup login %s`", pr.Workspace, pr.Workspace)
}

func (p *trackerPort) client(wsID string) (*linear.Client, linear.Workspace, error) {
	wss, err := linear.Workspaces()
	if err != nil {
		return nil, linear.Workspace{}, err
	}
	for _, ws := range wss {
		if ws.ID == wsID {
			return linear.NewClient(ws), ws, nil
		}
	}
	return nil, linear.Workspace{}, fmt.Errorf("not signed in to Linear workspace %s: run `lineup login`", wsID)
}

func (p *trackerPort) issue(ctx context.Context, wsID, identifier string) (linear.Issue, error) {
	c, _, err := p.client(wsID)
	if err != nil {
		return linear.Issue{}, err
	}
	return c.Issue(ctx, identifier)
}

func (p *trackerPort) setDescription(ctx context.Context, wsID, issueID, description string) error {
	c, _, err := p.client(wsID)
	if err != nil {
		return err
	}
	return c.SetDescription(ctx, issueID, description)
}

func (p *trackerPort) Lookup(ctx context.Context, identifier string) (scheduler.Issue, error) {
	wss, err := linear.Workspaces()
	if err != nil {
		return scheduler.Issue{}, err
	}
	if len(wss) == 0 {
		return scheduler.Issue{}, errors.New("not signed in to Linear: run `lineup login`")
	}
	var errs []error
	for _, ws := range wss {
		is, err := linear.NewClient(ws).Issue(ctx, identifier)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ws.Name, err))
			continue
		}
		out := scheduler.Issue{
			Workspace: ws.ID, ID: is.ID, Identifier: is.Identifier, Title: is.Title, URL: is.URL,
			BranchName: is.BranchName, TeamKey: is.Team.Key,
		}
		if is.Project != nil {
			out.ProjectID, out.ProjectName = is.Project.ID, is.Project.Name
		}
		return out, nil
	}
	return scheduler.Issue{}, fmt.Errorf("issue %s: %w", identifier, errors.Join(errs...))
}

func (p *trackerPort) Begin(ctx context.Context, is scheduler.Issue) error {
	c, _, err := p.client(is.Workspace)
	if err != nil {
		return err
	}
	return c.AssignToMe(ctx, is.ID)
}

func (p *trackerPort) SetStatus(ctx context.Context, is scheduler.Issue, event string) error {
	c, ws, err := p.client(is.Workspace)
	if err != nil {
		return err
	}
	status, ok := p.cfg.LinearStatus(ws.URLKey, is.TeamKey, event)
	if !ok {
		return nil
	}
	full, err := c.Issue(ctx, is.Identifier)
	if err != nil {
		return err
	}
	return c.SetStatusByName(ctx, full, status)
}

func (p *trackerPort) Description(ctx context.Context, is scheduler.Issue) (string, error) {
	full, err := p.issue(ctx, is.Workspace, is.Identifier)
	return full.Description, err
}

// Create files the fix Issue, assigned to the user, where fixTeam puts it.
func (p *trackerPort) Create(ctx context.Context, build *scheduler.Issue, repo, title, description string) (scheduler.Issue, error) {
	c, ws, n, err := p.fixTeam(ctx, build, repo)
	if err != nil {
		return scheduler.Issue{}, err
	}
	n.Title, n.Description, n.AssignToMe = title, description, true
	is, err := c.Create(ctx, n)
	if err != nil {
		return scheduler.Issue{}, err
	}
	out := scheduler.Issue{Workspace: ws.ID, ID: is.ID, Identifier: is.Identifier, Title: is.Title, URL: is.URL,
		BranchName: is.BranchName, TeamKey: is.Team.Key, ProjectID: n.ProjectID}
	if is.Project != nil {
		out.ProjectName = is.Project.Name
	}
	return out, nil
}

// fixTeam is the team and the Project of the build Task's Issue. With no
// build Issue, it is the first of the Repo's teams, in the first signed-in
// workspace that has the team (PROD-QA-011).
func (p *trackerPort) fixTeam(ctx context.Context, build *scheduler.Issue, repo string) (*linear.Client, linear.Workspace, linear.NewIssue, error) {
	if build != nil {
		c, ws, err := p.client(build.Workspace)
		if err != nil {
			return nil, ws, linear.NewIssue{}, err
		}
		full, err := c.Issue(ctx, build.Identifier)
		if err != nil {
			return nil, ws, linear.NewIssue{}, err
		}
		n := linear.NewIssue{TeamID: full.Team.ID}
		if full.Project != nil {
			n.ProjectID = full.Project.ID
		}
		return c, ws, n, nil
	}
	_, key := p.cfg.FixTracker(repo)
	c, ws, team, err := p.team(ctx, key)
	return c, ws, linear.NewIssue{TeamID: team.ID}, err
}

// team is the team of the key in the first signed-in workspace that has it.
func (p *trackerPort) team(ctx context.Context, key string) (*linear.Client, linear.Workspace, linear.Team, error) {
	wss, err := linear.Workspaces()
	if err != nil {
		return nil, linear.Workspace{}, linear.Team{}, err
	}
	var errs []error
	for _, ws := range wss {
		c := linear.NewClient(ws)
		teams, err := c.Teams(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ws.Name, err))
			continue
		}
		if i := slices.IndexFunc(teams, func(t linear.Team) bool { return strings.EqualFold(t.Key, key) }); i >= 0 {
			return c, ws, teams[i], nil
		}
	}
	err = fmt.Errorf("no signed-in Linear workspace has the team %s: run `lineup login`", key)
	if len(errs) > 0 {
		err = fmt.Errorf("%w: %w", err, errors.Join(errs...))
	}
	return nil, linear.Workspace{}, linear.Team{}, err
}

// githubTracker reaches GitHub Issues and GitHub Projects through gh. labels
// maps a lifecycle event to the label it sets. stateDir holds the record
// that makes GitHub a Tracker (PROD-TRACK-003).
type githubTracker struct {
	c        *github.Client
	labels   map[string]string
	stateDir string
}

// on is nil when GitHub is a Tracker, else an offError that names the
// sign-in (PROD-TRACK-003).
func (g githubTracker) on() error {
	_, on, err := github.TrackerLogin(g.stateDir)
	if err != nil {
		return err
	}
	if !on {
		return offError{errors.New("GitHub is not a Tracker: run `lineup login github`")}
	}
	return nil
}

// ProjectsOn reports whether GitHub is a Tracker. A missing project scope
// does not count, so the create of a GitHub Project names the scope
// (PROD-PROJ-004).
func (g githubTracker) ProjectsOn() bool { return g.on() == nil }

// CreateProject creates the GitHub Project of the user's own account, and
// links it to the repository of the Repo. It needs the project scope, as a
// Project read does (PROD-PROJ-004, PROD-PROJ-023).
func (g githubTracker) CreateProject(ctx context.Context, np scheduler.NewProject) (scheduler.Project, error) {
	if err := g.on(); err != nil {
		return scheduler.Project{}, err
	}
	if err := g.c.ProjectScope(ctx); err != nil {
		return scheduler.Project{}, err
	}
	p, err := g.c.CreateProject(ctx, np.Name, np.Repo)
	if err != nil {
		return scheduler.Project{}, err
	}
	return scheduler.Project{Kind: scheduler.KindGitHub, ID: p.ID, Name: p.Title, URL: p.URL, Repos: p.Repos}, nil
}

// Project reads the GitHub Project that ref names. Its readme is the Brief
// (PROD-PROJ-003). Its Projects are off until GitHub is a Tracker, and while
// gh lacks the project scope, lineup shapes no GitHub Project
// (PROD-TRACK-003, PROD-PROJ-004).
func (g githubTracker) Project(ctx context.Context, ref string) (scheduler.Project, error) {
	if err := g.on(); err != nil {
		return scheduler.Project{}, err
	}
	if err := g.c.ProjectScope(ctx); err != nil {
		return scheduler.Project{}, offError{err}
	}
	p, err := g.c.Project(ctx, ref)
	if err != nil {
		return scheduler.Project{}, err
	}
	out := scheduler.Project{Kind: scheduler.KindGitHub, ID: p.ID, Name: p.Title, URL: p.URL, Repos: p.Repos, Brief: p.Readme}
	for _, is := range p.Issues {
		pi := scheduler.ProjectIssue{Identifier: is.ID, State: githubState(is.Dependency)}
		for _, b := range is.BlockedBy {
			pi.BlockedBy = append(pi.BlockedBy, scheduler.Dependency{Identifier: b.ID, State: githubState(b)})
		}
		out.Issues = append(out.Issues, pi)
	}
	return out, nil
}

// githubState maps the state of a GitHub Issue to the state that a run
// reads. An Issue closed as not planned or as a duplicate ends with no
// merge, as a canceled Issue does (PROD-PROJ-007).
func githubState(is github.Dependency) scheduler.IssueState {
	switch {
	case is.State != "CLOSED":
		return scheduler.IssueOpen
	case is.Reason == "NOT_PLANNED" || is.Reason == "DUPLICATE":
		return scheduler.IssueCanceled
	}
	return scheduler.IssueCompleted
}

// CompleteProject closes the GitHub Project (PROD-PROJ-014).
func (g githubTracker) CompleteProject(ctx context.Context, p scheduler.Project) error {
	return g.c.CloseProject(ctx, p.ID)
}

func (g githubTracker) Lookup(ctx context.Context, identifier string) (scheduler.Issue, error) {
	repo, n, err := github.ParseIssueID(identifier)
	if err != nil {
		return scheduler.Issue{}, err
	}
	is, err := g.c.Issue(ctx, repo, n)
	if err != nil {
		return scheduler.Issue{}, err
	}
	out := scheduler.Issue{Identifier: is.ID(), Title: is.Title, URL: is.URL, BranchName: is.Branch()}
	// An Issue in more than one GitHub Project takes the first one.
	if len(is.Projects) > 0 {
		out.ProjectName = is.Projects[0]
	}
	return out, nil
}

func (g githubTracker) Begin(ctx context.Context, is scheduler.Issue) error {
	repo, n, err := github.ParseIssueID(is.Identifier)
	if err != nil {
		return err
	}
	return g.c.AssignToMe(ctx, repo, n)
}

// SetStatus writes nothing on merged: the PR's Fixes line closes the Issue.
func (g githubTracker) SetStatus(ctx context.Context, is scheduler.Issue, event string) error {
	repo, n, err := github.ParseIssueID(is.Identifier)
	if err != nil {
		return err
	}
	return g.c.SetLifecycleLabel(ctx, repo, n, g.labels, event)
}

func (g githubTracker) Description(ctx context.Context, is scheduler.Issue) (string, error) {
	repo, n, err := github.ParseIssueID(is.Identifier)
	if err != nil {
		return "", err
	}
	full, err := g.c.Issue(ctx, repo, n)
	return full.Body, err
}

// Create files the Issue in the repository of the build Task's Issue. With
// no build Issue, it files it in repo, the Repo's own repository
// (PROD-QA-011).
func (g githubTracker) Create(ctx context.Context, build *scheduler.Issue, repo, title, description string) (scheduler.Issue, error) {
	if build != nil {
		var err error
		if repo, _, err = github.ParseIssueID(build.Identifier); err != nil {
			return scheduler.Issue{}, err
		}
	}
	is, err := g.c.CreateIssue(ctx, repo, title, description)
	if err != nil {
		return scheduler.Issue{}, err
	}
	return scheduler.Issue{Identifier: is.ID(), Title: is.Title, URL: is.URL, BranchName: is.Branch()}, nil
}

// localTracker is the Local Tracker's folder.
type localTracker struct{ s localissues.Store }

// localStatus is the status that each lifecycle event writes. closed writes none.
var localStatus = map[string]localissues.Status{
	"started":   localissues.Started,
	"in_review": localissues.InReview,
	"merged":    localissues.Done,
}

func (l localTracker) Lookup(_ context.Context, identifier string) (scheduler.Issue, error) {
	is, err := l.s.Get(identifier)
	if err != nil {
		return scheduler.Issue{}, err
	}
	return l.issue(is), nil
}

func (l localTracker) issue(is localissues.Issue) scheduler.Issue {
	return scheduler.Issue{Identifier: is.ID(), Title: is.Title, URL: "file://" + filepath.Join(l.s.Dir, is.File()),
		BranchName: is.Branch(), RepoHint: is.Repo}
}

// Create files a Local Issue with the Repo key repo. A Local Issue has no
// assignee, so the user owns it.
func (l localTracker) Create(_ context.Context, _ *scheduler.Issue, repo, title, description string) (scheduler.Issue, error) {
	is, err := l.s.Create(title, repo, description)
	if err != nil {
		return scheduler.Issue{}, err
	}
	return l.issue(is), nil
}

func (l localTracker) Begin(context.Context, scheduler.Issue) error { return nil }

func (l localTracker) SetStatus(_ context.Context, is scheduler.Issue, event string) error {
	st, ok := localStatus[event]
	if !ok {
		return nil
	}
	return l.s.SetStatus(is.Identifier, st)
}

func (l localTracker) Description(_ context.Context, is scheduler.Issue) (string, error) {
	full, err := l.s.Get(is.Identifier)
	return full.Body, err
}

type configPort struct {
	cfg     *config.Global
	choices *config.RepoChoices
	// linear reads and writes the Linear Issues whose team is on no Repo or
	// on more than one.
	linear linearIssues
	judge  route.Judge
}

// linearIssues is the part of trackerPort that the routing of a Linear Issue uses.
type linearIssues interface {
	issue(ctx context.Context, wsID, identifier string) (linear.Issue, error)
	setDescription(ctx context.Context, wsID, issueID, description string) error
}

func clues(is linear.Issue) route.Clues {
	return route.Clues{Title: is.Title, Description: is.Description, Labels: is.Labels, Links: is.Links}
}

func (p configPort) Policy(repo string, overrides map[string]string) (lifecycle.Policy, error) {
	res, err := p.cfg.Resolve(repo, overrides)
	return res.Policy(), err
}

func (p configPort) RepoForIssue(ctx context.Context, is scheduler.Issue) (string, error) {
	noRepo := fmt.Errorf("%w for %s", scheduler.ErrNoRepo, is.Identifier)
	switch is.Tracker() {
	case scheduler.KindGitHub:
		slug, _, err := github.ParseIssueID(is.Identifier)
		if err != nil {
			return "", noRepo
		}
		if repo, ok := p.RepoForGitHub(slug); ok {
			return repo, nil
		}
		if c := p.cfg.KeyClash(slug); c != "" {
			return "", fmt.Errorf("%w: %s", noRepo, c)
		}
		return "", noRepo
	case scheduler.KindLocal:
		if prefix, _, ok := scheduler.SplitID(is.Identifier); ok {
			if repo, ok := p.cfg.RepoForPrefix(prefix); ok {
				return repo, nil
			}
		}
		if is.RepoHint == "" {
			return "", noRepo
		}
		repo, err := p.ResolveRepo(is.RepoHint)
		if err != nil {
			return "", fmt.Errorf("%w: %v", noRepo, err)
		}
		return repo, nil
	}
	project := p.projectRepo(is.ProjectID)
	projectKey := ""
	if project != "" {
		projectKey, _ = p.cfg.RepoTracker(project)
	}
	// A team on no Repo takes the Repo line or label of its Issue among the
	// Repos whose Tracker is Linear, then the Project's Repo (PROD-REPO-012).
	cands := p.cfg.ReposForTeam(is.TeamKey)
	var fallback []string
	if len(cands) == 0 {
		fallback = p.cfg.KeysFor(scheduler.KindLinear)
	}
	var full linear.Issue
	key, step, err := route.Choose(ctx, route.Inputs{Candidates: cands, Fallback: fallback, Project: projectKey, Judge: p.judge,
		Clues: func(ctx context.Context) (route.Clues, error) {
			var err error
			full, err = p.linear.issue(ctx, is.Workspace, is.Identifier)
			return clues(full), err
		}})
	switch {
	case err != nil:
		return "", err
	case key == "" && len(cands) == 0:
		return "", noRepo
	case key == "":
		return "", &scheduler.RepoAsk{Issue: is.Identifier, Repos: cands}
	case step == route.Project && len(cands) == 0:
		return project, nil
	}
	repo, ok := p.cfg.CheckoutFor(key)
	if !ok {
		why := cmp.Or(p.cfg.KeyClash(key), "no checkout below the roots has the key "+key)
		return "", fmt.Errorf("%w: %s", noRepo, why)
	}
	if step.Writes() {
		return repo, p.linear.setDescription(ctx, is.Workspace, full.ID, route.WithRepoLine(full.Description, key))
	}
	return repo, nil
}

// projectRepo is the checkout that the user picked for the Linear Project, or "".
func (p configPort) projectRepo(projectID string) string {
	if projectID == "" || p.choices == nil {
		return ""
	}
	name, ok, _ := p.choices.Get(projectID)
	if !ok {
		return ""
	}
	repo, err := p.ResolveRepo(name)
	if err != nil {
		return ""
	}
	return repo
}

// PickedRepo writes the Repo line into a Linear Issue whose team is on more
// than one Repo, when the user picks one of them and the Issue does not
// already name it.
func (p configPort) PickedRepo(ctx context.Context, is scheduler.Issue, repo string) error {
	if is.Tracker() != scheduler.KindLinear {
		return nil
	}
	cands := p.cfg.ReposForTeam(is.TeamKey)
	key, _ := p.cfg.RepoTracker(repo)
	i := slices.IndexFunc(cands, func(c string) bool { return strings.EqualFold(c, key) })
	if len(cands) < 2 || i < 0 {
		return nil
	}
	full, err := p.linear.issue(ctx, is.Workspace, is.Identifier)
	if err != nil {
		return err
	}
	if route.NamedRepo(clues(full), cands) == cands[i] {
		return nil
	}
	return p.linear.setDescription(ctx, is.Workspace, full.ID, route.WithRepoLine(full.Description, cands[i]))
}

func (p configPort) RepoTracker(repo string) (string, string) { return p.cfg.RepoTracker(repo) }

func (p configPort) Teams(key string) []string { return p.cfg.Teams(key) }

// ReposForTeams lists the checkout of each Repo whose teams holds one of the
// team keys, by Repo key. A Repo with no single checkout below the roots is
// left out (PROD-PROJ-017).
func (p configPort) ReposForTeams(teams []string) []string {
	var keys []string
	for _, team := range teams {
		keys = append(keys, p.cfg.ReposForTeam(team)...)
	}
	slices.Sort(keys)
	var out []string
	for _, key := range slices.Compact(keys) {
		if repo, ok := p.cfg.CheckoutFor(key); ok {
			out = append(out, repo)
		}
	}
	return out
}

func (p configPort) RepoPrefix(repo string) string { return p.cfg.RepoPrefix(repo) }

func (p configPort) SetUp(repo string) (string, bool) { return p.cfg.SetUp(repo) }

func (p configPort) QA(repo string) (scheduler.QA, error) {
	res, err := p.cfg.Resolve(repo, nil)
	return scheduler.QA(res.QA), err
}

func (p configPort) Merged(repo string, overrides map[string]string) (scheduler.Merged, error) {
	m, err := p.cfg.Merged(repo, overrides)
	return scheduler.Merged{CloseTab: m.CloseTab, KeepWorktree: m.KeepWorktree}, err
}

func (p configPort) RepoForGitHub(slug string) (string, bool) { return p.cfg.CheckoutFor(slug) }

func (p configPort) ResolveRepo(name string) (string, error) { return p.cfg.FindCheckout(name) }

// reviewQueues are the config's queues, as the Scheduler fills them.
func reviewQueues(g *config.Global) []scheduler.Queue {
	var out []scheduler.Queue
	for _, q := range g.ReviewQueues() {
		f := q.PRFilter
		out = append(out, scheduler.Queue{Name: q.Name, Filter: github.Filter{Base: github.QueuePRs,
			Repo: f.Repo, Author: f.Author, AuthorTeam: f.AuthorTeam, ReviewRequested: f.ReviewRequested, Label: f.Label,
			IncludeRegex: f.IncludeRegex, ExcludeRegex: f.ExcludeRegex}})
	}
	return out
}
