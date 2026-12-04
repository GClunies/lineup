package claude

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/brief"
	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/lifecycle"
)

var leadTask = TaskInfo{
	ID: "LEAD-1",
	Project: &ProjectInfo{ID: "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d", SlugID: "3f2a1b9c8d7e", Name: "Billing",
		URL: "https://linear.app/acme/project/billing-3f2a1b9c8d7e", Workspace: "acme", Teams: []string{"ENG", "WEB"}},
	LeadRepos: []RepoInfo{{"acme/data", "/repos/acme/data"}, {"acme/web", "/repos/acme/web"}},
}

// A Lead asks and writes to Linear with no permission prompt. It edits no
// file, starts no Task and no agent, and starts no Issue's work. A resumed
// Lead keeps its rules (PROD-PROJ-013).
func TestALeadWritesOnlyToLinear(t *testing.T) {
	const id = "0b6f8f0e-3c1a-4b8e-9d2f-5a7c1e4b9d20"
	for _, prompt := range []string{"shape it", ""} {
		argv, _ := Command("/bin/claude", "", config.StageConfig{Model: "m"}, lifecycle.KindLead, id, "◆ LEAD-1 Billing", prompt, false, "/repos/acme/web")
		if !slices.Contains(argv, "--allowedTools=Bash(lineup ask:*),Bash(linear:*)") {
			t.Errorf("argv = %q, want lineup ask and linear allowed", argv)
		}
		i := slices.IndexFunc(argv, func(a string) bool { return strings.HasPrefix(a, "--disallowedTools=") })
		if i < 0 {
			t.Fatalf("argv = %q, want denied tools", argv)
		}
		denied := strings.Split(strings.TrimPrefix(argv[i], "--disallowedTools="), ",")
		for _, tool := range []string{"Edit", "Write", "NotebookEdit", "EnterWorktree", "Agent", "Task", "Bash(lineup add:*)",
			"Bash(lineup shape:*)", "Bash(lineup review:*)", "Bash(linear issue start:*)", "Bash(linear issue pull-request:*)", "Bash(linear issue delete:*)", "Bash(linear project delete:*)"} {
			if !slices.Contains(denied, tool) {
				t.Errorf("%s is not denied: %q", tool, denied)
			}
		}
		if i := slices.Index(argv, "--system-prompt-snapshot"); i < 0 || argv[i+1] != "off" {
			t.Errorf("argv = %q, want --system-prompt-snapshot off", argv)
		}
		if i := slices.Index(argv, "--append-system-prompt"); i < 0 || argv[i+1] != leadRules {
			t.Errorf("argv = %q, want the Lead's rules in the system prompt", argv)
		}
		if !slices.Contains(argv, "--add-dir=/repos/acme/web") {
			t.Errorf("argv = %q, want the other Repo added", argv)
		}
		if got := argv[len(argv)-1]; prompt != "" && got != prompt {
			t.Errorf("argv ends with %q, want the prompt", got)
		}
	}
}

// The Shaping prompt names the Project, the Repos with the Lead's own first,
// and the headings of the Brief (PROD-PROJ-002, PROD-PROJ-003, PROD-PROJ-017).
func TestTheShapingPromptNamesTheProjectAndItsRepos(t *testing.T) {
	const want = "/grilling Shape this Linear Project with the user. Grill the user, then write the Brief and the split into Issues.\n\n" +
		"Linear Project: Billing\nURL: https://linear.app/acme/project/billing-3f2a1b9c8d7e\n" +
		"Project ID: 0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d\nSlug ID: 3f2a1b9c8d7e\nWorkspace: acme\nTeams: ENG, WEB\n\n" +
		"Repos of the Project, yours first:\n- acme/data: /repos/acme/data\n- acme/web: /repos/acme/web\n\n" +
		"Headings of the Brief, in this order: Goal, Non-goals, Done when, Decisions, Constraints, A PR I would reject, Checks, Skill.\n\n" +
		"Run make lint first.\n\n" +
		"Contract. If you must stop for the user, run `lineup ask LEAD-1 \"<one question>\"` first, then stop. " +
		"When you finish, leave this behind: the Brief in the Project overview, and the approved Issues and their links in the Project.\n"
	if got := Prompt(lifecycle.Shaping, leadTask, "grilling", "Run make lint first."); got != want {
		t.Errorf("prompt =\n%s\nwant\n%s", got, want)
	}
	restart := leadTask
	restart.Restart = true
	if got := Prompt(lifecycle.Shaping, restart, "", ""); !strings.Contains(got, "This is a restart. Read the Project overview and its Issues") {
		t.Errorf("restart prompt =\n%s", got)
	}
}

// The Lead's rules list the headings of the Brief in the order that lineup
// checks them, and write the Brief as the Project overview from stdin, never
// from a file (PROD-PROJ-003, PROD-PROJ-018).
func TestTheLeadRulesKeepTheHeadingsOfTheBrief(t *testing.T) {
	if !strings.Contains(leadRules, "Goal, Non-goals, Done when, Decisions, Constraints, A PR I would reject, Checks, and Skill") ||
		!reflect.DeepEqual(brief.Headings, []string{"Goal", "Non-goals", "Done when", "Decisions", "Constraints", "A PR I would reject", "Checks", "Skill"}) {
		t.Errorf("the rules and brief.Headings differ: %q", brief.Headings)
	}
	for _, want := range []string{"projectUpdate(id: $id, input: { content: $content })", "--variable content=@/dev/stdin", "linear issue create --project <slug ID>", "linear issue relation add"} {
		if !strings.Contains(leadRules, want) {
			t.Errorf("the rules lack %q", want)
		}
	}
}
