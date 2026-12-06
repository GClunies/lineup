package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// replayGH is a gh stand-in that prints a recorded GraphQL response.
func replayGH(t *testing.T, fixture string) *github.Client {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "internal", "github", "testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "gh")
	os.WriteFile(bin, []byte("#!/bin/sh\ncat "+abs+"\n"), 0o755)
	return &github.Client{Bin: bin}
}

// The fixture is a recorded poll of four umbrella/data PRs. Each level follows
// the transition table for a review Task added at the given time.
func TestTheRecordedReviewPollGivesTheTablesSignals(t *testing.T) {
	p := &githubPort{c: replayGH(t, "review_poll.json"), viewer: "octocat"}
	keys := []scheduler.ReviewKey{{Repo: "umbrella/data", Number: 4916}, {Repo: "umbrella/data", Number: 4915}, {Repo: "umbrella/data", Number: 4911}, {Repo: "umbrella/data", Number: 4959}}
	prs, err := p.ReviewPRs(context.Background(), keys)
	if err != nil {
		t.Fatal(err)
	}
	day := func(d string) time.Time { v, _ := time.Parse(time.RFC3339, d+"T00:00:00Z"); return v }
	cases := []struct {
		number int
		added  time.Time
		want   lifecycle.Signal
	}{
		{4916, day("2026-11-04"), lifecycle.PRReviewed{}}, // COMMENTED on 11-04
		{4916, day("2026-11-05"), nil},                    // that review came before the Task
		{4915, day("2026-11-05"), lifecycle.PRMerged{}},
		{4911, day("2026-11-05"), lifecycle.PRClosed{}},
		{4959, day("2026-11-05"), lifecycle.PRReviewed{}},
	}
	for _, c := range cases {
		pr, ok := prs[scheduler.ReviewKey{Repo: "umbrella/data", Number: c.number}]
		if !ok {
			t.Fatalf("#%d missing", c.number)
		}
		if got := pr.Level(c.added, false); got != c.want {
			t.Errorf("#%d added %s: %v, want %v", c.number, c.added.Format(time.DateOnly), got, c.want)
		}
	}

	pending := &githubPort{c: replayGH(t, "review_poll_pending.json"), viewer: "octocat"}
	prs, err = pending.ReviewPRs(context.Background(), keys[:1])
	if err != nil {
		t.Fatal(err)
	}
	if got := prs[keys[0]].Level(day("2026-11-01"), false); got != nil {
		t.Fatalf("a pending review gave %v", got)
	}
}

func TestAReviewedPRMapsToTheCheckoutWhoseOriginIsItsRepository(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	checkout := gitCheckout(t, filepath.Join(home, "code", "umbrella", "data"), "git@github.com:umbrella/data.git")
	p := configPort{cfg: loadConfig(t, "roots = [\"~/code\"]\n")}
	if repo, ok := p.RepoForGitHub("umbrella/data"); !ok || repo != checkout {
		t.Fatalf("repo %q %v, want %s", repo, ok, checkout)
	}
	if _, ok := p.RepoForGitHub("umbrella/backend"); ok {
		t.Fatal("a repository with no checkout mapped to a Repo")
	}
}

// The CI debug Worker reads the Standing, so it leaves the optional checks alone.
func TestACIDebugWorkerSeesWhichChecksGate(t *testing.T) {
	claudeOnPath(t)
	p := harnessPort{cfg: loadConfig(t, "")}
	spec := scheduler.WorkerSpec{
		Task: "ENG-1", Stage: lifecycle.CIDebug, Repo: t.TempDir(), Branch: "ada/eng-1", Name: "ENG-1 Fix the tooltip",
		PRURL: "https://github.com/umbrella/data/pull/7", Standing: lifecycle.Standing{Failed: []string{"test"}, Optional: []string{"lint"}},
	}
	prompt, err := p.Prompt(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "keep it from landing: test.") || !strings.Contains(prompt, "optional checks failed too: lint.") || !strings.Contains(prompt, "`lineup ask ENG-1 ") {
		t.Fatalf("prompt = %s", prompt)
	}
}

func TestABuildWorkerKeepsTheModelOfWorking(t *testing.T) {
	claudeOnPath(t)
	p := harnessPort{cfg: loadConfig(t, "[defaults.stage.default]\nmodel = \"d\"\n[defaults.stage.working]\nmodel = \"w\"\neffort = \"max\"\n[defaults.stage.ci_debug]\nskill = \"diagnosing-bugs\"\n")}
	spec := scheduler.WorkerSpec{Task: "ENG-1", Stage: lifecycle.CIDebug, Repo: t.TempDir(), Branch: "ada/eng-1",
		Name: "ENG-1 Fix the tooltip", Conversation: "0b6f8f0e-3c1a-4b8e-9d2f-5a7c1e4b9d20"}
	prompt, err := p.Prompt(context.Background(), spec)
	if err != nil || !strings.HasPrefix(prompt, "/diagnosing-bugs ") {
		t.Fatalf("CI debug prompt %q, err %v, want the CI debug skill", prompt, err)
	}
	argv, _, err := p.Command(context.Background(), spec, "")
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(argv, "--model"); i < 0 || argv[i+1] != "w" || argv[i+3] != "max" {
		t.Fatalf("argv = %q, want the model and effort of Working", argv)
	}
	if i := slices.Index(argv, "--resume"); i < 0 || argv[i+1] != spec.Conversation {
		t.Fatalf("argv = %q, want --resume %s", argv, spec.Conversation)
	}
}

// Done is a Stage of both Kinds, so the spec's Kind picks the settings of a
// Done build Task's Worker.
func TestADoneBuildWorkerResumesWithTheSettingsOfWorking(t *testing.T) {
	claudeOnPath(t)
	p := harnessPort{cfg: loadConfig(t, "[defaults.stage.working]\nmodel = \"w\"\n[defaults.stage.reviewing]\nmodel = \"r\"\n")}
	spec := scheduler.WorkerSpec{Task: "ENG-1", Kind: lifecycle.KindBuild, Stage: lifecycle.Done, Repo: t.TempDir(),
		Worktree: "/worktrees/eng-1", Name: "ENG-1 Fix the tooltip", Conversation: "0b6f8f0e-3c1a-4b8e-9d2f-5a7c1e4b9d20"}
	argv, _, err := p.Command(context.Background(), spec, "")
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(argv, "--model"); i < 0 || argv[i+1] != "w" {
		t.Fatalf("argv = %q, want the model of Working", argv)
	}
	if slices.ContainsFunc(argv, func(a string) bool { return strings.HasPrefix(a, "--add-dir") }) {
		t.Fatalf("argv = %q, want no review worktree", argv)
	}
	spec.ReadOnly = true
	if argv, _, err = p.Command(context.Background(), spec, ""); err != nil || !slices.Contains(argv, "--disallowedTools=Bash,Edit,Write,NotebookEdit,EnterWorktree") {
		t.Fatalf("read-only argv = %q, err %v, want the tools that write files denied", argv, err)
	}
}

func TestAReviewWorkerReadsTheReviewWorktreeFromTheMainCheckout(t *testing.T) {
	claudeBin := claudeOnPath(t)
	cfg := loadConfig(t, "[defaults.stage.reviewing]\neffort = \"max\"\n")
	p := harnessPort{cfg: cfg}
	spec := scheduler.WorkerSpec{
		Kind: lifecycle.KindReview, Stage: lifecycle.Reviewing, Repo: t.TempDir(), Worktree: "/repos/umbrella/data.review-pr-4955",
		PRURL: "https://github.com/umbrella/data/pull/4955", Overrides: map[string]string{"pr": "true"},
		Conversation: "0b6f8f0e-3c1a-4b8e-9d2f-5a7c1e4b9d20", Name: "R-1 data#4955 Fix the tooltip",
	}
	prompt, err := p.Prompt(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	argv, _, err := p.Command(context.Background(), spec, prompt)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(argv, "--add-dir=/repos/umbrella/data.review-pr-4955") || !slices.Contains(argv, "max") {
		t.Fatalf("argv = %q", argv)
	}
	if i := slices.Index(argv, "--session-id"); i < 0 || argv[i+1] != spec.Conversation {
		t.Fatalf("argv = %q, want --session-id %s", argv, spec.Conversation)
	}
	if argv[len(argv)-1] != prompt || !strings.HasPrefix(prompt, "/pr-review https://github.com/umbrella/data/pull/4955\n") || !strings.Contains(prompt, "At Step 5, wait for the user's decisions") {
		t.Fatalf("prompt = %s", prompt)
	}
	// A queue's review asks Review or Skip first (PROD-REVIEW-022).
	queued := spec
	queued.Queue = "mine"
	if prompt, err := p.Prompt(context.Background(), queued); err != nil || strings.HasPrefix(prompt, "/pr-review") || !strings.Contains(prompt, "run `lineup reviews skip https://github.com/umbrella/data/pull/4955`") {
		t.Fatalf("queue review prompt %q, err %v, want Review or Skip first", prompt, err)
	}

	// A reopened Worker resumes the conversation with the Reviewing settings and no prompt.
	model := argv[slices.Index(argv, "--model")+1]
	spec.Stage = lifecycle.ReviewReady
	if prompt, err := p.Prompt(context.Background(), spec); err != nil || prompt != "" {
		t.Fatalf("Review ready prompt %q, err %v, want none", prompt, err)
	}
	argv, _, err = p.Command(context.Background(), spec, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{claudeBin, "--model", model, "--effort", "max", "--resume", spec.Conversation, "--name", spec.Name, "--settings", `{"statusLine":{"type":"command","command":"lineup statusline","padding":0,"refreshInterval":10}}`, "--allowedTools=Bash(lineup ask:*),Bash(lineup reviews skip:*)", "--add-dir=/repos/umbrella/data.review-pr-4955"}
	if !slices.Equal(argv, want) {
		t.Fatalf("reopen argv = %q, want %q", argv, want)
	}
	spec.Conversation = ""
	if _, _, err := p.Command(context.Background(), spec, ""); err == nil {
		t.Fatal("a reopen with no conversation got a command")
	}
}

// fakeScheduler answers each request with the reply for its op. The returned
// function lists the requests so far.
func fakeScheduler(t *testing.T, replies map[string]scheduler.Response) (scheduler.Client, func() []scheduler.Request) {
	t.Helper()
	dir, _ := os.MkdirTemp("", "lu")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var got []scheduler.Request
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			var req scheduler.Request
			if json.NewDecoder(bufio.NewReader(conn)).Decode(&req) == nil {
				mu.Lock()
				got = append(got, req)
				mu.Unlock()
				json.NewEncoder(conn).Encode(replies[req.Op])
			}
			conn.Close()
		}
	}()
	return scheduler.Client{Path: sock}, func() []scheduler.Request {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

func reviewReply(t *testing.T, action scheduler.ReviewAction) scheduler.Response {
	data, err := json.Marshal(scheduler.ReviewResult{TaskView: scheduler.TaskView{ID: "R-1", Repo: "data", Stage: "Reviewing", Title: "data#4955 Pull the base images"}, Action: action})
	if err != nil {
		t.Fatal(err)
	}
	return scheduler.Response{OK: true, Data: data}
}

func TestLineupReviewStartsANewReview(t *testing.T) {
	c, got := fakeScheduler(t, map[string]scheduler.Response{"review": reviewReply(t, scheduler.ReviewAdded)})
	var out bytes.Buffer
	if err := cmdReview(c, []string{"https://github.com/umbrella/data/pull/4955"}, &out); err != nil {
		t.Fatal(err)
	}
	if reqs := got(); len(reqs) != 1 || reqs[0].Op != "review" || reqs[0].URL != "https://github.com/umbrella/data/pull/4955" {
		t.Fatalf("requests = %+v", reqs)
	}
	if out.String() != "R-1 reviewing in data: data#4955 Pull the base images\n" {
		t.Fatalf("out = %q", out.String())
	}
}

// lineup review sends the user's yes only with --over-threshold, before or
// after the PR (PROD-REVIEW-004).
func TestLineupReviewOverThresholdSendsTheYes(t *testing.T) {
	const url = "https://github.com/umbrella/data/pull/4955"
	for _, c := range []struct {
		args []string
		yes  bool
	}{
		{[]string{url}, false},
		{[]string{"--over-threshold", url}, true},
		{[]string{url, "--over-threshold"}, true},
	} {
		sched, got := fakeScheduler(t, map[string]scheduler.Response{"review": reviewReply(t, scheduler.ReviewAdded)})
		if err := cmdReview(sched, c.args, io.Discard); err != nil {
			t.Fatalf("%q: %v", c.args, err)
		}
		want := scheduler.Request{Op: "review", URL: url, OverThreshold: c.yes}
		if reqs := got(); len(reqs) != 1 || !reflect.DeepEqual(reqs[0], want) {
			t.Errorf("%q: requests %+v, want %+v", c.args, reqs, want)
		}
	}
	over := &lifecycle.OverThresholdError{Kind: lifecycle.ThresholdReview, Count: 3, Threshold: 3}
	sched, _ := fakeScheduler(t, map[string]scheduler.Response{"review": {Error: over.Error(), Over: over}})
	var refused *lifecycle.OverThresholdError
	if err := cmdReview(sched, []string{url}, io.Discard); !errors.As(err, &refused) || *refused != *over {
		t.Fatalf("a review past the threshold: err %v, want %v", err, over)
	}
	for _, args := range [][]string{nil, {url, url}, {"--over-threshold"}, {"--bogus", url}} {
		if err := cmdReview(sched, args, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("lineup review %q: %v, want the usage", args, err)
		}
	}
}

func TestLineupReviewOfAnOpenReviewFocusesIt(t *testing.T) {
	c, got := fakeScheduler(t, map[string]scheduler.Response{"review": reviewReply(t, scheduler.ReviewOpen), "focus": {OK: true}})
	var out bytes.Buffer
	if err := cmdReview(c, []string{"umbrella/data#4955"}, &out); err != nil {
		t.Fatal(err)
	}
	if reqs := got(); len(reqs) != 2 || reqs[1].Op != "focus" || reqs[1].Task != "R-1" {
		t.Fatalf("requests = %+v, want review then focus R-1", reqs)
	}
	if !strings.HasPrefix(out.String(), "R-1 is already open (Reviewing)") {
		t.Fatalf("out = %q", out.String())
	}
}

func TestLineupReviewOfAStoppedReviewRestartsItWithoutFocus(t *testing.T) {
	c, got := fakeScheduler(t, map[string]scheduler.Response{"review": reviewReply(t, scheduler.ReviewRestarted), "focus": {OK: true}})
	var out bytes.Buffer
	if err := cmdReview(c, []string{"umbrella/data#4955"}, &out); err != nil {
		t.Fatal(err)
	}
	if reqs := got(); len(reqs) != 1 || reqs[0].Op != "review" {
		t.Fatalf("requests = %+v, want review alone", reqs)
	}
	if want := "R-1 restarted: data#4955 Pull the base images\n"; out.String() != want {
		t.Fatalf("out = %q, want %q", out.String(), want)
	}
}

// A reopened Worker opens a new tab later, so the CLI reports it and focuses nothing.
func TestLineupReviewOfAClosedWorkerReopensItWithoutFocus(t *testing.T) {
	c, got := fakeScheduler(t, map[string]scheduler.Response{"review": reviewReply(t, scheduler.ReviewReopened), "focus": {OK: true}})
	var out bytes.Buffer
	if err := cmdReview(c, []string{"umbrella/data#4955"}, &out); err != nil {
		t.Fatal(err)
	}
	if reqs := got(); len(reqs) != 1 || reqs[0].Op != "review" {
		t.Fatalf("requests = %+v, want review alone", reqs)
	}
	if want := "R-1 reopened: data#4955 Pull the base images\n"; out.String() != want {
		t.Fatalf("out = %q, want %q", out.String(), want)
	}
}

// A review Task has no branch, so lineup show prints no empty branch.
func TestLineupShowOfAReviewPrintsNoBranch(t *testing.T) {
	data, err := json.Marshal(scheduler.TaskDetail{TaskView: scheduler.TaskView{ID: "R-1", Repo: "data", Stage: "Reviewing", Title: "data#4955 Pull the base images"}})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := fakeScheduler(t, map[string]scheduler.Response{"show": {OK: true, Data: data}})
	var out bytes.Buffer
	if err := cmdShow(c, []string{"R-1"}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "R-1  data#4955 Pull the base images\nReviewing in data\nusage  unknown\n"; out.String() != want {
		t.Fatalf("out = %q, want %q", out.String(), want)
	}
}

func TestLineupShowPrintsTheLandingBar(t *testing.T) {
	data, err := json.Marshal(scheduler.TaskDetail{TaskView: scheduler.TaskView{ID: "ENG-590", Repo: "data", Stage: "Ready to land", Title: "Add billing model"},
		Branch: "ada/eng-590-billing", Bar: []string{"✓ required checks passed", "! optional checks failed: lint"}})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := fakeScheduler(t, map[string]scheduler.Response{"show": {OK: true, Data: data}})
	var out bytes.Buffer
	if err := cmdShow(c, []string{"ENG-590"}, &out); err != nil {
		t.Fatal(err)
	}
	want := "ENG-590  Add billing model\nReady to land in data (ada/eng-590-billing)\nLanding bar\n  ✓ required checks passed\n  ! optional checks failed: lint\nusage  unknown\n"
	if out.String() != want {
		t.Fatalf("out = %q, want %q", out.String(), want)
	}
}

// lineup show prints the files that a build Task changed after the Landing
// bar, and no block when the Task changed none.
func TestLineupShowPrintsTheChangedFiles(t *testing.T) {
	head := "ENG-590  Add billing model\nReady to land in data (ada/eng-590-billing)\nLanding bar\n  ✓ required checks passed\n"
	for _, tc := range []struct {
		files []string
		want  string
	}{
		{[]string{"README.md", "models/billing.sql"}, head + "Changed files\n  README.md\n  models/billing.sql\nusage  unknown\n"},
		{nil, head + "usage  unknown\n"},
	} {
		data, err := json.Marshal(scheduler.TaskDetail{TaskView: scheduler.TaskView{ID: "ENG-590", Repo: "data", Stage: "Ready to land", Title: "Add billing model"},
			Branch: "ada/eng-590-billing", Bar: []string{"✓ required checks passed"}, Files: tc.files})
		if err != nil {
			t.Fatal(err)
		}
		c, _ := fakeScheduler(t, map[string]scheduler.Response{"show": {OK: true, Data: data}})
		var out bytes.Buffer
		if err := cmdShow(c, []string{"ENG-590"}, &out); err != nil {
			t.Fatal(err)
		}
		if out.String() != tc.want {
			t.Errorf("files %q: out = %q, want %q", tc.files, out.String(), tc.want)
		}
	}
}

// waitingBoard is a Board at the review threshold, where two PRs wait.
func waitingBoard() scheduler.BoardView {
	return scheduler.BoardView{
		Thresholds: []scheduler.ThresholdView{{Kind: lifecycle.ThresholdBuild, Count: 2, Threshold: 5}, {Kind: lifecycle.ThresholdReview, Count: 3, Threshold: 3}},
		ReviewsWait: []scheduler.WaitingReview{
			{Queue: "team", URL: "https://github.com/umbrella/data/pull/4945", Repo: "umbrella/data", Number: 4945, Title: "Write the usage logs again"},
			{Queue: "platform", URL: "https://github.com/umbrella/web/pull/12", Repo: "umbrella/web", Number: 12, Title: "Fix the map"},
		},
	}
}

// lineup reviews start names each PR that waits and asks once: with no
// --over-threshold it fails with over threshold, and with it, it starts
// exactly the PRs that it named (PROD-REVIEW-020, PROD-LIFE-003).
func TestLineupReviewsStartNamesEachPRThatWaitsAndAsksOnce(t *testing.T) {
	started := dataReply(t, []scheduler.TaskView{{ID: "PR-4945", Title: "data#4945 Write the usage logs again"}, {ID: "PR-12", Title: "web#12 Fix the map"}})
	sched, got := fakeScheduler(t, map[string]scheduler.Response{"ls": dataReply(t, waitingBoard()), "reviews-start": started})
	var out bytes.Buffer
	err := cmdReviews(sched, []string{"start"}, &out)
	var over *lifecycle.OverThresholdError
	if !errors.As(err, &over) || *over != (lifecycle.OverThresholdError{Kind: lifecycle.ThresholdReview, Count: 3, Threshold: 3}) ||
		!strings.Contains(err.Error(), "lineup reviews start --over-threshold") {
		t.Fatalf("err %v, want over threshold: review 3/3 and the flag that gives the yes", err)
	}
	named := "2 reviews wait, review threshold 3:\n  data#4945 Write the usage logs again  (queue team)\n  web#12 Fix the map  (queue platform)\n"
	if out.String() != named {
		t.Fatalf("out %q, want %q", out.String(), named)
	}
	if reqs := got(); len(reqs) != 1 || reqs[0].Op != "ls" {
		t.Fatalf("requests %+v, want ls alone", reqs)
	}
	out.Reset()
	if err := cmdReviews(sched, []string{"start", "--over-threshold"}, &out); err != nil {
		t.Fatal(err)
	}
	want := scheduler.Request{Op: "reviews-start", URLs: []string{"https://github.com/umbrella/data/pull/4945", "https://github.com/umbrella/web/pull/12"}}
	if reqs := got(); len(reqs) != 3 || !reflect.DeepEqual(reqs[2], want) {
		t.Fatalf("requests %+v, want ls then %+v", reqs, want)
	}
	if want := named + "Started PR-4945: data#4945 Write the usage logs again\nStarted PR-12: web#12 Fix the map\n"; out.String() != want {
		t.Fatalf("out %q, want %q", out.String(), want)
	}
}

func TestLineupReviewsStartStartsOnlyTheNamedPRsThatWait(t *testing.T) {
	sched, got := fakeScheduler(t, map[string]scheduler.Response{"ls": dataReply(t, waitingBoard()),
		"reviews-start": dataReply(t, []scheduler.TaskView{{ID: "PR-4945", Title: "data#4945 Write the usage logs again"}})})
	var out bytes.Buffer
	args := []string{"start", "Umbrella/Data#4945", "umbrella/infra#3", "https://github.com/umbrella/data/pull/4945/files"}
	if err := cmdReviews(sched, args, io.Discard); err == nil || !strings.HasSuffix(err.Error(), ". lineup reviews start --over-threshold "+strings.Join(args[1:], " ")+" starts them") {
		t.Fatalf("err %v, want the same PRs in the hint", err)
	}
	if err := cmdReviews(sched, append(args, "--over-threshold"), &out); err != nil {
		t.Fatal(err)
	}
	want := scheduler.Request{Op: "reviews-start", URLs: []string{"https://github.com/umbrella/data/pull/4945"}}
	if reqs := got(); len(reqs) != 3 || !reflect.DeepEqual(reqs[2], want) {
		t.Fatalf("requests %+v, want ls then %+v", reqs, want)
	}
	wantOut := "umbrella/infra#3 does not wait.\n1 review waits, review threshold 3:\n  data#4945 Write the usage logs again  (queue team)\n" +
		"Started PR-4945: data#4945 Write the usage logs again\n"
	if out.String() != wantOut {
		t.Fatalf("out %q, want %q", out.String(), wantOut)
	}
}

func TestLineupReviewsStartWithNoPRThatWaitsStartsNothing(t *testing.T) {
	sched, got := fakeScheduler(t, map[string]scheduler.Response{"ls": dataReply(t, scheduler.BoardView{})})
	for _, args := range [][]string{{"start"}, {"start", "--over-threshold"}} {
		var out bytes.Buffer
		if err := cmdReviews(sched, args, &out); err != nil || out.String() != "No review waits.\n" {
			t.Errorf("lineup reviews %q: out %q err %v, want No review waits.", args, out.String(), err)
		}
	}
	for _, r := range got() {
		if r.Op != "ls" {
			t.Fatalf("a start with nothing waiting sent %+v", r)
		}
	}
	for _, args := range [][]string{{"--json", "start"}, {"start", "--bogus"}} {
		if err := cmdReviews(sched, args, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("lineup reviews %q: %v, want the usage", args, err)
		}
	}
	before := len(got())
	if err := cmdReviews(sched, []string{"start", "not a PR"}, io.Discard); err == nil || !strings.Contains(err.Error(), "not a GitHub PR URL") {
		t.Errorf("a bad PR: %v", err)
	}
	if len(got()) != before {
		t.Error("a bad PR sent a request")
	}
}

func reviewsReply(t *testing.T, v scheduler.ReviewsView) scheduler.Response {
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return scheduler.Response{OK: true, Data: data}
}

func TestLineupReviewsListsEachQueue(t *testing.T) {
	view := scheduler.ReviewsView{
		Paused: true, Threshold: 5, Started: 1,
		Queues: []scheduler.QueueView{{
			Name:    "platform",
			Started: []scheduler.TaskView{{ID: "R-12", Stage: "Review ready", Title: "data#4955 Pull the base images"}},
			Ranked: []github.Candidate{
				{PR: github.PullRequest{Repo: "umbrella/data", Number: 4960, Title: "Write the usage logs", Author: "hopper"}, Rereview: true},
				{PR: github.PullRequest{Repo: "umbrella/data", Number: 4919, Title: "Move the CSV readers", Author: "noether"}},
			},
		}},
		Skips:    []github.Skip{{URL: "https://github.com/umbrella/data/pull/4945", Title: "Write the usage logs again", At: time.Date(2026, 11, 9, 17, 0, 0, 0, time.UTC)}},
		Unmapped: []string{"no Repo mapping for umbrella/infra: no checkout below the roots has it as its origin"},
	}
	c, got := fakeScheduler(t, map[string]scheduler.Response{"reviews": reviewsReply(t, view)})
	var out bytes.Buffer
	if err := cmdReviews(c, nil, &out); err != nil {
		t.Fatal(err)
	}
	if reqs := got(); len(reqs) != 1 || reqs[0].Op != "reviews" {
		t.Fatalf("requests = %+v", reqs)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	want := [][]string{
		{"Reviews paused"},
		{"Reviews: 1/5 started"},
		{"Q: platform", "1 started"},
		{"R-12", "Review ready", "data#4955 Pull the base images"},
		{"1", "re-review", "data#4960 Write the usage logs", "hopper"},
		{"2", "data#4919 Move the CSV readers", "noether"},
		{"Skips: 1", "lineup reviews unskip <PR>"},
		{"umbrella/data#4945", "Write the usage logs again", "since 2026-11-09"},
		{"Unmapped", "umbrella/infra"},
	}
	if len(lines) != len(want) {
		t.Fatalf("out =\n%s", out.String())
	}
	for i, w := range want {
		for _, s := range w {
			if !strings.Contains(lines[i], s) {
				t.Errorf("line %d %q lacks %q", i+1, lines[i], s)
			}
		}
	}
	if strings.Contains(lines[5], "re-review") {
		t.Errorf("line 5 %q calls a first review a re-review", lines[4])
	}

	out.Reset()
	if err := cmdReviews(c, []string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var back scheduler.ReviewsView
	if err := json.Unmarshal(out.Bytes(), &back); err != nil || !reflect.DeepEqual(back, view) {
		t.Fatalf("--json = %s, %v", out.String(), err)
	}
}

func TestLineupReviewsPauseAndResume(t *testing.T) {
	c, got := fakeScheduler(t, map[string]scheduler.Response{"reviews-pause": {OK: true}, "reviews-resume": {OK: true}})
	var out bytes.Buffer
	for _, a := range []string{"pause", "resume"} {
		if err := cmdReviews(c, []string{a}, &out); err != nil {
			t.Fatal(err)
		}
	}
	if reqs := got(); len(reqs) != 2 || reqs[0].Op != "reviews-pause" || reqs[1].Op != "reviews-resume" {
		t.Fatalf("requests = %+v", reqs)
	}
	if !strings.HasPrefix(out.String(), "Review queues paused.") || !strings.Contains(out.String(), "\nReview queues resumed.\n") {
		t.Fatalf("out = %q", out.String())
	}
	for _, args := range [][]string{{"stop"}, {"--json", "pause"}, {"pause", "now"}} {
		if err := cmdReviews(c, args, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("lineup reviews %v: %v, want the usage", args, err)
		}
	}
	if n := len(got()); n != 2 {
		t.Fatalf("a usage error sent a request: %d requests", n)
	}
}

func skipReply(t *testing.T, res scheduler.SkipResult) scheduler.Response {
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	return scheduler.Response{OK: true, Data: data}
}

func TestLineupReviewsSkipAndUnskip(t *testing.T) {
	skipped := github.Skip{URL: "https://github.com/umbrella/data/pull/4945", Title: "Write the usage logs again"}
	cases := []struct {
		args  []string
		reply scheduler.SkipResult
		want  string
	}{
		{[]string{"skip", "umbrella/data#4945"}, scheduler.SkipResult{Skip: skipped, Changed: true},
			"Skipped umbrella/data#4945: Write the usage logs again. No queue picks it until you run lineup reviews unskip umbrella/data#4945.\n"},
		{[]string{"skip", "umbrella/data#4945"}, scheduler.SkipResult{Skip: skipped, Changed: true, Closed: "PR-4945"},
			"Skipped umbrella/data#4945: Write the usage logs again. No queue picks it until you run lineup reviews unskip umbrella/data#4945.\nClosed PR-4945.\n"},
		{[]string{"skip", "umbrella/data#4945"}, scheduler.SkipResult{Skip: skipped}, "umbrella/data#4945 is already skipped.\n"},
		{[]string{"skip", "https://github.com/Umbrella/Data/pull/4945/files"}, scheduler.SkipResult{Skip: skipped, Changed: true},
			"Skipped umbrella/data#4945: Write the usage logs again. No queue picks it until you run lineup reviews unskip umbrella/data#4945.\n"},
		{[]string{"unskip", "umbrella/data#4945"}, scheduler.SkipResult{Skip: skipped, Changed: true}, "Unskipped umbrella/data#4945. The queues can pick it again.\n"},
		{[]string{"unskip", "umbrella/data#4945"}, scheduler.SkipResult{}, "umbrella/data#4945 is not skipped.\n"},
	}
	for _, c := range cases {
		c1, got := fakeScheduler(t, map[string]scheduler.Response{"reviews-" + c.args[0]: skipReply(t, c.reply)})
		var out bytes.Buffer
		if err := cmdReviews(c1, c.args, &out); err != nil {
			t.Fatal(err)
		}
		if reqs := got(); len(reqs) != 1 || reqs[0].Op != "reviews-"+c.args[0] || reqs[0].URL != c.args[1] {
			t.Fatalf("requests = %+v", reqs)
		}
		if out.String() != c.want {
			t.Errorf("%v printed %q, want %q", c.args, out.String(), c.want)
		}
	}
	c, got := fakeScheduler(t, map[string]scheduler.Response{})
	for _, args := range [][]string{{"skip"}, {"skip", "a", "b"}, {"--json", "skip", "a"}, {"unskip"}} {
		if err := cmdReviews(c, args, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("lineup reviews %v: %v, want the usage", args, err)
		}
	}
	if n := len(got()); n != 0 {
		t.Fatalf("a usage error sent %d requests", n)
	}
}
