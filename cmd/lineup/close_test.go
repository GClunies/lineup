package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/gclunies/lineup/internal/scheduler"
)

// lineup close prints why lineup kept the worktree, and nothing when lineup
// removed it (PROD-TABS-020).
func TestLineupCloseSaysWhyItKeptTheWorktree(t *testing.T) {
	for _, why := range []string{"worktree kept: uncommitted changes in /wt/eng-1", ""} {
		data, _ := json.Marshal(why)
		c, got := fakeScheduler(t, map[string]scheduler.Response{"close": {OK: true, Data: data}})
		var out bytes.Buffer
		if err := cmdClose(c, []string{"ENG-1"}, &out); err != nil {
			t.Fatal(err)
		}
		if reqs := got(); len(reqs) != 1 || reqs[0].Op != "close" || reqs[0].Task != "ENG-1" {
			t.Fatalf("requests = %+v, want close ENG-1 alone", reqs)
		}
		want := why
		if why != "" {
			want += "\n"
		}
		if out.String() != want {
			t.Fatalf("out = %q, want %q", out.String(), want)
		}
	}
}

// lineup close with no ID sends its Rex block and its real folder, so the
// Scheduler finds the Task of its tab or its folder (PROD-TABS-021).
func TestLineupCloseWithNoIDSendsItsBlockAndItsFolder(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]string{"in a Rex tab": "block:7", "outside Rex": ""} {
		t.Setenv("REX_BLOCK", block)
		data, _ := json.Marshal("")
		cl, got := fakeScheduler(t, map[string]scheduler.Response{"close": {OK: true, Data: data}})
		if err := cmdClose(cl, nil, &bytes.Buffer{}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if reqs := got(); len(reqs) != 1 || reqs[0].Op != "close" || reqs[0].Task != "" || reqs[0].Block != block || reqs[0].Dir != real {
			t.Errorf("%s: requests = %+v, want close with the block %q and the folder %s", name, reqs, block, real)
		}
	}
}

func TestLineupCloseTakesOneIDAtMost(t *testing.T) {
	cl, got := fakeScheduler(t, nil)
	if err := cmdClose(cl, []string{"ENG-1", "ENG-2"}, &bytes.Buffer{}); !errors.Is(err, errUsage) {
		t.Fatalf("err = %v, want errUsage", err)
	}
	if reqs := got(); len(reqs) != 0 {
		t.Fatalf("requests = %+v, want none", reqs)
	}
}
