package github

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// OwnIssue is one of the user's own open Issues.
type OwnIssue struct {
	Issue
	Assignees []string
	// Blockers are the Issues that the native blocked-by links of the
	// Issue name, in any repository, in the order that GitHub returns them.
	Blockers []Blocker
}

// Blocker is an Issue that blocks an OwnIssue. ID is owner/name#number.
// Open is false once GitHub reports the Issue closed.
type Blocker struct {
	ID   string
	Open bool
}

// ownLimit is the most Issues that each search reads.
const ownLimit = 200

const ownFields = "id,repository,number,title,body,url,state,labels,assignees,author,isPullRequest"

type ghUser struct {
	Login string `json:"login"`
}

type ghOwn struct {
	ghIssue
	// Node is the GraphQL node ID that the blocker read takes.
	Node       string `json:"id"`
	Repository struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
	Assignees     []ghUser `json:"assignees"`
	Author        *ghUser  `json:"author"`
	IsPullRequest bool     `json:"isPullRequest"`
}

// mine applies the rule for the user's own Issue: the user is an
// assignee, or the Issue has no assignee and the user opened it. A pull
// request is never an Issue.
func (g ghOwn) mine(login string) bool {
	if g.IsPullRequest {
		return false
	}
	if len(g.Assignees) == 0 {
		return g.Author != nil && strings.EqualFold(g.Author.Login, login)
	}
	return slices.ContainsFunc(g.Assignees, func(u ghUser) bool { return strings.EqualFold(u.Login, login) })
}

// OwnIssues lists the open Issues of the account login that are its own,
// in every repository, with their blockers. It runs two searches, one for
// the assigned Issues and one for the unassigned Issues that login opened,
// then one GraphQL call per 100 Issues for their native blocked-by links.
// A failed blocker read returns no Issues and the error, so that no Issue
// shows unblocked by mistake.
func (c *Client) OwnIssues(ctx context.Context, login string) ([]OwnIssue, error) {
	var own []OwnIssue
	var nodes []string
	seen := map[string]bool{}
	for _, filter := range [][]string{{"--assignee", login}, {"--author", login, "--no-assignee"}} {
		args := append([]string{"search", "issues", "--state", "open", "--limit", strconv.Itoa(ownLimit), "--json", ownFields}, filter...)
		out, err := c.run(ctx, args...)
		if err != nil {
			return nil, err
		}
		var found []ghOwn
		if err := json.Unmarshal(out, &found); err != nil {
			return nil, fmt.Errorf("gh search issues: %w", err)
		}
		for _, g := range found {
			is := OwnIssue{Issue: g.issue(g.Repository.NameWithOwner)}
			if !g.mine(login) || seen[is.ID()] {
				continue
			}
			seen[is.ID()] = true
			for _, a := range g.Assignees {
				is.Assignees = append(is.Assignees, a.Login)
			}
			own = append(own, is)
			nodes = append(nodes, g.Node)
		}
	}
	blockers, err := c.blockedBy(ctx, nodes)
	if err != nil {
		return nil, err
	}
	for i := range own {
		own[i].Blockers = blockers[nodes[i]]
	}
	return own, nil
}

// blockedByQuery reads the native blocked-by links of each Issue node.
const blockedByQuery = `query($ids: [ID!]!) {
  nodes(ids: $ids) {
    ... on Issue { id blockedBy(first: 100) { nodes { number state repository { nameWithOwner } } } }
  }
}`

// nodesLimit is the most IDs that one nodes(ids:) query takes.
const nodesLimit = 100

// blockedBy reads the blockers of each Issue node, by node ID, in the order
// that GitHub returns them. gh fails when a node does not resolve.
func (c *Client) blockedBy(ctx context.Context, nodes []string) (map[string][]Blocker, error) {
	blockers := map[string][]Blocker{}
	for chunk := range slices.Chunk(nodes, nodesLimit) {
		args := []string{"api", "graphql", "-f", "query=" + blockedByQuery}
		for _, id := range chunk {
			args = append(args, "-f", "ids[]="+id)
		}
		out, err := c.run(ctx, args...)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Data struct {
				Nodes []struct {
					ID        string `json:"id"`
					BlockedBy struct {
						Nodes []struct {
							Number     int    `json:"number"`
							State      string `json:"state"`
							Repository struct {
								NameWithOwner string `json:"nameWithOwner"`
							} `json:"repository"`
						} `json:"nodes"`
					} `json:"blockedBy"`
				} `json:"nodes"`
			} `json:"data"`
		}
		if err := json.Unmarshal(out, &resp); err != nil {
			return nil, fmt.Errorf("parse GraphQL response: %w", err)
		}
		for _, n := range resp.Data.Nodes {
			for _, b := range n.BlockedBy.Nodes {
				blockers[n.ID] = append(blockers[n.ID], Blocker{ID: b.Repository.NameWithOwner + "#" + strconv.Itoa(b.Number), Open: b.State == "OPEN"})
			}
		}
	}
	return blockers, nil
}
