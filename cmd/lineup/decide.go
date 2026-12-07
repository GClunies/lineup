package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// choicesFor, unflagged, and choicesOf name the choice table of the
// scheduler, which the Board shares, so that the Board and lineup decide
// offer the same choices (PROD-PALETTE-001).
var (
	choicesFor = scheduler.ReasonChoices
	unflagged  = scheduler.StageChoices
	choicesOf  = scheduler.Choices
)

type decision struct {
	scheduler.TaskView
	Choices []scheduler.Choice `json:"choices"`
}

func decisions(v scheduler.BoardView) []decision {
	ds := []decision{}
	for _, kind := range []lifecycle.Kind{lifecycle.KindBuild, lifecycle.KindReview, lifecycle.KindQA, lifecycle.KindLead} {
		for _, t := range v.OfKind(kind).Tasks {
			if t.Group == lifecycle.GroupNeedsYou.String() {
				ds = append(ds, decision{t, choicesOf(t)})
			}
		}
	}
	return ds
}

// cmdDecide lists each Task in Needs you with its choices, or runs one choice
// (PROD-PALETTE-002).
func cmdDecide(c scheduler.Client, args []string, out io.Writer) error {
	var asJSON bool
	fs, err := parse("decide", `[--json] | <task> <choice> ["<text>"]`, args, func(fs *flag.FlagSet) {
		fs.BoolVar(&asJSON, "json", false, "print JSON")
	})
	if err != nil {
		return err
	}
	if n := fs.NArg(); asJSON && n > 0 || n == 1 || n > 3 {
		fs.Usage()
		return errUsage
	}
	var v scheduler.BoardView
	if err := c.Do(scheduler.Request{Op: "ls"}, &v); err != nil {
		return err
	}
	ds := decisions(v)
	if fs.NArg() == 0 {
		return printDecisions(ds, asJSON, out)
	}
	id, choiceID, text := fs.Arg(0), fs.Arg(1), fs.Arg(2)
	i := slices.IndexFunc(ds, func(d decision) bool { return strings.EqualFold(d.ID, id) })
	if i < 0 {
		return fmt.Errorf("%s does not need you", scheduler.CanonicalID(id))
	}
	d := ds[i]
	id = d.ID
	j := slices.IndexFunc(d.Choices, func(ch scheduler.Choice) bool { return ch.ID == choiceID })
	if j < 0 {
		var ids []string
		for _, ch := range d.Choices {
			ids = append(ids, ch.ID)
		}
		return fmt.Errorf("%s has no choice %q. Its choices are %s", id, choiceID, strings.Join(ids, ", "))
	}
	ch := d.Choices[j]
	switch {
	case ch.TakesText && strings.TrimSpace(text) == "":
		return fmt.Errorf(`%w: lineup decide %s %s "<text>"`, errUsage, id, choiceID)
	case !ch.TakesText && fs.NArg() == 3:
		return fmt.Errorf("%w: the choice %s takes no text", errUsage, choiceID)
	}
	req, err := ch.Request(d.TaskView, text)
	if err != nil {
		return err
	}
	return runChoice(c, ch.ID, req, out)
}

// runChoice sends the request of the choice and prints the reply as the
// command of the same name prints it.
func runChoice(c scheduler.Client, choice string, req scheduler.Request, out io.Writer) error {
	switch choice {
	case "open", "worker":
		var res scheduler.OpenResult
		if err := c.Do(req, &res); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s %s: %s\n", res.ID, res.Action, res.Title)
	case "close":
		var why string
		if err := c.Do(req, &why); err != nil {
			return err
		}
		if why != "" {
			fmt.Fprintln(out, why)
		}
	case "run":
		var v scheduler.TaskView
		if err := c.Do(req, &v); err != nil {
			return err
		}
		fmt.Fprintf(out, "Running %s (%s).\n", v.Title, v.ID)
	case "fix":
		var id string
		if err := c.Do(req, &id); err != nil {
			return err
		}
		fmt.Fprintf(out, "Filed %s. Start it with lineup add %s.\n", id, id)
	default:
		return c.Do(req, nil)
	}
	return nil
}

func printDecisions(ds []decision, asJSON bool, out io.Writer) error {
	if asJSON {
		return json.NewEncoder(out).Encode(struct {
			Tasks []decision `json:"tasks"`
		}{ds})
	}
	if len(ds) == 0 {
		fmt.Fprintln(out, "No Task needs you.")
		return nil
	}
	for _, d := range ds {
		note := d.Note
		if note == "" {
			note = d.Stage
		}
		fmt.Fprintf(out, "%s  %s  %s\n", d.ID, note, d.Title)
		for _, ch := range d.Choices {
			fmt.Fprintf(out, "  %-7s  %s\n", ch.ID, ch.Title)
		}
	}
	return nil
}
