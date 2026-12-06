package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

const statsUsage = "[--by day|week|month] [--since <duration or date>] [--repo <owner>/<repo>] [--kind build|review|qa] [--json]"

// cmdStats prints what the Workers spent and produced in each day, week, or
// month of a window, then the total (PROD-WORKER-018).
func cmdStats(c scheduler.Client, args []string, out io.Writer) error {
	q := scheduler.StatsQuery{}
	var since, kind string
	var asJSON bool
	fs, err := parse("stats", statsUsage, args, func(fs *flag.FlagSet) {
		fs.StringVar(&q.By, "by", "day", "a row for each day, week, or month")
		fs.StringVar(&since, "since", "7d", "the window: a count of days such as 30d, of weeks such as 2w, a duration such as 36h, or a date such as 2026-11-01")
		fs.StringVar(&q.Repo, "repo", "", "count only the Tasks of the Repo owner/repo")
		fs.StringVar(&kind, "kind", "", "count only the Tasks of the Kind build, review, or qa")
		fs.BoolVar(&asJSON, "json", false, "print JSON")
	})
	if err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return errUsage
	}
	if q.Since, err = sinceTime(since, time.Now()); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if owner, repo, ok := strings.Cut(q.Repo, "/"); q.Repo != "" && (!ok || owner == "" || repo == "" || strings.Contains(repo, "/")) {
		return fmt.Errorf("%w: --repo is <owner>/<repo>, not %q", errUsage, q.Repo)
	}
	if kind != "" {
		var k lifecycle.Kind
		if err := k.UnmarshalText([]byte(kind)); err != nil {
			return fmt.Errorf("%w: --kind is build, review, or qa, not %q", errUsage, kind)
		}
		q.Kind = &k
	}
	var st scheduler.Stats
	if err := c.Do(scheduler.Request{Op: "stats", Stats: &q}, &st); err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(out).Encode(st)
	}
	printStats(out, st)
	return nil
}

var countSince = regexp.MustCompile(`^([1-9][0-9]*)([dw])$`)

// sinceTime is a time in the first day of the window (PROD-WORKER-019). A
// count of days, such as 7d, covers today and the days before it, and a
// count of weeks, such as 2w, covers 7 days for each. A duration such as
// 36h starts the window on the day it reaches back to.
func sinceTime(s string, now time.Time) (time.Time, error) {
	if m := countSince.FindStringSubmatch(s); m != nil {
		days, err := strconv.Atoi(m[1])
		if m[2] == "w" {
			days *= 7
		}
		return now.AddDate(0, 0, 1-days), err
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d), nil
	}
	if t, err := time.ParseInLocation(time.DateOnly, s, time.Local); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("--since %q is not a count of days such as 7d, of weeks such as 2w, a duration such as 36h, or a date such as 2026-11-01", s)
}

// printStats prints a row for each period, then the total. The first pass
// column is the first-pass rate as a whole percent, or - when no PR merged
// (PROD-WORKER-021).
func printStats(out io.Writer, st scheduler.Stats) {
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintf(tw, "%s\tstarted\tdone\tmerged\tfirst pass\tinput\toutput\tcache write\tcache read\tagent time\t\n", st.By)
	line := func(label string, r scheduler.StatsRow) {
		firstPass := "-"
		if rate, ok := r.FirstPassRate(); ok {
			firstPass = fmt.Sprintf("%.0f%%", 100*rate)
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%s\t\n", label, r.Started, r.Done, r.Merged, firstPass,
			scheduler.TokenCount(r.Input), scheduler.TokenCount(r.Output), scheduler.TokenCount(r.CacheWrite),
			scheduler.TokenCount(r.CacheRead), scheduler.AgentTime(r.AgentSeconds))
	}
	for _, r := range st.Rows {
		label := r.Start
		if st.By == "month" {
			label = strings.TrimSuffix(label, "-01")
		}
		line(label, r)
	}
	line("total", st.Total)
	tw.Flush()
	switch st.UsageUnknown {
	case 0:
	case 1:
		fmt.Fprintln(out, "Skipped the usage of 1 Task: it is unknown. The Task counts in started and done.")
	default:
		fmt.Fprintf(out, "Skipped the usage of %d Tasks: it is unknown. The Tasks count in started and done.\n", st.UsageUnknown)
	}
}
