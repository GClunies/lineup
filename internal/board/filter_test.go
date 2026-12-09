package board

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"pgregory.net/rapid"
)

// typeText sends s as one run of runes, as a terminal sends fast input.
func (e *workEnv) typeText(s string) {
	t, cmd := e.m.Update(tea.KeyPressMsg{Text: s})
	e.m = drain(t.(Model), cmd)
}

// bodyIDs lists the IDs of the rows above the strip that keep takes, top to
// bottom.
func bodyIDs(m Model, keep func(id string) bool) []string {
	var ids []string
	for _, l := range strings.Split(bodyOf(m), "\n") {
		if f := strings.Fields(strings.TrimLeft(l, " ▸")); len(f) > 0 && keep(f[0]) {
			ids = append(ids, f[0])
		}
	}
	return ids
}

// rowLabels are the work view's rows as the filter matches them, by ID.
func rowLabels(m Model) (ids, labels []string) {
	for _, t := range m.tasks {
		ids, labels = append(ids, t.ID), append(labels, t.ID+"  "+t.Title)
	}
	for _, r := range m.issues {
		ids, labels = append(ids, r.ID), append(labels, r.ID+"  "+r.Title)
	}
	return ids, labels
}

func TestTheFilterShowsAMatchFromAClosedGroupAndEscRestoresTheRows(t *testing.T) {
	e := groupEnv(t)
	before := screen(e.m)
	if !strings.Contains(before, "Backlog 1 …") || strings.Contains(before, "ENG-20 ") {
		t.Fatalf("Backlog does not start closed:\n%s", before)
	}
	e.press("/", "eng-20")
	v := screen(e.m)
	if e.m.mode != modeFilter || !strings.Contains(v, "/ eng-20") {
		t.Fatalf("mode %d, want the filter line:\n%s", e.m.mode, v)
	}
	if !strings.Contains(v, "Backlog 1\n") || !strings.Contains(v, "ENG-20 ") || strings.Contains(v, "ENG-9 ") || hasHeading(v, "Up next") {
		t.Fatalf("the filter does not show just ENG-20 in an open Backlog:\n%s", v)
	}
	e.press("esc")
	if after := screen(e.m); after != before || e.m.mode != modeNormal {
		t.Fatalf("esc did not restore the rows, mode %d:\n%s\nwant\n%s", e.m.mode, after, before)
	}
}

func TestEveryGroupWithAMatchOpensAndItsHeadingCountsTheMatches(t *testing.T) {
	e := groupEnv(t)
	e.press("/", "rename")
	v := screen(e.m)
	inOrder(t, v, "Up next 1\n", "LOCAL-1", "Done 1\n", "ENG-560")
	for _, gone := range []string{"ENG-9 ", "ENG-588"} {
		if strings.Contains(v, gone) {
			t.Fatalf("the filter shows %q:\n%s", gone, v)
		}
	}
	for _, g := range []string{"Working", "Backlog"} {
		if hasHeading(v, g) {
			t.Fatalf("the filter shows the %s heading:\n%s", g, v)
		}
	}
	if got := e.m.rowIDs(); !slices.Equal(got, []string{"LOCAL-1", "ENG-560"}) {
		t.Fatalf("j and k stop at %v, want just the two matches", got)
	}
}

func TestEnterKeepsTheFilterAndTheKeysWorkOnTheMatches(t *testing.T) {
	e := groupEnv(t)
	e.press("/", "eng-20", "enter")
	if e.m.mode != modeNormal || e.m.sel != "ENG-20" {
		t.Fatalf("mode %d sel %q, want the keys back on ENG-20", e.m.mode, e.m.sel)
	}
	v := screen(e.m)
	if !strings.Contains(v, "/ eng-20") || strings.Contains(v, "ENG-9 ") {
		t.Fatalf("enter dropped the filter:\n%s", v)
	}
	if f := footerAt(e.m, 200); !strings.Contains(f, "esc clear the filter") || !strings.Contains(f, "shift+enter start") {
		t.Fatalf("footer %q, want the row's keys and esc clear the filter", f)
	}
	e.press("shift+enter")
	if v := screen(e.m); !strings.Contains(v, "Which skill for ENG-20?") {
		t.Fatalf("shift+enter under the filter: want the skill picker for ENG-20:\n%s", v)
	}
	e.press("esc", "esc")
	if v := screen(e.m); strings.Contains(v, "/ eng-20") || !strings.Contains(v, "ENG-9 ") {
		t.Fatalf("esc did not clear the filter:\n%s", v)
	}
}

func TestDigitsAndLettersInTheFilterStayText(t *testing.T) {
	e := groupEnv(t)
	e.press("/", "1", "2", "q", "s", "j")
	if e.m.mode != modeFilter || e.m.filter.Value() != "12qsj" {
		t.Fatalf("mode %d filter %q, want the filter open with 12qsj", e.m.mode, e.m.filter.Value())
	}
	if len(e.sched.calls) != 0 {
		t.Fatalf("typing ran ops %v", e.sched.ops())
	}
}

// A terminal can send fast input as one run of runes. A run that spells a
// key name, for example "up" or "esc", is still text.
func TestARunOfRunesThatSpellsAKeyNameStaysText(t *testing.T) {
	e := groupEnv(t)
	e.press("/")
	for _, run := range []string{"up", "down", "esc", "enter", "tab"} {
		e.typeText(run)
	}
	if e.m.mode != modeFilter || e.m.filter.Value() != "updownescentertab" {
		t.Fatalf("mode %d filter %q, want the filter open with updownescentertab", e.m.mode, e.m.filter.Value())
	}
}

// The filter shows exactly the rows that match, and esc gives back the
// screen as it was.
func TestTheFilterNeverShowsARowThatDoesNotMatchAndEscRestoresTheScreen(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		e := groupEnv(t)
		q := rapid.StringMatching(`[a-z0-9-][a-z0-9 -]{0,4}`).Draw(rt, "q")
		before := screen(e.m)
		ids, labels := rowLabels(e.m)
		var want []string
		for _, i := range rank(strings.TrimSpace(q), labels) {
			want = append(want, ids[i])
		}
		e.press("/")
		e.typeText(q)
		if rapid.Bool().Draw(rt, "enter first") {
			e.press("enter")
		}
		got := bodyIDs(e.m, func(id string) bool { return slices.Contains(ids, id) })
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			rt.Fatalf("filter %q shows %v, want %v:\n%s", q, got, want, screen(e.m))
		}
		e.press("esc")
		if after := screen(e.m); after != before {
			rt.Fatalf("esc after %q gave\n%s\nwant\n%s", q, after, before)
		}
	})
}
