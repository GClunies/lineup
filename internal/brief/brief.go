// Package brief holds the shape of the Brief of a Project: its headings, in
// order (PROD-PROJ-003). The Lead's prompt names them, and the Scheduler
// checks that the Tracker holds them before a Lead leaves Shaping
// (PROD-PROJ-018). A run reads the skill of its Tasks from the Brief
// (PROD-PROJ-007).
package brief

import (
	"regexp"
	"slices"
	"strings"
)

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

// Titles lists the title of each heading line of the Markdown, in order.
func Titles(markdown string) []string {
	var out []string
	for _, line := range strings.Split(markdown, "\n") {
		if h := heading(line); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// Cited is the title of the heading of the Markdown that name names, as the
// Markdown writes it. The case and the space around name do not count.
func Cited(markdown, name string) (string, bool) {
	name = strings.TrimSpace(name)
	for _, h := range Titles(markdown) {
		if strings.EqualFold(h, name) {
			return h, true
		}
	}
	return "", false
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

// Section returns the body under the Brief heading name, up to the next
// Brief heading, with the space around it trimmed. Other headings, such as
// the Repos under Checks, stay in the body. It is "" when the Markdown has
// no such heading.
func Section(markdown, name string) string {
	var body []string
	in := false
	for _, line := range strings.Split(markdown, "\n") {
		if h := heading(line); h != "" && slices.ContainsFunc(Headings, func(b string) bool { return strings.EqualFold(h, b) }) {
			if in {
				break
			}
			in = strings.EqualFold(h, name)
			continue
		}
		if in {
			body = append(body, line)
		}
	}
	return strings.TrimSpace(strings.Join(body, "\n"))
}

// Skill returns the skill name of the Skill section: its first word, without
// a list marker, backticks, a leading slash, or a trailing stop. "none", "-",
// an empty section, and a word that is no skill name give "". The Brief comes
// from the Tracker, so only the characters of a skill name pass.
func Skill(markdown string) string {
	words := strings.Fields(Section(markdown, "Skill"))
	if len(words) > 0 && (words[0] == "-" || words[0] == "*" || words[0] == "+") {
		words = words[1:]
	}
	if len(words) == 0 {
		return ""
	}
	name := strings.TrimRight(strings.TrimLeft(strings.Trim(words[0], "`"), "/"), ".,;")
	if strings.EqualFold(name, "none") || !skillName.MatchString(name) {
		return ""
	}
	return name
}

// skillName is the shape of a skill name, as in pr-review or pstack:poteto-mode.
var skillName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)
