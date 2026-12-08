package main

import (
	"cmp"
	"context"
	"fmt"
	"io"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/scheduler"
)

// This file holds lineup project repo, which sets the Repo of a Linear
// Project and starts nothing (PROD-REPO-014).

const projectRepoUsage = "lineup project repo <project> <repo>"

// projectEnv is what lineup project reaches outside the config file. The
// tests replace each field.
type projectEnv struct {
	configPath string
	// choicesPath is the file that keeps the Repo of each Linear Project.
	choicesPath func() (string, error)
	// project finds the Linear Project that ref names.
	project func(ctx context.Context, ref string) (linear.ProjectDetail, error)
}

func realProjectEnv() projectEnv {
	return projectEnv{configPath: configPath(), choicesPath: config.DefaultRepoChoicesPath, project: findLinearProject}
}

// findLinearProject finds the Project that ref names, by its name, its ID, or
// its URL, in the signed-in Linear workspaces.
func findLinearProject(ctx context.Context, ref string) (linear.ProjectDetail, error) {
	wss, err := linear.Workspaces()
	if err != nil {
		return linear.ProjectDetail{}, err
	}
	_, p, err := linear.FindProject(ctx, wss, ref)
	return p, err
}

// cmdProject keeps the checkout of the Repo as the Repo of the Project, as a
// pick in the Board's Repo picker does. It finds the Repo first, so a bad
// Repo reads nothing from Linear.
func cmdProject(ctx context.Context, args []string, out io.Writer, env projectEnv) error {
	if len(args) != 3 || args[0] != "repo" {
		return fmt.Errorf("%w: %s", errUsage, projectRepoUsage)
	}
	g, err := config.Load(env.configPath)
	if err != nil {
		return err
	}
	repo, err := g.FindCheckout(args[2])
	if err != nil {
		return err
	}
	// A start refuses a Linear Issue in a Repo of another Tracker.
	key, tracker := g.RepoTracker(repo)
	if tracker != scheduler.KindLinear {
		return fmt.Errorf("%s takes no Linear Issue: its tracker is %s", key, cmp.Or(tracker, "not set"))
	}
	p, err := env.project(ctx, args[1])
	if err != nil {
		return err
	}
	path, err := env.choicesPath()
	if err != nil {
		return err
	}
	if err := config.NewRepoChoices(path).Set(p.ID, repo); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s works in %s\n", p.Name, key)
	return nil
}
