package board

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// lead is the Lead LEAD-1 of Billing in the Stage.
func lead(st lifecycle.Stage) scheduler.TaskView {
	t := tv("LEAD-1", st, "api", "Billing", "", time.Hour)
	t.Kind, t.Project = lifecycle.KindLead, "Billing"
	return t
}

// The Board lists a Lead in the group of its Stage: Shaping in Working, and
// Split ready in Needs you (PROD-PROJ-006).
func TestTheBoardListsALeadInTheGroupOfItsStage(t *testing.T) {
	for _, c := range []struct {
		st          lifecycle.Stage
		group, word string
	}{
		{lifecycle.Shaping, "Working", "shaping"},
		{lifecycle.SplitReady, "Needs you", "split ready"},
	} {
		m := openAll(newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: []scheduler.TaskView{lead(c.st)}}))
		out := screen(m)
		if headingCount(out, c.group) != 1 {
			t.Errorf("%s: want LEAD-1 in %s:\n%s", c.st, c.group, out)
		}
		if l := lineOf(t, out, "LEAD-1"); !strings.Contains(l, "  "+c.word) {
			t.Errorf("%s: the row %q lacks the status word %q", c.st, l, c.word)
		}
	}
}

// A Lead in Needs you counts in the mark of the my-lineup tab, as a build
// Task does, and the mark drops it when it leaves Needs you (PROD-BOARD-018).
func TestALeadInNeedsYouCountsInTheMarkOfTheTab(t *testing.T) {
	log := &statusLog{}
	v := needing(1)
	v.Tasks = append(v.Tasks, lead(lifecycle.SplitReady))
	m := New(v, Options{Client: &fakeClient{}, Status: log.record})
	m.Init()
	if got := log.take(); !slices.Equal(got, []int{2}) {
		t.Fatalf("Init reported %v, want [2]: the build Task and the Lead in Split ready", got)
	}
	v.Tasks[1] = lead(lifecycle.Shaping)
	show(m, v)
	if got := log.take(); !slices.Equal(got, []int{1}) {
		t.Fatalf("the Board reported %v, want [1] once the Lead shapes again", got)
	}
}

// A Task whose question waits for its Lead shows asked Lead in the Waiting
// group (PROD-BOARD-030, PROD-PROJ-010).
func TestATaskThatAskedItsLeadShowsAskedLead(t *testing.T) {
	task := scheduler.TaskView{ID: "ENG-1", Title: "Job", Stage: lifecycle.Working.String(), StageKey: lifecycle.Working.Key(),
		Group: "Waiting", Flag: string(lifecycle.ReasonAskedLead), Note: "asked Lead: Bill monthly?"}
	if got := statusOf(t, task); got != "asked Lead" {
		t.Fatalf("the row shows %q, want asked Lead", got)
	}
}

// A flagged Lead shows its flag in pink, also a flag that the Board has no
// word for, such as threshold or dependency closed (PROD-BOARD-030).
func TestAFlaggedLeadShowsItsFlagInPink(t *testing.T) {
	before := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(before) })
	lipgloss.SetColorProfile(termenv.TrueColor)
	const pink = "38;2;243;163;181"
	sgr := regexp.MustCompile(`\x1b\[([0-9;]*)m`)
	for _, flag := range []string{"threshold", "dependency closed"} {
		task := lead(lifecycle.Shaping)
		task.Flag, task.Group, task.Note = flag, "Needs you", flag+": what happened"
		m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(0, 5), Tasks: []scheduler.TaskView{task, tv("ENG-1", lifecycle.Working, "api", "Job", "", 0)}})
		m.sel = "ENG-1"
		l := lineOf(t, m.View(), "LEAD-1")
		at := strings.Index(l, flag)
		if at < 0 {
			t.Fatalf("the Lead's row lacks %q: %q", flag, l)
		}
		codes := sgr.FindAllStringSubmatch(l[:at], -1)
		if len(codes) == 0 || !strings.Contains(codes[len(codes)-1][1], pink) {
			t.Errorf("the Lead's row shows %q, want it in pink: %q", flag, l)
		}
	}
}
