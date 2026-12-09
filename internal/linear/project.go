package linear

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ProjectDetail is a Project as a Lead and its run need it: its overview,
// which holds the Brief, its teams, and its Issues. lineup reads no milestone
// and no sub-issue of it (PROD-PROJ-001).
type ProjectDetail struct {
	ID     string
	SlugID string
	Name   string
	URL    string
	// Content is the overview of the Project, as Markdown.
	Content  string
	TeamKeys []string
	// Issues are the Issues of the Project, the oldest first.
	Issues []ProjectIssue
}

// ProjectIssue is an Issue of a Project. State is the type of its workflow
// state: triage, backlog, unstarted, started, completed, canceled, or
// duplicate.
type ProjectIssue struct {
	Identifier string
	State      string
	// BlockedBy are the Issues that block it through a "blocks" relation, in
	// any Project. Linear's first 20 relations are read.
	BlockedBy []Blocker
}

// Blocker is an Issue that blocks another, with the type of its state.
type Blocker struct {
	Identifier string
	State      string
}

// ErrNoProject is the error of a ref that names no Linear Project.
var ErrNoProject = errors.New("no Linear Project")

// projectIssues is the most Issues that a Project read takes. A Project
// with more is an error, so that a run never misses an Issue. Linear refuses
// a query whose complexity passes 10000, and 100 Issues with 20 relations
// each cost about 7000.
const projectIssues = 100

var projectDetailFields = fmt.Sprintf(`
fragment ProjectDetailFields on Project {
  id slugId name url content
  teams(first: 50) { nodes { key } }
  issues(first: %d) {
    nodes {
      identifier state { type }
      inverseRelations(first: 20) { nodes { type issue { identifier state { type } } } }
    }
    pageInfo { hasNextPage }
  }
}`, projectIssues)

type projectDetailWire struct {
	ID      string `json:"id"`
	SlugID  string `json:"slugId"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Content string `json:"content"`
	Teams   struct {
		Nodes []struct {
			Key string `json:"key"`
		} `json:"nodes"`
	} `json:"teams"`
	Issues struct {
		Nodes []struct {
			Identifier       string `json:"identifier"`
			State            State  `json:"state"`
			InverseRelations struct {
				Nodes []struct {
					Type  string `json:"type"`
					Issue struct {
						Identifier string `json:"identifier"`
						State      State  `json:"state"`
					} `json:"issue"`
				} `json:"nodes"`
			} `json:"inverseRelations"`
		} `json:"nodes"`
		PageInfo struct {
			HasNextPage bool `json:"hasNextPage"`
		} `json:"pageInfo"`
	} `json:"issues"`
}

// detail reads the wire Project. Linear sends the newest Issue first, so
// detail turns the order around.
func (w projectDetailWire) detail() (ProjectDetail, error) {
	p := ProjectDetail{ID: w.ID, SlugID: w.SlugID, Name: w.Name, URL: w.URL, Content: w.Content}
	if w.Issues.PageInfo.HasNextPage {
		return ProjectDetail{}, fmt.Errorf("the Linear Project %s has more than %d Issues, and lineup reads at most %d", w.Name, projectIssues, projectIssues)
	}
	for _, t := range w.Teams.Nodes {
		p.TeamKeys = append(p.TeamKeys, t.Key)
	}
	for _, is := range slices.Backward(w.Issues.Nodes) {
		pi := ProjectIssue{Identifier: is.Identifier, State: is.State.Type}
		for _, r := range is.InverseRelations.Nodes {
			if r.Type == "blocks" {
				pi.BlockedBy = append(pi.BlockedBy, Blocker{Identifier: r.Issue.Identifier, State: r.Issue.State.Type})
			}
		}
		p.Issues = append(p.Issues, pi)
	}
	return p, nil
}

// Project reads one Project by its ID or by its slug ID, the end of its URL.
func (c *Client) Project(ctx context.Context, id string) (ProjectDetail, error) {
	var res struct {
		Project *projectDetailWire `json:"project"`
	}
	q := `query($id: String!) { project(id: $id) { ...ProjectDetailFields } }` + projectDetailFields
	if err := c.query(ctx, q, map[string]any{"id": id}, &res); err != nil {
		return ProjectDetail{}, err
	}
	if res.Project == nil {
		return ProjectDetail{}, fmt.Errorf("%w has the ID %s", ErrNoProject, id)
	}
	return res.Project.detail()
}

// CreateProject creates an empty Project of the team with the name
// (PROD-PROJ-023).
func (c *Client) CreateProject(ctx context.Context, name, teamID string) (ProjectDetail, error) {
	var res struct {
		ProjectCreate struct {
			Success bool               `json:"success"`
			Project *projectDetailWire `json:"project"`
		} `json:"projectCreate"`
	}
	q := `mutation($input: ProjectCreateInput!) { projectCreate(input: $input) { success project { id slugId name url teams { nodes { key } } } } }`
	if err := c.query(ctx, q, map[string]any{"input": map[string]any{"name": name, "teamIds": []string{teamID}}}, &res); err != nil {
		return ProjectDetail{}, err
	}
	if !res.ProjectCreate.Success || res.ProjectCreate.Project == nil {
		return ProjectDetail{}, errors.New("Linear didn't create the Project")
	}
	return res.ProjectCreate.Project.detail()
}

// ProjectsNamed lists the Projects whose name is name, with case ignored. It
// reads only their ID, name, and URL, because the Issues of 20 Projects cost
// more than Linear allows in one query.
func (c *Client) ProjectsNamed(ctx context.Context, name string) ([]ProjectDetail, error) {
	var res struct {
		Projects struct {
			Nodes []ProjectDetail `json:"nodes"`
		} `json:"projects"`
	}
	q := `query($name: String!) { projects(first: 20, filter: { name: { eqIgnoreCase: $name } }) { nodes { id slugId name url } } }`
	if err := c.query(ctx, q, map[string]any{"name": name}, &res); err != nil {
		return nil, err
	}
	return res.Projects.Nodes, nil
}

// CompleteProject marks the Project completed (PROD-PROJ-014). It sets the
// oldest Project status of the type completed, which is the one that Linear
// gives each workspace. A workspace can add more, such as Will Not Do, and
// their position does not rank them.
func (c *Client) CompleteProject(ctx context.Context, id string) error {
	var flow struct {
		Organization struct {
			ProjectStatuses []struct {
				ID        string    `json:"id"`
				Type      string    `json:"type"`
				CreatedAt time.Time `json:"createdAt"`
			} `json:"projectStatuses"`
		} `json:"organization"`
	}
	if err := c.query(ctx, `query { organization { projectStatuses { id type createdAt } } }`, nil, &flow); err != nil {
		return err
	}
	status, found := "", false
	var at time.Time
	for _, s := range flow.Organization.ProjectStatuses {
		if s.Type == "completed" && (!found || s.CreatedAt.Before(at)) {
			status, at, found = s.ID, s.CreatedAt, true
		}
	}
	if !found {
		return errors.New("the Linear workspace has no Project status of the type completed")
	}
	var res struct {
		ProjectUpdate struct {
			Success bool `json:"success"`
		} `json:"projectUpdate"`
	}
	q := `mutation($id: String!, $input: ProjectUpdateInput!) { projectUpdate(id: $id, input: $input) { success } }`
	if err := c.query(ctx, q, map[string]any{"id": id, "input": map[string]any{"statusId": status}}, &res); err != nil {
		return err
	}
	if !res.ProjectUpdate.Success {
		return errors.New("Linear refused the update of the Project")
	}
	return nil
}

// projectID is a Project's ID or its slug ID.
var projectID = regexp.MustCompile(`^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[0-9a-f]{12})$`)

// ParseProjectURL reads a Linear Project URL, such as
// https://linear.app/acme/project/billing-3f2a1b9c8d7e/overview, into the URL
// key of its workspace and its slug ID. ok is false for any other text.
func ParseProjectURL(ref string) (urlKey, slugID string, ok bool) {
	u, err := url.Parse(ref)
	if err != nil || u.Host != "linear.app" {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 3 || parts[1] != "project" || parts[2] == "" {
		return "", "", false
	}
	slug := parts[2]
	return parts[0], slug[strings.LastIndex(slug, "-")+1:], true
}

// FindProject finds the Project that ref names in one of the workspaces: by
// its URL, by its ID or slug ID, or by its name with case ignored. A name
// that more than one Project has is an error that lists them. With no
// workspace, the error wraps ErrNotSignedIn, and with no match, ErrNoProject.
func FindProject(ctx context.Context, wss []Workspace, ref string) (Workspace, ProjectDetail, error) {
	if len(wss) == 0 {
		return Workspace{}, ProjectDetail{}, fmt.Errorf("%w to Linear: run `lineup login`", ErrNotSignedIn)
	}
	if key, slug, ok := ParseProjectURL(ref); ok {
		for _, ws := range wss {
			if strings.EqualFold(ws.URLKey, key) {
				p, err := NewClient(ws).Project(ctx, slug)
				return ws, p, err
			}
		}
		return Workspace{}, ProjectDetail{}, fmt.Errorf("not signed in to the Linear workspace %s: run `lineup login %s`", key, key)
	}
	var errs []error
	if projectID.MatchString(ref) {
		for _, ws := range wss {
			p, err := NewClient(ws).Project(ctx, ref)
			if err == nil {
				return ws, p, nil
			}
			errs = append(errs, fmt.Errorf("%s: %w", ws.Name, err))
		}
		return Workspace{}, ProjectDetail{}, fmt.Errorf("project %s: %w", ref, errors.Join(errs...))
	}
	// A name query reads no Issues, so the one match is read again by its ID.
	type match struct {
		ws Workspace
		p  ProjectDetail
	}
	var found []match
	for _, ws := range wss {
		ps, err := NewClient(ws).ProjectsNamed(ctx, ref)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ws.Name, err))
			continue
		}
		for _, p := range ps {
			found = append(found, match{ws, p})
		}
	}
	switch {
	case len(found) == 1:
		p, err := NewClient(found[0].ws).Project(ctx, found[0].p.ID)
		return found[0].ws, p, err
	case len(found) > 1:
		urls := make([]string, len(found))
		for i, m := range found {
			urls[i] = m.p.URL
		}
		return Workspace{}, ProjectDetail{}, fmt.Errorf("%d Linear Projects are named %q, so pass the URL of one: %s", len(found), ref, strings.Join(urls, ", "))
	case len(errs) > 0:
		return Workspace{}, ProjectDetail{}, fmt.Errorf("project %q: %w", ref, errors.Join(errs...))
	}
	return Workspace{}, ProjectDetail{}, fmt.Errorf("%w is named %q", ErrNoProject, ref)
}
