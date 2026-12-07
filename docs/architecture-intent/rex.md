# Rex Architecture Intent

This file states how lineup uses Rex sessions, tabs, and status records.

## ARCH-REX-001: Every block call names its session

Each Rex call from lineup that names a block or a window passes `-s <session>`. This holds for the Scheduler, the Hub setup, and recovery. A call that knows only a block passes that block's ID as `-s`, and Rex scopes the call to the block's session.

Because: without `-s`, Rex resolves a block only inside the caller's own session and returns `block target ... not found`.

## ARCH-REX-002: The tab of a Task appears once

The Scheduler opens a build Task's setup tab with `rex window new --focus=false --keep-open`, and worktrunk runs in it. After setup, the first Worker opens beside the setup block with `rex split`. The Record takes the Worker's block before the Scheduler closes the setup block, so that close never reads as the user's. If the user closed the setup tab, the Worker opens in a new tab. Every Task tab opens with `--focus=false`, so the user stays on the tab where they work.

## ARCH-REX-003: Each tab names its command

Each Task tab and each split runs a named command after `--`, never a plain shell. The command sets its environment with an `env` prefix, because Rex starts it through a login shell that runs no `direnv`. Rex keeps a tab open when its program exits within about 1 s. The Scheduler never closes that tab by itself, and treats it as a tab with no live Worker.

Because: a tab without a command reports exit code 0 when its shell exits, whatever the real code is.

## ARCH-REX-004: The Board reports Needs you as one record on its pane

The Board reports the build Tasks, QA Tasks, and Leads in Needs you as one OSC 7501 program status record on its own pane. The record has `state=blocked` and `kind=question`, and its message names the count. The Board sends it at start, and each time the set of those Tasks, or the Stage or flag of one, changes. At a count of 0 it sends a clear with no id. The Board is the only program in its pane. It sends no clear at quit, because Rex drops a `blocked` record when its process exits.

Because: Rex keeps a record on the tab until the Board replaces or clears it, while a toast shows once.
Not: a record for each Task, whose ID breaks the OSC 7501 id grammar; a record from the Scheduler, which has no terminal under launchd; the toast kept beside the record, which notifies twice.

## ARCH-REX-005: The Board sends the toasts

The Board sends each toast as an OSC 777 notification from its own pane, so a click on the toast opens that pane. It computes the alerts from the views that it paints. The first view counts as known, so it makes no toast. A Task alerts again only after it leaves the alerting state and enters another state that needs the user. A build Task in Needs you for a flag gets no toast, because the status record reports it.

Because: the Scheduler runs under launchd with no terminal, so it has no pane to notify from.

## ARCH-REX-007: lineup writes no Rex config file

lineup writes no file in Rex's config folder, defines no action in Rex's command palette, and owns no key binding.

Because: Rex owns panes, tabs, windows, and the palette, and the Board owns the Board's jobs.
Not: a Lua file of palette actions beside Rex's init file; lineup edits the user's Rex init file.

## ARCH-REX-008: lineup opens no Rex prompt

No part of lineup opens a Rex prompt. The Board asks the user in its own pane, and the Orchestrator asks in its chat.

Because: a pushed prompt opens over the tab where the user works, and Rex answers `busy` while another prompt is open.
Not: the Scheduler pushes a prompt.

## ARCH-REX-009: Recovery reads the process of each tab

At start, recovery compares the store with `rex ls` and `rex session inspect`, then reads each tab's process with `rex block call process`. A tab that holds only an idle login shell counts as gone, and recovery closes it. A tab where the user started a program counts as live. A setup tab that Rex kept gives worktrunk's exit code, so the Task goes on as if the Scheduler saw the exit. Recovery reads no process for a Done Task, except a merged Task whose tab waits for an idle Worker.

Because: Rex brings back each tab after its restart with the same IDs, as a login shell with no program.

## ARCH-REX-010: The side pane never changes the Task

The side pane is a block labeled `side` to the right of the Worker, in the Task's worktree. The pane of a review Task or a QA Task sets `REX_SESSION` to the session of the Task's tab with an `env` prefix, because Rex sets only `REX_BLOCK` in a pane and `rexweb-pane` needs both. The Record keeps the pane's block ID, folder, and command apart, and the Worker's block stays the block of the Task, so no event of the pane changes the Task. When the Worker's block closes and the pane holds the tab open, lineup closes the tab.

## ARCH-REX-011: A Hub reopen that would end its caller runs in a detached copy

When lineup must close the Hub tab whose pane runs it, it starts a copy of itself in a new process session and returns. The copy gets no `REX_BLOCK`, appends its output to a log in the state directory, and runs the whole Hub setup again. Each step of that setup is idempotent, so the second run reaches the same Hub.

Because: closing a Rex window ends every process of its panes, and a process in its own session outlives that close.
Not: refusing to reopen the caller's tab; a Board that re-execs itself when its binary changes.

## ARCH-REX-012: One step on the Task's lane converges its side pane

One step on the Task's lane converges the tab on one side pane. It runs after a Worker opens, at start for each live Worker, and at each poll where the Record names a pane. A side pane is the Record's pane, or a block but the Worker's that is labeled `side` or runs `hunk` or `rexweb-pane`. The step keeps the Record's pane while it matches the Task's worktree and merge-base, and closes the others. A new pane splits the old pane, which then closes, so it keeps its place and size. A failed split logs a warning.

Because: a typed `hunk` has the label `shell`, and a rexweb pane has the page's title and runs `bash` with the `rexweb-pane` script as its first argument. One check alone misses a pane.
Not: the merge-base computed once in the pane's shell, which freezes the base.

## ARCH-REX-013: One step on the Lead's lane converges the tabs of its Project

One step on the Lead's lane converges the tabs of the Project's session on the tree of its Records. The loop queues the step each time that tree changes. The step reads the session's tabs from Rex, moves each tab of the tree that is out of place, and renames each tab whose label differs. The Lead's tab goes first, and each other tab right after the tab before it in the tree. A tab that lineup does not own stays where Rex leaves it. A failed Rex call logs a warning, and the next poll queues the step again.

## ARCH-REX-014: The Board owns one preview layer in its own tab

The Board opens the preview with `session.new_layer` in its own window, and closes it with `session.close_layer`. The layer holds one block that runs `lineup preview`. That command reads the Task ID from a file in the state directory, and paints the Worker's screen from the Scheduler's `capture` op. A move to another Task rewrites the file, so the layer and its block stay. The command exits when the Board's process is gone, and Rex then drops the empty layer.

Because: a Worker's screen is wide, the Board's pane is narrow, and Rex owns windows.
Not: the Board draws the screen in a split of its own pane; `session.float_block` of the Worker's block, which takes it out of the Task's tab; a new block for each move.
