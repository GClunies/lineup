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
		{Start: dayOf(1), Done: 1, Merged: 1, FirstPass: 1, Usage: Usage{Input: 5, Output: 50}},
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
	if total := (StatsRow{Started: 2, Done: 3, Merged: 1, FirstPass: 1, Usage: Usage{Input: 5, Output: 157, CacheRead: 70, AgentSeconds: 60}}); st.Total != total {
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
		{"repo in another case", StatsQuery{Repo: "ACME/Data"}, StatsRow{Started: 1, Done: 2, Merged: 1, FirstPass: 1, Usage: Usage{Input: 5, Output: 157, CacheRead: 70, AgentSeconds: 60}}, 0},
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

// firstPassBoard is a Scheduler at statsNow with these Done Tasks, each with
// the events of its life:
//   - F-1 merged its PR 2 days ago in one Working round.
//   - F-2 merged its PR 2 days ago after a steer.
//   - F-3 merged its PR yesterday after a CI debug round.
//   - F-4 merged its PR yesterday after a Responding round from Ready to land.
//   - F-5 merged its PR yesterday after the old plan Stages and one Working round.
//   - F-6 closed its PR yesterday in one Working round.
//   - R-1 reviewed a PR that merged 2 days ago.
func firstPassBoard(t *testing.T) *harness {
	ev := func(signal, from, to string) store.Event { return store.Event{Signal: signal, From: from, To: to} }
	lives := []struct {
		rec    Record
		events []store.Event
	}{
		{statsRec("F-1", lifecycle.KindBuild, lifecycle.OutcomeMerged, ago(3), ago(2), "acme/data"), []store.Event{
			ev("add", "", "Working"), ev("status", "Working", "Working"), ev("done", "Working", "CI running"),
			ev("pr-seen", "CI running", "Ready to land"), ev("pr-merged", "Ready to land", "Done"),
		}},
		{statsRec("F-2", lifecycle.KindBuild, lifecycle.OutcomeMerged, ago(3), ago(2), "acme/data"), []store.Event{
			ev("add", "", "Working"), ev("steer", "Working", "Working"), ev("done", "Working", "CI running"),
			ev("pr-merged", "CI running", "Done"),
		}},
		{statsRec("F-3", lifecycle.KindBuild, lifecycle.OutcomeMerged, ago(3), ago(1), "acme/data"), []store.Event{
			ev("start", "Queued", "Working"), ev("done", "Working", "CI running"), ev("ci-failed", "CI running", "CI debug"),
			ev("pushed", "CI debug", "CI running"), ev("pr-merged", "CI running", "Done"),
		}},
		{statsRec("F-4", lifecycle.KindBuild, lifecycle.OutcomeMerged, ago(3), ago(1), "acme/data"), []store.Event{
			ev("add", "", "Working"), ev("done", "Working", "CI running"), ev("pr-seen", "CI running", "Ready to land"),
			ev("review-commented", "Ready to land", "Responding"), ev("pushed", "Responding", "CI running"),
			ev("pr-merged", "CI running", "Done"),
		}},
		{statsRec("F-5", lifecycle.KindBuild, lifecycle.OutcomeMerged, ago(3), ago(1), "acme/data"), []store.Event{
			ev("add", "", "Queued"), ev("start", "Queued", "Planning"), ev("done", "Planning", "Plan review"),
			ev("plan-approved", "Plan review", "Working"), ev("done", "Working", "CI running"), ev("pr-merged", "CI running", "Done"),
		}},
		{statsRec("F-6", lifecycle.KindBuild, lifecycle.OutcomeClosed, ago(3), ago(1), "acme/data"), []store.Event{
			ev("add", "", "Working"), ev("done", "Working", "CI running"), ev("task-closed", "CI running", "Done"),
		}},
		{statsRec("R-1", lifecycle.KindReview, lifecycle.OutcomeMerged, ago(3), ago(2), "other/web"), []store.Event{
			ev("add", "", "Reviewing"), ev("done", "Reviewing", "Review ready"), ev("pr-merged", "Review ready", "Done"),
		}},
	}
	seed := func(st *store.Store) {
		for _, l := range lives {
			for i := range l.events {
				l.events[i].TaskID, l.events[i].At = l.rec.ID, l.rec.StageSince
			}
			data, _ := json.Marshal(l.rec)
			st.Save(l.rec.ID, data, l.events)
		}
	}
	return newHarness(t, filepath.Join(t.TempDir(), "state.db"), seed, func(d *Deps) { d.Now = func() time.Time { return statsNow } })
}

func TestStatsCountsTheMergedPRsThatLandedInOnePass(t *testing.T) {
	st := statsOf(t, firstPassBoard(t), StatsQuery{Since: ago(6), By: "day"})
	type count struct{ merged, firstPass int }
	want := map[string]count{dayOf(2): {2, 1}, dayOf(1): {3, 1}}
	for _, r := range st.Rows {
		if got := (count{r.Merged, r.FirstPass}); got != want[r.Start] {
			t.Errorf("%s: merged %d, first pass %d, want %+v", r.Start, r.Merged, r.FirstPass, want[r.Start])
		}
	}
	if st.Total.Merged != 5 || st.Total.FirstPass != 2 {
		t.Errorf("total: merged %d, first pass %d, want 5 and 2: F-1 and F-5", st.Total.Merged, st.Total.FirstPass)
	}
}

func TestStatsFailsWhenItCannotReadTheEvents(t *testing.T) {
	h := firstPassBoard(t)
	h.st.Close()
	if _, err := h.s.Handle(t.Context(), Request{Op: "stats", Stats: &StatsQuery{Since: ago(6), By: "day"}}); err == nil {
		t.Error("stats on a closed store: no error")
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
		st := tally(by, first, last, recs, usage, make([]bool, len(recs)))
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
