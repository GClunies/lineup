package claude

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/gclunies/lineup/internal/brief"
)

// leadRules are the Lead's own instructions, added to its system prompt
// (PROD-PROJ-005, PROD-PROJ-013).
//
//go:embed lead.md
var leadRules string

// leadAllowed are the commands that a Lead runs with no permission prompt:
// its questions and its writes to Linear.
const leadAllowed = "--allowedTools=Bash(lineup ask:*),Bash(linear:*)"

// leadDenied keeps a Lead from editing a file, starting a Task or an agent,
// starting an Issue's work, and deleting an Issue or a Project (PROD-PROJ-013).
const leadDenied = "--disallowedTools=Edit,Write,NotebookEdit,EnterWorktree,Agent,Task," +
	"Bash(lineup add:*),Bash(lineup shape:*),Bash(lineup review:*)," +
	"Bash(linear issue start:*),Bash(linear issue pull-request:*),Bash(linear issue delete:*),Bash(linear project delete:*)"

// ProjectInfo is the Project that a Lead shapes. Workspace is the URL key
// that the linear CLI takes as --workspace, and SlugID the end of the URL,
// which linear issue create takes as --project.
type ProjectInfo struct {
	ID, SlugID, Name, URL, Workspace string
	Teams                            []string
}

// RepoInfo is one Repo of a Lead's Project: its owner/repo key and the path
// of its main checkout.
type RepoInfo struct{ Key, Path string }

const leadIntro = "Shape this Linear Project with the user. Grill the user, then write the Brief and the split into Issues."

const leadContract = "When you finish, leave this behind: the Brief in the Project overview, and the approved Issues and their links in the Project."

const leadRestart = "Read the Project overview and its Issues before you repeat any write to Linear."

// leadPrompt starts a Lead in Shaping (PROD-PROJ-002). It names the Project,
// each Repo with the Lead's own first (PROD-PROJ-017), and the headings of
// the Brief (PROD-PROJ-003).
func leadPrompt(task TaskInfo, skill, extra string) string {
	var b strings.Builder
	if skill != "" {
		b.WriteString("/" + skill + " ")
	}
	b.WriteString(leadIntro + "\n\n")
	if p := task.Project; p != nil {
		fmt.Fprintf(&b, "Linear Project: %s\nURL: %s\nProject ID: %s\nSlug ID: %s\nWorkspace: %s\nTeams: %s\n",
			p.Name, p.URL, p.ID, p.SlugID, p.Workspace, strings.Join(p.Teams, ", "))
	}
	b.WriteString("\nRepos of the Project, yours first:\n")
	for _, r := range task.LeadRepos {
		fmt.Fprintf(&b, "- %s: %s\n", r.Key, r.Path)
	}
	b.WriteString("\nHeadings of the Brief, in this order: " + strings.Join(brief.Headings, ", ") + ".\n")
	if extra != "" {
		b.WriteString("\n" + extra + "\n")
	}
	b.WriteString("\nContract. " + fmt.Sprintf(askContract, task.ID) + leadContract + "\n")
	restartNote(&b, task, leadRestart)
	return b.String()
}
