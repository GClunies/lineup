package scheduler

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// Log is the recap of the work in each period of a window, from the Records
// and the events that lineup holds (PROD-WORKER-022).
type Log struct {
	By string `json:"by"`
	// Since is the first day of the window, for example 2026-12-06.
	Since   string      `json:"since"`
	Periods []LogPeriod `json:"periods"`
	// NeedsYou is each Task that needs the user now, the oldest first
	// (PROD-WORKER-023).
	NeedsYou []LogItem `json:"needs_you"`
	// UsageUnknown counts the Tasks of the window whose usage lineup cannot
	// read, as lineup stats counts them (PROD-WORKER-024).
	UsageUnknown int `json:"usage_unknown"`
}

// LogPeriod is one period of the log. Done holds the build Tasks and the
// Leads that reached Done in it, Reviews the reviews that the user
// submitted, and QA each QA verdict, each list in the order of its times.
// Merged and Usage are those of the period's row of lineup stats
// (PROD-WORKER-022).
type LogPeriod struct {
	// Start is the first day of the period, for example 2026-12-07.
	Start   string    `json:"start"`
	Done    []LogItem `json:"done"`
	Reviews []LogItem `json:"reviews"`
	QA      []LogItem `json:"qa"`
	Merged  int       `json:"prs_merged"`
	Usage
}

// LogItem is a Task in the log. Status is its outcome, its QA verdict, or
// why it needs the user. PR is the number of its PR. URL is its PR, else its
// Issue, else the Project of a Lead. At is when the item happened.
type LogItem struct {
	ID     string         `json:"id"`
	Kind   lifecycle.Kind `json:"kind"`
	Title  string         `json:"title"`
	Status string         `json:"status"`
	PR     int            `json:"pr,omitempty"`
	URL    string         `json:"url,omitempty"`
	At     time.Time      `json:"at"`
}

// log recaps the work in the window of q. It reads the usage and the events
// of the QA Tasks outside the loop, as stats does (ARCH-HARNESS-011).
func (s *Scheduler) log(ctx context.Context, q *StatsQuery) (Log, error) {
	w, err := s.windowOf(q)
	if err != nil {
		return Log{}, err
	}
	events := make([][]store.Event, len(w.recs))
	for i, r := range w.recs {
		if r.Kind != lifecycle.KindQA {
			continue
		}
		if events[i], err = s.d.Store.Events(r.ID); err != nil {
			return Log{}, fmt.Errorf("read the events of %s: %w", r.ID, err)
		}
	}
	st := tally(q.By, w.first, w.last, w.recs, s.d.Harness.Usage(ctx, w.ws), make([]bool, len(w.recs)))
	lg := Log{By: st.By, Since: st.Since, NeedsYou: []LogItem{}, UsageUnknown: st.UsageUnknown}
	index := map[string]int{}
	for i, row := range st.Rows {
		index[row.Start] = i
		lg.Periods = append(lg.Periods, LogPeriod{Start: row.Start, Done: []LogItem{}, Reviews: []LogItem{}, QA: []LogItem{},
			Merged: row.Merged, Usage: row.Usage})
	}
	periodOf := func(t time.Time) *LogPeriod {
		day := date(t)
		if day.Before(w.first) || day.After(w.last) {
			return nil
		}
		return &lg.Periods[index[periods[q.By].start(day).Format(time.DateOnly)]]
	}
	for i, r := range w.recs {
		if r.Group() == lifecycle.GroupNeedsYou {
			lg.NeedsYou = append(lg.NeedsYou, r.logItem(r.needsYou(), r.StageSince))
		}
		if p := periodOf(r.StageSince); p != nil && r.Stage == lifecycle.Done {
			switch {
			case r.Kind == lifecycle.KindBuild || r.Kind == lifecycle.KindLead:
				p.Done = append(p.Done, r.logItem(cmp.Or(string(r.Outcome), "done"), r.StageSince))
			case r.Kind == lifecycle.KindReview && r.Outcome == lifecycle.OutcomeReviewed:
				p.Reviews = append(p.Reviews, r.logItem(string(r.Outcome), r.StageSince))
			}
		}
		for _, e := range events[i] {
			if v, p := qaVerdict(r.Outcome, e), periodOf(e.At); v != "" && p != nil {
				p.QA = append(p.QA, r.logItem(v, e.At))
			}
		}
	}
	byTime := func(a, b LogItem) int { return a.At.Compare(b.At) }
	for _, p := range lg.Periods {
		slices.SortStableFunc(p.Done, byTime)
		slices.SortStableFunc(p.Reviews, byTime)
		slices.SortStableFunc(p.QA, byTime)
	}
	return lg, nil
}

// qaVerdict is the QA verdict that the event e of a QA Task that ended in
// outcome records, or "". Each move into QA failed is a fail. The move into
// Done is a verdict when the Task passed, the user accepted it, or the user
// filed a fix.
func qaVerdict(outcome lifecycle.Outcome, e store.Event) string {
	switch {
	case e.From == e.To:
	case e.To == lifecycle.QAFailed.String():
		return "failed"
	case e.To == lifecycle.Done.String() && (outcome == lifecycle.OutcomePassed ||
		outcome == lifecycle.OutcomeAccepted || outcome == lifecycle.OutcomeFixFiled):
		return string(outcome)
	}
	return ""
}

// needsYou says why the Task needs the user: its flag and the flag's detail,
// else its Stage, for example Ready to land (PROD-WORKER-023).
func (r *Record) needsYou() string {
	switch {
	case r.Flag == "":
		return r.Stage.String()
	case r.FlagDetail == "":
		return string(r.Flag)
	}
	return string(r.Flag) + ": " + r.FlagDetail
}

// logItem is the Task in the log, with its status at the time at.
func (r *Record) logItem(status string, at time.Time) LogItem {
	it := LogItem{ID: r.ID, Kind: r.Kind, Title: r.Title, Status: status, At: at}
	switch {
	case r.Review != nil:
		it.PR, it.URL = r.Review.Number, r.Review.URL
	case r.PR != nil:
		it.PR, it.URL = r.PR.Number, r.PR.URL
	}
	if it.URL == "" && r.Issue != nil {
		it.URL = r.Issue.URL
	}
	if it.URL == "" && r.Project != nil {
		it.URL = r.Project.URL
	}
	return it
}
