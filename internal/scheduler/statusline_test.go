package scheduler

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
)

// serveSocket serves the Scheduler on a Unix socket and returns a Client once
// the Scheduler answers.
func serveSocket(t *testing.T, h *harness) Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "lineup")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go h.s.Serve(ctx, path)
	c := Client{Path: path}
	for range 200 {
		if err = c.Do(Request{Op: "statusline"}, nil); !errors.Is(err, ErrNotRunning) {
			return c
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the Scheduler did not answer on %s: %v", path, err)
	return c
}

func statusline(t *testing.T, c Client, block, dir string) string {
	t.Helper()
	var line string
	if err := c.Do(Request{Op: "statusline", Block: block, Dir: dir}, &line); err != nil {
		t.Fatalf("statusline %q %q: %v", block, dir, err)
	}
	return line
}

// seedWorkers puts a build Task in a Project, a build Task outside a Project,
// a Lead, and a Done Task that held the same worktree before ENG-7.
func seedWorkers(h *harness) {
	now := time.Now()
	h.s.call(func() {
		for _, r := range []*Record{
			{Task: lifecycle.Task{ID: "ENG-590", Kind: lifecycle.KindBuild, Stage: lifecycle.Working},
				Issue:    &Issue{Identifier: "ENG-590", ProjectID: "p1", ProjectName: "Billing"},
				Worktree: "/wt/data.eng-590", BlockID: "block:590", CreatedAt: now},
			{Task: lifecycle.Task{ID: "ENG-7", Kind: lifecycle.KindBuild, Stage: lifecycle.CIDebug},
				Issue: &Issue{Identifier: "ENG-7"}, Worktree: "/wt/data.eng-7", BlockID: "block:7", CreatedAt: now},
			{Task: lifecycle.Task{ID: "ENG-6", Kind: lifecycle.KindBuild, Stage: lifecycle.Done},
				Issue: &Issue{Identifier: "ENG-6", ProjectName: "Old"}, Worktree: "/wt/data.eng-7", CreatedAt: now.Add(-time.Hour)},
			{Task: lifecycle.Task{ID: "LEAD-1", Kind: lifecycle.KindLead, Stage: lifecycle.Shaping},
				Project: &Project{Kind: KindLinear, ID: "p2", Name: "Search revamp"}, BlockID: "block:lead", CreatedAt: now},
		} {
			h.s.recs[r.ID] = r
		}
	})
}

func TestTheStatuslineNamesTheTaskStageAndProjectOfTheWorker(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	seedWorkers(h)
	c := serveSocket(t, h)
	for _, tc := range []struct {
		name, block, dir, want string
	}{
		{"the Worker block, in a Project", "block:590", "/somewhere/else", "ENG-590 · Working · Billing"},
		{"the Worker block, outside a Project", "block:7", "", "ENG-7 · CI debug"},
		{"a Lead names the Project that it shapes", "block:lead", "/repos/acme/data", "LEAD-1 · Shaping · Search revamp"},
		{"a folder inside the worktree", "", "/wt/data.eng-590/internal/x", "ENG-590 · Working · Billing"},
		{"the worktree itself, newest Task first", "", "/wt/data.eng-7/", "ENG-7 · CI debug"},
		{"an unknown block falls back to the folder", "block:gone", "/wt/data.eng-590", "ENG-590 · Working · Billing"},
		{"a sibling folder with the same prefix", "", "/wt/data.eng-5900", ""},
		{"outside any Worker", "", "/Users/me", ""},
		{"no block and no folder", "", "", ""},
	} {
		if got := statusline(t, c, tc.block, tc.dir); got != tc.want {
			t.Errorf("%s: statusline = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Claude Code waits for the status line on each refresh, so a round trip
// through the socket stays under 50 ms (PROD-WORKER-017).
func TestAStatuslineRoundTripStaysUnderTheFiftyMillisecondBudget(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	seedWorkers(h)
	c := serveSocket(t, h)
	start := time.Now()
	line := statusline(t, c, "block:590", "/wt/data.eng-590")
	took := time.Since(start)
	t.Logf("statusline round trip: %s", took)
	if line != "ENG-590 · Working · Billing" {
		t.Fatalf("statusline = %q", line)
	}
	if took >= 50*time.Millisecond {
		t.Fatalf("statusline round trip took %s, want under 50ms", took)
	}
}

func TestAClientTimeoutEndsACallThatGetsNoAnswer(t *testing.T) {
	dir, err := os.MkdirTemp("", "lineup")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() })
		}
	}()
	start := time.Now()
	err = Client{Path: path, Timeout: 100 * time.Millisecond}.Do(Request{Op: "statusline"}, nil)
	if err == nil {
		t.Fatal("a call with no answer returned no error")
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("a call with a 100ms timeout took %s", took)
	}
}
