package config

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestBoardDefaults(t *testing.T) {
	want := Board{
		Order:     []string{"Needs you", "Follow-up", "Working", "Waiting", "Up next", "Backlog", "Team", "Done"},
		Collapsed: []string{"Backlog", "Team", "Done"},
		Hidden:    []string{},
	}
	missing, err := Load(filepath.Join(t.TempDir(), "none.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for name, g := range map[string]*Global{"no file": missing, "no table": load(t, "start_skills = [\"a\"]\n")} {
		if got, err := g.Board(); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: board %+v, %v, want %+v", name, got, err, want)
		}
	}
}

func TestBoardKeysTakeTheirValuesAndAbsentKeysTakeDefaults(t *testing.T) {
	g := load(t, `
[board]
order = ["done", "needs_you", "working", "waiting", "up_next", "backlog"]
hidden = ["done"]
`)
	want := Board{
		Order:     []string{"Done", "Needs you", "Working", "Waiting", "Up next", "Backlog", "Follow-up", "Team"},
		Collapsed: []string{"Backlog", "Team", "Done"},
		Hidden:    []string{"Done"},
	}
	if got, err := g.Board(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("board %+v, %v, want %+v", got, err, want)
	}
}

func TestBoardTakesTheTeamSectionInEachList(t *testing.T) {
	g := load(t, "[board]\norder = [\"team\", \"up_next\"]\ncollapsed = [\"team\"]\nhidden = [\"team\"]\n")
	want := Board{
		Order:     []string{"Team", "Up next", "Needs you", "Follow-up", "Working", "Waiting", "Backlog", "Done"},
		Collapsed: []string{"Team"},
		Hidden:    []string{"Team"},
	}
	if got, err := g.Board(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("board %+v, %v, want %+v", got, err, want)
	}
}

func TestBoardEmptyCollapsedMeansNoneAndOrderKeepsTheRest(t *testing.T) {
	g := load(t, "[board]\norder = [\"waiting\", \"up_next\"]\ncollapsed = []\n")
	b, _ := g.Board()
	if got := b.Collapsed; len(got) != 0 {
		t.Fatalf("collapsed %v, want none", got)
	}
	want := []string{"Waiting", "Up next", "Needs you", "Follow-up", "Working", "Backlog", "Team", "Done"}
	if got := b.Order; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

func TestBoardTakesFollowUpInEveryList(t *testing.T) {
	g := load(t, "[board]\norder = [\"waiting\", \"follow_up\"]\ncollapsed = [\"follow_up\"]\nhidden = [\"follow_up\", \"done\"]\n")
	want := Board{
		Order:     []string{"Waiting", "Follow-up", "Needs you", "Working", "Up next", "Backlog", "Team", "Done"},
		Collapsed: []string{"Follow-up"},
		Hidden:    []string{"Follow-up", "Done"},
	}
	if got, err := g.Board(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("board %+v, %v, want %+v", got, err, want)
	}
}

// repo_order lists the Repos that the Repo view shows first, by the names
// that the Board shows. An absent list and an empty list list none
// (PROD-BOARD-040).
func TestBoardTakesTheRepoOrder(t *testing.T) {
	g := load(t, "[board]\nrepo_order = [\"web\", \"data\"]\n")
	if b, err := g.Board(); err != nil || !slices.Equal(b.RepoOrder, []string{"web", "data"}) || !slices.Equal(b.Order, DefaultBoard().Order) {
		t.Fatalf("board %+v, %v, want the Repo order web, data and the default sections", b, err)
	}
	for _, body := range []string{"", "repo_order = []\n"} {
		if b, err := load(t, "[board]\n"+body).Board(); err != nil || len(b.RepoOrder) != 0 {
			t.Errorf("%q: Repo order %v, %v, want none", body, b.RepoOrder, err)
		}
	}
}

func TestABadBoardTableLoadsWithTheDefaultLayoutAndTheError(t *testing.T) {
	cases := map[string]string{
		`hidden = ["dun"]`:                     `board.hidden: unknown section "dun"`,
		`order = ["Done"]`:                     `board.order: unknown section "Done"`,
		`collapsed = ["nope"]`:                 `board.collapsed: unknown section "nope"`,
		`order = ["done", "up_next", "done"]`:  `board.order: duplicate section "done"`,
		`collapsed = ["up_next", "up_next"]`:   `board.collapsed: duplicate section "up_next"`,
		`order = ["done", "ready"]`:            `board.order: section "ready" is now up_next. Run lineup config migrate to rewrite it`,
		`collapsed = ["queued", "backlog"]`:    `board.collapsed: section "queued" is now up_next. Run lineup config migrate to rewrite it`,
		`hidden = ["ready", "queued"]`:         `board.hidden: section "ready" is now up_next. Run lineup config migrate to rewrite it`,
		`hidden = ["done", "done"]`:            `board.hidden: duplicate section "done"`,
		`collapsed = ["needs_you"]`:            `board.collapsed: section "needs_you" cannot be in this list`,
		`hidden = ["backlog", "needs_you"]`:    `board.hidden: section "needs_you" cannot be in this list`,
		`repo_order = ["data", "web", "data"]`: `board.repo_order: duplicate Repo "data"`,
	}
	for body, want := range cases {
		path := write(t, filepath.Join(t.TempDir(), "config.toml"), "start_skills = [\"a\"]\n[board]\n"+body+"\n")
		g, err := Load(path)
		if err != nil {
			t.Errorf("%s: Load failed: %v", body, err)
			continue
		}
		got, berr := g.Board()
		if berr == nil || !strings.Contains(berr.Error(), want) {
			t.Errorf("%s: board error %v, want %q", body, berr, want)
		}
		if !reflect.DeepEqual(got, DefaultBoard()) {
			t.Errorf("%s: layout %+v, want the default", body, got)
		}
		if s := g.StartSkills(); len(s) != 1 {
			t.Errorf("%s: the rest of the file was lost: %v", body, s)
		}
	}
}

func TestABadKeyOutsideBoardStillFailsTheLoad(t *testing.T) {
	path := write(t, filepath.Join(t.TempDir(), "config.toml"), "[board]\nhidden = [\"dun\"]\n[github.labels]\nnope = \"x\"\n")
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "github.labels: unknown event") {
		t.Fatalf("error %v", err)
	}
}
