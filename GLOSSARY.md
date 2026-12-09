# lineup

A board and an orchestrator agent that move agent work from a tracker issue to a landed pull request, across all of the user's repos, on top of Rex.

## Language

### Scope

**Repo**:
A git repository that Tasks run in. A Repo maps to zero or one Tracker workspace and to one or more of its teams. A team can map to more than one Repo. Then lineup picks the Repo of each Issue from the Issue, and asks the user when the Issue does not make one Repo clear.
_Avoid_: Project, codebase, area

**Repo key**:
The name of a Repo in the config file: `<owner>/<repo>` from its checkout's GitHub `origin`, or `local/<folder name>` for a checkout with no GitHub origin. A `[repos."<owner>/<repo>"]` table sets one Repo, and a `[repos."<owner>/*"]` table sets each Repo of the owner. Keys ignore case.
_Avoid_: Repo name, slug, match

**Roots**:
The folders that the `roots` key of the config file lists. lineup finds each git checkout in a root and up to two folders below it, and names it by its Repo key.
_Avoid_: Repo glob, search path

**Repo Tracker**:
The one Tracker whose Issues a Repo takes. The `tracker` key of the Repo's `[repos."<owner>/<repo>"]` table names it, or else the `tracker` key of its owner's `[repos."<owner>/*"]` table. A Repo with no Repo Tracker takes no Issues. An ad hoc Task can use each Repo.
_Avoid_: Locked Repo, pinned Repo, trackers list

**Tracker**:
The system that holds planned work. One Tracker is a Linear workspace, for example `acme`, the user's GitHub account, or the Local Tracker.
_Avoid_: Issue source, provider, area

**Local Tracker**:
The Tracker that lineup keeps on the user's machine: one folder of Markdown Issues, outside every Repo. It is the Tracker for a user who has no Linear workspace and no GitHub Tracker.
_Avoid_: Local board, backlog file

**Kind**:
Which sort of Tracker an Issue comes from: Linear, GitHub, or local.
_Avoid_: Provider, type, source

**Issue**:
A unit of planned work in a Tracker.
_Avoid_: Ticket, card

**Project**:
A Tracker's own group of Issues: a Linear Project or a GitHub Project. One Lead shapes and runs it, and its Issues can be in more than one Repo.
_Avoid_: Area, epic, repo, milestone

**Brief**:
The Markdown that defines a Project, in its Tracker: the overview of a Linear Project, or the readme of a GitHub Project. Its headings are Goal, Non-goals, Done when, Decisions, Constraints, A PR I would reject, Checks, and Skill. The Lead answers Workers only from it.
_Avoid_: Spec, PRD, charter

**Done Issue**:
An Issue of a Project whose work is complete: its build Task merged, the user picked Done at the close of its Task, or its Tracker closed it as completed. Its dependents can start.
_Avoid_: Finished, resolved

**Dropped Issue**:
An Issue of a Project that ends without its work: the user picked Drop at the close of its Task, or its Tracker canceled it or closed it as not planned. Its dependents stay blocked.
_Avoid_: Abandoned, won't do

**Shaped**:
An Issue with acceptance criteria and no open dependency, so a Worker can start it.
_Avoid_: Ready, groomed

**Skip**:
A PR that the user holds out of every review queue, at every head, until the user unskips it. A skip writes nothing to GitHub. A skip ends the PR's open review Task with the outcome skipped. `lineup review` still reviews a skipped PR.
_Avoid_: Mute, snooze, ignore, hide

**Task**:
One unit of work on the Board, in exactly one Repo, done by one Worker in one isolated tab and worktree. A Task links to zero or one Issue, and it ends when its PR merges or the user closes it. A Task that ends goes to Done. A build Task then keeps its tab and worktree until the user closes the tab. If the user turns it on, lineup closes a merged build Task's tab when its Worker is idle, and removes the worktree some days later. A review Task and a QA Task close their tabs at each end.
_Avoid_: Job, thread, card, item

**QA Task**:
A Task that checks a merged change after it runs, in a Repo with QA on. A build Task's merge adds it, with the ID `QA-<build ID>`, for example `QA-ENG-12`. Its own Worker waits and checks again until it gives a verdict. A pass ends it and writes `qa_passed` to the Tracker. A fail waits for the user in Needs you. It opens in the `qa` Rex session, or in its Project's session, and never counts toward the `build` threshold.
_Avoid_: Verify Task, post-merge Task, deploy check

**Ad hoc Task**:
A Task with no Issue, made from the user's own words. Its ID has the form `AH-<n>`, or `<PREFIX>-<n>` when its Repo has a Repo prefix. Its tab opens in its Repo's session.
_Avoid_: Text Task, one-off

**Repo prefix**:
The `prefix` key of a Repo's `[repos."<owner>/<repo>"]` table, for example `hod`, in any case. The Repo's Local Issues and ad hoc Tasks take IDs of the form `<PREFIX>-<n>`, numbered on their own, for example `HOD-3`.
_Avoid_: team key

**Up next**:
The Board group of the user's own Issues that have no Task and that the user chose to do next: a Linear Issue assigned to the user in an unstarted state, a local Issue with `status: todo`, or one of the user's own open GitHub Issues without the backlog label.
_Avoid_: Ready, Todo, Queued

**Backlog**:
The Board group of the user's own Issues that have no Task and that wait for the user to choose them: a Linear Issue assigned to the user in a backlog or triage state, a local Issue with `status: backlog`, or one of the user's own open GitHub Issues with the backlog label.
_Avoid_: Ideas, inbox

**Follow-up**:
The Board group of the Done build Tasks whose Issues their Trackers still hold open, for example a Linear Issue in "Waiting for QA". The row's note is the Tracker state. When the Tracker closes the Issue, the row moves to Done.
_Avoid_: Post-merge, awaiting QA

**Team**:
The Board group of the open Linear Issues of the user's teams that have no assignee, in a triage, backlog, or unstarted state. The teams are the keys of every `teams` list. `shift+enter` on a Team row assigns the Issue to the user and starts its Task.
_Avoid_: Pool, unassigned

**Destination**:
Where a new Issue goes: the Local Tracker, or one Linear workspace, team, and optional Project. A capture defaults to the Local Tracker.
_Avoid_: Target, location

**Promote**:
To move a local Issue to Linear once: when the user asks, the Orchestrator creates the Linear Issue and cancels the local one.
_Avoid_: Sync, export, upgrade

**Intake**:
The act of putting a Task on the Board, from an Issue row on the Board, the Orchestrator, or the CLI. Auto-intake is Intake that the Scheduler does by itself from a Tracker status.
_Avoid_: Import, claim, enqueue

### Surfaces

**Board**:
The pane of the `my-lineup` tab beside the Orchestrator. It lists the build Tasks, QA Tasks, and Leads, the user's own Issues that have no Task, and the unassigned Issues of the user's teams. The Task view groups them as Needs you, Follow-up, Working, Waiting, Up next, Backlog, Team, and Done. The Project view groups them by Project. The Repo view groups them by Repo, and then by Project. It lists no review Task. Its header counts the review Tasks that need the user. A Done Task leaves the Board when it is archived. It also leaves 7 days after it ends, unless it still keeps its tab or its worktree.
_Avoid_: Dashboard, kanban, inbox

**Project view**:
The view of the Board that has one group for each Project and a plain status word on each row. `v` switches to it from the Task view, and from it to the Repo view.
_Avoid_: Tree view, project board

**Repo view**:
The view of the Board that shows each Repo, and under it one group for each Project with rows in that Repo. Each ad hoc Task shows under its own Repo, in an Ad hoc group after No Project. `v` switches to it from the Project view, and from it to the Task view.
_Avoid_: Repo board, by-Repo view

**Archived**:
A Done Task that the user hid from the Board. Archiving closes the Task's tab and removes its worktree, if they are still there. Its record and events stay in the store.
_Avoid_: Deleted, removed

**Config panel**:
The screen of `lineup config`: the settings of the config file as a tree of groups with plain names, on a Global tab and a Repo tab. Each setting shows the value that applies and the level that sets it. The selected setting shows its value at each level, from the default up. The panel changes one key at a time.
_Avoid_: Settings page, config editor

**Hub**:
The Rex session `my-lineup` of lineup's own tab, also `my-lineup`. The tab holds the Board and the Orchestrator in the `LINEUP` pane. The `agent_side` and `agent_size` keys of the `[layout]` table set the side and the share of the tab for the `LINEUP` pane. The Orchestrator is the one agent for the Board.
_Avoid_: Home, control tab

### Actors

**Scheduler**:
The deterministic part of lineup that owns the queue, the thresholds, the run of each Project, Worker startup, and Task transitions. It never judges the work.
_Avoid_: Coordinator, daemon, engine

**Orchestrator**:
The long-lived agent that the user talks to in the `LINEUP` pane of the Hub's `my-lineup` tab. It plans Issues in the Trackers, does Intake, starts reviews, reports status when the user asks, passes the user's words to Workers, and applies overrides, for build Tasks and review Tasks alike, always through the Scheduler.
_Avoid_: Coordinator, manager agent

**Lead**:
The Task of the Kind `lead` that holds one Project for its whole life, and the user's command center for it. It grills the user, writes the Brief and the split, answers its Workers from the Brief, and asks the user the rest. When the user asks, it runs and stops the Project, steers its Workers, decides its Tasks, and merges its ready PRs, always through lineup. It writes only to the Tracker, writes no code, and starts no agent.
_Avoid_: Project manager, sub-orchestrator, supervisor

**Worker**:
The agent that does every agent Stage of one Task, inside that Task's own tab and worktree. The Scheduler types each new Stage's prompt into the same Worker when it is idle.
_Avoid_: Thread, sub-agent, runner

**Harness**:
The agent program that a Worker or the Orchestrator runs in, for example Claude Code, pi, or Codex.
_Avoid_: Provider, runner, vendor

### Lifecycle

**Stage**:
The place in the lifecycle where a Task waits, with exactly one owner: an agent, CI, other reviewers, or the user. The Stages are Working, CI running, CI debug, In review, Responding, Ready to land, and Done. Each agent Stage is a new prompt to the Task's one Worker, not a new Worker.
_Avoid_: Status, state, column, phase

**Stage contract**:
The output that an agent Stage must leave for the Scheduler to observe, for example an open PR after Working. It says what to produce, never how.
_Avoid_: Definition of done, exit criteria, skill

**Signal**:
An observed event that moves a Task from one Stage to another, for example `pr-open`, `pushed`, `pr-seen`, `review-commented`, `review-changes-requested`, or `review-additional-authors`. `pr-seen` is a level: each poll sends it with the PR's current facts.
_Avoid_: Trigger, transition, state

**Needs you**:
A flag on a Task, in any Stage, that says the user must act and gives the reason. The reasons are:

- a question, a permission, or an auth request
- an error
- a Worker that stopped before its Stage contract
- a closed tab in a Stage that needs the Worker
- a draft PR that passed CI
- a review bot that did not score a passing PR
- a spent Loop budget
- a PR that closed without a merge
- a Draft reply
- a start of lineup's own past a threshold
- a dropped dependency of a running Project
_Avoid_: Blocked, waiting, attention state

**Choice**:
One thing that the user can do about a Task that needs them, for example Restore the Worker or Close the Task. Each Needs you reason has a fixed list of choices, the default first. `lineup decide` lists them and runs the one that the user picks.
_Avoid_: Option, action

**Ready to land**:
The Stage where a PR that meets its Landing bar waits for the user to merge it. The Task leaves it when the PR stops meeting the bar.
_Avoid_: Mergeable, approved

**Landing bar**:
What a PR must meet for its build Task to be in Ready to land: the required checks pass, the review bot's score meets the minimum, every review thread is done, no Feedback is new, and the required reviews approve. A Repo's `[landing_bar]` table can change each item. A Task keeps the Landing bar that it had at Intake. The config panel names its group Merge requirements.
_Avoid_: Definition of done, merge criteria, readiness

**Standing**:
A PR measured against its Task's Landing bar at the latest poll. Its first gap decides where the Task goes, for example CI debug for a required check that failed.
_Avoid_: PR status, readiness

**Required check**:
A check that the base branch's rules require. If the base branch requires no check, every check is a required check. Every other check is optional: the Board shows an optional check that failed, and lineup does not act on it.
_Avoid_: Blocking check, mandatory check

**Review thread**:
A thread of review comments on a line of a PR. Under the default Landing bar, a thread is done when it is resolved and the user replied in it. A thread that the user opened needs only the resolve.
_Avoid_: Conversation, comment

**Feedback**:
A comment that a person other than the user wrote on a PR outside a Review thread: a comment in the PR conversation, or a review with a body or a request for changes. Feedback is new until a Responding round takes it.
_Avoid_: General comment, review body

**Draft reply**:
A reply to a person's Review thread or Feedback that a Worker wrote and that waits for the user to approve, edit, or turn into a fix. Every reply that does not report a fix starts as one.
_Avoid_: Pending reply, proposed comment, suggestion

**Loop budget**:
The most automatic attempts that a Stage gets before the Task gets the Needs you flag, for example 3 CI debug attempts. A lost Worker spends no budget, because lineup opens no tab by itself. The config panel calls the budget of CI debug the CI loop, and the budget of Responding the Reply loop.
_Avoid_: Retry limit, max attempts

**Review bot**:
A code review bot, for example Greptile, that scores each push to a PR. A Repo's review bot gate keeps a passing PR in CI running until the bot scores its head commit, and a score below the minimum starts a review cycle.
_Avoid_: Reviewer, AI reviewer

**Review cycle**:
A Responding round that the review bot starts: a score below the minimum, or open threads that only bots opened on a score that passes. Review cycles have their own Loop budget, apart from the Responding rounds that people's reviews start.
_Avoid_: Bot round, greploop, review round

**First pass**:
A merged PR whose build Task got no steer and had no CI debug, Responding, or second Working round. `lineup stats` gives the share of the merged PRs that are first passes.
_Avoid_: One-shot, clean merge

### Capacity

**Threshold**:
A count of the work that the user holds at once, past which lineup asks before a start: `projects`, `build`, `review`, or `qa`. A threshold never blocks a start that the user confirms. A start of lineup's own waits at it for the user's yes. A threshold can be `off`, and then lineup still counts the work but never asks before a start or holds a start back.
_Avoid_: WIP cap, slots, limit, concurrency limit

**Stage group word**:
A short word for where a Task is in the development cycle: Build, CI, Review, Land, or QA.
_Avoid_: Lane

### Configuration

**Key catalog**:
The one list of every key of the config file: its path, its group and plain label, the levels where it can sit, its type, its allowed values, its default, a one-line doc, and the restart that a change needs, with a one-line doc for each top group. The config panel and `lineup config keys` show it.
_Avoid_: Schema, key list, settings registry
