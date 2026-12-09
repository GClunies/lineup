package main

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/gclunies/lineup/internal/scheduler"
)

func TestLineupStatuslinePrintsTheLineOfThisWorker(t *testing.T) {
	c, got := fakeScheduler(t, map[string]scheduler.Response{"statusline": dataReply(t, "ENG-590 · Working · Billing")})
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("REX_BLOCK", "block:590")
	var out bytes.Buffer
	if err := cmdStatusline(c, nil, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "ENG-590 · Working · Billing\n" {
		t.Errorf("out = %q", out.String())
	}
	reqs := got()
	if len(reqs) != 1 || reqs[0].Op != "statusline" || reqs[0].Block != "block:590" {
		t.Fatalf("requests = %+v, want one statusline with the block of REX_BLOCK", reqs)
	}
	// macOS gives the temp folder through a symlink, so compare the real paths.
	want, _ := filepath.EvalSymlinks(dir)
	if gotDir, _ := filepath.EvalSymlinks(reqs[0].Dir); gotDir != want {
		t.Errorf("dir = %q, want the working folder %q", reqs[0].Dir, dir)
	}
}

func TestLineupStatuslinePrintsNothingOutsideAWorker(t *testing.T) {
	none, _ := fakeScheduler(t, map[string]scheduler.Response{"statusline": dataReply(t, "")})
	older, _ := fakeScheduler(t, map[string]scheduler.Response{"statusline": {Error: `unknown op "statusline"`}})
	for name, c := range map[string]scheduler.Client{
		"no Task matches":     none,
		"an older Scheduler":  older,
		"no Scheduler at all": {Path: filepath.Join(t.TempDir(), "none.sock")},
	} {
		var out bytes.Buffer
		if err := cmdStatusline(c, nil, &out); err != nil || out.Len() != 0 {
			t.Errorf("%s: printed %q, err %v, want nothing and no error", name, out.String(), err)
		}
	}
}
