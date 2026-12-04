package scheduler

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// twoWorkers starts ENG-1 and AH-1, each with a live Worker in its own tab.
func (h *harness) twoWorkers() (eng, ah tab) {
	h.t.Helper()
	eng = h.working()
	h.do(Request{Op: "add", Repo: "data", Text: "Fix the docs"})
	h.rex.exits(h.waitTab("wt lineup/ah-1-fix-the-docs"), 0)
	eventually(h.t, "AH-1's Worker", func() bool { return h.task("AH-1").Live })
	for _, w := range h.rex.open("claude working") {
		if w.WindowID != eng.WindowID {
			ah = w
		}
	}
	return eng, ah
}

// The tab wins over the folder, from any block of the tab (PROD-TABS-021).
func TestACloseWithNoIDClosesTheTaskOfItsTab(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	eng, ah := h.twoWorkers()
	var side string
	eventually(t, "AH-1's side pane", func() bool {
		for _, s := range h.rex.allSplits() {
			if s.window == ah.WindowID && !s.closed {
				side = s.BlockID
			}
		}
		return side != ""
	})
	h.do(Request{Op: "close", Block: side, Dir: filepath.Join(h.wt.root, "eng-1-billing")})
	h.waitStage("AH-1", lifecycle.Done)
	eventually(t, "AH-1's tab closed", func() bool { return len(h.rex.open("claude working")) == 1 })
	if got := h.worktreesRemoved(); !slices.Equal(got, []string{filepath.Join(h.wt.root, "ah-1-fix-the-docs")}) {
		t.Fatalf("removed %v, want only AH-1's worktree", got)
	}
	if v := h.task("ENG-1"); v.Stage != "Working" || !v.Tab || h.rex.open("claude working")[0].WindowID != eng.WindowID {
		t.Fatalf("ENG-1 = %+v, want it Working in its tab", v)
	}
}

// In a tab of no Task, and in a block that Rex cannot find, the folder names
// the Task (PROD-TABS-021).
func TestACloseWithNoIDInATabOfNoTaskClosesTheTaskOfItsFolder(t *testing.T) {
	for name, rexFinds := range map[string]bool{"a tab of no Task": true, "a block that Rex cannot find": false} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
			eng, _ := h.twoWorkers()
			block := "block:gone"
			if rexFinds {
				hub, err := h.rex.NewWindow(context.Background(), "session:lineup", "LINEUP", "", nil, []string{"lineup", "board"}, false)
				if err != nil {
					t.Fatal(err)
				}
				block = hub.BlockID
			}
			h.do(Request{Op: "close", Block: block, Dir: filepath.Join(h.wt.root, "eng-1-billing", "internal", "api")})
			h.waitStage("ENG-1", lifecycle.Done)
			eventually(t, "ENG-1's tab closed", func() bool {
				return !slices.ContainsFunc(h.rex.open("claude working"), func(w tab) bool { return w.WindowID == eng.WindowID })
			})
			if got := h.worktreesRemoved(); !slices.Equal(got, []string{filepath.Join(h.wt.root, "eng-1-billing")}) {
				t.Fatalf("removed %v, want only ENG-1's worktree", got)
			}
			if v := h.task("AH-1"); v.Stage != "Working" || !v.Tab {
				t.Fatalf("AH-1 = %+v, want it Working in its tab", v)
			}
		})
	}
}

// With no Task, or with two Tasks, for the tab and the folder, a close asks
// for the ID and closes nothing (PROD-TABS-021).
func TestACloseWithNoIDAsksForTheIDUnlessOneTaskMatches(t *testing.T) {
	seed := func(st *store.Store) {
		for id, wt := range map[string]string{"ENG-7": "/wt/eng-7", "ENG-8": "/wt/eng-7/nested"} {
			r := Record{
				Task:  lifecycle.Task{ID: id, Stage: lifecycle.Working, Policy: testPolicy, Left: testPolicy.Budgets},
				Title: "Backfill events", Repo: "/repos/acme/data", RepoSlug: "acme/data", Session: "data", Branch: "ada/" + strings.ToLower(id),
				Worktree: wt, Conversation: "conv-" + id, SessionID: "session:data", WindowID: "window:gone", BlockID: "block:gone", Job: JobWorker,
			}
			data, _ := json.Marshal(r)
			st.Save(r.ID, data, nil)
		}
	}
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), seed)
	eventually(t, "the tab closed flags", func() bool { return h.task("ENG-7").Flag == "tab closed" && h.task("ENG-8").Flag == "tab closed" })
	for _, c := range []struct {
		req  Request
		want []string
	}{
		{Request{Op: "close"}, []string{"lineup close <task>"}},
		{Request{Op: "close", Block: "block:hub", Dir: "/wt/eng-70"}, []string{"lineup close <task>"}},
		{Request{Op: "close", Block: "block:hub", Dir: "/wt/eng-7/nested/api"}, []string{"lineup close <task>", "ENG-7", "ENG-8"}},
	} {
		_, err := h.s.Handle(context.Background(), c.req)
		for _, w := range c.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("close %+v: err %v, want one that names %q", c.req, err, w)
			}
		}
	}
	h.still("ENG-7", lifecycle.Working)
	h.still("ENG-8", lifecycle.Working)
	if got := h.worktreesRemoved(); len(got) != 0 {
		t.Fatalf("removed %v, want nothing", got)
	}
}

// A close from the Worker's own tab loses its caller when the tab closes. The
// client here hangs up before the reply, and the close still closes the tab,
// removes the worktree, and ends the Task (PROD-TABS-021).
func TestACloseWithNoIDFinishesAfterItsCallerHangsUp(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	worker := h.working()
	dir, err := os.MkdirTemp("", "lineup")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	path := filepath.Join(dir, "s.sock")
	go h.s.Serve(ctx, path)
	var conn net.Conn
	eventually(t, "the socket", func() bool { conn, err = net.Dial("unix", path); return err == nil })
	h.rex.mu.Lock()
	h.rex.asked = true
	h.rex.mu.Unlock()
	if err := json.NewEncoder(conn).Encode(Request{Op: "close", Block: worker.BlockID}); err != nil {
		t.Fatal(err)
	}
	conn.Close()

	eventually(t, "the tab closed", func() bool {
		h.rex.mu.Lock()
		defer h.rex.mu.Unlock()
		return slices.Contains(h.rex.calls, "close "+worker.WindowID)
	})
	eventually(t, "the worktree removed", func() bool {
		return slices.Equal(h.worktreesRemoved(), []string{filepath.Join(h.wt.root, "eng-1-billing")})
	})
	eventually(t, "ENG-1 Done with no tab", func() bool { v := h.task("ENG-1"); return v.Stage == "Done" && !v.Tab })
}
