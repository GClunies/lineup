package board

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// startEnv is mineEnv with ENG-9 selected and the listed skills.
func startEnv(t *testing.T, skills ...string) *workEnv {
	t.Helper()
	e, _ := mineEnv(t)
	e.m.opts.StartSkills = skills
	e.m.sel = "ENG-9"
	return e
}

func lastAdd(t *testing.T, e *workEnv) scheduler.Request {
	t.Helper()
	for _, c := range slices.Backward(e.sched.calls) {
		if c.Op == "add" {
			return c
		}
	}
	t.Fatalf("no add in %v", e.sched.ops())
	return scheduler.Request{}
}

func TestTheSkillPickerListsJustGoFirstAndJustGoSetsNoSkill(t *testing.T) {
	e := startEnv(t, "kit:test-first", "diagnosing-bugs")
	e.press("shift+enter")
	if e.m.mode != modeSkill || len(e.sched.calls) != 0 {
		t.Fatalf("mode %d, ops %v, want the skill picker and no op", e.m.mode, e.sched.ops())
	}
	v := e.m.View().Content
	i, j, k := strings.Index(v, "just go"), strings.Index(v, "kit:test-first"), strings.Index(v, "diagnosing-bugs")
	if i < 0 || i > j || j > k {
		t.Fatalf("picker rows out of order:\n%s", v)
	}
	e.press("enter")
	if got := e.sched.ops(); !slices.Equal(got, []string{"add"}) {
		t.Fatalf("just go ops = %v, want one add", got)
	}
	if set := e.sched.calls[0].Set; set != nil {
		t.Fatalf("just go set %v, want no override", set)
	}
	if !strings.Contains(e.m.status, "start ENG-9 ok") || strings.Contains(e.m.status, "·") {
		t.Fatalf("status %q, want start ENG-9 ok with no skill", e.m.status)
	}
}

func TestASkillStartSendsOneAddWithTheSkill(t *testing.T) {
	e := startEnv(t, "kit:test-first", "diagnosing-bugs")
	e.press("shift+enter", "down", "enter")
	if got := e.sched.ops(); !slices.Equal(got, []string{"add"}) {
		t.Fatalf("ops = %v, want one add", got)
	}
	if c := e.sched.calls[0]; c.Issue != "ENG-9" || !maps.Equal(c.Set, map[string]string{"skill": "kit:test-first"}) {
		t.Fatalf("add = %+v, want ENG-9 with the skill kit:test-first", c)
	}
	if !strings.Contains(e.m.status, "start ENG-9 ok · kit:test-first") {
		t.Fatalf("status %q", e.m.status)
	}
}

func TestEscInTheSkillPickerCancelsTheStart(t *testing.T) {
	e := startEnv(t, "kit:test-first")
	e.press("shift+enter", "down", "esc")
	if e.m.mode != modeNormal || len(e.sched.calls) != 0 {
		t.Fatalf("mode %d, ops %v, want the keys back and no op", e.m.mode, e.sched.ops())
	}
	if !strings.Contains(e.m.status, "start cancelled") {
		t.Fatalf("status %q", e.m.status)
	}
}

func TestThePickerOpensWithNoListedSkills(t *testing.T) {
	e := startEnv(t)
	e.press("shift+enter")
	if e.m.mode != modeSkill || len(e.sched.calls) != 0 {
		t.Fatalf("mode %d, ops %v", e.m.mode, e.sched.ops())
	}
	e.press("enter")
	if got := e.sched.ops(); !slices.Equal(got, []string{"add"}) {
		t.Fatalf("just go ops = %v, want one add", got)
	}
}

func TestTypedTextFiltersTheListedSkills(t *testing.T) {
	e := startEnv(t, "kit:test-first", "diagnosing-bugs")
	e.press("shift+enter", "test")
	v := e.m.View().Content
	if strings.Contains(v, "just go") || strings.Contains(v, "diagnosing-bugs") {
		t.Fatalf("typing must hide just go and the rows that do not match:\n%s", v)
	}
	e.press("enter")
	if c := lastAdd(t, e); c.Set["skill"] != "kit:test-first" {
		t.Fatalf("add = %+v, want the skill kit:test-first", c)
	}
}

func TestASkillThatIsNotListedStartsFromTheTypedText(t *testing.T) {
	e := startEnv(t, "kit:test-first")
	e.press("shift+enter", "/kit:plan")
	if v := e.m.View().Content; !strings.Contains(v, "kit:plan") {
		t.Fatalf("the typed skill is not a row:\n%s", v)
	}
	e.press("enter")
	if got := e.sched.ops(); !slices.Equal(got, []string{"add"}) {
		t.Fatalf("ops = %v, want one add", got)
	}
	if c := e.sched.calls[0]; c.Set["skill"] != "kit:plan" {
		t.Fatalf("add = %+v, want the typed skill without its slash", c)
	}
	if !strings.Contains(e.m.status, "start ENG-9 ok · kit:plan") {
		t.Fatalf("status %q", e.m.status)
	}
}

func TestSkillRows(t *testing.T) {
	listed := []string{"kit:test-first", "diagnosing-bugs"}
	for _, c := range []struct {
		typed string
		want  []string
	}{
		{"", []string{"", "kit:test-first", "diagnosing-bugs"}},
		{"test", []string{"kit:test-first", "test"}},
		{"diagnosing-bugs", []string{"diagnosing-bugs"}},
		{" /tdd ", []string{"tdd"}},
	} {
		if got := skillRows(c.typed, listed); !slices.Equal(got, c.want) {
			t.Errorf("skillRows(%q) = %q, want %q", c.typed, got, c.want)
		}
	}
}

func TestTheRepoPickerFiltersAndRemembersTheRepoOfTheProject(t *testing.T) {
	e := startEnv(t)
	e.sched.errs["add"] = errors.New(noMapping + " for ENG-9: pass a repo")
	e.press("shift+enter", "enter")
	if e.m.mode != modeRepo {
		t.Fatalf("mode %d, status %q, want the Repo picker", e.m.mode, e.m.status)
	}
	if v := e.m.View().Content; !strings.Contains(v, "Which Repo for ENG-9?") || !strings.Contains(v, "acme/data") || !strings.Contains(v, "acme/web") {
		t.Fatalf("picker:\n%s", v)
	}
	e.press("w", "e")
	if vis := rank(e.m.st.repoIn.Value(), repoLabels(e.m.st.repos)); len(vis) != 1 {
		t.Fatalf("fuzzy 'we' should leave web, got %v", vis)
	}
	delete(e.sched.errs, "add")
	e.press("enter")
	if got := e.remem["p1"]; got != "/Users/g/repos/acme/web" {
		t.Fatalf("remembered %v, want web for the Project p1", e.remem)
	}
	if got := e.sched.ops(); !slices.Equal(got, []string{"add", "add"}) {
		t.Fatalf("ops = %v, want the add, then the add with the Repo", got)
	}
	if c := lastAdd(t, e); c.Repo != "/Users/g/repos/acme/web" || c.Issue != "ENG-9" {
		t.Fatalf("second add = %+v", c)
	}
}

// An Issue that fits more than one Repo offers only those Repos.
func TestTheRepoPickerOffersOnlyTheReposThatTheAskNames(t *testing.T) {
	e := startEnv(t)
	e.sched.errs["add"] = &scheduler.RepoAsk{Issue: "ENG-9", Repos: []string{"crexi/backend", "crexi/data"}}
	e.press("shift+enter", "enter")
	if e.m.mode != modeRepo {
		t.Fatalf("mode %d, status %q, want the Repo picker", e.m.mode, e.m.status)
	}
	if len(e.reposKinds) != 0 {
		t.Fatalf("the picker asked for every Repo of %q", e.reposKinds)
	}
	v := e.m.View().Content
	if !strings.Contains(v, "crexi/backend") || !strings.Contains(v, "crexi/data") || strings.Contains(v, "acme/web") {
		t.Fatalf("picker:\n%s", v)
	}
	delete(e.sched.errs, "add")
	e.press("d", "a", "enter")
	if c := lastAdd(t, e); c.Repo != "crexi/data" || c.Issue != "ENG-9" {
		t.Fatalf("second add = %+v", c)
	}
	if got := e.sched.ops(); !slices.Equal(got, []string{"add", "add"}) {
		t.Fatalf("ops = %v", got)
	}
}

// The Repo picker asks for the Repos of the row's Kind, so it offers no Repo
// of another Tracker.
func TestTheRepoPickerAsksForTheReposOfTheRowsKind(t *testing.T) {
	e := startEnv(t)
	e.sched.errs["add"] = errors.New(noMapping + " for ENG-9: pass a repo")
	e.press("shift+enter", "enter")
	if e.m.mode != modeRepo {
		t.Fatalf("mode %d, status %q, want the Repo picker", e.m.mode, e.m.status)
	}
	if !slices.Equal(e.reposKinds, []string{scheduler.KindLinear}) {
		t.Fatalf("Repos kinds = %q, want linear", e.reposKinds)
	}
}

func TestTheSkillCarriesThroughTheRepoPicker(t *testing.T) {
	e := startEnv(t, "kit:test-first")
	e.sched.errs["add"] = errors.New(noMapping + " for ENG-9: pass a repo")
	e.press("shift+enter", "down", "enter")
	if e.m.mode != modeRepo {
		t.Fatalf("mode %d, status %q, want the Repo picker", e.m.mode, e.m.status)
	}
	e.press("enter")
	if got := e.sched.ops(); !slices.Equal(got, []string{"add", "add"}) {
		t.Fatalf("ops = %v, want the add, then the add with the Repo", got)
	}
	if c := lastAdd(t, e); c.Repo != "/Users/g/repos/acme/data" || c.Set["skill"] != "kit:test-first" {
		t.Fatalf("add = %+v, want the picked Repo and the skill", c)
	}
}

// A start that needs a Repo while the Repo picker is open waits its turn, and
// esc skips only the Issue of the open picker (PROD-BOARD-033).
func TestAStartThatNeedsARepoWaitsForTheOpenRepoPicker(t *testing.T) {
	e := startEnv(t)
	e.sched.errs["add ENG-9"] = errors.New(noMapping + " for ENG-9: pass a repo")
	e.sched.errs["add LOCAL-1"] = errors.New(noMapping + " for LOCAL-1: pass a repo")
	m, first := press(e.m, "shift+enter", "enter")
	m.sel = "LOCAL-1"
	m, second := press(m, "shift+enter", "enter")
	e.m = drain(drain(m, first), second)
	if v := screen(e.m); !strings.Contains(v, "Which Repo for ENG-9?") {
		t.Fatalf("want the Repo picker for ENG-9 first:\n%s", v)
	}
	e.press("esc")
	if v := screen(e.m); e.m.status != "start ENG-9 cancelled" || !strings.Contains(v, "Which Repo for LOCAL-1?") {
		t.Fatalf("status %q, want ENG-9 cancelled and the Repo picker for LOCAL-1:\n%s", e.m.status, v)
	}
	e.press("enter")
	if got := e.sched.ops(); !slices.Equal(got, []string{"add", "add", "add"}) {
		t.Fatalf("ops = %v, want the two adds, then the add of LOCAL-1 with the Repo", got)
	}
	if c := lastAdd(t, e); c.Issue != "LOCAL-1" || c.Repo != "/Users/g/repos/acme/data" || e.m.mode != modeNormal {
		t.Fatalf("last add = %+v, mode %d, want LOCAL-1 with the picked Repo and the keys back", c, e.m.mode)
	}
}

// overThresholdStart starts ENG-9 with the keys at the build threshold, so
// the add fails and the footer asks to start anyway. It returns the add that
// failed.
func overThresholdStart(t *testing.T, keys ...string) (*workEnv, scheduler.Request) {
	t.Helper()
	e := startEnv(t, "kit:test-first")
	e.sched.errs["add"] = &lifecycle.OverThresholdError{Kind: lifecycle.ThresholdBuild, Count: 5, Threshold: 5}
	e.press(keys...)
	if !strings.Contains(e.m.footer(), "6 build Tasks, threshold 5. Start anyway? (y/n)") {
		t.Fatalf("%v: footer %q, want the threshold question", keys, e.m.footer())
	}
	return e, lastAdd(t, e)
}

func TestAStartInARepoThatIsNotSetUpStartsNothing(t *testing.T) {
	e := startEnv(t, "kit:test-first")
	e.sched.errs["add"] = errors.New("repo not set up: acme/data")
	e.press("shift+enter", "down", "enter")
	if got := e.sched.ops(); !slices.Equal(got, []string{"add"}) {
		t.Fatalf("ops = %v, want only the refused add", got)
	}
	if want := "acme/data is not set up. Ask the Orchestrator to set it up"; e.m.status != want || e.m.mode != modeNormal {
		t.Fatalf("status %q mode %d, want %q", e.m.status, e.m.mode, want)
	}
}

func TestARepoPickedThatIsNotSetUpStartsNothing(t *testing.T) {
	e := startEnv(t, "kit:test-first")
	e.sched.errs["add"] = errors.New(noMapping + " for ENG-9: pass a repo")
	e.press("shift+enter", "down", "enter")
	if e.m.mode != modeRepo {
		t.Fatalf("mode %d, status %q, want the Repo picker", e.m.mode, e.m.status)
	}
	e.sched.errs["add"] = errors.New("repo not set up: acme/web")
	e.press("w", "e", "enter")
	if got := e.sched.ops(); !slices.Equal(got, []string{"add", "add"}) {
		t.Fatalf("ops = %v, want two refused adds", got)
	}
	if c := lastAdd(t, e); c.Repo != "/Users/g/repos/acme/web" {
		t.Fatalf("second add = %+v", c)
	}
	if want := "acme/web is not set up. Ask the Orchestrator to set it up"; e.m.status != want || e.m.mode != modeNormal {
		t.Fatalf("status %q mode %d, want %q", e.m.status, e.m.mode, want)
	}
}

// y sends the add again with the yes (PROD-LIFE-003).
func TestAYesSendsTheAddAgainPastTheThreshold(t *testing.T) {
	for _, keys := range [][]string{{"shift+enter", "enter"}, {"shift+enter", "down", "enter"}} {
		e, failed := overThresholdStart(t, keys...)
		e.press("y")
		want := failed
		want.OverThreshold = true
		if got := e.sched.ops(); !slices.Equal(got, []string{"add", "add"}) {
			t.Fatalf("%v: ops = %v, want the add, then the add with the yes", keys, got)
		}
		if last := lastAdd(t, e); !reflect.DeepEqual(last, want) {
			t.Fatalf("%v: second add = %+v, want %+v", keys, last, want)
		}
	}
}

// n, esc, or any other key starts nothing and says so.
func TestANoStartsNothingPastTheThreshold(t *testing.T) {
	for _, k := range []string{"n", "esc", "c"} {
		e, _ := overThresholdStart(t, "shift+enter", "enter")
		e.press(k)
		if e.m.mode != modeNormal || !slices.Equal(e.sched.ops(), []string{"add"}) || e.m.status != "start cancelled" {
			t.Fatalf("%s: mode %d, ops %v, status %q, want the keys back, no other op, and start cancelled", k, e.m.mode, e.sched.ops(), e.m.status)
		}
	}
}

func TestSearchPutsAnExactWordFirst(t *testing.T) {
	labels := []string{"ENGX  Engineering Experience", "ENG  Engineering", "XENG  xENG (Platform Chapter)"}
	if got := rank("eng", labels); got[0] != 1 {
		t.Fatalf("rank = %v, want ENG first", got)
	}
}
