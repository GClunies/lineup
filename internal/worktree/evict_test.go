package worktree

import (
	"context"
	"os"
	"strings"
	"testing"
)

// identity gives the Repo a git user, as the user's own config does.
func identity(t *testing.T, repo string) {
	t.Helper()
	sh(t, repo, "git", "config", "user.name", "Ada")
	sh(t, repo, "git", "config", "user.email", "ada@example.com")
}

// gone fails the test when the worktree's folder is still there or git still
// lists the worktree.
func gone(t *testing.T, main, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the worktree's folder is still there: %v", err)
	}
	if list := sh(t, main, "git", "worktree", "list"); strings.Contains(list, path) {
		t.Fatalf("git still lists the worktree:\n%s", list)
	}
}

// files lists the files that the commit rev changed.
func files(t *testing.T, repo, rev string) string {
	t.Helper()
	return strings.TrimSpace(sh(t, repo, "git", "show", "--name-only", "--format=", rev))
}

// At the end of its keep period, a build worktree with only untracked files
// goes. Its branch stays, with one new commit that holds the untracked files
// and no ignored file (PROD-TABS-022, ARCH-TREE-007).
func TestEvictCommitsTheUntrackedFilesOnTheBranchAndRemovesTheWorktree(t *testing.T) {
	bin, repo, _ := setup(t)
	identity(t, repo)
	ctx := context.Background()
	sh(t, t.TempDir(), CreateArgv(bin, repo, "feat/x")...)
	wt, err := Path(ctx, bin, repo, "feat/x")
	if err != nil || wt == "" {
		t.Fatalf("Path = %q %v", wt, err)
	}
	before := head(t, repo, "refs/heads/feat/x")
	put(t, repo, ".git/info/exclude", ".env\n")
	put(t, wt, "notes/draft.md", "draft\n")
	put(t, wt, ".env", "TOKEN=1\n")

	branch, err := Evict(ctx, bin, repo, "feat/x", wt, "ENG-1")
	if err != nil || branch != "feat/x" {
		t.Fatalf("Evict = %q, %v, want the commit on feat/x", branch, err)
	}
	gone(t, repo, wt)
	if parent := head(t, repo, "feat/x^"); parent != before {
		t.Fatalf("feat/x^ is %s, want one new commit on %s", parent, before)
	}
	if got := files(t, repo, "feat/x"); got != "notes/draft.md" {
		t.Fatalf("the commit holds %q, want the untracked file alone", got)
	}
	if got := strings.TrimSpace(sh(t, repo, "git", "log", "-1", "--format=%s %an", "feat/x")); got != "lineup: commit the changes of ENG-1 before its worktree goes Ada" {
		t.Fatalf("commit = %q, want lineup's message and the user's name", got)
	}
}

// A clean build worktree goes with no commit.
func TestEvictOfACleanBuildWorktreeCommitsNothing(t *testing.T) {
	bin, repo, _ := setup(t)
	ctx := context.Background()
	sh(t, t.TempDir(), CreateArgv(bin, repo, "feat/clean")...)
	wt, err := Path(ctx, bin, repo, "feat/clean")
	if err != nil || wt == "" {
		t.Fatalf("Path = %q %v", wt, err)
	}
	if branch, err := Evict(ctx, bin, repo, "feat/clean", wt, "ENG-2"); err != nil || branch != "" {
		t.Fatalf("Evict = %q, %v, want no commit", branch, err)
	}
	gone(t, repo, wt)
}

// A review worktree is detached, so its uncommitted change and its commit on
// no remote go on the new branch lineup/<task>. An earlier branch of that name
// stays as it is (PROD-TABS-022, ARCH-TREE-007).
func TestEvictDetachedSavesTheWorkOfAReviewWorktreeOnANewBranch(t *testing.T) {
	_, main, prHead := prRepo(t)
	identity(t, main)
	ctx := context.Background()
	path := ReviewPath(main, 7)
	if err := AddReview(ctx, main, path, 7, "develop", prHead); err != nil {
		t.Fatal(err)
	}
	sh(t, main, "git", "branch", "lineup/PR-7", prHead)
	commit(t, path, "a local fix")
	local := head(t, path, "HEAD")
	put(t, path, "notes.txt", "x\n")

	branch, err := EvictDetached(ctx, main, path, "PR-7")
	if err != nil || branch != "lineup/PR-7-2" {
		t.Fatalf("EvictDetached = %q, %v, want the new branch lineup/PR-7-2", branch, err)
	}
	gone(t, main, path)
	if parent := head(t, main, branch+"^"); parent != local {
		t.Fatalf("%s^ is %s, want the local commit %s", branch, parent, local)
	}
	if got := files(t, main, branch); got != "notes.txt" {
		t.Fatalf("the commit holds %q, want the uncommitted change", got)
	}
	if got := head(t, main, "lineup/PR-7"); got != prHead {
		t.Fatalf("lineup/PR-7 moved to %s, want it at %s", got, prHead)
	}
}

// A QA worktree's uncommitted change goes on lineup/<task>, with each
// character that a branch name cannot hold as "-".
func TestEvictDetachedSavesTheUncommittedChangeOfAQAWorktree(t *testing.T) {
	origin, main, _ := prRepo(t)
	identity(t, main)
	ctx := context.Background()
	at := merge(t, origin, "develop")
	path := QAPath(main, 7)
	if err := AddQA(ctx, main, path, at); err != nil {
		t.Fatal(err)
	}
	put(t, path, "qa notes.md", "x\n")

	branch, err := EvictDetached(ctx, main, path, "QA-GClunies/lineup#7")
	if err != nil || branch != "lineup/QA-GClunies-lineup-7" {
		t.Fatalf("EvictDetached = %q, %v, want lineup/QA-GClunies-lineup-7", branch, err)
	}
	gone(t, main, path)
	if parent := head(t, main, branch+"^"); parent != at {
		t.Fatalf("%s^ is %s, want the merge commit %s", branch, parent, at)
	}
	if got := files(t, main, branch); got != "qa notes.md" {
		t.Fatalf("the commit holds %q, want the uncommitted change", got)
	}
}

// A clean detached worktree whose commit a remote holds goes, and lineup
// makes no branch for it. A worktree that is gone is done.
func TestEvictDetachedOfACleanWorktreeMakesNoBranch(t *testing.T) {
	origin, main, _ := prRepo(t)
	ctx := context.Background()
	at := merge(t, origin, "develop")
	sh(t, main, "git", "fetch", "-q", "origin")
	path := QAPath(main, 7)
	if err := AddQA(ctx, main, path, at); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if branch, err := EvictDetached(ctx, main, path, "QA-7"); err != nil || branch != "" {
			t.Fatalf("EvictDetached = %q, %v, want no branch", branch, err)
		}
	}
	gone(t, main, path)
	if got := strings.TrimSpace(sh(t, main, "git", "branch", "--list", "lineup/*")); got != "" {
		t.Fatalf("branches %q, want none of lineup's", got)
	}
}
