package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/scheduler"
)

// projectSetup has crexi/data, whose Tracker is Linear, and crexi/web, whose
// Tracker is GitHub, below ~/repos. Its one Linear Project is Billing, p1.
// asked counts the reads of Linear.
type projectSetup struct {
	env   projectEnv
	file  string // repos.json
	data  string
	asked int
}

func newProjectSetup(t *testing.T) *projectSetup {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	s := &projectSetup{
		file: filepath.Join(t.TempDir(), "repos.json"),
		data: gitCheckout(t, filepath.Join(home, "repos", "crexi", "data"), "git@github.com:crexi/data.git"),
	}
	gitCheckout(t, filepath.Join(home, "repos", "crexi", "web"), "git@github.com:crexi/web.git")
	cfg := filepath.Join(t.TempDir(), "config.toml")
	body := "roots = [\"~/repos\"]\n[repos.\"crexi/data\"]\ntracker = \"linear\"\n[repos.\"crexi/web\"]\ntracker = \"github\"\n"
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s.env = projectEnv{configPath: cfg, choicesPath: func() (string, error) { return s.file, nil },
		project: func(_ context.Context, ref string) (linear.ProjectDetail, error) {
			s.asked++
			if strings.EqualFold(ref, "billing") {
				return linear.ProjectDetail{ID: "p1", Name: "Billing"}, nil
			}
			return linear.ProjectDetail{}, fmt.Errorf("%w is named %q", linear.ErrNoProject, ref)
		}}
	return s
}

// lineup project repo keeps the checkout as the Repo of the Project and
// prints one line. The Repo takes a folder name, a key, or a path, and the
// next start of an Issue of the Project, whose team is on no Repo, takes it
// (PROD-REPO-014).
func TestLineupProjectRepoSetsTheRepoOfTheProject(t *testing.T) {
	s := newProjectSetup(t)
	for _, repo := range []string{"data", "crexi/data", s.data} {
		var out bytes.Buffer
		if err := cmdProject(context.Background(), []string{"repo", "billing", repo}, &out, s.env); err != nil {
			t.Fatalf("%s: %v", repo, err)
		}
		if out.String() != "Billing works in crexi/data\n" {
			t.Fatalf("%s: printed %q", repo, out.String())
		}
		if got, ok, err := config.NewRepoChoices(s.file).Get("p1"); err != nil || !ok || got != s.data {
			t.Fatalf("%s: the pick of p1 is %q %v %v, want %s", repo, got, ok, err, s.data)
		}
	}
	g, err := config.Load(s.env.configPath)
	if err != nil {
		t.Fatal(err)
	}
	lin := &fakeIssues{issues: map[string]linear.Issue{"OPS-1": {ID: "uuid-OPS-1", Identifier: "OPS-1"}}}
	p := configPort{cfg: g, choices: config.NewRepoChoices(s.file), linear: lin}
	is := scheduler.Issue{Kind: scheduler.KindLinear, Workspace: "ws", ID: "uuid-OPS-1", Identifier: "OPS-1", TeamKey: "OPS", ProjectID: "p1"}
	if repo, err := p.RepoForIssue(context.Background(), is); err != nil || repo != s.data {
		t.Fatalf("the next start: repo %q %v, want %s", repo, err, s.data)
	}
}

// A Repo with no checkout, a Repo whose Tracker is not Linear, and an unknown
// Project fail with their reason and keep no pick. A bad Repo reads nothing
// from Linear.
func TestLineupProjectRepoRefusesABadRepoOrProject(t *testing.T) {
	for _, c := range []struct {
		name, project, repo, want string
		asks                      int
	}{
		{"a Repo with no checkout", "billing", "nope", "no checkout named nope below roots ~/repos: add its parent folder to roots or pass a path", 0},
		{"a Repo whose Tracker is not Linear", "billing", "web", "crexi/web takes no Linear Issue: its tracker is github", 0},
		{"an unknown Project", "Payments", "data", `no Linear Project is named "Payments"`, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newProjectSetup(t)
			err := cmdProject(context.Background(), []string{"repo", c.project, c.repo}, &bytes.Buffer{}, s.env)
			if err == nil || err.Error() != c.want {
				t.Fatalf("err %v, want %q", err, c.want)
			}
			if _, err := os.Stat(s.file); !errors.Is(err, os.ErrNotExist) || s.asked != c.asks {
				t.Fatalf("repos.json: %v, Linear reads %d, want no file and %d reads", err, s.asked, c.asks)
			}
		})
	}
}

func TestLineupProjectTakesOnlyRepoAndTwoArguments(t *testing.T) {
	s := newProjectSetup(t)
	for _, args := range [][]string{nil, {"repo"}, {"repo", "billing"}, {"repo", "billing", "data", "web"}, {"shape", "billing", "data"}} {
		if err := cmdProject(context.Background(), args, &bytes.Buffer{}, s.env); !errors.Is(err, errUsage) || !strings.Contains(err.Error(), projectRepoUsage) {
			t.Errorf("lineup project %q: %v, want the usage", args, err)
		}
	}
	if !strings.Contains(usage, "  lineup project repo <project> <repo>\n") {
		t.Error("the usage text has no lineup project repo")
	}
}
