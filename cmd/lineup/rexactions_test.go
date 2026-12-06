package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

func TestInstallRexActionsWritesTheLineupPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "rex")
	reloads := 0
	reload := func() error { reloads++; return nil }
	read := func() string {
		data, err := os.ReadFile(filepath.Join(dir, "lineup.lua"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	if err := installRexActions(dir, "/Users/me/go bin/lineup", reload); err != nil {
		t.Fatal(err)
	}
	src := read()
	if !strings.Contains(src, `local LINEUP = "/Users/me/go bin/lineup"`) || strings.Contains(src, "{{lineup}}") {
		t.Fatalf("lineup.lua does not run /Users/me/go bin/lineup:\n%s", src)
	}
	if reloads != 1 {
		t.Fatalf("a new file reloaded Rex %d times, want 1", reloads)
	}

	if err := installRexActions(dir, "/Users/me/go bin/lineup", reload); err != nil {
		t.Fatal(err)
	}
	if reloads != 1 {
		t.Fatal("an unchanged file reloaded Rex again")
	}

	if err := installRexActions(dir, "/opt/lineup", reload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(), `local LINEUP = "/opt/lineup"`) || reloads != 2 {
		t.Fatalf("a new path did not replace the file and reload Rex (%d reloads)", reloads)
	}
}

func TestRexConfigDirFollowsRex(t *testing.T) {
	t.Setenv("HOME", "/Users/me")
	for _, c := range []struct{ rexConfig, xdg, want string }{
		{"", "", "/Users/me/.config/rex"},
		{"", "/xdg", "/xdg/rex"},
		{"/dotfiles/rex/init.lua", "/xdg", "/dotfiles/rex"},
	} {
		t.Setenv("REX_CONFIG", c.rexConfig)
		t.Setenv("XDG_CONFIG_HOME", c.xdg)
		if got := rexConfigDir(); got != c.want {
			t.Errorf("REX_CONFIG=%q XDG_CONFIG_HOME=%q: %s, want %s", c.rexConfig, c.xdg, got, c.want)
		}
	}
}

func TestLuaStringEscapesForLua51(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/local/bin/lineup": `"/usr/local/bin/lineup"`,
		`/a "b"\c`:              `"/a \"b\"\\c"`,
		"/Users/zoë/lineup":     `"/Users/zo\195\171/lineup"`,
		"/tmp/a\nb":             `"/tmp/a\010b"`,
	} {
		if got := luaString(in); got != want {
			t.Errorf("luaString(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestRunAStageAgainOffersEachAgentStage(t *testing.T) {
	table := regexp.MustCompile(`(?s)local AGENT_STAGES = \{\n(.*?)\n\}\n`).FindStringSubmatch(rexActions)
	if table == nil {
		t.Fatal("lineup.lua has no AGENT_STAGES table")
	}
	var got []string
	kind := ""
	for _, line := range strings.Split(table[1], "\n") {
		if m := regexp.MustCompile(`^  (\w+) = \{$`).FindStringSubmatch(line); m != nil {
			kind = m[1]
		}
		if m := regexp.MustCompile(`\{ id = "(\w+)", title = "([^"]+)" \}`).FindStringSubmatch(line); m != nil {
			got = append(got, kind+" "+m[1]+" "+m[2])
		}
	}
	var want []string
	for _, k := range []lifecycle.Kind{lifecycle.KindBuild, lifecycle.KindReview, lifecycle.KindQA, lifecycle.KindLead} {
		for _, s := range lifecycle.Stages() {
			if s.Agent() && k.Has(s) {
				want = append(want, k.String()+" "+s.Key()+" "+s.String())
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("AGENT_STAGES = %q, want %q", got, want)
	}
}

// Start Waiting Reviews… reads the reviews that wait by their names in lineup
// ls --json, so each name that it reads must be one that ls writes
// (PROD-PALETTE-004).
func TestStartWaitingReviewsReadsTheNamesThatLsWrites(t *testing.T) {
	action := regexp.MustCompile(`(?s)name = "lineup_reviews_start",.*?\n\}\n`).FindString(rexActions)
	if !strings.Contains(action, `title = "Start Waiting Reviews…"`) || !strings.Contains(action, "board().reviews_wait") {
		t.Fatalf("lineup.lua has no Start Waiting Reviews… action that reads reviews_wait:\n%s", action)
	}
	data, err := json.Marshal(scheduler.BoardView{ReviewsWait: []scheduler.WaitingReview{{Queue: "q", URL: "u", Repo: "o/r", Number: 1, Title: "t"}}})
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Wait []map[string]any `json:"reviews_wait"`
	}
	if err := json.Unmarshal(data, &v); err != nil || len(v.Wait) != 1 {
		t.Fatalf("lineup ls --json wrote %s, %v", data, err)
	}
	for _, m := range regexp.MustCompile(`\bw\.(\w+)`).FindAllStringSubmatch(action, -1) {
		if _, ok := v.Wait[0][m[1]]; !ok {
			t.Errorf("Start Waiting Reviews… reads w.%s, which lineup ls --json does not write in %s", m[1], data)
		}
	}
}

// hereOutput is what lineup here --json prints for task, as the Lua file
// reads it.
func hereOutput(t *testing.T, task scheduler.TaskView) (map[string]any, []map[string]any) {
	t.Helper()
	c, _ := fakeScheduler(t, map[string]scheduler.Response{"here": dataReply(t, task)})
	var out bytes.Buffer
	if err := cmdHere(c, []string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var v struct {
		Task    map[string]any   `json:"task"`
		Actions []map[string]any `json:"actions"`
	}
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Fatalf("lineup here --json printed %s: %v", out.String(), err)
	}
	return v.Task, v.Actions
}

// Lineup Here… runs each action that lineup here lists, and it reads only
// the names that lineup here --json writes (PROD-PALETTE-011).
func TestLineupHereRunsEachActionThatLineupHereLists(t *testing.T) {
	action := regexp.MustCompile(`(?s)name = "lineup_here",.*?\n\}\n`).FindString(rexActions)
	table := regexp.MustCompile(`(?s)local TASK_ACTIONS = \{\n(.*?)\n\}\n`).FindStringSubmatch(rexActions)
	if !strings.Contains(action, `title = "Lineup Here…"`) || table == nil {
		t.Fatalf("lineup.lua has no Lineup Here… action and TASK_ACTIONS table:\n%s", action)
	}
	// The code that reads a Task of lineup here: the action, its table, and
	// each function that the table names.
	src := action + table[1]
	var runs []string
	for _, m := range regexp.MustCompile(`(?m)^  (\w+) = (\w*)`).FindAllStringSubmatch(table[1], -1) {
		runs = append(runs, m[1])
		if m[2] == "function" {
			continue
		}
		fn := regexp.MustCompile(`(?s)\nlocal function ` + m[2] + `\(.*?\nend\n`).FindString(rexActions)
		if fn == "" {
			t.Errorf("TASK_ACTIONS runs %s with %s, which lineup.lua does not define", m[1], m[2])
		}
		src += fn
	}

	taskNames, actionNames, ids := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, task := range []scheduler.TaskView{
		{ID: "ENG-1", Kind: lifecycle.KindBuild, Title: "Fix the docs", StageKey: lifecycle.ReadyToLand.Key(), Live: true, Tab: true, PRURL: "https://github.com/acme/data/pull/42"},
		{ID: "ENG-2", Kind: lifecycle.KindBuild, Title: "Fix the docs", StageKey: lifecycle.Done.Key(), IssueURL: "https://linear.app/acme/issue/ENG-2"},
	} {
		v, as := hereOutput(t, task)
		for k := range v {
			taskNames[k] = true
		}
		for _, a := range as {
			for k := range a {
				actionNames[k] = true
			}
			ids[a["id"].(string)] = true
		}
	}
	if want := slices.Sorted(maps.Keys(ids)); !slices.Equal(slices.Sorted(slices.Values(runs)), want) {
		t.Errorf("TASK_ACTIONS runs %v, want each action that lineup here lists: %v", runs, want)
	}
	for _, c := range []struct {
		name  string
		names map[string]bool
	}{{"task", taskNames}, {"a", actionNames}} {
		for _, m := range regexp.MustCompile(`\b`+c.name+`\.(\w+)`).FindAllStringSubmatch(src, -1) {
			if !c.names[m[1]] {
				t.Errorf("Lineup Here… reads %s.%s, which lineup here --json does not write", c.name, m[1])
			}
		}
	}
}
