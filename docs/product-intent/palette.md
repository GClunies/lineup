# Palette Product Intent

This document states the current intended experience for the choices for each Task that needs the user, and the actions in the Rex command palette.

## PROD-PALETTE-001: Each Needs you reason has a fixed list of choices

Each Needs you reason has a fixed list of choices, the default first. Ready to land offers Merge the PR, then Open the tab. `tab closed` offers Restore the Worker, then Close the Task. `question` offers Answer here, then Open the tab. `stopped`, `setup failed`, and a ready review offer Open the tab, then Close the Task. `budget spent` offers Run the Stage again, Open the tab, and Close the Task. `pr closed` offers Close the Task, then Open the tab. `threshold` offers Start anyway, then Open the tab. Each other reason offers Open the tab. Answer here needs a live Worker.

## PROD-PALETTE-002: lineup decide lists and runs the choices

`lineup decide` lists each build Task, review Task, and QA Task in Needs you, each with its choices. `lineup decide <task> <choice>` runs one choice, and Answer here takes the user's words as a third argument. The command refuses a Task that does not need the user, and a choice that the Task does not have.

## PROD-PALETTE-003: Rex asks the choices from any tab or device

In Rex's command palette, What Needs Me… lists the Tasks of `lineup decide`, then the choices of the Task that the user picks. It runs a lone Open the tab with no second question. For Answer here, it asks for the user's words. Tell a Worker… lists the Tasks with a live Worker, asks for words, and runs `lineup steer`. Rex asks on every connected Rex app, and the first answer wins. lineup pushes no prompt, so the user opens the palette when they choose.

## PROD-PALETTE-004: The palette runs the everyday lineup commands

Rex's palette holds a Lineup action for each everyday command. Go to a Task… runs `lineup open`. Start a Task… takes a typed Issue ID. Start an Ad Hoc Task… offers the Repos of the Board's build Tasks or a typed Repo, then asks for the job. Review a PR… takes a URL. Close a Task… asks again before `lineup close`. Archive Done Tasks… archives each ticked Done Task. Run a Stage Again… offers the agent Stages of the Task's Kind. Set a Threshold…, Pause Reviews, Resume Reviews, Start Waiting Reviews…, and Set a Task's Model… run `lineup threshold`, `lineup reviews`, or `lineup set`.

## PROD-PALETTE-005: A start from the palette asks past a threshold

When Start a Task…, Start an Ad Hoc Task…, or Review a PR… passes a threshold, the action asks to start the Task anyway. If the user says no, it adds nothing, and an Issue stays in Up next.

## PROD-PALETTE-006: The palette needs Rex API revision 17

The lineup actions in Rex's palette need a Rex server at API revision 17 or later. On an older server, the palette shows no lineup action.

## PROD-PALETTE-007: lineup leaves the user's own Rex files alone

lineup never edits Rex's init file and owns no key binding. Each time lineup opens the Hub, it writes its own file of palette actions beside Rex's init file, so an edit to that file is lost. The user adds `require("lineup")` to Rex's init file once to load the actions. The user binds a key to an action by its name there.

## PROD-PALETTE-008: The palette opens the config panel

Configure lineup… in Rex's palette opens `lineup config` in a new tab of the session where the user opened the palette. The tab closes when the user quits the panel.

## PROD-PALETTE-009: The flags of a Project have their own choices

`threshold` offers Start anyway, then Open the tab. `dependency closed` offers Open the tab. A Lead in Split ready offers Run the Project, then Open the tab. A Lead in Project done offers Close the Lead, then Open the tab. A Lead's question about a Worker offers Answer here, Open the tab, and Open the Worker's tab.

## PROD-PALETTE-010: Close This Task closes the Task of the palette's tab

Close This Task in Rex's palette asks again, then closes the Task of the tab where the user opened the palette, as `lineup close` with no Task ID does.

## PROD-PALETTE-011: Lineup Here… opens the actions of the tab in focus

In the tab of a Task, Lineup Here… in Rex's palette lists the actions of that Task, each with a letter. They are m Merge the PR, s Tell the Worker, r Run a Stage again, o Open the PR or the Issue, and x Close the Task. Each action shows only when it applies, and m, o, and x apply as on the Board. In the `my-lineup` tab or another tab of no Task, it opens What Needs Me…. The user binds one key to `lineup_here`. `lineup here` lists the same actions.
