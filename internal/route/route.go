// Package route picks the one Repo where the work of a Linear Issue happens.
package route

import (
	"cmp"
	"context"
	"regexp"
	"strings"
)

// Clues are what an Issue says about its Repo.
type Clues struct {
	Title, Description string
	Labels             []string
	// Links are the URLs of the Issue's attachments, for example its PRs.
	Links []string
}

// Step is the step of the routing that picked the Repo.
type Step string

// The Steps that can pick a Repo.
const (
	One     Step = "one candidate"      // the Issue's team has one candidate
	Named   Step = "the Issue names it" // a Repo line or a repo label of the Issue
	Project Step = "the Project's Repo" // the Repo that the user picked for the Issue's Project
	Linked  Step = "links"              // the GitHub links of the Issue name one candidate
	Content Step = "content"            // the Judge named a candidate
)

// Writes reports whether lineup writes the Repo line into the Issue after the
// step, so that the next start takes the Named step.
func (s Step) Writes() bool { return s == Linked || s == Content }

// Judge reads the Issue against the candidates and names one of them. It
// returns "" when it is not sure, and when it fails.
type Judge func(ctx context.Context, c Clues, candidates []string) string

// Inputs are what Choose reads to pick the Repo of an Issue.
type Inputs struct {
	// Candidates are the keys of the Repos whose teams list holds the
	// Issue's team, for example crexi/data.
	Candidates []string
	// Fallback are the keys beyond the candidates that a Repo line or a repo
	// label can name: each Repo whose Tracker is Linear.
	Fallback []string
	// Project is the key of the Repo that the user picked for the Issue's
	// Project, or "".
	Project string
	// Clues reads the Issue.
	Clues func(context.Context) (Clues, error)
	// Judge names a candidate from the Issue's text. A nil Judge skips that
	// step.
	Judge Judge
}

// Choose picks the Repo with the first step that names exactly one: the
// steps of Decide, then the links and the model among the candidates. A key
// of "" means that no step did, so the user must pick. With no candidate, it
// stops after Decide.
func Choose(ctx context.Context, in Inputs) (key string, step Step, err error) {
	c, err := in.Clues(ctx)
	if err != nil {
		return "", "", err
	}
	if key, step = Decide(c, in.Candidates, in.Fallback, in.Project); key != "" || len(in.Candidates) == 0 {
		return key, step, nil
	}
	if k := only(in.Candidates, links(c)); k != "" {
		return k, Linked, nil
	}
	if in.Judge != nil {
		if k := only(in.Candidates, []string{in.Judge(ctx, c, in.Candidates)}); k != "" {
			return k, Content, nil
		}
	}
	return "", "", nil
}

// Decide takes the steps that need no read beyond the Issue (PROD-REPO-009).
// The Issue's Repo line or repo label names a candidate, else one of
// fallback. A Repo line that names one Repo in neither list also decides, so
// that the start fails with its name (PROD-REPO-015). Then come the only
// candidate and the Repo of the Project, which counts as it is when there is
// no candidate (PROD-REPO-012). A key of "" means that no step named one.
func Decide(c Clues, candidates, fallback []string, project string) (key string, step Step) {
	if k := cmp.Or(NamedRepo(c, candidates), NamedRepo(c, fallback), lineKey(c.Description)); k != "" {
		return k, Named
	}
	if len(candidates) == 1 {
		return candidates[0], One
	}
	if len(candidates) == 0 && project != "" {
		return project, Project
	}
	if k := only(candidates, []string{project}); k != "" {
		return k, Project
	}
	return "", ""
}

// repoLine is a line "Repo: <owner>/<repo>" in a description.
var repoLine = regexp.MustCompile("(?mi)^[ \t]*Repo:[ \t]*`?([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)`?[ \t]*$")

const labelPrefix = "repo:"

// NamedRepo is the one candidate that the Issue's Repo lines and repo:<name>
// labels name, or "". A label names a Repo by its key or by its repo name.
func NamedRepo(c Clues, candidates []string) string {
	names := lineNames(c.Description)
	for _, l := range c.Labels {
		if len(l) > len(labelPrefix) && strings.EqualFold(l[:len(labelPrefix)], labelPrefix) {
			names = append(names, strings.TrimSpace(l[len(labelPrefix):]))
		}
	}
	return only(candidates, names)
}

// lineNames are the keys that the Repo lines of the description name. Only a
// line that starts with "repo:", in any case and after blanks, can match
// repoLine, so the regular expression skips every other line. The Board
// reads each row's description at each repaint (PROD-BOARD-017).
func lineNames(description string) []string {
	var names []string
	for line := range strings.Lines(description) {
		if t := strings.TrimLeft(line, " \t"); len(t) >= 5 && strings.EqualFold(t[:5], "repo:") {
			if m := repoLine.FindStringSubmatch(line); m != nil {
				names = append(names, m[1])
			}
		}
	}
	return names
}

// lineKey is the one key, in any case, that the Repo lines of the
// description name, or "".
func lineKey(description string) string {
	key := ""
	for _, n := range lineNames(description) {
		switch {
		case key == "":
			key = n
		case !strings.EqualFold(n, key):
			return ""
		}
	}
	return key
}

var githubURL = regexp.MustCompile(`(?i)https?://(?:www\.)?github\.com/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)`)

// links are the owner/repo keys of the GitHub URLs in the description and
// in the attachments.
func links(c Clues) []string {
	var keys []string
	for _, text := range append([]string{c.Description}, c.Links...) {
		for _, m := range githubURL.FindAllStringSubmatch(text, -1) {
			keys = append(keys, m[1]+"/"+strings.TrimSuffix(m[2], ".git"))
		}
	}
	return keys
}

// only is the one candidate that the names match, or "". A name with a slash
// matches a key, and a name without one matches the repo part of a key.
// Case is ignored.
func only(candidates, names []string) string {
	found := ""
	for _, c := range candidates {
		_, repo, _ := strings.Cut(c, "/")
		for _, n := range names {
			if strings.EqualFold(n, c) || !strings.Contains(n, "/") && n != "" && strings.EqualFold(n, repo) {
				if found != "" {
					return ""
				}
				found = c
				break
			}
		}
	}
	return found
}

// WithRepoLine is the description with one Repo line, for the key, at its
// end. It drops each Repo line that the description had.
func WithRepoLine(description, key string) string {
	d := strings.TrimRight(repoLine.ReplaceAllString(description, ""), " \t\n")
	if d == "" {
		return "Repo: " + key
	}
	return d + "\n\nRepo: " + key
}
