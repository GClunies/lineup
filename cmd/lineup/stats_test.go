package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

func TestSinceStartsTheWindowOnTheDayThatItNames(t *testing.T) {
	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.Local)
	for s, want := range map[string]time.Time{
		"7d":         time.Date(2026, 11, 28, 15, 0, 0, 0, time.Local),
		"1d":         now,
		"2w":         time.Date(2026, 11, 21, 15, 0, 0, 0, time.Local),
		"36h":        time.Date(2026, 12, 3, 3, 0, 0, 0, time.Local),
		"2026-11-01": time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local),
	} {
		got, err := sinceTime(s, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("--since %s = %s, %v, want %s", s, got, err, want)
		}
	}
	for _, s := range []string{"0d", "7x", "-3h", "2026-13-01", ""} {
		if _, err := sinceTime(s, now); err == nil {
			t.Errorf("--since %q: no error", s)
		}
	}
}

func TestLineupStatsSendsItsFlags(t *testing.T) {
	c, got := fakeScheduler(t, map[string]scheduler.Response{"stats": dataReply(t, scheduler.Stats{By: "week"})})
	if err := cmdStats(c, []string{"--by", "week", "--since", "2026-11-01", "--repo", "acme/data", "--kind", "review"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	reqs := got()
	if len(reqs) != 1 || reqs[0].Stats == nil {
		t.Fatalf("requests %+v, want one stats", reqs)
	}
	q := reqs[0].Stats
	if q.By != "week" || q.Repo != "acme/data" || q.Kind == nil || *q.Kind != lifecycle.KindReview ||
		!q.Since.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local)) {
		t.Errorf("query = %+v", q)
	}
}

func TestLineupStatsAsksForTheLast7DaysByDefault(t *testing.T) {
	c, got := fakeScheduler(t, map[string]scheduler.Response{"stats": dataReply(t, scheduler.Stats{By: "day"})})
	if err := cmdStats(c, nil, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	q := got()[0].Stats
	if want := time.Now().AddDate(0, 0, -6); q.By != "day" || q.Repo != "" || q.Kind != nil || q.Since.Sub(want).Abs() > time.Minute {
		t.Errorf("query = %+v, want by day since about %s", q, want)
	}
}

func TestLineupStatsRefusesABadFlag(t *testing.T) {
	for _, args := range [][]string{{"--repo", "data"}, {"--repo", "a/b/c"}, {"--kind", "ops"}, {"--since", "soon"}, {"extra"}} {
		c, _ := fakeScheduler(t, nil)
		if err := cmdStats(c, args, &bytes.Buffer{}); !errors.Is(err, errUsage) {
			t.Errorf("lineup stats %v: err %v, want a usage error", args, err)
		}
	}
}

var weekStats = scheduler.Stats{
	By: "week", Since: "2026-11-21",
	Rows: []scheduler.StatsRow{
		{Start: "2026-11-16", Started: 3, Done: 2, Merged: 1, FirstPass: 1, Usage: scheduler.Usage{Input: 268, Output: 83615, CacheWrite: 634187, CacheRead: 22427257, AgentSeconds: 18752}},
		{Start: "2026-11-23", Started: 12, Done: 10, Merged: 7, FirstPass: 3, Usage: scheduler.Usage{Input: 1200, Output: 920000, CacheWrite: 5100000, CacheRead: 210000000, AgentSeconds: 90000}},
		{Start: "2026-11-30", Started: 1},
	},
	Total:        scheduler.StatsRow{Started: 16, Done: 12, Merged: 8, FirstPass: 4, Usage: scheduler.Usage{Input: 1468, Output: 1003615, CacheWrite: 5734187, CacheRead: 232427257, AgentSeconds: 108752}},
	UsageUnknown: 2,
}

func TestLineupStatsPrintsARowForEachPeriodThenTheTotal(t *testing.T) {
	c, _ := fakeScheduler(t, map[string]scheduler.Response{"stats": dataReply(t, weekStats)})
	var out bytes.Buffer
	if err := cmdStats(c, []string{"--by", "week", "--since", "2w"}, &out); err != nil {
		t.Fatal(err)
	}
	want := "        week  started  done  merged  first pass  input  output  cache write  cache read  agent time\n" +
		"  2026-11-16        3     2       1        100%    268   83.6k         634k       22.4M      5h 12m\n" +
		"  2026-11-23       12    10       7         43%  1.20k    920k        5.10M        210M      25h 0m\n" +
		"  2026-11-30        1     0       0           -      0       0            0           0          0s\n" +
		"       total       16    12       8         50%  1.47k   1.00M        5.73M        232M     30h 12m\n" +
		"Skipped the usage of 2 Tasks: it is unknown. The Tasks count in started and done.\n"
	if out.String() != want {
		t.Errorf("lineup stats printed\n%q\nwant\n%q", out.String(), want)
	}
}

func TestLineupStatsJSONPrintsTheSameData(t *testing.T) {
	c, _ := fakeScheduler(t, map[string]scheduler.Response{"stats": dataReply(t, weekStats)})
	var out bytes.Buffer
	if err := cmdStats(c, []string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"by":"week","since":"2026-11-21"`,
		`{"start":"2026-11-16","tasks_started":3,"tasks_done":2,"prs_merged":1,"prs_first_pass":1,"input_tokens":268,"output_tokens":83615,"cache_write_tokens":634187,"cache_read_tokens":22427257,"agent_seconds":18752,"first_pass_rate":1}`,
		`{"start":"2026-11-30","tasks_started":1,"tasks_done":0,"prs_merged":0,"prs_first_pass":0,"input_tokens":0,"output_tokens":0,"cache_write_tokens":0,"cache_read_tokens":0,"agent_seconds":0,"first_pass_rate":null}`,
		`"total":{"tasks_started":16,"tasks_done":12,"prs_merged":8,"prs_first_pass":4,`, `"agent_seconds":108752,"first_pass_rate":0.5}`, `"usage_unknown":2`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("lineup stats --json printed %s, want %s in it", out.String(), want)
		}
	}
}

func TestUsageListsLineupStats(t *testing.T) {
	if !strings.Contains(usage, "lineup stats [--by day|week|month] [--since <duration or date>]") {
		t.Error("the usage text has no lineup stats")
	}
}
