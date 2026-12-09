package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/localissues"
	"github.com/gclunies/lineup/internal/scheduler"
)

// clientCommands are the commands that call the Scheduler. The Orchestrator uses them.
var clientCommands = map[string]func(c scheduler.Client, args []string, out io.Writer) error{
	"add":        cmdAdd,
	"shape":      cmdShape,
	"run":        cmdRun,
	"next-id":    cmdNextID,
	"review":     cmdReview,
	"reviews":    cmdReviews,
	"ls":         cmdLs,
	"ready":      cmdReady,
	"show":       cmdShow,
	"stats":      cmdStats,
	"log":        cmdLog,
	"decide":     cmdDecide,
	"steer":      cmdSteer,
	"ask":        cmdAsk,
	"answer":     cmdAnswer,
	"statusline": cmdStatusline,
	"qa":         cmdQA,
	"set":        cmdSet,
	"threshold":  cmdThreshold,
	"rerun":      cmdRerun,
	"open":       cmdOpen,
	"merge":      simple("merge"),
	"close":      cmdClose,
	"archive":    simple("archive"),
}

var errUsage = errors.New("usage")

func parse(name, usage string, args []string, setup func(*flag.FlagSet)) (*flag.FlagSet, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprintf(fs.Output(), "usage: lineup %s %s\n", name, usage) }
	if setup != nil {
		setup(fs)
	}
	return fs, fs.Parse(args)
}

// cmdAdd adds a Task for an Issue, or an ad hoc Task in a Repo, and the add
// starts it. Its flags can come before or after the Issue or the text.
func cmdAdd(c scheduler.Client, args []string, out io.Writer) error {
	req := scheduler.Request{Op: "add"}
	fs, err := parse("add", "[--over-threshold] [--set key=value]... <ISSUE> | --repo <repo> \"<text>\"", args, func(fs *flag.FlagSet) {
		fs.StringVar(&req.Repo, "repo", "", "the Repo: a folder name such as data, an owner/repo key, or a path")
		fs.BoolVar(&req.OverThreshold, "over-threshold", false, "start past the build threshold; only with the user's yes")
		fs.Func("set", "override configuration for the Task, for example skill=pr-explain; repeat it for each key", func(s string) error {
			k, v, ok := strings.Cut(s, "=")
			if !ok || k == "" {
				return errors.New("want key=value")
			}
			if req.Set == nil {
				req.Set = map[string]string{}
			}
			req.Set[k] = v
			return nil
		})
	})
	pos, err := positional(fs, err)
	if err != nil {
		return err
	}
	if req.Repo != "" && !looksLikeIssue(pos, repoPrefixes()) {
		req.Text = pos
	} else {
		req.Issue = pos
	}
	var v scheduler.TaskView
	if err := c.Do(req, &v); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s started in %s: %s\n", v.ID, v.Repo, v.Title)
	return nil
}

// positional parses the flags that come after the positional argument too,
// and returns the one positional argument.
func positional(fs *flag.FlagSet, err error) (string, error) {
	pos, err := positionals(fs, err)
	if err != nil {
		return "", err
	}
	if len(pos) != 1 {
		fs.Usage()
		return "", errUsage
	}
	return pos[0], nil
}

// positionals parses the flags that come between and after the positional
// arguments too, and returns the positional arguments.
func positionals(fs *flag.FlagSet, err error) ([]string, error) {
	var pos []string
	for err == nil && fs.NArg() > 0 {
		pos = append(pos, fs.Arg(0))
		err = fs.Parse(fs.Args()[1:])
	}
	if err != nil {
		return nil, errUsage
	}
	return pos, nil
}

// cmdShape adds the Lead of a Project and starts it in Shaping
// (PROD-PROJ-002). With --new, it creates the Project first, and it prints
// the Project that it created (PROD-PROJ-023). The flags can come before or
// after the Project.
func cmdShape(c scheduler.Client, args []string, out io.Writer) error {
	req := scheduler.Request{Op: "shape"}
	fs, err := parse("shape", "[--over-threshold] [--new [--tracker linear|github] [--team <team>]] <project> [--repo <repo>]", args, func(fs *flag.FlagSet) {
		fs.StringVar(&req.Repo, "repo", "", "one more Repo, where the Lead runs: a folder name such as data, an owner/repo key, or a path")
		fs.BoolVar(&req.OverThreshold, "over-threshold", false, "start past the projects threshold; only with the user's yes")
		fs.BoolVar(&req.New, "new", false, "create an empty Project with the name first; needs --repo")
		fs.StringVar(&req.Kind, "tracker", "", "the Tracker of the new Project: linear or github")
		fs.StringVar(&req.Team, "team", "", "the Linear team of the new Project, one of the Repo's teams")
	})
	if req.Text, err = positional(fs, err); err != nil {
		return err
	}
	if !req.New && (req.Kind != "" || req.Team != "") {
		return fmt.Errorf("%w: --tracker and --team need --new", errUsage)
	}
	var res scheduler.ShapeResult
	if err := c.Do(req, &res); err != nil {
		return err
	}
	if p := res.Created; p != nil {
		fmt.Fprintf(out, "Created the %s Project %s: %s\n", trackerNames[p.Kind], p.Name, p.URL)
	}
	fmt.Fprintf(out, "%s started in %s: %s\n", res.ID, res.Repo, res.Title)
	return nil
}

// cmdRun runs a Project whose split the user approved, or stops the run
// with --stop (PROD-PROJ-007, PROD-PROJ-008). The flag can come before or
// after the Project.
func cmdRun(c scheduler.Client, args []string, out io.Writer) error {
	var stop bool
	fs, err := parse("run", "[--stop] <project>", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&stop, "stop", false, "start no more Issues of the Project")
	})
	ref, err := positional(fs, err)
	if err != nil {
		return err
	}
	req, verb := scheduler.Request{Op: "run", Text: ref}, "Running"
	if stop {
		req.Op, verb = "run-stop", "Stopped"
	}
	var v scheduler.TaskView
	if err := c.Do(req, &v); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s %s (%s).\n", verb, v.Title, v.ID)
	return nil
}

// cmdNextID prints the ID that the next Local Issue of the Repo takes.
func cmdNextID(c scheduler.Client, args []string, out io.Writer) error {
	if len(args) > 1 {
		return fmt.Errorf("%w: lineup next-id [<repo>]", errUsage)
	}
	req := scheduler.Request{Op: "next-id"}
	if len(args) == 1 {
		req.Repo = args[0]
	}
	var id string
	if err := c.Do(req, &id); err != nil {
		return err
	}
	fmt.Fprintln(out, id)
	return nil
}

// repoPrefixes reads the Repo prefixes from the config file. A file that
// does not load names none.
func repoPrefixes() []string {
	g, err := config.Load(configPath())
	if err != nil {
		return nil
	}
	return g.Prefixes()
}

// looksLikeIssue matches an Issue ID in any case: ENG-123, owner/repo#12,
// LOCAL-7, or <PREFIX>-<n> for one of the Repo prefixes, such as HOD-3.
func looksLikeIssue(s string, prefixes []string) bool {
	switch scheduler.KindOf(s, prefixes) {
	case scheduler.KindGitHub:
		_, _, err := github.ParseIssueID(s)
		return err == nil
	case scheduler.KindLocal:
		_, _, err := localissues.Store{Prefixes: prefixes}.ParseID(s)
		return err == nil
	}
	return linearID.MatchString(s)
}

// linearID is the form of a Linear ID, <TEAM>-<n>, in any case.
var linearID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-[1-9][0-9]*$`)

// cmdReview adds and starts a review Task for the PR. Past the review
// threshold, it adds nothing unless --over-threshold gives the user's yes
// (PROD-REVIEW-004). If the PR has an open review Task, it adds nothing. It
// runs that Task again if it stopped for good, and otherwise focuses its tab.
// The flag can come before or after the PR.
func cmdReview(c scheduler.Client, args []string, out io.Writer) error {
	req := scheduler.Request{Op: "review"}
	fs, err := parse("review", "[--over-threshold] <PR URL>", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&req.OverThreshold, "over-threshold", false, "start past the review threshold; only with the user's yes")
	})
	if req.URL, err = positional(fs, err); err != nil {
		return err
	}
	var res scheduler.ReviewResult
	if err := c.Do(req, &res); err != nil {
		return err
	}
	switch res.Action {
	case scheduler.ReviewAdded:
		fmt.Fprintf(out, "%s reviewing in %s: %s\n", res.ID, res.Repo, res.Title)
		return nil
	case scheduler.ReviewRestarted, scheduler.ReviewReopened:
		fmt.Fprintf(out, "%s %s: %s\n", res.ID, res.Action, res.Title)
		return nil
	}
	fmt.Fprintf(out, "%s is already open (%s): %s\n", res.ID, res.Stage, res.Title)
	if err := c.Do(scheduler.Request{Op: "focus", Task: res.ID}, nil); err != nil {
		fmt.Fprintf(out, "Not focused: %v\n", err)
	}
	return nil
}

// cmdReviews lists each review queue with its started reviews and the PRs
// that wait, pauses or resumes every queue fill, starts the reviews that wait
// at the threshold, or skips or unskips a PR.
func cmdReviews(c scheduler.Client, args []string, out io.Writer) error {
	var asJSON bool
	fs, err := parse("reviews", "[--json] | pause | resume | start [--over-threshold] [<PR>...] | skip <PR> | unskip <PR>", args, func(fs *flag.FlagSet) { fs.BoolVar(&asJSON, "json", false, "print JSON") })
	if err != nil {
		return err
	}
	switch {
	case fs.NArg() == 0:
	case fs.NArg() >= 1 && !asJSON && fs.Arg(0) == "start":
		return cmdReviewsStart(c, fs.Args()[1:], out)
	case fs.NArg() == 1 && !asJSON && (fs.Arg(0) == "pause" || fs.Arg(0) == "resume"):
		if err := c.Do(scheduler.Request{Op: "reviews-" + fs.Arg(0)}, nil); err != nil {
			return err
		}
		if fs.Arg(0) == "pause" {
			fmt.Fprintln(out, "Review queues paused. Started reviews go on, and no fill starts another.")
		} else {
			fmt.Fprintln(out, "Review queues resumed.")
		}
		return nil
	case fs.NArg() == 2 && !asJSON && (fs.Arg(0) == "skip" || fs.Arg(0) == "unskip"):
		var res scheduler.SkipResult
		if err := c.Do(scheduler.Request{Op: "reviews-" + fs.Arg(0), URL: fs.Arg(1)}, &res); err != nil {
			return err
		}
		printSkip(out, fs.Arg(0), fs.Arg(1), res)
		return nil
	default:
		fs.Usage()
		return errUsage
	}
	var v scheduler.ReviewsView
	if err := c.Do(scheduler.Request{Op: "reviews"}, &v); err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(out).Encode(v)
	}
	if len(v.Queues) == 0 {
		fmt.Fprintln(out, "No review queues. Add a [[review.queues]] entry to the config.")
		return nil
	}
	if v.Paused {
		fmt.Fprintln(out, "Reviews paused: no fill starts a review until lineup reviews resume.")
	}
	if v.Threshold > 0 {
		fmt.Fprintf(out, "Reviews: %d/%d started\n", v.Started, v.Threshold)
	} else {
		fmt.Fprintf(out, "Reviews: %d started\n", v.Started)
	}
	for _, q := range v.Queues {
		fmt.Fprintf(out, "Q: %s  %d started\n", q.Name, len(q.Started))
		tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
		for _, t := range q.Started {
			fmt.Fprintf(tw, "  %s\t%s\t%s\n", t.ID, t.Stage, t.Title)
		}
		for i, c := range q.Ranked {
			why := ""
			switch {
			case c.Rereview:
				why = "re-review"
			case c.ByName:
				why = "by name"
			}
			_, name, _ := strings.Cut(c.PR.Repo, "/")
			fmt.Fprintf(tw, "  %d\t%s\t%s#%d %s\t%s\n", i+1, why, name, c.PR.Number, c.PR.Title, c.PR.Author)
		}
		if len(q.Ranked) == 0 {
			fmt.Fprintln(tw, "  no PR waits")
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if len(v.Skips) > 0 {
		fmt.Fprintf(out, "Skips: %d. Put one back with lineup reviews unskip <PR>.\n", len(v.Skips))
		tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
		for _, k := range v.Skips {
			key, _ := scheduler.ParseReviewKey(k.URL)
			fmt.Fprintf(tw, "  %s#%d\t%s\tsince %s\n", key.Repo, key.Number, k.Title, k.At.Format(time.DateOnly))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	for _, s := range v.Unmapped {
		fmt.Fprintln(out, "Unmapped: "+s)
	}
	return nil
}

// cmdReviewsStart names each PR that waits at the review threshold, or each
// of the named PRs that waits. With no --over-threshold, it fails with over
// threshold, so that the user says yes once. With it, it starts each PR that
// it named, past the threshold (PROD-REVIEW-020).
func cmdReviewsStart(c scheduler.Client, args []string, out io.Writer) error {
	var yes bool
	fs, err := parse("reviews start", "[--over-threshold] [<PR>...]", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&yes, "over-threshold", false, "start past the review threshold; only with the user's yes")
	})
	prs, err := positionals(fs, err)
	if err != nil {
		return err
	}
	var keys []scheduler.ReviewKey
	for _, pr := range prs {
		key, err := scheduler.ParseReviewKey(pr)
		if err != nil {
			return err
		}
		keys = append(keys, key)
	}
	var v scheduler.BoardView
	if err := c.Do(scheduler.Request{Op: "ls"}, &v); err != nil {
		return err
	}
	wait := v.ReviewsWait
	if len(keys) > 0 {
		wait = nil
		for _, k := range keys {
			i := slices.IndexFunc(v.ReviewsWait, func(w scheduler.WaitingReview) bool {
				return w.Number == k.Number && strings.EqualFold(w.Repo, k.Repo)
			})
			switch {
			case i < 0:
				fmt.Fprintf(out, "%s#%d does not wait.\n", k.Repo, k.Number)
			case !slices.Contains(wait, v.ReviewsWait[i]):
				wait = append(wait, v.ReviewsWait[i])
			}
		}
	}
	if len(wait) == 0 {
		fmt.Fprintln(out, "No review waits.")
		return nil
	}
	th := v.Threshold(lifecycle.ThresholdReview)
	noun := "reviews wait"
	if len(wait) == 1 {
		noun = "review waits"
	}
	fmt.Fprintf(out, "%d %s, review threshold %d:\n", len(wait), noun, th.Threshold)
	urls := make([]string, len(wait))
	for i, w := range wait {
		_, name, _ := strings.Cut(w.Repo, "/")
		fmt.Fprintf(out, "  %s#%d %s  (queue %s)\n", name, w.Number, w.Title, w.Queue)
		urls[i] = w.URL
	}
	if !yes {
		over := &lifecycle.OverThresholdError{Kind: lifecycle.ThresholdReview, Count: th.Count, Threshold: th.Threshold}
		return fmt.Errorf("%w. %s starts them", over, strings.Join(append([]string{"lineup reviews start --over-threshold"}, prs...), " "))
	}
	var started []scheduler.TaskView
	if err := c.Do(scheduler.Request{Op: "reviews-start", URLs: urls}, &started); err != nil {
		return err
	}
	for _, t := range started {
		fmt.Fprintf(out, "Started %s: %s\n", t.ID, t.Title)
	}
	return nil
}

// printSkip says what a skip or an unskip did. It names the PR as owner/repo#n,
// in GitHub's spelling when the Scheduler found the PR, else as the user typed it.
func printSkip(out io.Writer, verb, pr string, res scheduler.SkipResult) {
	if key, err := scheduler.ParseReviewKey(res.URL); err == nil {
		pr = fmt.Sprintf("%s#%d", key.Repo, key.Number)
	}
	switch {
	case verb == "skip" && !res.Changed:
		fmt.Fprintf(out, "%s is already skipped.\n", pr)
	case verb == "skip":
		fmt.Fprintf(out, "Skipped %s: %s. No queue picks it until you run lineup reviews unskip %s.\n", pr, res.Title, pr)
		if res.Closed != "" {
			fmt.Fprintf(out, "Closed %s.\n", res.Closed)
		}
	case !res.Changed:
		fmt.Fprintf(out, "%s is not skipped.\n", pr)
	default:
		fmt.Fprintf(out, "Unskipped %s. The queues can pick it again.\n", pr)
	}
}

func cmdLs(c scheduler.Client, args []string, out io.Writer) error {
	var asJSON bool
	if _, err := parse("ls", "[--json]", args, func(fs *flag.FlagSet) { fs.BoolVar(&asJSON, "json", false, "print JSON") }); err != nil {
		return err
	}
	var v scheduler.BoardView
	if err := c.Do(scheduler.Request{Op: "ls", Usage: asJSON}, &v); err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(out).Encode(v)
	}
	if counts := thresholdCounts(v); counts != "" {
		fmt.Fprintln(out, counts)
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	for _, t := range v.Tasks {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", t.ID, t.Group, t.Stage, t.Repo, t.Title, t.Note)
	}
	return tw.Flush()
}

// cmdReady names each build Task whose PR waits only for the user's merge,
// one line each, and prints nothing when there is none. The Orchestrator's
// prompt hook runs it, so the Orchestrator knows these Tasks on each turn.
func cmdReady(c scheduler.Client, args []string, out io.Writer) error {
	if _, err := parse("ready", "", args, nil); err != nil {
		return err
	}
	var v scheduler.BoardView
	if err := c.Do(scheduler.Request{Op: "ls"}, &v); err != nil {
		return err
	}
	for _, t := range v.Tasks {
		if t.ReadyToLand() {
			fmt.Fprintf(out, "Ready to land: %s, PR #%d %s, %s\n", t.ID, t.PRNumber, t.PRURL, t.Title)
		}
	}
	return nil
}

func cmdShow(c scheduler.Client, args []string, out io.Writer) error {
	var asJSON bool
	fs, err := parse("show", "[--json] <task>", args, func(fs *flag.FlagSet) { fs.BoolVar(&asJSON, "json", false, "print JSON") })
	if err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errUsage
	}
	var d scheduler.TaskDetail
	if err := c.Do(scheduler.Request{Op: "show", Task: fs.Arg(0)}, &d); err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(out).Encode(d)
	}
	fmt.Fprintf(out, "%s  %s\n%s in %s", d.ID, d.Title, d.Stage, d.Repo)
	if d.Branch != "" { // a review Task has no branch
		fmt.Fprintf(out, " (%s)", d.Branch)
	}
	fmt.Fprintln(out)
	if d.Note != "" {
		fmt.Fprintln(out, d.Note)
	}
	for _, u := range []string{d.IssueURL, d.PRURL, d.Worktree} {
		if u != "" {
			fmt.Fprintln(out, u)
		}
	}
	if len(d.Bar) > 0 {
		fmt.Fprintln(out, "Landing bar")
		for _, line := range d.Bar {
			fmt.Fprintln(out, "  "+line)
		}
	}
	if len(d.Files) > 0 {
		fmt.Fprintln(out, "Changed files")
		for _, f := range d.Files {
			fmt.Fprintln(out, "  "+f)
		}
	}
	for _, line := range d.Usage.Lines() {
		fmt.Fprintln(out, line)
	}
	for _, e := range d.Events {
		fmt.Fprintf(out, "  %s  %-26s %s -> %s  %s\n", e.At.Local().Format(time.DateTime), e.Signal, e.From, e.To, e.Detail)
	}
	return nil
}

func cmdSteer(c scheduler.Client, args []string, out io.Writer) error {
	if len(args) != 2 {
		return fmt.Errorf("%w: lineup steer <task> \"<text>\"", errUsage)
	}
	return c.Do(scheduler.Request{Op: "steer", Task: args[0], Text: args[1]}, nil)
}

// cmdAsk is the Worker's own command. It puts its question, or the count of
// its Draft replies, on the Task's row. A Lead names the Worker that its
// question is about with --about (PROD-PROJ-011). The flags can come before
// or after the Task.
func cmdAsk(c scheduler.Client, args []string, out io.Writer) error {
	var drafts int
	var about string
	fs, err := parse("ask", `[--about <task>] <task> "<question>" | --drafts <n> <task>`, args, func(fs *flag.FlagSet) {
		fs.IntVar(&drafts, "drafts", 0, "the count of Draft replies that wait for the user")
		fs.StringVar(&about, "about", "", "the Worker's Task that a Lead's question is about")
	})
	pos, err := positionals(fs, err)
	if err != nil {
		return err
	}
	switch {
	case drafts == 0 && len(pos) == 2:
		return c.Do(scheduler.Request{Op: "ask", Task: pos[0], Text: pos[1], About: about}, nil)
	case drafts > 0 && len(pos) == 1 && about == "":
		return c.Do(scheduler.Request{Op: "ask", Task: pos[0], N: drafts}, nil)
	}
	fs.Usage()
	return errUsage
}

// cmdAnswer is the Lead's own command. It types its answer into the Worker
// that asked, citing the heading of the Brief that holds the answer
// (PROD-PROJ-010). The flag can come before or after the Task.
func cmdAnswer(c scheduler.Client, args []string, out io.Writer) error {
	req := scheduler.Request{Op: "answer"}
	fs, err := parse("answer", `<task> --cite "<heading>" "<text>"`, args, func(fs *flag.FlagSet) {
		fs.StringVar(&req.Cite, "cite", "", "the heading of the Brief that holds the answer")
	})
	pos, err := positionals(fs, err)
	if err != nil {
		return err
	}
	if len(pos) != 2 || strings.TrimSpace(req.Cite) == "" {
		fs.Usage()
		return errUsage
	}
	req.Task, req.Text = pos[0], pos[1]
	return c.Do(req, nil)
}

// cmdStatusline prints the status line of the Worker in this folder: its
// Task, Stage, and Project (PROD-WORKER-017). Claude Code runs it often and
// shows what it prints, so it waits at most 5 s, half of the refresh, and it
// prints nothing on any error, for example outside a Worker or with no
// Scheduler. A busy machine can slow the Scheduler's answer past 1 s.
func cmdStatusline(c scheduler.Client, args []string, out io.Writer) error {
	dir, _ := os.Getwd()
	c.Timeout = 5 * time.Second
	var line string
	if err := c.Do(scheduler.Request{Op: "statusline", Block: os.Getenv("REX_BLOCK"), Dir: dir}, &line); err != nil || line == "" {
		return nil
	}
	_, err := fmt.Fprintln(out, line)
	return err
}

// cmdQA is the QA Worker's own command. It reports one check: wait sets the
// next check, and pass or fail ends it (PROD-QA-005).
func cmdQA(c scheduler.Client, args []string, out io.Writer) error {
	req := scheduler.Request{Op: "qa"}
	switch {
	case len(args) == 4 && args[1] == "wait":
		req.Value, req.Text = args[2], args[3]
	case len(args) == 3 && (args[1] == "pass" || args[1] == "fail"):
		req.Text = args[2]
	default:
		return fmt.Errorf(`%w: lineup qa <task> wait <when> "<reason>" | pass "<summary>" | fail "<findings>"`, errUsage)
	}
	req.Task, req.Key = args[0], args[1]
	return c.Do(req, nil)
}

func cmdSet(c scheduler.Client, args []string, out io.Writer) error {
	if len(args) != 2 {
		return fmt.Errorf("%w: lineup set <task> key=value", errUsage)
	}
	k, v, ok := strings.Cut(args[1], "=")
	if !ok || k == "" {
		return fmt.Errorf("%w: lineup set <task> key=value", errUsage)
	}
	return c.Do(scheduler.Request{Op: "set", Task: args[0], Key: k, Value: v}, nil)
}

// thresholdCounts joins the count of each kind that has a threshold, for
// example build 4/5 · review 1/3.
func thresholdCounts(v scheduler.BoardView) string {
	var counts []string
	for _, t := range v.Thresholds {
		if t.Threshold > 0 {
			counts = append(counts, t.String())
		}
	}
	return strings.Join(counts, " · ")
}

// cmdThreshold prints the count and the threshold of each kind of work, one
// line each. With a kind and n, or off, it writes the threshold to
// [thresholds] in the config file, then gives it to the running Scheduler
// (PROD-LIFE-024).
func cmdThreshold(c scheduler.Client, args []string, out io.Writer) error {
	const use = "lineup threshold [<kind> <n>], where kind is projects, build, review, or qa, and n is at least 1, or off"
	switch len(args) {
	case 0:
		var v scheduler.BoardView
		if err := c.Do(scheduler.Request{Op: "ls"}, &v); err != nil {
			return err
		}
		for _, k := range lifecycle.ThresholdKinds {
			fmt.Fprintln(out, v.Threshold(k))
		}
		return nil
	case 2:
	default:
		return fmt.Errorf("%w: %s", errUsage, use)
	}
	k, kerr := lifecycle.ParseThresholdKind(args[0])
	n, nerr := lifecycle.ParseThreshold(args[1])
	if kerr != nil || nerr != nil {
		return fmt.Errorf("%w: %s", errUsage, use)
	}
	f, err := config.ReadFile(configPath())
	if err != nil {
		return err
	}
	value, done := strconv.Itoa(n), fmt.Sprintf("Set the %s threshold to %d", k, n)
	if n == 0 {
		value, done = strconv.Quote(lifecycle.ThresholdOff), fmt.Sprintf("Turned off the %s threshold", k)
	}
	if err := f.Apply(config.Edit{Level: config.LevelTop, Path: "thresholds." + string(k), Value: &value}); err != nil {
		return err
	}
	switch err := c.Do(scheduler.Request{Op: "threshold", Key: string(k), Value: args[1]}, nil); {
	case errors.Is(err, scheduler.ErrNotRunning):
		fmt.Fprintf(out, "%s in %s. The Scheduler is not running, so it takes the value at its next start.\n", done, f.Path)
	case err != nil:
		return err
	default:
		fmt.Fprintf(out, "%s.\n", done)
	}
	return nil
}

func cmdRerun(c scheduler.Client, args []string, out io.Writer) error {
	if len(args) != 2 {
		return fmt.Errorf("%w: lineup rerun <task> <stage>, for example ci_debug", errUsage)
	}
	return c.Do(scheduler.Request{Op: "rerun", Task: args[0], Stage: args[1]}, nil)
}

// cmdOpen brings the Task's live tab to the front. If the Task has no tab, it
// opens a new one that resumes the Task's conversation.
func cmdOpen(c scheduler.Client, args []string, out io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("%w: lineup open <task>", errUsage)
	}
	var res scheduler.OpenResult
	if err := c.Do(scheduler.Request{Op: "open", Task: args[0]}, &res); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s %s: %s\n", res.ID, res.Action, res.Title)
	return nil
}

// cmdClose ends the Task. With no ID, it ends the Task of the tab or the
// folder where it runs (PROD-TABS-021). It prints why lineup kept the Task's
// worktree, if lineup kept it (PROD-TABS-020).
func cmdClose(c scheduler.Client, args []string, out io.Writer) error {
	req := scheduler.Request{Op: "close"}
	switch len(args) {
	case 0:
		req.Block = os.Getenv("REX_BLOCK")
		if d, err := os.Getwd(); err == nil {
			req.Dir, _ = filepath.EvalSymlinks(d)
		}
	case 1:
		req.Task = args[0]
	default:
		return fmt.Errorf("%w: lineup close [<task>]", errUsage)
	}
	var why string
	if err := c.Do(req, &why); err != nil {
		return err
	}
	if why != "" {
		fmt.Fprintln(out, why)
	}
	return nil
}

func simple(op string) func(scheduler.Client, []string, io.Writer) error {
	return func(c scheduler.Client, args []string, out io.Writer) error {
		if len(args) != 1 {
			return fmt.Errorf("%w: lineup %s <task>", errUsage, op)
		}
		return c.Do(scheduler.Request{Op: op, Task: args[0]}, nil)
	}
}

func stateDir() string {
	if d := os.Getenv("LINEUP_STATE_DIR"); d != "" {
		return d
	}
	return filepath.Join(xdgStateHome(), "lineup")
}

func socketPath() string { return stateDir() + "/lineup.sock" }
