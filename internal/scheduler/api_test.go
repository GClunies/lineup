package scheduler

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
)

// working starts ENG-1 and returns its Worker's tab.
func (h *harness) working() tab {
	h.t.Helper()
	h.do(Request{Op: "add", Issue: "ENG-1"})
	h.rex.exits(h.waitTab("wt ada/eng-1-billing"), 0)
	w := h.waitTab("claude working")
	eventually(h.t, "a live Worker", func() bool { return h.task("ENG-1").Live })
	return w
}

func (h *harness) waitWorkerState(id, state string) {
	h.t.Helper()
	eventually(h.t, id+" "+state, func() bool {
		var got string
		h.s.call(func() { got = h.s.recs[id].WorkerState })
		return got == state
	})
}

func (h *harness) ask(id, question string) error {
	_, err := h.s.Handle(context.Background(), Request{Op: "ask", Task: id, Text: question})
	return err
}

func TestAskSetsQuestionFlagAndDetail(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.working()
	if err := h.ask("ENG-1", "Migrate with a dual write first?"); err != nil {
		t.Fatal(err)
	}
	v := h.task("ENG-1")
	if v.Stage != "Working" || v.Flag != "question" || v.Note != "question: Migrate with a dual write first?" {
		t.Fatalf("task after ask = %+v", v)
	}

	long := strings.Repeat("é", 1000)
	if err := h.ask("ENG-1", long); err != nil {
		t.Fatal(err)
	}
	if d := h.task("ENG-1").FlagDetail; d != strings.Repeat("é", 300) {
		t.Fatalf("detail of a 1000-character question has %d characters, want 300", len([]rune(d)))
	}
}

func TestAskReplacesTheOldQuestion(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.working()
	h.ask("ENG-1", "first?")
	if err := h.ask("ENG-1", "second?"); err != nil {
		t.Fatal(err)
	}
	d, err := h.s.show(context.Background(), "ENG-1")
	if err != nil {
		t.Fatal(err)
	}
	if d.Note != "question: second?" {
		t.Fatalf("note = %q", d.Note)
	}
	if last := d.Events[len(d.Events)-1]; last.Detail != "question: second?" {
		t.Fatalf("last stored event = %+v, want the second question", last)
	}
}

func TestAskRefusedWhenContractMet(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.gh.set(PRKey{Repo: "acme/data", Branch: "ada/eng-1-billing"}, 42)
	h.working()
	eventually(t, "the PR seen", func() bool { return h.task("ENG-1").PRNumber == 42 })
	if err := h.ask("ENG-1", "ok?"); err == nil || err.Error() != "ENG-1: contract output exists" {
		t.Fatalf("ask with an open PR = %v", err)
	}
	if v := h.task("ENG-1"); v.Flag != "" {
		t.Fatalf("a refused ask flagged the task: %+v", v)
	}
}

func TestAskInAReviewIsRefusedOnlyAfterTheFindings(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.gh.setReview(openPR(7, "abc"))
	h.review(prURL7)
	h.waitTab("claude reviewing")
	eventually(t, "a live Worker", func() bool { return h.task("PR-7").Live })
	if err := h.ask("PR-7", "post the nit?"); err != nil {
		t.Fatalf("ask before the findings: %v", err)
	}
	h.writeFindings(7, "abc")
	if err := h.ask("PR-7", "post the nit?"); err == nil || err.Error() != "PR-7: contract output exists" {
		t.Fatalf("ask after the findings = %v", err)
	}
}

func TestAskRefusedWithoutWorker(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.do(Request{Op: "add", Issue: "ENG-1"})
	if err := h.ask("ENG-1", "ok?"); err == nil || err.Error() != "ENG-1 has no live Worker" {
		t.Fatalf("ask during setup = %v", err)
	}
}

// A Worker asks in the middle of its turn, reports more steps, and stops. The
// question stays until the user's answer starts the Worker again.
func TestAQuestionClearsWhenTheWorkerWorksAgain(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	worker := h.working()
	h.status(worker.BlockID, "working")
	h.waitWorkerState("ENG-1", "working")
	h.ask("ENG-1", "ok?")
	h.rex.events <- RexEvent{Kind: EvStatus, BlockID: worker.BlockID, Status: Status{State: "working", Msg: "Asking the user"}}
	h.status(worker.BlockID, "done")
	h.waitWorkerState("ENG-1", "done")
	h.still("ENG-1", lifecycle.Working)
	if v := h.task("ENG-1"); v.Note != "question: ok?" {
		t.Fatalf("note after the Worker stopped = %q, want the question", v.Note)
	}

	h.status(worker.BlockID, "working")
	eventually(t, "the question cleared", func() bool {
		v := h.task("ENG-1")
		return v.Flag == "" && v.FlagDetail == "" && v.Note == ""
	})
	h.still("ENG-1", lifecycle.Working)
}

func TestSteerIsRecordedAsAnEvent(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.working()
	h.do(Request{Op: "steer", Task: "ENG-1", Text: "use a dual write"})
	d, err := h.s.show(context.Background(), "ENG-1")
	if err != nil {
		t.Fatal(err)
	}
	last := d.Events[len(d.Events)-1]
	if last.Signal != "steer" || last.Detail != "use a dual write" || last.From != "Working" || last.To != "Working" {
		t.Fatalf("last event = %+v, want a steer in Working", last)
	}
}

func (h *harness) askDrafts(id string, n int) error {
	_, err := h.s.Handle(context.Background(), Request{Op: "ask", Task: id, N: n})
	return err
}

func TestAskDraftsFlagsARespondingTaskWithTheCount(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.working()
	if err := h.askDrafts("ENG-1", 2); err == nil || err.Error() != "ENG-1: Draft replies wait only in Responding" {
		t.Fatalf("drafts in Working = %v", err)
	}
	h.s.call(func() { h.s.recs["ENG-1"].Stage = lifecycle.Responding })
	for n, want := range map[int]string{1: "1 reply to approve", 3: "3 replies to approve"} {
		if err := h.askDrafts("ENG-1", n); err != nil {
			t.Fatal(err)
		}
		if v := h.task("ENG-1"); v.Stage != "Responding" || v.Group != "Needs you" || v.Flag != "drafts" || v.FlagDetail != want {
			t.Fatalf("task after %d drafts = %+v", n, v)
		}
	}
}

// clashConfig maps no Issue to a Repo, because two checkouts have its key.
type clashConfig struct{ fakeConfig }

func (clashConfig) RepoForIssue(_ context.Context, is Issue) (string, error) {
	return "", fmt.Errorf("%w for %s: 2 checkouts have the key acme/data: /a and /b", ErrNoRepo, is.Identifier)
}

func TestAddKeepsWhyAnIssueHasNoRepo(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) { d.Config = clashConfig{} })
	_, err := h.s.Handle(context.Background(), Request{Op: "add", Issue: "ENG-1"})
	want := "no Repo mapping for ENG-1: 2 checkouts have the key acme/data: /a and /b: pass a repo"
	if !errors.Is(err, ErrNoRepo) || err == nil || err.Error() != want {
		t.Fatalf("add: err %v, want %q", err, want)
	}
}

// askConfig fits each Issue to two Repos, and nothing in the Issue picks
// one. It keeps each Repo that the user picks.
type askConfig struct {
	fakeConfig
	picked *[]string
}

func (askConfig) RepoForIssue(_ context.Context, is Issue) (string, error) {
	return "", &RepoAsk{Issue: is.Identifier, Repos: []string{"acme/api", "acme/data"}}
}

func (c askConfig) PickedRepo(_ context.Context, is Issue, repo string) error {
	*c.picked = append(*c.picked, is.Identifier+" "+repo)
	return nil
}

// The CLI and the Board get the Repos to ask about through the socket.
func TestAnAddThatMustAskSendsTheReposOverTheSocket(t *testing.T) {
	var picked []string
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) { d.Config = askConfig{picked: &picked} })
	dir, err := os.MkdirTemp("", "lineup")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	path := filepath.Join(dir, "s.sock")
	go h.s.Serve(ctx, path)
	c := Client{Path: path}
	for range 200 {
		if err = c.Do(Request{Op: "add", Issue: "ENG-1"}, nil); err == nil || !strings.Contains(err.Error(), "not running") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var ask *RepoAsk
	if !errors.As(err, &ask) || ask.Issue != "ENG-1" || !slices.Equal(ask.Repos, []string{"acme/api", "acme/data"}) {
		t.Fatalf("add: err %#v, want a RepoAsk for ENG-1", err)
	}
	if want := "ENG-1 fits more than one Repo, so pick a Repo: acme/api, acme/data. Then run lineup add --repo <repo> ENG-1"; err.Error() != want {
		t.Fatalf("add: err %q, want %q", err, want)
	}
	if len(picked) != 0 {
		t.Fatalf("an add with no Repo recorded a pick: %q", picked)
	}
	var v TaskView
	if err := c.Do(Request{Op: "add", Issue: "ENG-1", Repo: "data"}, &v); err != nil || v.ID != "ENG-1" {
		t.Fatalf("add with the picked Repo: %+v %v", v, err)
	}
	if !slices.Equal(picked, []string{"ENG-1 /repos/acme/data"}) {
		t.Fatalf("picked %q, want the Repo that the user passed", picked)
	}
}

// The CLI and the Board get the count and the threshold to ask with through
// the socket (PROD-LIFE-003).
func TestAnAddAtTheThresholdSendsTheCountOverTheSocket(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) { d.Thresholds[lifecycle.ThresholdBuild] = 1 })
	h.do(Request{Op: "add", Issue: "ENG-1"})
	dir, err := os.MkdirTemp("", "lineup")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	path := filepath.Join(dir, "s.sock")
	go h.s.Serve(ctx, path)
	c := Client{Path: path}
	for range 200 {
		if err = c.Do(Request{Op: "add", Repo: "web", Text: "Fix map tooltip"}, nil); !errors.Is(err, ErrNotRunning) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var over *lifecycle.OverThresholdError
	if !errors.As(err, &over) || *over != (lifecycle.OverThresholdError{Kind: lifecycle.ThresholdBuild, Count: 1, Threshold: 1}) {
		t.Fatalf("add: err %#v, want build 1/1 over the threshold", err)
	}
	if q := over.Question(); q != "2 build Tasks, threshold 1. Start anyway?" {
		t.Fatalf("question %q", q)
	}
	var v TaskView
	if err := c.Do(Request{Op: "add", Repo: "web", Text: "Fix map tooltip", OverThreshold: true}, &v); err != nil || v.ID != "AH-1" {
		t.Fatalf("add with the yes: %+v %v", v, err)
	}
}

// The threshold op sets the threshold that the next add checks, and the
// Board view holds every kind in order, also a kind with no threshold.
func TestTheThresholdOpSetsWhatTheNextAddChecks(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	ctx := context.Background()
	for _, req := range []Request{{Op: "threshold", Key: "wip", Value: "2"}, {Op: "threshold", Key: "build", Value: "0"},
		{Op: "threshold", Key: "build", Value: "Off"}, {Op: "threshold", Key: "build"}} {
		if _, err := h.s.Handle(ctx, req); err == nil {
			t.Errorf("threshold %s %q: no error", req.Key, req.Value)
		}
	}
	h.do(Request{Op: "add", Issue: "ENG-1"})
	h.do(Request{Op: "threshold", Key: "build", Value: "1"})
	if _, err := h.s.Handle(ctx, Request{Op: "add", Issue: "ENG-2"}); err == nil || err.Error() != "over threshold: build 1/1" {
		t.Fatalf("add after the threshold op: %v, want over threshold: build 1/1", err)
	}
	h.do(Request{Op: "threshold", Key: "build", Value: "2"})
	h.do(Request{Op: "add", Issue: "ENG-2"})
	want := []ThresholdView{{Kind: lifecycle.ThresholdProjects}, {Kind: lifecycle.ThresholdBuild, Count: 2, Threshold: 2},
		{Kind: lifecycle.ThresholdReview}, {Kind: lifecycle.ThresholdQA}}
	if got := h.do(Request{Op: "ls"}).(BoardView).Thresholds; !slices.Equal(got, want) {
		t.Fatalf("thresholds %+v, want %+v", got, want)
	}
}

// PROD-LIFE-024: the threshold op with off turns the build threshold off, so
// each add starts with no yes, past any count. The line reads build 3, no
// threshold, and the other kinds keep their thresholds.
func TestTheBuildThresholdOffNeverAsks(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) {
		d.Thresholds[lifecycle.ThresholdBuild], d.Thresholds[lifecycle.ThresholdReview] = 1, 3
	})
	h.do(Request{Op: "add", Issue: "ENG-1"})
	h.do(Request{Op: "threshold", Key: "build", Value: "off"})
	for _, id := range []string{"ENG-2", "ENG-3"} {
		if _, err := h.s.Handle(context.Background(), Request{Op: "add", Issue: id}); err != nil {
			t.Fatalf("add %s with the build threshold off: %v", id, err)
		}
	}
	v := h.do(Request{Op: "ls"}).(BoardView)
	if b := v.Threshold(lifecycle.ThresholdBuild); b.String() != "build 3, no threshold" || b.Over() {
		t.Fatalf("build line %q over %v, want build 3, no threshold", b, b.Over())
	}
	if r := v.Threshold(lifecycle.ThresholdReview); r.Threshold != 3 {
		t.Fatalf("review threshold %d, want 3: off of build changes no other kind", r.Threshold)
	}
	h.do(Request{Op: "threshold", Key: "build", Value: "3"})
	if _, err := h.s.Handle(context.Background(), Request{Op: "add", Issue: "ENG-4"}); err == nil || err.Error() != "over threshold: build 3/3" {
		t.Fatalf("add after the threshold is 3 again: %v, want over threshold: build 3/3", err)
	}
}

// noCheckoutConfig has no checkout, so it maps no Issue to a Repo.
type noCheckoutConfig struct{ fakeConfig }

func (noCheckoutConfig) RepoForIssue(_ context.Context, is Issue) (string, error) {
	return "", fmt.Errorf("%w for %s", ErrNoRepo, is.Identifier)
}

func TestAddTakesAGitHubIssueOfARepositoryWithNoCheckout(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) { d.Config = noCheckoutConfig{} })
	_, err := h.s.Handle(context.Background(), Request{Op: "add", Issue: "upstream/tool#3", Kind: KindGitHub})
	if want := "no Repo mapping for upstream/tool#3: pass a repo"; !errors.Is(err, ErrNoRepo) || err.Error() != want {
		t.Fatalf("add with no repo: err %v, want %q", err, want)
	}
	v := h.do(Request{Op: "add", Issue: "upstream/tool#3", Kind: KindGitHub, Repo: "issues"}).(TaskView)
	if v.ID != "upstream/tool#3" || v.Stage != "Working" {
		t.Fatalf("add with a repo: %+v", v)
	}
	if ids := boardIDs(h.do(Request{Op: "ls"}).(BoardView)); len(ids) != 1 || ids[0] != "upstream/tool#3" {
		t.Fatalf("Tasks = %v", ids)
	}
}

// The ticket of a Task is its Issue's description from the Tracker, and the
// ticket of an ad hoc Task is its request (PROD-BOARD-012).
func TestTheTicketIsTheIssueDescriptionOrTheRequest(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.working()
	adHoc := h.do(Request{Op: "add", Repo: "web", Text: "Fix map tooltip"}).(TaskView)
	for id, want := range map[string]string{"ENG-1": "Description of ENG-1", adHoc.ID: "Fix map tooltip"} {
		if got := h.do(Request{Op: "ticket", Task: id}); got != want {
			t.Errorf("ticket %s = %q, want %q", id, got, want)
		}
	}
}

// lineup show lists the files that a build Task's worktree changed. A review
// Task, and a build Task whose worktree is gone, list none (PROD-WORKER-016).
func TestShowListsTheFilesThatABuildTaskChanged(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.working()
	h.gh.setReview(openPR(7, "h1"))
	h.review(prURL7)
	h.waitTab("claude reviewing")
	build, review := h.task("ENG-1").Worktree, h.task("PR-7").Worktree
	if build == "" || review == "" {
		t.Fatalf("worktrees %q and %q, want both", build, review)
	}
	changed := []string{"README.md", "models/billing.sql"}
	h.wt.mu.Lock()
	h.wt.files = map[string][]string{build: changed, review: {"src/tooltip.ts"}}
	h.wt.mu.Unlock()

	if d := h.do(Request{Op: "show", Task: "ENG-1"}).(TaskDetail); !slices.Equal(d.Files, changed) {
		t.Fatalf("show ENG-1 files = %q, want %q", d.Files, changed)
	}
	if d := h.do(Request{Op: "show", Task: "PR-7"}).(TaskDetail); d.Files != nil {
		t.Fatalf("show PR-7 files = %q, want none for a review Task", d.Files)
	}
	h.wt.lose(build)
	if d := h.do(Request{Op: "show", Task: "ENG-1"}).(TaskDetail); d.Files != nil {
		t.Fatalf("show ENG-1 files = %q, want none when the worktree is gone", d.Files)
	}
}

// The CLI and the Board can name a Task in any case. A GitHub name ignores
// case, so owner/repo#12 matches in any case too.
func TestEachOpFindsATaskByItsIDInAnyCase(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil)
	h.working()
	h.do(Request{Op: "steer", Task: "eng-1", Text: "use a dual write"})
	d := h.do(Request{Op: "show", Task: "Eng-1"}).(TaskDetail)
	if d.ID != "ENG-1" || d.Events[len(d.Events)-1].Detail != "use a dual write" {
		t.Fatalf("show Eng-1 = %s with events %+v, want ENG-1 and its steer", d.ID, d.Events)
	}

	h.do(Request{Op: "add", Issue: "acme/issues#3", Kind: KindGitHub, Repo: "issues"})
	if _, err := h.s.Handle(context.Background(), Request{Op: "add", Issue: "ACME/issues#3", Kind: KindGitHub, Repo: "issues"}); err == nil || !strings.Contains(err.Error(), "already on the Board") {
		t.Fatalf("add ACME/issues#3 over acme/issues#3: err = %v, want already on the Board", err)
	}
	h.do(Request{Op: "set", Task: "ACME/Issues#3", Key: "skill", Value: "tdd"})
	if v := h.do(Request{Op: "show", Task: "Acme/ISSUES#3"}).(TaskDetail); v.ID != "acme/issues#3" || v.Skill != "tdd" {
		t.Fatalf("show Acme/ISSUES#3 = %+v, want acme/issues#3 with the skill tdd", v.TaskView)
	}

	h.do(Request{Op: "close", Task: "eNg-1"})
	h.waitStage("ENG-1", lifecycle.Done)

	_, err := h.s.Handle(context.Background(), Request{Op: "show", Task: "eng-99"})
	if !errors.Is(err, lifecycle.ErrUnknownTask) || !strings.Contains(err.Error(), "ENG-99") {
		t.Fatalf("show eng-99: err = %v, want ErrUnknownTask that names ENG-99", err)
	}
}
