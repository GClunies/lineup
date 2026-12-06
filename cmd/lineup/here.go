package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// tabAction is one action of the Task of a tab, with its letter. URL is the
// page that open opens.
type tabAction struct {
	Key   string `json:"key"`
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}

// actionsOf lists the actions of t in the order that Lineup Here… shows them.
// Each one is there only when it applies, and m, o, and x apply as the
// Board's keys do (PROD-PALETTE-011).
func actionsOf(t scheduler.TaskView) []tabAction {
	var as []tabAction
	if t.StageKey == lifecycle.ReadyToLand.Key() {
		as = append(as, tabAction{Key: "m", ID: "merge", Title: "Merge the PR"})
	}
	if t.Live {
		as = append(as, tabAction{Key: "s", ID: "steer", Title: "Tell the Worker"})
	}
	done := t.StageKey == lifecycle.Done.Key()
	if !done {
		as = append(as, tabAction{Key: "r", ID: "rerun", Title: "Run a Stage again"})
	}
	switch {
	case t.PRURL != "":
		as = append(as, tabAction{Key: "o", ID: "open", Title: "Open the PR", URL: t.PRURL})
	case t.IssueURL != "":
		as = append(as, tabAction{Key: "o", ID: "open", Title: "Open the Issue", URL: t.IssueURL})
	}
	if done && !t.Tab {
		return append(as, tabAction{Key: "x", ID: "archive", Title: "Archive the Task"})
	}
	return append(as, tabAction{Key: "x", ID: "close", Title: "Close the Task"})
}

// hereRequest is a request of op for the Task of this tab or this folder. It
// names the Rex block and the real folder, so the Scheduler finds the Task of
// the tab, else of the folder (PROD-TABS-021).
func hereRequest(op string) scheduler.Request {
	req := scheduler.Request{Op: op, Block: os.Getenv("REX_BLOCK")}
	if d, err := os.Getwd(); err == nil {
		req.Dir, _ = filepath.EvalSymlinks(d)
	}
	return req
}

// cmdHere lists the Task of this tab or this folder with its actions. Lineup
// Here… in rex/lineup.lua reads its --json output (PROD-PALETTE-011).
func cmdHere(c scheduler.Client, args []string, out io.Writer) error {
	var asJSON bool
	fs, err := parse("here", "[--json]", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&asJSON, "json", false, "print JSON")
	})
	if err != nil {
		return err
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return errUsage
	}
	var t *scheduler.TaskView
	if err := c.Do(hereRequest("here"), &t); err != nil {
		return err
	}
	as := []tabAction{}
	if t != nil {
		as = actionsOf(*t)
	}
	if asJSON {
		return json.NewEncoder(out).Encode(struct {
			Task    *scheduler.TaskView `json:"task"`
			Actions []tabAction         `json:"actions"`
		}{t, as})
	}
	if t == nil {
		fmt.Fprintln(out, "No Task has this tab or this folder.")
		return nil
	}
	fmt.Fprintf(out, "%s  %s\n", t.ID, t.Title)
	for _, a := range as {
		fmt.Fprintf(out, "  %s  %s\n", a.Key, a.Title)
	}
	return nil
}
