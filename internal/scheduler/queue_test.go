package scheduler

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/lifecycle"
	"pgregory.net/rapid"
)

var queueDay = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

// queuePR is an open PR that wants the user's review. A larger age is older,
// so it ranks higher.
func queuePR(repo string, n, age int) github.PullRequest {
	return github.PullRequest{Repo: repo, Number: n, URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, n),
		Title: "PR", Author: "hopper", Head: fmt.Sprintf("h%d", n), Base: "main",
		CreatedAt: queueDay.Add(-time.Duration(age) * time.Hour)}
}

func reviewRec(id, queue, repo string, stage lifecycle.Stage, pr github.PullRequest) *Record {
	return &Record{Task: lifecycle.Task{ID: id, Kind: lifecycle.KindReview, Queue: queue, Stage: stage}, Repo: repo,
		Review: &ReviewPR{Repo: pr.Repo, Number: pr.Number, URL: pr.URL, Head: pr.Head}}
}

func addsOf(p fillPlan) []string {
	var out []string
	for _, a := range p.Add {
		out = append(out, fmt.Sprintf("%s %s#%d in %s", a.Queue, a.PR.Repo, a.PR.Number, a.Repo.Repo))
	}
	return out
}

func TestPlanFill(t *testing.T) {
	a1, a2, b3, c4 := queuePR("acme/a", 1, 30), queuePR("acme/a", 2, 20), queuePR("acme/b", 3, 10), queuePR("acme/c", 4, 5)
	x9 := queuePR("acme/x", 9, 99)
	rereview := b3
	rereview.Viewer = github.ViewerState{Reviewed: true, Requested: true}
	pushed := a1
	pushed.Head = "h1-new"
	repos := map[string]queueRepo{"acme/a": {Repo: "/repos/a"}, "acme/b": {Repo: "/repos/b"}, "acme/c": {Repo: "/repos/c"}}
	q := []Queue{{Name: "q"}}
	two := []Queue{{Name: "q1"}, {Name: "q2"}}

	cases := []struct {
		name    string
		in      fillInput
		wantAdd []string
	}{
		{"fills up to the threshold with the top-ranked PRs",
			fillInput{Queues: q, Threshold: 2, Found: map[string][]github.PullRequest{"q": {c4, b3, a1}}},
			[]string{"q acme/a#1 in /repos/a", "q acme/b#3 in /repos/b"}},
		{"starts at most one review in each Repo",
			fillInput{Queues: q, Threshold: 3, Found: map[string][]github.PullRequest{"q": {a1, a2, b3, c4}}},
			[]string{"q acme/a#1 in /repos/a", "q acme/b#3 in /repos/b", "q acme/c#4 in /repos/c"}},
		{"started reviews reach the threshold",
			fillInput{Queues: q, Threshold: 2, Records: []*Record{reviewRec("R-1", "q", "/repos/a", lifecycle.Reviewing, a1), reviewRec("R-2", "q", "/repos/b", lifecycle.ReviewReady, b3)},
				Found: map[string][]github.PullRequest{"q": {a1, b3, c4}}},
			nil},
		{"a lowered threshold stops nothing and starts nothing",
			fillInput{Queues: q, Threshold: 1, Records: []*Record{reviewRec("R-1", "q", "/repos/a", lifecycle.Reviewing, a1), reviewRec("R-2", "q", "/repos/b", lifecycle.Reviewing, b3)},
				Found: map[string][]github.PullRequest{"q": {a2}}},
			nil},
		{"a pause fills nothing",
			fillInput{Paused: true, Queues: q, Threshold: 3,
				Found: map[string][]github.PullRequest{"q": {a1, c4}}},
			nil},
		{"a queue that left the config fills nothing",
			fillInput{Queues: q, Threshold: 2, Records: []*Record{reviewRec("R-2", "old", "/repos/c", lifecycle.Reviewing, c4)},
				Found: map[string][]github.PullRequest{"q": {a1}, "old": {a2}}},
			[]string{"q acme/a#1 in /repos/a"}},
		{"a started review of a queue that left the config still counts",
			fillInput{Queues: q, Threshold: 1, Records: []*Record{reviewRec("R-2", "old", "/repos/c", lifecycle.Reviewing, c4)},
				Found: map[string][]github.PullRequest{"q": {a1}}},
			nil},
		{"a PR with no checkout is left out",
			fillInput{Queues: q, Threshold: 1, Found: map[string][]github.PullRequest{"q": {x9, a1}}},
			[]string{"q acme/a#1 in /repos/a"}},
		{"two queues that find one PR add it once",
			fillInput{Queues: two, Threshold: 2, Found: map[string][]github.PullRequest{"q1": {a1}, "q2": {a1, b3}}},
			[]string{"q1 acme/a#1 in /repos/a", "q2 acme/b#3 in /repos/b"}},
		{"two queues share the limit of one start in each Repo",
			fillInput{Queues: two, Threshold: 2, Found: map[string][]github.PullRequest{"q1": {a1}, "q2": {a2}}},
			[]string{"q1 acme/a#1 in /repos/a"}},
		{"a queue-1 PR is added above an older queue-2 PR",
			fillInput{Queues: two, Threshold: 1,
				Found: map[string][]github.PullRequest{"q1": {c4}, "q2": {b3}}},
			[]string{"q1 acme/c#4 in /repos/c"}},
		{"a PR that both queues match ranks and is added in queue 1 only",
			fillInput{Queues: two, Found: map[string][]github.PullRequest{"q1": {a1}, "q2": {a1, b3}}},
			[]string{"q1 acme/a#1 in /repos/a", "q2 acme/b#3 in /repos/b"}},
		{"the threshold caps the started reviews of all queues",
			fillInput{Queues: two, Threshold: 2, Records: []*Record{reviewRec("R-1", "q1", "/repos/a", lifecycle.Reviewing, a1)},
				Found: map[string][]github.PullRequest{"q1": {b3}, "q2": {c4}}},
			[]string{"q1 acme/b#3 in /repos/b"}},
		{"a review that the user asked for does not count",
			fillInput{Queues: two, Threshold: 1, Records: []*Record{reviewRec("R-1", "", "/repos/a", lifecycle.Reviewing, a1)},
				Found: map[string][]github.PullRequest{"q1": {b3}}},
			[]string{"q1 acme/b#3 in /repos/b"}},
		{"a full threshold leaves a new queue-1 PR waiting",
			fillInput{Queues: two, Threshold: 2, Records: []*Record{reviewRec("R-1", "q2", "/repos/a", lifecycle.Reviewing, a1), reviewRec("R-2", "q2", "/repos/b", lifecycle.Reviewing, b3)},
				Found: map[string][]github.PullRequest{"q1": {c4}, "q2": {x9}}},
			nil},
		{"a freed start goes to queue 1 before an older queue-2 PR",
			fillInput{Queues: two, Threshold: 2, Records: []*Record{reviewRec("R-1", "q2", "/repos/a", lifecycle.Reviewing, a1), reviewRec("R-2", "q2", "/repos/b", lifecycle.Done, b3)},
				Found: map[string][]github.PullRequest{"q1": {c4}, "q2": {queuePR("acme/b", 7, 99)}}},
			[]string{"q1 acme/c#4 in /repos/c"}},
		{"a review that the user asked for keeps its PR out and does not count",
			fillInput{Queues: q, Threshold: 1, Records: []*Record{reviewRec("R-1", "", "/repos/a", lifecycle.Reviewing, a1)},
				Found: map[string][]github.PullRequest{"q": {a1, b3}}},
			[]string{"q acme/b#3 in /repos/b"}},
		{"a Done review at the PR's head keeps it out",
			fillInput{Queues: q, Threshold: 1, Records: []*Record{reviewRec("R-1", "q", "/repos/a", lifecycle.Done, a1)},
				Found: map[string][]github.PullRequest{"q": {a1}}},
			nil},
		{"a Done review at an older head lets the PR back in",
			fillInput{Queues: q, Threshold: 1, Records: []*Record{reviewRec("R-1", "q", "/repos/a", lifecycle.Done, a1)},
				Found: map[string][]github.PullRequest{"q": {pushed}}},
			[]string{"q acme/a#1 in /repos/a"}},
		{"a re-review goes first, though another PR is older",
			fillInput{Queues: q, Threshold: 1, Found: map[string][]github.PullRequest{"q": {a1, rereview}}},
			[]string{"q acme/b#3 in /repos/b"}},
	}
	for _, c := range cases {
		c.in.Repos = repos
		p := planFill(c.in)
		if !slices.Equal(addsOf(p), c.wantAdd) {
			t.Errorf("%s: add %v, want add %v", c.name, addsOf(p), c.wantAdd)
		}
	}
}

// No fill passes the review threshold, and a review that the user asked for
// takes none of it (ARCH-REVIEW-002).
func TestPropertyAFillNeverPassesTheReviewThreshold(t *testing.T) {
	pool := []github.PullRequest{queuePR("acme/a", 1, 30), queuePR("acme/b", 2, 20), queuePR("acme/c", 3, 10), queuePR("acme/d", 4, 5)}
	repos := map[string]queueRepo{"acme/a": {Repo: "/repos/a"}, "acme/b": {Repo: "/repos/b"}, "acme/c": {Repo: "/repos/c"}, "acme/d": {Repo: "/repos/d"}}
	stages := []lifecycle.Stage{lifecycle.Reviewing, lifecycle.ReviewReady, lifecycle.Done}
	rapid.Check(t, func(t *rapid.T) {
		in := fillInput{Repos: repos, Threshold: rapid.IntRange(1, 3).Draw(t, "threshold"), Found: map[string][]github.PullRequest{}}
		for _, name := range []string{"q1", "q2"} {
			in.Queues = append(in.Queues, Queue{Name: name})
			in.Found[name] = rapid.SliceOf(rapid.SampledFrom(pool)).Draw(t, "found "+name)
		}
		for i := range rapid.IntRange(0, 4).Draw(t, "started") {
			queue := rapid.SampledFrom([]string{"", "q1", "q2", "old"}).Draw(t, "queue")
			pr := queuePR("acme/z", 100+i, 1)
			in.Records = append(in.Records, reviewRec(fmt.Sprintf("R-%d", i), queue, "/repos/z", rapid.SampledFrom(stages).Draw(t, "stage"), pr))
		}
		before := queueStarted(in.Records)
		if adds := len(planFill(in).Add); adds > 0 && before+adds > in.Threshold {
			t.Fatalf("%d started and %d adds, past the threshold %d", before, adds, in.Threshold)
		}
	})
}

func TestPlanFillRanksEachQueueAlsoWhilePaused(t *testing.T) {
	a1, b3, x9 := queuePR("acme/a", 1, 30), queuePR("acme/b", 3, 10), queuePR("acme/x", 9, 99)
	p := planFill(fillInput{
		Paused: true, Queues: []Queue{{Name: "q"}}, Threshold: 3,
		Records: []*Record{reviewRec("R-1", "q", "/repos/a", lifecycle.Reviewing, a1)},
		Found:   map[string][]github.PullRequest{"q": {b3, a1, x9}},
		Repos:   map[string]queueRepo{"acme/a": {Repo: "/repos/a"}, "acme/b": {Repo: "/repos/b"}},
	})
	var got []int
	for _, c := range p.Ranked["q"] {
		got = append(got, c.PR.Number)
	}
	if !slices.Equal(got, []int{3}) {
		t.Fatalf("ranked %v, want only #3: #1 has an open review, and #9 has no checkout", got)
	}
}

// queueHarness runs a Scheduler with the queues, the review threshold, and no
// poll tick, so that a test runs each fill itself.
func queueHarness(t *testing.T, threshold int, queues ...Queue) *harness {
	return newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) {
		d.Queues, d.PollInterval = queues, time.Hour
		d.Thresholds[lifecycle.ThresholdReview] = threshold
	})
}

func authorQueue(name, author string) Queue {
	return Queue{Name: name, Filter: github.Filter{Base: github.QueuePRs, Repo: []string{"acme/data"}, Author: []string{author}}}
}

// reviews lists the review Tasks on the Board as "<id> #<number> <stage>".
func (h *harness) reviews() []string {
	h.t.Helper()
	var out []string
	for _, v := range h.do(Request{Op: "ls"}).(BoardView).Tasks {
		if v.Kind == lifecycle.KindReview {
			out = append(out, fmt.Sprintf("%s #%d %s", v.ID, v.PRNumber, v.Stage))
		}
	}
	return out
}

func TestRepeatedFillsInOneStateAddEachReviewOnce(t *testing.T) {
	h := queueHarness(t, 2, authorQueue("q1", "hopper"), authorQueue("q2", "ada"))
	p7, p8 := queuePR("acme/data", 7, 30), queuePR("acme/data", 8, 20)
	h.gh.found = map[string][]github.PullRequest{"q1": {p7, p8}, "q2": {p8, p7}}
	// q1 owns both PRs. A fill starts one review in a Repo, so #8 starts in
	// the second fill, and no fill adds a PR twice.
	want := [][]string{
		{"PR-7 #7 Reviewing"},
		{"PR-7 #7 Reviewing", "PR-8 #8 Reviewing"},
		{"PR-7 #7 Reviewing", "PR-8 #8 Reviewing"},
		{"PR-7 #7 Reviewing", "PR-8 #8 Reviewing"},
	}
	for i, w := range want {
		h.s.fill(context.Background())
		if got := h.reviews(); !slices.Equal(got, w) {
			t.Fatalf("after fill %d: %v, want %v", i+1, got, w)
		}
	}
	for i, ss := range h.gh.searchCalls() {
		if len(ss) != 2 || ss[0].Key != "q1" || ss[1].Key != "q2" || !strings.Contains(ss[0].Query, "author:hopper") {
			t.Fatalf("search %d = %+v, want both queues in one call", i+1, ss)
		}
	}
}

func TestTheTickFillsAQueueOnce(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) {
		d.Queues = []Queue{authorQueue("q", "hopper")}
		d.Thresholds[lifecycle.ThresholdReview] = 1
	})
	h.gh.mu.Lock()
	h.gh.found = map[string][]github.PullRequest{"q": {queuePR("acme/data", 7, 30), queuePR("acme/data", 8, 20)}}
	h.gh.mu.Unlock()
	eventually(t, "the tick's fill", func() bool { return len(h.reviews()) == 1 })
	after := len(h.gh.searchCalls())
	eventually(t, "five more fills", func() bool { return len(h.gh.searchCalls()) >= after+5 })
	if got := h.reviews(); !slices.Equal(got, []string{"PR-7 #7 Reviewing"}) {
		t.Fatalf("reviews %v, want one review of #7", got)
	}
	eventually(t, "the review worktree", func() bool { h.wt.mu.Lock(); defer h.wt.mu.Unlock(); return len(h.wt.added) == 1 })
	h.wt.mu.Lock()
	defer h.wt.mu.Unlock()
	if !slices.Equal(h.wt.added, []int{7}) {
		t.Fatalf("review worktrees for %v, want #7 once", h.wt.added)
	}
}

func TestAFillThatIsDueWhileAnotherRunsIsSkipped(t *testing.T) {
	h := queueHarness(t, 3, authorQueue("q", "hopper"))
	hold := make(chan struct{})
	h.gh.found, h.gh.hold = map[string][]github.PullRequest{"q": {queuePR("acme/data", 7, 30)}}, hold
	first := make(chan struct{})
	go func() { h.s.fill(context.Background()); close(first) }()
	eventually(t, "the first fill's search", func() bool { return len(h.gh.searchCalls()) == 1 })

	second := make(chan struct{})
	go func() { h.s.fill(context.Background()); close(second) }()
	select {
	case <-second:
	case <-time.After(time.Second):
		t.Fatal("the second fill waited for the first")
	}
	if n := len(h.gh.searchCalls()); n != 1 {
		t.Fatalf("%d searches, want the second fill skipped", n)
	}
	close(hold)
	<-first
	if got := h.reviews(); !slices.Equal(got, []string{"PR-7 #7 Reviewing"}) {
		t.Fatalf("reviews %v, want the first fill's review", got)
	}
	h.s.fill(context.Background())
	if n := len(h.gh.searchCalls()); n != 2 {
		t.Fatalf("%d searches, want a fill after the first one ends to run", n)
	}
}

func TestOnlyAFullPollFills(t *testing.T) {
	h := queueHarness(t, 1, authorQueue("q", "hopper"))
	h.gh.found = map[string][]github.PullRequest{"q": {queuePR("acme/data", 7, 30)}}
	h.s.poll(context.Background(), []string{"R-9"})
	if n, got := len(h.gh.searchCalls()), h.reviews(); n != 0 || len(got) != 0 {
		t.Fatalf("a poll for one Task searched %d times and added %v", n, got)
	}
	h.s.poll(context.Background(), nil)
	if got := h.reviews(); !slices.Equal(got, []string{"PR-7 #7 Reviewing"}) {
		t.Fatalf("a full poll added %v, want PR-7", got)
	}
}

func TestAFillLeavesOutAPRThatTheTitleRegexesDrop(t *testing.T) {
	q := authorQueue("q", "hopper")
	q.Filter.IncludeRegex, q.Filter.ExcludeRegex = `^[A-Z]+-\d`, "^HLESS-"
	h := queueHarness(t, 2, q)
	excluded, kept, noTicket := queuePR("acme/data", 9, 99), queuePR("acme/data", 7, 30), queuePR("acme/data", 8, 40)
	excluded.Title, kept.Title, noTicket.Title = "HLESS-12 Move the loaders", "DATA-7 Write the usage logs", "Write the usage logs"
	h.gh.found = map[string][]github.PullRequest{"q": {excluded, kept, noTicket}}
	h.s.fill(context.Background())
	if got := h.reviews(); !slices.Equal(got, []string{"PR-7 #7 Reviewing"}) {
		t.Fatalf("reviews %v, want only #7: #8 has no ticket and #9 starts with HLESS-", got)
	}
}

func TestAFillLeavesOutAPRWithNoCheckout(t *testing.T) {
	h := queueHarness(t, 1, authorQueue("q", "hopper"))
	h.gh.found = map[string][]github.PullRequest{"q": {queuePR("acme/other", 9, 99), queuePR("acme/data", 7, 30)}}
	h.s.fill(context.Background())
	if got := h.reviews(); !slices.Equal(got, []string{"PR-7 #7 Reviewing"}) {
		t.Fatalf("reviews %v, want #7: acme/other has no checkout", got)
	}
	v := h.do(Request{Op: "reviews"}).(ReviewsView)
	if len(v.Unmapped) != 1 || !strings.Contains(v.Unmapped[0], "acme/other") {
		t.Fatalf("unmapped %q, want acme/other named", v.Unmapped)
	}
}

func TestAFillReadsTeamMembersOnceAnHour(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), nil, func(d *Deps) {
		d.Queues, d.PollInterval = []Queue{{Name: "q", Filter: github.Filter{Base: github.QueuePRs, AuthorTeam: []string{"acme/eng"}}}}, time.Hour
		d.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	})
	h.gh.members = map[string][]string{"acme/eng": {"ada"}}
	for range 3 {
		h.s.fill(context.Background())
	}
	mu.Lock()
	now = now.Add(time.Hour)
	mu.Unlock()
	h.s.fill(context.Background())
	if h.gh.memberCalls != 2 {
		t.Fatalf("%d team reads in 4 fills over an hour, want 2", h.gh.memberCalls)
	}
	for _, ss := range h.gh.searchCalls() {
		if !strings.Contains(ss[0].Query, "author:ada") {
			t.Fatalf("query %q lacks the team's member", ss[0].Query)
		}
	}
}

func TestAPauseHoldsEveryFillAcrossARestart(t *testing.T) {
	db := filepath.Join(t.TempDir(), "state.db")
	opts := func(d *Deps) {
		d.Queues, d.PollInterval = []Queue{authorQueue("q", "hopper")}, time.Hour
		d.Thresholds[lifecycle.ThresholdReview] = 1
	}
	found := map[string][]github.PullRequest{"q": {queuePR("acme/data", 7, 30), queuePR("acme/data", 8, 20)}}
	h := newHarness(t, db, nil, opts)
	h.gh.found = found
	ctx := context.Background()

	h.s.fill(ctx)
	v := h.do(Request{Op: "reviews"}).(ReviewsView)
	if q := v.Queues[0]; v.Paused || len(q.Started) != 1 || q.Started[0].ID != "PR-7" || len(q.Ranked) != 1 || q.Ranked[0].PR.Number != 8 {
		t.Fatalf("reviews = %+v, want PR-7 started and #8 waiting", v)
	}

	h.do(Request{Op: "reviews-pause"})
	if !h.do(Request{Op: "ls"}).(BoardView).ReviewsPaused {
		t.Fatal("the Board does not show the pause")
	}
	if got := h.reviews(); !slices.Equal(got, []string{"PR-7 #7 Reviewing"}) {
		t.Fatalf("after the pause: %v, want PR-7 still reviewing", got)
	}
	h.waitTab("claude reviewing")
	h.do(Request{Op: "close", Task: "PR-7"})
	h.waitStage("PR-7", lifecycle.Done)
	eventually(t, "PR-7's cleanup", func() bool { return len(h.reviewsRemoved()) == 1 })
	searched := len(h.gh.searchCalls())
	h.s.fill(ctx)
	if got := h.reviews(); !slices.Equal(got, []string{"PR-7 #7 Done"}) || len(h.gh.searchCalls()) != searched {
		t.Fatalf("a paused fill gave %v and searched %d times, want nothing", got, len(h.gh.searchCalls())-searched)
	}
	if v := h.do(Request{Op: "reviews"}).(ReviewsView); !v.Paused || len(v.Queues[0].Ranked) != 1 || v.Queues[0].Ranked[0].PR.Number != 8 {
		t.Fatalf("paused reviews = %+v, want #8 waiting", v)
	}

	h.cancel()
	h2 := newHarness(t, db, nil, opts)
	h2.gh.found = found
	if !h2.do(Request{Op: "ls"}).(BoardView).ReviewsPaused {
		t.Fatal("the pause did not hold across a restart")
	}
	h2.s.fill(ctx)
	if got := h2.reviews(); !slices.Equal(got, []string{"PR-7 #7 Done"}) {
		t.Fatalf("a fill after the restart gave %v", got)
	}
	h2.do(Request{Op: "reviews-resume"})
	h2.s.fill(ctx)
	if got := h2.reviews(); !slices.Equal(got, []string{"PR-7 #7 Done", "PR-8 #8 Reviewing"}) {
		t.Fatalf("after the resume: %v, want PR-8 for #8", got)
	}
	if h2.do(Request{Op: "ls"}).(BoardView).ReviewsPaused {
		t.Fatal("the Board still shows the pause")
	}
}

// workerState waits until the Task's Worker reports state.
func (h *harness) workerState(id, state string) {
	h.t.Helper()
	eventually(h.t, id+" worker "+state, func() bool {
		var got string
		h.s.call(func() { got = h.s.recs[id].WorkerState })
		return got == state
	})
}

func TestARenameThatTheTitleRegexesDropEndsTheQueuesReview(t *testing.T) {
	q := authorQueue("q", "hopper")
	q.Filter.ExcludeRegex = "^HLESS-"
	h := queueHarness(t, 1, q)
	pr := queuePR("acme/data", 7, 30)
	pr.Title = "Write the usage logs"
	h.gh.found = map[string][]github.PullRequest{"q": {pr}}
	snap := openPR(7, pr.Head)
	snap.Title = pr.Title
	h.gh.setReview(snap)
	h.s.fill(context.Background())
	worker := h.waitTab("claude reviewing")
	h.writeFindings(7, pr.Head)
	h.status(worker.BlockID, "working")
	h.status(worker.BlockID, "done")
	h.waitStage("PR-7", lifecycle.ReviewReady)

	// The author adds a ticket that the queue excludes while the Worker can
	// be posting the user's decided review, so the review waits for it.
	h.status(worker.BlockID, "working")
	h.workerState("PR-7", "working")
	pr.Title, snap.Title = "HLESS-701 Write the usage logs", "HLESS-701 Write the usage logs"
	h.gh.mu.Lock()
	h.gh.found = map[string][]github.PullRequest{"q": {pr}}
	h.gh.mu.Unlock()
	h.gh.setReview(snap)
	h.s.poll(context.Background(), nil)
	if v := h.task("PR-7"); v.Stage != lifecycle.ReviewReady.String() {
		t.Fatalf("stage %s while the Worker works, want Review ready", v.Stage)
	}

	// The queue's exclude_regex is the user's ask to drop the PR, as a skip is.
	h.rex.mu.Lock()
	h.rex.asked = true
	h.rex.mu.Unlock()
	h.status(worker.BlockID, "idle")
	h.workerState("PR-7", "idle")
	h.s.poll(context.Background(), nil)
	h.waitStage("PR-7", lifecycle.Done)
	if v := h.task("PR-7"); v.Outcome != "skipped" {
		t.Fatalf("outcome %q, want skipped", v.Outcome)
	}
	if got := h.reviews(); !slices.Equal(got, []string{"PR-7 #7 Done"}) {
		t.Fatalf("reviews %v, want no new review of the renamed PR", got)
	}
}

func TestATitleThatTheQueuesDropKeepsAReviewTheUserAskedFor(t *testing.T) {
	q := authorQueue("q", "hopper")
	q.Filter.ExcludeRegex = "^HLESS-"
	h := queueHarness(t, 1, q)
	snap := openPR(7, "h1")
	snap.Title = "HLESS-701 Write the usage logs"
	h.gh.setReview(snap)
	h.review(prURL7)
	h.waitTab("claude reviewing")
	h.s.poll(context.Background(), nil)
	if v := h.task("PR-7"); v.Stage != lifecycle.Reviewing.String() {
		t.Fatalf("stage %s, want the requested review left running", v.Stage)
	}
}
