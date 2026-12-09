package github

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeProjectGH answers each gh call with the reply of the first case whose
// pattern matches its arguments, and logs the arguments of each call.
func fakeProjectGH(t *testing.T, cases ...[2]string) (*Client, func() []string) {
	t.Helper()
	dir := t.TempDir()
	bin, log := filepath.Join(dir, "gh"), filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" | tr '\\n' ' ' >> " + log + "\necho >> " + log + "\ncase \"$*\" in\n"
	for i, c := range cases {
		reply := filepath.Join(dir, "reply"+string(rune('a'+i)))
		if err := os.WriteFile(reply, []byte(c[1]), 0o600); err != nil {
			t.Fatal(err)
		}
		script += c[0] + ") cat " + reply + " ;;\n"
	}
	script += "*) echo \"unexpected: $*\" >&2; exit 1 ;;\nesac\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Client{Bin: bin}, func() []string {
		data, _ := os.ReadFile(log)
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		for i := range lines {
			lines[i] = strings.TrimSpace(lines[i])
		}
		return lines
	}
}

// billingProject holds an open Issue blocked by a completed one in another
// repository, an Issue closed as not planned, a draft Issue, a pull request,
// and an item that the user cannot read.
const billingProject = `{"id":"PVT_1","title":"Billing","url":"https://github.com/users/octo/projects/3","readme":"## Goal\nBill once.",
"repositories":{"nodes":[{"nameWithOwner":"acme/docs"},{"nameWithOwner":"acme/data"}]},
"items":{"pageInfo":{"hasNextPage":false},"nodes":[
{"content":{"__typename":"Issue","number":1,"state":"OPEN","stateReason":null,"repository":{"nameWithOwner":"acme/data"},
  "blockedBy":{"nodes":[{"number":7,"state":"CLOSED","stateReason":"COMPLETED","repository":{"nameWithOwner":"acme/web"}}]}}},
{"content":{"__typename":"DraftIssue"}},
{"content":{"__typename":"PullRequest"}},
{"content":null},
{"content":{"__typename":"Issue","number":2,"state":"CLOSED","stateReason":"NOT_PLANNED","repository":{"nameWithOwner":"acme/data"},
  "blockedBy":{"nodes":[]}}},
{"content":{"__typename":"Issue","number":7,"state":"CLOSED","stateReason":"COMPLETED","repository":{"nameWithOwner":"acme/web"},
  "blockedBy":{"nodes":[]}}}]}}`

var billing = Project{
	ID: "PVT_1", Title: "Billing", URL: "https://github.com/users/octo/projects/3", Readme: "## Goal\nBill once.",
	Repos: []string{"acme/data", "acme/docs", "acme/web"},
	Issues: []ProjectIssue{
		{Dependency{"acme/data#1", "OPEN", ""}, []Dependency{{"acme/web#7", "CLOSED", "COMPLETED"}}},
		{Dependency{"acme/data#2", "CLOSED", "NOT_PLANNED"}, nil},
		{Dependency{"acme/web#7", "CLOSED", "COMPLETED"}, nil},
	},
}

// A Project read keeps only the Issues of the Project, with their native
// blocked-by links, and its Repos are those of its links and its Issues
// (PROD-PROJ-001, PROD-PROJ-003).
func TestProjectReadsAProjectByItsURL(t *testing.T) {
	for _, c := range []struct{ url, owner string }{
		{"https://github.com/users/octo/projects/3", "user"},
		{"https://github.com/orgs/acme/projects/3/views/1", "organization"},
	} {
		gh, calls := fakeProjectGH(t, [2]string{"*" + c.owner + "\\(login:*", `{"data":{"owner":{"project":` + billingProject + `}}}`})
		p, err := gh.Project(context.Background(), c.url)
		if err != nil {
			t.Fatalf("%s: %v", c.url, err)
		}
		if !reflect.DeepEqual(p, billing) {
			t.Errorf("%s: Project\n%#v\nwant\n%#v", c.url, p, billing)
		}
		login, _ := ParseProjectURL(c.url)
		if got := calls(); len(got) != 1 || !strings.Contains(got[0], " -f login="+login.Owner+" -F n=3") {
			t.Errorf("%s: calls %q", c.url, got)
		}
	}
}

func TestProjectReadsAProjectByItsNodeID(t *testing.T) {
	gh, calls := fakeProjectGH(t, [2]string{"*node\\(id:*", `{"data":{"project":` + billingProject + `}}`})
	p, err := gh.Project(context.Background(), "PVT_1")
	if err != nil || !reflect.DeepEqual(p, billing) {
		t.Fatalf("Project = %#v, %v", p, err)
	}
	if got := calls(); len(got) != 1 || !strings.HasSuffix(got[0], " -f id=PVT_1") {
		t.Errorf("calls %q", got)
	}
	gh, _ = fakeProjectGH(t, [2]string{"*node\\(id:*", `{"data":{"project":{}}}`})
	if _, err := gh.Project(context.Background(), "PVT_9"); !errors.Is(err, ErrNoProject) {
		t.Errorf("a node that is no Project: err = %v", err)
	}
}

// A name finds the user's own Project of that title, with case ignored. The
// search also gives titles that only hold the name.
func TestProjectFindsAProjectByItsName(t *testing.T) {
	search := func(nodes string) [2]string {
		return [2]string{"*projectsV2*", `{"data":{"viewer":{"projectsV2":{"nodes":[` + nodes + `]}}}}`}
	}
	byID := [2]string{"*node\\(id:*", `{"data":{"project":` + billingProject + `}}`}
	one := `{"id":"PVT_1","title":"Billing","url":"https://github.com/users/octo/projects/3"},{"id":"PVT_2","title":"Billing v2","url":"https://github.com/users/octo/projects/4"}`
	gh, calls := fakeProjectGH(t, search(one), byID)
	p, err := gh.Project(context.Background(), "billing")
	if err != nil || !reflect.DeepEqual(p, billing) {
		t.Fatalf("Project = %#v, %v", p, err)
	}
	if got := calls(); len(got) != 2 || !strings.HasSuffix(got[0], " -f name=billing") || !strings.HasSuffix(got[1], " -f id=PVT_1") {
		t.Errorf("calls %q", got)
	}

	two := `{"id":"PVT_1","title":"Billing","url":"https://github.com/users/octo/projects/3"},{"id":"PVT_5","title":"BILLING","url":"https://github.com/users/octo/projects/5"}`
	gh, _ = fakeProjectGH(t, search(two), byID)
	_, err = gh.Project(context.Background(), "Billing")
	if err == nil || errors.Is(err, ErrNoProject) || !strings.Contains(err.Error(), "https://github.com/users/octo/projects/3, https://github.com/users/octo/projects/5") {
		t.Errorf("two Projects of the name: err = %v", err)
	}

	gh, _ = fakeProjectGH(t, search(`{"id":"PVT_2","title":"Billing v2","url":"https://github.com/users/octo/projects/4"}`))
	if _, err := gh.Project(context.Background(), "Billing"); !errors.Is(err, ErrNoProject) || !strings.Contains(err.Error(), "pass its URL") {
		t.Errorf("no Project of the name: err = %v", err)
	}
}

// A run must never miss an Issue, so a Project with more items than one read
// takes is an error.
func TestProjectRefusesAProjectWithMoreItemsThanOneRead(t *testing.T) {
	more := strings.Replace(billingProject, `"hasNextPage":false`, `"hasNextPage":true`, 1)
	gh, _ := fakeProjectGH(t, [2]string{"*node\\(id:*", `{"data":{"project":` + more + `}}`})
	if _, err := gh.Project(context.Background(), "PVT_1"); err == nil || !strings.Contains(err.Error(), "more than 100 items") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseProjectURL(t *testing.T) {
	for s, want := range map[string]ProjectRef{
		"https://github.com/users/octo/projects/3":         {Owner: "octo", Number: 3},
		"https://github.com/orgs/acme/projects/12/views/2": {Owner: "acme", Org: true, Number: 12},
	} {
		if got, ok := ParseProjectURL(s); !ok || got != want {
			t.Errorf("%s: %+v %v, want %+v", s, got, ok, want)
		}
	}
	for _, s := range []string{"Billing", "https://github.com/octo/repo/projects/3", "https://github.com/users/octo/projects/x",
		"https://github.com/users/octo/projects/0", "https://linear.app/acme/project/billing-3f2a1b9c8d7e", "PVT_1"} {
		if _, ok := ParseProjectURL(s); ok {
			t.Errorf("%s reads as a GitHub Project URL", s)
		}
	}
}

// The close in Project done closes the GitHub Project (PROD-PROJ-014).
func TestCloseProjectClosesTheProject(t *testing.T) {
	gh, calls := fakeProjectGH(t, [2]string{"*updateProjectV2*", `{"data":{"updateProjectV2":{"projectV2":{"closed":true}}}}`})
	if err := gh.CloseProject(context.Background(), "PVT_1"); err != nil {
		t.Fatal(err)
	}
	if got := calls(); len(got) != 1 || !strings.Contains(got[0], "closed: true") || !strings.HasSuffix(got[0], " -f id=PVT_1") {
		t.Errorf("calls %q", got)
	}
}

// A new Project belongs to the user's own account and links to the
// repository (PROD-PROJ-023).
func TestCreateProjectCreatesAProjectOfTheUserLinkedToTheRepository(t *testing.T) {
	gh, calls := fakeProjectGH(t,
		[2]string{"*createProjectV2*", `{"data":{"createProjectV2":{"projectV2":{"id":"PVT_9","title":"Search","url":"https://github.com/users/octo/projects/9"}}}}`},
		[2]string{"*viewer*repository*", `{"data":{"viewer":{"id":"U_octo"},"repository":{"id":"R_data"}}}`})
	p, err := gh.CreateProject(context.Background(), "Search", "acme/data")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Project{ID: "PVT_9", Title: "Search", URL: "https://github.com/users/octo/projects/9", Repos: []string{"acme/data"}}); !reflect.DeepEqual(p, want) {
		t.Errorf("Project = %+v, want %+v", p, want)
	}
	got := calls()
	if len(got) != 2 || !strings.HasSuffix(got[0], " -f owner=acme -f name=data") ||
		!strings.Contains(got[1], "createProjectV2(input: {ownerId: $owner, title: $title, repositoryId: $repo})") ||
		!strings.HasSuffix(got[1], " -f owner=U_octo -f title=Search -f repo=R_data") {
		t.Errorf("calls %q, want the IDs of the user and the repository, then the create with them", got)
	}
}

// A repository that GitHub does not have creates nothing.
func TestCreateProjectCreatesNothingForAMissingRepository(t *testing.T) {
	gh, calls := fakeProjectGH(t)
	if _, err := gh.CreateProject(context.Background(), "Search", "acme/gone"); err == nil {
		t.Fatal("want an error")
	}
	if got := calls(); len(got) != 1 || strings.Contains(got[0], "createProjectV2") {
		t.Errorf("calls %q, want only the read of the IDs", got)
	}
}

// lineup shapes a GitHub Project only when gh holds the project scope, and
// the error tells the user how to add it (PROD-PROJ-004).
func TestProjectScopeNeedsTheProjectScope(t *testing.T) {
	headers := func(scopes string) [2]string {
		return [2]string{"'api -i user'", "HTTP/2.0 200 OK\r\nContent-Type: application/json\r\nX-Oauth-Scopes: " + scopes + "\r\n\r\n{\"login\":\"octo\"}\n"}
	}
	gh, _ := fakeProjectGH(t, headers("gist, project, repo"))
	if err := gh.ProjectScope(context.Background()); err != nil {
		t.Errorf("with the project scope: %v", err)
	}
	for name, replies := range map[string][][2]string{
		"read:project only": {headers("gist, read:project, repo")},
		"no scope header":   {{"'api -i user'", "HTTP/2.0 200 OK\n\n{}\n"}},
		"a failed read":     nil,
	} {
		gh, _ := fakeProjectGH(t, replies...)
		if err := gh.ProjectScope(context.Background()); err == nil || !strings.Contains(err.Error(), "run `gh auth refresh -s project`") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
