package linear

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// ProjectDetail is a Project as a Lead needs it: its overview, which holds
// the Brief, its teams, and the identifiers of its Issues. lineup reads no
// milestone and no sub-issue of it (PROD-PROJ-001).
type ProjectDetail struct {
	ID     string
	SlugID string
	Name   string
	URL    string
	// Content is the overview of the Project, as Markdown.
	Content  string
	TeamKeys []string
	Issues   []string
}

const projectDetailFields = `
fragment ProjectDetailFields on Project {
  id slugId name url content
  teams(first: 50) { nodes { key } }
  issues(first: 250) { nodes { identifier } }
}`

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
			Identifier string `json:"identifier"`
		} `json:"nodes"`
	} `json:"issues"`
}

func (w projectDetailWire) detail() ProjectDetail {
	p := ProjectDetail{ID: w.ID, SlugID: w.SlugID, Name: w.Name, URL: w.URL, Content: w.Content}
	for _, t := range w.Teams.Nodes {
		p.TeamKeys = append(p.TeamKeys, t.Key)
	}
	for _, is := range w.Issues.Nodes {
		p.Issues = append(p.Issues, is.Identifier)
	}
	return p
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
		return ProjectDetail{}, fmt.Errorf("no Linear Project has the ID %s", id)
	}
	return res.Project.detail(), nil
}

// ProjectsNamed lists the Projects whose name is name, with case ignored.
func (c *Client) ProjectsNamed(ctx context.Context, name string) ([]ProjectDetail, error) {
	var res struct {
		Projects struct {
			Nodes []projectDetailWire `json:"nodes"`
		} `json:"projects"`
	}
	q := `query($name: String!) { projects(first: 20, filter: { name: { eqIgnoreCase: $name } }) { nodes { ...ProjectDetailFields } } }` + projectDetailFields
	if err := c.query(ctx, q, map[string]any{"name": name}, &res); err != nil {
		return nil, err
	}
	out := make([]ProjectDetail, len(res.Projects.Nodes))
	for i, w := range res.Projects.Nodes {
		out[i] = w.detail()
	}
	return out, nil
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
// that more than one Project has is an error that lists them.
func FindProject(ctx context.Context, wss []Workspace, ref string) (Workspace, ProjectDetail, error) {
	if len(wss) == 0 {
		return Workspace{}, ProjectDetail{}, errors.New("not signed in to Linear: run `lineup login`")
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
		return found[0].ws, found[0].p, nil
	case len(found) > 1:
		urls := make([]string, len(found))
		for i, m := range found {
			urls[i] = m.p.URL
		}
		return Workspace{}, ProjectDetail{}, fmt.Errorf("%d Linear Projects are named %q, so pass the URL of one: %s", len(found), ref, strings.Join(urls, ", "))
	case len(errs) > 0:
		return Workspace{}, ProjectDetail{}, fmt.Errorf("project %q: %w", ref, errors.Join(errs...))
	}
	return Workspace{}, ProjectDetail{}, fmt.Errorf("no Linear Project is named %q", ref)
}
