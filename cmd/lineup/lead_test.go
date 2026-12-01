package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/scheduler"
)

// projectSpy is a Linear Tracker with one Project.
type projectSpy struct {
	spyTracker
	refs *[]string
}

func (p projectSpy) Project(_ context.Context, ref string) (scheduler.Project, error) {
	*p.refs = append(*p.refs, ref)
	return scheduler.Project{ID: "p-1", Name: "Billing"}, nil
}

// A Project comes from Linear when the request names no Tracker. lineup
// shapes no GitHub Project yet (PROD-PROJ-001, ARCH-TRACK-001).
func TestTheMuxReadsAProjectOnlyFromLinear(t *testing.T) {
	var calls, refs []string
	mux := trackerMux{kinds: map[string]issueTracker{
		scheduler.KindLinear: projectSpy{spyTracker{name: "linear", calls: &calls}, &refs},
		scheduler.KindGitHub: spyTracker{name: "github", calls: &calls},
	}}
	p, err := mux.Project(context.Background(), "", "Billing")
	if err != nil || p.Kind != scheduler.KindLinear || p.ID != "p-1" || !slices.Equal(refs, []string{"Billing"}) {
		t.Fatalf("Project = %+v %v, refs %v", p, err, refs)
	}
	if _, err := mux.Project(context.Background(), scheduler.KindGitHub, "octo/1"); err == nil || !strings.Contains(err.Error(), "only a Linear Project") {
		t.Fatalf("a GitHub Project: err = %v", err)
	}
}

// The Repos of a Project are the checkouts of its teams' Repos, each once, by
// Repo key, and a team key matches in any case (PROD-PROJ-017).
func TestTheReposOfAProjectComeFromItsTeams(t *testing.T) {
	s := newSharedTeam(t)
	if got := s.p.ReposForTeams([]string{"eng", "PD"}); !slices.Equal(got, []string{s.backend, s.data}) {
		t.Fatalf("ReposForTeams(eng, PD) = %v, want backend, data", got)
	}
	if got := s.p.ReposForTeams([]string{"OPS"}); len(got) != 0 {
		t.Fatalf("a team on no Repo gave %v", got)
	}
}
