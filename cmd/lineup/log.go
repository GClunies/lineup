package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gclunies/lineup/internal/scheduler"
)

const logUsage = "[--by day|week|month] [--since <duration or date>] [--json]"

// cmdLog prints the recap of the work in each day, week, or month of a
// window, by default yesterday and today, then the Tasks that need the user
// now (PROD-WORKER-022, PROD-WORKER-023, PROD-WORKER-024).
func cmdLog(c scheduler.Client, args []string, out io.Writer) error {
	q := scheduler.StatsQuery{}
	var since string
	var asJSON bool
	fs, err := parse("log", logUsage, args, func(fs *flag.FlagSet) {
		fs.StringVar(&q.By, "by", "day", "a recap for each day, week, or month")
		fs.StringVar(&since, "since", "2d", "the window: a count of days such as 30d, of weeks such as 2w, a duration such as 36h, or a date such as 2026-11-01")
		fs.BoolVar(&asJSON, "json", false, "print JSON")
	})
	if err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return errUsage
	}
	if err := scheduler.CheckBy(q.By); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if q.Since, err = sinceTime(since, time.Now()); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	var lg scheduler.Log
	if err := c.Do(scheduler.Request{Op: "log", Log: &q}, &lg); err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(out).Encode(lg)
	}
	printLog(out, lg)
	return nil
}

// printLog prints a block for each period: its Done Tasks, its reviews, its
// QA verdicts, and then the PRs merged and what the Workers spent. The Tasks
// that need the user now come last (PROD-WORKER-022, PROD-WORKER-023).
func printLog(out io.Writer, lg scheduler.Log) {
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	for _, p := range lg.Periods {
		fmt.Fprintln(tw, periodLabel(lg.By, p.Start))
		empty := true
		for _, s := range []struct {
			name  string
			items []scheduler.LogItem
		}{{"Done", p.Done}, {"Reviews", p.Reviews}, {"QA", p.QA}} {
			if len(s.items) == 0 {
				continue
			}
			empty = false
			fmt.Fprintln(tw, "  "+s.name)
			printItems(tw, "    ", s.items)
		}
		if empty {
			fmt.Fprintln(tw, "  Nothing Done, reviewed, or verified.")
		}
		merged := fmt.Sprintf("%d PRs merged", p.Merged)
		if p.Merged == 1 {
			merged = "1 PR merged"
		}
		fmt.Fprintf(tw, "  %s · %s input · %s output · %s cache write · %s cache read · %s agent time\n\n", merged,
			scheduler.TokenCount(p.Input), scheduler.TokenCount(p.Output), scheduler.TokenCount(p.CacheWrite),
			scheduler.TokenCount(p.CacheRead), scheduler.AgentTime(p.AgentSeconds))
	}
	if len(lg.NeedsYou) == 0 {
		fmt.Fprintln(tw, "Needs you: nothing.")
	} else {
		fmt.Fprintln(tw, "Needs you")
		printItems(tw, "  ", lg.NeedsYou)
	}
	tw.Flush()
	switch lg.UsageUnknown {
	case 0:
	case 1:
		fmt.Fprintln(out, "\nSkipped the usage of 1 Task: it is unknown.")
	default:
		fmt.Fprintf(out, "\nSkipped the usage of %d Tasks: it is unknown.\n", lg.UsageUnknown)
	}
}

// periodLabel names the period that starts on the day start: the weekday and
// the date of a day, the Monday of a week, or the month.
func periodLabel(by, start string) string {
	day, err := time.Parse(time.DateOnly, start)
	switch {
	case err != nil:
		return start
	case by == "day":
		return day.Format("Monday 2006-01-02")
	case by == "week":
		return "Week of " + start
	}
	return strings.TrimSuffix(start, "-01")
}

// printItems prints a line for each item: its ID, its status, its link, and
// its title. A status with a detail, such as question: <text>, keeps the
// reason in its column and puts the detail under the title on the next line.
func printItems(tw io.Writer, indent string, items []scheduler.LogItem) {
	for _, it := range items {
		reason, detail, _ := strings.Cut(it.Status, ": ")
		fmt.Fprintf(tw, "%s%s\t%s\t%s\t%s\n", indent, it.ID, reason, it.URL, it.Title)
		if detail != "" {
			fmt.Fprintf(tw, "%s\t\t\t%s\n", indent, detail)
		}
	}
}
