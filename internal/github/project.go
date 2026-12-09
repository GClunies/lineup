package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// ProjectRef is a GitHub Project as its URL names it, such as
// https://github.com/users/octo/projects/3. Org is true for the Project of an
// organization, under /orgs/.
type ProjectRef struct {
	Owner  string
	Org    bool
	Number int
}

// ParseProjectURL reads a GitHub Project URL. A path after the number, such
// as /views/1, is allowed. ok is false for any other text.
func ParseProjectURL(s string) (ref ProjectRef, ok bool) {
	u, err := url.Parse(s)
	if err != nil || !strings.EqualFold(u.Host, "github.com") {
		return ProjectRef{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 || parts[0] != "users" && parts[0] != "orgs" || parts[1] == "" || parts[2] != "projects" {
		return ProjectRef{}, false
	}
	n, err := strconv.Atoi(parts[3])
	if err != nil || n < 1 {
		return ProjectRef{}, false
	}
	return ProjectRef{Owner: parts[1], Org: parts[0] == "orgs", Number: n}, true
}

// IsProjectID reports whether s is the node ID of a GitHub Project, such as
// PVT_kwHOAbpLvs4BVl8T.
func IsProjectID(s string) bool { return len(s) > len("PVT_") && strings.HasPrefix(s, "PVT_") }

// Project is a GitHub Project with its readme, which holds the Brief, and
// its Issues. lineup reads no iteration and no sub-issue of it
// (PROD-PROJ-001, PROD-PROJ-003).
type Project struct {
	// ID is the node ID of the Project.
	ID, Title, URL, Readme string
	// Repos are the owner/name of each repository that links to the Project
	// or holds one of its Issues, sorted.
	Repos []string
	// Issues are the Issues of the Project, in the order of its items. A
	// draft Issue and a pull request are no Issue.
	Issues []ProjectIssue
}

// ProjectIssue is an Issue of a Project, with the Issues that its native
// blocked-by links name, in any repository. GitHub's first 50 links are read.
type ProjectIssue struct {
	Dependency
	BlockedBy []Dependency
}

// Dependency is an Issue by its ID, owner/name#number, and its state: OPEN
// or CLOSED. Reason is why a closed Issue closed: COMPLETED, NOT_PLANNED, or
// DUPLICATE.
type Dependency struct {
	ID, State, Reason string
}

// ErrNoProject is the error of a ref that names no GitHub Project.
var ErrNoProject = errors.New("no GitHub Project")

// projectItems is the most items that a Project read takes. A Project with
// more is an error, so that a run never misses an Issue.
const projectItems = 100

var projectFields = fmt.Sprintf(`
fragment P on ProjectV2 {
  id title url readme
  repositories(first: 50) { nodes { nameWithOwner } }
  items(first: %d) {
    pageInfo { hasNextPage }
    nodes { content { __typename ... on Issue { ...I blockedBy(first: 50) { nodes { ...I } } } } }
  }
}
fragment I on Issue { number state stateReason repository { nameWithOwner } }`, projectItems)

type issueWire struct {
	Number      int    `json:"number"`
	State       string `json:"state"`
	StateReason string `json:"stateReason"`
	Repository  struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
}

func (w issueWire) dependency() Dependency {
	return Dependency{ID: w.Repository.NameWithOwner + "#" + strconv.Itoa(w.Number), State: w.State, Reason: w.StateReason}
}

type projectWire struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	Readme       string `json:"readme"`
	Repositories struct {
		Nodes []struct {
			NameWithOwner string `json:"nameWithOwner"`
		} `json:"nodes"`
	} `json:"repositories"`
	Items struct {
		PageInfo struct {
			HasNextPage bool `json:"hasNextPage"`
		} `json:"pageInfo"`
		Nodes []struct {
			Content *struct {
				Typename string `json:"__typename"`
				issueWire
				BlockedBy struct {
					Nodes []issueWire `json:"nodes"`
				} `json:"blockedBy"`
			} `json:"content"`
		} `json:"nodes"`
	} `json:"items"`
}

func (w projectWire) project() (Project, error) {
	if w.Items.PageInfo.HasNextPage {
		return Project{}, fmt.Errorf("the GitHub Project %s has more than %d items, and lineup reads at most %d", w.Title, projectItems, projectItems)
	}
	p := Project{ID: w.ID, Title: w.Title, URL: w.URL, Readme: w.Readme}
	for _, r := range w.Repositories.Nodes {
		p.Repos = append(p.Repos, r.NameWithOwner)
	}
	for _, item := range w.Items.Nodes {
		c := item.Content
		if c == nil || c.Typename != "Issue" {
			continue
		}
		is := ProjectIssue{Dependency: c.dependency()}
		for _, b := range c.BlockedBy.Nodes {
			is.BlockedBy = append(is.BlockedBy, b.dependency())
		}
		p.Issues = append(p.Issues, is)
		p.Repos = append(p.Repos, c.Repository.NameWithOwner)
	}
	slices.Sort(p.Repos)
	p.Repos = slices.Compact(p.Repos)
	return p, nil
}

// Project reads the Project that ref names: its URL, its node ID, or its
// title among the user's own Projects, with case ignored. A title that more
// than one Project has is an error that lists them. The Project of an
// organization takes its URL.
func (c *Client) Project(ctx context.Context, ref string) (Project, error) {
	if r, ok := ParseProjectURL(ref); ok {
		owner := "user"
		if r.Org {
			owner = "organization"
		}
		q := "query($login: String!, $n: Int!) { owner: " + owner + "(login: $login) { project: projectV2(number: $n) { ...P } } }" + projectFields
		return c.readProject(ctx, ref, q, "-f", "login="+r.Owner, "-F", "n="+strconv.Itoa(r.Number))
	}
	if IsProjectID(ref) {
		return c.readProject(ctx, ref, "query($id: ID!) { project: node(id: $id) { ...P } }"+projectFields, "-f", "id="+ref)
	}
	out, err := c.run(ctx, "api", "graphql", "-f", "query=query($name: String!) { viewer { projectsV2(first: 20, query: $name) { nodes { id title url } } } }", "-f", "name="+ref)
	if err != nil {
		return Project{}, err
	}
	var resp struct {
		Data struct {
			Viewer struct {
				ProjectsV2 struct {
					Nodes []projectWire `json:"nodes"`
				} `json:"projectsV2"`
			} `json:"viewer"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return Project{}, fmt.Errorf("parse GraphQL response: %w", err)
	}
	// The search also gives Projects whose title only holds the words.
	found := slices.DeleteFunc(resp.Data.Viewer.ProjectsV2.Nodes, func(p projectWire) bool { return !strings.EqualFold(p.Title, ref) })
	switch len(found) {
	case 0:
		return Project{}, fmt.Errorf("%w of yours is named %q: for the Project of an organization, pass its URL", ErrNoProject, ref)
	case 1:
		return c.Project(ctx, found[0].ID)
	}
	urls := make([]string, len(found))
	for i, p := range found {
		urls[i] = p.URL
	}
	return Project{}, fmt.Errorf("%d GitHub Projects are named %q, so pass the URL of one: %s", len(found), ref, strings.Join(urls, ", "))
}

// readProject runs the query q, whose data holds the Project as project or
// as owner.project.
func (c *Client) readProject(ctx context.Context, ref, q string, vars ...string) (Project, error) {
	out, err := c.run(ctx, append([]string{"api", "graphql", "-f", "query=" + q}, vars...)...)
	if err != nil {
		return Project{}, err
	}
	var resp struct {
		Data struct {
			Owner *struct {
				Project *projectWire `json:"project"`
			} `json:"owner"`
			Project *projectWire `json:"project"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return Project{}, fmt.Errorf("parse GraphQL response: %w", err)
	}
	w := resp.Data.Project
	if o := resp.Data.Owner; o != nil {
		w = o.Project
	}
	if w == nil || w.ID == "" {
		return Project{}, fmt.Errorf("%w: %s", ErrNoProject, ref)
	}
	return w.project()
}

// CreateProject creates an empty Project of the user's own account with the
// title, and links it to the repository owner/name (PROD-PROJ-023).
func (c *Client) CreateProject(ctx context.Context, title, repo string) (Project, error) {
	owner, name, _ := strings.Cut(repo, "/")
	out, err := c.run(ctx, "api", "graphql",
		"-f", "query=query($owner: String!, $name: String!) { viewer { id } repository(owner: $owner, name: $name) { id } }",
		"-f", "owner="+owner, "-f", "name="+name)
	if err != nil {
		return Project{}, err
	}
	var ids struct {
		Data struct {
			Viewer, Repository struct {
				ID string `json:"id"`
			}
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &ids); err != nil {
		return Project{}, fmt.Errorf("parse GraphQL response: %w", err)
	}
	out, err = c.run(ctx, "api", "graphql",
		"-f", "query=mutation($owner: ID!, $title: String!, $repo: ID) { createProjectV2(input: {ownerId: $owner, title: $title, repositoryId: $repo}) { projectV2 { id title url } } }",
		"-f", "owner="+ids.Data.Viewer.ID, "-f", "title="+title, "-f", "repo="+ids.Data.Repository.ID)
	if err != nil {
		return Project{}, err
	}
	var res struct {
		Data struct {
			CreateProjectV2 struct {
				ProjectV2 projectWire `json:"projectV2"`
			} `json:"createProjectV2"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return Project{}, fmt.Errorf("parse GraphQL response: %w", err)
	}
	w := res.Data.CreateProjectV2.ProjectV2
	return Project{ID: w.ID, Title: w.Title, URL: w.URL, Repos: []string{repo}}, nil
}

// CloseProject closes the Project, which marks it completed (PROD-PROJ-014).
func (c *Client) CloseProject(ctx context.Context, id string) error {
	_, err := c.run(ctx, "api", "graphql",
		"-f", "query=mutation($id: ID!) { updateProjectV2(input: { projectId: $id, closed: true }) { projectV2 { closed } } }",
		"-f", "id="+id)
	return err
}

// scopeHint is the command that gives gh the project scope, which a GitHub
// Project needs (PROD-PROJ-004).
const scopeHint = "run `gh auth refresh -s project`"

// ProjectScope reports nil when gh holds the project scope. Else, and when
// it cannot read the scopes, its error ends with the command that adds the
// scope (PROD-PROJ-004).
func (c *Client) ProjectScope(ctx context.Context) error {
	out, err := c.run(ctx, "api", "-i", "user")
	if err != nil {
		return fmt.Errorf("read the scopes of gh (%w). GitHub Projects need the project scope: %s", err, scopeHint)
	}
	if !slices.Contains(scopes(out), "project") {
		return errors.New("gh lacks the project scope, which GitHub Projects need: " + scopeHint)
	}
	return nil
}

// scopes reads the X-OAuth-Scopes header from the output of gh api -i,
// which starts with the status line and the headers.
func scopes(out []byte) []string {
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(name), "X-OAuth-Scopes") {
			var out []string
			for _, s := range strings.Split(value, ",") {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
			return out
		}
	}
	return nil
}
