package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// StatsQuery is what lineup stats counts: the Tasks from 00:00 of the day
// of Since, in rows of By. Repo and Kind keep only the Tasks of that Repo or
// that Kind.
type StatsQuery struct {
	Since time.Time       `json:"since"`
	By    string          `json:"by"`
	Repo  string          `json:"repo,omitempty"` // owner/repo
	Kind  *lifecycle.Kind `json:"kind,omitempty"`
}

// Stats is what the Workers spent and produced in each period of a window
// (PROD-WORKER-018).
type Stats struct {
	By string `json:"by"`
	// Since is the first day of the window, for example 2026-11-28.
	Since string     `json:"since"`
	Rows  []StatsRow `json:"rows"`
	Total StatsRow   `json:"total"`
	// UsageUnknown counts the Tasks of the window whose usage lineup cannot
	// read. They count in the Task columns and add no tokens (PROD-WORKER-020).
	UsageUnknown int `json:"usage_unknown"`
}

// StatsRow is one period. Usage sums the tokens and the agent time that the
// Workers spent in it.
type StatsRow struct {
	// Start is the first day of the period, for example 2026-11-30. The total has none.
	Start   string `json:"start,omitempty"`
	Started int    `json:"tasks_started"`
	Done    int    `json:"tasks_done"`
	Merged  int    `json:"prs_merged"`
	// FirstPass counts the merged PRs that landed in one pass (PROD-WORKER-021).
	FirstPass int `json:"prs_first_pass"`
	Usage
}

// FirstPassRate is the share of the merged PRs that landed in one pass, from
// 0 to 1. ok is false when no PR merged (PROD-WORKER-021).
func (r StatsRow) FirstPassRate() (rate float64, ok bool) {
	if r.Merged == 0 {
		return 0, false
	}
	return float64(r.FirstPass) / float64(r.Merged), true
}

// MarshalJSON adds first_pass_rate, which is null when no PR merged
// (PROD-WORKER-021).
func (r StatsRow) MarshalJSON() ([]byte, error) {
	type row StatsRow
	out := struct {
		row
		Rate *float64 `json:"first_pass_rate"`
	}{row: row(r)}
	if rate, ok := r.FirstPassRate(); ok {
		out.Rate = &rate
	}
	return json.Marshal(out)
}

// period is one way to group days into rows. A week starts on Monday. Each
// works on dates at 00:00 UTC.
type period struct {
	start func(day time.Time) time.Time
	next  func(start time.Time) time.Time
}

var periods = map[string]period{
	"day": {func(d time.Time) time.Time { return d }, func(s time.Time) time.Time { return s.AddDate(0, 0, 1) }},
	"week": {
		func(d time.Time) time.Time { return d.AddDate(0, 0, -(int(d.Weekday())+6)%7) },
		func(s time.Time) time.Time { return s.AddDate(0, 0, 7) },
	},
	"month": {func(d time.Time) time.Time { return d.AddDate(0, 0, 1-d.Day()) }, func(s time.Time) time.Time { return s.AddDate(0, 1, 0) }},
}

// date is the local day of t, as a date at 00:00 UTC.
func date(t time.Time) time.Time {
	y, m, d := t.In(time.Local).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// CheckBy refuses a period other than day, week, or month.
func CheckBy(by string) error {
	if _, ok := periods[by]; !ok {
		return fmt.Errorf("--by is day, week, or month, not %q", by)
	}
	return nil
}

// window is what a StatsQuery counts. Its days run from first to last, which
// is today. recs are the Records of its Tasks, and ws the WorkerSpecs that
// read their usage.
type window struct {
	first, last time.Time
	recs        []Record
	ws          []WorkerSpec
}

// windowOf keeps the Records that q counts: each Task of the Repo and the
// Kind of q that is not removed and was not Done before the window. Done and
// archived Tasks count too (PROD-WORKER-019).
func (s *Scheduler) windowOf(q *StatsQuery) (window, error) {
	if q == nil {
		return window{}, errors.New("the request has no query")
	}
	if err := CheckBy(q.By); err != nil {
		return window{}, err
	}
	w := window{first: date(q.Since), last: date(s.now())}
	if w.first.After(w.last) {
		return window{}, fmt.Errorf("--since %s is after today", w.first.Format(time.DateOnly))
	}
	s.call(func() {
		for _, r := range s.list() {
			if r.Outcome == lifecycle.OutcomeRemoved || q.Kind != nil && r.Kind != *q.Kind ||
				q.Repo != "" && !strings.EqualFold(r.RepoSlug, q.Repo) ||
				r.Stage == lifecycle.Done && date(r.StageSince).Before(w.first) {
				continue
			}
			w.recs = append(w.recs, *r)
			w.ws = append(w.ws, r.usageSpec())
		}
	})
	return w, nil
}

// stats counts the Tasks of the query. It reads the usage only of the Tasks
// that were not Done before the window, outside the loop (ARCH-HARNESS-011).
// It reads the events of each merged PR there too.
func (s *Scheduler) stats(ctx context.Context, q *StatsQuery) (Stats, error) {
	w, err := s.windowOf(q)
	if err != nil {
		return Stats{}, err
	}
	onePass := make([]bool, len(w.recs))
	for i, r := range w.recs {
		if !r.mergedBuild() {
			continue
		}
		events, err := s.d.Store.Events(r.ID)
		if err != nil {
			return Stats{}, fmt.Errorf("read the events of %s: %w", r.ID, err)
		}
		onePass[i] = firstPass(events)
	}
	return tally(q.By, w.first, w.last, w.recs, s.d.Harness.Usage(ctx, w.ws), onePass), nil
}

// workerStages holds the name of each build Stage that the Worker owns, as
// the events name it: Working, CI debug, and Responding.
var workerStages = func() map[string]bool {
	names := map[string]bool{}
	for _, s := range lifecycle.Stages() {
		if lifecycle.KindBuild.Has(s) && s.Agent() {
			names[s.String()] = true
		}
	}
	return names
}()

// firstPass reports whether a build Task with these events landed in one
// pass: it got no steer, and it moved into a Stage of its Worker at most
// once, at its start in Working (PROD-WORKER-021). An answer of a Lead is a
// steer too.
func firstPass(events []store.Event) bool {
	rounds := 0
	for _, e := range events {
		if e.Signal == steerSignal {
			return false
		}
		if e.From != e.To && workerStages[e.To] {
			rounds++
		}
	}
	return rounds <= 1
}

// tally counts recs, with the usage of each, in rows of by from the day
// first to the day last. A Task counts as started on the day it was added,
// and as Done on the day it reached Done. onePass reports for each merged PR
// whether it landed in one pass.
func tally(by string, first, last time.Time, recs []Record, usage []DailyUsage, onePass []bool) Stats {
	p := periods[by]
	st := Stats{By: by, Since: first.Format(time.DateOnly)}
	index := map[time.Time]int{}
	for d := p.start(first); !d.After(last); d = p.next(d) {
		index[d] = len(st.Rows)
		st.Rows = append(st.Rows, StatsRow{Start: d.Format(time.DateOnly)})
	}
	rowOf := func(day time.Time) *StatsRow {
		if day.Before(first) || day.After(last) {
			return nil
		}
		return &st.Rows[index[p.start(day)]]
	}
	for i, r := range recs {
		if row := rowOf(date(r.CreatedAt)); row != nil {
			row.Started++
		}
		if row := rowOf(date(r.StageSince)); row != nil && r.Stage == lifecycle.Done {
			row.Done++
			if r.mergedBuild() {
				row.Merged++
				if onePass[i] {
					row.FirstPass++
				}
			}
		}
		if usage[i] == nil {
			st.UsageUnknown++
			continue
		}
		for day, u := range usage[i] {
			d, err := time.Parse(time.DateOnly, day)
			if row := rowOf(d); err == nil && row != nil {
				row.add(u)
			}
		}
	}
	for _, r := range st.Rows {
		st.Total.Started += r.Started
		st.Total.Done += r.Done
		st.Total.Merged += r.Merged
		st.Total.FirstPass += r.FirstPass
		st.Total.add(r.Usage)
	}
	return st
}
