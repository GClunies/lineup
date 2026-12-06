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

// runFailedSignal names the event of a run start that failed for a reason
// other than a threshold. It sets no flag, because each flag reason has one
// source (PROD-LIFE-013), and the next step tries again.
const runFailedSignal = "run-failed"

// errRunStopped ends a run step whose Lead left Running, so no Issue starts
// after the user's stop or close (PROD-PROJ-008).
var errRunStopped = errors.New("the run stopped")

// errStarted skips an Issue that a Task holds already. A run never starts
// an Issue twice.
var errStarted = errors.New("the Issue has a Task")

// run is the user's lineup run of the Project that req.Text names, or
// lineup run --stop for the op run-stop (PROD-PROJ-007, PROD-PROJ-008). A run
// of a Lead in Running changes nothing, and req.OverThreshold is the yes of
// Start anyway: the step starts the Issue that waits at the threshold
// (PROD-LIFE-022).
func (s *Scheduler) run(ctx context.Context, req Request) (TaskView, error) {
	id, err := s.leadFor(ctx, req)
	if err != nil {
		return TaskView{}, err
	}
	var v TaskView
	err = s.with(id, func(r *Record) error {
		if req.Op == "run-stop" {
			if err := s.apply(r, lifecycle.StopRun{}, ""); err != nil {
				return err
			}
			if r.Waits != "" {
				r.Waits = ""
				s.save(r)
			}
		} else {
			if err := s.apply(r, lifecycle.RunProject{}, ""); err != nil {
				return err
			}
			s.stepLater(r.ID, req.OverThreshold)
		}
		v = r.view()
		return nil
	})
	return v, err
}

// leadFor is the ID of the Lead that req.Text names: its ID, else the name,
// ID, or URL of its Project with case ignored, else the Project that the
// Tracker finds for it.
func (s *Scheduler) leadFor(ctx context.Context, req Request) (string, error) {
	ref := strings.TrimSpace(req.Text)
	if ref == "" {
		return "", errors.New("run needs a Project: its name, its ID, its URL, or its Lead")
	}
	var id string
	s.call(func() {
		if r, ok := s.find(ref); ok && r.Kind == lifecycle.KindLead {
			id = r.ID
			return
		}
		for _, r := range s.list() {
			if p := r.Project; r.Kind == lifecycle.KindLead && r.Stage != lifecycle.Done && p != nil &&
				(strings.EqualFold(p.Name, ref) || strings.EqualFold(p.ID, ref) || strings.EqualFold(p.URL, ref)) {
				id = r.ID
				return
			}
		}
	})
	if id != "" {
		return id, nil
	}
	p, err := s.d.Tracker.Project(ctx, req.Kind, ref)
	if err != nil {
		return "", err
	}
	s.call(func() {
		if r, ok := s.leadOf(p.ID); ok {
			id = r.ID
		}
	})
	if id == "" {
		name := p.Name
		if strings.ContainsAny(name, " \t") {
			name = fmt.Sprintf("%q", name)
		}
		return "", fmt.Errorf("%s has no Lead: lineup shape %s", p.Name, name)
	}
	return id, nil
}

// runProjects queues a run step for each Lead in Running. Only the loop
// calls it, at each tick.
func (s *Scheduler) runProjects() {
	for _, r := range s.list() {
		if r.Kind == lifecycle.KindLead && r.Stage == lifecycle.Running {
			s.stepLater(r.ID, false)
		}
	}
}

// stepLater queues a run step on the Lead's lane, so that the steps of one
// Lead never overlap. A step that waits on the lane already covers a step
// with no yes. Only the loop calls it.
func (s *Scheduler) stepLater(id string, yes bool) {
	if s.runSteps[id] && !yes {
		return
	}
	s.runSteps[id] = true
	s.enqueue(id, func(ctx context.Context) {
		s.call(func() { delete(s.runSteps, id) })
		s.step(ctx, id, yes)
	})
}

// step is one run step of the Lead (ARCH-LIFE-011, ARCH-LIFE-012). It reads
// the Project and the QA settings in the lane, plans from them and the
// Records in the loop, and starts each ready Issue through the add path, so
// the reducer checks the build threshold. Last it sends run-seen with the
// facts of the run. A failed read changes nothing.
func (s *Scheduler) step(ctx context.Context, id string, yes bool) {
	lead, ok := s.snapshot(id)
	if !ok || lead.Stage != lifecycle.Running || lead.Project == nil {
		return
	}
	p, err := s.d.Tracker.Project(ctx, lead.Project.Kind, lead.Project.ID)
	if err != nil {
		s.d.Log.Warn("read the Project", "task", id, "project", lead.Project.ID, "err", err)
		return
	}
	qaOn, err := s.qaOn(ctx, p)
	if err != nil {
		s.d.Log.Warn("qa settings", "task", id, "err", err)
		return
	}
	split := make([]string, len(p.Issues))
	for i, is := range p.Issues {
		split[i] = is.Identifier
	}
	var pl runPlan
	s.call(func() {
		// The split orders the tabs of the Project's session, so the Lead
		// keeps it before a Task of the run opens (PROD-PROJ-015).
		if r, ok := s.recs[id]; ok && !slices.Equal(r.Split, split) {
			r.Split = split
			s.save(r)
		}
		pl = s.plan(id, p, qaOn)
	})
	starts := pl.ready
	if yes && slices.Contains(starts, pl.waits) {
		starts = append([]string{pl.waits}, slices.DeleteFunc(slices.Clone(starts), func(is string) bool { return is == pl.waits })...)
	}
	skill := brief.Skill(p.Brief)
	var waits, detail string
	for _, issue := range starts {
		req := Request{Op: "add", Issue: issue, Kind: p.Kind, Set: map[string]string{"skill": skill}, OverThreshold: yes && issue == pl.waits}
		_, err := s.add(ctx, req, id)
		var over *lifecycle.OverThresholdError
		switch {
		case err == nil, errors.Is(err, errStarted):
		case errors.Is(err, errRunStopped):
			return
		case errors.As(err, &over):
			waits, detail = issue, fmt.Sprintf("%s %d/%d: %s waits", over.Kind, over.Count, over.Threshold, issue)
		default:
			s.runFailed(id, issue, err)
		}
		if waits != "" {
			break
		}
	}
	s.call(func() {
		r, ok := s.recs[id]
		if !ok || r.Stage != lifecycle.Running {
			return
		}
		if r.Waits != waits {
			r.Waits = waits
			s.save(r)
		}
		s.apply(r, lifecycle.RunSeen{Done: pl.done, Closed: pl.closed, Waits: detail}, "")
	})
}

// runPlan is what one run step does: the Issues to start, in the order of
// the Project, and the facts of the run.
type runPlan struct {
	ready []string
	// closed names the first dependency that closed with no merge, and the
	// Issue that waits for it.
	closed string
	// done is true when each Issue merged and each QA Task of the Project
	// ended (PROD-PROJ-014).
	done bool
	// waits is the Issue that waited at the threshold at the last step.
	waits string
}

// plan reads the Project against the Records. A run never starts an Issue
// that has a Task, or one that is not open, and it starts an Issue only once
// each Issue that blocks it merged (PROD-PROJ-007). Only the loop calls it.
func (s *Scheduler) plan(lead string, p Project, qaOn map[string]bool) runPlan {
	merged := func(id string, state IssueState) bool {
		r, ok := s.recs[id]
		return ok && r.mergedBuild() || state == IssueCompleted
	}
	closed := func(d Dependency) bool {
		if merged(d.Identifier, d.State) {
			return false
		}
		r, ok := s.recs[d.Identifier]
		return d.State == IssueCanceled || ok && r.Kind == lifecycle.KindBuild && r.Stage == lifecycle.Done
	}
	pl := runPlan{done: len(p.Issues) > 0}
	if r, ok := s.recs[lead]; ok {
		pl.waits = r.Waits
	}
	for _, is := range p.Issues {
		if !merged(is.Identifier, is.State) || !s.qaEnded(is.Identifier, qaOn) {
			pl.done = false
		}
		if _, ok := s.recs[is.Identifier]; ok || is.State != IssueOpen {
			continue
		}
		ready := true
		for _, d := range is.BlockedBy {
			if closed(d) && pl.closed == "" {
				pl.closed = fmt.Sprintf("%s closed with no merge: %s waits", d.Identifier, is.Identifier)
			}
			ready = ready && merged(d.Identifier, d.State)
		}
		if ready {
			pl.ready = append(pl.ready, is.Identifier)
		}
	}
	return pl
}

// qaEnded reports whether the QA of the Issue's build Task ended: its QA
// Task is Done, or the Task gets none. A merge in a Repo with QA on adds
// the QA Task on its lane, so a merged PR with no QA Task yet waits for it.
// A merge after the step read qaOn leaves its Repo out of qaOn, so its QA
// waits for the next step. Only the loop calls it.
func (s *Scheduler) qaEnded(issue string, qaOn map[string]bool) bool {
	r, ok := s.recs[issue]
	if !ok || !r.mergedBuild() {
		return true
	}
	if q, ok := s.recs[qaPrefix+r.ID]; ok {
		return q.Stage == lifecycle.Done
	}
	if r.PR == nil {
		return true
	}
	on, read := qaOn[r.Repo]
	return read && !on
}

// qaOn reads whether QA is on for each Repo that holds a merged build Task
// of the Project. It reads files, so only a lane calls it.
func (s *Scheduler) qaOn(ctx context.Context, p Project) (map[string]bool, error) {
	var repos []string
	s.call(func() {
		for _, is := range p.Issues {
			if r, ok := s.recs[is.Identifier]; ok && r.mergedBuild() && !slices.Contains(repos, r.Repo) {
				repos = append(repos, r.Repo)
			}
		}
	})
	on := map[string]bool{}
	for _, repo := range repos {
		qa, err := s.d.Config.QA(repo)
		if err != nil {
			return nil, err
		}
		on[repo] = qa.Enabled
	}
	return on, nil
}

// runFailed saves a start that failed for a reason other than a threshold
// as an event of the Lead, once for each run of the Project. Only a lane
// calls it.
func (s *Scheduler) runFailed(lead, issue string, err error) {
	detail := issue + ": " + err.Error()
	events, _ := s.d.Store.Events(lead)
	for _, ev := range slices.Backward(events) {
		if ev.Signal == (lifecycle.RunProject{}).Name() {
			break
		}
		if ev.Signal == runFailedSignal && ev.Detail == detail {
			return
		}
	}
	s.d.Log.Warn("run start", "task", lead, "issue", issue, "err", err)
	s.call(func() {
		if r, ok := s.recs[lead]; ok {
			s.save(r, store.Event{TaskID: lead, At: s.now(), Signal: runFailedSignal, From: r.Stage.String(), To: r.Stage.String(), Detail: detail})
		}
	})
}

// runSpec adds what a run gives a prompt. A build Task that a run started
// gets the Brief of its Project in its Working prompt (PROD-PROJ-009), and
// a Lead in Project done gets the results of its Project (PROD-PROJ-014).
// The Record keeps no Brief, so the lane reads the Project (PROD-PROJ-003).
func (s *Scheduler) runSpec(ctx context.Context, r Record, spec *WorkerSpec) error {
	var p Project
	switch {
	case r.Lead != "" && spec.Stage == lifecycle.Working:
		lead, ok := s.snapshot(r.Lead)
		if !ok || lead.Project == nil {
			return nil
		}
		p = *lead.Project
	case r.Kind == lifecycle.KindLead && spec.Stage == lifecycle.ProjectDone && r.Project != nil:
		p = *r.Project
	default:
		return nil
	}
	cur, err := s.d.Tracker.Project(ctx, p.Kind, p.ID)
	if err != nil {
		return err
	}
	if r.Kind != lifecycle.KindLead {
		spec.Brief = cur.Brief
		return nil
	}
	s.call(func() { spec.Results = s.results(cur) })
	return nil
}

// results is one line for each Issue of the Project: how its build Task
// ended, its PR, and how its QA Task ended. Only the loop calls it.
func (s *Scheduler) results(p Project) []string {
	var out []string
	for _, is := range p.Issues {
		r, ok := s.recs[is.Identifier]
		if !ok {
			out = append(out, fmt.Sprintf("%s: %s in the Tracker, with no Task", is.Identifier, is.State))
			continue
		}
		line := fmt.Sprintf("%s %s: %s", r.ID, r.Title, cmp.Or(string(r.Outcome), r.Stage.String()))
		if r.PR != nil {
			line += ", PR " + r.PR.URL
		}
		if q, ok := s.recs[qaPrefix+r.ID]; ok {
			line += ", QA " + cmp.Or(string(q.Outcome), q.Stage.String())
			if q.Verdict != "" {
				line += ": " + q.Verdict
			}
		}
		out = append(out, line)
	}
	return out
}
