package scheduler

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

var statsNow = time.Date(2026, 12, 4, 15, 0, 0, 0, time.Local)

// ago is n days before statsNow, at the same clock time.
func ago(n int) time.Time { return statsNow.AddDate(0, 0, -n) }

func dayOf(n int) string { return ago(n).Format(time.DateOnly) }

func statsRec(id string, kind lifecycle.Kind, outcome lifecycle.Outcome, created, done time.Time, slug string) Record {
	return Record{
		Task:  lifecycle.Task{ID: id, Kind: kind, Stage: lifecycle.Done, Outcome: outcome, Policy: testPolicy},
		Title: id, Repo: "/repos/" + slug, RepoSlug: slug, Session: "data", Conversation: "conv-" + id,
		CreatedAt: created, StageSince: done,
	}
}

// statsBoard is a Scheduler at statsNow with these Done Tasks:
//   - B-1, archived, merged its PR yesterday. It started 2 days ago.
//   - B-2 started 9 days ago, before the window, and closed its PR 3 days ago.
//   - B-3 merged 8 days ago, before the window.
//   - R-1 reviewed a PR that merged today. Its usage is unknown.
//   - Q-1 never started, so its outcome is removed.
func statsBoard(t *testing.T) *harness {
	b1 := statsRec("B-1", lifecycle.KindBuild, lifecycle.OutcomeMerged, ago(2), ago(1), "acme/data")
	b1.Archived = true
	recs := []Record{
		b1,
		statsRec("B-2", lifecycle.KindBuild, lifecycle.OutcomeClosed, ago(9), ago(3), "acme/data"),
		statsRec("B-3", lifecycle.KindBuild, lifecycle.OutcomeMerged, ago(10), ago(8), "acme/data"),
		statsRec("R-1", lifecycle.KindReview, lifecycle.OutcomeMerged, ago(0), ago(0), "other/web"),
		statsRec("Q-1", lifecycle.KindBuild, lifecycle.OutcomeRemoved, ago(1), ago(1), "acme/data"),
	}
	seed := func(st *store.Store) {
		for _, r := range recs {
			data, _ := json.Marshal(r)
			st.Save(r.ID, data, nil)
		}
	}
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), seed, func(d *Deps) { d.Now = func() time.Time { return statsNow } })
	h.hn.mu.Lock()
	h.hn.usage = map[string]DailyUsage{
		"conv-B-1": {dayOf(2): {Output: 100, AgentSeconds: 60}, dayOf(1): {Input: 5, Output: 50}},
		"conv-B-2": {dayOf(9): {Output: 1000}, dayOf(3): {Output: 7, CacheRead: 70}},
		"conv-B-3": {dayOf(8): {Output: 5000}},
		"conv-Q-1": {dayOf(1): {Output: 9000}},
	}
	h.hn.mu.Unlock()
	return h
}

func statsOf(t *testing.T, h *harness, q StatsQuery) Stats {
	t.Helper()
	return h.do(Request{Op: "stats", Stats: &q}).(Stats)
}

func TestStatsGivesEachDayOfTheWindowWhatTheWorkersSpentAndProduced(t *testing.T) {
	st := statsOf(t, statsBoard(t), StatsQuery{Since: ago(6), By: "day"})
	want := []StatsRow{
		{Start: dayOf(6)}, {Start: dayOf(5)}, {Start: dayOf(4)},
		{Start: dayOf(3), Done: 1, Usage: Usage{Output: 7, CacheRead: 70}},
		{Start: dayOf(2), Started: 1, Usage: Usage{Output: 100, AgentSeconds: 60}},
		{Start: dayOf(1), Done: 1, Merged: 1, Usage: Usage{Input: 5, Output: 50}},
		{Start: dayOf(0), Started: 1, Done: 1},
	}
	if len(st.Rows) != len(want) {
		t.Fatalf("rows = %+v, want %+v", st.Rows, want)
	}
	for i := range want {
		if st.Rows[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, st.Rows[i], want[i])
		}
	}
	if total := (StatsRow{Started: 2, Done: 3, Merged: 1, Usage: Usage{Input: 5, Output: 157, CacheRead: 70, AgentSeconds: 60}}); st.Total != total {
		t.Errorf("total = %+v, want %+v", st.Total, total)
	}
	if st.UsageUnknown != 1 {
		t.Errorf("usage unknown = %d, want 1: R-1", st.UsageUnknown)
	}
	if st.By != "day" || st.Since != dayOf(6) {
		t.Errorf("by %q since %q, want day since %s", st.By, st.Since, dayOf(6))
	}
}

func TestStatsCountsOnlyTheTasksOfTheRepoOrTheKind(t *testing.T) {
	h := statsBoard(t)
	review := lifecycle.KindReview
	for _, c := range []struct {
		name    string
		q       StatsQuery
		total   StatsRow
		unknown int
	}{
		{"kind review", StatsQuery{Kind: &review}, StatsRow{Started: 1, Done: 1}, 1},
		{"repo in another case", StatsQuery{Repo: "ACME/Data"}, StatsRow{Started: 1, Done: 2, Merged: 1, Usage: Usage{Input: 5, Output: 157, CacheRead: 70, AgentSeconds: 60}}, 0},
		{"repo of no Task", StatsQuery{Repo: "acme/none"}, StatsRow{}, 0},
	} {
		c.q.Since, c.q.By = ago(6), "week"
		st := statsOf(t, h, c.q)
		if st.Total != c.total || st.UsageUnknown != c.unknown {
			t.Errorf("%s: total %+v, unknown %d, want %+v, %d", c.name, st.Total, st.UsageUnknown, c.total, c.unknown)
		}
	}
}

func TestStatsRefusesAnUnknownPeriodOrAWindowAfterToday(t *testing.T) {
	h := statsBoard(t)
	for _, q := range []*StatsQuery{nil, {Since: ago(6), By: "year"}, {Since: statsNow.AddDate(0, 0, 1), By: "day"}} {
		if _, err := h.s.Handle(t.Context(), Request{Op: "stats", Stats: q}); err == nil {
			t.Errorf("stats %+v: no error", q)
		}
	}
}

func TestTallyGivesARowForEachWeekFromMondayAndEachMonth(t *testing.T) {
	first, last := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC) // a Thursday to a Friday
	at := func(d int, m time.Month) time.Time { return time.Date(2026, m, d, 12, 0, 0, 0, time.Local) }
	recs := []Record{
		{Task: lifecycle.Task{Stage: lifecycle.Working}, CreatedAt: at(24, time.November)}, // in the first week, before the window
		{Task: lifecycle.Task{Stage: lifecycle.Working}, CreatedAt: at(27, time.November)},
		{Task: lifecycle.Task{Stage: lifecycle.Working}, CreatedAt: at(1, time.December)},
	}
	usage := []DailyUsage{{"2026-11-24": {Output: 1}}, {"2026-11-27": {Output: 10}, "2026-11-30": {Output: 100}}, {}}
	for by, want := range map[string][]StatsRow{
		"week":  {{Start: "2026-11-23", Started: 1, Usage: Usage{Output: 10}}, {Start: "2026-11-30", Started: 1, Usage: Usage{Output: 100}}},
		"month": {{Start: "2026-11-01", Started: 1, Usage: Usage{Output: 110}}, {Start: "2026-12-01", Started: 1}},
	} {
		st := tally(by, first, last, recs, usage)
		if len(st.Rows) != len(want) {
			t.Fatalf("%s: rows = %+v, want %+v", by, st.Rows, want)
		}
		for i := range want {
			if st.Rows[i] != want[i] {
				t.Errorf("%s: row %d = %+v, want %+v", by, i, st.Rows[i], want[i])
			}
		}
	}
}
