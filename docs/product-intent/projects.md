# Projects Product Intent

This document states the current intended experience for how the user shapes a Project, how lineup runs its Issues, and how its Lead answers for it.

## PROD-PROJ-001: A Project is a Linear Project or a GitHub Project

lineup works with two kinds of Project: a Linear Project and a GitHub Project. A Project holds Issues of its own Tracker. lineup reads and writes no milestone, no iteration, and no sub-issue. The Local Tracker has no Project. A Project can hold Issues of more than one Repo, and each of its Issues names one Repo.

## PROD-PROJ-002: `lineup shape` starts the Lead of a Project

`lineup shape <project>` adds a Task of the Kind `lead` for the Project and starts it in Shaping. Its ID is `LEAD-<n>`, one more than the highest Lead ID. One Lead serves one Project, from its shaping to its end, so a second `lineup shape` of the Project adds nothing and names its Lead. The Lead grills the user in its own tab until they share one understanding of the Project. `[stage.shaping]` sets the model, the effort, and the skill of the Lead. The skill is `grilling` by default.

## PROD-PROJ-003: The Brief lives in the Tracker

The Brief of a Project is Markdown in its Tracker: the overview of a Linear Project, or the readme of a GitHub Project. It has these headings, in this order: Goal, Non-goals, Done when, Decisions, Constraints, A PR I would reject, Checks, and Skill. Checks holds one list of commands for each Repo of the Project. The user can edit the Brief in the Tracker at any time.

## PROD-PROJ-004: A GitHub Project needs the project scope

`lineup login github` checks that `gh` holds the `project` scope. If the scope is missing, the command tells the user to run `gh auth refresh -s project`. Without the scope, lineup shapes no GitHub Project.

## PROD-PROJ-005: The Lead splits the Brief into Issues

After the Brief, the Lead splits the work into Issues, each for one Worker in one Repo. Each Issue names its Repo. The Lead shows the split as one table, with the link of each Issue and the waves: the Issues that run at the same time, and the Issues that wait for a merge. It writes the Issues and their links only after the user approves the table.

## PROD-PROJ-006: The Lead Stages and their owners

A Lead moves through four Stages. The agent owns Shaping, where the Lead writes the Brief and the split, and the Board shows it in the Working group. The user owns Split ready, where the user approves the split and runs the Project. lineup owns Running, which shows in the Waiting group. The user owns Project done, and the user's close moves the Lead to Done. Split ready and Project done show in the Needs you group.

## PROD-PROJ-007: `lineup run` is the user's one start for a Project

`lineup run <project>` is the user's start for each Issue of the approved split. lineup then starts each Issue when its last dependency merges, with no other ask. Each Task gets the skill of the Skill section of the Brief, else no skill. A dependency that ends closed with no merge does not clear. The Lead then gets the Needs you flag `dependency closed`, which names the Issue. The run takes a new Issue of the Project at the next poll.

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

The Lead reads the code of each Repo of its Project. It writes only to its Tracker: the Brief, the Issues, and their links. It edits no file, writes no code, and writes nothing to a PR. It starts no Task and no other agent, so a Project has two levels of agents: the Lead and its Workers.

## PROD-PROJ-014: A Project is done when its work merged and passed QA

A Project is done when each of its Issues has a merged build Task and each of its QA Tasks has passed. The Lead then moves to Project done and shows a summary of the Project in its tab. The user's close of the Lead ends it, and lineup marks the Project completed in the Tracker.

## PROD-PROJ-015: Each Project has its own Rex session

Each Project has its own Rex session, named by the Project, for example `◆ Billing`. The session holds the Lead's tab first, and then the tabs of the Project's Tasks from every Repo, in the order of the split. Each Worker runs in its own worktree of its own Repo. A QA Task of the Project opens in this session, right after the tab of its build Task.

## PROD-PROJ-016: The tab labels of a Project form a tree

The tab labels of a Project's session show a tree. The Lead's label starts with `◆`. Each Task's label starts with `├`, and the last one starts with `└`. A QA Task's label starts with `│ └`, or with two spaces and `└` under the last build Task. When a tab opens or closes, lineup renames the tabs beside it, so the tree stays correct. The prefix counts toward the length of the label.

## PROD-PROJ-017: The Repos of a Project come from its Tracker

The Repos of a Linear Project are the Repos whose `teams` holds a team of the Project. The Repos of a GitHub Project are the Repos of the repositories that link to the Project or hold one of its Issues. `lineup shape <project> --repo <repo>` adds one more Repo. The Lead runs in the main checkout of the Repo that `--repo` names, else of the first Repo by key, and it reads each other Repo. If the Project has no Repo, `lineup shape` adds nothing and names `--repo`.

## PROD-PROJ-018: Shaping ends when the Brief and the split are in the Tracker

When the Lead stops in Shaping, lineup reads its Project. If the Brief holds each of its headings, in order, and the Project holds one or more Issues, the Lead moves to Split ready. Else the Lead gets the flag `stopped`, and the user's reply in its tab clears it.

## PROD-PROJ-019: A Project ref names its Tracker

`lineup shape` and `lineup run` take a Project by its name, its ID, or its URL. A GitHub Project URL, for example `https://github.com/users/<login>/projects/<n>`, names a GitHub Project, and a Linear Project URL names a Linear Project. A name names the Linear Project or the GitHub Project of the user's own account with that name, with case ignored. A GitHub Project of an organization takes its URL. If more than one Project has the name, the command changes nothing and lists their URLs.
