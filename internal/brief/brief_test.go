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
