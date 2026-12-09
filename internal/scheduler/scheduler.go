// Package scheduler is `lineup serve`: it owns all Task state, applies the
// lifecycle, starts Workers, and reads Signals.
package scheduler

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/harness/claude"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// Deps holds the ports and the settings of a Scheduler.
type Deps struct {
	Rex       Rex
	GitHub    GitHub
	Worktrees Worktrees
	Harness   Harness
	Tracker   Tracker
	Config    Config
	// LocalIssues is the Local Tracker's folder. nil holds no Issues.
	LocalIssues LocalIssues
	Store       *store.Store
	// Thresholds are the counts that a start past asks first, from
	// [thresholds] (ARCH-LIFE-005). A kind that is missing has none.
	Thresholds   lifecycle.Thresholds
	PollInterval time.Duration
	// Queues are the review queues that each full poll fills, in the order
	// that they pick PRs.
	Queues []Queue
	// StateHome is the XDG state folder. A review Worker gets it as
	// XDG_STATE_HOME, so the Scheduler finds pr-review's record where the
	// Worker writes it.
	StateHome string
	// BoardCache is where the Scheduler writes the latest BoardView, so the
	// Board paints from disk before it connects.
	BoardCache string
	Log        *slog.Logger
	Now        func() time.Time
	// PromptWait is how long a Stage prompt waits on a Worker that has sent no
	// status before the Task gets a flag. 0 means a minute.
	PromptWait time.Duration
}

// RexEventKind is what happened in a Rex block.
type RexEventKind int

// The kinds of a RexEvent.
const (
	EvStatus RexEventKind = iota // the program reported a status
	EvExited                     // the program exited
	EvClosed                     // the block closed
)

// RexEvent is one event of a Rex block. ExitCode is set for EvExited, and
// Status for EvStatus.
type RexEvent struct {
	Kind     RexEventKind
	BlockID  string
	ExitCode int
	Status   Status
}

// Scheduler owns the Record of each Task. One loop goroutine changes the
// Records, and the Effects of each Task run on its own lane (ARCH-CORE-008).
type Scheduler struct {
	d        Deps
	inbox    chan func()
	board    *lifecycle.Board
	recs     map[string]*Record
	lanes    map[string]chan func(context.Context)
	watchers map[chan BoardView]struct{}
	// orphans holds Rex events for blocks the loop does not know yet: a fast
	// program can exit before NewWindow returns its block ID.
	orphans map[string][]orphan
	ctx     context.Context

	locksMu   sync.Mutex
	repoLocks map[string]*sync.Mutex

	filling atomic.Bool
	// paused is `lineup reviews pause`: no fill starts a review.
	paused bool
	// waiting holds the PRs that the last fill held back at the review
	// threshold, first to start first (PROD-REVIEW-007).
	waiting []fillAdd
	// skips are the PRs that `lineup reviews skip` holds out of every queue.
	// Only the loop writes it, and it replaces the slice instead of editing it,
	// so a published view can share it.
	skips []github.Skip
	// members holds the logins of the queues' author teams, read at membersAt.
	members   map[string][]string
	membersAt time.Time
	// sideChecks holds each Task whose side pane check waits on its lane.
	sideChecks map[string]bool
	// fixing holds each QA Task whose fix Issue the Tracker files now.
	fixing map[string]bool
	// runSteps holds each Lead whose run step waits on its lane.
	runSteps map[string]bool
	// asking holds each Lead whose delivery of a Worker's question waits on
	// its lane.
	asking map[string]bool
	// layouts holds the tree of each Project's session that its last
	// layout step was queued for (ARCH-REX-013).
	layouts map[string][]projectTab
}

type orphan struct {
	at time.Time
	ev RexEvent
}

// New loads the Tasks from the store. It converts each Record from an older
// lineup, and moves each Record to its canonical ID (ARCH-STATE-003,
// ARCH-STATE-004).
func New(d Deps) (*Scheduler, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	s := &Scheduler{
		d: d, inbox: make(chan func()), board: lifecycle.NewBoard(d.Thresholds),
		recs: map[string]*Record{}, lanes: map[string]chan func(context.Context){},
		watchers: map[chan BoardView]struct{}{}, orphans: map[string][]orphan{},
		repoLocks: map[string]*sync.Mutex{}, sideChecks: map[string]bool{}, fixing: map[string]bool{},
		runSteps: map[string]bool{}, asking: map[string]bool{}, layouts: map[string][]projectTab{},
	}
	paused, err := d.Store.Setting(pausedKey)
	if err != nil {
		return nil, err
	}
	s.paused, _ = strconv.ParseBool(paused)
	rows, err := d.Store.Skips()
	if err != nil {
		return nil, err
	}
	for _, k := range rows {
		s.skips = append(s.skips, github.Skip(k))
	}
	raw, err := d.Store.Tasks()
	if err != nil {
		return nil, err
	}
	var removed []*Record
	for id, data := range raw {
		data, never, err := migrate(data)
		if err != nil {
			return nil, fmt.Errorf("task %s: %w", id, err)
		}
		r := &Record{}
		if err := json.Unmarshal(data, r); err != nil {
			return nil, fmt.Errorf("task %s: %w", id, err)
		}
		if err := s.canonicalize(id, r); err != nil {
			return nil, fmt.Errorf("task %s: %w", id, err)
		}
		s.recs[r.ID] = r
		s.board.Tasks[r.ID] = &r.Task
		if never {
			removed = append(removed, r)
		}
	}
	for _, r := range removed {
		s.save(r, store.Event{TaskID: r.ID, At: s.now(), Signal: "remove", From: legacyQueued.name, To: r.Stage.String(), Detail: "never started"})
	}
	return s, nil
}

// canonicalize gives a Record stored under an ID in lower case, such as
// ah-65 or local-7, the canonical ID, and its Issue the canonical
// Identifier. It moves the Record's rows and events to the new ID in one
// write, so a second start finds nothing to change.
func (s *Scheduler) canonicalize(id string, r *Record) error {
	canon := CanonicalID(id)
	if canon == id {
		return nil
	}
	r.ID = canon
	if r.Issue != nil {
		r.Issue.Identifier = CanonicalID(r.Issue.Identifier)
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.d.Store.Rename(id, canon, data)
}

// Run recovers lost Workers, then serves until ctx ends.
func (s *Scheduler) Run(ctx context.Context, events <-chan RexEvent) error {
	s.ctx = ctx
	s.recover(ctx)
	s.publish()
	tick := time.NewTicker(s.d.PollInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case f := <-s.inbox:
			f()
		case ev, ok := <-events:
			if !ok {
				return errors.New("rex event stream ended")
			}
			s.onRex(ev)
		case <-tick.C:
			s.flagSilentPrompts()
			s.tidy()
			s.clockQA()
			s.checkSides()
			s.runProjects()
			s.routeQuestions()
			s.layoutProjects()
			go s.poll(ctx, nil)
		}
	}
}

// call runs f on the loop goroutine and waits. Only lanes and API handlers
// call it, never the loop itself.
func (s *Scheduler) call(f func()) {
	done := make(chan struct{})
	s.inbox <- func() { f(); close(done) }
	<-done
}

func (s *Scheduler) now() time.Time { return s.d.Now() }

func (s *Scheduler) pend(r *Record, stage lifecycle.Stage) {
	r.Pending, r.PendingSince = &stage, s.now()
}

// flagSilentPrompts flags each Task whose prompt waits too long for the Worker
// to report. An untyped prompt stays unsent, because the Scheduler cannot tell
// that the Worker is ready.
func (s *Scheduler) flagSilentPrompts() {
	wait := cmp.Or(s.d.PromptWait, time.Minute)
	for _, r := range s.list() {
		if r.awaitsStatus() && s.now().Sub(r.PendingSince) >= wait {
			s.apply(r, lifecycle.PromptStalled{Stage: r.Stage}, "")
		}
	}
}

// apply runs one Signal through the reducer, then records the change.
func (s *Scheduler) apply(r *Record, sig lifecycle.Signal, detail string) error {
	from, flag, flagDetail, outcome := r.Stage, r.Flag, r.FlagDetail, r.Outcome
	effects, err := s.board.Apply(r.ID, sig)
	if err != nil {
		return err
	}
	if r.Stage == from && r.Flag == flag && r.FlagDetail == flagDetail && r.Outcome == outcome && len(effects) == 0 {
		return nil
	}
	s.transition(r, store.Event{Signal: sig.Name(), From: from.String(), Detail: detail}, effects)
	return nil
}

// transition records a change of the Task: it saves ev with the Task's new
// Stage, and queues the Effects on the Task's lane. ev.From is "" for a Task
// that the change put on the Board. An empty ev.Detail takes the Task's flag.
func (s *Scheduler) transition(r *Record, ev store.Event, effects []lifecycle.Effect) {
	ev.TaskID, ev.At, ev.To = r.ID, s.now(), r.Stage.String()
	moved := ev.From != ev.To
	if moved {
		r.StageSince = ev.At

		if r.Stage == lifecycle.Done {
			s.markMerged(r)
		}
	}
	for _, e := range effects {
		if p, ok := e.(lifecycle.PromptWorker); ok {
			s.pend(r, p.Stage)
		}
	}
	if r.Pending != nil && *r.Pending != r.Stage {
		r.Pending = nil
	}
	if r.Flag != lifecycle.ReasonQuestion {
		r.About = ""
	}
	if ev.Detail == "" {
		ev.Detail = string(r.Flag)
		if r.FlagDetail != "" {
			ev.Detail += ": " + r.FlagDetail
		}
	}
	s.d.Log.Info("transition", "task", r.ID, "signal", ev.Signal, "from", ev.From, "to", ev.To, "detail", ev.Detail)
	s.save(r, ev)
	if len(effects) > 0 {
		s.enqueue(r.ID, func(ctx context.Context) {
			for _, e := range effects {
				s.exec(ctx, r.ID, e)
			}
		})
	}
	if moved && r.Stage == lifecycle.CIRunning {
		s.replayPR(r)
	}
}

// markMerged readies a build Task that just merged for tidy, when close_tab
// is on for the Task. A tab closes once the Worker is not busy. With no tab,
// the worktree's days start now.
func (s *Scheduler) markMerged(r *Record) {
	if r.Review != nil || r.Outcome != lifecycle.OutcomeMerged {
		return
	}
	m := s.merged(r)
	if !m.CloseTab {
		return
	}
	switch {
	case r.WindowID != "":
		r.CloseAtIdle = true
	case r.Worktree != "":
		r.KeepUntil = s.now().Add(m.KeepWorktree)
	}
}

// merged is the [merged] value of the Task's own Repo and overrides. A bad
// value comes with the value of the file, so lineup warns and acts on it.
func (s *Scheduler) merged(r *Record) Merged {
	m, err := s.d.Config.Merged(r.Repo, r.Overrides)
	if err != nil {
		s.d.Log.Warn("read merged config", "task", r.ID, "err", err)
	}
	return m
}

// replayPR applies the stored PR's pr-seen, so a Task that enters CI running
// moves on now and not at the next poll.
func (s *Scheduler) replayPR(r *Record) {
	if r.PR == nil {
		return
	}
	for _, sig := range s.d.GitHub.Signals(nil, r.PR) {
		if _, open := sig.(lifecycle.PROpen); !open {
			s.apply(r, sig, "")
		}
	}
}

func (s *Scheduler) save(r *Record, events ...store.Event) {
	data, err := json.Marshal(r)
	if err == nil {
		err = s.d.Store.Save(r.ID, data, events)
	}
	if err != nil {
		s.d.Log.Error("save", "task", r.ID, "err", err)
	}
	s.publish()
	if isProjectSession(r.Session) {
		s.layoutLater(r.Session)
	}
}

// enqueue runs f on the Task's lane. Each Task's Effects run in order, and
// no lane blocks the loop.
func (s *Scheduler) enqueue(id string, f func(context.Context)) {
	lane, ok := s.lanes[id]
	if !ok {
		lane = make(chan func(context.Context), 1024)
		s.lanes[id] = lane
		go func() {
			for f := range lane {
				f(s.ctx)
			}
		}()
	}
	lane <- f
}

// snapshot returns a copy of the Record for a lane to read.
func (s *Scheduler) snapshot(id string) (r Record, ok bool) {
	s.call(func() {
		if p, found := s.recs[id]; found {
			r, ok = *p, true
		}
	})
	return r, ok
}

// update runs f on the live Record in the loop and saves it.
func (s *Scheduler) update(id string, f func(r *Record)) {
	s.call(func() {
		if r, ok := s.recs[id]; ok {
			f(r)
			s.save(r)
		}
	})
}

// fail flags the Task with an error from an Effect or a check.
func (s *Scheduler) fail(id string, what string, err error) {
	s.d.Log.Error(what, "task", id, "err", err)
	s.call(func() {
		if r, ok := s.recs[id]; ok {
			s.apply(r, lifecycle.WorkerStatus{State: "error", Detail: what + ": " + err.Error()}, "")
		}
	})
}

func (s *Scheduler) exec(ctx context.Context, id string, e lifecycle.Effect) {
	r, ok := s.snapshot(id)
	if !ok {
		return
	}
	switch e := e.(type) {
	case lifecycle.PromptWorker:
		s.deliver(ctx, id)
	case lifecycle.Merge:
		if r.PR == nil {
			return
		}
		if err := s.d.GitHub.Merge(ctx, r.RepoSlug, r.PR.Number); err != nil {
			s.fail(id, "merge", err)
			return
		}
		s.poll(ctx, []string{id})
	case lifecycle.Cleanup:
		// A QA Worker that gave its verdict can still be finishing its turn.
		if e.WhenIdle && r.workerWorking() {
			s.update(id, func(r *Record) { r.CloseAtIdle = true })
			return
		}
		s.cleanup(ctx, r)
	case lifecycle.StartQA:
		s.startQA(r)
	case lifecycle.CompleteProject:
		if r.Project == nil {
			return
		}
		if err := s.d.Tracker.CompleteProject(ctx, *r.Project); err != nil {
			s.d.Log.Error("complete the Project", "task", id, "project", r.Project.ID, "err", err)
		}
	case lifecycle.TrackerStatus:
		if r.Issue == nil || s.d.Tracker == nil {
			return
		}
		if e.Event == "started" {
			if err := s.d.Tracker.Begin(ctx, *r.Issue); err != nil {
				s.d.Log.Error("assign issue", "task", id, "err", err)
			}
		}
		if err := s.d.Tracker.SetStatus(ctx, *r.Issue, e.Event); err != nil {
			s.d.Log.Error("tracker status", "task", id, "event", e.Event, "err", err)
		}
	}
}

func (s *Scheduler) setup(ctx context.Context, r Record) {
	if r.RepoSlug == "" {
		slug, err := s.d.GitHub.RepoSlug(ctx, r.Repo)
		if err != nil {
			s.setupFailed(r.ID, "repo slug: "+err.Error())
			return
		}
		s.update(r.ID, func(r *Record) { r.RepoSlug = slug })
	}
	session, err := s.d.Rex.EnsureSession(ctx, r.Session)
	if err != nil {
		s.setupFailed(r.ID, "rex session: "+err.Error())
		return
	}
	if r.keptSetupTab() {
		s.closeTab(ctx, r)
	}
	w, err := s.d.Rex.NewWindow(ctx, session, s.newTabLabel(r), r.Repo, nil, s.d.Worktrees.CreateArgv(r.Repo, r.Branch), true)
	if err != nil {
		s.setupFailed(r.ID, "rex tab: "+err.Error())
		return
	}
	s.attach(r.ID, w, JobSetup)
}

// attach records the Task's new tab and replays any events that beat it here.
func (s *Scheduler) attach(id string, w Window, job Job) {
	s.call(func() {
		r, ok := s.recs[id]
		if !ok {
			return
		}
		r.SessionID, r.WindowID, r.BlockID, r.Job = w.SessionID, w.WindowID, w.BlockID, job
		r.Status, r.WorkerState = "", ""
		if job == JobWorker && r.Pending != nil {
			r.PendingSince = s.now()
		}
		s.save(r)
		for _, o := range s.orphans[w.BlockID] {
			s.onRex(o.ev)
		}
		delete(s.orphans, w.BlockID)
	})
}

func (s *Scheduler) setupFailed(id, detail string) {
	s.call(func() {
		if r, ok := s.recs[id]; ok {
			s.apply(r, lifecycle.SetupFailed{Detail: detail}, "")
		}
	})
}

// finishSetup runs after worktrunk exits with 0 in the setup tab.
func (s *Scheduler) finishSetup(ctx context.Context, id string) {
	r, ok := s.snapshot(id)
	if !ok {
		return
	}
	path, err := s.d.Worktrees.Path(ctx, r.Repo, r.Branch)
	if err == nil {
		err = s.d.Harness.Prepare(ctx, r.Repo, path)
	}
	if err != nil {
		s.setupFailed(id, err.Error())
		return
	}
	s.update(id, func(r *Record) { r.Worktree = path })
	s.deliver(ctx, id)
}

const (
	// steerSignal names the event that records one `lineup steer`.
	steerSignal = "steer"
	// replacedSignal names the event that records a Worker with a new
	// conversation in place of one whose conversation is gone.
	replacedSignal = "worker-replaced"
)

// replay reports whether the Task's Worker replaces an earlier one, and the
// steers the user sent to the Task's Workers. The Task has one conversation for
// all its Stages, so a Worker in a new conversation needs every steer.
func (s *Scheduler) replay(id string) (replaced bool, steers []string) {
	events, err := s.d.Store.Events(id)
	if err != nil {
		s.d.Log.Warn("replay", "task", id, "err", err)
		return false, nil
	}
	for _, e := range events {
		switch e.Signal {
		case replacedSignal:
			replaced = true
		case steerSignal:
			steers = append(steers, e.Detail)
		}
	}
	return replaced, steers
}

// sessionEmpty reports whether a session holds no tabs. The user, or another
// Scheduler, can open tabs in a session that lineup made.
func (s *Scheduler) sessionEmpty(ctx context.Context, session string) bool {
	blocks, err := s.d.Rex.Blocks(ctx, session)
	if err != nil {
		s.d.Log.Warn("list session blocks", "session", session, "err", err)
		return false
	}
	return len(blocks) == 0
}

// closeTab forgets the Task's tab before it closes it, so the tab's close is
// not read as the user's. Only the user's own act reaches it: a close, an
// archive, a rerun of a failed setup, a restore of a tab that Rex kept after
// its program exited, close_tab in a [merged] table, which the user turned on,
// or the end of a review or QA Task.
func (s *Scheduler) closeTab(ctx context.Context, r Record) {
	if r.WindowID == "" {
		return
	}
	s.update(r.ID, func(rec *Record) {
		if rec.WindowID == r.WindowID {
			rec.WindowID, rec.BlockID, rec.SideBlockID, rec.Job = "", "", "", JobNone
		}
	})
	if err := s.d.Rex.CloseWindow(ctx, r.SessionID, r.WindowID); err != nil {
		s.d.Log.Warn("close tab", "task", r.ID, "err", err)
	}
}

// cleanup runs when the user ends the Task, or when a review or QA Task
// ends. It removes the worktree at once, so lineup no longer closes the tab
// itself.
func (s *Scheduler) cleanup(ctx context.Context, r Record) {
	if r.CloseAtIdle {
		s.update(r.ID, func(r *Record) { r.CloseAtIdle = false })
	}
	s.closeTab(ctx, r)
	switch {
	case r.Kind == lifecycle.KindLead:
		// A Lead runs in the main checkout of its Repo (PROD-PROJ-013).
	// A build Task gets a SessionID when setup opens its tab. Setup can fail
	// after worktrunk made the worktree but before the Record holds its path.
	case r.Worktree != "" || r.Kind == lifecycle.KindBuild && r.SessionID != "":
		s.removeWorktree(ctx, r)
	}
	s.removeSession(ctx, r)
}

// removeWorktree removes the worktree of a build, review, or QA Task. Before
// the keep period ends, it removes only a worktree with no work in it, and a
// refusal or an error starts the keep period (PROD-TABS-008, ARCH-TREE-003,
// ARCH-TREE-004). At its end, it commits the changes and forces the removal
// (PROD-TABS-022, ARCH-TREE-007). A build worktree goes by the path that
// setup recorded (ARCH-TREE-006). A worktree that stays has the reason in the
// note, and tidy tries again at each tick.
func (s *Scheduler) removeWorktree(ctx context.Context, r Record) {
	ended := !r.KeepUntil.IsZero() && !s.now().Before(r.KeepUntil)
	var branch string
	var refused bool
	var err error
	switch {
	case r.Kind == lifecycle.KindBuild && ended:
		branch, err = s.d.Worktrees.Evict(ctx, r.Repo, r.Branch, r.Worktree, r.ID)
	case r.Kind == lifecycle.KindBuild:
		if err = s.d.Worktrees.Remove(ctx, r.Repo, r.Branch, r.Worktree); errors.Is(err, ErrUncommitted) {
			refused, err = true, nil
		}
	default:
		// Plain git removes a review or QA worktree, never worktrunk, under
		// the lock of the Repo that its setup takes.
		l := s.repoLock(r.Repo)
		l.Lock()
		switch {
		case ended:
			branch, err = s.d.Worktrees.EvictDetached(ctx, r.Repo, r.Worktree, r.ID)
		case r.Kind == lifecycle.KindReview:
			refused, err = s.d.Worktrees.RemoveReview(ctx, r.Repo, r.Worktree, *r.Review)
		default:
			refused, err = s.d.Worktrees.RemoveQA(ctx, r.Repo, r.Worktree)
		}
		l.Unlock()
	}
	if err != nil {
		s.d.Log.Warn("keep worktree", "task", r.ID, "path", r.Worktree, "err", err)
	}
	s.update(r.ID, func(r *Record) {
		r.WorktreeBranch = cmp.Or(branch, r.WorktreeBranch)
		if !refused && err == nil {
			r.Worktree, r.WorktreeKept, r.WorktreeError, r.KeepUntil = "", false, "", time.Time{}
			return
		}
		r.WorktreeKept, r.WorktreeError = true, ""
		if err != nil {
			r.WorktreeError = err.Error()
		}
		if r.KeepUntil.IsZero() {
			r.KeepUntil = s.now().Add(s.merged(r).KeepWorktree)
		}
	})
}

// removeSession removes the Task's session after the last started Task of
// the session, if the session holds no tab: a Repo session or the session of
// a Project (PROD-PROJ-031).
func (s *Scheduler) removeSession(ctx context.Context, r Record) {
	var last bool
	s.call(func() {
		last = !slices.ContainsFunc(s.list(), func(o *Record) bool {
			return o.ID != r.ID && o.Session == r.Session && o.Stage.Started()
		})
	})
	if last && r.SessionID != "" && s.sessionEmpty(ctx, r.SessionID) {
		if err := s.d.Rex.DestroySession(ctx, r.SessionID); err != nil {
			s.d.Log.Warn("remove session", "session", r.Session, "err", err)
		}
	}
}

func (s *Scheduler) byBlock(block string) *Record {
	if block == "" {
		return nil
	}
	for _, r := range s.recs {
		if r.BlockID == block {
			return r
		}
	}
	return nil
}

func (s *Scheduler) onRex(ev RexEvent) {
	r := s.byBlock(ev.BlockID)
	if r == nil {
		s.keepOrphan(ev)
		return
	}
	switch ev.Kind {
	case EvStatus:
		if r.Job != JobWorker {
			return
		}
		if r.WorkerState == promptedState && (ev.Status.State == "idle" || ev.Status.State == "done") {
			return
		}
		was := r.WorkerState
		r.Status, r.WorkerState = ev.Status.Msg, ev.Status.State
		if r.Pending != nil && (ev.Status.State == "idle" || ev.Status.State == "done") {
			id := r.ID
			s.enqueue(id, func(ctx context.Context) { s.deliver(ctx, id) })
		}
		if r.Kind == lifecycle.KindLead && (ev.Status.State == "idle" || ev.Status.State == "done") {
			s.askLeadLater(r.ID)
		}
		if ev.Status.State == "done" {
			s.checkContract(r, false)
			s.save(r)
			return
		}
		// A working Worker reports each new step as working again. Only a
		// return to working clears a flag, such as the question it asked.
		if ev.Status.State != "working" || was != "working" {
			s.apply(r, lifecycle.WorkerStatus{State: ev.Status.State, Kind: ev.Status.Kind, Detail: ev.Status.Msg}, "")
		}
		if r.asksForDecisions(ev.Status) {
			s.checkContract(r, true)
		}
		s.publish()

	case EvExited:
		job := r.Job
		if job == JobWorker {
			s.lostPrompt(r)
		}
		r.Job = JobExited
		if job == JobWorker && ev.ExitCode != 0 {
			r.Pending = nil
		}
		s.save(r)
		switch {
		case job == JobSetup && ev.ExitCode != 0:
			s.apply(r, lifecycle.SetupFailed{Detail: fmt.Sprintf("worktrunk exited with %d", ev.ExitCode)}, "")
		case job == JobSetup:
			id := r.ID
			s.enqueue(id, func(ctx context.Context) { s.finishSetup(ctx, id) })
		case job == JobWorker && ev.ExitCode != 0 && r.WorkerState == "" && r.Conversation != "":
			s.resumeFallback(r, ev.ExitCode)
		case job == JobWorker && ev.ExitCode != 0:
			s.apply(r, lifecycle.WorkerExited{Code: ev.ExitCode}, "")
		case job == JobWorker && r.Pending != nil:
			id := r.ID
			s.enqueue(id, func(ctx context.Context) { s.deliver(ctx, id) })
		case job == JobWorker:
			s.checkContract(r, false)
		}

	case EvClosed:
		job := r.Job
		if r.Stage == lifecycle.Done {
			s.tabClosedByUser(r, "")
			return
		}
		s.lostPrompt(r)
		waits := r.Pending != nil
		s.forgetTab(r)
		s.save(r)
		switch {
		case job == JobSetup:
			s.apply(r, lifecycle.SetupFailed{Detail: "setup tab closed"}, "")
		case job == JobWorker || job == JobExited && r.hadWorker():
			s.apply(r, lifecycle.TabClosed{Waits: waits}, "")
		}
	}
}

// resumeFallback handles a Worker that exited non-zero before its first
// status. If `claude --resume` found no conversation file, the user's restore
// goes on with a fresh Worker in a new conversation. A Stage that needs no
// Worker keeps its conversation, because it has no prompt to start over with.
func (s *Scheduler) resumeFallback(r *Record, code int) {
	id, session, block, stage := r.ID, r.SessionID, r.BlockID, r.Stage
	s.enqueue(id, func(ctx context.Context) {
		out, err := s.d.Rex.Capture(ctx, session, block)
		s.call(func() {
			r, ok := s.recs[id]
			if !ok || r.Stage != stage {
				return
			}
			switch {
			case err != nil || !strings.Contains(out, claude.NoConversation):
				s.apply(r, lifecycle.WorkerExited{Code: code}, "")
			case r.Stage == lifecycle.ReviewReady || r.Stage.Agent():
				r.Conversation = ""
				s.save(r)
				s.restoreLater(id)
			default:
				s.d.Log.Warn("resume found no conversation", "task", id, "stage", r.Stage.String())
			}
		})
	})
}

// lostPrompt puts a typed prompt back in Pending when its Worker ended before it
// reported working on the prompt.
func (s *Scheduler) lostPrompt(r *Record) {
	if r.WorkerState == promptedState && r.WorkerStage != nil && *r.WorkerStage == r.Stage && r.Pending == nil {
		s.pend(r, r.Stage)
	}
}

// tabClosedByUser records that the user closed a Done Task's tab, and
// cleans the Task up.
func (s *Scheduler) tabClosedByUser(r *Record, detail string) {
	s.forgetTab(r)
	s.save(r)
	s.apply(r, lifecycle.TabClosed{}, detail)
}

// forgetTab drops the Task's tab after its block is gone. The side pane
// holds the tab open, so the Scheduler closes the tab.
func (s *Scheduler) forgetTab(r *Record) {
	id, session, window := r.ID, r.SessionID, r.WindowID
	r.WindowID, r.BlockID, r.SideBlockID, r.Job = "", "", "", JobNone
	if window == "" {
		return
	}
	s.enqueue(id, func(ctx context.Context) {
		if err := s.d.Rex.CloseWindow(ctx, session, window); err != nil {
			s.d.Log.Warn("close tab", "task", id, "err", err)
		}
	})
}

// idleShell reports whether Rex restored the Task's tab as an idle shell. If
// Rex cannot tell, the tab counts as live.
func (s *Scheduler) idleShell(ctx context.Context, r *Record) bool {
	idle, err := s.d.Rex.IdleShell(ctx, r.SessionID, r.BlockID)
	if err != nil {
		s.d.Log.Warn("read the tab's process", "task", r.ID, "err", err)
		return false
	}
	return idle
}

func (s *Scheduler) keepOrphan(ev RexEvent) {
	cutoff := s.now().Add(-time.Minute)
	for b, os := range s.orphans {
		if os[len(os)-1].at.Before(cutoff) {
			delete(s.orphans, b)
		}
	}
	s.orphans[ev.BlockID] = append(s.orphans[ev.BlockID], orphan{s.now(), ev})
}

// checkContract runs when a Worker reports done, or when a review Worker asks
// for decisions. It observes the Stage contract's output and applies done
// with the result. An unmet contract after a question applies nothing, so the
// Task keeps the question flag.
func (s *Scheduler) checkContract(r *Record, question bool) {
	id, stage, block := r.ID, r.Stage, r.BlockID
	if !stage.Agent() || r.Pending != nil {
		return
	}
	var project Project
	if r.Project != nil {
		project = *r.Project
	}
	s.enqueue(id, func(ctx context.Context) {
		var shaped bool
		switch stage {
		case lifecycle.Reviewing:
		case lifecycle.Shaping:
			// A Lead's contract output is in the Tracker, not on GitHub. A
			// failed read leaves the Task as it is (PROD-PROJ-018).
			var err error
			if shaped, err = s.shaped(ctx, project); err != nil {
				s.d.Log.Warn("read the Project", "task", id, "project", project.ID, "err", err)
				return
			}
		default:
			s.poll(ctx, []string{id})
		}
		s.call(func() {
			r, ok := s.recs[id]
			if !ok || r.Stage != stage || r.Pending != nil || (r.BlockID != block && r.BlockID != "") {
				return
			}
			reviewed, met := s.contractOutput(r, shaped)
			if met || !question {
				if met && reviewed != "" {
					r.ReviewedHead = reviewed
				}
				var detail string
				if r.WorkerState == "done" {
					detail = lastLine(r.Status)
				}
				s.apply(r, lifecycle.WorkerDone{ContractMet: met, Detail: detail}, "")
			}
		})
	})
}

// lastLine is the first line of a Worker's final message, cut like a question.
func lastLine(msg string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(msg), "\n")
	line = strings.TrimSpace(line)
	if rs := []rune(line); len(rs) > maxQuestion {
		line = string(rs[:maxQuestion])
	}
	return line
}

// contractOutput reports whether the Task's Stage contract output exists, as
// the latest poll saw it. reviewed is the head that a review's findings name.
// shaped is what the latest read of a Lead's Project saw.
func (s *Scheduler) contractOutput(r *Record, shaped bool) (reviewed string, met bool) {
	switch r.Stage {
	case lifecycle.Reviewing:
		return s.findings(*r.Review, r.StageSince)
	case lifecycle.Working:
		return "", r.PR != nil
	case lifecycle.Shaping:
		return "", shaped
	}
	// CI debug and Responding meet the contract with a push, which the poll
	// turns into pushed. Still being here after it means no push.
	return "", !r.Stage.Agent()
}

// poll reads GitHub for the given Tasks, or for every started Task when ids
// is nil. A full poll then fills the review queues.
func (s *Scheduler) poll(ctx context.Context, ids []string) {
	s.pollTasks(ctx, ids)
	if ids == nil {
		s.fill(ctx)
	}
}

// pollTasks reads the PRs of the Tasks. A build Task's PR comes by its
// branch, and a review Task's PR by its number, so the branch Signals never
// reach a PR that lineup reviews. A QA Task's PR merged already, so no poll
// reads it. A Lead has no PR.
func (s *Scheduler) pollTasks(ctx context.Context, ids []string) {
	keys := map[PRKey]string{}
	reviews := map[ReviewKey]string{}
	s.call(func() {
		for _, r := range s.list() {
			switch {
			case !r.Stage.Started() || r.Kind == lifecycle.KindQA || r.Kind == lifecycle.KindLead || (ids != nil && !slices.Contains(ids, r.ID)):
			case r.Review != nil:
				reviews[r.Review.key()] = r.ID
			case r.RepoSlug != "":
				key := PRKey{Repo: r.RepoSlug, Branch: r.Branch}
				if g := r.Policy.Bar.Bot; g != nil {
					key.Bot = g.Bot
				}
				keys[key] = r.ID
			}
		}
	})
	s.pollReviews(ctx, reviews)
	if len(keys) == 0 {
		return
	}
	res, err := s.d.GitHub.Poll(ctx, slices.Collect(maps.Keys(keys)))
	if err != nil {
		s.d.Log.Error("github poll", "err", err)
		return
	}
	s.call(func() {
		for key, id := range keys {
			cur, ok := res[key]
			r := s.recs[id]
			// A PR that ended before the Task began is an earlier Task's
			// (PROD-LIFE-021).
			if !ok || r == nil || r.PR == nil && !cur.ClosedAt.IsZero() && cur.ClosedAt.Before(r.CreatedAt) {
				continue
			}
			sigs := s.d.GitHub.Signals(r.PR, &cur)
			r.PR = &cur
			for _, sig := range sigs {
				s.apply(r, sig, "")
			}
			// pr-seen can change the Standing alone, with no transition to save.
			s.save(r)
			if r.Stage == lifecycle.CIRunning && s.now().Sub(r.StageSince) >= botReviewWait {
				s.apply(r, lifecycle.ReviewBotLate{}, "")
			}
		}
	})
}

// botReviewWait is how long a gated Task can be in CI running before passed
// checks with no review bot score flag it. Greptile's check run keeps CI
// pending while it reviews, and it scored each probed push within 4
// minutes. Passed checks and no score after this long mean the bot is not
// reviewing, for example in a Repo where it is not installed.
const botReviewWait = 15 * time.Minute

func prURL(p *PRSnapshot) string {
	if p == nil {
		return ""
	}
	return p.URL
}

// recover compares the store with Rex. Each Task in an agent Stage whose tab is
// gone gets the tab closed flag, and no tab opens until the user asks. A tab
// that Rex restored as an idle shell after a restart is gone too, and closes.
// So does a setup tab that Rex kept after worktrunk exited, unless the setup
// failed. A merged Task's tab that lineup waits to close reads its Worker's
// status. Last, it tidies once, so it needs no tick.
func (s *Scheduler) recover(ctx context.Context) {
	s.renameRepoSessions(ctx)
	s.joinProjectSessions(ctx)
	live := map[string]map[string]bool{}
	blocksOf := func(r *Record) (map[string]bool, bool) {
		if blocks, ok := live[r.SessionID]; ok {
			return blocks, true
		}
		blocks, err := s.d.Rex.Blocks(ctx, r.SessionID)
		if err != nil {
			s.d.Log.Error("recover", "task", r.ID, "err", err)
			return nil, false
		}
		live[r.SessionID] = blocks
		return blocks, true
	}
	for _, r := range s.list() {
		if r.awaitsStatus() {
			r.PendingSince = s.now()
		}
		if r.Stage == lifecycle.Done {
			if r.BlockID == "" {
				// A worktree with a removal time is tidy's. A review or QA
				// worktree that an older lineup kept with no time gets its
				// time from this removal.
				if r.Worktree != "" && r.KeepUntil.IsZero() {
					s.apply(r, lifecycle.TabClosed{}, "recovered at start")
				}
				continue
			}
			blocks, ok := blocksOf(r)
			switch {
			case !ok, blocks[r.BlockID] && !r.CloseAtIdle:
			case blocks[r.BlockID] && !s.idleShell(ctx, r):
				// The Worker can have gone idle while the Scheduler was down.
				if r.Job == JobWorker {
					s.readStatus(ctx, r)
				}
			case r.CloseAtIdle && r.Kind == lifecycle.KindBuild:
				// Rex lost the tab that lineup waited to close, or restored it
				// as an idle shell. The user did not close it.
				s.forgetTab(r)
				s.keepWorktree(r, "recovered at start: ")
			default:
				s.tabClosedByUser(r, "recovered at start")
			}
			continue
		}
		if !r.Stage.Started() || r.SessionID == "" && r.Job == JobNone && !r.Stage.NeedsWorker() {
			continue
		}
		blocks, ok := blocksOf(r)
		if !ok {
			continue
		}
		live := r.BlockID != "" && blocks[r.BlockID]
		if live && r.Job == JobSetup {
			code, exited, err := s.d.Rex.LastExit(ctx, r.SessionID, r.BlockID)
			if err != nil {
				s.d.Log.Warn("read the setup tab's exit", "task", r.ID, "err", err)
			}
			if exited {
				s.onRex(RexEvent{Kind: EvExited, BlockID: r.BlockID, ExitCode: code})
				continue
			}
		}
		spentSetup := r.keptSetupTab() && r.Flag != lifecycle.ReasonSetupFailed
		restored := live && (spentSetup || s.idleShell(ctx, r))
		if live && !restored {
			if r.Job == JobWorker {
				s.readStatus(ctx, r)
				id := r.ID
				s.enqueue(id, func(ctx context.Context) { s.recoverSide(ctx, id) })
			}
			continue
		}
		job := r.Job
		s.forgetTab(r)
		s.save(r)
		// A lost tab replaces a run flag too.
		if r.Flag != "" && !r.Flag.Transient() && !r.RunFlag() {
			continue
		}
		// A Task with no worktree has had no Worker yet. A Lead never has a
		// worktree, so only a Lead that never had a Worker opens a new one.
		fresh := r.Worktree == ""
		if r.Kind == lifecycle.KindLead {
			fresh = !r.hadWorker()
		}
		switch {
		case job == JobSetup || fresh && r.Stage.Agent():
			stage, id := r.Stage, r.ID
			s.pend(r, stage)
			s.save(r)
			s.enqueue(id, func(ctx context.Context) { s.deliver(ctx, id) })
		case r.Stage.NeedsWorker():
			s.d.Log.Info("recover worker", "task", r.ID, "stage", r.Stage.String())
			s.lostPrompt(r)
			s.apply(r, lifecycle.TabClosed{Waits: r.Pending != nil}, "recovered at start")
		}
	}
	// A worktree whose time ended while the Scheduler was down goes now.
	s.tidy()
}

// renameRepoSessions gives the session of each build Task outside a Project
// the Repo key. A Record from before the key names its session after the
// Repo's folder. The rename keeps the session's ID, so its tabs stay open. A
// Task of a Project keeps the Project's session (PROD-PROJ-015). Only the
// loop calls it.
func (s *Scheduler) renameRepoSessions(ctx context.Context) {
	renamed := map[string]bool{}
	for _, r := range s.list() {
		if r.Kind != lifecycle.KindBuild || isProjectSession(r.Session) {
			continue
		}
		key, _ := s.d.Config.SetUp(r.Repo)
		if r.Session == key {
			continue
		}
		if r.WindowID != "" && !renamed[r.SessionID] {
			renamed[r.SessionID] = true
			if err := s.d.Rex.RenameSession(ctx, r.SessionID, key); err != nil {
				s.d.Log.Warn("rename session", "session", r.Session, "label", key, "err", err)
			}
		}
		if r.RepoLabel == "" {
			r.RepoLabel = r.Session
		}
		r.Session = key
		s.save(r)
	}
}

// joinProjectSessions moves each build Task whose Issue is in a Project into
// the Project's session. A Record from before this rule has the Repo's
// session. The move keeps the tab's blocks running, and the layout then puts
// the tab in the tree (PROD-PROJ-030). A failed move logs a warning and keeps
// the Record, so the next start tries again. Only the loop calls it.
func (s *Scheduler) joinProjectSessions(ctx context.Context) {
	for _, r := range s.list() {
		if r.Kind != lifecycle.KindBuild || r.Issue == nil || r.Issue.ProjectName == "" || isProjectSession(r.Session) {
			continue
		}
		label := projectSession(r.Issue.ProjectName)
		if r.WindowID != "" {
			to, err := s.d.Rex.EnsureSession(ctx, label)
			if err == nil {
				err = s.d.Rex.MoveWindowTo(ctx, r.SessionID, r.WindowID, to)
			}
			if err != nil {
				s.d.Log.Warn("move the tab into the Project's session", "task", r.ID, "session", label, "err", err)
				continue
			}
			r.SessionID = to
		}
		r.Session = label
		s.save(r)
	}
}

// readStatus applies the program status that Rex reads from the Worker's tab now.
func (s *Scheduler) readStatus(ctx context.Context, r *Record) {
	if st, err := s.d.Rex.ProgramStatus(ctx, r.SessionID, r.BlockID); err == nil && st.State != "" {
		s.onRex(RexEvent{Kind: EvStatus, BlockID: r.BlockID, Status: st})
	}
}

// tidy closes the tab of each merged Task whose Worker is not busy. It tries
// the removal of each kept worktree at each tick while the worktree holds
// work, and once its keep period ends (ARCH-TREE-003, ARCH-TREE-004). A QA
// Task that ended while its Worker worked cleans up once the Worker stops
// (PROD-QA-009). Only the loop calls it.
func (s *Scheduler) tidy() {
	for _, r := range s.list() {
		id := r.ID
		switch {
		case r.Kind == lifecycle.KindQA && r.Stage == lifecycle.Done && r.CloseAtIdle && !r.workerWorking():
			r.CloseAtIdle = false
			s.save(r)
			rec := *r
			s.enqueue(id, func(ctx context.Context) { s.cleanup(ctx, rec) })
		case r.done() == closing && !r.workerWorking():
			s.keepWorktree(r, "")
			rec := *r
			s.enqueue(id, func(ctx context.Context) {
				s.closeTab(ctx, rec)
				s.removeSession(ctx, rec)
			})
		case r.done() == kept && (r.WorktreeKept || !s.now().Before(r.KeepUntil)):
			s.enqueue(id, func(ctx context.Context) {
				// An earlier tick can have queued the same removal.
				if r, ok := s.snapshot(id); ok && r.done() == kept {
					s.removeWorktree(ctx, r)
				}
			})
		}
	}
}

// keepWorktree starts the days of a merged Task's worktree, after lineup
// closed its tab or Rex lost it.
func (s *Scheduler) keepWorktree(r *Record, detail string) {
	r.CloseAtIdle, r.KeepUntil = false, s.now().Add(s.merged(r).KeepWorktree)
	s.save(r, store.Event{TaskID: r.ID, At: s.now(), Signal: "merged-tab-closed", From: r.Stage.String(), To: r.Stage.String(),
		Detail: detail + "worktree kept until " + r.KeepUntil.Format(time.RFC3339)})
}

// list returns the Records in a stable order: oldest first.
func (s *Scheduler) list() []*Record {
	out := slices.Collect(maps.Values(s.recs))
	slices.SortFunc(out, func(a, b *Record) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// doneShownFor is how long a Done Task that keeps no tab and no worktree
// stays on the Board.
const doneShownFor = 7 * 24 * time.Hour

// doneCountedFor is how long BoardView.Done holds a Task after it reached
// Done. 00:00 yesterday is at most 48 hours ago.
const doneCountedFor = 48 * time.Hour

func (s *Scheduler) view() BoardView {
	v := BoardView{ReviewsPaused: s.paused, Skips: s.skips}
	for _, a := range s.waiting {
		v.ReviewsWait = append(v.ReviewsWait, a.view())
	}
	for _, k := range lifecycle.ThresholdKinds {
		v.Thresholds = append(v.Thresholds, ThresholdView{Kind: k, Count: s.board.Count(k), Threshold: s.board.Thresholds[k]})
	}
	for _, r := range s.list() {
		if r.Stage == lifecycle.Done && r.Outcome != lifecycle.OutcomeRemoved && s.now().Sub(r.StageSince) < doneCountedFor {
			v.Done = append(v.Done, r.StageSince)
		}
		if r.Stage == lifecycle.Done && (r.Archived || !r.keepsWork() && s.now().Sub(r.StageSince) > doneShownFor) {
			continue
		}
		v.Tasks = append(v.Tasks, r.view())
	}
	return v
}

// publish sends the Board to every watcher and to the cache file. A slow
// watcher misses intermediate views but always gets the latest one.
func (s *Scheduler) publish() {
	v := s.view()
	for w := range s.watchers {
		select {
		case <-w:
		default:
		}
		w <- v
	}
	if s.d.BoardCache != "" {
		if data, err := json.Marshal(v); err == nil {
			tmp := s.d.BoardCache + ".tmp"
			if os.WriteFile(tmp, data, 0o600) == nil {
				os.Rename(tmp, s.d.BoardCache)
			}
		}
	}
}
