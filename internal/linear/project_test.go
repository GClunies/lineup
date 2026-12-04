package linear

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func billing(urlKey, slug string) map[string]any {
	return map[string]any{
		"id": "p-" + slug, "slugId": slug, "name": "Billing", "url": "https://linear.app/" + urlKey + "/project/billing-" + slug,
		"content": "## Goal\nBill once.",
		"teams":   map[string]any{"nodes": []any{map[string]any{"key": "ENG"}, map[string]any{"key": "WEB"}}},
		"issues":  map[string]any{"nodes": []any{map[string]any{"identifier": "ENG-1"}, map[string]any{"identifier": "WEB-2"}}},
	}
}

// A Project read gives the overview, the team keys, and the Issues, and it
// asks Linear for no milestone and no sub-issue (PROD-PROJ-001).
func TestFindProjectByNameReadsTheOverviewTeamsAndIssues(t *testing.T) {
	signedIn(t)
	var reqs []request
	fakeLinear(t, record(&reqs, reply(200, data(map[string]any{"projects": map[string]any{"nodes": []any{billing("acme", "3f2a1b9c8d7e")}}}))))
	ws, p, err := FindProject(context.Background(), []Workspace{acme}, "billing")
	if err != nil {
		t.Fatal(err)
	}
	if ws != acme || p.ID != "p-3f2a1b9c8d7e" || p.Name != "Billing" || p.Content != "## Goal\nBill once." ||
		!slices.Equal(p.TeamKeys, []string{"ENG", "WEB"}) || !slices.Equal(p.Issues, []string{"ENG-1", "WEB-2"}) {
		t.Fatalf("got %+v in %+v", p, ws)
	}
	q := reqs[0].Query
	if reqs[0].Variables["name"] != "billing" || !strings.Contains(q, "eqIgnoreCase") {
		t.Errorf("the request %+v does not match the name with case ignored", reqs[0])
	}
	for _, word := range []string{"milestone", "parent", "children"} {
		if strings.Contains(strings.ToLower(q), word) {
			t.Errorf("the query reads %s: %s", word, q)
		}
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
	fakeLinear(t,
		reply(200, data(map[string]any{"projects": map[string]any{"nodes": []any{billing("acme", "aaaaaaaaaaaa")}}})),
		reply(200, data(map[string]any{"projects": map[string]any{"nodes": []any{billing("globex", "bbbbbbbbbbbb")}}})),
	)
	_, _, err := FindProject(context.Background(), []Workspace{acme, globex}, "Billing")
	if err == nil || !strings.Contains(err.Error(), "https://linear.app/acme/project/billing-aaaaaaaaaaaa") ||
		!strings.Contains(err.Error(), "https://linear.app/globex/project/billing-bbbbbbbbbbbb") {
		t.Fatalf("err = %v, want both URLs", err)
	}
}

func TestFindProjectFailsForAMissingNameAndAnUnknownWorkspace(t *testing.T) {
	signedIn(t)
	fakeLinear(t, reply(200, data(map[string]any{"projects": map[string]any{"nodes": []any{}}})))
	if _, _, err := FindProject(context.Background(), []Workspace{acme}, "Billing"); err == nil || !strings.Contains(err.Error(), `no Linear Project is named "Billing"`) {
		t.Errorf("a missing name: err = %v", err)
	}
	if _, _, err := FindProject(context.Background(), []Workspace{acme}, "https://linear.app/globex/project/billing-3f2a1b9c8d7e"); err == nil || !strings.Contains(err.Error(), "lineup login globex") {
		t.Errorf("an unknown workspace: err = %v", err)
	}
	if _, _, err := FindProject(context.Background(), nil, "Billing"); err == nil || !strings.Contains(err.Error(), "lineup login") {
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
