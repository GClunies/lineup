package scheduler

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
)

// hereOf is the Task that a here call names, as lineup here reads it from the
// socket.
func (h *harness) hereOf(block, dir string) *TaskView {
	h.t.Helper()
	data, err := h.s.Handle(context.Background(), Request{Op: "here", Block: block, Dir: dir})
	if err != nil {
		h.t.Fatalf("here: %v", err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		h.t.Fatal(err)
	}
	var v *TaskView
	if err := json.Unmarshal(raw, &v); err != nil {
		h.t.Fatal(err)
	}
	return v
}

// A here call from any block of a Task's tab names that Task, and the tab
// wins over the folder (PROD-PALETTE-011).
func TestHereNamesTheTaskOfItsTab(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	_, ah := h.twoWorkers()
	var side string
	eventually(t, "AH-1's side pane", func() bool {
		for _, s := range h.rex.allSplits() {
			if s.window == ah.WindowID && !s.closed {
				side = s.BlockID
			}
		}
		return side != ""
	})
	v := h.hereOf(side, filepath.Join(h.wt.root, "eng-1-billing"))
	if v == nil || v.ID != "AH-1" || !v.Live || v.StageKey != lifecycle.Working.Key() {
		t.Fatalf("here = %+v, want AH-1 Working with a live Worker", v)
	}
	h.still("AH-1", lifecycle.Working)
	h.still("ENG-1", lifecycle.Working)
}

// In a tab of no Task, with a folder outside every worktree, a here call
// names no Task and returns no error, so the palette opens What Needs Me…
// (PROD-PALETTE-011).
func TestHereInATabOfNoTaskNamesNoTask(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.twoWorkers()
	hub, err := h.rex.NewWindow(context.Background(), "session:lineup", "LINEUP", "", nil, []string{"lineup", "board"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if v := h.hereOf(hub.BlockID, t.TempDir()); v != nil {
		t.Fatalf("here = %+v, want no Task", v)
	}
	h.still("ENG-1", lifecycle.Working)
	h.still("AH-1", lifecycle.Working)
}
