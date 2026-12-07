package main

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// PROD-PROJ-010: lineup answer sends the Lead's answer with the heading of
// the Brief that it cites, with the flag before or after the Task.
func TestLineupAnswerSendsTheCitedHeading(t *testing.T) {
	want := scheduler.Request{Op: "answer", Task: "ENG-7", Cite: "Decisions", Text: "Bill monthly."}
	for _, args := range [][]string{
		{"ENG-7", "--cite", "Decisions", "Bill monthly."},
		{"--cite", "Decisions", "ENG-7", "Bill monthly."},
		{"ENG-7", "Bill monthly.", "--cite=Decisions"},
	} {
		c, got := fakeScheduler(t, map[string]scheduler.Response{"answer": {OK: true}})
		if err := cmdAnswer(c, args, &bytes.Buffer{}); err != nil {
			t.Fatalf("answer %q: %v", args, err)
		}
		if reqs := got(); len(reqs) != 1 || !reflect.DeepEqual(reqs[0], want) {
			t.Errorf("answer %q: requests %+v, want %+v", args, reqs, want)
		}
	}
	c, _ := fakeScheduler(t, nil)
	for _, args := range [][]string{{"ENG-7", "Bill monthly."}, {"ENG-7", "--cite", "Decisions"}, {"ENG-7", "--cite", "", "Bill monthly."}} {
		if err := cmdAnswer(c, args, &bytes.Buffer{}); !errors.Is(err, errUsage) {
			t.Errorf("answer %q: err = %v, want usage", args, err)
		}
	}
	if _, ok := clientCommands["answer"]; !ok {
		t.Fatal("lineup answer is not a client command")
	}
}

// PROD-PROJ-011: a Lead's ask names the Worker that its question is about.
func TestLineupAskAboutNamesTheWorker(t *testing.T) {
	want := scheduler.Request{Op: "ask", Task: "LEAD-1", About: "ENG-7", Text: "Bill monthly or yearly?"}
	for _, args := range [][]string{{"LEAD-1", "--about", "ENG-7", "Bill monthly or yearly?"}, {"--about", "ENG-7", "LEAD-1", "Bill monthly or yearly?"}} {
		c, got := fakeScheduler(t, map[string]scheduler.Response{"ask": {OK: true}})
		if err := cmdAsk(c, args, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if reqs := got(); len(reqs) != 1 || !reflect.DeepEqual(reqs[0], want) {
			t.Errorf("ask %q: requests %+v, want %+v", args, reqs, want)
		}
	}
	c, _ := fakeScheduler(t, nil)
	if err := cmdAsk(c, []string{"--drafts", "2", "--about", "ENG-7", "LEAD-1"}, &bytes.Buffer{}); !errors.Is(err, errUsage) {
		t.Errorf("drafts with --about: err = %v, want usage", err)
	}
}

// PROD-PALETTE-009: a Lead's question about a Worker offers Answer here, Open
// the tab, and Open the Worker's tab, which opens the Worker's Task. A
// question with no Worker offers the choices of any question.
func TestALeadsQuestionAboutAWorkerOffersTheWorkersTab(t *testing.T) {
	lead := needing("LEAD-1", lifecycle.ReasonQuestion)
	lead.Kind, lead.Stage, lead.StageKey, lead.Live, lead.About = lifecycle.KindLead, "Running", "running", true, "ENG-7"
	ids := func(t scheduler.TaskView) []string {
		var out []string
		for _, ch := range scheduler.Choices(t) {
			out = append(out, ch.ID+" "+ch.Title)
		}
		return out
	}
	if got, want := ids(lead), []string{"answer Answer here", "open Open the tab", "worker Open the Worker's tab"}; !slices.Equal(got, want) {
		t.Fatalf("choices %q, want %q", got, want)
	}
	plan := lead
	plan.About = ""
	if got, want := ids(plan), []string{"answer Answer here", "open Open the tab"}; !slices.Equal(got, want) {
		t.Fatalf("choices of a question of the plan %q, want %q", got, want)
	}
	opened := dataReply(t, scheduler.OpenResult{TaskView: scheduler.TaskView{ID: "ENG-7", Title: "Add invoices"}, Action: scheduler.OpenFocused})
	c, got := fakeScheduler(t, map[string]scheduler.Response{"ls": dataReply(t, scheduler.BoardView{Tasks: []scheduler.TaskView{lead}}), "open": opened})
	if err := cmdDecide(c, []string{"lead-1", "worker"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if reqs := got(); len(reqs) != 2 || !reflect.DeepEqual(reqs[1], scheduler.Request{Op: "open", Task: "ENG-7"}) {
		t.Fatalf("requests %+v, want ls then open ENG-7", reqs)
	}
}
