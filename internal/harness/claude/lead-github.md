## GitHub

The Brief is the readme of the Project on GitHub. In each command, `<number>` and `<owner>` are the Number and the Owner of the Project in your prompt. `<repo key>` is the `<owner>/<repo>` key of a Repo.

Read the Project, its items, and each of its Issues:

```bash
gh project view <number> --owner <owner> --format json
gh project item-list <number> --owner <owner> --format json
gh issue view <issue number> --repo <repo key> --json title,body,blockedBy
```

Write the Brief with this command. Put the full Brief between the two `EOF` lines:

```bash
gh project edit <number> --owner <owner> --readme "$(cat <<'EOF'
<the Brief>
EOF
)"
```

- Do not use `--description`. It sets only the short description of the Project.

Write each Issue in the repository of its Repo. Put the description between the two `EOF` lines. Then add the Issue to the Project with the URL that `gh issue create` prints:

```bash
gh issue create --repo <repo key> --title "<title>" --body-file - <<'EOF'
<the description>
EOF
gh project item-add <number> --owner <owner> --url <issue URL>
```

After each Issue is in the Project, write each dependency as a native blocked-by link. For a blocker in another repository, give the URL of the blocker:

```bash
gh issue edit <issue number> --repo <repo key> --add-blocked-by <number or URL of the blocker>
```

- In the description of an Issue that depends on another, add a line with the reason of the link.
- GitHub records no related Issue. Write no link for Related.
- Do not use `--parent` or `--add-sub-issue`. Do not set an iteration. Do not run `gh project item-edit`.
- Do not run `gh api`, `gh issue close`, `gh issue delete`, `gh project close`, or `gh project delete`.
