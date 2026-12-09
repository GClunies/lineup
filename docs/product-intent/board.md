# Board Product Intent

This document states the current intended experience for what the Board shows and how the user moves on it.

## PROD-BOARD-001: The Board is one view of the user's build Tasks and Issues

The Board is one pane at the top of the `my-lineup` tab. It lists the user's build Tasks, QA Tasks, and Leads, the user's own Issues that have no Task, and the unassigned Issues of the user's teams. So the user sees all of their own work on one Board, from a captured idea to a merged PR. The Board lists no review Task. It has three views, the Task view, the Project view, and the Repo view, and the header names the view that shows. `1`, `2`, and `3` do nothing.

## PROD-BOARD-002: The groups and their default order

In the Task view, the Board puts each row in one of eight groups. By default the groups show in this order: Needs you, Follow-up, Backlog, Team, Up next, Working, Waiting, and Done. Needs you comes first with the rows that wait for the user, and Follow-up comes next. The other groups follow the development cycle, from an idea to a merged PR. Backlog, Team, and Up next hold Issue rows. Needs you, Working, Waiting, and Done hold build Task rows, QA Task rows, and Lead rows. Follow-up holds build Task rows.

## PROD-BOARD-003: A group heading shows the name and the count

Each group with at least one row has a heading that shows the group name in sentence case and its row count in the dim style, for example `Backlog 7`. A closed group adds ` …` to its heading and hides its rows. A group with no row has no heading. The user can select each heading except the Needs you heading.

## PROD-BOARD-004: The user sets the group layout in the config

The `[board]` table in the config sets the layout of the groups `needs_you`, `follow_up`, `backlog`, `team`, `up_next`, `working`, `waiting`, and `done`. `order` lists the groups first to last, and each group that it leaves out follows in the default order. `collapsed` lists the groups that start closed, by default `backlog`, `team`, and `done`. `hidden` lists the groups that show nothing, by default none. An absent list takes its default, and an empty list means none. `needs_you` cannot be in `collapsed` or `hidden`. A bad table gives the default layout and an error line that stays until the Board quits.

## PROD-BOARD-005: The user opens and closes groups for one run

`enter` or a tap on a heading opens or closes its group for this run only. Needs you never closes. `d` shows and opens a hidden Done, and hides a shown Done, for this run only, whatever `hidden` says. When a closed group or the Team limit hides the selected row, the selection goes to that heading or the `+ N more rows` line. Any other lost selection goes to the first row, or else to the first heading or Repo line. A capture into a closed or hidden Backlog shows and opens it for this run, and selects the new row.

## PROD-BOARD-006: Each row shows one status word

Each row shows one status word in its own column after the title, and that column never drops. A Task in Needs you with a flag shows its reason: `question`, `permission`, `auth`, `error`, `setup failed`, `stopped`, `budget spent`, `tab closed`, `worker silent`, `draft`, `drafts`, `PR closed`, `bot late`, or `threshold`. A Task in Follow-up shows its short Tracker state. Any other Task shows its Stage: `working`, `CI running`, `CI debug`, `in review`, `responding`, `ready`, `QA waiting`, `verifying`, `QA failed`, or `done`. An Issue row shows `blocked`, `unblocked`, `up next`, `backlog`, or `team`. A flagged Task and a blocked Issue show the word in pink, and the word reads the same with `NO_COLOR=1`.

## PROD-BOARD-007: The strip shows the selected row in full

The strip under the rows shows a rule, the selected row's full title, and its facts joined by ` · `: the ID, the Stage, the Repo, the Project, the skill, the PR, and the note. An empty fact does not show, and the PR shows only when the note does not name it. An Issue row shows its group in place of the Stage. The title and the facts wrap, so the strip never cuts them. Then come the Board message, until the next key, and the key hints. On a heading, the strip shows the group name and row count.

## PROD-BOARD-008: The note of a Task says where its PR stands

The note of a build Task with a PR starts with the PR number and the first review state that holds: `✗ changes requested`, `✓ approved`, `● commented`, or `○ no review yet`. A review by a bot does not count. Then the note says what happens: `fixing CI` in CI debug, `answering review` in Responding, and `ready to land` in Ready to land. In CI running and In review, it names the next gap of the Landing bar, for example `1 open thread`, but never the approval gap. A failed optional check adds `optional failed: <names>`. A flag replaces the note with `<flag>: <detail>`, for example `drafts: 2 replies to approve`.

## PROD-BOARD-009: The header shows the alerts and the live state

The header shows `lineup` and its pink alerts at the left: `reviews paused` while reviews are paused, and the offline alert. At the right, it joins the live state with ` · `. `● N working` counts the Tasks in Working. `+R in reviews` counts the review Tasks in Needs you, and `W reviews wait` the PRs that wait at the `review` threshold. Each shows only above 0. `D done since yesterday` counts the Tasks that reached Done since 00:00 yesterday, archived Tasks included. Threshold counts such as `build 4/5` come last, pink past the threshold. A narrow header drops live items from the start, keeps the threshold counts, then cuts with `…`.

## PROD-BOARD-010: A band marks the selected row

The selected row has the `▸` marker and a dark teal band over the full width of its pane. The band covers the marker, each cell, the separators, and the spaces to the end of the pane. A selected heading, a selected Repo line, and a selected item in a picker or a menu get the same band. A pink status word and the dim count of a heading or a Repo line keep their color on the band.

## PROD-BOARD-011: A title shows as one plain line

The rows, the strip, and the menu of a tap show a plain title. It is the first line of the title that keeps a word after lineup drops its URLs and a trailing `:`, `,`, `;`, `-`, `–`, `—`, or `(`. One space separates its words. A URL is a word that holds `://` or starts with `www.`. A title of only URLs shows its first line. A Task with no Issue stores its plain title, cut at a word to at most 60 characters. Its tab label, its branch name, the filter, and `lineup ls --json` use that title.

## PROD-BOARD-012: The keys on a Task row

On a Task row, `enter` shows the Task's ticket in the Board: the description of its Issue rendered from Markdown, or the request of an ad hoc Task. `esc` goes back. `shift+enter` runs the next step of the Task. `p` opens or closes the preview of the Worker's live screen. `o` opens the PR, or else the Issue, in the browser. `x` closes the Task after a confirmation. On a Done Task, `x` also removes the worktree, and archives a Task with no tab.

## PROD-BOARD-013: The keys on every row

On every row, `j` and `k` move the selection through the headings, the Repo lines, the rows that show, and the `+ N more rows` line. `g` moves it to the first of them, and `G` to the last. `d` shows or hides the done rows, `/` opens the filter, and `n` captures a new Issue. `R` polls GitHub for every started Task at once. `?` shows all keys. A key that does not apply to the selected row does nothing. The footer hints name the keys of the selected row, drop hints from the end to fit, and always keep `? all keys`.

## PROD-BOARD-014: Mouse and touch work as the keys do

The Board works by mouse and touch, for example from Rex on a phone. A tap on a heading opens or closes its group. A tap on a row selects it and opens a menu of the actions that its footer hints name. A tap on an action runs it as its key does, and `back` closes the menu. When an action asks yes or no, or passes a threshold, the question is a menu too. A tap on the detail pane goes back, as `esc` does. The scroll wheel moves the selection as `j` and `k` do.

## PROD-BOARD-015: The filter narrows the rows

`/` opens a filter line above the rows. The filter fuzzy-matches the ID and the title of each Task row and Issue row. While it holds text, only the matching rows show, and every group and Repo with a match shows open, also a closed or hidden one. Each heading and Repo line counts its matches, and `j` and `k` skip them. Letters and digits are filter text. `enter` keeps the filter and gives the keys back. `esc` clears it and gives back the rows and the selection from before. lineup does not save the filter.

## PROD-BOARD-016: The skill picker opens before a start

`shift+enter` opens the skill picker for the selected Issue row, or for the marked rows. Its first row, `just go`, starts with no skill, and the other rows are the skills in `start_skills`. Typed text filters the rows, and a typed name that is not listed becomes its own row. The picker drops a leading `/`. The chosen skill becomes the Task override `skill`. Then the Board adds each Issue as a Task, which starts it.

## PROD-BOARD-017: The Board stays inside its speed budget

The Board paints its first screen from the cache in under 100 ms, and it renders each keypress in under 16 ms. It makes no network call before it draws, and it refreshes its data in the background. A new Task tab opens in under 2 s, without hook time. A Rex event reaches the Board in under 100 ms, and a GitHub change reaches it in under 35 s.

## PROD-BOARD-018: The my-lineup tab shows how many Tasks need the user

While one or more build Tasks, QA Tasks, or Leads are in Needs you, Rex shows a dot and a message on the `my-lineup` tab, for example `2 Tasks need you`. The count leaves out review Tasks and Follow-up rows. The Board sends the mark at start, and again each time such a Task joins or leaves Needs you or changes its Stage or its flag. When no such Task needs the user, the mark clears. The mark also clears when the Board quits. The Dock badge counts the `my-lineup` tab once, whatever the number of Tasks.

## PROD-BOARD-019: The Board toasts Ready to land and Done

The Board sends a desktop toast when a build Task reaches Ready to land or Done, for example `ENG-571 #4636 ✓ approved · ready to land | Rate limit login`. A click on the toast opens the Board's pane. A build Task that enters Needs you for a flag gets no toast, and a flagged Task in Ready to land gets none either. A Task toasts again only after it leaves that state and enters it again. The view that the Board opens on makes no toast. A review Task or a QA Task never toasts.

## PROD-BOARD-020: A free slot names the next Issue

When a build Task reaches Done and the started build Tasks are fewer than the `build` threshold, the Board sends one more toast that names the first Up next row, for example `1 slot free, next ENG-611: Move the retry job`. One Board update sends at most one such toast. The toast skips each Issue of a running Project. With no Up next row, the Board sends none. The Board does not start the Issue, so the user presses `shift+enter` on its row to start it.

## PROD-BOARD-021: The Board shows its cache when the Scheduler is offline

While the Board cannot reach the Scheduler, it shows the view that the Scheduler last saved, and the header shows `scheduler offline, showing cache: run lineup restart` in pink. The Board tries to connect again every 2 s. When it connects, the alert leaves and the live view replaces the cache.

## PROD-BOARD-022: A Task names its Repo by the Repo's folder

The Repo of a Task on the Board, in `lineup ls`, and in `lineup show` is the folder name of the Repo, for example `data`. If two Repos of Tasks on the Board share a folder name, each name adds the parent folder, for example `acme-data`.

## PROD-BOARD-023: Each column fits the rows on screen

Each column is as wide as its widest cell among the rows on screen, so a row out of view does not widen it. The column of the age or the priority, the Repo column, and the skill column each show only when at least half the rows on screen fill them. The title takes the rest of the width.

## PROD-BOARD-024: An open Team shows at most 10 rows

An open Team shows its first 10 rows. When it holds more, a dim line follows them, for example `+ 90 more rows`. The user can select that line, and the strip then shows Team and `90 more rows`. `enter` or a tap on the line shows every row of Team for this run and selects the first row that was hidden. Closing Team brings the limit back. While the filter holds text, Team shows every match.

## PROD-BOARD-025: The Team heading marks the fetch cap

When the Board reads 100 Issues of one team, the Team heading adds `+` to its count, for example `Team 100+`. The strip on that heading shows the same count, for example `100+ rows`.

## PROD-BOARD-026: A toast names lineup once

Each toast from the Board names lineup once. Its banner shows the `my-lineup` session name and then the toast text, with no `lineup` title above them.

## PROD-BOARD-027: A Follow-up row shows a short Tracker state

The status word of a Follow-up row is its Tracker state in lowercase, but a word in all capitals stays as it is. If the word is wider than 12 cells, it drops one lead of `waiting for`, `ready for`, or `in`. If it is still wider, it ends with `…` at 12 cells. For example, `Waiting for Code Review` shows `code review`, and `Waiting for QA` shows `QA`. The strip shows the full Tracker state in place of the note.

## PROD-BOARD-028: `v` shows the next view

`v` shows the next view, on every row, in the order Task view, Project view, Repo view, and then the Task view again. The Board keeps the view across restarts, until the user presses `v` again. The keys of each row, the strip, and the filter work the same in each view.

## PROD-BOARD-029: The Project view groups the rows by Project

The Project view has one group for each Project, with a heading such as `Billing · 3/5 merged`. A Project with more rows that need the user comes first. Each row shows one plain status word: `needs you`, `working`, `waiting`, `QA`, `next`, `blocked`, or `done`. Work with no Project shows last, in `No Project`. The Project view has no Needs you group.

## PROD-BOARD-030: A Lead and a Project Task show their own status words

In the Task view, a Lead shows its Stage: `shaping`, `split ready`, `running`, or `project done`. A flagged Lead or Task can also show `threshold` or `dependency closed`, in pink. A Task whose question waits for its Lead shows `asked Lead`.

## PROD-BOARD-031: `space` marks Issue rows for one start

On an Issue row, `space` marks or unmarks the row, and a marked row shows `✓` after the marker. While rows are marked, `shift+enter` on any row opens the skill picker once, and the footer names the count, for example `shift+enter start 3 marked`. The chosen skill starts every marked Issue, and the marks clear. `esc` clears every mark, after it closes the preview and clears the filter. An Issue of a running Project takes no mark.

## PROD-BOARD-032: A start of marked rows past the threshold asks once

If the marked Issues take the `build` count past its threshold, the Board asks once for all of them, for example `7 build Tasks, threshold 5. Start anyway?`. A yes starts every marked Issue. A no starts none, and the rows stay marked.

## PROD-BOARD-033: The Repo picker opens for an Issue with no Repo mapping

After the skill picker, an Issue with no Repo mapping opens the Repo picker for that Issue only, before its add. It lists each Repo of the row's Tracker, or only the Repos that the Issue fits when it fits more than one. With several such marked Issues, the Repo picker opens for each in turn, and `esc` skips only that Issue.

## PROD-BOARD-035: `shift+enter` runs the next step of a Task

On a Task row in Needs you, `shift+enter` runs the first choice that `lineup decide` lists for the Task. A choice that changes something asks yes or no first, for example `merge the PR for ENG-571? (y/n)`. Restore the Worker and Open the tab run at once. A choice that the user makes in the tab, as Answer here, opens the tab. On any other Task row, `shift+enter` focuses the Task's tab, or restores a Worker that is gone, as `lineup open` does. The footer names the step first, for example `shift+enter go to the Worker`.

## PROD-BOARD-036: Only `ctrl+q` quits the Board

`ctrl+q` quits the Board from every mode. The modes are the rows, the help, the detail pane, the filter, the capture box, each picker, a menu, and a question. No other key quits the Board.

## PROD-BOARD-037: The help shows every key in four groups

`?` shows every key of the Board in four groups. Move holds `j` and `k`, `g` and `G`, `/`, and `esc`. Act holds `enter`, `shift+enter`, `x`, `o`, `n`, `space`, and `s`. View holds `p`, `d`, and `v`. App holds `?`, `ctrl+q`, and `R`. Then the help names what a tap and the scroll wheel do. Any key other than `ctrl+q` goes back to the rows.

## PROD-BOARD-038: The preview floats over the tab

`p` on a Task row with a live Worker opens one Rex floating layer over the top of the `my-lineup` tab. The layer shows the Worker's live screen under a line that names the Task. `p` or `esc` closes it. While it is open, a move to another Task row shows that row's Worker in the same layer. On a row with no live Worker, `p` opens no layer, and the Board says why. The layer closes when the Board quits.

## PROD-BOARD-039: The Repo view groups the Projects by Repo

The Repo view shows each Repo on a line that the user can select, in the order of `repo_order` and then in alphabetical order. Under each Repo, each Project with rows there has one group with only those rows, so a Project can show under 2 Repos. The groups, their order, rows, and status words are as in the Project view, and each row shows one level in from its heading. Rows with no Repo show under `No Repo`, after the Repos. Each ad hoc Task and its QA Task show in an `Ad hoc` group under the Task's Repo, after `No Project`.

## PROD-BOARD-040: The user sets the Repo order in the config

`repo_order` in the `[board]` table lists Repos by the names that the Board shows, for example `repo_order = ["web", "data"]`. The Repo view shows the listed Repos first, in the order of the list. Each other Repo follows in alphabetical order, and then `No Repo`. A Repo with only ad hoc Tasks takes its place as any other Repo does. A listed Repo with no rows shows nothing. An absent or empty list gives the alphabetical order. A Repo that the list names twice gives the default layout and an error line that stays until the Board quits.

## PROD-BOARD-041: The user opens and closes a Repo for one run

A Repo line shows the Repo name and its row count in the dim style, for example `data 4`. `enter` or a tap on a Repo line, `No Repo` too, opens or closes the Repo for this run only. A closed Repo adds ` …` to its line and hides each group and row under it, and each group keeps its own open or closed state. When a closed Repo hides the selected row, the selection goes to that Repo line. On a Repo line, the strip shows the Repo name and row count. A capture into a closed Repo opens it.

## PROD-BOARD-042: A Project Task names its Project in the Task view

In the Task view, the row of a Task of a Project shows `◆` after its ID. The strip names the Project as `◆ <Project>`, for example `ENG-5 · Working · data · ◆ Billing`. This holds for each build Task of a Project and for each of its QA Tasks.

## PROD-BOARD-043: The Board reads the Repo of each Project again without a restart

The Board reads the Repo that the user picked for each Linear Project each minute, and right after a pick in its Repo picker. So a Repo from `lineup project repo` shows within a minute, and a pick on the Board shows at once. In the Repo view, a Linear Issue row shows under the line of the Repo that it names, not under `No Repo`.

## PROD-BOARD-044: `d` hides the done rows of the Project view and the Repo view

In the Project view and the Repo view, `d` hides each row with the word `done`, and a second `d` shows them again, for this run only. `d` in each view changes one state, so the done rows stay hidden while Done is hidden in the Task view. A Project heading keeps its count, for example `Billing · 3/5 merged`, while its done rows are hidden. A Project or a Repo with only done rows shows nothing. A selected row that hides gives the selection to the first row. The filter shows each done row that matches.

## PROD-BOARD-045: The rows of a Project show in the order of the work

In the Project view, the Task rows with `needs you`, `working`, `waiting`, or `QA` show first, in that order. The Issue rows follow, `next` before `blocked`, and the `done` rows come last. Among the Issue rows of one word, a lower dependency level comes first, then priority, urgent first and no priority last, then natural ID order. So each Issue row shows above each Issue row that it blocks. An Issue has level 0 when the Board reads none of its open blockers, and any other Issue is one level above its highest such blocker.

## PROD-BOARD-046: The Task rows of one word show in the order of the lifecycle

In the Project view, the Lead comes first among the Task rows of one status word. The other Task rows of that word follow the order of their Stages in the lifecycle, for example `CI running` before `in review`, and `QA waiting` before `verifying`.

## PROD-BOARD-047: The header shows the size of the worktrees

The header gives the size on disk of the Tasks' worktrees, for example `14 GB in worktrees`, after `D done since yesterday` and before the threshold counts. It counts each size that lineup measured, and shows nothing while lineup has measured none. A size under 10 GB shows one decimal, for example `1.4 GB in worktrees`, and a size under 1 GB shows in MB.
