package scheduler

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

const (
	pr12   = "https://github.com/acme/data/pull/12"
	pr14   = "https://github.com/acme/data/pull/14"
	pr7    = "https://github.com/other/web/pull/7"
	pr8    = "https://github.com/other/web/pull/8"
	issue2 = "https://linear.app/acme/issue/B-2"
	issue5 = "https://linear.app/acme/issue/B-5"
	proj1  = "https://linear.app/acme/project/billing"
)

// logBoard is a Scheduler at statsNow, a Friday, with these Tasks:
//   - B-1, archived, merged PR 12 yesterday.
//   - B-2 closed today, after L-1. It has an Issue and no PR.
//   - B-3 merged 3 days ago, before a window of 2 days.
//   - L-1, a Lead, ended today. Its Project has a URL.
//   - R-1 reviewed PR 7 today. Its usage is unknown.
//   - R-2 ended today when its PR merged before a review.
//   - QA-B-1 failed yesterday, and the user accepted it today.
//   - QA-B-3 closed today with no verdict.
//   - X-1 never started, so its outcome is removed.
//   - B-4 is Ready to land with PR 14.
//   - B-5 has the setup failed flag.
//   - R-3 is Review ready for PR 8.
//   - B-6 waits in CI running.
func logBoard(t *testing.T) *harness {
	t.Helper()
	b1 := statsRec("B-1", lifecycle.KindBuild, lifecycle.OutcomeMerged, ago(2), ago(1), "acme/data")
	b1.Archived, b1.PR = true, &PRSnapshot{Number: 12, URL: pr12}
	b2 := statsRec("B-2", lifecycle.KindBuild, lifecycle.OutcomeClosed, ago(5), ago(0), "acme/data")
	b2.Issue = &Issue{ID: "B-2", URL: issue2}
	l1 := statsRec("L-1", lifecycle.KindLead, lifecycle.OutcomeNone, ago(3), agoHours(0, 2), "acme/data")
	l1.Project = &Project{Name: "Billing", URL: proj1}
	r1 := statsRec("R-1", lifecycle.KindReview, lifecycle.OutcomeReviewed, ago(1), agoHours(0, 1), "other/web")
	r1.Review = &ReviewPR{Repo: "other/web", Number: 7, URL: pr7}
	r2 := statsRec("R-2", lifecycle.KindReview, lifecycle.OutcomeMerged, ago(1), ago(0), "other/web")
	q1 := statsRec("QA-B-1", lifecycle.KindQA, lifecycle.OutcomeAccepted, ago(1), agoHours(0, 1), "acme/data")
	q1.PR = &PRSnapshot{Number: 12, URL: pr12}
	q3 := statsRec("QA-B-3", lifecycle.KindQA, lifecycle.OutcomeClosed, ago(3), ago(0), "acme/data")
	open := func(id string, stage lifecycle.Stage, created, since time.Time) Record {
		r := statsRec(id, lifecycle.KindBuild, lifecycle.OutcomeNone, created, since, "acme/data")
		r.Stage = stage
		return r
	}
	b4 := open("B-4", lifecycle.ReadyToLand, ago(5), ago(1))
	b4.PR = &PRSnapshot{Number: 14, URL: pr14}
	b5 := open("B-5", lifecycle.Working, ago(4), ago(4))
	b5.Flag, b5.FlagDetail, b5.Issue = lifecycle.ReasonSetupFailed, "wt exited 1", &Issue{ID: "B-5", URL: issue5}
	r3 := open("R-3", lifecycle.ReviewReady, ago(2), ago(0))
	r3.Kind, r3.Review = lifecycle.KindReview, &ReviewPR{Repo: "other/web", Number: 8, URL: pr8}
	ev := func(from, to string, at time.Time) store.Event {
		return store.Event{Signal: "s", From: from, To: to, At: at}
	}
	lives := []struct {
		rec    Record
		events []store.Event
	}{
		{b1, nil},
		{b2, nil},
		{statsRec("B-3", lifecycle.KindBuild, lifecycle.OutcomeMerged, ago(10), ago(3), "acme/data"), nil},
		{l1, nil},
		{r1, nil},
		{r2, nil},
		{q1, []store.Event{
			ev("", "QA waiting", ago(1)), ev("QA waiting", "Verifying", agoHours(1, 4)), ev("Verifying", "QA failed", agoHours(1, 3)),
			ev("QA failed", "QA failed", agoHours(1, 2)), ev("QA failed", "Done", agoHours(0, 1)), ev("Done", "Done", ago(0)),
		}},
		{q3, []store.Event{ev("", "QA waiting", ago(3)), ev("QA waiting", "Done", ago(0))}},
		{statsRec("X-1", lifecycle.KindBuild, lifecycle.OutcomeRemoved, ago(1), ago(1), "acme/data"), nil},
		{b4, nil},
		{b5, nil},
		{r3, nil},
		{open("B-6", lifecycle.CIRunning, ago(1), ago(1)), nil},
	}
	seed := func(st *store.Store) {
		for _, l := range lives {
			for i := range l.events {
				l.events[i].TaskID = l.rec.ID
			}
			data, _ := json.Marshal(l.rec)
			st.Save(l.rec.ID, data, l.events)
		}
	}
	h := newHarness(t, filepath.Join(t.TempDir(), "state.db"), seed, func(d *Deps) { d.Now = func() time.Time { return statsNow } })
	h.hn.mu.Lock()
	h.hn.usage = map[string]DailyUsage{
		"conv-B-1":    {dayOf(2): {Output: 100, AgentSeconds: 60}, dayOf(1): {Input: 5, Output: 50}},
		"conv-B-2":    {dayOf(0): {Output: 7, CacheRead: 70, AgentSeconds: 30}},
		"conv-B-3":    {dayOf(3): {Output: 5000}},
		"conv-X-1":    {dayOf(1): {Output: 9000}},
		"conv-QA-B-1": {dayOf(1): {Output: 3, CacheWrite: 40}},
		"conv-B-4":    {dayOf(0): {Input: 1}},
		"conv-L-1":    {}, "conv-R-2": {}, "conv-QA-B-3": {}, "conv-B-5": {}, "conv-R-3": {}, "conv-B-6": {},
	}
	h.hn.mu.Unlock()
	return h
}

// agoHours is hours before the time n days before statsNow.
func agoHours(n, hours int) time.Time { return ago(n).Add(time.Duration(-hours) * time.Hour) }

func logOf(t *testing.T, h *harness, q StatsQuery) Log {
	t.Helper()
	return h.do(Request{Op: "log", Log: &q}).(Log)
}

// logLines is each item as one line: its ID, Kind, status, title, PR, URL, and
// local time.
func logLines(items []LogItem) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, fmt.Sprintf("%s %s %q %q #%d %s %s", it.ID, it.Kind, it.Status, it.Title, it.PR, it.URL, it.At.In(time.Local).Format(time.DateTime)))
	}
	return out
}

func logLine(id string, kind lifecycle.Kind, status string, pr int, url string, at time.Time) string {
	return fmt.Sprintf("%s %s %q %q #%d %s %s", id, kind, status, id, pr, url, at.In(time.Local).Format(time.DateTime))
}

func TestLogRecapsEachDayOfTheWindow(t *testing.T) {
	lg := logOf(t, logBoard(t), StatsQuery{Since: ago(1), By: "day"})
	type period struct {
		start             string
		done, reviews, qa []string
	}
	want := []period{
		{dayOf(1),
			[]string{logLine("B-1", lifecycle.KindBuild, "merged", 12, pr12, ago(1))},
			[]string{},
			[]string{logLine("QA-B-1", lifecycle.KindQA, "failed", 12, pr12, agoHours(1, 3))}},
		{dayOf(0),
			[]string{logLine("L-1", lifecycle.KindLead, "done", 0, proj1, agoHours(0, 2)), logLine("B-2", lifecycle.KindBuild, "closed", 0, issue2, ago(0))},
			[]string{logLine("R-1", lifecycle.KindReview, "reviewed", 7, pr7, agoHours(0, 1))},
			[]string{logLine("QA-B-1", lifecycle.KindQA, "accepted", 12, pr12, agoHours(0, 1))}},
	}
	if len(lg.Periods) != len(want) {
		t.Fatalf("periods = %+v, want %d", lg.Periods, len(want))
	}
	for i, w := range want {
		p := lg.Periods[i]
		if p.Start != w.start {
			t.Errorf("period %d starts %s, want %s", i, p.Start, w.start)
		}
		for _, c := range []struct {
			name      string
			got, want []string
		}{{"done", logLines(p.Done), w.done}, {"reviews", logLines(p.Reviews), w.reviews}, {"qa", logLines(p.QA), w.qa}} {
			if !slices.Equal(c.got, c.want) {
				t.Errorf("%s %s =\n%s\nwant\n%s", w.start, c.name, strings.Join(c.got, "\n"), strings.Join(c.want, "\n"))
			}
		}
	}
	needsYou := []string{
		logLine("B-4", lifecycle.KindBuild, "Ready to land", 14, pr14, ago(1)),
		logLine("B-5", lifecycle.KindBuild, "setup failed: wt exited 1", 0, issue5, ago(4)),
		logLine("R-3", lifecycle.KindReview, "Review ready", 8, pr8, ago(0)),
	}
	if got := logLines(lg.NeedsYou); !slices.Equal(got, needsYou) {
		t.Errorf("needs you =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(needsYou, "\n"))
	}
	if lg.By != "day" || lg.Since != dayOf(1) || lg.UsageUnknown != 1 {
		t.Errorf("by %q since %q, usage unknown %d, want day since %s, 1: R-1", lg.By, lg.Since, lg.UsageUnknown, dayOf(1))
	}
}

func TestLogGivesTheMergedPRsAndTheUsageOfLineupStats(t *testing.T) {
	h := logBoard(t)
	for _, q := range []StatsQuery{{Since: ago(1), By: "day"}, {Since: ago(6), By: "day"}, {Since: ago(6), By: "week"}, {Since: ago(40), By: "month"}} {
		lg, st := logOf(t, h, q), statsOf(t, h, q)
		if len(lg.Periods) != len(st.Rows) || lg.UsageUnknown != st.UsageUnknown {
			t.Fatalf("%s since %s: %d periods, usage unknown %d, want %d and %d", q.By, q.Since, len(lg.Periods), lg.UsageUnknown, len(st.Rows), st.UsageUnknown)
		}
		for i, row := range st.Rows {
			if p := lg.Periods[i]; p.Start != row.Start || p.Merged != row.Merged || p.Usage != row.Usage {
				t.Errorf("%s since %s: period %s merged %d %+v, want %s merged %d %+v", q.By, q.Since, p.Start, p.Merged, p.Usage, row.Start, row.Merged, row.Usage)
			}
		}
	}
	if lg := logOf(t, h, StatsQuery{Since: ago(1), By: "day"}); lg.Periods[0].Merged != 1 || lg.Periods[0].Usage != (Usage{Input: 5, Output: 53, CacheWrite: 40}) {
		t.Errorf("yesterday: merged %d, usage %+v, want B-1's merge and the usage of B-1 and QA-B-1", lg.Periods[0].Merged, lg.Periods[0].Usage)
	}
}

func TestLogGroupsTheWorkByWeek(t *testing.T) {
	lg := logOf(t, logBoard(t), StatsQuery{Since: ago(6), By: "week"})
	if len(lg.Periods) != 2 || lg.Periods[0].Start != "2026-11-23" || lg.Periods[1].Start != "2026-11-30" {
		t.Fatalf("periods = %+v, want the weeks of 2026-11-23 and 2026-11-30", lg.Periods)
	}
	var ids []string
	for _, it := range lg.Periods[1].Done {
		ids = append(ids, it.ID)
	}
	if want := []string{"B-3", "B-1", "L-1", "B-2"}; !slices.Equal(ids, want) {
		t.Errorf("Done in the week of 2026-11-30 = %v, want %v", ids, want)
	}
	if n := len(lg.Periods[1].QA); n != 2 {
		t.Errorf("QA verdicts in the week of 2026-11-30 = %d, want 2", n)
	}
	data, err := json.Marshal(lg.Periods[0])
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"start":"2026-11-23","done":[],"reviews":[],"qa":[],"prs_merged":0,"input_tokens":0,`; !strings.HasPrefix(string(data), want) {
		t.Errorf("an empty period is %s, want it to start %s", data, want)
	}
}

func TestLogRefusesAnUnknownPeriodOrAWindowAfterToday(t *testing.T) {
	h := logBoard(t)
	for _, q := range []*StatsQuery{nil, {Since: ago(1), By: "year"}, {Since: statsNow.AddDate(0, 0, 1), By: "day"}} {
		if _, err := h.s.Handle(t.Context(), Request{Op: "log", Log: q}); err == nil {
			t.Errorf("log %+v: no error", q)
		}
	}
}

func TestLogFailsWhenItCannotReadTheEvents(t *testing.T) {
	h := logBoard(t)
	h.st.Close()
	if _, err := h.s.Handle(t.Context(), Request{Op: "log", Log: &StatsQuery{Since: ago(1), By: "day"}}); err == nil {
		t.Error("log on a closed store: no error")
	}
}
