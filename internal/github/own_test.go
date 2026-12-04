package github

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeOwnGH answers the two searches and the blocker read from recorded
// output. blockers is the GraphQL reply; "fail" makes that call fail.
func fakeOwnGH(t *testing.T, blockers string) (bin, log string) {
	t.Helper()
	dir := t.TempDir()
	bin, log = filepath.Join(dir, "gh"), filepath.Join(dir, "calls.log")
	td, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	reply := `cat "` + filepath.Join(td, blockers) + `"`
	if blockers == "fail" {
		reply = `echo "HTTP 502" >&2; exit 1`
	}
	script := `#!/bin/sh
(IFS='|'; printf '%s' "$*") | tr '\n' ' ' >> "` + log + `"
echo >> "` + log + `"
case "$*" in
"search issues"*--assignee*) cat "` + filepath.Join(td, "own_assigned.json") + `" ;;
"search issues"*--author*) cat "` + filepath.Join(td, "own_authored.json") + `" ;;
"api graphql"*) ` + reply + ` ;;
*) echo "unexpected: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

func ownByID(own []OwnIssue) map[string]OwnIssue {
	m := map[string]OwnIssue{}
	for _, is := range own {
		m[is.ID()] = is
	}
	return m
}

func TestOwnIssuesKeepsTheUsersOwnOpenIssues(t *testing.T) {
	bin, log := fakeOwnGH(t, "own_blockers.json")
	own, err := (&Client{Bin: bin}).OwnIssues(context.Background(), "octo")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, is := range own {
		ids = append(ids, is.ID())
	}
	want := []string{"octo/sandbox#10", "octo/sandbox#11", "octo/sandbox#14", "upstream/tool#3", "octo/sandbox#12", "octo/sandbox#16"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("IDs %v, want %v", ids, want)
	}
	by := ownByID(own)
	if _, ok := by["octo/sandbox#13"]; ok {
		t.Error("the PR #13 is an Issue")
	}
	if _, ok := by["octo/sandbox#15"]; ok {
		t.Error("#15, which hubot opened with no assignee, is the user's own")
	}
	if got := by["octo/sandbox#11"]; !reflect.DeepEqual(got.Assignees, []string{"octo", "hubot"}) || got.Repo != "octo/sandbox" ||
		got.URL != "https://github.com/octo/sandbox/issues/11" || got.State != "OPEN" || !strings.Contains(got.Body, "Drop the old API keys") {
		t.Fatalf("#11 %#v", got)
	}
	if got := by["octo/sandbox#10"].Labels; !reflect.DeepEqual(got, []string{"Backlog"}) {
		t.Fatalf("#10 labels %v", got)
	}
	calls, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	if len(lines) != 3 {
		t.Fatalf("calls:\n%s", calls)
	}
	for i, want := range []string{"|--assignee|octo", "|--author|octo|--no-assignee"} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("call %d %q lacks %q", i, lines[i], want)
		}
	}
	if !strings.Contains(lines[0], "search|issues|--state|open|") {
		t.Errorf("search %q is not for open Issues", lines[0])
	}
}

// #11 has native links to a closed and an open blocker in its own
// repository and to an open one in upstream/tool, and #14 to a closed one
// in upstream/tool. The body of #12 has a Blocked by #7 line and no native
// link, so #12 has no blocker (PROD-ISSUE-006).
func TestOwnIssuesReadsTheNativeBlockedByLinks(t *testing.T) {
	bin, log := fakeOwnGH(t, "own_blockers.json")
	own, err := (&Client{Bin: bin}).OwnIssues(context.Background(), "octo")
	if err != nil {
		t.Fatal(err)
	}
	by := ownByID(own)
	for _, c := range []struct {
		id   string
		want []Blocker
	}{
		{"octo/sandbox#11", []Blocker{{"octo/sandbox#7", false}, {"octo/sandbox#12", true}, {"upstream/tool#5", true}}},
		{"octo/sandbox#14", []Blocker{{"upstream/tool#2", false}}},
		{"octo/sandbox#12", nil},
	} {
		if got := by[c.id].Blockers; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s blockers %v, want %v", c.id, got, c.want)
		}
	}
	calls, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	read := lines[len(lines)-1]
	if want := "}|-f|ids[]=I_10|-f|ids[]=I_11|-f|ids[]=I_14|-f|ids[]=I_3|-f|ids[]=I_12|-f|ids[]=I_16"; !strings.HasPrefix(read, "api|graphql|") || !strings.HasSuffix(read, want) {
		t.Errorf("blocker read %q does not end with the node of each own Issue %q", read, want)
	}
}

// One nodes query takes at most 100 IDs, and the fake gh fails past 100,
// as GitHub does.
func TestOwnIssuesReadsTheBlockersOfMoreThan100Issues(t *testing.T) {
	dir := t.TempDir()
	var hits []string
	for n := 1; n <= 150; n++ {
		hits = append(hits, fmt.Sprintf(`{"assignees":[{"login":"octo"}],"author":{"login":"octo"},"body":"","id":"I_%d","isPullRequest":false,"labels":[],"number":%d,"state":"open","repository":{"nameWithOwner":"octo/sandbox"},"title":"Issue %d","url":"https://github.com/octo/sandbox/issues/%d"}`, n, n, n, n))
	}
	search, bin := filepath.Join(dir, "search.json"), filepath.Join(dir, "gh")
	if err := os.WriteFile(search, []byte("["+strings.Join(hits, ",")+"]"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
case "$*" in
"search issues"*--assignee*) cat "` + search + `" ;;
"search issues"*) echo '[]' ;;
"api graphql"*)
  n=0 nodes=
  for a; do
    case "$a" in
    ids??=*) n=$((n+1)); nodes="$nodes${nodes:+,}{\"id\":\"${a#ids??=}\",\"blockedBy\":{\"nodes\":[{\"number\":999,\"state\":\"OPEN\",\"repository\":{\"nameWithOwner\":\"octo/sandbox\"}}]}}" ;;
    esac
  done
  if [ "$n" -gt 100 ]; then echo "You may not provide more than 100 node ids; you provided $n." >&2; exit 1; fi
  echo "{\"data\":{\"nodes\":[$nodes]}}" ;;
*) echo "unexpected: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	own, err := (&Client{Bin: bin}).OwnIssues(context.Background(), "octo")
	if err != nil {
		t.Fatal(err)
	}
	if len(own) != 150 {
		t.Fatalf("%d Issues, want 150", len(own))
	}
	for _, is := range own {
		if !reflect.DeepEqual(is.Blockers, []Blocker{{"octo/sandbox#999", true}}) {
			t.Fatalf("%s blockers %v", is.ID(), is.Blockers)
		}
	}
}

// A failed blocker read returns no Issues, as Issues with unknown blockers
// would show unblocked (PROD-ISSUE-006).
func TestOwnIssuesReturnsNoIssuesWhenTheBlockerReadFails(t *testing.T) {
	bin, _ := fakeOwnGH(t, "fail")
	own, err := (&Client{Bin: bin}).OwnIssues(context.Background(), "octo")
	if err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("err %v", err)
	}
	if own != nil {
		t.Fatalf("Issues %v with the error", own)
	}
}
