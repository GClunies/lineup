package scheduler

import (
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
func projectSession(name string) string { return "◆ " + name }

// shape adds the Lead of the Project that req.Text names and starts it in
// Shaping (PROD-PROJ-002). The Repos of the Project are those of its Linear
// teams, or the checkouts of the repositories of its GitHub Project. The Lead
// runs in the main checkout of the Repo that req.Repo names, else of the
// first Repo by key, and it reads each other Repo (PROD-PROJ-017). Past the projects threshold it adds
// nothing unless req.OverThreshold is the user's yes (PROD-LIFE-003).
func (s *Scheduler) shape(ctx context.Context, req Request) (TaskView, error) {
	ref := strings.TrimSpace(req.Text)
	if ref == "" {
		return TaskView{}, errors.New("shape needs a Project: its name, its ID, or its URL")
	}
	var picked string
	if req.Repo != "" {
		var err error
		if picked, err = s.d.Config.ResolveRepo(req.Repo); err != nil {
			return TaskView{}, err
		}
	}
	p, err := s.d.Tracker.Project(ctx, req.Kind, ref)
	if err != nil {
		return TaskView{}, err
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
		return TaskView{}, fmt.Errorf("%s: name one with lineup shape <project> --repo <repo>", why)
	}
	// The user can edit the Brief, the Issues, and the repositories at any
	// time, so the Record keeps none of them (PROD-PROJ-003).
	p.Brief, p.Issues, p.Repos = "", nil, nil
	var v TaskView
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
		v = r.view()
		return nil
	})
	return v, err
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
// Shaping is in the Tracker: an overview with each heading of the Brief in
// order, and one or more Issues (PROD-PROJ-018). Only a lane calls it.
func (s *Scheduler) shaped(ctx context.Context, p Project) (bool, error) {
	cur, err := s.d.Tracker.Project(ctx, p.Kind, p.ID)
	if err != nil {
		return false, err
	}
	return brief.Complete(cur.Brief) && len(cur.Issues) > 0, nil
}
