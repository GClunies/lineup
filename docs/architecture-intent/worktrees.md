# Worktrees Architecture Intent

This file states how lineup creates and removes worktrees.

## ARCH-TREE-001: worktrunk creates and removes build worktrees

The Scheduler creates a build Task's worktree in the setup tab. For a new branch, it fetches origin's default branch into the main checkout, then runs `wt switch --create <branch> --base origin/<default>`. A failed fetch fails the setup. An existing branch gets `wt switch <branch>`. The exit code of the setup is the setup result. It removes the worktree with `wt remove`. worktrunk's `copy` steps and `pre-start` hooks, in the user's worktrunk config and in the Repo's, set up each worktree. lineup holds no setup config of its own, and runs the `wt` binary by its absolute path.

Because: the local default branch can lag origin, and the user already sets up worktrees with worktrunk.
Not: a worktree setup config of lineup's own, or a worktrunk hook that updates the local default branch.

## ARCH-TREE-002: A review worktree is a detached git worktree that lineup makes

lineup makes a review Task's worktree with plain git, beside the Repo's main checkout. Under a lock for the Repo, it fetches the PR's head and its base branch into the main checkout. Then it runs `git worktree add --detach` at the head when the worktree is missing. A fetch that finds `cannot lock ref` tries again after 0.5 s, 1 s, and 2 s. lineup removes the worktree with `git worktree remove`, never with `wt`. A failed step gives the flag `setup failed`.

Because: worktrunk hooks run in the new worktree, so they would run the code of the PR.

## ARCH-TREE-003: lineup removes only a clean worktree before the keep period ends

Before lineup removes a worktree, it runs `git status --porcelain` in it. If the output is not empty, lineup keeps the worktree, puts its path in the Task's note, and tries again at each poll. Before it removes a review worktree, lineup fetches the PR's head, and it also keeps a worktree that holds a commit on no remote. The rule holds for every removal before the keep period ends, also after the user closes a tab.

Because: `wt remove` without `-f` fails on such a worktree with a message for people, so lineup asks git.

## ARCH-TREE-004: A kept worktree lasts at most as long as Claude keeps the conversation

`keep_worktree_days` goes from 0 to 30, and its default of 7 equals the Board's age-off for a Done Task. The days count from the tab's close, from the merge when the Task had no tab, or from the first removal that found uncommitted changes. The Scheduler checks each kept worktree at each poll and once at its start, so a keep that ended while it was stopped ends at the next start. A Task whose tab is gone at the start keeps the full days.

Because: Claude deletes a conversation after `cleanupPeriodDays`, 30 days by default, so a longer keep leaves a worktree with no conversation to resume.

## ARCH-TREE-005: The folder of a Worker never holds the code of the PR

A review Worker runs in the Repo's main checkout, which the adapter trusts. It reads the PR's code in the review worktree through `--add-dir <review worktree>`, with no permission prompt. A restored review Worker gets the same folder and the same flag. No Worker runs with a review worktree as its folder.

Because: Claude runs the `.claude` settings and hooks of the folder that it starts in.

## ARCH-TREE-006: lineup removes a build worktree by the path that setup recorded

When setup ends, lineup records the path of the build Task's worktree. Each removal finds the worktree at that path in `wt list`, whatever branch it holds now, and runs `wt remove` with the path. lineup looks the worktree up by the Task's branch only when no worktree is at the recorded path.

Because: a Worker or the user can switch the worktree to another branch, and a lookup by branch then misses the worktree and leaves it on disk.

## ARCH-TREE-007: A save is a commit on a temporary index under a ref of lineup's own

At the end of a keep period, lineup reads HEAD into a temporary index, adds every file that git does not ignore, and writes a commit on HEAD with `git commit-tree`. A new ref under `refs/lineup/saved/` points at the commit, and a name that exists gets a number. lineup saves only when the worktree has uncommitted changes or a commit that no branch and no remote holds. Then it removes the worktree with `wt remove --force` or `git worktree remove --force`.

Because: the save must not change the worktree or any state that other worktrees share.
Not: `git stash`, because every worktree of the Repo shares one stash stack, and its reflog expires.

## ARCH-TREE-008: The Scheduler decides which worktree no Task owns

lineup's worktree folders are the parent folders of each Task's recorded worktree and of each linked worktree of a Repo of a Task. A folder entry counts only when it is a linked worktree, so a main checkout never counts. A Task owns a worktree when it records the path, or when it is a build Task before Done with the worktree's branch in the same Repo. The Scheduler answers `lineup worktrees` and runs its removals under the lock of each Repo.

## ARCH-TREE-009: The Scheduler measures the worktrees in the background

The Scheduler measures the size on disk of each Task's worktree in one background loop, at its start and then every 10 minutes, one worktree at a time. A size is the allocated blocks of each file, and a hard-linked file counts once. The Scheduler keeps the sizes in memory, and no poll and no request waits for a measure.

Because: a walk of 14 GB of worktrees takes about 20 s.
