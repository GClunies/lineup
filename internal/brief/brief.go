// Package brief holds the shape of the Brief of a Project: its headings, in
// order (PROD-PROJ-003). The Lead's prompt names them, and the Scheduler
// checks that the Tracker holds them before a Lead leaves Shaping
// (PROD-PROJ-018).
package brief

import "strings"

// Headings are the headings of a Brief, in order.
var Headings = []string{"Goal", "Non-goals", "Done when", "Decisions", "Constraints", "A PR I would reject", "Checks", "Skill"}

// Complete reports whether the Markdown holds a heading line for each of
// Headings, in order. A heading can be of any level, and its case and the
// space around it do not count. Other headings can come between them.
func Complete(markdown string) bool {
	next := 0
	for _, line := range strings.Split(markdown, "\n") {
		if next < len(Headings) && strings.EqualFold(heading(line), Headings[next]) {
			next++
		}
	}
	return next == len(Headings)
}

// heading is the title of a Markdown heading line such as "## Goal", or ""
// for any other line.
func heading(line string) string {
	t := strings.TrimSpace(line)
	rest := strings.TrimLeft(t, "#")
	level := len(t) - len(rest)
	if level == 0 || level > 6 || rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(rest), "#"))
}
