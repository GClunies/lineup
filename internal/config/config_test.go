package config

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func write(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func fakeBin(t *testing.T, dir, name string) string {
	t.Helper()
	return write(t, filepath.Join(dir, name), "#!/bin/sh\n")
}

func load(t *testing.T, text string) *Global {
	t.Helper()
	g, err := Load(write(t, filepath.Join(t.TempDir(), "config.toml"), text))
	if err != nil {
		t.Fatal(err)
	}
	g.home = "/home/u"
	bin := fakeBin(t, t.TempDir(), "claude")
	g.lookPath = func(string) (string, error) { return bin, nil }
	return g
}

// loadFixture loads the config text from a home folder that fixtureHome
// makes, and returns the home folder.
func loadFixture(t *testing.T, text string) (*Global, string) {
	t.Helper()
	home := fixtureHome(t)
	g, err := Load(write(t, filepath.Join(home, ".config", "lineup", "config.toml"), text))
	if err != nil {
		t.Fatal(err)
	}
	bin := fakeBin(t, t.TempDir(), "claude")
	g.lookPath = func(string) (string, error) { return bin, nil }
	return g, home
}

func loadErr(t *testing.T, text string) error {
	t.Helper()
	_, err := Load(write(t, filepath.Join(t.TempDir(), "c.toml"), text))
	return err
}

// gitCheckout makes a git checkout at home/rel with the origin, or with no
// origin when origin is "".
func gitCheckout(t *testing.T, home, rel, origin string) {
	t.Helper()
	dir := filepath.Join(home, rel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "init", "-q")
	if origin != "" {
		gitRun(t, dir, "remote", "add", "origin", origin)
	}
}

func TestMissingFileMeansDefaults(t *testing.T) {
	g, err := Load(filepath.Join(t.TempDir(), "none.toml"))
	if err != nil {
		t.Fatal(err)
	}
	bin := fakeBin(t, t.TempDir(), "claude")
	g.lookPath = func(string) (string, error) { return bin, nil }
	r, err := g.Resolve(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.PollInterval != 30*time.Second {
		t.Errorf("defaults wrong: %+v", r)
	}
	if r.Budgets != (lifecycle.Budgets{CIDebug: 3, Responding: 3}) {
		t.Errorf("budgets = %+v", r.Budgets)
	}
	want := StageConfig{Model: "claude-opus-5-5", Effort: "high"}
	for _, st := range []lifecycle.Stage{lifecycle.Working, lifecycle.CIDebug, lifecycle.Responding, lifecycle.Reviewing, lifecycle.Verifying} {
		if r.Stages[st] != want {
			t.Errorf("%s = %+v", st, r.Stages[st])
		}
	}
	if want.Skill = "grilling"; r.Stages[lifecycle.Shaping] != want {
		t.Errorf("Shaping = %+v, want %+v", r.Stages[lifecycle.Shaping], want)
	}
	if len(r.Stages) != 6 || r.Claude != bin {
		t.Errorf("stages %d claude %v", len(r.Stages), r.Claude)
	}
}

func TestUnknownKeysAreAnError(t *testing.T) {
	for name, text := range map[string]string{
		"top":      "wip_capp = 3\n",
		"defaults": "[defaults]\nwip_capp = 3\n",
		"nested":   "[defaults.budgets]\nci_debugg = 1\n",
		"repo":     "[repos.\"o/r\"]\nbogus = 1\n",
		"stage":    "[defaults.stage.default]\nmodle = \"x\"\n",
		"removed":  "auto_merge = true\n",
	} {
		if err := loadErr(t, text); err == nil || !strings.Contains(err.Error(), "unknown keys") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestStartSkills(t *testing.T) {
	if got := load(t, "").StartSkills(); len(got) != 0 {
		t.Errorf("default = %v", got)
	}
	got := load(t, "start_skills = [\"kit:tdd\", \"diagnosing-bugs\"]\n").StartSkills()
	if !slices.Equal(got, []string{"kit:tdd", "diagnosing-bugs"}) {
		t.Errorf("start_skills = %v", got)
	}
	if err := loadErr(t, "start_skills = [\"\"]\n"); err == nil {
		t.Error("an empty skill name must fail at load")
	}
}

func TestAnAdHocSessionIsAnUnknownKey(t *testing.T) {
	err := loadErr(t, "ad_hoc_session = \"scratch\"\n")
	if err == nil || !strings.Contains(err.Error(), "unknown keys: ad_hoc_session. An ad hoc Task opens in its Repo's session") {
		t.Fatalf("err = %v, want unknown keys: ad_hoc_session with the hint", err)
	}
}

func TestLinearClientID(t *testing.T) {
	if got := load(t, "").LinearClientID("acme"); got != "" {
		t.Errorf("default = %q", got)
	}
	g := load(t, "linear_client_id = \"abc123\"\n[linear.acme]\nclient_id = \"work-app\"\n")
	for ws, want := range map[string]string{"acme": "work-app", "home": "abc123", "": "abc123"} {
		if got := g.LinearClientID(ws); got != want {
			t.Errorf("LinearClientID(%q) = %q, want %q", ws, got, want)
		}
	}
}

func TestInvalidValuesFailAtLoad(t *testing.T) {
	for name, text := range map[string]string{
		"threshold":  "[thresholds]\nbuild = 0\n",
		"interval":   "[defaults]\npoll_interval = \"soon\"\n",
		"budget":     "[defaults.budgets]\nci_debug = -1\n",
		"stage":      "[defaults.stage.done]\nmodel = \"x\"\n",
		"user stage": "[defaults.stage.review_ready]\nmodel = \"x\"\n",
		"repo":       "[repos.\"o/r\"]\nbudgets.ci_debug = -1\n",
		"event":      "[linear.w.status.ENG]\nbogus = \"x\"\n",
	} {
		if err := loadErr(t, text); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if err := loadErr(t, "roots = [\"~/repos\", \" \"]\n"); err == nil || !strings.HasSuffix(err.Error(), "roots[1] is empty") {
		t.Errorf("an empty root: err = %v", err)
	}
}

func TestARestartsBudgetIsAnUnknownKey(t *testing.T) {
	err := loadErr(t, "[defaults.budgets]\nrestarts = 2\n")
	if err == nil || !strings.Contains(err.Error(), "unknown keys: defaults.budgets.restarts") {
		t.Fatalf("err = %v, want unknown keys: defaults.budgets.restarts", err)
	}
}

// precedenceConfig sets keys at each level: [defaults], crexi/*, and
// crexi/data. Each table sets only some of its keys.
const precedenceConfig = `
roots = ["~/repos"]

[defaults]
poll_interval = "10s"
[defaults.budgets]
ci_debug = 1
responding = 7
[defaults.stage.default]
model = "global-model"
effort = "low"
[defaults.stage.working]
model = "working-model"

[repos."crexi/*"]
budgets.responding = 3
poll_interval = "20s"
[repos."crexi/*".stage.default]
effort = "max"
[repos."crexi/*".review_bot]
name = "greptile"

[repos."crexi/data"]
budgets.responding = 2
teams = ["APP"]
tracker = "linear"
[repos."crexi/data".stage.ci_debug]
skill = "diagnosing-bugs"
[repos."crexi/data".review_bot]
min_review_score = 4
`

func TestPrecedence(t *testing.T) {
	g, home := loadFixture(t, precedenceConfig)
	resolve := func(rel string, overrides map[string]string) Resolved {
		t.Helper()
		r, err := g.Resolve(filepath.Join(home, rel), overrides)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	r := resolve("repos/crexi/data", nil)
	if r.Budgets.Responding != 2 {
		t.Errorf("the owner/repo table must beat the owner/* table: responding %d", r.Budgets.Responding)
	}
	if r.PollInterval != 20*time.Second || r.Budgets.CIDebug != 1 {
		t.Errorf("each key must layer on its own: %+v", r)
	}
	if got := r.Stages[lifecycle.Working]; got.Model != "working-model" || got.Effort != "max" {
		t.Errorf("a stage section must beat any default, working = %+v", got)
	}
	if got := r.Stages[lifecycle.Responding]; got.Model != "global-model" || got.Effort != "max" {
		t.Errorf("responding = %+v", got)
	}
	if got := r.Stages[lifecycle.CIDebug]; got.Skill != "diagnosing-bugs" {
		t.Errorf("ci_debug = %+v", got)
	}
	if b := r.Bar.Bot; b == nil || b.Bot != "greptile" || b.MinScore != 4 {
		t.Errorf("the review_bot keys of two levels must merge: %+v", b)
	}

	r = resolve("repos/crexi/web", nil)
	if r.Budgets.Responding != 3 || r.PollInterval != 20*time.Second || r.Stages[lifecycle.CIDebug].Skill != "" {
		t.Errorf("crexi/web takes the owner/* table only: %+v", r)
	}
	if b := r.Bar.Bot; b == nil || b.MinScore != 5 {
		t.Errorf("crexi/web bot = %+v, want greptile at its top score", b)
	}

	r = resolve("repos/gclunies/lineup", nil)
	if r.Budgets.Responding != 7 || r.PollInterval != 10*time.Second || r.Stages[lifecycle.Responding].Effort != "low" || r.Bar.Bot != nil {
		t.Errorf("GClunies/lineup takes [defaults] only: %+v", r)
	}

	r = resolve("repos/crexi/data", map[string]string{"model": "task-model"})
	for st, sc := range r.Stages {
		if sc.Model != "task-model" {
			t.Errorf("a Task override must beat each table: %s = %+v", st, sc)
		}
	}
}

func TestARepoKeyIgnoresCase(t *testing.T) {
	g, home := loadFixture(t, "roots = [\"~/repos\"]\n[repos.\"gclunies/HOD\"]\nbudgets.responding = 2\n[repos.\"CREXI/*\"]\nbudgets.responding = 4\n")
	for rel, want := range map[string]int{"repos/gclunies/hod": 2, "repos/crexi/web": 4, "repos/gclunies/lineup": 3} {
		if r, err := g.Resolve(filepath.Join(home, rel), nil); err != nil || r.Budgets.Responding != want {
			t.Errorf("%s: responding %d %v, want %d", rel, r.Budgets.Responding, err, want)
		}
	}
	err := loadErr(t, "[repos.\"crexi/data\"]\nbudgets.responding = 2\n[repos.\"Crexi/Data\"]\nbudgets.responding = 3\n")
	if want := `repos."crexi/data": repos."Crexi/Data" names the same Repo`; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("two keys that differ in case: err = %v, want %q", err, want)
	}
}

func TestACheckoutWithNoGitHubOriginIsLocal(t *testing.T) {
	g, home := loadFixture(t, "roots = [\"~/repos\"]\n[repos.\"local/brain\"]\nbudgets.responding = 9\n[repos.\"local/*\"]\npoll_interval = \"5s\"\n")
	r, err := g.Resolve(filepath.Join(home, "repos/gclunies/brain"), nil)
	if err != nil || r.Budgets.Responding != 9 || r.PollInterval != 5*time.Second {
		t.Fatalf("brain: %+v %v, want its local/brain and local/* tables", r, err)
	}
	if r, _ := g.Resolve(filepath.Join(home, "repos/gclunies/hod"), nil); r.Budgets.Responding != 3 || r.PollInterval != 30*time.Second {
		t.Errorf("hod has a GitHub origin, so no local table applies: %+v", r)
	}
}

func TestARepoKeyIsOwnerRepoOrOwnerStar(t *testing.T) {
	for _, key := range []string{"crexi", "*/data", "*/*", "crexi/da ta", "crexi/d*", "crexi/data/x", "/data", "crexi/", "cr?xi/data", "crexi/**"} {
		err := loadErr(t, "[repos."+strconv.Quote(key)+"]\nbudgets.responding = 2\n")
		if want := "repos." + strconv.Quote(key) + ": a Repo key is owner/repo or owner/*"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", key, err, want)
		}
	}
	load(t, "[repos.\"crexi/*\"]\nbudgets.responding = 2\n[repos.\"crexi/data.review\"]\nbudgets.responding = 3\n")
}

func TestTheOldFormFailsAtLoadAndNamesTheMigration(t *testing.T) {
	for text, want := range map[string]string{
		"[[repos]]\nmatch = \"~/repos/*/*\"\n":                   `[[repos]] tables are gone. Run lineup config migrate to rewrite the file with roots and [repos."owner/repo"] tables`,
		"poll_interval = \"1s\"\n[[repos]]\nmatch = \"~/r/*\"\n": "[[repos]] tables are gone. Run lineup config migrate",
		"start_skills = [\"x\"]\npoll_interval = \"1s\"\n":       "poll_interval belongs in [defaults]. Run lineup config migrate to move it",
		"poll_interval = \"10s\"\nbudgets.ci_debug = 3\n":        "poll_interval belongs in [defaults]. Run lineup config migrate to move it",
		"[budgets]\nci_debug = 1\n":                              "budgets belongs in [defaults]",
		"[stage.default]\nmodel = \"m\"\n":                       "stage belongs in [defaults]",
		"stage.default = { model = \"m\" }\n":                    "stage belongs in [defaults]",
		"[review_bot]\nname = \"greptile\"\n":                    "review_bot belongs in [defaults]",
		"[github.labels]\nstarted = \"x\"\n[landing_bar]\n":      "landing_bar belongs in [defaults]",
		"[merged]\nclose_tab = true\n":                           "merged belongs in [defaults]. Run lineup config migrate to move it",
	} {
		path := write(t, filepath.Join(t.TempDir(), "config.toml"), text)
		if _, err := Load(path); err == nil || !strings.HasPrefix(err.Error(), path+": "+want) {
			t.Errorf("%q: err = %v, want %q", text, err, want)
		}
	}
}

// PROD-CONFIG-016: an old limit stops the load, and the error names the
// command that moves or removes it.
func TestAnOldLimitStopsTheLoadAndNamesTheMigration(t *testing.T) {
	const moves = " threshold in [thresholds] replaces it. Run lineup config migrate to move it"
	const goes = " threshold in [thresholds] has one count for every Repo and queue. Run lineup config migrate to remove it"
	for text, want := range map[string]string{
		"wip_cap = 3\n":                                "wip_cap is gone: the build" + moves,
		"[defaults]\nwip_cap = 3\n":                    "defaults.wip_cap is gone: the build" + moves,
		"[review]\nslots = 2\n":                        "review.slots is gone: the review" + moves,
		"[qa]\nslots = 2\n":                            "qa.slots is gone: the qa" + moves,
		"[repos.\"o/r\"]\nwip_cap = 2\n":               `repos."o/r".wip_cap is gone: the build` + goes,
		"[defaults.qa]\nslots = 2\n":                   "defaults.qa.slots is gone: the qa" + goes,
		"[repos.\"o/r\".qa]\nslots = 2\n":              `repos."o/r".qa.slots is gone: the qa` + goes,
		"[[review.queues]]\nname = \"q\"\nslots = 2\n": "review.queues[0].slots is gone: the review" + goes,
	} {
		path := write(t, filepath.Join(t.TempDir(), "config.toml"), text)
		if _, err := Load(path); err == nil || err.Error() != path+": "+want {
			t.Errorf("%q: err = %v, want %q", text, err, want)
		}
	}
}

func TestALaterStageModelIsRejected(t *testing.T) {
	for _, key := range []string{"ci_debug", "responding"} {
		for _, field := range []string{"model", "effort"} {
			text := fmt.Sprintf("[defaults.stage.%s]\n%s = \"x\"\n", key, field)
			want := fmt.Sprintf("stage.%s.%s: a Task keeps the %s of the Stage its Worker starts in", key, field, field)
			if err := loadErr(t, text); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s.%s: err = %v, want %q", key, field, err, want)
			}
		}
	}
	if err := loadErr(t, "[repos.\"o/r\".stage.ci_debug]\nmodel = \"x\"\n"); err == nil || !strings.Contains(err.Error(), `repos."o/r": stage.ci_debug.model`) {
		t.Errorf("a Repo table: err = %v, want the stage.ci_debug.model message", err)
	}
	g := load(t, "[defaults.stage.default]\nmodel = \"d\"\n[defaults.stage.working]\neffort = \"max\"\n[defaults.stage.reviewing]\nmodel = \"r\"\n[defaults.stage.ci_debug]\nskill = \"diagnosing-bugs\"\n")
	r, err := g.Resolve(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Stages[lifecycle.CIDebug]; got.Skill != "diagnosing-bugs" || got.Model != "d" {
		t.Errorf("ci_debug = %+v, want its skill and the default model", got)
	}
}

func TestOverridesApplyLast(t *testing.T) {
	g := load(t, "[defaults.stage.working]\nmodel = \"m\"\n")
	r, err := g.Resolve(t.TempDir(), map[string]string{"model": "x"})
	if err != nil {
		t.Fatal(err)
	}
	for st, sc := range r.Stages {
		if sc.Model != "x" {
			t.Errorf("%s = %+v", st, sc)
		}
	}
	if !r.PR {
		t.Errorf("%+v", r)
	}
	if r, err := g.Resolve(t.TempDir(), map[string]string{"pr": "false"}); err != nil || r.PR {
		t.Errorf("pr=false: PR %v, err %v", r.PR, err)
	}
	if _, err := g.Resolve(t.TempDir(), map[string]string{"pr": "no"}); err == nil {
		t.Error("pr=no accepted")
	}
	if _, err := g.Resolve(t.TempDir(), map[string]string{"nope": "1"}); err == nil {
		t.Error("unknown override accepted")
	}
}

func TestHarnessKeyIsRejected(t *testing.T) {
	const msg = "harness is no longer a setting, lineup runs claude"
	for name, text := range map[string]string{
		"table":     "[harness.claude]\npath = \"/bin/claude\"\n",
		"stage key": "[defaults.stage.default]\nharness = \"pi\"\n",
		"repos key": "[repos.\"o/r\".stage.working]\nharness = \"pi\"\n",
	} {
		global := write(t, filepath.Join(t.TempDir(), "config.toml"), text)
		if _, err := Load(global); err == nil || err.Error() != global+": "+msg {
			t.Errorf("global %s: err = %v", name, err)
		}
	}
	if _, err := load(t, "").Resolve(t.TempDir(), map[string]string{"harness": "pi"}); err == nil || err.Error() != msg {
		t.Errorf("override: err = %v", err)
	}
}

func TestMissingClaudeIsAnError(t *testing.T) {
	g := load(t, "")
	g.lookPath = func(string) (string, error) { return "", os.ErrNotExist }
	if _, err := g.Resolve(t.TempDir(), nil); err == nil {
		t.Fatal("no error")
	}
}

func TestATeamCanBeOnMoreThanOneRepo(t *testing.T) {
	g := load(t, "[repos.\"crexi/data\"]\nteams = [\"PD\"]\ntracker = \"linear\"\n"+
		"[repos.\"crexi/backend\"]\nteams = [\"pd\", \"ENG\"]\ntracker = \"linear\"\n")
	for team, want := range map[string][]string{
		"PD": {"crexi/backend", "crexi/data"}, "eng": {"crexi/backend"}, "NOPE": nil,
	} {
		if got := g.ReposForTeam(team); !slices.Equal(got, want) {
			t.Errorf("ReposForTeam(%q) = %q, want %q", team, got, want)
		}
	}
}

// The teams of a Repo come from its own table, by its key in any case
// (PROD-PROJ-032).
func TestTeamsAreTheTeamsOfTheReposOwnTable(t *testing.T) {
	g := load(t, "[repos.\"crexi/*\"]\ntracker = \"linear\"\n[repos.\"crexi/data\"]\nteams = [\"PD\", \"ENG\"]\n[repos.\"crexi/web\"]\n")
	for key, want := range map[string][]string{"crexi/data": {"PD", "ENG"}, "Crexi/Data": {"PD", "ENG"}, "crexi/web": nil, "acme/none": nil} {
		if got := g.Teams(key); !slices.Equal(got, want) {
			t.Errorf("Teams(%s) = %q, want %q", key, got, want)
		}
	}
}

func TestTildeExpansion(t *testing.T) {
	g, home := loadFixture(t, "roots = [\"~/repos\"]\n[repos.\"crexi/data\"]\nteams = [\"APP\", \"ENG\"]\ntracker = \"linear\"\nbudgets.responding = 4\n")
	if repo, ok := g.CheckoutFor("crexi/data"); !ok || repo != filepath.Join(home, "repos/crexi/data") {
		t.Errorf("CheckoutFor = %q %v", repo, ok)
	}
	r, err := g.Resolve("~/repos/crexi/data", nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Budgets.Responding != 4 {
		t.Errorf("a ~ path must name its checkout: responding %d", r.Budgets.Responding)
	}
}

func TestTeamKeysListEveryTeamsKeyOnceInOrder(t *testing.T) {
	g := load(t, `
[repos."crexi/web"]
tracker = "linear"
teams = ["PD", "WEB"]
[repos."crexi/data"]
tracker = "linear"
teams = ["PD", "DE"]
[repos."acme/api"]
budgets.responding = 2
`)
	if got, want := g.TeamKeys(), []string{"DE", "PD", "WEB"}; !slices.Equal(got, want) {
		t.Errorf("TeamKeys = %q, want %q", got, want)
	}
	if got := load(t, "").TeamKeys(); len(got) != 0 {
		t.Errorf("TeamKeys with no teams lists = %q, want none", got)
	}
}

func TestLinearStatus(t *testing.T) {
	g := load(t, `
[linear.acme.status.ENG]
started = "In Progress"
[linear.acme.status.APP]
started = "In Progress"
merged = "Done"
`)
	if s, ok := g.LinearStatus("acme", "APP", "merged"); !ok || s != "Done" {
		t.Errorf("%q %v", s, ok)
	}
	if _, ok := g.LinearStatus("acme", "ENG", "merged"); ok {
		t.Error("ENG merged must write nothing")
	}
	if _, ok := g.LinearStatus("nope", "ENG", "started"); ok {
		t.Error("unknown workspace")
	}
}

func TestRepoChoices(t *testing.T) {
	c := NewRepoChoices(filepath.Join(t.TempDir(), "state", "repos.json"))
	if _, ok, err := c.Get("p1"); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if err := c.Set("p1", "/r/a"); err != nil {
		t.Fatal(err)
	}
	if err := c.Set("p2", "/r/b"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := NewRepoChoices(c.path).Get("p1"); !ok || v != "/r/a" {
		t.Errorf("%q %v", v, ok)
	}
	if all, err := NewRepoChoices(c.path).All(); err != nil || !maps.Equal(all, map[string]string{"p1": "/r/a", "p2": "/r/b"}) {
		t.Errorf("All = %v %v, want both picks", all, err)
	}
}

func TestTrackerKeys(t *testing.T) {
	g := load(t, "local_tracker = true\nlocal_issues_dir = \"~/plans\"\n[github.labels]\nstarted = \"in progress\"\n")
	if g.LocalIssuesDir() != "/home/u/plans" || g.GitHubLabels()["started"] != "in progress" {
		t.Fatalf("dir %q labels %v", g.LocalIssuesDir(), g.GitHubLabels())
	}
	if d := load(t, "").LocalIssuesDir(); d != "/home/u/.local/share/lineup/issues" {
		t.Errorf("default dir %q", d)
	}
	if err := loadErr(t, "[github.labels]\nshipped = \"x\"\n"); err == nil {
		t.Error("an unknown event in github.labels loaded")
	}
}

func TestGitHubBacklogLabel(t *testing.T) {
	g := load(t, "[github.labels]\nstarted = \"in progress\"\nbacklog = \"later\"\n")
	if g.GitHubBacklogLabel() != "later" {
		t.Errorf("backlog %q", g.GitHubBacklogLabel())
	}
	if got := g.GitHubLabels(); got["started"] != "in progress" {
		t.Errorf("lifecycle labels %v", got)
	}
	if _, ok := g.GitHubLabels()["backlog"]; ok {
		t.Error("backlog is a lifecycle label, so an event would remove it")
	}
	if l := load(t, "").GitHubBacklogLabel(); l != "backlog" {
		t.Errorf("default backlog %q", l)
	}
	if l := load(t, "[github.labels]\nbacklog = \"\"\n").GitHubBacklogLabel(); l != "" {
		t.Errorf("empty backlog %q", l)
	}
}

func TestLocalTrackerOn(t *testing.T) {
	for _, c := range []struct {
		forced, linear, github, want bool
	}{
		{false, false, false, true},
		{false, true, false, false},
		{false, false, true, false},
		{false, true, true, false},
		{true, true, true, true},
		{true, false, false, true},
	} {
		text := fmt.Sprintf("local_tracker = %v\n", c.forced)
		if got := load(t, text).LocalTrackerOn(c.linear, c.github); got != c.want {
			t.Errorf("local_tracker=%v linear=%v github=%v: on=%v, want %v", c.forced, c.linear, c.github, got, c.want)
		}
	}
}

func TestCheckoutsAreTheMainCheckoutsBelowTheRoots(t *testing.T) {
	g, home := loadFixture(t, "roots = [\"~/repos\", \"~/solo\"]\n")
	gitRun(t, filepath.Join(home, "repos/gclunies/lineup"), "worktree", "add", "-q", "--orphan", "-b", "wt", filepath.Join(home, "repos/gclunies/lineup.wt"))
	gitCheckout(t, home, "solo", "https://github.com/o/solo")
	gitCheckout(t, home, "repos/acme/app/deep", "")
	gitCheckout(t, home, "repos/.cache/web", "")
	gitCheckout(t, home, "repos/gclunies/lineup/vendor/inner", "")
	var got []string
	for _, c := range g.Checkouts() {
		rel, _ := filepath.Rel(home, c.Path)
		got = append(got, rel+" "+c.Key)
	}
	want := []string{
		"repos/crexi-dev/de-interview-exercise crexi-dev/de-interview-exercise",
		"repos/crexi/data crexi/data",
		"repos/crexi/de-interview-exercise crexi/de-interview-exercise",
		"repos/crexi/web crexi/web",
		"repos/gclunies/brain local/brain",
		"repos/gclunies/hod GClunies/hod",
		"repos/gclunies/lineup GClunies/lineup",
		"solo o/solo",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Checkouts =\n%s\nwant\n%s\n(a root can be a checkout, a linked worktree is none, and the walk skips dot folders, the inside of a checkout, and a third level)",
			strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := load(t, "").Checkouts(); len(got) != 0 {
		t.Fatalf("no roots gave %v", got)
	}
	gitCheckout(t, home, "repos/acme/notes", "")
	if n := len(g.Checkouts()); n != len(want)+1 {
		t.Errorf("a new clone must show up at once: %d checkouts, want %d", n, len(want)+1)
	}
}

func TestLinkedWorktreesAreNoCheckouts(t *testing.T) {
	root := t.TempDir()
	main, clone := filepath.Join(root, "acme/app"), filepath.Join(root, "old/app")
	gitCheckout(t, root, "acme/app", "git@github.com:acme/app.git")
	gitCheckout(t, root, "old/app", "https://github.com/acme/app")
	gitRun(t, main, "worktree", "add", "-q", "--orphan", "-b", "one", filepath.Join(root, "acme/app.one"))
	gitRun(t, main, "worktree", "add", "-q", "--orphan", "-b", "two", filepath.Join(root, "two"))
	gitCheckout(t, root, "two/inner", "git@github.com:acme/inner.git")
	g := load(t, fmt.Sprintf("roots = [%q]\n", root))
	var got []string
	for _, c := range g.Checkouts() {
		got = append(got, c.Path+" "+c.Key)
	}
	if want := []string{main + " acme/app", clone + " acme/app"}; !slices.Equal(got, want) {
		t.Fatalf("Checkouts = %q, want %q (the walk skips each linked worktree and does not go into it)", got, want)
	}
	clash := "2 checkouts have the key acme/app: " + main + " and " + clone
	if got := g.KeyClashes(); !slices.Equal(got, []string{clash}) {
		t.Errorf("KeyClashes = %q, want [%q]", got, clash)
	}
	if _, err := g.FindCheckout("acme/app"); err == nil || err.Error() != clash+": pass a path" {
		t.Errorf("FindCheckout(acme/app): err = %v, want %q", err, clash+": pass a path")
	}
	if path, ok := g.CheckoutFor("acme/app"); ok {
		t.Errorf("CheckoutFor(acme/app) = %q, want none of two checkouts", path)
	}
	if path, err := g.FindCheckout(main); err != nil || path != main {
		t.Errorf("FindCheckout(%s) = %q %v, want the path", main, path, err)
	}
	os.RemoveAll(clone)
	if got := g.KeyClashes(); len(got) != 0 {
		t.Errorf("one checkout left: KeyClashes = %q, want none", got)
	}
	if path, ok := g.CheckoutFor("acme/app"); !ok || path != main {
		t.Errorf("one checkout left: CheckoutFor(acme/app) = %q %v, want %s", path, ok, main)
	}
}

func TestTheKeyOfACheckoutIsItsGitHubOrigin(t *testing.T) {
	home := t.TempDir()
	gitCheckout(t, home, "sandbox", "")
	dir := filepath.Join(home, "sandbox")
	if got := checkoutKey(dir); got != "local/sandbox" {
		t.Errorf("no origin: %q, want local/sandbox", got)
	}
	gitRun(t, dir, "remote", "add", "origin", "git@github.com:o/r.git")
	for url, want := range map[string]string{
		"https://github.com/o/r.git": "o/r", "https://github.com/o/r": "o/r", "git@github.com:O/R.git": "O/R",
		"ssh://git@github.com/o/r.git": "o/r", "https://gitlab.com/o/r": "local/sandbox",
	} {
		gitRun(t, dir, "remote", "set-url", "origin", url)
		if got := checkoutKey(dir); got != want {
			t.Errorf("checkoutKey with origin %s = %q, want %q", url, got, want)
		}
	}
}

func TestCheckoutForIsTheOneCheckoutOfTheKey(t *testing.T) {
	g, home := loadFixture(t, "roots = [\"~/repos\"]\n")
	gitCheckout(t, home, "repos/acme/one", "git@github.com:acme/app.git")
	gitCheckout(t, home, "repos/acme/two", "git@github.com:acme/app.git")
	for key, want := range map[string]string{
		"crexi/data": "repos/crexi/data", "CREXI/Data": "repos/crexi/data", "gclunies/hod": "repos/gclunies/hod",
		"local/brain": "repos/gclunies/brain", "acme/app": "", "crexi/nope": "",
	} {
		repo, ok := g.CheckoutFor(key)
		if rel, _ := filepath.Rel(home, repo); ok != (want != "") || ok && rel != want {
			t.Errorf("CheckoutFor(%s) = %q %v, want %q", key, repo, ok, want)
		}
	}
}

func TestFindCheckoutTakesAPathAKeyOrAFolderName(t *testing.T) {
	g, home := loadFixture(t, "roots = [\"~/repos\"]\n")
	gitCheckout(t, home, "repos/acme/one", "git@github.com:acme/app.git")
	gitCheckout(t, home, "repos/acme/two", "git@github.com:acme/app.git")
	t.Chdir(filepath.Join(home, "repos"))
	for name, want := range map[string]string{
		"web":                                  "repos/crexi/web",
		"crexi/data":                           "repos/crexi/data",
		"GClunies/HOD":                         "repos/gclunies/hod",
		"local/brain":                          "repos/gclunies/brain",
		"~/repos/crexi/web":                    "repos/crexi/web",
		filepath.Join(home, "repos/crexi/web"): "repos/crexi/web",
		"./crexi/web":                          "repos/crexi/web",
		"gclunies/brain":                       "repos/gclunies/brain",
	} {
		repo, err := g.FindCheckout(name)
		if rel, _ := filepath.Rel(home, repo); err != nil || rel != want {
			t.Errorf("FindCheckout(%s) = %q %v, want %s", name, repo, err, want)
		}
	}
	for name, want := range map[string]string{
		"de-interview-exercise": "2 checkouts named de-interview-exercise: pass crexi-dev/de-interview-exercise or crexi/de-interview-exercise",
		"nope":                  "no checkout named nope below roots ~/repos: add its parent folder to roots or pass a path",
		"acme/app": "2 checkouts have the key acme/app: " +
			filepath.Join(home, "repos/acme/one") + " and " + filepath.Join(home, "repos/acme/two") + ": pass a path",
		"crexi/nope":                     filepath.Join(home, "repos/crexi/nope") + " is not a main git checkout",
		"~/repos/crexi":                  filepath.Join(home, "repos/crexi") + " is not a main git checkout",
		"~/repos/crexi/data.review-pr-1": filepath.Join(home, "repos/crexi/data.review-pr-1") + " is not a main git checkout",
	} {
		if _, err := g.FindCheckout(name); err == nil || err.Error() != want {
			t.Errorf("FindCheckout(%s): err = %v, want %q", name, err, want)
		}
	}
	gitCheckout(t, home, "repos/old/data", "git@github.com:crexi/data.git")
	want := "2 checkouts named data: pass " + filepath.Join(home, "repos/crexi/data") + " or " + filepath.Join(home, "repos/old/data")
	if _, err := g.FindCheckout("data"); err == nil || err.Error() != want {
		t.Errorf("two checkouts of crexi/data named data: err = %v, want %q", err, want)
	}
}

func TestReviewQueues(t *testing.T) {
	g := load(t, `
[[review.queues]]
name = "platform"
state = "open"
draft = false
repo = ["umbrella/data"]
author = ["hopper", "noether"]
exclude_regex = 'HLESS-|\[skip review\]'

[[review.queues]]
name = "one at a time"
author = ["octo"]
`)
	no := false
	wantQueues := []ReviewQueue{
		{Name: "platform", PRFilter: PRFilter{State: "open", Draft: &no, Repo: []string{"umbrella/data"}, Author: []string{"hopper", "noether"},
			ExcludeRegex: `HLESS-|\[skip review\]`}},
		{Name: "one at a time", PRFilter: PRFilter{Author: []string{"octo"}}},
	}
	if got := g.ReviewQueues(); !reflect.DeepEqual(got, wantQueues) {
		t.Errorf("ReviewQueues = %+v\nwant %+v", got, wantQueues)
	}
	if got := load(t, ""); len(got.ReviewQueues()) != 0 {
		t.Errorf("no review config gave %+v", got.ReviewQueues())
	}
}

func TestAViewsTableUnderReviewFailsAtLoad(t *testing.T) {
	const msg = "the Board has no review view, so delete the [[review.views]] tables"
	for name, text := range map[string]string{
		"view":            "[[review.views]]\nname = \"My teammates\"\nrepo = [\"umbrella/data\"]\n",
		"view and queue":  "[[review.views]]\nname = \"a\"\nrepo = [\"o/r\"]\n[[review.queues]]\nname = \"q\"\nrepo = [\"o/s\"]\n",
		"view old filter": "[[review.views]]\nname = \"a\"\nrepos = [\"o/r\"]\n",
	} {
		global := write(t, filepath.Join(t.TempDir(), "config.toml"), text)
		if _, err := Load(global); err == nil || err.Error() != global+": "+msg {
			t.Errorf("%s: err = %v, want %q", name, err, msg)
		}
	}
}

// PROD-LIFE-003: build is 5 and review is 3 by default, and projects and qa
// have no threshold.
func TestEachThresholdTakesItsKeyElseItsDefault(t *testing.T) {
	want := lifecycle.Thresholds{lifecycle.ThresholdBuild: 5, lifecycle.ThresholdReview: 3}
	if got := load(t, "").Thresholds(); !reflect.DeepEqual(got, want) {
		t.Errorf("defaults = %v, want %v", got, want)
	}
	g := load(t, "[thresholds]\nprojects = 2\nbuild = 10\nqa = 1\n")
	want = lifecycle.Thresholds{lifecycle.ThresholdProjects: 2, lifecycle.ThresholdBuild: 10, lifecycle.ThresholdReview: 3, lifecycle.ThresholdQA: 1}
	if got := g.Thresholds(); !reflect.DeepEqual(got, want) {
		t.Errorf("thresholds = %v, want %v", got, want)
	}
	for text, msg := range map[string]string{
		"[thresholds]\nreview = 0\n":    `thresholds.review must be a whole number of 1 or more, or "off"`,
		"[thresholds]\nqa = \"Off\"\n":  `thresholds.qa must be a whole number of 1 or more, or "off"`,
		"[thresholds]\nbuild = \"6\"\n": `thresholds.build must be a whole number of 1 or more, or "off"`,
		"[thresholds]\nbuild = 2.5\n":   `thresholds.build must be a whole number of 1 or more, or "off"`,
		"[thresholds]\nlead = 2\n":      "unknown keys: thresholds.lead",
	} {
		if err := loadErr(t, text); err == nil || !strings.HasSuffix(err.Error(), msg) {
			t.Errorf("%q: err = %v, want %q", text, err, msg)
		}
	}
}

// PROD-LIFE-024: "off" turns one threshold off, also one with a default,
// and the other kinds keep their values.
func TestAThresholdOfOffIsNoThreshold(t *testing.T) {
	g := load(t, "[thresholds]\nbuild = \"off\"\nqa = \"off\"\nprojects = 2\n")
	want := lifecycle.Thresholds{lifecycle.ThresholdProjects: 2, lifecycle.ThresholdBuild: 0, lifecycle.ThresholdReview: 3, lifecycle.ThresholdQA: 0}
	if got := g.Thresholds(); !reflect.DeepEqual(got, want) {
		t.Errorf("thresholds = %v, want %v", got, want)
	}
}

func TestBadReviewConfigFailsAtLoad(t *testing.T) {
	queue := "[[review.queues]]\nname = \"q\"\n"
	for name, c := range map[string]struct{ text, want string }{
		"unknown key":       {queue + "repo = [\"o/r\"]\nauthors_x = [\"x\"]\n", "unknown keys"},
		"unknown section":   {"[review.bogus]\nx = 1\n", "unknown keys"},
		"no filter":         {queue, "review.queues[0]: needs at least one"},
		"empty filter":      {queue + "repo = []\n", "review.queues[0]: needs at least one"},
		"no name":           {"[[review.queues]]\nrepo = [\"o/r\"]\n", "review.queues[0]: name is required"},
		"team form":         {queue + "author_team = [\"platform\"]\n", `review.queues[0]: author_team[0] "platform" must be org/slug`},
		"repo form":         {queue + "repo = [\"umbrella\"]\n", `repo[0] "umbrella" must be owner/name`},
		"repo space":        {queue + "repo = [\"umbrella/da ta\"]\n", "repo[0]"},
		"author space":      {queue + "author = [\"a b\"]\n", "author[0]"},
		"label quote":       {queue + "label = [\"a\\\"b\"]\n", "label[0]"},
		"requested space":   {queue + "review_requested = \"a b\"\n", `review_requested "a b" must be @me or a login`},
		"bad state":         {queue + "repo = [\"o/r\"]\nstate = \"draft\"\n", `state "draft" must be one of open, closed, merged, all`},
		"bad include":       {queue + "repo = [\"o/r\"]\ninclude_regex = \"(\"\n", "review.queues[0]: include_regex: error parsing regexp"},
		"bad exclude":       {queue + "repo = [\"o/r\"]\nexclude_regex = \"a[\"\n", "review.queues[0]: exclude_regex: error parsing regexp"},
		"only regexes":      {queue + "include_regex = \"DATA-\"\nexclude_regex = \"WIP\"\n", "review.queues[0]: needs at least one"},
		"only state":        {queue + "state = \"open\"\ndraft = false\n", "review.queues[0]: needs at least one"},
		"queue closed":      {queue + "repo = [\"o/r\"]\nstate = \"closed\"\n", "review.queues[0]: a queue reviews open PRs"},
		"queue all":         {queue + "repo = [\"o/r\"]\nstate = \"all\"\n", "review.queues[0]: a queue reviews open PRs"},
		"queue drafts":      {queue + "repo = [\"o/r\"]\ndraft = true\n", "review.queues[0]: a queue never reviews drafts"},
		"duplicate queue":   {queue + "repo = [\"o/r\"]\n" + queue + "repo = [\"o/s\"]\n", `review.queues[1]: name "q" is used twice`},
		"queue unknown key": {queue + "repo = [\"o/r\"]\nslot = 2\n", "unknown keys"},
		"old repos":         {queue + "repos = [\"o/r\"]\n", "Rename repos to repo"},
		"old authors":       {queue + "authors = [\"x\"]\n", "Rename authors to author"},
		"old author_teams":  {queue + "author_teams = [\"o/t\"]\n", "Rename author_teams to author_team"},
		"old labels":        {queue + "labels = [\"x\"]\n", "Rename labels to label"},
		"old exclude":       {queue + "repo = [\"o/r\"]\nexclude_titles = [\"WIP\"]\n", "Rename exclude_titles to exclude_regex"},
		"old requested":     {queue + "requested_teams = [\"o/t\"]\n", `Rename requested_teams to review_requested = "@me"`},
	} {
		if err := loadErr(t, c.text); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
}

func TestReviewInARepoTableIsAnError(t *testing.T) {
	if err := loadErr(t, "[[repos.\"o/r\".review.queues]]\nname = \"a\"\nrepo = [\"o/r\"]\n"); err == nil || !strings.Contains(err.Error(), "unknown keys") {
		t.Errorf("err = %v", err)
	}
}

func TestTheReviewingStageHasItsOwnSection(t *testing.T) {
	g := load(t, "[defaults.stage.default]\nmodel = \"m\"\n[defaults.stage.reviewing]\neffort = \"max\"\n")
	r, err := g.Resolve(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Stages[lifecycle.Reviewing]; got.Model != "m" || got.Effort != "max" {
		t.Errorf("reviewing = %+v, want the default model and its own effort", got)
	}
	if got := r.Stages[lifecycle.Working]; got.Effort != "high" {
		t.Errorf("[stage.reviewing] reached working: %+v", got)
	}
}

func TestReviewBotGateIsPerRepo(t *testing.T) {
	g, home := loadFixture(t, `
roots = ["~/repos"]

[repos."crexi/*".review_bot]
name = "greptile"
min_review_score = 5
max_review_cycles = 5

[repos."crexi/data".review_bot]
min_review_score = 4
`)
	r, err := g.Resolve(filepath.Join(home, "repos/crexi/web"), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := &lifecycle.ReviewGate{Bot: "greptile", Title: "Greptile", MinScore: 5, TopScore: 5}
	if p := r.Policy(); !reflect.DeepEqual(p.Bar.Bot, want) || p.Budgets.ReviewCycles != 5 {
		t.Errorf("gate %+v cycles %d, want %+v and 5", p.Bar.Bot, p.Budgets.ReviewCycles, want)
	}
	if r, err := g.Resolve(filepath.Join(home, "repos/gclunies/lineup"), nil); err != nil || r.Bar.Bot != nil || r.Budgets.ReviewCycles != 0 {
		t.Errorf("a Repo with no table: gate %+v cycles %d err %v", r.Bar.Bot, r.Budgets.ReviewCycles, err)
	}
	if r, err := g.Resolve(filepath.Join(home, "repos/crexi/data"), nil); err != nil || r.Bar.Bot.MinScore != 4 || r.Bar.Bot.Bot != "greptile" || r.Budgets.ReviewCycles != 5 {
		t.Errorf("the owner/repo table must override one key and keep the rest: %+v %+v %v", r.Bar.Bot, r.Budgets, err)
	}

	r, err = load(t, "[defaults.review_bot]\nname = \"greptile\"\n").Resolve(t.TempDir(), nil)
	if err != nil || r.Bar.Bot.MinScore != 5 || r.Budgets.ReviewCycles != 3 {
		t.Errorf("defaults: gate %+v cycles %d err %v, want the top score and 3 cycles", r.Bar.Bot, r.Budgets.ReviewCycles, err)
	}
}

func TestBadReviewBotFailsAtLoad(t *testing.T) {
	for name, text := range map[string]string{
		"unknown bot":     "[defaults.review_bot]\nname = \"coderabbit\"\n",
		"score below 1":   "[defaults.review_bot]\nname = \"greptile\"\nmin_review_score = 0\n",
		"score above top": "[defaults.review_bot]\nname = \"greptile\"\nmin_review_score = 6\n",
		"negative cycles": "[defaults.review_bot]\nname = \"greptile\"\nmax_review_cycles = -1\n",
		"unknown key":     "[defaults.review_bot]\nname = \"greptile\"\nmin_score = 4\n",
		"in a Repo table": "[repos.\"o/r\".review_bot]\nname = \"greptile\"\nmin_review_score = 9\n",
	} {
		if err := loadErr(t, text); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// One table can leave out a key for a lower layer to set, so the merged
// tables must still name a bot and keep its score in range.
func TestTheMergedReviewBotMustBeWhole(t *testing.T) {
	g, home := loadFixture(t, "[repos.\"GClunies/lineup\".review_bot]\nmin_review_score = 4\n")
	if _, err := g.Resolve(filepath.Join(home, "repos/gclunies/lineup"), nil); err == nil || !strings.Contains(err.Error(), "name is required") {
		t.Errorf("no bot named: err %v", err)
	}
	g, home = loadFixture(t, "[defaults.review_bot]\nname = \"greptile\"\n[repos.\"GClunies/lineup\".review_bot]\nmin_review_score = 7\n")
	if _, err := g.Resolve(filepath.Join(home, "repos/gclunies/lineup"), nil); err == nil {
		t.Error("a score above the bot's top score passed")
	}
}

func TestTheLandingBarDefaultsToTheUsersBar(t *testing.T) {
	r, err := load(t, "").Resolve(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := lifecycle.LandingBar{Checks: lifecycle.RequiredChecks, Threads: lifecycle.RepliedThreads, Approvals: lifecycle.RequiredApprovals}
	if r.Bar != want || r.Policy().Bar != want {
		t.Errorf("bar %+v, policy bar %+v, want %+v", r.Bar, r.Policy().Bar, want)
	}
}

func TestALandingBarLayerSetsOneKeyAndKeepsTheRest(t *testing.T) {
	g, home := loadFixture(t, `
[defaults.landing_bar]
checks = "all"

[repos."crexi/*".landing_bar]
threads = "resolved"

[repos."crexi/data".landing_bar]
approvals = "requested"
threads = "ignored"
`)
	for rel, want := range map[string]lifecycle.LandingBar{
		"repos/crexi/web":       {Checks: lifecycle.AllChecks, Threads: lifecycle.ResolvedThreads, Approvals: lifecycle.RequiredApprovals},
		"repos/gclunies/lineup": {Checks: lifecycle.AllChecks, Threads: lifecycle.RepliedThreads, Approvals: lifecycle.RequiredApprovals},
		"repos/crexi/data":      {Checks: lifecycle.AllChecks, Threads: lifecycle.IgnoredThreads, Approvals: lifecycle.RequestedApprovals},
	} {
		if r, err := g.Resolve(filepath.Join(home, rel), nil); err != nil || r.Bar != want {
			t.Errorf("%s: %+v %v, want %+v", rel, r.Bar, err, want)
		}
	}
}

func TestBadLandingBarFailsAtLoad(t *testing.T) {
	for text, want := range map[string]string{
		"[defaults.landing_bar]\nchecks = \"some\"\n":       `defaults: landing_bar.checks: "some" is not one of all, required`,
		"[defaults.landing_bar]\nthreads = \"any\"\n":       `defaults: landing_bar.threads: "any" is not one of ignored, resolved, replied`,
		"[defaults.landing_bar]\napprovals = \"all\"\n":     `defaults: landing_bar.approvals: "all" is not one of requested, required`,
		"[defaults.landing_bar]\nreviews = \"required\"\n":  "unknown keys: defaults.landing_bar.reviews",
		"[repos.\"o/*\".landing_bar]\nthreads = \"open\"\n": `repos."o/*": landing_bar.threads: "open" is not one of`,
		"[repos.\"o/r\".landing_bar]\nchecks = \"x\"\n":     `repos."o/r": landing_bar.checks: "x" is not one of all, required`,
	} {
		if err := loadErr(t, text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", text, err, want)
		}
	}
}

func TestTheRestartsHintTellsTheUserToDeleteTheLine(t *testing.T) {
	err := loadErr(t, "[repos.\"o/r\".budgets]\nci_debug = 3\nrestarts = 2\n")
	if err == nil || !strings.Contains(err.Error(), "delete the restarts line from the [budgets] table") {
		t.Fatalf("err = %v, want a hint that names the restarts line", err)
	}
}

func TestTheTrackerKeyGivesEachRepoOneTracker(t *testing.T) {
	g, home := loadFixture(t, `
roots = ["~/repos"]
[repos."GClunies/*"]
tracker = "github"
[repos."GClunies/hod"]
tracker = "local"
[repos."crexi/data"]
teams = ["ENG"]
tracker = "linear"
`)
	for repo, want := range map[string][2]string{
		"~/repos/gclunies/hod":                    {"GClunies/hod", "local"}, // the Repo's own table wins
		filepath.Join(home, "repos/gclunies/hod"): {"GClunies/hod", "local"},
		"~/repos/gclunies/lineup":                 {"GClunies/lineup", "github"}, // from the owner/* table
		"~/repos/crexi/data":                      {"crexi/data", "linear"},
		"~/repos/crexi/web":                       {"crexi/web", ""}, // no table sets a tracker
		"~/repos/gclunies/brain":                  {"local/brain", ""},
	} {
		if key, tracker := g.RepoTracker(repo); key != want[0] || tracker != want[1] {
			t.Errorf("RepoTracker(%s) = %q, %q, want %q", repo, key, tracker, want)
		}
	}
	want := []TrackedRepo{{"GClunies/*", "github"}, {"GClunies/hod", "local"}, {"crexi/data", "linear"}}
	if got := g.TrackedRepos(); !reflect.DeepEqual(got, want) {
		t.Errorf("TrackedRepos = %+v, want %+v", got, want)
	}
	for kind, want := range map[string][]string{
		"linear": {"repos/crexi/data"},
		"github": {"repos/gclunies/lineup"},
		"local":  {"repos/gclunies/hod"},
	} {
		var paths []string
		for _, rel := range want {
			paths = append(paths, filepath.Join(home, rel))
		}
		if got := g.CheckoutsFor(kind); !slices.Equal(got, paths) {
			t.Errorf("CheckoutsFor(%s) = %q, want %q", kind, got, paths)
		}
	}
	for kind, want := range map[string][]string{"linear": {"crexi/data"}, "github": {"GClunies/lineup"}, "local": {"GClunies/hod"}} {
		if got := g.KeysFor(kind); !slices.Equal(got, want) {
			t.Errorf("KeysFor(%s) = %q, want %q", kind, got, want)
		}
	}
}

func TestTheTrackerKeyTakesOneKnownTracker(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{"[repos.\"GClunies/hod\"]\ntracker = \"jira\"", `repos."GClunies/hod": tracker "jira" is not a Tracker: use linear, github, local`},
		{"[repos.\"GClunies/hod\"]\ntracker = \"Local\"", `tracker "Local" is not a Tracker`},
		{"[repos.\"GClunies/hod\"]\ntracker = \"local\"\nteams = [\"ENG\"]", `repos."GClunies/hod": teams maps Linear teams to the Repo, so its tracker must be linear, not local`},
		{"[repos.\"crexi/*\"]\ntracker = \"github\"\n[repos.\"crexi/data\"]\nteams = [\"ENG\"]", `repos."crexi/data": teams maps Linear teams to the Repo, so its tracker must be linear, not github`},
		{"[repos.\"crexi/data\"]\nteams = [\"ENG\"]", `repos."crexi/data": teams maps Linear teams to the Repo, so the Repo needs tracker = "linear". Run lineup config migrate to add it`},
		{"[repos.\"crexi/*\"]\nteams = [\"ENG\"]", `repos."crexi/*": teams maps Linear teams to one Repo, so it needs an owner/repo key`},
	} {
		if err := loadErr(t, c.body+"\n"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.body, err, c.want)
		}
	}
	load(t, "[repos.\"acme/data\"]\nteams = [\"ENG\"]\ntracker = \"linear\"\n")
	load(t, "[repos.\"acme/*\"]\ntracker = \"linear\"\n[repos.\"acme/data\"]\nteams = [\"ENG\"]\n")
}

func TestATrackersListFailsAndNamesTheMigration(t *testing.T) {
	err := loadErr(t, "[repos.\"GClunies/hod\"]\ntrackers = [\"local\"]\n")
	if want := `repos."GClunies/hod": the trackers list is gone, as a Repo takes Issues from one Tracker. Run lineup config migrate to rewrite it as tracker`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestThePrefixKeyNamesARepo(t *testing.T) {
	g, home := loadFixture(t, `
roots = ["~/repos"]
[repos."GClunies/hod"]
tracker = "local"
prefix = "hod"
[repos."crexi/web"]
prefix = "WEB-2"
`)
	for repo, want := range map[string]string{
		"~/repos/gclunies/hod":                    "hod",
		filepath.Join(home, "repos/gclunies/hod"): "hod",
		"~/repos/crexi/web":                       "web-2",
		"~/repos/crexi/data":                      "",
	} {
		if got := g.RepoPrefix(repo); got != want {
			t.Errorf("RepoPrefix(%s) = %q, want %q", repo, got, want)
		}
	}
	if repo, ok := g.RepoForPrefix("hod"); !ok || repo != filepath.Join(home, "repos/gclunies/hod") {
		t.Errorf("RepoForPrefix(hod) = %q, %v", repo, ok)
	}
	if _, ok := g.RepoForPrefix("data"); ok {
		t.Error("RepoForPrefix(data) found a Repo with no prefix")
	}
	if got, want := g.PrefixedRepos(), []PrefixedRepo{{"GClunies/hod", "hod"}, {"crexi/web", "web-2"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("PrefixedRepos = %+v, want %+v", got, want)
	}
	if got, want := g.Prefixes(), []string{"hod", "web-2"}; !slices.Equal(got, want) {
		t.Errorf("Prefixes = %q, want %q", got, want)
	}
}

func TestThePrefixKeyIgnoresCase(t *testing.T) {
	for _, p := range []string{"SCP", "scp", "Scp"} {
		g, home := loadFixture(t, "roots = [\"~/repos\"]\n[repos.\"GClunies/lineup\"]\nprefix = \""+p+"\"\n")
		lineup := filepath.Join(home, "repos/gclunies/lineup")
		if got := g.RepoPrefix(lineup); got != "scp" {
			t.Errorf("prefix %q: RepoPrefix = %q, want scp", p, got)
		}
		if repo, ok := g.RepoForPrefix("scp"); !ok || repo != lineup {
			t.Errorf("prefix %q: RepoForPrefix(scp) = %q, %v", p, repo, ok)
		}
	}
}

func TestThePrefixKeyRefusesABadPrefix(t *testing.T) {
	hod := "[repos.\"GClunies/hod\"]\n"
	for _, c := range []struct{ body, want string }{
		{hod + `prefix = "hod_1"`, `repos."GClunies/hod": prefix "HOD_1" must hold only letters, digits, and dashes`},
		{hod + `prefix = "hod.x"`, `prefix "HOD.X" must hold only`},
		{hod + `prefix = "-hod"`, `prefix "-HOD" must hold only`},
		{hod + "prefix = \"hod\"\n[repos.\"acme/data\"]\nprefix = \"HOD\"", `repos."acme/data": prefix "HOD" is also the prefix of repos."GClunies/hod"`},
		{hod + "prefix = \"eng\"\n[repos.\"acme/data\"]\nteams = [\"ENG\"]\ntracker = \"linear\"", `repos."GClunies/hod": prefix "ENG" equals a Linear team key`},
		{hod + "prefix = \"data\"\n[repos.\"acme/data\"]\nteams = [\"DATA\"]\ntracker = \"linear\"", `repos."GClunies/hod": prefix "DATA" equals a Linear team key`},
		{hod + "prefix = \"DATA\"\n[repos.\"acme/data\"]\nteams = [\"data\"]\ntracker = \"linear\"", `repos."GClunies/hod": prefix "DATA" equals a Linear team key`},
		{hod + `prefix = "local"`, `prefix "LOCAL" is reserved: lineup starts its own IDs with LOCAL, AH, PR, QA`},
		{hod + `prefix = "Ah"`, `prefix "AH" is reserved`},
		{hod + `prefix = "PR"`, `prefix "PR" is reserved`},
		{"[repos.\"GClunies/*\"]\nprefix = \"gc\"", `repos."GClunies/*": prefix "GC" needs an owner/repo key, the key of one Repo`},
	} {
		if err := loadErr(t, c.body+"\n"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.body, err, c.want)
		}
	}
}

func TestCheckPrefixTeamsRefusesAPrefixThatEqualsATeamKeyInAnyCase(t *testing.T) {
	g := load(t, "[repos.\"GClunies/hod\"]\nprefix = \"hod\"\n")
	if err := g.CheckPrefixTeams([]string{"ENG", "PD"}); err != nil {
		t.Fatalf("other team keys: %v", err)
	}
	err := g.CheckPrefixTeams([]string{"ENG", "HOD"})
	if err == nil || !strings.Contains(err.Error(), `prefix "HOD" equals a Linear team key`) {
		t.Fatalf("err = %v, want a refusal that names hod", err)
	}
}

// Each key of [merged] layers on its own, from [defaults] to the Repo's own
// table (PROD-CONFIG-002).
func TestMergedLayersEachKeyFromTheDefaultsToTheRepo(t *testing.T) {
	g, home := loadFixture(t, `
[defaults.merged]
close_tab = false

[repos."crexi/*".merged]
close_tab = true
keep_worktree_days = 3

[repos."crexi/data".merged]
keep_worktree_days = 1
`)
	gitCheckout(t, home, "repos/crexi/backend", "git@github.com:crexi/backend.git")
	for rel, want := range map[string]Merged{
		"repos/gclunies/lineup": {CloseTab: false, KeepWorktree: 7 * day},
		"repos/crexi/backend":   {CloseTab: true, KeepWorktree: 3 * day},
		"repos/crexi/data":      {CloseTab: true, KeepWorktree: 1 * day},
	} {
		if got, err := g.Merged(filepath.Join(home, rel), nil); err != nil || got != want {
			t.Errorf("%s: %+v %v, want %+v", rel, got, err, want)
		}
	}
}

const day = 24 * time.Hour

func TestMergedClosesNoTabAndKeepsAWeekByDefault(t *testing.T) {
	for text, want := range map[string]Merged{
		"":                                      {CloseTab: false, KeepWorktree: 7 * day},
		"[defaults.merged]\nclose_tab = true\n": {CloseTab: true, KeepWorktree: 7 * day},
		"[defaults.merged]\nkeep_worktree_days = 0\n":  {KeepWorktree: 0},
		"[defaults.merged]\nkeep_worktree_days = 30\n": {KeepWorktree: 30 * day},
	} {
		g := load(t, text)
		// Merged never needs the claude binary.
		g.lookPath = func(string) (string, error) { return "", os.ErrNotExist }
		if got, err := g.Merged(t.TempDir(), nil); err != nil || got != want {
			t.Errorf("%q: %+v %v, want %+v", text, got, err, want)
		}
	}
}

func TestBadMergedConfigFailsAtLoadAndNamesItsTable(t *testing.T) {
	for text, want := range map[string]string{
		"[repos.\"crexi/data\".merged]\nkeep_worktree_days = 31\n": `repos."crexi/data": merged.keep_worktree_days: 31 is more than 30, the days that Claude keeps a conversation`,
		"[repos.\"crexi/*\".merged]\nkeep_worktree_days = -1\n":    `repos."crexi/*": merged.keep_worktree_days: -1 must be 0 or more`,
		"[defaults.merged]\nkeep_worktree_days = 31\n":             "defaults: merged.keep_worktree_days: 31 is more than 30",
		"[defaults.merged]\nclose_tabs = true\n":                   "unknown keys: defaults.merged.close_tabs",
	} {
		if err := loadErr(t, text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", text, err, want)
		}
	}
}

// A Task override of close_tab or keep_worktree_days beats every table. A bad
// one fails lineup add, and Merged then gives the value of the file with the
// error (PROD-CONFIG-004).
func TestAMergedOverrideBeatsTheTables(t *testing.T) {
	g, home := loadFixture(t, "[repos.\"crexi/data\".merged]\nclose_tab = false\nkeep_worktree_days = 1\n")
	data := filepath.Join(home, "repos/crexi/data")
	good := map[string]string{"close_tab": "true", "keep_worktree_days": "2", "model": "m"}
	if got, err := g.Merged(data, good); err != nil || got != (Merged{CloseTab: true, KeepWorktree: 2 * day}) {
		t.Errorf("good overrides: %+v %v, want the tab closed and 2 days", got, err)
	}
	if _, err := g.Resolve(data, good); err != nil {
		t.Errorf("Resolve refused good overrides: %v", err)
	}
	for _, bad := range []map[string]string{
		{"close_tab": "maybe"},
		{"keep_worktree_days": "31"},
		{"keep_worktree_days": "-1"},
		{"keep_worktree_days": "two"},
		{"close_tab": "true", "keep_worktree_days": "31"},
	} {
		got, err := g.Merged(data, bad)
		if err == nil || got != (Merged{KeepWorktree: 1 * day}) {
			t.Errorf("%v: %+v %v, want an error and the value of the file", bad, got, err)
		}
		if _, err := g.Resolve(data, bad); err == nil {
			t.Errorf("%v: Resolve accepted it", bad)
		}
	}
	if _, err := g.Merged(data, map[string]string{"keep_worktree_days": "31"}); err == nil || !strings.Contains(err.Error(), "keep_worktree_days: 31 is more than 30") {
		t.Errorf("err = %v, want it to name the key and the 30-day limit", err)
	}
}

func TestTheLayoutPutsTheAgentOnTheLeftHalfByDefault(t *testing.T) {
	want := Layout{AgentSide: AgentLeft, AgentSize: 50}
	g, err := Load(filepath.Join(t.TempDir(), "none.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Layout(); got != want {
		t.Errorf("no file: %+v, want %+v", got, want)
	}
	for name, text := range map[string]string{"no table": "start_skills = [\"a\"]\n", "an empty table": "[layout]\n"} {
		if got := load(t, text).Layout(); got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
}

func TestTheLayoutSetsTheSideAndTheSizeOfTheAgentPane(t *testing.T) {
	for text, want := range map[string]Layout{
		"[layout]\nagent_side = \"left\"\nagent_size = 10\n":   {AgentSide: AgentLeft, AgentSize: 10},
		"[layout]\nagent_side = \"right\"\nagent_size = 90\n":  {AgentSide: AgentRight, AgentSize: 90},
		"[layout]\nagent_side = \"top\"\n":                     {AgentSide: AgentTop, AgentSize: 50},
		"[layout]\nagent_side = \"bottom\"\nagent_size = 45\n": {AgentSide: AgentBottom, AgentSize: 45},
		"[layout]\nagent_size = 60\n":                          {AgentSide: AgentLeft, AgentSize: 60},
	} {
		if got := load(t, text).Layout(); got != want {
			t.Errorf("%q: %+v, want %+v", text, got, want)
		}
	}
}

func TestBadLayoutFailsAtLoad(t *testing.T) {
	for text, want := range map[string]string{
		"[layout]\nagent_side = \"middle\"\n": `layout.agent_side: "middle" is not one of left, right, top, bottom`,
		"[layout]\nagent_size = 9\n":          "layout.agent_size: 9 is not between 10 and 90",
		"[layout]\nagent_size = 91\n":         "layout.agent_size: 91 is not between 10 and 90",
		"[layout]\nagent_pane = \"left\"\n":   "unknown keys: layout.agent_pane",
	} {
		if err := loadErr(t, text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err %v, want %q", text, err, want)
		}
	}
}
