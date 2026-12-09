# Orchestrator Product Intent

This document states the current intended experience for the one agent that the user talks to in the Hub.

## PROD-ORCH-001: One agent takes every request in the Hub

The Orchestrator is the one agent that the user talks to. It runs in the `LINEUP` pane of the `my-lineup` tab, beside the Board. It plans Issues, takes build Tasks and review Tasks, and answers about both Kinds. The Hub starts it with no first message.

## PROD-ORCH-002: The Orchestrator maps each request to a lineup command

The Orchestrator changes Tasks only through the `lineup` CLI. It maps "start ENG-123" to `lineup add`, an ad hoc job to `lineup add --repo`, and "what needs me?" to `lineup decide`. A steer goes to `lineup steer`, a threshold or a rerun to `lineup threshold` or `lineup rerun`, a restore to `lineup open`, and a restart to `lineup restart`. "review <url>" and `/pr-review <url>` go to `lineup review`. `/pr-explain` for a PR with an open review Task goes to that Task's Worker.
## PROD-ORCH-003: The Orchestrator asks nothing about a Task on its own

The Orchestrator asks the user nothing about a Task on its own, and it reports no alert. It never asks about a review Task and never passes on the questions of a review Worker. When the user asks about a Task that needs them, it runs `lineup decide`, and then only the choice that the user picks. The user decides each Task in Needs you on the Board or with `lineup decide`.

## PROD-ORCH-004: The Orchestrator knows each PR that is ready to land

Before each turn, the Orchestrator gets the output of `lineup ready`: one line for each build Task in Ready to land with no flag. An example line is `Ready to land: ENG-571, PR #4636 <url>, Rate limit login`. No line means that no PR is ready. So the Orchestrator learns of a ready PR at the user's next message. It uses the lines to answer "what is ready?" and to find the Task for "merge it". If more than one PR is ready, it asks the user which one to merge.

## PROD-ORCH-005: A start past a threshold goes to the user

Before each turn, the Orchestrator gets the count and the threshold of each kind of work. When the user asks it to start work past a threshold, it first asks the user with `AskUserQuestion`: start anyway, or do not start. It asks the same question when `lineup add`, `lineup shape`, `lineup run`, `lineup review`, or `lineup reviews start` fails with `over threshold`. The Orchestrator never passes `--over-threshold` without the user's pick.

## PROD-ORCH-006: The Orchestrator plans in the Trackers that are on

The Orchestrator shapes the backlog in each Tracker that is on. It reads Issues, splits work into Issues, writes acceptance criteria, and records the links between Issues in the Tracker's own form. Before each turn, it learns from `lineup trackers` which Trackers are on, and it plans only in those. It writes each Issue so that one Worker can finish it in one Repo. It shows the user a split or an order before it creates or changes many Issues.

## PROD-ORCH-007: Only the user's start or run starts a Task

A plan starts no Task, in any Tracker. Only the user's start of an Issue, or a run of a Project that the user asks for, starts one. The Orchestrator and the Lead start a Task or run a Project only when the user asks for it. lineup moves each Issue through its lifecycle, and the Orchestrator never sets those statuses or labels. Its settings deny `linear issue start` and `linear issue pull-request`. To start work, the user presses `shift+enter` on an Issue row of the Board, runs a Project, or asks the Orchestrator or a Lead.

## PROD-ORCH-008: The Orchestrator names the Destination before it writes an Issue

Before the Orchestrator writes an Issue from the user's words, it names the Destination to the user, for example `local` or `acme / ENG / Billing`.

## PROD-ORCH-009: Only the user posts to a PR

The Orchestrator writes to a PR only to merge it when the user asks. It merges the PR of a build Task with `lineup merge`, and any other PR, in any Repo, with `gh pr merge`. Its settings deny each other GitHub write to a PR, `gh api`, and each delete of an Issue. It never writes code, opens a PR, or reviews, explains, comments on, or approves a PR itself. Workers do that work in their own tabs. A review reaches GitHub only after the user decides it.

## PROD-ORCH-010: The Orchestrator runs the Repo setup

When `lineup add` fails with `repo not set up: <owner>/<repo>`, the Orchestrator runs `lineup repo detect <owner>/<repo> --json`. It asks for the Tracker, the review bot gate, the Landing bar checks, and the prefix, with the detected value as the first option. The prefix question also offers **No prefix**. It offers a Task that writes worktrunk hooks when the Repo has none. If the user picks Linear, it asks for the Linear teams next. Then it runs `lineup repo init <owner>/<repo>` with the answers, and runs the same `lineup add` again.

## PROD-ORCH-011: The Orchestrator edits the review queues for the user

When the user asks to add or change a review queue, the Orchestrator edits only `[review]` and `[[review.queues]]` in the config file. Then it runs `lineup restart scheduler`, which leaves the Orchestrator's session as it is. If the restart prints a load error, the Scheduler keeps the old file, and the Orchestrator fixes or undoes its edit. Then it shows the changed lines and `lineup reviews`. It also pauses, resumes, skips, unskips, and starts the reviews that wait through `lineup reviews`. It asks the user before a skip that ends an open review Task.

## PROD-ORCH-012: Each `lineup restart` starts a new Orchestrator session

Each `lineup restart` starts the Orchestrator as a new session, on the current Claude Code settings. The earlier sessions stay. When the user asks about an earlier conversation, the Orchestrator reads its earlier sessions.

## PROD-ORCH-013: The Orchestrator searches the open work before it writes an Issue

Before the Orchestrator creates or changes an Issue, it searches the open work for the Issue's links. It always reads the open Issues of the Repo's Tracker, the Tasks of the Repo that are not Done, and the open PRs of the Repo. It also reads the other Issues of the same request. It reads another Repo, or the same Linear Project or milestone, only when the Issue links to it. It leaves out closed Issues, Done Tasks, and merged PRs.

## PROD-ORCH-014: Each link between Issues has one kind

The Orchestrator and the Lead judge each link by the work that the two Issues describe. Duplicate: the other Issue describes the same work, so they write no new Issue and offer to edit the other. Depends on: one Issue must wait until the other merges, so it is blocked by the other. Related: in Linear only, the two Issues share a subject and run apart. Issues with no link are independent and run at once. Two Issues that change one part of the code are not independent. Then one depends on the other, or they become one Issue.

## PROD-ORCH-015: The user approves the links before the Orchestrator writes

Before the Orchestrator writes an Issue, it shows the user one table. Each row holds a candidate, its link kind, the evidence, and the record that the Orchestrator will write. Under the table, it names each place that it searched, with a count, also a count of 0. It writes the Issues and the links only after the user approves the table.

## PROD-ORCH-016: The Orchestrator hands each Project to its Lead

The Orchestrator maps "spin up a Project for XYZ" to `lineup shape --new`. It maps "shape Billing" or "open Billing" to `lineup shape`, "run Billing" to `lineup run`, and "stop Billing" to `lineup run --stop`. It never grills the user about a Project, never plans its Issues, and never answers the question of a Project's Worker. The Lead of the Project does each of them.

## PROD-ORCH-017: The Orchestrator runs `/make-ticket` and `/ticket` itself

`/make-ticket` and `/ticket` are Orchestrator jobs. For `/make-ticket`, the Orchestrator follows the skill, with the skill's Links table and its **Write** or **Write nothing** question. For `/ticket <ID>`, it runs `lineup add <ID>`, as for "start <ID>", and it follows none of the skill's steps. Every other slash command becomes a Task that runs the skill, and the Orchestrator never follows that skill itself.

## PROD-ORCH-018: The Orchestrator asks for the Tracker of a new Project

The Orchestrator runs `lineup shape --new "<name>" --repo <repo>` with the Repo from the user's words. If the words name no Repo, it asks the user for the Repo first. If the command names `--tracker`, the Orchestrator asks the user Linear or GitHub. If the command names `--team`, it asks the user which team. Then it runs the command again with that flag. If the command says that a Project needs Linear or GitHub, the Orchestrator tells the user so.
