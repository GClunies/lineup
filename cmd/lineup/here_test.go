package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// hereJSON is what lineup here --json prints when the Scheduler names task.
func hereJSON(t *testing.T, task *scheduler.TaskView) (*scheduler.TaskView, []tabAction) {
	t.Helper()
	c, _ := fakeScheduler(t, map[string]scheduler.Response{"here": dataReply(t, task)})
	var out bytes.Buffer
	if err := cmdHere(c, []string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var v struct {
		Task    *scheduler.TaskView `json:"task"`
		Actions []tabAction         `json:"actions"`
	}
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Fatalf("lineup here --json printed %s: %v", out.String(), err)
	}
	return v.Task, v.Actions
}

// Each action of the Task of a tab shows only when it applies, with its
// letter (PROD-PALETTE-011).
func TestLineupHereListsTheActionsThatApply(t *testing.T) {
	const pr, issue = "https://github.com/acme/data/pull/42", "https://linear.app/acme/issue/ENG-2"
	steer := tabAction{Key: "s", ID: "steer", Title: "Tell the Worker"}
	rerun := tabAction{Key: "r", ID: "rerun", Title: "Run a Stage again"}
	openPR := tabAction{Key: "o", ID: "open", Title: "Open the PR", URL: pr}
	closeIt := tabAction{Key: "x", ID: "close", Title: "Close the Task"}
	for _, c := range []struct {
		name string
		task scheduler.TaskView
		want []tabAction
	}{
		{
			"a live build Task in Ready to land",
			scheduler.TaskView{ID: "ENG-1", Kind: lifecycle.KindBuild, StageKey: lifecycle.ReadyToLand.Key(), Live: true, Tab: true, PRURL: pr, IssueURL: issue},
			[]tabAction{{Key: "m", ID: "merge", Title: "Merge the PR"}, steer, rerun, openPR, closeIt},
		},
		{
			"a Done Task with no tab",
			scheduler.TaskView{ID: "ENG-2", Kind: lifecycle.KindBuild, StageKey: lifecycle.Done.Key(), IssueURL: issue},
			[]tabAction{{Key: "o", ID: "open", Title: "Open the Issue", URL: issue}, {Key: "x", ID: "archive", Title: "Archive the Task"}},
		},
		{
			"a live review Task",
			scheduler.TaskView{ID: "R-1", Kind: lifecycle.KindReview, StageKey: lifecycle.Reviewing.Key(), Live: true, Tab: true, PRURL: pr},
			[]tabAction{steer, rerun, openPR, closeIt},
		},
	} {
		task, got := hereJSON(t, &c.task)
		if task == nil || task.ID != c.task.ID {
			t.Errorf("%s: task = %+v, want %s", c.name, task, c.task.ID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: actions = %+v, want %+v", c.name, got, c.want)
		}
	}
}

// In a tab of no Task, lineup here --json names no Task and no action, so
// the palette opens What Needs Me… (PROD-PALETTE-011).
func TestLineupHereJSONNamesNoTaskInATabOfNoTask(t *testing.T) {
	c, _ := fakeScheduler(t, map[string]scheduler.Response{"here": {OK: true, Data: json.RawMessage("null")}})
	var out bytes.Buffer
	if err := cmdHere(c, []string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "{\"task\":null,\"actions\":[]}\n"; out.String() != want {
		t.Fatalf("out = %q, want %q", out.String(), want)
	}
}

func TestLineupHerePrintsTheTaskAndItsActions(t *testing.T) {
	task := scheduler.TaskView{ID: "ENG-1", Title: "Fix the docs", StageKey: lifecycle.Working.Key(), Live: true, Tab: true}
	for _, c := range []struct {
		name  string
		reply scheduler.Response
		want  string
	}{
		{"a Task", dataReply(t, task), "ENG-1  Fix the docs\n  s  Tell the Worker\n  r  Run a Stage again\n  x  Close the Task\n"},
		{"no Task", scheduler.Response{OK: true}, "No Task has this tab or this folder.\n"},
	} {
		cl, _ := fakeScheduler(t, map[string]scheduler.Response{"here": c.reply})
		var out bytes.Buffer
		if err := cmdHere(cl, nil, &out); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if out.String() != c.want {
			t.Errorf("%s: out = %q, want %q", c.name, out.String(), c.want)
		}
	}
}

// lineup here sends its Rex block and its real folder, so the Scheduler finds
// the Task of its tab or its folder (PROD-PALETTE-011).
func TestLineupHereSendsItsBlockAndItsFolder(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REX_BLOCK", "block:7")
	cl, got := fakeScheduler(t, map[string]scheduler.Response{"here": {OK: true}})
	if err := cmdHere(cl, []string{"--json"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if reqs := got(); len(reqs) != 1 || reqs[0].Op != "here" || reqs[0].Block != "block:7" || reqs[0].Dir != real {
		t.Fatalf("requests = %+v, want here with the block block:7 and the folder %s", reqs, real)
	}
}

func TestLineupHereTakesNoTask(t *testing.T) {
	cl, got := fakeScheduler(t, nil)
	if err := cmdHere(cl, []string{"ENG-1"}, &bytes.Buffer{}); !errors.Is(err, errUsage) {
		t.Fatalf("err = %v, want errUsage", err)
	}
	if reqs := got(); len(reqs) != 0 {
		t.Fatalf("requests = %+v, want none", reqs)
	}
}
