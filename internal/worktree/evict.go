package worktree

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// Evict deletes the build worktree that find gives at the end of its keep
// period, whatever it holds. It first commits the uncommitted changes on the
// worktree's branch, and the branch stays (ARCH-TREE-007). It returns the
// branch of the commit, or "" when the worktree had nothing to commit.
func Evict(ctx context.Context, bin, repo, branch, path, task string) (string, error) {
	path, err := find(ctx, bin, repo, branch, path)
	if err != nil || path == "" {
		return "", err
	}
	var saved string
	if _, err := os.Stat(path); err == nil {
		if saved, err = save(ctx, path, task); err != nil {
			return "", err
		}
	}
	args := []string{"-C", repo, "-y", "remove", "--foreground", "--force"}
	if saved != "" {
		args = append(args, "--no-delete-branch")
	}
	_, err = run(ctx, bin, append(args, path)...)
	return saved, err
}

// EvictDetached deletes the review or QA worktree at path at the end of its
// keep period, whatever it holds. Its uncommitted changes and its commits on
// no branch and no remote first go on a new branch (ARCH-TREE-007). It
// returns that branch, or "" when the worktree had nothing to save.
func EvictDetached(ctx context.Context, main, path, task string) (string, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	saved, err := save(ctx, path, task)
	if err != nil {
		return "", err
	}
	_, err = git(ctx, main, "worktree", "remove", "--force", path)
	return saved, err
}

// save commits the uncommitted changes of the worktree at path, untracked
// files included and ignored files not, on its branch. A detached worktree
// with changes or with a commit on no branch and no remote first switches to
// the new branch lineup/<task>. save returns the branch that holds the work,
// or "" when the worktree has none to save (PROD-TABS-022).
func save(ctx context.Context, path, task string) (string, error) {
	changes, err := git(ctx, path, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	branch, err := git(ctx, path, "branch", "--show-current")
	if err != nil {
		return "", err
	}
	if branch == "" {
		local, err := git(ctx, path, "rev-list", "-n1", "HEAD", "--not", "--branches", "--remotes")
		if err != nil || changes == "" && local == "" {
			return "", err
		}
		if branch, err = switchNew(ctx, path, "lineup/"+slug(task)); err != nil {
			return "", err
		}
	} else if changes == "" {
		return "", nil
	}
	if changes != "" {
		// --no-verify, because a hook of the Repo can refuse the commit.
		msg := "lineup: commit the changes of " + task + " before its worktree goes"
		for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "--no-verify", "-m", msg}} {
			if _, err := git(ctx, path, args...); err != nil {
				return "", err
			}
		}
	}
	return branch, nil
}

// switchNew switches the worktree at path to a new branch at its HEAD: name,
// or name-2, name-3, and on when the branch exists. It returns the branch.
func switchNew(ctx context.Context, path, name string) (string, error) {
	for n := 1; ; n++ {
		branch := name
		if n > 1 {
			branch += "-" + strconv.Itoa(n)
		}
		if _, err := git(ctx, path, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
			continue
		}
		if _, err := git(ctx, path, "switch", "-q", "-c", branch); err != nil {
			return "", err
		}
		return branch, nil
	}
}

// slug is the Task ID with "-" for each character outside A-Z, a-z, 0-9, ".",
// "_", and "-", so that it fits in a branch name.
func slug(task string) string {
	return strings.Map(func(r rune) rune {
		if 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || strings.ContainsRune("._-", r) {
			return r
		}
		return '-'
	}, task)
}
