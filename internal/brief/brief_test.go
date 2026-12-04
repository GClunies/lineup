package brief

import (
	"strings"
	"testing"
)

func doc(lines ...string) string { return strings.Join(lines, "\n") }

var full = doc(
	"# Billing", "",
	"## Goal", "Bill each account once a month.",
	"## Non-goals", "## Done when", "## Decisions", "## Constraints",
	"## A PR I would reject", "## Checks", "### acme/api", "- go test ./...",
	"## Skill", "none",
)

// PROD-PROJ-003, PROD-PROJ-018.
func TestCompleteNeedsEachHeadingInOrder(t *testing.T) {
	for _, c := range []struct {
		name string
		md   string
		want bool
	}{
		{"every heading in order, with others between", full, true},
		{"any level, case, and space", doc("# goal", "### NON-GOALS", "##   Done when  ", "#### decisions", "## Constraints ##",
			"###### a pr i would reject", "## Checks", "## skill"), true},
		{"a missing heading", strings.Replace(full, "## Skill", "## Skills", 1), false},
		{"two headings swapped", doc("## Goal", "## Non-goals", "## Done when", "## Constraints", "## Decisions",
			"## A PR I would reject", "## Checks", "## Skill"), false},
		{"a heading as plain text", strings.Replace(full, "## Goal", "Goal", 1), false},
		{"a hash with no space", strings.Replace(full, "## Goal", "##Goal", 1), false},
		{"seven hashes", strings.Replace(full, "## Goal", "####### Goal", 1), false},
		{"an empty overview", "", false},
	} {
		if got := Complete(c.md); got != c.want {
			t.Errorf("%s: Complete = %v, want %v", c.name, got, c.want)
		}
	}
}

// PROD-PROJ-009: a section ends at the next Brief heading, and the Repos
// under Checks stay in it.
func TestSectionIsTheBodyUnderItsHeading(t *testing.T) {
	for _, c := range []struct {
		name, heading, want string
	}{
		{"one line", "Goal", "Bill each account once a month."},
		{"a heading with no body", "Non-goals", ""},
		{"the Repos under Checks", "Checks", "### acme/api\n- go test ./..."},
		{"the last section", "Skill", "none"},
		{"any case", "a pr i would reject", ""},
		{"no such heading", "Risks", ""},
	} {
		if got := Section(full, c.heading); got != c.want {
			t.Errorf("%s: Section(%q) = %q, want %q", c.name, c.heading, got, c.want)
		}
	}
}

// PROD-PROJ-007: each Task of a run gets the skill of the Skill section,
// else no skill.
func TestSkillIsTheFirstWordOfTheSkillSection(t *testing.T) {
	brief := func(skill ...string) string {
		return strings.Replace(full, "## Skill\nnone", doc(append([]string{"## Skill"}, skill...)...), 1)
	}
	for _, c := range []struct {
		name, md, want string
	}{
		{"a bare name", brief("pr-review"), "pr-review"},
		{"a slash command", brief("/pr-review"), "pr-review"},
		{"in backticks, with a reason", brief("`/pstack:poteto-mode` for each Task."), "pstack:poteto-mode"},
		{"a list item", brief("", "- tdd.", "- other"), "tdd"},
		{"none", full, ""},
		{"None.", brief("None."), ""},
		{"a dash", brief("-"), ""},
		{"empty", brief(), ""},
		{"no Skill heading", strings.Replace(full, "## Skill", "## Skills", 1), ""},
		{"no skill name", brief("$(rm -rf /)"), ""},
	} {
		if got := Skill(c.md); got != c.want {
			t.Errorf("%s: Skill = %q, want %q", c.name, got, c.want)
		}
	}
}
