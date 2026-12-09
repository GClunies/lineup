package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/lifecycle"
)

// The Scheduler reaches every outside system through these ports. cmd/lineup
// wires them to the real adapters, and the tests wire them to fakes.

// Window is a tab that Rex opened: its session, its window, and its block.
type Window struct{ SessionID, WindowID, BlockID string }

// Status is the program status of a block: its state, such as working or
// idle, the kind of a blocked state, such as question, and its message.
type Status struct{ State, Kind, Msg string }

// Tab is one tab of a session: its window and its label.
type Tab struct{ WindowID, Label string }

// Pane is one block of a tab: its label, and the name and argv of the
// program in its foreground, such as hunk. A script's interpreter is the
// program, and the script is its first argument.
type Pane struct {
	BlockID, Label, Program string
	Args                    []string
}

// Rex is the Rex app, which holds the sessions, tabs, and blocks of the
// Tasks.
type Rex interface {
	// EnsureSession returns the ID of the session with the label. It creates
	// the session when no session has the label.
	EnsureSession(ctx context.Context, label string) (string, error)
	// RenameSession gives the session the label, unless another session has
	// it. A missing session is no error.
	RenameSession(ctx context.Context, session, label string) error
	// NewWindow opens a tab that runs argv. With keep, the tab stays after argv exits.
	NewWindow(ctx context.Context, session, label, cwd string, env map[string]string, argv []string, keep bool) (Window, error)
	// Split opens argv beside block, in block's tab, and keeps the focus on
	// block. It returns the new block.
	Split(ctx context.Context, session, block, cwd string, argv []string) (string, error)
	// NewBlock opens argv in a new block of block's tab and returns the new block.
	NewBlock(ctx context.Context, session, block, cwd string, env map[string]string, argv []string) (string, error)
	// CloseBlock closes one block. Its tab stays while it holds another block.
	CloseBlock(ctx context.Context, session, block string) error
	// CloseWindow closes the tab.
	CloseWindow(ctx context.Context, session, window string) error
	// Tabs returns the tabs of a session in tab order. A missing session has none.
	Tabs(ctx context.Context, session string) ([]Tab, error)
	// RenameWindow gives the tab the label. A missing tab is no error.
	RenameWindow(ctx context.Context, session, window, label string) error
	// MoveWindow moves the tab right after the tab after, or first when after
	// is "". A missing tab is no error.
	MoveWindow(ctx context.Context, session, window, after string) error
	// MoveWindowTo moves the tab to the end of the session to, and its blocks
	// keep running.
	MoveWindowTo(ctx context.Context, session, window, to string) error
	// DestroySession removes the session.
	DestroySession(ctx context.Context, session string) error
	// Blocks returns the IDs of the live blocks in a session. A missing session has none.
	Blocks(ctx context.Context, session string) (map[string]bool, error)
	// Panes returns the blocks of a tab. A block whose process Rex cannot
	// read has no Program.
	Panes(ctx context.Context, session, window string) ([]Pane, error)
	// WindowOf returns the tab that holds the block, in any session.
	WindowOf(ctx context.Context, block string) (string, error)
	// IdleShell reports whether a block holds only a plain tab's shell, with
	// nothing in its foreground. Rex restores every block that way after a
	// restart, so lineup's program in it is gone.
	IdleShell(ctx context.Context, session, block string) (bool, error)
	// LastExit returns the exit code of block's program in a tab that Rex
	// kept after the exit. exited is false while the program runs.
	LastExit(ctx context.Context, session, block string) (code int, exited bool, err error)
	// ProgramStatus reads the status that the program in the block reports.
	// It is the zero Status when the program reports none.
	ProgramStatus(ctx context.Context, session, block string) (Status, error)
	// Type types the text into the block, then presses Enter.
	Type(ctx context.Context, session, block, text string) error
	// Focus shows the block in the Rex app.
	Focus(ctx context.Context, session, window, block string) error
	// Capture reads the block's terminal text.
	Capture(ctx context.Context, session, block string) (string, error)
}

// PRKey names a build Task's PR by its branch. Bot is the review bot that
// gates the Task, or "", so the poll reads the bot's summary only for it.
type PRKey struct{ Repo, Branch, Bot string }

// PRSnapshot is the GitHub adapter's view of one PR, kept opaque here so the
// Scheduler can store it and hand it back for edge detection.
type PRSnapshot struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	// ClosedAt is when the PR merged or closed, or zero while it is open.
	ClosedAt time.Time       `json:"closed_at,omitzero"`
	Raw      json.RawMessage `json:"raw"`
	// MergeCommit and MergedAt are the merge of a merged PR, which its QA
	// Task checks out (ARCH-QA-005).
	MergeCommit string    `json:"merge_commit,omitempty"`
	MergedAt    time.Time `json:"merged_at,omitzero"`
}

// ReviewKey names the PR that a review Task reviews: owner/name and its number.
type ReviewKey struct {
	Repo   string
	Number int
}

// URL is the PR's GitHub URL. A skip compares it without case.
func (k ReviewKey) URL() string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", k.Repo, k.Number)
}

// ReviewSnapshot is the state of a reviewed PR that one poll read.
type ReviewSnapshot struct {
	Repo   string // owner/name as GitHub spells it
	Number int
	URL    string
	Title  string
	State  string // OPEN, MERGED, or CLOSED
	Fork   bool
	Head   string
	Base   string
	// ReviewedAt is when the user last submitted a review, or zero. A pending
	// review is not submitted.
	ReviewedAt time.Time
}

// GitHub reads PRs and teams from GitHub, and merges PRs.
type GitHub interface {
	// RepoSlug reads the owner/name of the GitHub repository of the checkout
	// at repoPath.
	RepoSlug(ctx context.Context, repoPath string) (string, error)
	// ReviewPRs reads each PR by number. A PR that GitHub does not return is absent.
	ReviewPRs(ctx context.Context, keys []ReviewKey) (map[ReviewKey]ReviewSnapshot, error)
	// Poll returns the newest PR for each key. A key with no PR is absent.
	Poll(ctx context.Context, keys []PRKey) (map[PRKey]PRSnapshot, error)
	// Signals compares two snapshots of one PR. prev is nil before the first.
	Signals(prev, cur *PRSnapshot) []lifecycle.Signal
	// Merge merges the PR number in the repository repo, owner/name.
	Merge(ctx context.Context, repo string, number int) error
	// SearchPRs runs every search in one call, as the user, and returns each
	// Key's PRs.
	SearchPRs(ctx context.Context, searches []github.Search) (map[string][]github.PullRequest, error)
	// TeamMembers reads the logins of each team, org/slug.
	TeamMembers(ctx context.Context, teams []string) (map[string][]string, error)
}

// ErrUncommitted is the error of a worktree removal that kept the worktree,
// because the worktree holds uncommitted changes.
var ErrUncommitted = errors.New("the worktree has uncommitted changes")

// ErrNoWorktree is the error of a read in a worktree whose folder is gone.
var ErrNoWorktree = errors.New("the worktree is gone")

// Worktrees adds and removes the worktrees of Tasks.
type Worktrees interface {
	// CreateArgv is the command that creates and sets up the worktree in the Task tab.
	CreateArgv(repo, branch string) []string
	// Path is the folder of the branch's worktree. It is an error when the
	// branch has no worktree.
	Path(ctx context.Context, repo, branch string) (string, error)
	// Remove removes the worktree at path, whatever branch it holds now, or
	// the branch's worktree when no worktree is at path. The error wraps
	// ErrUncommitted when the worktree holds uncommitted changes, and the
	// worktree stays.
	Remove(ctx context.Context, repo, branch, path string) error
	// DiffBase is the merge-base of the worktree's HEAD with the default
	// branch. The error wraps ErrNoWorktree when the worktree's folder is gone.
	DiffBase(ctx context.Context, worktree string) (string, error)
	// Changed lists the files that the worktree changed since its DiffBase,
	// relative to the worktree, sorted: its commits, its uncommitted changes
	// to tracked files, and its untracked files that git does not ignore. The
	// error wraps ErrNoWorktree when the worktree's folder is gone.
	Changed(ctx context.Context, worktree string) ([]string, error)
	// AddReview fetches the PR into the Repo's main checkout, then adds the
	// review worktree, detached at the PR's head, if it is missing. It
	// returns the worktree's path.
	AddReview(ctx context.Context, repo string, pr ReviewPR) (string, error)
	// RemoveReview fetches, then removes the review worktree unless it holds
	// an uncommitted change or a commit that is on no remote. kept reports
	// that the worktree stays.
	RemoveReview(ctx context.Context, repo, path string, pr ReviewPR) (kept bool, err error)
	// AddQA fetches commit, the merge commit, by its SHA into the Repo's main
	// checkout, then adds the QA worktree of PR number, detached at commit, if
	// it is missing. It returns the worktree's path (ARCH-QA-005).
	AddQA(ctx context.Context, repo string, number int, commit string) (string, error)
	// RemoveQA removes the QA worktree unless it holds an uncommitted
	// change. kept reports that the worktree stays.
	RemoveQA(ctx context.Context, repo, path string) (kept bool, err error)
	// Evict commits the uncommitted changes of the build worktree that Remove
	// finds on its branch, then removes it with force. It returns the branch
	// of the commit, or "" with no commit (ARCH-TREE-007).
	Evict(ctx context.Context, repo, branch, path, task string) (string, error)
	// EvictDetached saves the changes and the commits on no remote of the
	// review or QA worktree at path on the new branch lineup/<task>, then
	// removes it with force. It returns that branch, or "" when the worktree
	// had nothing to save (ARCH-TREE-007).
	EvictDetached(ctx context.Context, repo, path, task string) (string, error)
}

// WorkerSpec is what a Harness needs to start a Worker.
type WorkerSpec struct {
	Task string
	// Kind is the Task's Kind. Done is a Stage of both Kinds, so the Stage
	// alone does not tell it.
	Kind      lifecycle.Kind
	Stage     lifecycle.Stage
	Repo      string
	Worktree  string
	Branch    string
	Issue     *Issue
	Text      string
	PRURL     string
	Overrides map[string]string
	// Queue is the review queue that started a review Task, or "" for a
	// review from `lineup review`.
	Queue string
	// Conversation is the ID of the Task's Claude conversation. The Task's
	// first Worker starts it, and a Worker in a new tab resumes it.
	Conversation string
	// Name is the Worker's session name: its Rex tab label with no branch of
	// a Project's tree, because the branch changes when a tab beside it opens
	// or closes (PROD-PROJ-016).
	Name string
	// ReviewCycle is the review bot's score that started a Responding round,
	// or nil.
	ReviewCycle *lifecycle.ReviewCycle
	// Bar is the Task's Landing bar, and Standing is its PR at the latest poll.
	Bar      lifecycle.LandingBar
	Standing lifecycle.Standing
	// Restart is true when the Stage lost a Worker since it began. Steers
	// are the user's steers since the Stage began. Only a Worker in a new
	// conversation gets them, because a resumed one has them already.
	Restart bool
	Steers  []string
	// ReadOnly is true for the Worker of a Done build Task whose worktree
	// lineup removed. It runs in the Repo's main checkout with no tool that
	// writes files.
	ReadOnly bool
	// MergeCommit and MergedAt are the merge that a QA Task checks. Recheck
	// is true for a later check, which goes to the Worker of the first one
	// (PROD-QA-006).
	MergeCommit string
	MergedAt    time.Time
	Recheck     bool
	// Project is the Project that a Lead shapes, and Repos are the main
	// checkouts of its other Repos, which the Lead reads (PROD-PROJ-017).
	Project *Project
	Repos   []string
	// Brief is the Brief of the Project whose run started a build Task, for
	// its Working prompt (PROD-PROJ-009). Results are the lines of a Lead's
	// summary in Project done (PROD-PROJ-014).
	Brief   string
	Results []string
	// Question is the question of a Worker that lineup types into its Lead
	// (PROD-PROJ-010). Only a Lead's spec has one.
	Question *WorkerQuestion
}

// WorkerQuestion is a Worker's question to its Lead: the Worker's Task, its
// title, its Repo, and its Stage, and the question.
type WorkerQuestion struct {
	Task, Title, Repo, Stage, Text string
}

// Harness is the agent program of the Workers. It builds each Worker's
// prompt and command, and reads what each conversation spent.
type Harness interface {
	// Prepare readies a new worktree for the Harness, for example by trusting it.
	Prepare(ctx context.Context, repo, worktree string) error
	// Prompt is the message that gives the Worker w.Stage. It is "" for a
	// Stage with no prompt, such as Review ready.
	Prompt(ctx context.Context, w WorkerSpec) (string, error)
	// Command starts a Worker in a new tab. A prompt starts the conversation
	// w.Conversation with it. No prompt resumes w.Conversation.
	Command(ctx context.Context, w WorkerSpec, prompt string) (argv []string, env map[string]string, err error)
	// HasConversation reports whether the Harness still holds w.Conversation, so a
	// resume finds it. A resume of a missing conversation exits after a few seconds,
	// and Rex then closes the tab with its error.
	HasConversation(ctx context.Context, w WorkerSpec) bool
	// Usage is what the conversation of each spec spent on each local day,
	// in the order of ws. An entry is nil when the usage is unknown: the Task
	// has no conversation, or the Harness holds no transcript of it that it
	// can read.
	Usage(ctx context.Context, ws []WorkerSpec) []DailyUsage
}

// The kinds of Tracker that an Issue can come from.
const (
	KindLinear = "linear"
	KindGitHub = "github"
	KindLocal  = "local"
)

// KindOf reads the Tracker from a typed Issue ID: LOCAL-7, and <PREFIX>-<n>
// for each Repo prefix, such as HOD-3, are local, owner/repo#12 is GitHub,
// and anything else, such as ENG-614, is Linear. The checks ignore case, and
// prefixes are in lower case.
func KindOf(identifier string, prefixes []string) string {
	id := strings.ToLower(identifier)
	switch {
	case strings.HasPrefix(id, "local-"):
		return KindLocal
	case strings.Contains(id, "/") && strings.Contains(id, "#"):
		return KindGitHub
	}
	if p, _, ok := SplitID(id); ok && slices.Contains(prefixes, p) {
		return KindLocal
	}
	return KindLinear
}

// CanonicalID is the one form of an ID: owner/repo#12 as it is, and every
// other ID in upper case, such as ENG-614, LOCAL-7, HOD-3, AH-65, or PR-12.
func CanonicalID(id string) string {
	if KindOf(id, nil) == KindGitHub {
		return id
	}
	return strings.ToUpper(id)
}

var prefixedID = regexp.MustCompile(`^(.+)-([1-9][0-9]*)$`)

// SplitID reads the prefix, in lower case, and n from the ID <prefix>-<n>.
// ok is false for an ID of another form.
func SplitID(id string) (prefix string, n int, ok bool) {
	m := prefixedID.FindStringSubmatch(strings.ToLower(id))
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	return m[1], n, err == nil
}

// Issue is a Tracker Issue as a Task keeps it.
type Issue struct {
	// Kind is the Tracker: KindLinear, KindGitHub, or KindLocal. It is empty
	// in a Record from before Trackers other than Linear.
	Kind       string `json:"kind,omitempty"`
	Workspace  string `json:"workspace"`
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	BranchName string `json:"branch_name"`
	TeamKey    string `json:"team_key"`
	ProjectID  string `json:"project_id,omitempty"`
	// ProjectName is the name of the Issue's Project in the Tracker, or ""
	// for an Issue outside a Project (PROD-WORKER-017).
	ProjectName string `json:"project_name,omitempty"`
	// RepoHint is the Repo that a local Issue names in its repo field.
	RepoHint string `json:"repo_hint,omitempty"`
}

// Tracker is the Kind of Tracker the Issue comes from.
func (is Issue) Tracker() string {
	if is.Kind == "" {
		return KindLinear
	}
	return is.Kind
}

// Project is a Tracker's Project, which a Lead shapes and runs
// (PROD-PROJ-001). Brief is its overview in Linear or its readme on GitHub.
// Issues are its Issues, the oldest first in Linear and in the order of the
// items on GitHub. A Record stores neither, because the user can edit them
// in the Tracker at any time (PROD-PROJ-003).
type Project struct {
	Kind string `json:"kind"`
	// Workspace is the URL key of the Linear workspace, such as acme, which
	// the linear CLI takes as --workspace.
	Workspace string `json:"workspace,omitempty"`
	// ID is the ID of a Linear Project, or the node ID of a GitHub Project.
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	// TeamKeys are the teams of a Linear Project, and Repos the owner/name
	// of each repository of a GitHub Project. The Repos of the Project come
	// from them (PROD-PROJ-017). The Tracker gives Repos at each read, so a
	// Record does not store it.
	TeamKeys []string       `json:"team_keys,omitempty"`
	Repos    []string       `json:"-"`
	Brief    string         `json:"-"`
	Issues   []ProjectIssue `json:"-"`
}

// IssueState is the state of an Issue as a run reads it: open, completed,
// or canceled. A duplicate is canceled.
type IssueState string

// The states of an Issue.
const (
	IssueOpen      IssueState = "open"
	IssueCompleted IssueState = "completed"
	IssueCanceled  IssueState = "canceled"
)

// ProjectIssue is an Issue of a Project, with the Issues that block it in
// any Project (PROD-PROJ-007).
type ProjectIssue struct {
	Identifier string
	State      IssueState
	BlockedBy  []Dependency
}

// Dependency is an Issue that blocks an Issue of a Project.
type Dependency struct {
	Identifier string
	State      IssueState
}

// ErrNoProject is the error of a Project read that no Tracker matched.
var ErrNoProject = errors.New("no Project")

// NewProject is the Project that lineup shape --new creates: its name, and
// the Linear team or the GitHub repository that it belongs to
// (PROD-PROJ-023, PROD-PROJ-032).
type NewProject struct {
	Name string
	// Team is the key of the Linear team of a new Linear Project.
	Team string
	// Repo is the owner/name of the repository that a new GitHub Project
	// links to.
	Repo string
}

// Tracker reads and writes the Issues and the Projects of the Trackers.
type Tracker interface {
	// Lookup finds the Issue in the Tracker of the given Kind, or in the one
	// that KindOf reads from the identifier when kind is empty.
	Lookup(ctx context.Context, kind, identifier string) (Issue, error)
	// Begin assigns the Issue to the user.
	Begin(ctx context.Context, is Issue) error
	// SetStatus writes the mapped status for a lifecycle event, or nothing when the map has none.
	SetStatus(ctx context.Context, is Issue, event string) error
	// Description reads the Issue's description, as Markdown.
	Description(ctx context.Context, is Issue) (string, error)
	// CreateFix files the fix Issue of a QA Task, assigned to the user, in
	// the Tracker of build, the build Task's Issue: in its Linear team and
	// Project, in its GitHub repository, or in the Local Tracker with repo,
	// the Repo's key. A nil build, of an ad hoc Task, files the Issue in the
	// Repo Tracker of repo: the first of its teams, its GitHub repository,
	// or else the Local Tracker (PROD-QA-011).
	CreateFix(ctx context.Context, build *Issue, repo, title, description string) (Issue, error)
	// Project reads the Project that ref names, with its Brief and its
	// Issues. ref is a name, an ID, or a URL. With an empty kind, the ref
	// names the Tracker. The error is ErrNoProject when no Tracker holds a
	// Project of the ref (ARCH-TRACK-007).
	Project(ctx context.Context, kind, ref string) (Project, error)
	// ProjectsOn lists the Kinds of the Trackers whose Projects are on:
	// Linear with a signed-in workspace, and GitHub once it is a Tracker
	// (PROD-PROJ-024).
	ProjectsOn(ctx context.Context) []string
	// CreateProject creates the empty Project in the Tracker of kind
	// (PROD-PROJ-023).
	CreateProject(ctx context.Context, kind string, np NewProject) (Project, error)
	// CompleteProject marks the Project completed (PROD-PROJ-014).
	CompleteProject(ctx context.Context, p Project) error
}

// Config reads lineup's configuration.
type Config interface {
	// Policy is the policy of a Task in the Repo with the overrides. A bad
	// override is an error.
	Policy(repo string, overrides map[string]string) (lifecycle.Policy, error)
	// RepoForIssue picks the Repo that the Issue maps to. The error wraps
	// ErrNoRepo when no mapping exists, and says why. It is a *RepoAsk when
	// the Issue fits more than one Repo and nothing in it picks one.
	RepoForIssue(ctx context.Context, is Issue) (repo string, err error)
	// PickedRepo records the Repo that the user passed for the Issue, so
	// that the next add finds it in the Issue.
	PickedRepo(ctx context.Context, is Issue, repo string) error
	// ResolveRepo turns a name such as "data", an owner/repo key, or a path
	// into a Repo's main checkout.
	ResolveRepo(name string) (string, error)
	// RepoTracker is the Kind of Tracker whose Issues the Repo takes, or ""
	// for a Repo that takes none, and the Repo's owner/repo key.
	RepoTracker(repo string) (key, tracker string)
	// ReposForTeams lists the main checkout of each Repo whose teams holds one
	// of the Linear team keys, by Repo key. A Repo with no single checkout
	// below the roots is left out (PROD-PROJ-017).
	ReposForTeams(teams []string) []string
	// Teams lists the Linear team keys of the teams list of the Repo key
	// (PROD-PROJ-032).
	Teams(key string) []string
	// RepoForGitHub picks the checkout below the roots whose origin is the
	// GitHub repository owner/name. ok is false when none is.
	RepoForGitHub(slug string) (repo string, ok bool)
	// RepoPrefix is the prefix of the Repo's Local Issue and ad hoc Task IDs,
	// in lower case, such as hod, or "" for LOCAL-<n> and AH-<n>.
	RepoPrefix(repo string) string
	// SetUp reports whether the Repo has its own [repos."owner/repo"]
	// table, which a build Task needs, and the Repo's owner/repo key.
	SetUp(repo string) (key string, ok bool)
	// QA is the [qa] table of the Repo's layer. It reads files, so only
	// lanes and API handlers call it.
	QA(repo string) (QA, error)
	// Merged is what lineup does after the PR of a build Task in the Repo
	// merges, from the Repo's [merged] tables and the Task's overrides. An
	// error comes with a value that the caller can still use: the value of
	// the tables, without the bad override.
	Merged(repo string, overrides map[string]string) (Merged, error)
}

// Merged is what lineup does with a build Task's tab after its PR merges,
// and how long it keeps the worktree of a Done Task.
type Merged struct {
	// CloseTab closes the tab once the Worker is not busy.
	CloseTab bool
	// KeepWorktree is how long lineup keeps the worktree after the tab's
	// close, or after a removal that finds work in it.
	KeepWorktree time.Duration
}

// LocalIssues is the Local Tracker's folder, as the ad hoc Task IDs need it.
type LocalIssues interface {
	// Highest is the highest n of the Local Issues <prefix>-<n>, or 0.
	Highest(prefix string) (int, error)
}
