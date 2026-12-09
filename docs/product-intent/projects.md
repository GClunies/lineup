# Projects Product Intent

This document states the current intended experience for how the user shapes a Project, how lineup runs its Issues, and how its Lead answers for it.

## PROD-PROJ-001: A Project is a Linear Project or a GitHub Project

lineup works with two kinds of Project: a Linear Project and a GitHub Project. A Project holds Issues of its own Tracker. lineup reads and writes no milestone, no iteration, and no sub-issue. The Local Tracker has no Project. A Project can hold Issues of more than one Repo, and each of its Issues names one Repo.

## PROD-PROJ-002: `lineup shape` starts the Lead of a Project

`lineup shape <project>` adds a Task of the Kind `lead` for the Project and starts it in Shaping. Its ID is `LEAD-<n>`, one more than the highest Lead ID. The Project can be fresh, or it can already hold Issues and started Tasks. One Lead serves one Project to its end, so a second `lineup shape` of the Project adds nothing and focuses the tab of its Lead. The Lead grills the user in its own tab until they share one understanding of the Project. `[stage.shaping]` sets the model, the effort, and the skill of the Lead. The skill is `grilling` by default.

## PROD-PROJ-003: The Brief lives in the Tracker

The Brief of a Project is Markdown in its Tracker: the overview of a Linear Project, or the readme of a GitHub Project. It has these headings, in this order: Goal, Non-goals, Done when, Decisions, Constraints, A PR I would reject, Checks, and Skill. Checks holds one list of commands for each Repo of the Project. The user can edit the Brief in the Tracker at any time.

## PROD-PROJ-004: A GitHub Project needs the project scope

`lineup login github` checks that `gh` holds the `project` scope. If the scope is missing, the command tells the user to run `gh auth refresh -s project`. Without the scope, lineup shapes no GitHub Project.

## PROD-PROJ-005: The Lead splits the Brief into Issues

After the Brief, the Lead splits the work into Issues, each for one Worker in one Repo. Each Issue names its Repo. The Lead shows the split as one table, with the link of each Issue and the waves: the Issues that run at the same time, and the Issues that wait for a merge. It writes the Issues and their links only after the user approves the table.

## PROD-PROJ-006: The Lead Stages and their owners

A Lead moves through four Stages. The agent owns Shaping, where the Lead writes the Brief and the split, and the Board shows it in the Working group. The user owns Split ready, where the user approves the split and runs the Project. lineup owns Running, which shows in the Waiting group. The user owns Project done, and the user's close moves the Lead to Done. Split ready and Project done show in the Needs you group.

## PROD-PROJ-007: `lineup run` is the user's one start for a Project

`lineup run <project>` is the user's start for each Issue of the approved split. lineup then starts each Issue when each of its dependencies is done, with no other ask. Each Task gets the skill of the Skill section of the Brief, else no skill. A dropped dependency does not clear. The Lead then gets the Needs you flag `dependency closed`, which names the Issue. The run takes a new Issue of the Project at the next poll.

## PROD-PROJ-008: The user stops and resumes a run

`lineup run --stop <project>` starts no more Issues of the Project, and each started Task goes on to its end. The stop moves the Lead back to Split ready, where Run the Project or `lineup run <project>` resumes the run. The user's close of the Lead also stops the run. A closed tab of the Lead does not stop the run. The Lead then gets the flag `tab closed`, and each question for it waits until `lineup open` restores it.

## PROD-PROJ-009: Each Worker of a Project gets the Brief

The Working prompt of each Task that a run starts carries the Brief of its Project. The Worker plans the how inside the Brief. Before it opens its PR, it runs the Checks of its Repo and compares the PR with the section A PR I would reject.

## PROD-PROJ-010: The Lead answers a Worker only from the Brief

When a Worker of a running Project runs `lineup ask`, lineup types the question into the Lead when the Lead is idle. The Worker's Task shows `asked Lead` in the Waiting group. The Lead answers with `lineup answer <task> --cite "<heading>" "<text>"`, which reaches the Worker as a recorded steer. lineup refuses an answer whose heading is not in the Brief. The Lead reads the Brief again before each answer.

## PROD-PROJ-011: A question that the Brief does not answer goes to the user

If the Brief does not answer a Worker's question, the Lead runs `lineup ask` on its own Task, and the user answers in the Lead's tab. Each such question also offers Open the Worker's tab. The Lead writes the user's answer into the Brief, and then it answers the Worker. Only a question goes to the Lead. Draft replies, permissions, and auth requests go to the user, as for every Task.

## PROD-PROJ-012: The Lead proposes each plan change

The Lead never changes the plan of a started Project by itself. It shows each change as one table: a new Issue, a changed link, or a dropped Issue, each with its reason. The Lead runs `lineup ask` on its own Task, and it writes the change only after the user's yes. A plan change stops no started Task.

## PROD-PROJ-013: The Lead writes only to the Tracker

The Lead reads the code of each Repo of its Project. It writes only to its Tracker: the Brief, the Issues, and their links. It edits no file and writes no code. It writes nothing to a PR, except a merge that the user asks for. It starts no Task outside a run of its Project, and it starts no other agent. So a Project has two levels of agents: the Lead and its Workers.

## PROD-PROJ-014: A Project is done when each of its Issues is done or dropped

A Project is done when each of its Issues is done or dropped, and each of its QA Tasks has passed. A dependent of a dropped Issue is not done, so it keeps the Project open. The Lead then moves to Project done and shows a summary of the Project in its tab. The user's close of the Lead ends it, and lineup marks the Project completed in the Tracker.

## PROD-PROJ-015: Each Project has its own Rex session

Each Project has its own Rex session, named by the Project, for example `◆ Billing`. Each build Task whose Issue is in the Project opens in this session, also while the Project has no Lead. The Lead opens in the same session, and its tab goes first. Then come the tabs of the Project's Tasks from every Repo, in the order of the split. Each Worker runs in its own worktree of its own Repo. A QA Task of the Project opens right after the tab of its build Task.

## PROD-PROJ-016: The tab labels of a Project form a tree

The tab labels of a Project's session show a tree. The Lead's label starts with `◆`. Each Task's label starts with `├`, and the last one starts with `└`. A QA Task's label starts with `│ └`, or with two spaces and `└` under the last build Task. When a tab opens or closes, lineup renames the tabs beside it, so the tree stays correct. The prefix counts toward the length of the label.

## PROD-PROJ-017: The Repos of a Project come from its Tracker

The Repos of a Linear Project are the Repos whose `teams` holds a team of the Project. The Repos of a GitHub Project are the Repos of the repositories that link to the Project or hold one of its Issues. `lineup shape <project> --repo <repo>` adds one more Repo. The Lead runs in the main checkout of the Repo that `--repo` names, else of the first Repo by key, and it reads each other Repo. If the Project has no Repo, `lineup shape` adds nothing and names `--repo`.

## PROD-PROJ-018: Shaping ends when the Brief and the split are in the Tracker

When the Lead stops in Shaping, lineup reads its Project. If the Brief holds each of its headings, in order, and the Project holds one or more Issues, the Lead moves to Split ready. Else the Lead gets the flag `stopped`, and the user's reply in its tab clears it.

## PROD-PROJ-019: A Project ref names its Tracker

`lineup shape` and `lineup run` take a Project by its name, its ID, or its URL. A GitHub Project URL, for example `https://github.com/users/<login>/projects/<n>`, names a GitHub Project, and a Linear Project URL names a Linear Project. A name names the Linear Project or the GitHub Project of the user's own account with that name, with case ignored. A GitHub Project of an organization takes its URL. If more than one Project has the name, the command changes nothing and lists their URLs.

## PROD-PROJ-020: The Lead shapes a started Project from what it holds

When a Project already holds Issues, links, or started Tasks, the Lead reads them before its first question. It drafts the Brief and the split from what the Project holds. Then it grills the user only on the gaps, for example a missing link or a missing heading of the Brief.

## PROD-PROJ-021: The Lead keeps the text of an earlier overview

If the overview or the readme of a Project holds text before the Brief, the Lead puts that text under the headings of the Brief. It shows the full Brief to the user, and it writes the Brief only after the user's yes. No text of the earlier overview goes away without the user's yes.

## PROD-PROJ-022: Started Tasks join their Lead at the end of Shaping

When the Shaping of a Project ends, each started Task of the Project joins its Lead. The Worker of the Task gets the Brief as a recorded steer. From then on, its questions go to the Lead.

## PROD-PROJ-023: `lineup shape --new` creates a Project

`lineup shape --new "<name>" --repo <repo>` creates an empty Project with that working name, prints its Tracker, its name, and its URL, and then starts its Lead. Without `--repo`, it creates nothing and names `--repo`. If a Linear Project or a GitHub Project already has the name, the command starts the Lead of that Project and creates no second Project. A new GitHub Project belongs to the user's own account, and it links to the repository of the Repo. The Lead can rename the Project in Shaping, and lineup then renames the Rex session of the Project.

## PROD-PROJ-024: A new Project takes its Tracker from the user or the Repo

`--tracker linear` or `--tracker github` picks the Tracker of a new Project. Without it, the new Project goes to the Tracker of its Repo when that Tracker is Linear or GitHub. Else it goes to the one of the two that is on. If both are on, `lineup shape --new` creates nothing and names `--tracker`. If neither is on, it creates nothing and says that a Project needs Linear or GitHub.

## PROD-PROJ-025: The Lead runs its Project at the user's ask

In its tab, the Lead acts on its Project when the user asks, always through lineup. It reports the status of the Project. It runs, stops, and resumes the run with `lineup run` and `lineup run --stop`. It steers a Worker of the Project with `lineup steer`, decides a Task of the Project with `lineup decide`, and merges a ready PR with `lineup merge`. It does none of this without the user's ask. The Orchestrator keeps each of these commands too.

## PROD-PROJ-026: The Lead shows the waves before each run

The order of a run comes only from the links of the Issues in the Tracker. Before the Lead runs `lineup run`, it reads the links again and shows one table of the Issues, their links, and their waves. An Issue with no open dependency shows in the first wave. The Lead runs `lineup run` only after the user's yes, also when the user asks to start work in a started Project.

## PROD-PROJ-027: An Issue of a Project is done when someone marks it done

An Issue of a Project is done when its build Task merges, or when the user picks Done at the close of its Task. An Issue with no Task of lineup is done when its Tracker closes it as completed, in Linear or in GitHub. A Linear Issue that is canceled, or a GitHub Issue closed as not planned, is dropped. A dropped Issue is not done.

## PROD-PROJ-028: The close of a Project Task asks Done or Drop

Each close of a Task of a running Project asks the user: Done or Drop. Done marks the Issue done, so its dependents can start, and the Issue counts toward the end of the Project. Drop marks the Issue dropped, and its dependents stay blocked. A Task of a running Project that opens no PR asks the same question when its Worker stops with its result.

## PROD-PROJ-029: The Lead knows the state of its Project before each turn

Before each turn, the Lead gets each Task of its Project, with its Stage and its flag, and each PR of the Project that is ready to land. So the Lead answers about the Project from its current state. lineup types into the Lead only the questions of its Workers, and it reports no alert to the Lead.

## PROD-PROJ-030: lineup moves the tab of a Project's Task into the Project's session

At its start, lineup moves the tab of each build Task whose Issue is in a Project into the session of the Project, when the tab is in another session. The Worker keeps running in the tab, and the tab takes its place in the tree.

## PROD-PROJ-031: lineup removes the session of a Project after its last tab closes

lineup removes the session of a Project after the last Task tab in it closes, also when the Project has no Lead. A session that holds a tab that the user or another Scheduler opened stays.

## PROD-PROJ-032: A new Linear Project takes a team of its Repo

A new Linear Project belongs to one team of the `teams` of its Repo. `--team` picks that team, with case ignored. If `--team` names another team, `lineup shape --new` creates nothing and lists the teams of the Repo. Without `--team`, the Repo's one team is the team. If the Repo has more than one team, the command creates nothing and names `--team`. If the Repo has no team, it creates nothing and names `teams`.
