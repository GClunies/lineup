## Linear

The Brief is the overview of the Project in Linear. Put `--workspace <workspace>` at the end of each `linear` command.

Read the Project and its Issues:

```bash
linear api 'query($id: String!) { project(id: $id) { content issues(first: 250) { nodes { identifier title description } } } }' --variable id=<project ID> --workspace <workspace>
```

Write the Brief with this command. Put the full Brief between the two `EOF` lines:

```bash
linear api 'mutation($id: String!, $content: String!) { projectUpdate(id: $id, input: { content: $content }) { success } }' --variable id=<project ID> --variable content=@/dev/stdin --workspace <workspace> <<'EOF'
<the Brief>
EOF
```

- Do not use `linear project update`. Its `--description` sets only the short summary of the Project.

Write each Issue, and then each link:

```bash
linear issue create --project <slug ID> --team <team key> --title "<title>" --description "<description>" --no-interactive --workspace <workspace>
linear issue relation add <issue> blocked-by <other issue> --workspace <workspace>
linear issue relation add <issue> related <other issue> --workspace <workspace>
```

- In each description, add a line `Repo: <owner>/<repo>` that names the one Repo of the Issue.
- Use a team of the Project for each Issue. If the team of a Repo is not clear, ask the user.
- Do not use `--parent`, `--milestone`, or `--start`.
- Do not run `linear issue start`, `linear issue pull-request`, `linear issue delete`, or `linear project delete`.
