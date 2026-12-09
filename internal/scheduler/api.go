package scheduler

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// Request is one call over the Scheduler's Unix socket. Each op reads only
// the fields it names.
type Request struct {
	Op    string `json:"op"`
	Task  string `json:"task,omitempty"`
	Issue string `json:"issue,omitempty"`
	Kind  string `json:"kind,omitempty"` // the Tracker of the Issue, read from the ID when empty, or of a new Project
	Repo  string `json:"repo,omitempty"`
	Text  string `json:"text,omitempty"`
	Stage string `json:"stage,omitempty"`
	Key   string `json:"key,omitempty"`
	Value string `json:"value,omitempty"`
	N     int    `json:"n,omitempty"`
	// OverThreshold is the user's yes to an add past the build threshold, to a
	// shape past the projects threshold, or to a review past the review
	// threshold (PROD-LIFE-003).
	OverThreshold bool `json:"over_threshold,omitempty"`
	// Set is the configuration that an add overrides for its Task, as lineup
	// set does, for example skill=pr-explain.
	Set map[string]string `json:"set,omitempty"`
	// URL is the PR that a review op names.
	URL string `json:"url,omitempty"`
	// URLs are the PRs that reviews-start starts.
	URLs []string `json:"urls,omitempty"`
	// Usage asks ls for each Task's usage.
	Usage bool `json:"usage,omitempty"`
	// Stats is what a stats op counts, and Log is the window of a log op.
	Stats *StatsQuery `json:"stats,omitempty"`
	Log   *StatsQuery `json:"log,omitempty"`
	// Block and Dir are the Rex block and the folder of a statusline call,
	// or of a close with no Task (PROD-TABS-021).
	Block string `json:"block,omitempty"`
	Dir   string `json:"dir,omitempty"`
	// About is the Task that a Lead's ask is about, and Cite is the heading
	// of the Brief that a Lead's answer cites (PROD-PROJ-010, PROD-PROJ-011).
	About string `json:"about,omitempty"`
	Cite  string `json:"cite,omitempty"`
	// New asks a shape to create its Project first, and Team is the Linear
	// team of the new Project (PROD-PROJ-023, PROD-PROJ-032).
	New  bool   `json:"new,omitempty"`
	Team string `json:"team,omitempty"`
}

// Response is the Scheduler's answer to one Request. OK is false when the
// op failed, and Error says why. Data is the op's result as JSON.
type Response struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	// Ask is set when the error is a RepoAsk.
	Ask *RepoAsk `json:"ask,omitempty"`
	// Over is set when the error is an OverThresholdError.
	Over *lifecycle.OverThresholdError `json:"over,omitempty"`
}

// TaskDetail is a Task as lineup show shows it.
type TaskDetail struct {
	TaskView
	Branch string `json:"branch"`
	// Bar is the Landing bar's checklist, one line for each item.
	Bar []string `json:"bar,omitempty"`
	// Files are the files that a build Task's worktree changed since its
	// DiffBase, relative to the worktree, sorted.
	Files  []string      `json:"files,omitempty"`
	Events []store.Event `json:"events"`
}

// ErrNoRepo is the error of an Issue or a PR that no Repo maps to.
var ErrNoRepo = errors.New("no Repo mapping")

// ErrNotSetUp refuses a build Task in a Repo with no [repos."owner/repo"]
// table. The Orchestrator sets the Repo up with lineup repo init.
var ErrNotSetUp = errors.New("repo not set up")

// RepoAsk is the error of an add whose Issue fits more than one Repo, when
// nothing in the Issue picks one. The user picks one of Repos.
type RepoAsk struct {
	Issue string   `json:"issue"`
	Repos []string `json:"repos"`
}

// Error names the Repos that fit, and the add that picks one.
func (e *RepoAsk) Error() string {
	return fmt.Sprintf("%s fits more than one Repo, so pick a Repo: %s. Then run lineup add --repo <repo> %s",
		e.Issue, strings.Join(e.Repos, ", "), e.Issue)
}

// drafts is the detail of the drafts flag, which the Board's row shows.
func drafts(n int) string {
	if n == 1 {
		return "1 reply to approve"
	}
	return fmt.Sprintf("%d replies to approve", n)
}

// maxQuestion is the most characters of a Worker's question that the Task keeps.
const maxQuestion = 300

// Serve accepts connections on the socket until ctx ends.
func (s *Scheduler) Serve(ctx context.Context, path string) error {
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); ln.Close() }()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go s.serveConn(ctx, conn)
	}
}

func (s *Scheduler) serveConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	enc := json.NewEncoder(conn)
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var req Request
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			enc.Encode(Response{Error: "bad request: " + err.Error()})
			continue
		}
		if req.Op == "watch" {
			s.watch(ctx, enc)
			return
		}
		data, err := s.Handle(ctx, req)
		resp := Response{OK: err == nil}
		if err != nil {
			resp.Error = err.Error()
			errors.As(err, &resp.Ask)
			errors.As(err, &resp.Over)
		} else if data != nil {
			resp.Data, _ = json.Marshal(data)
		}
		if enc.Encode(resp) != nil {
			return
		}
	}
}

func (s *Scheduler) watch(ctx context.Context, enc *json.Encoder) {
	ch := make(chan BoardView, 1)
	s.call(func() { s.watchers[ch] = struct{}{}; ch <- s.view() })
	defer s.call(func() { delete(s.watchers, ch) })
	for {
		select {
		case <-ctx.Done():
			return
		case v := <-ch:
			if enc.Encode(v) != nil {
				return
			}
		}
	}
}

// Handle runs one request. The CLI and the Board reach it through the socket.
// An ID in the request can come in any case.
func (s *Scheduler) Handle(ctx context.Context, req Request) (any, error) {
	req.Issue = CanonicalID(req.Issue)
	switch req.Op {
	case "ls":
		var v BoardView
		var ws []WorkerSpec
		s.call(func() {
			v = s.view()
			if req.Usage {
				for _, t := range v.Tasks {
					ws = append(ws, s.recs[t.ID].usageSpec())
				}
			}
		})
		if req.Usage {
			for i, u := range s.d.Harness.Usage(ctx, ws) {
				v.Tasks[i].Usage = u.Total()
			}
		}
		return v, nil
	case "show":
		return s.show(ctx, req.Task)
	case "ticket":
		return s.ticket(ctx, req.Task)
	case "stats":
		return s.stats(ctx, req.Stats)
	case "log":
		return s.log(ctx, req.Log)
	case "add":
		return s.add(ctx, req, "")
	case "shape":
		return s.shape(ctx, req)
	case "run", "run-stop":
		return s.run(ctx, req)
	case "next-id":
		return s.nextIssueID(req.Repo)
	case "review":
		return s.review(ctx, req.URL, req.OverThreshold)
	case "reviews":
		return s.reviews(ctx)
	case "poll":
		// The poll outlives the request, so it runs on the Scheduler's context.
		s.call(func() { go s.poll(s.ctx, nil) })
		return nil, nil
	case "reviews-start":
		return s.startWaiting(req.URLs)
	case "reviews-skip":
		return s.skip(ctx, req.URL)
	case "reviews-unskip":
		return s.unskip(req.URL)
	case "reviews-pause", "reviews-resume":
		return nil, s.pauseReviews(req.Op == "reviews-pause")
	case "threshold":
		// lineup threshold writes the config file first, so this value holds
		// only until the next start, which reads the file.
		k, err := lifecycle.ParseThresholdKind(req.Key)
		if err != nil {
			return nil, err
		}
		n, err := lifecycle.ParseThreshold(req.Value)
		if err != nil {
			return nil, fmt.Errorf("the %s threshold: %w", k, err)
		}
		s.call(func() {
			s.board.Thresholds[k] = n
			s.publish()
		})
		return nil, nil
	case "merge":
		return nil, s.signal(req.Task, lifecycle.PRMerge{})
	case "close":
		id := req.Task
		if id == "" {
			var err error
			if id, err = s.here(ctx, req.Block, req.Dir); err != nil {
				return nil, err
			}
		}
		return s.closeTask(ctx, id)
	case "archive":
		return nil, s.with(req.Task, func(r *Record) error {
			if r.Stage != lifecycle.Done {
				return &lifecycle.NotAllowedError{Signal: "archive", Stage: r.Stage}
			}
			if !r.Archived {
				if r.keepsWork() {
					if err := s.apply(r, lifecycle.TaskClosed{}, ""); err != nil {
						return err
					}
				}
				r.Archived = true
				s.save(r, store.Event{TaskID: r.ID, At: s.now(), Signal: "archive", From: r.Stage.String(), To: r.Stage.String()})
			}
			return nil
		})
	case "rerun":
		stage, err := lifecycle.ParseStage(req.Stage)
		if err != nil {
			return nil, err
		}
		return nil, s.signal(req.Task, lifecycle.Rerun{Stage: stage})
	case "set":
		return nil, s.with(req.Task, func(r *Record) error {
			if r.Overrides == nil {
				r.Overrides = map[string]string{}
			}
			r.Overrides[req.Key] = req.Value
			s.save(r, store.Event{TaskID: r.ID, At: s.now(), Signal: "set", From: r.Stage.String(), To: r.Stage.String(), Detail: req.Key + "=" + req.Value})
			return nil
		})
	case "ask":
		return nil, s.ask(req)
	case "answer":
		return nil, s.answer(ctx, req)
	case "qa":
		// Key is wait, pass, or fail. Value is the <when> of a wait, and Text
		// is the reason, the summary, or the findings.
		return nil, s.verdict(req)
	case "qa-accept":
		return nil, s.signal(req.Task, lifecycle.QAAccept{})
	case "qa-recheck":
		return nil, s.recheck(req.Task)
	case "qa-fix":
		// The data is the ID of the new fix Issue.
		return s.fileFix(ctx, req.Task)
	case "open":
		return s.open(req.Task)
	case "steer", "focus", "capture":
		return s.toWorker(ctx, req)
	case "statusline":
		// Claude Code runs it often, so it reads only the Records (ARCH-HARNESS-012).
		var line string
		s.call(func() {
			if r := s.workerAt(req.Block, req.Dir); r != nil {
				line = r.statusLine()
			}
		})
		return line, nil
	}
	return nil, fmt.Errorf("unknown op %q", req.Op)
}

// find is the Record of the Task that id names in any case. GitHub names
// ignore case, so owner/repo#12 matches in any case too. Only the loop calls
// it.
func (s *Scheduler) find(id string) (*Record, bool) {
	if r, ok := s.recs[CanonicalID(id)]; ok {
		return r, true
	}
	for k, r := range s.recs {
		if strings.EqualFold(k, id) {
			return r, true
		}
	}
	return nil, false
}

// workerAt is the Task whose Worker block is block, else the newest Task
// whose worktree holds dir, or nil. Only the loop calls it.
func (s *Scheduler) workerAt(block, dir string) *Record {
	if r := s.byBlock(block); r != nil {
		return r
	}
	dir = filepath.Clean(dir)
	var found *Record
	for _, r := range s.recs {
		if r.Worktree == "" {
			continue
		}
		wt := filepath.Clean(r.Worktree)
		if dir != wt && !strings.HasPrefix(dir, wt+string(filepath.Separator)) {
			continue
		}
		if found == nil || r.CreatedAt.After(found.CreatedAt) {
			found = r
		}
	}
	return found
}

func (s *Scheduler) with(id string, f func(r *Record) error) error {
	var err error
	s.call(func() {
		r, ok := s.find(id)
		if !ok {
			err = fmt.Errorf("%w: %s", lifecycle.ErrUnknownTask, CanonicalID(id))
			return
		}
		err = f(r)
	})
	return err
}

// closeTask ends the Task and waits for its cleanup. It returns why lineup
// kept the Task's worktree, or "" when lineup kept none (PROD-TABS-020).
func (s *Scheduler) closeTask(ctx context.Context, id string) (string, error) {
	cleaned := make(chan struct{})
	err := s.with(id, func(r *Record) error {
		id = r.ID
		if r.Stage != lifecycle.Done || r.WindowID != "" || r.Worktree != "" {
			if err := s.apply(r, lifecycle.TaskClosed{}, ""); err != nil {
				return err
			}
		}
		// The lane runs the Task's Effects in order, so this runs after the Cleanup.
		s.enqueue(id, func(context.Context) { close(cleaned) })
		return nil
	})
	if err != nil {
		return "", err
	}
	select {
	case <-cleaned:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	r, _ := s.snapshot(id)
	return r.worktreeNote(), nil
}

// errNoTaskHere is the error of here when no Task has the tab or the folder.
var errNoTaskHere = errors.New("no Task has this tab or this folder: run lineup close <task>")

// here is the ID of the Task whose tab holds block, else of the one Task
// whose worktree holds dir (PROD-TABS-021). Rex names the tab outside the
// loop (ARCH-CORE-008). If Rex cannot name it, dir alone decides.
func (s *Scheduler) here(ctx context.Context, block, dir string) (string, error) {
	var window string
	if block != "" {
		var err error
		if window, err = s.d.Rex.WindowOf(ctx, block); err != nil {
			s.d.Log.Warn("the tab of a block", "block", block, "err", err)
		}
	}
	var tab string
	var held []string
	s.call(func() {
		for _, r := range s.list() {
			switch {
			case window != "" && r.WindowID == window:
				tab = r.ID
			case dir != "" && r.Worktree != "" && (dir == r.Worktree || strings.HasPrefix(dir, r.Worktree+string(filepath.Separator))):
				held = append(held, r.ID)
			}
		}
	})
	switch {
	case tab != "":
		return tab, nil
	case len(held) == 1:
		return held[0], nil
	case len(held) > 1:
		return "", fmt.Errorf("more than one Task has this folder: run lineup close <task> with one of %s", strings.Join(held, ", "))
	}
	return "", errNoTaskHere
}

func (s *Scheduler) signal(id string, sig lifecycle.Signal) error {
	return s.with(id, func(r *Record) error { return s.apply(r, sig, "") })
}

// show is the detail of the Task. A build Task's detail lists the files that
// its worktree changed, and none when the folder is gone (PROD-WORKER-016).
// git reads them outside the loop, so a slow git holds up no other Task.
func (s *Scheduler) show(ctx context.Context, id string) (TaskDetail, error) {
	var d TaskDetail
	var w WorkerSpec
	var build string // the worktree of a build Task
	err := s.with(id, func(r *Record) error {
		d.TaskView, d.Branch, d.Bar, w = r.view(), r.Branch, r.checklist(), r.usageSpec()
		if r.Review == nil && r.Kind != lifecycle.KindQA {
			build = r.Worktree
		}
		return nil
	})
	if err != nil {
		return d, err
	}
	d.Usage = s.d.Harness.Usage(ctx, []WorkerSpec{w})[0].Total()
	if build != "" {
		switch files, err := s.d.Worktrees.Changed(ctx, build); {
		case err == nil:
			d.Files = files
		case !errors.Is(err, ErrNoWorktree):
			s.d.Log.Warn("changed files", "task", d.ID, "err", err)
		}
	}
	d.Events, err = s.d.Store.Events(d.ID)
	return d, err
}

// ticket is the Task's ticket as Markdown: its Issue's description from the
// Tracker, or the request of an ad hoc Task, which stands for its Issue
// (PROD-BOARD-012).
func (s *Scheduler) ticket(ctx context.Context, id string) (string, error) {
	var is *Issue
	var text string
	err := s.with(id, func(r *Record) error {
		if r.Issue != nil {
			c := *r.Issue
			is = &c
		}
		text = r.Text
		return nil
	})
	if err != nil || is == nil {
		return text, err
	}
	return s.d.Tracker.Description(ctx, *is)
}

func (s *Scheduler) toWorker(ctx context.Context, req Request) (any, error) {
	var r Record
	err := s.with(req.Task, func(p *Record) error {
		r = *p
		if p.BlockID == "" {
			return fmt.Errorf("%s has no open tab", p.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	switch req.Op {
	case "steer":
		if r.Job != JobWorker {
			return nil, fmt.Errorf("%s has no live Worker", r.ID)
		}
		if err := s.d.Rex.Type(ctx, r.SessionID, r.BlockID, req.Text); err != nil {
			return nil, err
		}
		// A restart replays the Stage's steers, so each one is an event.
		return nil, s.with(r.ID, func(p *Record) error {
			s.save(p, store.Event{TaskID: p.ID, At: s.now(), Signal: steerSignal, From: p.Stage.String(), To: p.Stage.String(), Detail: req.Text})
			return nil
		})
	case "focus":
		return nil, s.d.Rex.Focus(ctx, r.SessionID, r.WindowID, r.BlockID)
	}
	return s.d.Rex.Capture(ctx, r.SessionID, r.BlockID)
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// add starts the Task of req. lead is the Lead whose run starts it, or "".
// A start of a run fails with errRunStopped once the Lead left Running, and
// with errStarted for an Issue that has a Task, so the stop and the check
// happen in the loop with the add.
func (s *Scheduler) add(ctx context.Context, req Request, lead string) (TaskView, error) {
	r := &Record{Text: strings.TrimSpace(req.Text), CreatedAt: s.now(), StageSince: s.now()}
	var err error
	if req.Repo != "" {
		if r.Repo, err = s.d.Config.ResolveRepo(req.Repo); err != nil {
			return TaskView{}, err
		}
	}
	picked := r.Repo != ""
	switch {
	case req.Issue != "":
		is, err := s.d.Tracker.Lookup(ctx, req.Kind, req.Issue)
		if err != nil {
			return TaskView{}, err
		}
		r.Issue, r.ID, r.Title, r.Branch = &is, is.Identifier, is.Title, is.BranchName
		if !picked {
			if r.Repo, err = s.d.Config.RepoForIssue(ctx, is); errors.Is(err, ErrNoRepo) {
				return TaskView{}, fmt.Errorf("%w: pass a repo", err)
			} else if err != nil {
				return TaskView{}, err
			}
		}
	case r.Text != "":
		if r.Repo == "" {
			return TaskView{}, errors.New("a Task without an Issue needs a repo")
		}
		r.Title = textTitle(r.Text)
	default:
		return TaskView{}, errors.New("add needs an Issue or a text")
	}
	key, ok := s.d.Config.SetUp(r.Repo)
	if !ok {
		return TaskView{}, fmt.Errorf("%w: %s", ErrNotSetUp, key)
	}
	if is := r.Issue; is != nil {
		switch key, tracker := s.d.Config.RepoTracker(r.Repo); tracker {
		case is.Tracker():
		case "":
			return TaskView{}, fmt.Errorf("repo has no tracker: %s", key)
		default:
			return TaskView{}, fmt.Errorf("%s takes Issues only from its Tracker %s, and %s is a %s Issue", key, tracker, is.Identifier, is.Tracker())
		}
		if picked {
			if err := s.d.Config.PickedRepo(ctx, *is, r.Repo); err != nil {
				return TaskView{}, err
			}
		}
	}
	// Resolving the overrides checks them, so a bad one fails the add.
	policy, err := s.d.Config.Policy(r.Repo, req.Set)
	if err != nil {
		return TaskView{}, err
	}
	var v TaskView
	err = s.withLoop(func() error {
		adHoc := 0
		if r.ID == "" {
			slug := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(r.Title), "-"), "-")
			if len(slug) > 40 {
				slug = strings.Trim(slug[:40], "-")
			}
			if prefix := s.d.Config.RepoPrefix(r.Repo); prefix != "" {
				id, err := s.nextLocalID(prefix)
				if err != nil {
					return err
				}
				r.ID, r.Branch = id, strings.TrimSuffix(strings.ToLower(id)+"-"+slug, "-")
			} else {
				r.ID, adHoc = s.nextID("AH")
				r.Branch = "lineup/" + strings.ToLower(r.ID) + "-" + slug
			}
		}
		// A Task whose Issue is in a Project opens in the Project's session,
		// also before the Project has a Lead (PROD-PROJ-015).
		session := key
		if r.Issue != nil && r.Issue.ProjectName != "" {
			session = projectSession(r.Issue.ProjectName)
		}
		if lead != "" {
			l, ok := s.recs[lead]
			if !ok || l.Stage != lifecycle.Running {
				return errRunStopped
			}
			if _, ok := s.find(r.ID); ok {
				return errStarted
			}
			// A Task that a run starts belongs to the Lead's Project, also
			// when its Tracker names another Project or none for the Issue
			// (PROD-BOARD-029, PROD-WORKER-017).
			if r.Issue != nil && l.Project != nil {
				r.Issue.ProjectName = l.Project.Name
			}
			// A Task of a run opens in the Project's session (PROD-PROJ-015).
			session = l.Session
		}
		if old, ok := s.find(r.ID); ok {
			if r.Issue != nil && (old.Issue == nil || old.Issue.Tracker() != r.Issue.Tracker()) {
				return fmt.Errorf("%s is already the ID of another Task: give the %s Issue another ID", r.ID, r.Issue.Tracker())
			}
			if old.keepsTab() {
				return fmt.Errorf("%s is Done and keeps its tab: close its tab first with lineup close %s", r.ID, r.ID)
			}
			if old.keepsWork() {
				return fmt.Errorf("%s is Done and keeps its worktree: remove it first with lineup close %s", r.ID, r.ID)
			}
			if old.Stage != lifecycle.Done {
				return fmt.Errorf("%s is already on the Board", r.ID)
			}
		}
		t, effects, err := s.board.Add(r.ID, policy, req.OverThreshold)
		if err != nil {
			return err
		}
		if adHoc > 0 {
			s.d.Store.SetSetting("next_id", strconv.Itoa(adHoc+1))
		}
		r.RepoLabel = repoLabel(r.Repo, s.repos())
		r.Session = session
		r.Task = *t
		s.board.Tasks[r.ID] = &r.Task
		r.Overrides = maps.Clone(req.Set)
		r.Lead = lead
		s.recs[r.ID] = r
		s.transition(r, store.Event{Signal: "add", Detail: overrides(req.Set)}, effects)
		v = r.view()
		return nil
	})
	return v, err
}

// overrides names the overrides of an add, for example "pr=false skill=x".
func overrides(set map[string]string) string {
	var kv []string
	for _, k := range slices.Sorted(maps.Keys(set)) {
		kv = append(kv, k+"="+set[k])
	}
	return strings.Join(kv, " ")
}

func (s *Scheduler) withLoop(f func() error) error {
	var err error
	s.call(func() { err = f() })
	return err
}

// nextID is the ID that the ad hoc Task counter gives next, and the counter's
// number in it. The add saves the counter once its Task is on the Board, so a
// refused add takes no number. Only the loop calls it.
func (s *Scheduler) nextID(prefix string) (string, int) {
	n := 1
	if cur, _ := s.d.Store.Setting("next_id"); cur != "" {
		n, _ = strconv.Atoi(cur)
	}
	return fmt.Sprintf("%s-%d", prefix, n), n
}

// nextLocalID is <PREFIX>-<n>, with n one more than the highest n of the
// prefix among the Local Issues and every Task in the store. Only the loop
// calls it.
func (s *Scheduler) nextLocalID(prefix string) (string, error) {
	hi := 0
	if s.d.LocalIssues != nil {
		var err error
		if hi, err = s.d.LocalIssues.Highest(prefix); err != nil {
			return "", fmt.Errorf("read the Local Issues: %w", err)
		}
	}
	for id := range s.recs {
		if p, n, ok := SplitID(id); ok && p == prefix {
			hi = max(hi, n)
		}
	}
	return fmt.Sprintf("%s-%d", strings.ToUpper(prefix), hi+1), nil
}

// nextIssueID is the ID that the next Local Issue of the named Repo takes:
// <PREFIX>-<n> for a Repo with a prefix, and LOCAL-<n> for any other Repo
// or no name.
func (s *Scheduler) nextIssueID(name string) (string, error) {
	prefix := KindLocal
	if name != "" {
		repo, err := s.d.Config.ResolveRepo(name)
		if err != nil {
			return "", err
		}
		prefix = cmp.Or(s.d.Config.RepoPrefix(repo), prefix)
	}
	var id string
	err := s.withLoop(func() error {
		var err error
		id, err = s.nextLocalID(prefix)
		return err
	})
	return id, err
}

// repos lists the Repo of every Task. Only the loop calls it.
func (s *Scheduler) repos() []string {
	var out []string
	for _, o := range s.recs {
		out = append(out, o.Repo)
	}
	return out
}
