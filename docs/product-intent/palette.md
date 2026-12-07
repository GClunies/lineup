# Choices Product Intent

This document states the current intended experience for the choices for each Task that needs the user.

## PROD-PALETTE-001: Each Needs you reason has a fixed list of choices

Each Needs you reason has a fixed list of choices, the default first. Ready to land offers Merge the PR, then Open the tab. `tab closed` offers Restore the Worker, then Close the Task. `question` offers Answer here, then Open the tab. `stopped`, `setup failed`, and a ready review offer Open the tab, then Close the Task. `budget spent` offers Run the Stage again, Open the tab, and Close the Task. `pr closed` offers Close the Task, then Open the tab. `threshold` offers Start anyway, then Open the tab. Each other reason offers Open the tab. Answer here needs a live Worker.

## PROD-PALETTE-002: lineup decide lists and runs the choices

`lineup decide` lists each build Task, review Task, and QA Task in Needs you, each with its choices. `lineup decide <task> <choice>` runs one choice, and Answer here takes the user's words as a third argument. The command refuses a Task that does not need the user, and a choice that the Task does not have.

## PROD-PALETTE-009: The flags of a Project have their own choices

`threshold` offers Start anyway, then Open the tab. `dependency closed` offers Open the tab. A Lead in Split ready offers Run the Project, then Open the tab. A Lead in Project done offers Close the Lead, then Open the tab. A Lead's question about a Worker offers Answer here, Open the tab, and Open the Worker's tab.
