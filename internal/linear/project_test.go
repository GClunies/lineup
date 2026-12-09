package linear

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func billing(urlKey, slug string) map[string]any {
	return map[string]any{
		"id": "p-" + slug, "slugId": slug, "name": "Billing", "url": "https://linear.app/" + urlKey + "/project/billing-" + slug,
		"content": "## Goal\nBill once.",
		"teams":   map[string]any{"nodes": []any{map[string]any{"key": "ENG"}, map[string]any{"key": "WEB"}}},
		"issues": map[string]any{"nodes": []any{
			// Linear sends the newest Issue first.
			map[string]any{"identifier": "WEB-2", "state": map[string]any{"type": "backlog"}, "inverseRelations": map[string]any{"nodes": []any{
				map[string]any{"type": "blocks", "issue": map[string]any{"identifier": "ENG-1", "state": map[string]any{"type": "started"}}},
				map[string]any{"type": "related", "issue": map[string]any{"identifier": "ENG-5", "state": map[string]any{"type": "started"}}},
			}}},
			map[string]any{"identifier": "ENG-1", "state": map[string]any{"type": "started"}, "inverseRelations": map[string]any{"nodes": []any{}}},
		}, "pageInfo": map[string]any{"hasNextPage": false}},
	}
}

// named is the reply to a name query, which reads no Issues.
func named(ps ...map[string]any) map[string]any {
	var nodes []any
	for _, p := range ps {
		nodes = append(nodes, map[string]any{"id": p["id"], "slugId": p["slugId"], "name": p["name"], "url": p["url"]})
	}
	return data(map[string]any{"projects": map[string]any{"nodes": nodes}})
}

// A Project read gives the overview, the team keys, and the Issues, the
// oldest first, each with its state and its blockers. It asks Linear for no
// milestone and no sub-issue (PROD-PROJ-001, PROD-PROJ-007). A name query
// reads no Issues, so the match is read again by its ID.
func TestFindProjectByNameReadsTheOverviewTeamsAndIssues(t *testing.T) {
	signedIn(t)
	var reqs []request
	p0 := billing("acme", "3f2a1b9c8d7e")
	fakeLinear(t, record(&reqs, reply(200, named(p0))), record(&reqs, reply(200, data(map[string]any{"project": p0}))))
	ws, p, err := FindProject(context.Background(), []Workspace{acme}, "billing")
	if err != nil {
		t.Fatal(err)
	}
	want := []ProjectIssue{
		{Identifier: "ENG-1", State: "started"},
		{Identifier: "WEB-2", State: "backlog", BlockedBy: []Blocker{{Identifier: "ENG-1", State: "started"}}},
	}
	if ws != acme || p.ID != "p-3f2a1b9c8d7e" || p.Name != "Billing" || p.Content != "## Goal\nBill once." ||
		!slices.Equal(p.TeamKeys, []string{"ENG", "WEB"}) || !reflect.DeepEqual(p.Issues, want) {
		t.Fatalf("got %+v in %+v", p, ws)
	}
	if len(reqs) != 2 || reqs[0].Variables["name"] != "billing" || !strings.Contains(reqs[0].Query, "eqIgnoreCase") ||
		strings.Contains(reqs[0].Query, "issues") || reqs[1].Variables["id"] != "p-3f2a1b9c8d7e" {
		t.Errorf("requests %+v, want a name query with case ignored and no Issues, then a read by the ID", reqs)
	}
	for _, r := range reqs {
		for _, word := range []string{"milestone", "parent", "children"} {
			if strings.Contains(strings.ToLower(r.Query), word) {
				t.Errorf("the query reads %s: %s", word, r.Query)
			}
		}
	}
}

// A run must see each Issue of its Project, so a Project with more Issues
// than one read takes is an error.
func TestAProjectWithMoreIssuesThanOneReadFails(t *testing.T) {
	signedIn(t)
	p0 := billing("acme", "3f2a1b9c8d7e")
	p0["issues"].(map[string]any)["pageInfo"] = map[string]any{"hasNextPage": true}
	fakeLinear(t, reply(200, data(map[string]any{"project": p0})))
	if _, err := NewClient(acme).Project(context.Background(), "3f2a1b9c8d7e"); err == nil || !strings.Contains(err.Error(), "more than 100 Issues") {
		t.Fatalf("err = %v, want more than 100 Issues", err)
	}
}

// statuses is the reply that lists the Project statuses of a workspace.
func statuses(ss ...map[string]any) map[string]any {
	return data(map[string]any{"organization": map[string]any{"projectStatuses": ss}})
}

func status(id, typ, created string) map[string]any {
	return map[string]any{"id": id, "type": typ, "createdAt": created}
}

// PROD-PROJ-014: the close of a Lead in Project done sets the status of the
// type completed that the workspace had first. A later one, such as Will
// Not Do, is no completion of the work.
func TestCompleteProjectSetsTheOldestCompletedStatus(t *testing.T) {
	signedIn(t)
	var reqs []request
	fakeLinear(t,
		record(&reqs, reply(200, statuses(
			status("s-started", "started", "2024-01-26T19:40:06.150Z"),
			status("s-wont", "completed", "2026-10-22T11:54:41.069Z"),
			status("s-done", "completed", "2025-02-25T21:38:13.962Z"),
			status("s-canceled", "canceled", "2024-01-26T19:40:06.150Z"),
		))),
		record(&reqs, reply(200, data(map[string]any{"projectUpdate": map[string]any{"success": true}}))),
	)
	if err := NewClient(acme).CompleteProject(context.Background(), "p-billing"); err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 || !strings.Contains(reqs[1].Query, "projectUpdate") || reqs[1].Variables["id"] != "p-billing" ||
		!reflect.DeepEqual(reqs[1].Variables["input"], map[string]any{"statusId": "s-done"}) {
		t.Fatalf("requests %+v, want projectUpdate of p-billing with statusId s-done", reqs)
	}
}

func TestCompleteProjectFailsWithNoCompletedStatusOrARefusal(t *testing.T) {
	signedIn(t)
	fakeLinear(t,
		reply(200, statuses(status("s-started", "started", "2024-01-26T19:40:06.150Z"))),
		reply(200, statuses(status("s-done", "completed", "2024-01-26T19:40:06.150Z"))),
		reply(200, data(map[string]any{"projectUpdate": map[string]any{"success": false}})),
	)
	if err := NewClient(acme).CompleteProject(context.Background(), "p-billing"); err == nil || !strings.Contains(err.Error(), "no Project status of the type completed") {
		t.Errorf("no completed status: err = %v", err)
	}
	if err := NewClient(acme).CompleteProject(context.Background(), "p-billing"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("a refusal: err = %v", err)
	}
}

// A new Project belongs to the team, with the name and no Issues
// (PROD-PROJ-023).
func TestCreateProjectCreatesAnEmptyProjectOfTheTeam(t *testing.T) {
	signedIn(t)
	var reqs []request
	fakeLinear(t, record(&reqs, reply(200, data(map[string]any{"projectCreate": map[string]any{"success": true, "project": map[string]any{
		"id": "p-search", "slugId": "4b5c6d7e8f90", "name": "Search", "url": "https://linear.app/acme/project/search-4b5c6d7e8f90",
		"teams": map[string]any{"nodes": []any{map[string]any{"key": "ENG"}}},
	}}}))))
	p, err := NewClient(acme).CreateProject(context.Background(), "Search", "team-eng")
	if err != nil {
		t.Fatal(err)
	}
	want := ProjectDetail{ID: "p-search", SlugID: "4b5c6d7e8f90", Name: "Search", URL: "https://linear.app/acme/project/search-4b5c6d7e8f90", TeamKeys: []string{"ENG"}}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("Project = %+v, want %+v", p, want)
	}
	if len(reqs) != 1 || !strings.Contains(reqs[0].Query, "projectCreate") ||
		!reflect.DeepEqual(reqs[0].Variables["input"], map[string]any{"name": "Search", "teamIds": []any{"team-eng"}}) {
		t.Errorf("requests %+v, want one projectCreate of Search in team-eng", reqs)
	}
}

func TestCreateProjectReportsARefusal(t *testing.T) {
	signedIn(t)
	fakeLinear(t, reply(200, data(map[string]any{"projectCreate": map[string]any{"success": false}})))
	if _, err := NewClient(acme).CreateProject(context.Background(), "Search", "team-eng"); err == nil || !strings.Contains(err.Error(), "didn't create") {
		t.Fatalf("err = %v, want a refusal", err)
	}
}

func TestFindProjectByURLAsksTheWorkspaceOfTheURL(t *testing.T) {
	signedIn(t)
	var reqs []request
	fakeLinear(t, record(&reqs, reply(200, data(map[string]any{"project": billing("globex", "3f2a1b9c8d7e")}))))
	ws, p, err := FindProject(context.Background(), []Workspace{acme, globex}, "https://linear.app/globex/project/billing-3f2a1b9c8d7e/overview")
	if err != nil || ws != globex || p.SlugID != "3f2a1b9c8d7e" {
		t.Fatalf("got %+v in %+v, %v", p, ws, err)
	}
	if len(reqs) != 1 || reqs[0].Variables["id"] != "3f2a1b9c8d7e" {
		t.Fatalf("requests %+v, want one read by the slug ID", reqs)
	}
}

// The Scheduler reads a Lead's Project again by its ID, which names no
// workspace, so each workspace gets a try.
func TestFindProjectByIDTriesEachWorkspace(t *testing.T) {
	signedIn(t)
	id := "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	fakeLinear(t,
		reply(200, map[string]any{"errors": []any{map[string]any{"message": "Entity not found: Project"}}}),
		reply(200, data(map[string]any{"project": billing("globex", "3f2a1b9c8d7e")})),
	)
	ws, p, err := FindProject(context.Background(), []Workspace{acme, globex}, id)
	if err != nil || ws != globex || p.Name != "Billing" {
		t.Fatalf("got %+v in %+v, %v", p, ws, err)
	}
}

func TestFindProjectNamesEachProjectOfAnAmbiguousName(t *testing.T) {
	signedIn(t)
	fakeLinear(t, reply(200, named(billing("acme", "aaaaaaaaaaaa"))), reply(200, named(billing("globex", "bbbbbbbbbbbb"))))
	_, _, err := FindProject(context.Background(), []Workspace{acme, globex}, "Billing")
	if err == nil || !strings.Contains(err.Error(), "https://linear.app/acme/project/billing-aaaaaaaaaaaa") ||
		!strings.Contains(err.Error(), "https://linear.app/globex/project/billing-bbbbbbbbbbbb") {
		t.Fatalf("err = %v, want both URLs", err)
	}
}

// A missing name is no match, and no workspace is no sign-in, so that a
// Project ref with no Kind can ask another Tracker (ARCH-TRACK-007). An
// unknown workspace is neither.
func TestFindProjectFailsForAMissingNameAndAnUnknownWorkspace(t *testing.T) {
	signedIn(t)
	fakeLinear(t, reply(200, data(map[string]any{"projects": map[string]any{"nodes": []any{}}})))
	if _, _, err := FindProject(context.Background(), []Workspace{acme}, "Billing"); !errors.Is(err, ErrNoProject) || !strings.Contains(err.Error(), `no Linear Project is named "Billing"`) {
		t.Errorf("a missing name: err = %v", err)
	}
	if _, _, err := FindProject(context.Background(), []Workspace{acme}, "https://linear.app/globex/project/billing-3f2a1b9c8d7e"); err == nil || errors.Is(err, ErrNoProject) || errors.Is(err, ErrNotSignedIn) || !strings.Contains(err.Error(), "lineup login globex") {
		t.Errorf("an unknown workspace: err = %v", err)
	}
	if _, _, err := FindProject(context.Background(), nil, "Billing"); !errors.Is(err, ErrNotSignedIn) || !strings.Contains(err.Error(), "lineup login") {
		t.Errorf("no workspace: err = %v", err)
	}
}

func TestParseProjectURL(t *testing.T) {
	for ref, want := range map[string][2]string{
		"https://linear.app/acme/project/billing-3f2a1b9c8d7e":          {"acme", "3f2a1b9c8d7e"},
		"https://linear.app/acme/project/billing-3f2a1b9c8d7e/overview": {"acme", "3f2a1b9c8d7e"},
		"https://linear.app/acme/project/3f2a1b9c8d7e":                  {"acme", "3f2a1b9c8d7e"},
	} {
		if key, slug, ok := ParseProjectURL(ref); !ok || key != want[0] || slug != want[1] {
			t.Errorf("%s: %q %q %v, want %q", ref, key, slug, ok, want)
		}
	}
	for _, ref := range []string{"Billing", "https://linear.app/acme/issue/ENG-1/fix", "https://example.com/acme/project/billing-3f2a1b9c8d7e"} {
		if _, _, ok := ParseProjectURL(ref); ok {
			t.Errorf("%s reads as a Project URL", ref)
		}
	}
}
