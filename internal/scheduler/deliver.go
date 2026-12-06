package scheduler

import (
	"context"
	"uuid"

	"github.com/gclunies/lineup/internal/lifecycle"
)

type worker int

const (
	noWorktree worker = iota
	settingUp
	noWorker
	lostWorker
	busyWorker
	readyWorker
)

type delivery int

const (
	wait delivery = iota
	setUp
	open
	flagTab
	typePrompt
)

var deliveries = [...]delivery{
	noWorktree:  setUp,
	settingUp:   wait,
	noWorker:    open,
	lostWorker:  flagTab,
	busyWorker:  wait,
	readyWorker: typePrompt,
}

func (r *Record) worker() worker {
	switch {
	case r.Job == JobWorker && (r.WorkerState == "idle" || r.WorkerState == "done"):
		return readyWorker
	case r.Job == JobWorker:
		return busyWorker
	case r.Job == JobSetup:
		return settingUp
	case r.Kind == lifecycle.KindBuild && r.Worktree == "":
		return noWorktree
	case !r.hadWorker():
		return noWorker
	}
	return lostWorker
}

func (s *Scheduler) deliver(ctx context.Context, id string) {
	r, ok := s.snapshot(id)
	if !ok || r.Pending == nil {
		return
	}
	stage := *r.Pending
	if stage != r.Stage {
		s.update(id, func(r *Record) {
			if r.Pending != nil && *r.Pending != r.Stage {
				r.Pending = nil
			}
		})
		return
	}
	switch deliveries[r.worker()] {
	case setUp:
		s.setup(ctx, r)
	case open:
		s.openWorker(ctx, r, stage, true)
	case flagTab:
		s.call(func() {
			if rec, ok := s.recs[r.ID]; ok && rec.Pending != nil && *rec.Pending == stage {
				s.apply(rec, lifecycle.TabClosed{Waits: true}, "")
			}
		})
	case typePrompt:
		s.typePrompt(ctx, r, stage)
	}
}

func (s *Scheduler) spec(r Record, stage lifecycle.Stage) WorkerSpec {
	replaced, steers := s.replay(r.ID)
	spec := WorkerSpec{
		Restart: replaced, Steers: steers,
		Task: r.ID, Kind: r.Kind, Stage: stage, Repo: r.Repo, Worktree: r.Worktree, Branch: r.Branch,
		Issue: r.Issue, Text: r.Text, PRURL: prURL(r.PR), Overrides: r.Overrides,
		Conversation: r.Conversation, Name: r.tabLabel(""), ReviewCycle: r.ReviewCycle(),
		Bar: r.Policy.Bar, Standing: r.Standing, Queue: r.Queue,
	}
	if r.Review != nil {
		spec.PRURL = r.Review.URL
	}
	if r.Kind == lifecycle.KindQA && r.PR != nil {
		spec.MergeCommit, spec.MergedAt = r.PR.MergeCommit, r.PR.MergedAt
	}
	if r.Project != nil {
		p := *r.Project
		spec.Project, spec.Repos = &p, r.LeadRepos
	}
	return spec
}

// openWorker opens the Task's Worker and reports whether it did.
func (s *Scheduler) openWorker(ctx context.Context, r Record, stage lifecycle.Stage, fresh bool) bool {
	if r.Kind != lifecycle.KindBuild {
		set := map[lifecycle.Kind]func(context.Context, Record) bool{
			lifecycle.KindReview: s.setupReview, lifecycle.KindQA: s.setupQA, lifecycle.KindLead: s.setupLead,
		}[r.Kind]
		if !set(ctx, r) {
			return false
		}
		var ok bool
		if r, ok = s.snapshot(r.ID); !ok || r.Stage != stage {
			return false
		}
	}
	spec := s.spec(r, stage)
	spec.ReadOnly = r.done() == readOnly
	var prompt string
	if fresh {
		spec.Conversation = uuid.NewV4().String()
		if err := s.runSpec(ctx, r, &spec); err != nil {
			s.fail(r.ID, "worker prompt", err)
			return false
		}
		var err error
		if prompt, err = s.d.Harness.Prompt(ctx, spec); err != nil {
			s.fail(r.ID, "worker prompt", err)
			return false
		}
	}
	folder := r.Worktree
	switch {
	case r.Kind != lifecycle.KindBuild:
		// The PR's code never becomes the Worker's folder: its .claude
		// settings and hooks would run.
		folder = r.Repo
	case spec.ReadOnly:
		folder = r.Repo
		if err := s.d.Harness.Prepare(ctx, r.Repo, r.Repo); err != nil {
			s.fail(r.ID, "trust the main checkout", err)
			return false
		}
	}
	argv, env, err := s.d.Harness.Command(ctx, spec, prompt)
	if err != nil {
		s.fail(r.ID, "worker command", err)
		return false
	}
	if r.Review != nil {
		if env == nil {
			env = map[string]string{}
		}
		env["XDG_STATE_HOME"] = s.d.StateHome
	}
	session, err := s.d.Rex.EnsureSession(ctx, r.Session)
	if err != nil {
		s.fail(r.ID, "rex session", err)
		return false
	}
	w, inSetup := s.workerInSetupTab(ctx, r, folder, env, argv)
	if !inSetup {
		if w, err = s.d.Rex.NewWindow(ctx, session, s.newTabLabel(r), folder, env, argv, false); err != nil {
			s.fail(r.ID, "rex tab", err)
			return false
		}
	}
	since := r.PendingSince
	s.update(r.ID, func(rec *Record) {
		rec.Conversation, rec.WorkerStage = spec.Conversation, new(stage)
		// A rerun during a slow open set the prompt again, and the new Worker has
		// not got it.
		if fresh && rec.Pending != nil && *rec.Pending == stage && rec.PendingSince.Equal(since) {
			rec.Pending = nil
		}
	})
	s.attach(r.ID, w, JobWorker)
	// The Record holds the Worker's block now, so the setup block's close is
	// not read as the user's.
	if inSetup {
		if err := s.d.Rex.CloseBlock(ctx, r.SessionID, r.BlockID); err != nil {
			s.d.Log.Warn("close the setup block", "task", r.ID, "err", err)
		}
	}
	if rec, want, ok := s.liveSide(ctx, r.ID); ok && want != nil {
		s.syncSide(ctx, rec, nil, want)
	}
	return true
}

// workerInSetupTab opens the Task's first Worker beside the block where setup
// ran, so the Task's tab appears once.
func (s *Scheduler) workerInSetupTab(ctx context.Context, r Record, folder string, env map[string]string, argv []string) (Window, bool) {
	if !r.keptSetupTab() {
		return Window{}, false
	}
	block, err := s.d.Rex.NewBlock(ctx, r.SessionID, r.BlockID, folder, env, argv)
	if err != nil {
		s.d.Log.Warn("open the Worker in the setup tab", "task", r.ID, "err", err)
		return Window{}, false
	}
	return Window{SessionID: r.SessionID, WindowID: r.WindowID, BlockID: block}, true
}

// promptedState is the WorkerState from a typed prompt until the Worker reports
// working, blocked, or error. A done or idle in it ended the turn before the
// prompt, so onRex drops it. It is not "working", so the first working report
// clears a flag.
const promptedState = "prompted"

// awaitsStatus reports whether a prompt waits for the Worker to report.
func (r *Record) awaitsStatus() bool {
	return r.Job == JobWorker && (r.WorkerState == promptedState || r.WorkerState == "" && r.Pending != nil)
}

// typePrompt claims Pending and marks the Worker prompted before it types, so a
// rerun during the Type sets Pending again and waits for the Worker.
func (s *Scheduler) typePrompt(ctx context.Context, r Record, stage lifecycle.Stage) {
	spec := s.spec(r, stage)
	spec.Restart, spec.Steers = false, nil
	// A QA Worker gets a typed prompt only for a later check.
	spec.Recheck = r.Kind == lifecycle.KindQA
	if err := s.runSpec(ctx, r, &spec); err != nil {
		s.fail(r.ID, "worker prompt", err)
		return
	}
	prompt, err := s.d.Harness.Prompt(ctx, spec)
	if err != nil {
		s.fail(r.ID, "worker prompt", err)
		return
	}
	var claimed bool
	var was string
	s.update(r.ID, func(rec *Record) {
		if claimed = rec.Pending != nil && *rec.Pending == stage && rec.BlockID == r.BlockID; claimed {
			rec.Pending, rec.WorkerStage = nil, new(stage)
			if prompt != "" {
				was, rec.WorkerState, rec.PendingSince = rec.WorkerState, promptedState, s.now()
			}
		}
	})
	if !claimed || prompt == "" {
		return
	}
	if err := s.d.Rex.Type(ctx, r.SessionID, r.BlockID, prompt); err != nil {
		var gone bool
		s.update(r.ID, func(rec *Record) {
			if rec.WorkerState == promptedState {
				rec.WorkerState = was
			}
			if rec.Pending == nil && rec.Stage == stage {
				s.pend(rec, stage)
			}
			gone = rec.BlockID != r.BlockID || rec.Job != JobWorker
		})
		// The tab closed during the Type, so the write had no target.
		if gone {
			s.deliver(ctx, r.ID)
			return
		}
		s.fail(r.ID, "type prompt", err)
	}
}
