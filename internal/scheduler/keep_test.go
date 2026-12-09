package scheduler

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// keepAll makes RemoveReview and RemoveQA keep every review and QA worktree
// from the Scheduler's start.
func keepAll(d *Deps) { d.Worktrees.(*fakeWorktrees).keep = true }

// The user's close of a build Task with uncommitted changes keeps its
// worktree for keep_worktree_days, for a merged, a closed, and an ad hoc Task.
// Each tick tries the removal again. At the end, lineup commits the changes
// on the Task's branch and removes the worktree (PROD-TABS-008, PROD-TABS-020,
// PROD-TABS-022).
func TestAUsersCloseKeepsADirtyWorktreeForItsDaysThenCommitsAndRemovesIt(t *testing.T) {
	for _, c := range []struct {
		name, id, branch string
		start            func(h *harness)
	}{
		{"a merged Task", "ENG-1", "ada/eng-1-billing", func(h *harness) {
			h.working()
			h.gh.set(PRKey{Repo: "acme/data", Branch: "ada/eng-1-billing"}, 42, "pr-merged")
			h.waitStage("ENG-1", lifecycle.Done)
		}},
		{"a Task closed before Done", "ENG-1", "ada/eng-1-billing", func(h *harness) { h.working() }},
		{"an ad hoc Task", "AH-1", "lineup/ah-1-fix-map-tooltip", func(h *harness) {
			h.do(Request{Op: "add", Repo: "web", Text: "Fix map tooltip"})
			h.rex.exits(h.waitTab("wt lineup/ah-1-fix-map-tooltip"), 0)
			h.waitTab("claude working")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			clk := newClock()
			h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) { d.Now = clk.now })
			c.start(h)
			h.wt.setDirty(true)
			path := filepath.Join(h.wt.root, filepath.Base(c.branch))
			want := "worktree kept until Nov 14: uncommitted changes in " + path
			if got := h.do(Request{Op: "close", Task: c.id}); got != want {
				t.Fatalf("close = %#v, want %q", got, want)
			}
			tries := len(h.worktreesRemoved())
			clk.add(7*24*time.Hour - time.Minute)
			time.Sleep(100 * time.Millisecond)
			if got := len(h.worktreesRemoved()); got <= tries {
				t.Fatalf("%d tries after 5 ticks, want more than %d", got, tries)
			}
			if got := h.worktreesEvicted(); len(got) != 0 {
				t.Fatalf("evicted %v a minute before the days end", got)
			}
			if v := h.task(c.id); v.Stage != "Done" || v.Worktree != path || v.WorktreeNote != want {
				t.Fatalf("task = %+v, want Done with its worktree kept", v)
			}
			clk.add(time.Minute)
			eventually(t, "the worktree removed", func() bool { return h.task(c.id).Worktree == "" })
			if got, v := h.worktreesEvicted(), h.task(c.id); !slices.Equal(got, []string{path}) || v.WorktreeNote != "worktree removed: changes on "+c.branch {
				t.Fatalf("evicted %v, note %q, want one removal and the branch of the changes", got, v.WorktreeNote)
			}
		})
	}
}

// A review or QA worktree with work in it gets the same keep period. At its
// end, lineup saves the work on lineup/<task> and removes the worktree
// (PROD-REVIEW-012, PROD-QA-009, PROD-TABS-022).
func TestAKeptReviewOrQAWorktreeGoesAtTheEndOfItsDays(t *testing.T) {
	for _, c := range []struct {
		name, id, path, kept string
		end                  func(h *harness)
	}{
		{"review", "PR-7", "/repos/acme/data.review-pr-7", "worktree kept until Nov 14: /repos/acme/data.review-pr-7", func(h *harness) {
			h.gh.setReview(openPR(7, "h1"))
			h.review(prURL7)
			h.waitTab("claude reviewing")
			h.do(Request{Op: "close", Task: "PR-7"})
		}},
		{"QA", "QA-ENG-1", "/repos/acme/data.qa-pr-42", "worktree kept until Nov 14: uncommitted changes in /repos/acme/data.qa-pr-42", func(h *harness) {
			h.checking()
			h.do(Request{Op: "close", Task: "QA-ENG-1"})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, clk := newQA(t, qaConfig{}, keepAll)
			c.end(h)
			eventually(t, "the kept note", func() bool { return h.task(c.id).WorktreeNote == c.kept })
			clk.add(7*24*time.Hour - time.Minute)
			time.Sleep(100 * time.Millisecond)
			if got := h.worktreesEvicted(); len(got) != 0 {
				t.Fatalf("evicted %v a minute before the days end", got)
			}
			clk.add(time.Minute)
			eventually(t, "the worktree removed", func() bool { return h.task(c.id).Worktree == "" })
			if got, v := h.worktreesEvicted(), h.task(c.id); !slices.Equal(got, []string{c.path}) || v.WorktreeNote != "worktree removed: changes on lineup/"+c.id {
				t.Fatalf("evicted %v, note %q, want one removal and the branch of the work", got, v.WorktreeNote)
			}
		})
	}
}

// Only a failed removal at the end of the keep period keeps a worktree past
// it. The note says why, and each tick tries again (PROD-TABS-020).
func TestAFailedRemovalAtTheEndOfTheDaysTriesAgainAtEachTick(t *testing.T) {
	c := newClock()
	h, _ := mergeWith(t, "idle", closeMerged(c, 7*24*time.Hour))
	h.waitTabClosedByLineup()
	h.wt.failEvict(errors.New("wt remove: the worktree is locked"))
	c.add(7 * 24 * time.Hour)
	eventually(t, "the note to say why the worktree stays", func() bool {
		return h.task("ENG-1").WorktreeNote == "worktree kept: wt remove: the worktree is locked"
	})
	tries := len(h.worktreesEvicted())
	time.Sleep(100 * time.Millisecond)
	if got := len(h.worktreesEvicted()); got <= tries {
		t.Fatalf("%d tries after 5 ticks, want more than %d", got, tries)
	}
	h.wt.failEvict(nil)
	eventually(t, "the worktree removed", func() bool { return h.task("ENG-1").Worktree == "" })
	if v := h.task("ENG-1"); v.Note != "#42 merged" {
		t.Fatalf("note = %q, want the merge alone", v.Note)
	}
}

// An older lineup kept a dirty build worktree with a time at its refusal, and
// a review worktree with no time. At the start, the build worktree goes, and
// the review worktree gets its keep period.
func TestAWorktreeThatAnOlderLineupKeptGetsAnEnd(t *testing.T) {
	c := newClock()
	seed := func(st *store.Store) {
		for _, r := range []Record{
			{Task: lifecycle.Task{ID: "ENG-OLD", Stage: lifecycle.Done, Outcome: lifecycle.OutcomeMerged, Policy: testPolicy},
				Title: "ENG-OLD", Session: "data", SessionID: "session:data", Repo: "/repos/acme/data", Branch: "b-ENG-OLD",
				Worktree: "/worktrees/b-ENG-OLD", WorktreeKept: true, KeepUntil: c.now().Add(-30 * 24 * time.Hour), StageSince: c.now()},
			{Task: lifecycle.Task{ID: "PR-7", Kind: lifecycle.KindReview, Stage: lifecycle.Done, Outcome: lifecycle.OutcomeReviewed, Policy: testPolicy},
				Title: "PR-7", Session: "reviews", Repo: "/repos/acme/data", Review: &ReviewPR{Repo: "acme/data", Number: 7, URL: prURL7, Head: "h1"},
				Worktree: "/repos/acme/data.review-pr-7", WorktreeKept: true, StageSince: c.now()},
		} {
			data, _ := json.Marshal(r)
			st.Save(r.ID, data, nil)
		}
	}
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), seed, keepAll, func(d *Deps) { d.Now = c.now })
	eventually(t, "the old build worktree removed", func() bool { return h.task("ENG-OLD").Worktree == "" })
	if got := h.worktreesEvicted(); !slices.Equal(got, []string{"/worktrees/b-ENG-OLD"}) {
		t.Fatalf("evicted %v, want the old build worktree", got)
	}
	eventually(t, "the review worktree's keep period", func() bool {
		return h.task("PR-7").WorktreeNote == "worktree kept until Nov 14: /repos/acme/data.review-pr-7"
	})
}

// A restored tab holds the worktree of a Done Task, so the keep period starts
// again when the user closes that tab (ARCH-TREE-004, PROD-TABS-008).
func TestTheKeepPeriodStartsAgainAtTheCloseOfARestoredTab(t *testing.T) {
	c := newClock()
	h, _ := mergeWith(t, "idle", closeMerged(c, 7*24*time.Hour))
	first := h.waitSpecs(1)
	h.waitTabClosedByLineup()
	if res := h.open("ENG-1"); res.Action != OpenRestored {
		t.Fatalf("open = %+v, want restored", res)
	}
	resumed := h.waitTab("claude --resume " + first.Conversation)
	eventually(t, "the restored tab recorded", func() bool { return h.task("ENG-1").Tab })
	c.add(8 * 24 * time.Hour)
	h.wt.setDirty(true)
	h.rex.userCloses(resumed)
	path := filepath.Join(h.wt.root, "eng-1-billing")
	eventually(t, "a new keep period", func() bool {
		return h.task("ENG-1").WorktreeNote == "worktree kept until Nov 22: uncommitted changes in "+path
	})
	if got := h.worktreesEvicted(); len(got) != 0 {
		t.Fatalf("evicted %v at the close, want the worktree kept for its days", got)
	}
}
