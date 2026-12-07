package configpanel

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/testenv"
)

// The package imports config, which runs git.
func TestMain(m *testing.M) { testenv.Main(m) }

const fixture = `roots = ["~/repos"]

[defaults]
poll_interval = "7s"
[defaults.budgets]
ci_debug = 1

[repos."acme/*"]
poll_interval = "20s"
tracker = "linear"

# The bot gates only acme/api.
[repos."acme/api"]
poll_interval = "2s"
[repos."acme/api".review_bot]
name = "greptile"
`

type panel struct {
	m        Model
	path     string
	restarts [][]string
}

func newPanel(t *testing.T, text string) *panel {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := config.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p := &panel{path: path}
	p.m = New(Options{File: f, Repos: []string{"acme/api", "acme/web"}, Restart: func(args []string) (string, error) {
		p.restarts = append(p.restarts, args)
		return "Restarted the Scheduler.\n", nil
	}})
	// The width fits the loader's errors, which name the file.
	p.m.width, p.m.height = 300, 60
	return p
}

// key is the key press that a terminal sends for the key name.
func key(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+q":
		return tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Text: k}
}

// send sends the key and gives its command, which it does not run.
func (p *panel) send(k string) tea.Cmd {
	next, cmd := p.m.Update(key(k))
	p.m = next.(Model)
	return cmd
}

// quits sends the key and reports whether its command quits the panel.
func (p *panel) quits(k string) bool {
	cmd := p.send(k)
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// press sends keys, and runs each command as the tea runtime does.
func (p *panel) press(keys ...string) {
	for _, k := range keys {
		cmd := p.send(k)
		if cmd == nil {
			continue
		}
		if out, ok := cmd().(restartMsg); ok {
			next, _ := p.m.Update(out)
			p.m = next.(Model)
		}
	}
}

// to opens the groups above the setting with → and selects it with j and k.
func (p *panel) to(t *testing.T, path string) {
	t.Helper()
	for range 20 {
		i := slices.IndexFunc(p.m.rows, func(r row) bool { return r.set != nil && r.set.Path == path })
		if i < 0 {
			i = slices.IndexFunc(p.m.rows, func(r row) bool { return r.set == nil && !p.m.isOpen(r.node) && r.holds(path) })
		}
		if i < 0 {
			t.Fatalf("no row holds %s on the tab:\n%s", path, p.view())
		}
		p.move(t, i)
		if p.m.rows[i].set != nil {
			return
		}
		p.press("right")
	}
	t.Fatalf("→ does not reach %s", path)
}

// move selects the row with j and k.
func (p *panel) move(t *testing.T, i int) {
	t.Helper()
	for range len(p.m.rows) + 1 {
		switch {
		case p.m.sel < i:
			p.press("j")
		case p.m.sel > i:
			p.press("k")
		default:
			return
		}
	}
	t.Fatalf("j and k do not reach row %d in mode %d", i, p.m.mode)
}

// toGroup selects the row of the group with the title.
func (p *panel) toGroup(t *testing.T, title string) {
	t.Helper()
	i := slices.IndexFunc(p.m.rows, func(r row) bool { return r.set == nil && r.title == title })
	if i < 0 {
		t.Fatalf("no group %s in sight:\n%s", title, p.view())
	}
	p.move(t, i)
}

func (p *panel) view() string { return ansi.Strip(p.m.View().Content) }

func (p *panel) file(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(p.path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// rowLine selects the setting and gives its line of the view, with one space
// between its words.
func (p *panel) rowLine(t *testing.T, path string) string {
	t.Helper()
	p.to(t, path)
	return p.selLine(t)
}

// selLine is the line of the selected row, with one space between its words.
func (p *panel) selLine(t *testing.T) string {
	t.Helper()
	for _, l := range strings.Split(p.view(), "\n") {
		if strings.HasPrefix(l, "▶") {
			return strings.Join(strings.Fields(strings.TrimPrefix(l, "▶")), " ")
		}
	}
	t.Fatalf("no selected row in\n%s", p.view())
	return ""
}

// has reports whether a line of the view, with one space between its words,
// is the text.
func (p *panel) has(text string) bool {
	for _, l := range strings.Split(p.view(), "\n") {
		if strings.Join(strings.Fields(strings.TrimPrefix(l, "▶")), " ") == text {
			return true
		}
	}
	return false
}

// levelChoices are the lines of the level list below its prompt.
func (p *panel) levelChoices(t *testing.T, prompt string) []string {
	t.Helper()
	lines := strings.Split(p.view(), "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == prompt })
	if i < 0 {
		t.Fatalf("no prompt %q in\n%s", prompt, p.view())
	}
	var out []string
	for _, l := range lines[i+1:] {
		l = strings.Join(strings.Fields(strings.TrimPrefix(l, "▶")), " ")
		if l == "" || strings.HasPrefix(l, "─") {
			break
		}
		out = append(out, l)
	}
	return out
}

func TestTheGlobalTabShowsTheTopKeysAndTheDefaults(t *testing.T) {
	p := newPanel(t, fixture)
	v := p.view()
	for _, want := range []string{"[ Global ]", "Repo: acme/api ▾", "A value in your file beats the built-in value.", "SETTING", "VALUE", "SET IN", "→ or enter open · ← close · / filter · g/G first/last · tab switch tab · ctrl+q quit · ? all keys"} {
		if !strings.Contains(v, want) {
			t.Errorf("the view has no %q:\n%s", want, v)
		}
	}
	for path, want := range map[string]string{
		"roots":            "Roots ~/repos your file",
		"budgets.ci_debug": "CI loop 1 all Repos",
		"poll_interval":    "Poll interval 7s all Repos",
	} {
		if got := p.rowLine(t, path); got != want {
			t.Errorf("row %q, want %q", got, want)
		}
	}
	p.to(t, "budgets.ci_debug")
	v = p.view()
	for _, want := range []string{"Defaults for every Repo › Loop budgets › CI loop", "How many CI loop rounds a Task gets",
		"File key: [defaults.budgets] ci_debug · int", "Applies after: lineup restart scheduler", "enter edit · l set at level · x remove"} {
		if !strings.Contains(v, want) {
			t.Errorf("the detail has no %q:\n%s", want, v)
		}
	}
}

func TestTheRepoTabShowsTheLevelOfEachKey(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab")
	if v := p.view(); !strings.Contains(v, "[ Repo: acme/api ▾ ]") || strings.Contains(v, "not set up") ||
		!strings.Contains(v, "Later wins: built-in → all Repos → all acme Repos → this Repo (acme/api)") {
		t.Fatalf("the Repo tab:\n%s", v)
	}
	for path, want := range map[string]string{
		"poll_interval":      "Poll interval 2s this Repo",
		"budgets.ci_debug":   "CI loop 1 all Repos",
		"budgets.responding": "Reply loop 3 built-in",
		"tracker":            "Tracker linear all acme Repos",
	} {
		if got := p.rowLine(t, path); got != want {
			t.Errorf("row %q, want %q", got, want)
		}
	}
	p.press("r", "web", "enter")
	if v := p.view(); !strings.Contains(v, "[ Repo: acme/web ▾ ]") || !strings.Contains(v, "acme/web is not set up") {
		t.Fatalf("after the pick of acme/web:\n%s", v)
	}
	if got := p.rowLine(t, "poll_interval"); got != "Poll interval 20s all acme Repos" {
		t.Errorf("acme/web row %q", got)
	}
}

func TestASaveWritesTheFileAndRunsTheRestartOnEnter(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab")
	p.to(t, "poll_interval")
	p.press("enter", "ctrl+u", "4s", "enter")
	if want := strings.Replace(fixture, `poll_interval = "2s"`, `poll_interval = "4s"`, 1); p.file(t) != want {
		t.Fatalf("the file is\n%s", p.file(t))
	}
	if v := p.view(); !strings.Contains(v, "Saved. Applies after: lineup restart scheduler.") || !strings.Contains(v, "enter runs it · esc skips") {
		t.Fatalf("no restart offer:\n%s", v)
	}
	if got := p.rowLine(t, "poll_interval"); got != "Poll interval 4s this Repo" {
		t.Errorf("after the save, row %q", got)
	}
	p.press("enter")
	if !slices.EqualFunc(p.restarts, [][]string{{"restart", "scheduler"}}, slices.Equal) {
		t.Fatalf("restarts %q", p.restarts)
	}
	if v := p.view(); !strings.Contains(v, "Ran lineup restart scheduler. Restarted the Scheduler.") {
		t.Fatalf("after the restart:\n%s", v)
	}
}

// The text input of a threshold takes off as well as a number, and the file
// gets the string "off" (PROD-LIFE-024).
func TestAThresholdTakesOff(t *testing.T) {
	p := newPanel(t, fixture)
	p.to(t, "thresholds.build")
	p.press("enter", "ctrl+u", "off", "enter")
	if !strings.Contains(p.file(t), "[thresholds]\nbuild = \"off\"\n") {
		t.Fatalf("the file is\n%s", p.file(t))
	}
	if got := p.rowLine(t, "thresholds.build"); got != "Build Tasks off your file" {
		t.Errorf("after the save, row %q", got)
	}
}

func TestEscSkipsTheRestartAndTheChangeWaits(t *testing.T) {
	p := newPanel(t, fixture)
	p.to(t, "roots")
	p.press("enter", "ctrl+u", "~/repos, ~/work", "enter", "esc")
	if !strings.Contains(p.file(t), `roots = ["~/repos", "~/work"]`) {
		t.Fatalf("the file is\n%s", p.file(t))
	}
	if len(p.restarts) != 0 {
		t.Fatalf("esc ran %q", p.restarts)
	}
	if v := p.view(); !strings.Contains(v, "The change waits for lineup restart.") {
		t.Fatalf("no line about the restart:\n%s", v)
	}
}

func TestABadValueShowsTheLoaderErrorAndKeepsTheFile(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab")
	p.to(t, "poll_interval")
	p.press("enter", "ctrl+u", "0s", "enter")
	if p.file(t) != fixture {
		t.Fatalf("a refused edit wrote\n%s", p.file(t))
	}
	if v := p.view(); !strings.Contains(v, `poll_interval "0s" must be a positive duration such as 30s`) || strings.Contains(v, "Saved") {
		t.Fatalf("no loader error:\n%s", v)
	}
	p.press("esc", "ctrl+q")
	if len(p.restarts) != 0 {
		t.Fatalf("restarts %q", p.restarts)
	}
}

func TestLSetsTheKeyAtTheLevelThatTheUserPicks(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab")
	p.to(t, "budgets.ci_debug")
	p.press("l")
	if got, want := p.levelChoices(t, "Set CI loop at which level?"), []string{"all Repos replaces its value", "all acme Repos", "this Repo"}; !slices.Equal(got, want) {
		t.Errorf("the level list offers %q, want %q", got, want)
	}
	p.press("k", "enter", "backspace", "2", "enter")
	if want := "tracker = \"linear\"\n[repos.\"acme/*\".budgets]\nci_debug = 2\n"; !strings.Contains(p.file(t), want) {
		t.Fatalf("the file is\n%s", p.file(t))
	}
	if got := p.rowLine(t, "budgets.ci_debug"); got != "CI loop 2 all acme Repos" {
		t.Errorf("row %q", got)
	}
}

func TestPrefixOffersOnlyTheRepoTable(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab")
	p.to(t, "prefix")
	p.press("l")
	if got := p.levelChoices(t, "Set ID prefix at which level?"); !slices.Equal(got, []string{"this Repo"}) {
		t.Fatalf("the level list offers %q, and prefix takes only the Repo table", got)
	}
}

func TestXRemovesTheKeyFromALevelThatSetsIt(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab")
	p.to(t, "poll_interval")
	p.press("x")
	if got := p.levelChoices(t, "Remove Poll interval from which level?"); !slices.Equal(got, []string{"all Repos", "all acme Repos", "this Repo"}) {
		t.Fatalf("the level list offers %q, want the levels that set it", got)
	}
	p.press("enter")
	if want := strings.Replace(fixture, "poll_interval = \"2s\"\n", "", 1); p.file(t) != want {
		t.Fatalf("the file is\n%s", p.file(t))
	}
	if got := p.rowLine(t, "poll_interval"); got != "Poll interval 20s all acme Repos" {
		t.Errorf("row %q", got)
	}
	p.press("esc")
	p.to(t, "budgets.responding")
	p.press("x")
	if v := p.view(); !strings.Contains(v, "Reply loop is not set at any level here.") {
		t.Fatalf("x on a default:\n%s", v)
	}
}

func TestAnEnumTakesAPickList(t *testing.T) {
	p := newPanel(t, fixture)
	p.to(t, "landing_bar.checks")
	p.press("enter")
	if v := p.view(); !strings.Contains(v, "Set Checks in all Repos: [all]  required") {
		t.Fatalf("no pick list:\n%s", v)
	}
	p.press("right", "enter")
	if !strings.Contains(p.file(t), "[defaults.landing_bar]\nchecks = \"required\"\n") {
		t.Fatalf("the file is\n%s", p.file(t))
	}
}

func TestASetOnARepoWithNoTableWritesItsTable(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab", "r", "acme/web", "enter")
	p.to(t, "poll_interval")
	p.press("enter")
	if v := p.view(); !strings.Contains(v, "Set Poll interval in this Repo  not set up: the save writes its table") {
		t.Fatalf("no offer to write the table:\n%s", v)
	}
	p.press("ctrl+u", "3s", "enter")
	if !strings.Contains(p.file(t), "[repos.\"acme/web\"]\npoll_interval = \"3s\"\n") {
		t.Fatalf("the file is\n%s", p.file(t))
	}
	if v := p.view(); strings.Contains(v, "acme/web is not set up") {
		t.Fatalf("acme/web is still not set up:\n%s", v)
	}
}

func TestAFileThatDoesNotLoadOpensReadOnly(t *testing.T) {
	text := fixture + "[review_bot]\nname = \"greptile\"\n"
	p := newPanel(t, text)
	v := p.view()
	if !strings.Contains(v, "config: "+p.path+":") || !strings.Contains(v, "Read-only") {
		t.Fatalf("no loader error:\n%s", v)
	}
	if got := p.rowLine(t, "poll_interval"); got != "Poll interval 7s all Repos" {
		t.Errorf("a file that does not load shows row %q", got)
	}
	p.to(t, "poll_interval")
	p.press("enter", "3", "enter", "x", "l")
	if p.file(t) != text {
		t.Fatalf("the panel wrote a file that does not load:\n%s", p.file(t))
	}
	if v := p.view(); !strings.Contains(v, "The file does not load, so the panel only shows it.") {
		t.Fatalf("no read-only note:\n%s", v)
	}
}

// A paste in the filter filters, as typed text does.
func TestAPasteInTheFilterFilters(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("/")
	next, _ := p.m.Update(tea.PasteMsg{Content: "budgets"})
	p.m = next.(Model)
	if !p.has("▾ Loop budgets") || p.has("Polling") {
		t.Errorf("the pasted filter:\n%s", p.view())
	}
}

func TestTheFilterShowsTheMatchesWithTheirGroupsOpen(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("/", "budgets")
	for _, want := range []string{"▾ Defaults for every Repo", "▾ Loop budgets", "CI loop 1 all Repos", "Reply loop 3 built-in"} {
		if !p.has(want) {
			t.Errorf("the filter does not show %q:\n%s", want, p.view())
		}
	}
	if v := p.view(); strings.Contains(v, "Polling") || strings.Contains(v, "Folders and skills") {
		t.Errorf("the filter shows a group with no match:\n%s", v)
	}
	// The filter matches the labels and the groups too.
	p.press("esc", "/", "pass score")
	if !p.has("Min pass score the bot's top score built-in") || p.has("Bot none: no gate built-in") {
		t.Errorf("the filter on a label:\n%s", p.view())
	}
	p.press("enter", "j", "j", "j")
	if got := p.selLine(t); got != "Min pass score the bot's top score built-in" {
		t.Fatalf("selected %q", got)
	}
	// esc clears the filter and keeps the selected setting in sight.
	p.press("esc")
	if got := p.selLine(t); got != "Min pass score the bot's top score built-in" || !p.has("▸ Polling 7s all Repos") {
		t.Errorf("after esc, selected %q in\n%s", got, p.view())
	}
}

func TestTheReviewQueuesShowAndDoNotEdit(t *testing.T) {
	p := newPanel(t, fixture+"\n[[review.queues]]\nname = \"team\"\nrepo = [\"acme/api\"]\n")
	if got := p.rowLine(t, "review.queues[0]"); got != `team repo = ["acme/api"] your file` {
		t.Errorf("row %q", got)
	}
	p.to(t, "review.queues[0]")
	p.press("enter")
	if v := p.view(); !strings.Contains(v, "Edit the review queues in the file") {
		t.Fatalf("enter on a queue:\n%s", v)
	}
}

func TestGroupsStartClosedWithASummaryOfTheirSettings(t *testing.T) {
	p := newPanel(t, fixture)
	for _, want := range []string{
		"▸ Folders and skills ~/repos · none mixed",
		"▸ Local Tracker false · ~/.local/share/lineup/issues built-in",
		"▸ GitHub labels 0 of 6 set built-in",
		"▸ Board and Hub layout 0 of 5 set built-in",
		"▸ Thresholds 0 of 4 set built-in",
		"▸ Defaults for every Repo 2 of 37 set mixed",
	} {
		if !p.has(want) {
			t.Errorf("the Global tab has no line %q:\n%s", want, p.view())
		}
	}
	p.press("tab")
	for _, want := range []string{
		"▸ Repo linear · none · none mixed",
		"▸ Polling 2s this Repo",
		"▸ Loop budgets 1 · 3 mixed",
		"▸ Review bot greptile · 5 · 3 mixed",
		"▸ Merge requirements required · replied · required built-in",
		"▸ Workers 0 of 24 set built-in",
	} {
		if !p.has(want) {
			t.Errorf("the Repo tab has no line %q:\n%s", want, p.view())
		}
	}
	for _, r := range p.m.rows {
		if r.set != nil {
			t.Errorf("the setting %s is in sight before its group opens", r.set.Path)
		}
	}
}

func TestArrowsAndEnterOpenAndCloseAGroup(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab")
	p.toGroup(t, "Polling")
	p.press("right")
	if !p.has("▾ Polling") || !p.has("Poll interval 2s this Repo") {
		t.Fatalf("→ does not open Polling:\n%s", p.view())
	}
	p.press("right")
	if got := p.selLine(t); got != "Poll interval 2s this Repo" {
		t.Errorf("→ on an open group selects %q, want its first setting", got)
	}
	p.press("left")
	if got := p.selLine(t); got != "▾ Polling" {
		t.Errorf("← on a setting selects %q, want its group", got)
	}
	p.press("left")
	if !p.has("▸ Polling 2s this Repo") || p.has("Poll interval 2s this Repo") {
		t.Errorf("← does not close Polling:\n%s", p.view())
	}
	p.press("enter")
	if !p.has("Poll interval 2s this Repo") {
		t.Errorf("enter does not open Polling:\n%s", p.view())
	}
	p.press("enter", "l", "x")
	if p.has("Poll interval 2s this Repo") || p.m.mode != modeList || p.file(t) != fixture {
		t.Errorf("enter, l, and x on a group:\n%s", p.view())
	}
}

// TestTheDetailShowsTheValueAtEachLevel checks the layering of a key for
// each level that can apply: the default, [defaults], owner/*, owner/repo,
// and the stage.default key of a Stage.
func TestTheDetailShowsTheValueAtEachLevel(t *testing.T) {
	p := newPanel(t, fixture+"[defaults.stage.default]\nmodel = \"m1\"\n")
	p.press("tab")
	for _, c := range []struct {
		path  string
		lines []string
	}{
		{"budgets.responding", []string{"Loop budgets › Reply loop", "built-in 3 ◀ applies", "all Repos ·", "all acme Repos ·", "this Repo ·"}},
		{"budgets.ci_debug", []string{"built-in 3", "all Repos 1 ◀ applies", "all acme Repos ·", "this Repo ·"}},
		{"poll_interval", []string{"Polling › Poll interval", "How often the Scheduler polls, as a duration such as 30s.",
			"built-in 30s", "all Repos 7s", "all acme Repos 20s", "this Repo 2s ◀ applies",
			`File key: [repos."acme/api"] poll_interval · duration`, "Applies after: lineup restart scheduler"}},
		{"stage.working.model", []string{"Workers › Stage Working › Model", "built-in claude-opus-5-5",
			"all Repos, Every Stage m1 ◀ applies", "all Repos ·", "all acme Repos ·", "this Repo ·",
			`File key: [repos."acme/api".stage.working] model · string`}},
		{"review_bot.min_review_score", []string{"built-in the bot's top score (5) ◀ applies", "this Repo ·"}},
		{"prefix", []string{"Repo › ID prefix", "The prefix of the IDs of the Repo's Local Issues and ad hoc Tasks, as in HOD-3. It works with every Tracker. lineup refuses a prefix that equals a Linear team key, so these IDs never clash with the IDs of Linear Issues."}},
		{"landing_bar.checks", []string{`File key: [repos."acme/api".landing_bar] checks · enum · all, required`}},
	} {
		p.to(t, c.path)
		for _, want := range c.lines {
			if !p.has(want) {
				t.Errorf("%s: the detail has no line %q:\n%s", c.path, want, p.view())
			}
		}
	}
	p.press("tab")
	p.to(t, "roots")
	for _, want := range []string{"Folders and skills › Roots", "built-in none", "your file ~/repos ◀ applies", "File key: roots · list"} {
		if !p.has(want) {
			t.Errorf("roots: the detail has no line %q:\n%s", want, p.view())
		}
	}
}

// TestThePanelFitsTheTerminal draws each mode at 80 by 24 and at 120 by 30:
// each line fits the width, the view fills the height, and the selected row
// and the footer stay in sight.
func TestThePanelFitsTheTerminal(t *testing.T) {
	text := fixture + "[defaults.stage.default]\nmodel = \"m1\"\n[repos.\"acme/a-very-long-repo-name\"]\npoll_interval = \"3s\"\n"
	for _, size := range [][2]int{{80, 24}, {120, 30}} {
		p := newPanel(t, text)
		next, _ := p.m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		p.m = next.(Model)
		check := func(step string) {
			t.Helper()
			lines := strings.Split(p.m.View().Content, "\n")
			if len(lines) != size[1] {
				t.Errorf("%dx%d %s: the view has %d lines", size[0], size[1], step, len(lines))
			}
			for _, l := range lines {
				if w := ansi.StringWidth(l); w > size[0] {
					t.Errorf("%dx%d %s: a line is %d wide: %q", size[0], size[1], step, w, ansi.Strip(l))
				}
			}
			if v := p.view(); !strings.Contains(v, "▶") || !strings.Contains(lines[len(lines)-1], "? all keys") && !strings.Contains(v, "esc") {
				t.Errorf("%dx%d %s: no selected row or no footer:\n%s", size[0], size[1], step, v)
			}
		}
		check("Global")
		p.press("tab")
		check("Repo")
		p.to(t, "stage.working.model")
		check("a stage key")
		p.to(t, "prefix")
		if !strings.Contains(p.view(), "HOD-3.") {
			t.Errorf("%dx%d: the doc of prefix breaks HOD-3:\n%s", size[0], size[1], p.view())
		}
		p.press("l")
		check("the level list")
		p.press("esc", "enter")
		check("the editor")
		p.press("esc", "/", "w")
		check("the filter")
		p.press("esc", "r")
		check("the Repo picker")
	}
}

func TestAShortTerminalShowsEveryClosedGroup(t *testing.T) {
	p := newPanel(t, fixture)
	next, _ := p.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	p.m = next.(Model)
	p.press("tab")
	tree := strings.SplitN(p.view(), "SET IN", 2)[1]
	tree = strings.SplitN(tree, "─", 2)[0]
	for _, g := range []string{"Repo", "Polling", "Loop budgets", "Review bot", "Merge requirements", "After a merge", "QA after a merge", "Workers"} {
		if !strings.Contains(tree, "▸ "+g) {
			t.Errorf("80x24: the tree does not show the group %s:\n%s", g, p.view())
		}
	}
}

func TestTabAndTheRepoPickerKeepTheSelectedKey(t *testing.T) {
	p := newPanel(t, fixture)
	p.to(t, "poll_interval")
	p.press("tab")
	if got := p.selLine(t); got != "Poll interval 2s this Repo" {
		t.Errorf("after tab, selected %q, want the poll interval of acme/api", got)
	}
	p.press("r", "web", "enter")
	if got := p.selLine(t); got != "Poll interval 20s all acme Repos" {
		t.Errorf("after the pick of acme/web, selected %q", got)
	}
	p.to(t, "tracker")
	p.press("tab")
	if got := p.selLine(t); got != "▸ Folders and skills ~/repos · none mixed" {
		t.Errorf("a key that the Global tab lacks selects %q, want the first row", got)
	}
}

// TestAGroupNamesThePlaceThatSetsAllOfItsSettings checks the SET IN column
// of a closed group: the one place that sets all of its settings, else mixed,
// and a Stage key that takes the value of Every Stage.
func TestAGroupNamesThePlaceThatSetsAllOfItsSettings(t *testing.T) {
	p := newPanel(t, fixture+"[repos.\"acme/*\".budgets]\nci_debug = 2\nresponding = 4\n[defaults.stage.default]\nmodel = \"m1\"\n")
	p.press("tab")
	for _, want := range []string{"▸ Loop budgets 2 · 4 all acme Repos", "▸ Polling 2s this Repo", "▸ Workers 5 of 24 set mixed"} {
		if !p.has(want) {
			t.Errorf("the Repo tab has no line %q:\n%s", want, p.view())
		}
	}
	if got := p.rowLine(t, "stage.working.model"); got != "Model m1 all Repos, Every Stage" {
		t.Errorf("row %q, want the value of Every Stage in all Repos", got)
	}
	if got := p.rowLine(t, "stage.working.effort"); got != "Effort high built-in" {
		t.Errorf("row %q", got)
	}
}

// TestASelectedGroupShowsItsDoc checks the detail of a group: the doc of a
// top group, then the rows that it holds.
func TestASelectedGroupShowsItsDoc(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab")
	p.toGroup(t, "Merge requirements")
	for _, want := range []string{"Merge requirements",
		"What a PR must meet before its Task is Ready to land (the Landing bar). The review bot's score is one more requirement.",
		"Holds Checks · Review threads · Approvals"} {
		if !p.has(want) {
			t.Errorf("the detail has no line %q:\n%s", want, p.view())
		}
	}
	p.toGroup(t, "Workers")
	p.press("right", "j")
	if got := p.selLine(t); got != "▸ Every Stage 0 of 4 set built-in" {
		t.Fatalf("selected %q", got)
	}
	if v := p.view(); !p.has("Holds Model · Effort · Skill · First command") || strings.Contains(v, "Every Stage gives each value") {
		t.Errorf("a subgroup shows a doc:\n%s", v)
	}
	p.press("tab")
	p.toGroup(t, "Defaults for every Repo")
	if !p.has("The values that every Repo takes when its owner table and its own table do not set the key. The Repo tab shows each level for one Repo.") {
		t.Errorf("the Global tab shows no doc of its defaults:\n%s", p.view())
	}
}

// TestARowThatDoesNotApplyShowsWhy checks the dim rows that say why a setting
// does not apply: Linear teams of a Repo whose Tracker is not linear, and the
// model and effort of a Stage that runs in the Worker of Working. Neither
// row edits, and a group leaves them out of its sum.
func TestARowThatDoesNotApplyShowsWhy(t *testing.T) {
	text := strings.Replace(fixture, "poll_interval = \"2s\"\n", "poll_interval = \"2s\"\ntracker = \"github\"\n", 1)
	p := newPanel(t, text)
	p.press("tab")
	if !p.has("▸ Repo github · none mixed") {
		t.Errorf("the Repo group does not leave Linear teams out:\n%s", p.view())
	}
	if got := p.rowLine(t, "teams"); got != "Linear teams only with the Linear Tracker" {
		t.Errorf("row %q, want the Tracker that Linear teams needs", got)
	}
	p.press("enter")
	if v := p.view(); !strings.Contains(v, "Linear teams: only with the Linear Tracker. The panel does not edit it here.") || p.m.mode != modeList {
		t.Errorf("enter on Linear teams:\n%s", v)
	}
	lin := newPanel(t, fixture)
	lin.press("tab")
	if got := lin.rowLine(t, "teams"); got != "Linear teams none built-in" {
		t.Errorf("with the Linear Tracker, row %q", got)
	}

	note := "Model and effort those of Working (same Worker)"
	for _, stage := range []string{"ci_debug", "responding"} {
		if got := p.rowLine(t, "stage."+stage); got != note {
			t.Errorf("Stage %s: row %q, want %q", stage, got, note)
		}
	}
	p.to(t, "stage.working.model")
	p.to(t, "stage.reviewing.model")
	lines := strings.Split(p.view(), "\n")
	notes := 0
	for i, l := range lines {
		if strings.Join(strings.Fields(strings.TrimPrefix(l, "▶")), " ") != note {
			continue
		}
		notes++
		if prev := strings.TrimSpace(lines[i-1]); prev != "▾ Stage CI debug" && prev != "▾ Stage Responding" {
			t.Errorf("the note follows %q, want the title of its Stage", prev)
		}
	}
	if notes != 2 {
		t.Errorf("%d notes, want one each for CI debug and Responding:\n%s", notes, p.view())
	}
	p.to(t, "stage.ci_debug")
	for _, want := range []string{"Workers › Stage CI debug › Model and effort",
		"CI debug runs in the Worker that Working started, so it keeps the model and the effort of that Worker. Set them under Stage Working or Every Stage.",
		"← group · / filter · g/G first/last · tab switch tab · r pick Repo · ctrl+q quit · ? all keys"} {
		if !p.has(want) {
			t.Errorf("the detail of the note has no line %q:\n%s", want, p.view())
		}
	}
	if v := p.view(); strings.Contains(v, "File key:") {
		t.Errorf("the note names a file key:\n%s", v)
	}
	p.press("enter", "l", "x")
	if p.file(t) != text || p.m.mode != modeList {
		t.Errorf("enter, l, and x on the note:\n%s", p.view())
	}
	p.press("tab")
	if got := p.rowLine(t, "stage.responding"); got != note {
		t.Errorf("the Global tab: row %q, want %q", got, note)
	}
}

// The panel quits on ctrl+q in each mode (PROD-CONFIG-017).
func TestCtrlQQuitsInEachMode(t *testing.T) {
	for _, c := range []struct {
		mode  string
		setup func(p *panel)
	}{
		{"the rows", func(p *panel) {}},
		{"the filter", func(p *panel) { p.press("/", "poll") }},
		{"the Repo picker", func(p *panel) { p.press("tab", "r") }},
		{"the level picker", func(p *panel) { p.to(t, "poll_interval"); p.press("l") }},
		{"the pick list", func(p *panel) { p.to(t, "landing_bar.checks"); p.press("enter") }},
		{"the text input", func(p *panel) { p.to(t, "poll_interval"); p.press("enter") }},
		{"the restart offer", func(p *panel) { p.to(t, "roots"); p.press("enter", "ctrl+u", "~/work", "enter") }},
		{"the restart", func(p *panel) { p.to(t, "roots"); p.press("enter", "ctrl+u", "~/work", "enter"); p.send("enter") }},
		{"the help", func(p *panel) { p.press("?") }},
	} {
		p := newPanel(t, fixture)
		c.setup(p)
		if !p.quits("ctrl+q") {
			t.Errorf("ctrl+q in %s does not quit:\n%s", c.mode, p.view())
		}
	}
}

// q and ctrl+c do not quit, and in the filter q is filter text
// (PROD-CONFIG-017).
func TestQAndCtrlCDoNotQuit(t *testing.T) {
	p := newPanel(t, fixture)
	for _, k := range []string{"q", "ctrl+c"} {
		if p.quits(k) {
			t.Errorf("%s on the rows quits", k)
		}
	}
	p.press("/")
	if p.quits("q") {
		t.Errorf("q in the filter quits")
	}
	if !strings.Contains(p.view(), " / q") {
		t.Errorf("q in the filter is not filter text:\n%s", p.view())
	}
}

// esc goes back from each picker, and q does not (PROD-CONFIG-017).
func TestEscGoesBackInEachPickerAndQDoesNot(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab")
	p.to(t, "poll_interval")
	p.press("l", "q")
	if !strings.Contains(p.view(), "Set Poll interval at which level?") {
		t.Errorf("q leaves the level picker:\n%s", p.view())
	}
	p.press("esc")
	if strings.Contains(p.view(), "Set Poll interval at which level?") {
		t.Errorf("esc does not leave the level picker:\n%s", p.view())
	}

	p.to(t, "landing_bar.checks")
	p.press("enter", "q")
	if !strings.Contains(p.view(), "Set Checks in this Repo: [all]  required") {
		t.Errorf("q leaves the pick list:\n%s", p.view())
	}
	p.press("esc")
	if strings.Contains(p.view(), "Set Checks in this Repo") || p.file(t) != fixture {
		t.Errorf("esc does not leave the pick list, or it saved:\n%s", p.view())
	}

	p.press("r")
	if !strings.Contains(p.view(), " Repo: ") {
		t.Fatalf("r does not open the Repo picker:\n%s", p.view())
	}
	p.press("esc")
	if !strings.Contains(p.view(), "SET IN") {
		t.Errorf("esc does not leave the Repo picker:\n%s", p.view())
	}

	p.to(t, "poll_interval")
	p.press("enter", "ctrl+u", "4s", "enter", "q")
	if !strings.Contains(p.view(), "enter runs it · esc skips") {
		t.Errorf("q leaves the restart offer:\n%s", p.view())
	}
	p.press("esc")
	if v := p.view(); strings.Contains(v, "enter runs it · esc skips") || !strings.Contains(v, "The change waits for lineup restart scheduler.") || len(p.restarts) != 0 {
		t.Errorf("esc does not skip the restart:\n%s", v)
	}
}

// ? shows every key of the panel, and the next key goes back and does
// nothing else (PROD-CONFIG-017).
func TestQuestionMarkShowsAllKeysAndAnyKeyGoesBack(t *testing.T) {
	p := newPanel(t, fixture)
	p.to(t, "poll_interval")
	before := p.view()
	for _, k := range []string{"j", "tab", "enter", "esc", "q", "?"} {
		p.press("?")
		v := p.view()
		for _, want := range []string{"lineup config panel keys", "ctrl+q", "esc", "press any key to go back"} {
			if !strings.Contains(v, want) {
				t.Errorf("the help has no %q:\n%s", want, v)
			}
		}
		p.press(k)
		if after := p.view(); after != before {
			t.Errorf("%s after ? does not give back the panel as it was:\n%s", k, after)
		}
	}
	// The help fits the smallest terminal that the panel fits.
	next, _ := p.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	p.m = next.(Model)
	p.press("?")
	lines := strings.Split(p.m.View().Content, "\n")
	if len(lines) > 24 || strings.TrimSpace(lines[len(lines)-1]) != "press any key to go back" {
		t.Errorf("the help has %d lines at 80x24, and its last line is %q", len(lines), lines[len(lines)-1])
	}
	for _, l := range lines {
		if strings.HasSuffix(l, "…") {
			t.Errorf("the help cuts a line at 80 wide: %q", l)
		}
	}
}

// The footer names the keys of the selected row, then g/G, tab, r where it
// picks a Repo, and ctrl+q. It ends with ? all keys, and it drops hints from
// the end to fit (PROD-CONFIG-017).
func TestTheFooterNamesTheKeysThatApply(t *testing.T) {
	p := newPanel(t, fixture)
	p.press("tab")
	if !p.has("→ or enter open · ← close · / filter · g/G first/last · tab switch tab · r pick Repo · ctrl+q quit · ? all keys") {
		t.Errorf("the footer of a group on the Repo tab:\n%s", p.view())
	}
	p.to(t, "poll_interval")
	if !p.has("enter edit · l set at level · x remove · ← group · / filter · g/G first/last · tab switch tab · r pick Repo · ctrl+q quit · ? all keys") {
		t.Errorf("the footer of a setting on the Repo tab:\n%s", p.view())
	}
	for _, c := range []struct{ keys, footer string }{
		{"l", "j/k or tab move · enter pick · esc cancel"},
		{"enter", "enter save · esc cancel"},
		{"r", "type to filter · ↑/↓ or tab move · enter pick · esc cancel"},
	} {
		p.press(c.keys)
		if !p.has(c.footer) {
			t.Errorf("after %s, no footer %q:\n%s", c.keys, c.footer, p.view())
		}
		p.press("esc")
	}
	p.to(t, "landing_bar.checks")
	p.press("enter")
	if !p.has("←/→ or tab choose · enter save · esc cancel") {
		t.Errorf("the footer of the pick list:\n%s", p.view())
	}

	none := newPanel(t, fixture)
	none.m = New(Options{File: none.m.file})
	none.m.width, none.m.height = 300, 60
	none.press("tab")
	if v := none.view(); strings.Contains(v, "r pick Repo") || !strings.Contains(v, "tab switch tab · ctrl+q quit · ? all keys") {
		t.Errorf("with no Repo, the footer names r:\n%s", v)
	}

	next, _ := p.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	p.m = next.(Model)
	p.press("esc")
	lines := strings.Split(p.view(), "\n")
	if foot := lines[len(lines)-1]; !strings.HasPrefix(foot, " enter edit · ") || !strings.HasSuffix(foot, " · ? all keys") {
		t.Errorf("at 80 wide the footer is %q, want the first hints and ? all keys on one line", foot)
	}
}
