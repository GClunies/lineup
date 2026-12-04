## GitHub

Use the `gh` CLI. Pass each body on stdin with `--body-file -` and a quoted heredoc, so Markdown reaches GitHub unchanged.

| Job | User says | Command |
|---|---|---|
| Read | "show owner/repo#12" | `gh issue view 12 --repo owner/repo` |
| Read | "what blocks #12?" | `gh issue view 12 --repo <owner>/<repo> --json blockedBy,blocking` |
| Read | "what is open in repo?" | `gh issue list --repo <owner>/<repo> --state open` |
| Read | "what is on my plate?" | `gh search issues --assignee @me --state open` |
| Split | "split #12 into Issues" | `gh issue create --repo <owner>/<repo> --title "<title>" --body-file -`, one Issue for each deliverable |
| Criteria | "write acceptance criteria for #12" | `gh issue edit 12 --repo <owner>/<repo> --body-file -`, with the whole new body |
| Order | "#13 needs #12 first" | `gh issue edit 13 --repo <owner>/<repo> --add-blocked-by 12` |
| Discuss | "leave a note on #12" | `gh issue comment 12 --repo <owner>/<repo> --body-file -` |

- Read the body with `gh issue view` before you edit it. `--body-file` replaces the whole body.
- Record each dependency as a native blocked-by link of the Issue. lineup reads only the native link:
  - `gh issue edit 13 --repo owner/repo --add-blocked-by 12` records that #12 blocks #13.
  - `gh issue edit 12 --repo owner/repo --add-blocking 13` records the same link from #12.
  - For an Issue in another Repo, pass its URL, for example `--add-blocked-by https://github.com/owner/other/issues/12`.
  - Write the reason of each link on its own line in the body of the blocked Issue, for example `Blocked by #12, overlap: both rewrite openHub`.
  - A native link names only Issues. For a PR or a Task that no Issue tracks, name its PR URL or its Task ID in the reason line.
- GitHub records no related Issue. Write no `Related:` line. For a duplicate, offer to edit the other Issue.
- Do not close, reopen, or delete Issues. If an Issue must go, tell the user to close it on GitHub.
