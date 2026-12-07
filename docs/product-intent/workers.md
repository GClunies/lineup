# Workers Product Intent

This document states the current intended experience for how the Worker of a Task runs, speaks in the user's name, and comes back.

## PROD-WORKER-001: One Worker serves a Task for its whole life

Each Task has one Worker, an interactive `claude` in one tab, from its first Stage to Done. When the next agent Stage starts, for example CI debug, Responding, or a rerun, lineup types that Stage's prompt into the same Worker, in the same tab and worktree. No tab closes and no new Worker starts at a Stage handoff. So the Worker keeps the context of the earlier Stages, and the user keeps the tab and its output.

## PROD-WORKER-002: A Worker keeps the model of its first Stage

A Worker keeps the model and the effort of the Stage that it starts in: Working for a build Task, Reviewing for a review Task, Verifying for a QA Task, and Shaping for a Lead. The config file sets them in `[stage.working]`, `[stage.reviewing]`, `[stage.verifying]`, or `[stage.shaping]`, else in `[stage.default]`. lineup rejects `model` and `effort` under every other `[stage.<key>]` table, with an error that names the key. `skill` and `command` apply to each Stage, because each typed prompt carries them. `lineup set <task> model=<model>` picks the model of the Task's next Worker, for example the Worker that a restore opens.

## PROD-WORKER-003: A Worker posts to a person only to report a fix

A Worker posts a reply to a person only when the reply reports a fix: the requested change, in a commit that the Worker pushed. It replies in the person's review thread, or in the PR conversation for Feedback. Feedback that asks for nothing, for example thanks, needs no reply. Every other reply to a person is a Draft reply, for example a deferral, a rebuttal, a disagreement, an answer to a question, or a reply that the Worker cannot sort. The rule holds for an approval, a comment, and a request for changes alike.

## PROD-WORKER-004: The user decides each Draft reply in the tab of the Worker

A Worker with Draft replies pushes and posts nothing, and the Task shows `drafts` in Needs you with their count. In its tab, the Worker shows each draft with the reviewer, the comment and its place, the review state, and the reply. Drafts for a request for changes come first. The user posts each draft as written, posts it with an edit, or asks for the fix instead. The flag stays, with the count that is left, until the user decides each draft. Then the Worker pushes, posts each reply, and resolves each thread that it answered.

## PROD-WORKER-005: A reply to a review bot needs no approval

A Worker answers a review thread that a review bot opened with no Draft reply. It posts its reply and resolves the thread by itself, because a reply to a bot speaks to no colleague. A Responding round that the review bot starts, a review cycle, holds no Draft reply and does not wait for the user.

## PROD-WORKER-006: A deferral becomes a draft ticket

When a Worker wants to defer a person's comment to a follow-up, it drafts the follow-up ticket in the Task's Tracker with no Project, beside the Draft reply that names the deferral. The user picks the Project when the user approves the draft.

## PROD-WORKER-007: A change outside the scope of the Task goes to the user first

In CI debug and Responding, a Worker checks each change against the intent of the PR and the scope of the Task. The check covers each change that a CI fix needs, and each suggestion of a person or a bot. If a change goes against that intent or scope, or the Worker is not sure, it pushes and posts nothing yet. It runs `lineup ask <task> "<question>"` to name the change, who asked for it, and why. A running Project's Lead gets it first. Else the Task shows `question` in Needs you until the user answers in the Worker's tab.

## PROD-WORKER-008: The user can steer a running Worker

The user can talk to a Worker at any time. The user types in the Worker's tab, or runs `lineup steer <task> "<text>"`, which types the text into the Worker and records it. The Orchestrator passes the user's words to a Worker with `lineup steer`, unchanged. A steer needs a live Worker. lineup types a Stage prompt only when the Worker is idle or done, so a prompt never interrupts a message that the user typed. The prompt waits for the Worker's next idle.

## PROD-WORKER-009: A restore brings back the same Worker

`lineup open <task>` and `enter` on its row bring back the Task's own Worker. A live tab comes to the front. Otherwise lineup opens a new tab that resumes the Worker's conversation in its folder, with a new side pane, and the `tab closed` flag clears. A Stage prompt that waited reaches the restored Worker at its first idle, and the restore types nothing else. A tab where the Worker exited closes, and the new tab takes its place. A Done build Task with a kept worktree restores in that worktree. A Done review or QA Task with no tab refuses with `<task> is Done and its worktree is gone`.

## PROD-WORKER-010: A Task with no conversation gets a fresh Worker that knows its steers

If a Task has no conversation, or Claude deleted it, `lineup open` starts a fresh Worker with the prompt of the current Stage. The prompt says that this is a restart and quotes each steer that the user sent to the Task, in order. A review Task in Review ready reviews the PR again. `lineup open` refuses a Task in a Stage that waits for others, for example CI running, when no conversation is left. A Done Task never gets a fresh Worker: `lineup open` refuses with `<task> is Done and Claude no longer holds its conversation`.

## PROD-WORKER-011: The Worker of a Done Task comes back read-only after its worktree is gone

After lineup removes the worktree of a Done build Task, `lineup open` and `enter` resume the Task's Worker in the main checkout of the Repo. The Worker has no tool that writes files, so it cannot change the main checkout or run `lineup ask`. It is told that lineup removed the worktree and that it answers the user's questions. Its tab has no side pane. The user can come back this way for as long as Claude keeps the conversation.

## PROD-WORKER-012: Each Worker tab shows the change beside the Worker

Each Worker tab holds a side pane to the right of the Worker, in the Task's own worktree. The pane takes half of the tab, and the Worker keeps the focus. A build Task's pane shows the worktree's changes since the branch left the default branch, and updates live. After a rebase or a merge of the default branch, the pane shows the changes since the new base within one poll. A review or QA Task's pane shows the PR's GitHub page in RexWeb, else the PR's diff in `hunk`. A close of the pane alone changes nothing.

## PROD-WORKER-013: lineup shows what each Worker spent

lineup shows what the Worker of each Task spent: input, output, cache write, and cache read tokens, with its subagents, and agent time. Agent time counts only the turns in which the Worker worked, so a wait for the user, CI, or a reviewer adds nothing. `lineup show` prints a `tokens` line and an `agent time` line, with large counts in three digits and `k` or `M`. `lineup ls --json` and `lineup show --json` give each Task a `usage` object. lineup shows usage that it cannot read as unknown, never as zero.

## PROD-WORKER-014: The name of each Worker names its Task

lineup names each Worker after its tab label, which starts with the Task ID, or with `<repo>#<n>` for a GitHub Issue. So Claude's prompt box, its resume picker, and the terminal title show which Task each Worker works on.

## PROD-WORKER-015: A Worker tab never holds a second side pane

lineup opens a Worker's side pane at each start and restore of the Worker. At its own start, lineup finds the side panes in each live Worker's tab, keeps one, and closes the others. A plain split where the user started `hunk` counts as a side pane too, and so does each rexweb pane, whatever page it shows. lineup replaces the kept pane when it shows another worktree or base, and opens one when none is left. When the Task's worktree is gone, its pane closes. A failed split leaves the Worker without a pane.

## PROD-WORKER-016: `lineup show` lists the files that a build Task changed

`lineup show <task>` lists the files that the worktree of a build Task changed since it left the default branch. The list holds committed changes, uncommitted changes, and new files that git does not ignore. `lineup show --json` gives the list in `files`. A review Task, a QA Task, and a Task with no worktree list no files.

## PROD-WORKER-017: The status line of each Worker names its Task

The Claude Code status line of each Worker shows the Task ID, the current Stage, and the Project, for example `ENG-590 · Working · Billing`. The status line of a Task outside a Project shows no Project. `lineup statusline` prints the line. Outside a Worker, `lineup statusline` prints nothing.

## PROD-WORKER-018: `lineup stats` sums what the Workers spent and produced

`lineup stats` prints a row for each day of the last 7 days, then a total. Each row counts the Tasks started, the Tasks Done, and the PRs that build Tasks merged. It also sums the input, output, cache write, and cache read tokens, and the agent time, that the Workers spent on that day. `--by week` gives a row for each week from Monday, and `--by month` a row for each month. `--json` prints the same data.

## PROD-WORKER-019: `lineup stats` counts the Tasks of a window, a Repo, or a Kind

`--since` starts the window at 00:00 of a day. `--since 30d` covers today and the 29 days before it, and `--since 2w` covers 14 days. `--since 36h` starts on the day 36 hours ago, and `--since 2026-11-01` starts on that date. `--repo <owner>/<repo>` and `--kind build`, `review`, or `qa` count only the Tasks of that Repo or that Kind. Done and archived Tasks count too.

## PROD-WORKER-020: `lineup stats` names the Tasks whose usage it cannot read

A Task whose usage is unknown counts in the Task columns of `lineup stats` and adds no tokens and no agent time. `lineup stats` names how many such Tasks it skipped, and `--json` gives the count as `usage_unknown`.

## PROD-WORKER-021: `lineup stats` gives the share of merged PRs that landed in one pass

Each row of `lineup stats` and its total give the first-pass rate as a whole percent. The rate is the share of the PRs merged in that period whose build Task got no steer and had no CI debug, Responding, or second Working round. A row with no merged PR shows `-`. `--json` gives the count as `prs_first_pass` and the rate as `first_pass_rate`, from 0 to 1, or null with no merged PR.

## PROD-WORKER-022: `lineup log` recaps the work of each day

`lineup log` prints a block for each day of its window. Each block lists the build Tasks and the Leads that reached Done, the reviews that the user submitted, and each QA verdict. Each item names its Task ID and its outcome or verdict, and links its PR, else its Issue or its Project. Then the block counts the PRs merged and sums the tokens and the agent time, as `lineup stats` does. Done and archived Tasks count too.

## PROD-WORKER-023: `lineup log` ends with the Tasks that need the user now

After the last block, `lineup log` lists each Task that is in Needs you now, of every Kind. Each item names its Task ID, its flag and the flag's detail or else its Stage, its title, and its link. With no such Task, `lineup log` prints `Needs you: nothing.`

## PROD-WORKER-024: `lineup log` takes the window and the periods of `lineup stats`

With no flag, the window of `lineup log` is yesterday and today. `--since` and `--by` work as they do for `lineup stats`: `--by week` gives a block for each week from Monday, and `--by month` a block for each month. `--json` prints the same data. `lineup log` names how many Tasks it skipped because their usage is unknown, and `--json` gives the count as `usage_unknown`.
