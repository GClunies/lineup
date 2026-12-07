package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

func TestLineupLogSendsItsFlags(t *testing.T) {
	c, got := fakeScheduler(t, map[string]scheduler.Response{"log": dataReply(t, scheduler.Log{By: "week"})})
	if err := cmdLog(c, []string{"--by", "week", "--since", "2026-11-01"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	reqs := got()
	if len(reqs) != 1 || reqs[0].Log == nil {
		t.Fatalf("requests %+v, want one log", reqs)
	}
	if q := reqs[0].Log; q.By != "week" || q.Repo != "" || q.Kind != nil || !q.Since.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local)) {
		t.Errorf("query = %+v", q)
	}
}

func TestLineupLogAsksForYesterdayAndTodayByDefault(t *testing.T) {
	c, got := fakeScheduler(t, map[string]scheduler.Response{"log": dataReply(t, scheduler.Log{By: "day"})})
	if err := cmdLog(c, nil, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	q := got()[0].Log
	if want := time.Now().AddDate(0, 0, -1); q.By != "day" || q.Since.Sub(want).Abs() > time.Minute {
		t.Errorf("query = %+v, want by day since about %s", q, want)
	}
}

func TestLineupLogRefusesABadFlag(t *testing.T) {
	for _, args := range [][]string{{"--by", "year"}, {"--since", "soon"}, {"--since", "0d"}, {"extra"}} {
		c, got := fakeScheduler(t, nil)
		if err := cmdLog(c, args, &bytes.Buffer{}); !errors.Is(err, errUsage) {
			t.Errorf("lineup log %v: err %v, want a usage error", args, err)
		}
		if reqs := got(); len(reqs) != 0 {
			t.Errorf("lineup log %v sent %+v", args, reqs)
		}
	}
}

const (
	pr42    = "https://github.com/acme/data/pull/42"
	issue9  = "https://linear.app/acme/issue/ENG-9"
	issue15 = "https://linear.app/acme/issue/ENG-15"
)

var dayLog = scheduler.Log{
	By: "day", Since: "2026-12-06",
	Periods: []scheduler.LogPeriod{
		{
			Start: "2026-12-06",
			Done: []scheduler.LogItem{
				{ID: "ENG-12", Kind: lifecycle.KindBuild, Title: "Backfill events", Status: "merged", PR: 42, URL: pr42},
				{ID: "ENG-9", Kind: lifecycle.KindBuild, Title: "Drop the old cron", Status: "closed", URL: issue9},
			},
			QA:     []scheduler.LogItem{{ID: "QA-ENG-12", Kind: lifecycle.KindQA, Title: "Backfill events", Status: "failed", PR: 42, URL: pr42}},
			Merged: 1, Usage: scheduler.Usage{Input: 268, Output: 83615, CacheWrite: 634187, CacheRead: 22427257, AgentSeconds: 18752},
		},
		{
			Start:   "2026-12-07",
			Reviews: []scheduler.LogItem{{ID: "PR-88", Kind: lifecycle.KindReview, Title: "Fix the nav", Status: "reviewed", PR: 88, URL: "https://github.com/other/web/pull/88"}},
			QA:      []scheduler.LogItem{{ID: "QA-ENG-12", Kind: lifecycle.KindQA, Title: "Backfill events", Status: "accepted", PR: 42, URL: pr42}},
			Merged:  2, Usage: scheduler.Usage{Output: 920000, AgentSeconds: 90000},
		},
		{Start: "2026-12-08"},
	},
	NeedsYou: []scheduler.LogItem{
		{ID: "ENG-14", Kind: lifecycle.KindBuild, Title: "Split the loader", Status: "Ready to land", PR: 44, URL: "https://github.com/acme/data/pull/44"},
		{ID: "ENG-15", Kind: lifecycle.KindBuild, Title: "Pick the base", Status: "question: which base do I use?", URL: issue15},
		{ID: "LOCAL-3", Kind: lifecycle.KindBuild, Title: "Tidy the docs", Status: "stopped"},
	},
	UsageUnknown: 2,
}

func TestLineupLogPrintsEachDayThenTheTasksThatNeedYou(t *testing.T) {
	c, _ := fakeScheduler(t, map[string]scheduler.Response{"log": dataReply(t, dayLog)})
	var out bytes.Buffer
	if err := cmdLog(c, nil, &out); err != nil {
		t.Fatal(err)
	}
	want := "Sunday 2026-12-06\n" +
		"  Done\n" +
		"    ENG-12  merged  " + pr42 + "  Backfill events\n" +
		"    ENG-9   closed  " + issue9 + "   Drop the old cron\n" +
		"  QA\n" +
		"    QA-ENG-12  failed  " + pr42 + "  Backfill events\n" +
		"  1 PR merged · 268 input · 83.6k output · 634k cache write · 22.4M cache read · 5h 12m agent time\n" +
		"\n" +
		"Monday 2026-12-07\n" +
		"  Reviews\n" +
		"    PR-88  reviewed  https://github.com/other/web/pull/88  Fix the nav\n" +
		"  QA\n" +
		"    QA-ENG-12  accepted  " + pr42 + "  Backfill events\n" +
		"  2 PRs merged · 0 input · 920k output · 0 cache write · 0 cache read · 25h 0m agent time\n" +
		"\n" +
		"Tuesday 2026-12-08\n" +
		"  Nothing Done, reviewed, or verified.\n" +
		"  0 PRs merged · 0 input · 0 output · 0 cache write · 0 cache read · 0s agent time\n" +
		"\n" +
		"Needs you\n" +
		"  ENG-14   Ready to land  https://github.com/acme/data/pull/44  Split the loader\n" +
		"  ENG-15   question       " + issue15 + "  Pick the base\n" +
		strings.Repeat(" ", 64) + "which base do I use?\n" +
		"  LOCAL-3  stopped                                              Tidy the docs\n" +
		"\n" +
		"Skipped the usage of 2 Tasks: it is unknown.\n"
	if out.String() != want {
		t.Errorf("lineup log printed\n%s\nwant\n%s", out.String(), want)
	}
}

func TestLineupLogNamesTheWeekOrTheMonthAndAnEmptyNeedsYou(t *testing.T) {
	for by, head := range map[string]string{"week": "Week of 2026-11-30\n", "month": "2026-11\n"} {
		start := map[string]string{"week": "2026-11-30", "month": "2026-11-01"}[by]
		c, _ := fakeScheduler(t, map[string]scheduler.Response{"log": dataReply(t, scheduler.Log{By: by, Periods: []scheduler.LogPeriod{{Start: start}}})})
		var out bytes.Buffer
		if err := cmdLog(c, []string{"--by", by}, &out); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(out.String(), head) || !strings.HasSuffix(out.String(), "\n\nNeeds you: nothing.\n") {
			t.Errorf("lineup log --by %s printed\n%s\nwant it to start %q and end with Needs you: nothing.", by, out.String(), head)
		}
	}
}

func TestLineupLogJSONPrintsTheSameData(t *testing.T) {
	c, _ := fakeScheduler(t, map[string]scheduler.Response{"log": dataReply(t, dayLog)})
	var out bytes.Buffer
	if err := cmdLog(c, []string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var got scheduler.Log
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(dayLog)
	if again, _ := json.Marshal(got); !bytes.Equal(again, want) {
		t.Errorf("lineup log --json printed %s, want %s", out.String(), want)
	}
	for _, key := range []string{
		`"by":"day","since":"2026-12-06","periods":[{"start":"2026-12-06","done":[{"id":"ENG-12","kind":"build","title":"Backfill events","status":"merged","pr":42,"url":"` + pr42 + `"`,
		`"prs_merged":1,"input_tokens":268,"output_tokens":83615,"cache_write_tokens":634187,"cache_read_tokens":22427257,"agent_seconds":18752}`,
		`"needs_you":[`, `"status":"question: which base do I use?"`, `"usage_unknown":2`,
	} {
		if !strings.Contains(out.String(), key) {
			t.Errorf("lineup log --json printed %s, want %s in it", out.String(), key)
		}
	}
}

func TestUsageListsLineupLog(t *testing.T) {
	if !strings.Contains(usage, "lineup log [--by day|week|month] [--since <duration or date>] [--json]") {
		t.Error("the usage text has no lineup log")
	}
	if clientCommands["log"] == nil {
		t.Error("lineup log is not a client command")
	}
}
