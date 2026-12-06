package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gclunies/lineup/internal/brief"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// workerQuestionSignal names the event of a Lead that got a Worker's
// question. The detail names the Worker's Task and the question.
const workerQuestionSignal = "worker-question"

// ask puts the Worker's question, or the count of its Draft replies, on its
// Task. The question of a build Task whose Lead runs its Project goes to the
// Lead first, and each other ask goes to the user (PROD-PROJ-010,
// PROD-PROJ-011). A Lead's question about a Worker names that Worker's Task.
func (s *Scheduler) ask(req Request) error {
	return s.with(req.Task, func(r *Record) error {
		if r.Job != JobWorker {
			return fmt.Errorf("%s has no live Worker", r.ID)
		}
		// A Lead's contract output is in the Tracker, and only Shaping has
		// one, so a Lead can always ask.
		if _, met := s.contractOutput(r, false); met && r.Kind != lifecycle.KindLead {
			return fmt.Errorf("%s: contract output exists", r.ID)
		}
		if r.Flag != "" && !r.Flag.Transient() {
			return fmt.Errorf("%s is flagged %s", r.ID, r.Flag)
		}
		if req.N > 0 {
			if r.Stage != lifecycle.Responding {
				return fmt.Errorf("%s: Draft replies wait only in Responding", r.ID)
			}
			return s.apply(r, lifecycle.WorkerStatus{State: "blocked", Kind: string(lifecycle.ReasonDrafts), Detail: drafts(req.N)}, "")
		}
		q := req.Text
		if rs := []rune(q); len(rs) > maxQuestion {
			q = string(rs[:maxQuestion])
		}
		if lead, ok := s.runningLead(r); ok {
			r.LeadGot = false
			if err := s.apply(r, lifecycle.AskedLead{Question: q}, ""); err != nil {
				return err
			}
			s.save(r)
			s.askLeadLater(lead.ID)
			return nil
		}
		about := ""
		if req.About != "" {
			w, ok := s.find(req.About)
			if r.Kind != lifecycle.KindLead || !ok || w.Lead != r.ID {
				return fmt.Errorf("%s is not a Task of the run of %s", CanonicalID(req.About), r.ID)
			}
			about = w.ID
		}
		if err := s.apply(r, lifecycle.WorkerStatus{State: "blocked", Kind: string(lifecycle.ReasonQuestion), Detail: q}, ""); err != nil {
			return err
		}
		if r.About != about {
			r.About = about
			s.save(r)
		}
		return nil
	})
}

// runningLead is the Lead of a build Task whose run goes on: the Lead in
// Running whose run started the Task. Only the loop calls it.
func (s *Scheduler) runningLead(r *Record) (*Record, bool) {
	if r.Kind != lifecycle.KindBuild || r.Lead == "" {
		return nil, false
	}
	lead, ok := s.recs[r.Lead]
	return lead, ok && lead.Kind == lifecycle.KindLead && lead.Stage == lifecycle.Running
}

// hearsWorkers reports whether lineup can type a Worker's question into the
// Lead now: the Lead runs its Project, its Worker is idle with no prompt that
// waits, and it has no flag but a run flag, so no question of its own waits
// for the user (ARCH-HARNESS-003).
func (r *Record) hearsWorkers() bool {
	return r.Kind == lifecycle.KindLead && r.Stage == lifecycle.Running && r.worker() == readyWorker &&
		r.Pending == nil && (r.Flag == "" || r.RunFlag())
}

// nextQuestion is the Task of the Lead's run whose question waits longest
// for lineup to type it, by the order of the Board. Only the loop calls it.
func (s *Scheduler) nextQuestion(lead *Record) *Record {
	for _, r := range s.list() {
		if r.Lead == lead.ID && r.Flag == lifecycle.ReasonAskedLead && !r.LeadGot {
			return r
		}
	}
	return nil
}

// routeQuestions queues the delivery of each question that waits for a
// running Lead. A question whose Lead no longer runs its Project goes to the
// user (PROD-WORKER-007). Only the loop calls it, at each tick.
func (s *Scheduler) routeQuestions() {
	for _, r := range s.list() {
		if r.Flag != lifecycle.ReasonAskedLead {
			continue
		}
		if lead, ok := s.runningLead(r); ok {
			if !r.LeadGot {
				s.askLeadLater(lead.ID)
			}
			continue
		}
		s.apply(r, lifecycle.WorkerStatus{State: "blocked", Kind: string(lifecycle.ReasonQuestion), Detail: r.FlagDetail}, "")
	}
}

// askLeadLater queues one delivery of a Worker's question on the Lead's
// lane. A delivery that waits on the lane already covers it. Only the loop
// calls it.
func (s *Scheduler) askLeadLater(id string) {
	if s.asking[id] {
		return
	}
	s.asking[id] = true
	s.enqueue(id, func(ctx context.Context) {
		s.call(func() { delete(s.asking, id) })
		s.askLead(ctx, id)
	})
}

// askLead types the next question that waits for the Lead into the Lead,
// when the Lead hears Workers. The Lead is prompted from the claim until its
// next status, as for a Stage prompt (PROD-PROJ-010, ARCH-HARNESS-003). Only
// a lane calls it.
func (s *Scheduler) askLead(ctx context.Context, id string) {
	var lead, task Record
	s.call(func() {
		if l, ok := s.recs[id]; ok && l.hearsWorkers() {
			if w := s.nextQuestion(l); w != nil {
				lead, task = *l, *w
			}
		}
	})
	if task.ID == "" {
		return
	}
	spec := s.spec(lead, lead.Stage)
	spec.Restart, spec.Steers = false, nil
	spec.Question = &WorkerQuestion{Task: task.ID, Title: task.Title, Repo: task.Repo, Stage: task.Stage.String(), Text: task.FlagDetail}
	prompt, err := s.d.Harness.Prompt(ctx, spec)
	if err != nil {
		s.d.Log.Warn("worker question", "task", id, "worker", task.ID, "err", err)
		return
	}
	var claimed bool
	var was string
	s.call(func() {
		l, w := s.recs[id], s.recs[task.ID]
		claimed = l != nil && w != nil && l.hearsWorkers() && l.BlockID == lead.BlockID &&
			w.Lead == id && w.Flag == lifecycle.ReasonAskedLead && w.FlagDetail == task.FlagDetail && !w.LeadGot
		if !claimed {
			return
		}
		was, l.WorkerState, l.PendingSince = l.WorkerState, promptedState, s.now()
		w.LeadGot = true
		s.save(l, store.Event{TaskID: id, At: s.now(), Signal: workerQuestionSignal, From: l.Stage.String(), To: l.Stage.String(),
			Detail: task.ID + ": " + task.FlagDetail})
		s.save(w)
	})
	if !claimed {
		return
	}
	if err := s.d.Rex.Type(ctx, lead.SessionID, lead.BlockID, prompt); err != nil {
		s.d.Log.Warn("type a worker question into the Lead", "task", id, "worker", task.ID, "err", err)
		s.call(func() {
			if l, ok := s.recs[id]; ok && l.WorkerState == promptedState {
				l.WorkerState = was
				s.save(l)
			}
			if w, ok := s.recs[task.ID]; ok {
				w.LeadGot = false
				s.save(w)
			}
		})
	}
}

// answer types the Lead's answer into the Worker that asked it, as a
// recorded steer. The answer cites a heading of the Brief, which lineup
// reads from the Tracker now, so the Lead answers only from the Brief
// (PROD-PROJ-010).
func (s *Scheduler) answer(ctx context.Context, req Request) error {
	cite, text := strings.TrimSpace(req.Cite), strings.TrimSpace(req.Text)
	if cite == "" || text == "" {
		return errors.New(`answer needs a heading of the Brief and a text: lineup answer <task> --cite "<heading>" "<text>"`)
	}
	var id string
	var p Project
	err := s.with(req.Task, func(r *Record) error {
		id = r.ID
		lead, ok := s.recs[r.Lead]
		if r.Flag != lifecycle.ReasonAskedLead || !ok || lead.Project == nil {
			return fmt.Errorf("%s has no question for its Lead", r.ID)
		}
		p = *lead.Project
		return nil
	})
	if err != nil {
		return err
	}
	cur, err := s.d.Tracker.Project(ctx, p.Kind, p.ID)
	if err != nil {
		return fmt.Errorf("read the Brief of %s: %w", p.Name, err)
	}
	heading, ok := brief.Cited(cur.Brief, cite)
	if !ok {
		return fmt.Errorf("%q is not a heading of the Brief of %s. Its headings are %s", cite, p.Name, strings.Join(brief.Titles(cur.Brief), ", "))
	}
	steer := fmt.Sprintf("Your Lead answers from the Brief, under %s: %s", heading, text)
	if _, err := s.toWorker(ctx, Request{Op: "steer", Task: id, Text: steer}); err != nil {
		return err
	}
	return s.signal(id, lifecycle.LeadAnswered{})
}
