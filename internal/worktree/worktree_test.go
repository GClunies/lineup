package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func sh(t *testing.T, dir string, argv ...string) string {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", argv, err, out)
	}
	return string(out)
}

// setup makes a temp repo, a clone of a temp origin whose default branch is
// trunk, and a wrapper that runs the real wt with an isolated user config.
func setup(t *testing.T) (bin, repo, marker string) {
	t.Helper()
	real, err := Require()
	if err != nil {
		t.Skip(err)
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	origin := filepath.Join(root, "origin")
	repo = filepath.Join(root, "repo")
	marker = filepath.Join(root, "prestart.txt")
	sh(t, root, "git", "init", "-q", "-b", "trunk", origin)
	commit(t, origin, "init")
	sh(t, root, "git", "clone", "-q", origin, repo)
	cfg := filepath.Join(root, "wt.toml")
	os.WriteFile(cfg, []byte("[list]\njson-schema = 1\n\n[pre-start]\nmark = \"echo ran >> "+marker+"\"\n"), 0o644)
	bin = filepath.Join(root, "wt")
	os.WriteFile(bin, []byte("#!/bin/sh\nexec "+real+" --config "+cfg+" \"$@\"\n"), 0o755)
	return bin, repo, marker
}

func TestHooksListsTheUsersAndTheReposHooks(t *testing.T) {
	bin, repo, _ := setup(t)
	os.MkdirAll(filepath.Join(repo, ".config"), 0o755)
	os.WriteFile(filepath.Join(repo, ".config", "wt.toml"), []byte("[post-start]\ncopy = \"wt step copy-ignored\"\n"), 0o644)
	got, err := Hooks(context.Background(), bin, repo)
	if err != nil {
		t.Fatal(err)
	}
	want := []Hook{
		{Type: "pre-start", Source: "user", Name: "mark", Template: "echo ran >> " + filepath.Join(filepath.Dir(repo), "prestart.txt")},
		{Type: "post-start", Source: "project", Name: "copy", Template: "wt step copy-ignored"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hooks %+v, want %+v", got, want)
	}
}

func TestCreatePathRemove(t *testing.T) {
	bin, repo, marker := setup(t)
	ctx := context.Background()

	if p, err := Path(ctx, bin, repo, "feat/x"); err != nil || p != "" {
		t.Fatalf("before create: %q %v", p, err)
	}
	argv := CreateArgv(bin, repo, "feat/x")
	sh(t, t.TempDir(), argv...)
	wt, err := Path(ctx, bin, repo, "feat/x")
	if err != nil || wt == "" {
		t.Fatalf("Path = %q %v", wt, err)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(marker); strings.Count(string(data), "ran") != 1 {
		t.Errorf("pre-start hook runs = %q", data)
	}

	sh(t, t.TempDir(), argv...) // restart: the branch and worktree exist

	sh(t, repo, "git", "branch", "feat/old")
	sh(t, t.TempDir(), CreateArgv(bin, repo, "feat/old")...) // branch exists, no worktree
	if old, err := Path(ctx, bin, repo, "feat/old"); err != nil || old == "" {
		t.Fatalf("Path of the existing branch = %q %v", old, err)
	}

	for range 2 {
		if err := Remove(ctx, bin, repo, "feat/x", wt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree still there: %v", err)
	}
}

func TestDiffBaseFollowsTheDefaultBranch(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	origin := filepath.Join(root, "origin")
	sh(t, root, "git", "init", "-q", "-b", "trunk", origin)
	commit(t, origin, "first")
	first := strings.TrimSpace(sh(t, origin, "git", "rev-parse", "HEAD"))
	clone := filepath.Join(root, "clone")
	sh(t, root, "git", "clone", "-q", origin, clone)
	sh(t, clone, "git", "switch", "-q", "-c", "feat")
	commit(t, clone, "feat")
	if base, err := DiffBase(ctx, clone); err != nil || base != first {
		t.Fatalf("DiffBase = %q, %v, want the branch point %s on origin/trunk", base, err, first)
	}

	commit(t, origin, "second")
	second := strings.TrimSpace(sh(t, origin, "git", "rev-parse", "HEAD"))
	sh(t, clone, "git", "fetch", "-q")
	sh(t, clone, "git", "-c", "user.name=t", "-c", "user.email=t@t", "rebase", "-q", "origin/trunk")
	if base, err := DiffBase(ctx, clone); err != nil || base != second {
		t.Fatalf("after a rebase DiffBase = %q, %v, want the new head of origin/trunk %s", base, err, second)
	}

	// With no origin/HEAD, the base is the merge-base with origin/main.
	sh(t, clone, "git", "remote", "set-head", "origin", "-d")
	sh(t, clone, "git", "update-ref", "refs/remotes/origin/main", first)
	if base, err := DiffBase(ctx, clone); err != nil || base != first {
		t.Fatalf("with no origin/HEAD DiffBase = %q, %v, want the merge-base with origin/main %s", base, err, first)
	}

	if _, err := DiffBase(ctx, filepath.Join(root, "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("DiffBase of a missing folder: err = %v, want fs.ErrNotExist", err)
	}
	if _, err := DiffBase(ctx, root); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("DiffBase of a folder that is no worktree: err = %v, want a git error", err)
	}
}

// put writes the file, with its folders, in the folder dir.
func put(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Changed lists what the branch changed since it left origin's default
// branch: its commits, its uncommitted changes, and its untracked files. It
// lists no ignored file, and no file that only the default branch changed.
func TestChangedListsTheFilesThatTheBranchChanged(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	origin := filepath.Join(root, "origin")
	sh(t, root, "git", "init", "-q", "-b", "trunk", origin)
	for name, text := range map[string]string{".gitignore": "*.log\n", "README.md": "lineup\n", "old.txt": "moved\n", "kept.txt": "kept\n"} {
		put(t, origin, name, text)
	}
	sh(t, origin, "git", "add", ".")
	commit(t, origin, "first")
	clone := filepath.Join(root, "clone")
	sh(t, root, "git", "clone", "-q", origin, clone)
	sh(t, clone, "git", "switch", "-q", "-c", "feat")
	put(t, clone, "models/billing.sql", "select 1\n")
	sh(t, clone, "git", "add", ".")
	sh(t, clone, "git", "mv", "old.txt", "new.txt")
	commit(t, clone, "feat")
	put(t, clone, "README.md", "lineup, changed\n")
	put(t, clone, "docs/new notes.md", "draft\n")
	put(t, clone, "debug.log", "noise\n")
	// kept.txt leaves the index, so git diff and git ls-files both name it.
	sh(t, clone, "git", "rm", "-q", "--cached", "kept.txt")
	put(t, origin, "upstream.txt", "later\n")
	sh(t, origin, "git", "add", ".")
	commit(t, origin, "second")
	sh(t, clone, "git", "fetch", "-q")

	want := []string{"README.md", "docs/new notes.md", "kept.txt", "models/billing.sql", "new.txt", "old.txt"}
	if got, err := Changed(ctx, clone); err != nil || !slices.Equal(got, want) {
		t.Fatalf("Changed = %q, %v, want %q", got, err, want)
	}
	if _, err := Changed(ctx, filepath.Join(root, "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Changed of a missing folder: err = %v, want fs.ErrNotExist", err)
	}
}

func head(t *testing.T, dir, rev string) string {
	t.Helper()
	return strings.TrimSpace(sh(t, dir, "git", "rev-parse", rev))
}

// The local default branch is behind origin. A new build worktree starts
// from origin's default branch, and the main checkout stays as it was
// (ARCH-TREE-001).
func TestCreateStartsANewBranchFromOriginsDefaultBranch(t *testing.T) {
	bin, repo, _ := setup(t)
	ctx := context.Background()
	origin := filepath.Join(filepath.Dir(repo), "origin")
	commit(t, origin, "later")
	latest := head(t, origin, "HEAD")
	before := []string{head(t, repo, "HEAD"), head(t, repo, "refs/heads/trunk"), sh(t, repo, "git", "branch", "--show-current"), sh(t, repo, "git", "status", "--porcelain")}

	sh(t, t.TempDir(), CreateArgv(bin, repo, "feat/new")...)
	wt, err := Path(ctx, bin, repo, "feat/new")
	if err != nil || wt == "" {
		t.Fatalf("Path = %q %v", wt, err)
	}
	if got := head(t, wt, "HEAD"); got != latest {
		t.Errorf("the new worktree starts at %s, want origin's head %s", got, latest)
	}
	after := []string{head(t, repo, "HEAD"), head(t, repo, "refs/heads/trunk"), sh(t, repo, "git", "branch", "--show-current"), sh(t, repo, "git", "status", "--porcelain")}
	if !slices.Equal(after, before) {
		t.Errorf("the main checkout changed: HEAD, trunk, branch, status = %q, want %q", after, before)
	}
}

// With origin unreachable, the setup fails and makes no worktree on the stale
// local default branch (ARCH-TREE-001).
func TestCreateFailsWhenTheFetchFails(t *testing.T) {
	bin, repo, _ := setup(t)
	sh(t, repo, "git", "remote", "set-url", "origin", filepath.Join(filepath.Dir(repo), "gone"))
	argv := CreateArgv(bin, repo, "feat/offline")
	if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err == nil {
		t.Fatalf("setup with an unreachable origin succeeded:\n%s", out)
	}
	if wt, err := Path(context.Background(), bin, repo, "feat/offline"); err != nil || wt != "" {
		t.Fatalf("Path = %q %v, want no worktree", wt, err)
	}
}

// A branch that exists keeps its commits. Its worktree starts at the branch,
// not at origin's default branch.
func TestCreateKeepsABranchThatExists(t *testing.T) {
	bin, repo, _ := setup(t)
	sh(t, repo, "git", "switch", "-q", "-c", "feat/kept")
	commit(t, repo, "work")
	sh(t, repo, "git", "switch", "-q", "trunk")
	kept := head(t, repo, "refs/heads/feat/kept")
	commit(t, filepath.Join(filepath.Dir(repo), "origin"), "later")

	sh(t, t.TempDir(), CreateArgv(bin, repo, "feat/kept")...)
	wt, err := Path(context.Background(), bin, repo, "feat/kept")
	if err != nil || wt == "" {
		t.Fatalf("Path = %q %v", wt, err)
	}
	if got := head(t, wt, "HEAD"); got != kept {
		t.Errorf("the worktree of the existing branch is at %s, want the branch's commit %s", got, kept)
	}
}

// The user can add several Tasks of one Repo at once. Their parallel setups
// each fetch origin's default branch, and each starts from its head.
func TestParallelCreatesEachStartFromOriginsDefaultBranch(t *testing.T) {
	bin, repo, _ := setup(t)
	ctx := context.Background()
	commit(t, filepath.Join(filepath.Dir(repo), "origin"), "later")
	latest := head(t, filepath.Join(filepath.Dir(repo), "origin"), "HEAD")
	branches := []string{"feat/a", "feat/b"}
	errs := make(chan error, len(branches))
	for _, b := range branches {
		go func() {
			argv := CreateArgv(bin, repo, b)
			out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
			if err != nil {
				err = fmt.Errorf("setup of %s: %w\n%s", b, err, out)
			}
			errs <- err
		}()
	}
	for range branches {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	for _, b := range branches {
		wt, err := Path(ctx, bin, repo, b)
		if err != nil || wt == "" {
			t.Fatalf("Path of %s = %q %v", b, wt, err)
		}
		if got := head(t, wt, "HEAD"); got != latest {
			t.Errorf("%s starts at %s, want origin's head %s", b, got, latest)
		}
	}
}

func TestCreateFailsWhenHookFails(t *testing.T) {
	bin, repo, _ := setup(t)
	os.WriteFile(filepath.Join(filepath.Dir(repo), "wt.toml"), []byte("[pre-start]\nbad = \"exit 7\"\n"), 0o644)
	argv := CreateArgv(bin, repo, "feat/y")
	if err := exec.Command(argv[0], argv[1:]...).Run(); err == nil {
		t.Fatal("a failing pre-start hook must fail setup")
	}
}

// A Worker can switch the Task's worktree to another branch, for example for a
// follow-up PR. Remove still finds the worktree by the path that setup
// recorded, keeps it while it holds uncommitted changes, and a new setup of the
// branch then works (ARCH-TREE-006).
func TestRemoveFindsAWorktreeThatMovedToAnotherBranch(t *testing.T) {
	bin, repo, _ := setup(t)
	ctx := context.Background()
	argv := CreateArgv(bin, repo, "feat/x")
	sh(t, t.TempDir(), argv...)
	wt, err := Path(ctx, bin, repo, "feat/x")
	if err != nil || wt == "" {
		t.Fatalf("Path = %q %v", wt, err)
	}
	sh(t, wt, "git", "switch", "-q", "-c", "feat/x-followup")
	notes := filepath.Join(wt, "notes.txt")
	if err := os.WriteFile(notes, []byte("draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Remove(ctx, bin, repo, "feat/x", wt); !errors.Is(err, ErrUncommitted) {
		t.Fatalf("Remove of the moved dirty worktree: err = %v, want ErrUncommitted", err)
	}
	if _, err := os.Stat(notes); err != nil {
		t.Fatalf("the dirty worktree is gone: %v", err)
	}
	os.Remove(notes)
	if err := Remove(ctx, bin, repo, "feat/x", wt); err != nil {
		t.Fatalf("Remove of the moved clean worktree: %v", err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("the moved worktree is still there: %v", err)
	}
	sh(t, t.TempDir(), argv...) // a new setup of feat/x
}

// wt remove fails on a dirty worktree, so Remove refuses it before wt runs,
// with an error that callers can tell apart.
func TestRemoveKeepsAWorktreeWithUncommittedChanges(t *testing.T) {
	bin, repo, _ := setup(t)
	ctx := context.Background()
	sh(t, t.TempDir(), CreateArgv(bin, repo, "feat/dirty")...)
	wt, err := Path(ctx, bin, repo, "feat/dirty")
	if err != nil || wt == "" {
		t.Fatalf("Path = %q %v", wt, err)
	}
	if err := os.WriteFile(filepath.Join(wt, "notes.txt"), []byte("draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Remove(ctx, bin, repo, "feat/dirty", ""); !errors.Is(err, ErrUncommitted) {
		t.Fatalf("Remove of a dirty worktree: err = %v, want ErrUncommitted", err)
	}
	if _, err := os.Stat(filepath.Join(wt, "notes.txt")); err != nil {
		t.Fatalf("the dirty worktree is gone: %v", err)
	}
	os.Remove(filepath.Join(wt, "notes.txt"))
	if err := Remove(ctx, bin, repo, "feat/dirty", ""); err != nil {
		t.Fatalf("Remove of the cleaned worktree: %v", err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("the cleaned worktree is still there: %v", err)
	}
}

// The user can delete a worktree's folder by hand. Remove of its path prunes
// what git still records of it.
func TestRemoveOfAWorktreeWhoseFolderIsGone(t *testing.T) {
	bin, repo, _ := setup(t)
	ctx := context.Background()
	sh(t, t.TempDir(), CreateArgv(bin, repo, "feat/gone")...)
	wt, err := Path(ctx, bin, repo, "feat/gone")
	if err != nil || wt == "" {
		t.Fatalf("Path = %q %v", wt, err)
	}
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	if err := Remove(ctx, bin, repo, "feat/gone", wt); err != nil {
		t.Fatalf("Remove of a worktree whose folder is gone: %v", err)
	}
	if list := sh(t, repo, "git", "worktree", "list"); strings.Contains(list, wt) {
		t.Fatalf("git still lists the worktree:\n%s", list)
	}
}
