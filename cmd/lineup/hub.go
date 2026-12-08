package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/gclunies/lineup/internal/board"
	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/harness/claude"
	"github.com/gclunies/lineup/internal/linear"
	"github.com/gclunies/lineup/internal/rex"
	"github.com/gclunies/lineup/internal/scheduler"
	"golang.org/x/term"
)

//go:embed agent/CLAUDE.md
var agentRole []byte

//go:embed agent/linear.md
var linearSection []byte

//go:embed agent/github.md
var githubSection []byte

//go:embed agent/local.md
var localSection []byte

const (
	hubSession = scheduler.HubSession
	// formerHubSession is the Hub's session name before my-lineup. openHub
	// renames it, so the agent and its conversation stay.
	formerHubSession = "lineup hub"
)

// agentSettings gives the Orchestrator its status line, lets it run lineup
// and edit the Trackers without a permission prompt, and keeps it from
// posting to a PR. It leaves gh pr merge out of both lists, so the
// Orchestrator can merge a PR in any repo. It also lets the Orchestrator read
// its earlier sessions (ARCH-ORCH-004).
const agentSettings = `{
  "statusLine": {"type": "command", "command": "echo Lineup"},
  "permissions": {
    "allow": [
      "Bash(lineup:*)",
      "Bash(linear issue view:*)",
      "Bash(linear issue query:*)",
      "Bash(linear issue mine:*)",
      "Bash(linear issue list:*)",
      "Bash(linear issue create:*)",
      "Bash(linear issue update:*)",
      "Bash(linear issue comment:*)",
      "Bash(linear issue relation:*)",
      "Bash(linear team:*)",
      "Bash(linear project:*)",
      "Bash(linear milestone:*)",
      "Bash(linear label:*)",
      "Bash(linear cycle:*)",
      "Bash(linear document:*)",
      "Bash(gh issue view:*)",
      "Bash(gh issue list:*)",
      "Bash(gh issue create:*)",
      "Bash(gh issue edit:*)",
      "Bash(gh issue comment:*)",
      "Bash(gh search issues:*)",
      "Bash(gh pr view:*)",
      "Bash(gh pr list:*)",
      "Bash(gh pr diff:*)",
      "Bash(gh search prs:*)",
      "Read(/{{issues}}/**)",
      "Edit(/{{issues}}/**)",
      "Read(/{{config}})",
      "Edit(/{{config}})",
      "Read(/{{sessions}}/**)"
    ],
    "deny": [
      "Bash(linear issue start:*)",
      "Bash(linear issue pull-request:*)",
      "Bash(linear issue pr:*)",
      "Bash(linear issue delete:*)",
      "Bash(gh issue close:*)",
      "Bash(gh issue reopen:*)",
      "Bash(gh issue delete:*)",
      "Bash(gh pr review:*)",
      "Bash(gh pr comment:*)",
      "Bash(gh pr close:*)",
      "Bash(gh pr edit:*)",
      "Bash(gh api:*)"
    ],
    "additionalDirectories": ["{{issues}}", "{{configDir}}"]
  },
  "hooks": {
    "UserPromptSubmit": [{"hooks": [
      {"type": "command", "command": "'{{lineup}}' trackers"},
      {"type": "command", "command": "'{{lineup}}' ready"},
      {"type": "command", "command": "'{{lineup}}' threshold"}
    ]}]
  }
}
`

// agentTab is one Hub tab: a Board view, and a Claude agent beside it on the
// side that the [layout] table sets.
type agentTab struct {
	window, view, agent string // Rex window label, Board block label, agent block label
	boardArgs           []string
	role                []byte
	settings            string
	bg                  string // agent pane background
	// compose, if set, fills in role and settings when the Hub writes them
	// into dir, the agent's folder.
	compose func(dir string, role []byte, settings string) ([]byte, string, error)
}

// agentTabs are in Hub tab order.
var agentTabs = []agentTab{
	{hubSession, "BOARD", "LINEUP", []string{"board"}, agentRole, agentSettings, "#1b2733", composeAgent},
}

// agentSplits are the rex split directions that put the agent, the new block,
// on each side of the Board (PROD-TABS-018).
var agentSplits = map[config.AgentSide]string{
	config.AgentLeft: "left", config.AgentRight: "right", config.AgentTop: "above", config.AgentBottom: "below",
}

// activeTab is the tab that a new Hub opens on.
const activeTab = hubSession

// formerLabels are the labels that a Hub tab had before a rename, newest
// first, by its label now.
var formerLabels = map[string][]string{hubSession: {"lineup", "hub"}}

// retiredTabs are the labels of tabs that no longer exist. Their windows hold
// a board with no agent, or a former agent, so openHub closes them.
var retiredTabs = []string{"orchestrate", "plan", "review"}

// renamed is the Hub window to relabel as label: the one under the tab's
// former label, when no window has the label yet. The rename keeps the agent
// that runs there. openHub keeps a window that it does not know, so a new tab
// beside the old one would run a second agent.
func renamed(windows map[string]hubWindow, label string) (hubWindow, bool) {
	if _, now := windows[label]; now {
		return hubWindow{}, false
	}
	for _, old := range formerLabels[label] {
		if w, ok := windows[old]; ok {
			return w, true
		}
	}
	return hubWindow{}, false
}

// hubMode is how openHub treats each Hub tab that exists.
type hubMode int

const (
	hubRepair hubMode = iota // lineup: reopen only a broken tab, and the Orchestrator continues its conversation
	hubFresh                 // lineup restart: reopen every tab, and the Orchestrator starts a new session
)

// reopens reports whether openHub closes w, the window of t, and opens the tab
// again. openHub adds no block to a window that exists, so a tab that lacks its
// Board or agent pane opens again (PROD-TABS-016). A tab that still runs an agent from before
// the one agent lacks its agent pane too.
func (m hubMode) reopens(w hubWindow, t agentTab, idle func(block string) (bool, error)) bool {
	return m == hubFresh || !slices.Contains(w.Blocks, t.view) || !slices.Contains(w.Blocks, t.agent) || restored(w, t, idle)
}

// args are the arguments of lineup hub, the hidden command that a detach of
// openHub runs in mode m.
func (m hubMode) args() []string {
	if m == hubFresh {
		return []string{"hub", "--fresh"}
	}
	return []string{"hub"}
}

// runHub runs openHub in the mode whose lineup hub arguments are args.
func runHub(args []string) error {
	for _, m := range []hubMode{hubRepair, hubFresh} {
		if slices.Equal(m.args()[1:], args) {
			return openHub(m)
		}
	}
	return fmt.Errorf("usage: lineup hub [--fresh]")
}

// restored reports whether the Board or agent pane of t in w holds an idle
// shell, as each pane does after a Rex restart. A Rex restart keeps the pane
// labels. openHub closes such a window and opens the tab again. A pane that
// the user added, or one that idle cannot read, counts as live.
func restored(w hubWindow, t agentTab, idle func(block string) (bool, error)) bool {
	for i, label := range w.Blocks {
		if label != t.view && label != t.agent {
			continue
		}
		if ok, err := idle(w.BlockIDs[i]); err == nil && ok {
			return true
		}
	}
	return false
}

func rexRun(args ...string) ([]byte, error) {
	var errb bytes.Buffer
	cmd := exec.Command("rex", args...)
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("rex %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out, nil
}

// prepareAgent writes the agent's folder and trusts it for Claude. openHub
// calls it on every run, so a new lineup binary or prompt reaches the files at once.
// Claude reads CLAUDE.md and the settings when a session starts, so a running
// agent picks them up at its next start.
func prepareAgent(t agentTab) (string, error) {
	dir := filepath.Join(stateDir(), strings.ToLower(t.agent))
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o700); err != nil {
		return "", err
	}
	role, settings := t.role, t.settings
	if t.compose != nil {
		var err error
		if role, settings, err = t.compose(dir, role, settings); err != nil {
			return "", err
		}
	}
	if err := writeReplacing(filepath.Join(dir, "CLAUDE.md"), role); err != nil {
		return "", err
	}
	if err := writeReplacing(filepath.Join(dir, ".claude", "settings.json"), []byte(settings)); err != nil {
		return "", err
	}
	return dir, claude.Trust(os.Getenv("CLAUDE_CONFIG_DIR"), dir)
}

// writeReplacing swaps the file in by rename. Claude Code watches its
// settings file, and a write in place would show it an empty file.
func writeReplacing(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// trackersOn is which Trackers are on.
type trackersOn struct{ linear, github, local bool }

func currentTrackers() (trackersOn, error) {
	cfg, err := config.Load(configPath())
	if err != nil {
		return trackersOn{}, err
	}
	wss, _ := linear.Workspaces()
	_, githubOn, _ := github.TrackerLogin(stateDir())
	on := trackersOn{linear: len(wss) > 0, github: githubOn}
	on.local = cfg.LocalTrackerOn(on.linear, on.github)
	return on, nil
}

// trackersLine is what lineup trackers prints. The Orchestrator's hook runs it
// on each prompt, as Claude Code reads CLAUDE.md only when the session starts,
// and a sign-in can come later.
func trackersLine(on trackersOn) string {
	var names []string
	for _, t := range []struct {
		on   bool
		name string
	}{{on.linear, "Linear"}, {on.github, "GitHub"}, {on.local, "Local"}} {
		if t.on {
			names = append(names, t.name)
		}
	}
	return "Trackers on now: " + strings.Join(names, ", ") + ". Work only in these Trackers' sections of your instructions."
}

// composeAgent adds the Tracker sections, and fills in the Local Tracker's
// folder, the config file, the path of lineup, and the folder of the agent's
// earlier sessions. dir is the agent's folder.
func composeAgent(dir string, role []byte, settings string) ([]byte, string, error) {
	cfg, err := config.Load(configPath())
	if err != nil {
		return nil, "", err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, "", err
	}
	return agentFiles(role, settings, cfg.LocalIssuesDir(), configPath(), self, sessionsDir(os.Getenv("CLAUDE_CONFIG_DIR"), dir), cfg.TrackedRepos(), cfg.PrefixedRepos())
}

// trackersSection names each table that sets a tracker, and its Tracker.
func trackersSection(tracked []config.TrackedRepo) []byte {
	var b strings.Builder
	b.WriteString("\n## Trackers\n\n")
	b.WriteString("Each Repo takes Issues from one Tracker. The `tracker` key of its `[repos.\"<owner>/<repo>\"]` table in `{{config}}` names it. " +
		"The `tracker` key of a `[repos.\"<owner>/*\"]` table names it for each Repo of the owner. The Repo's own table wins over the owner's table.\n\n")
	if len(tracked) == 0 {
		b.WriteString("No table sets a tracker, so no Repo takes Issues.\n")
	} else {
		b.WriteString("| Repo | Tracker |\n|---|---|\n")
		for _, r := range tracked {
			fmt.Fprintf(&b, "| `%s` | `%s` |\n", r.Key, r.Tracker)
		}
	}
	b.WriteString("\n- Plan the Issues of a Repo only in its Tracker. Never write an Issue for it in another Tracker.\n" +
		"- `lineup add` refuses an Issue of another Tracker. Never pass a Repo with `--repo` for an Issue of another Tracker.\n" +
		"- A Repo with no `tracker` takes no Issues. It takes only ad hoc Tasks, from `lineup add --repo`.\n")
	return []byte(b.String())
}

// prefixesSection names each Repo prefix, and the file name of a new Local
// Issue of its Repo. An ID shows in upper case, and a file name in lower case.
func prefixesSection(prefixed []config.PrefixedRepo) []byte {
	var b strings.Builder
	b.WriteString("\n## Repo prefixes\n\n")
	if len(prefixed) == 0 {
		b.WriteString("No Repo has a prefix. Each Local Issue ID has the form `LOCAL-<n>`, and each ad hoc Task ID has the form `AH-<n>`.\n")
		return []byte(b.String())
	}
	b.WriteString("A Repo with a prefix numbers its own Local Issues and ad hoc Tasks, for example `HOD-3`. The `prefix` key of its `[repos.\"<owner>/<repo>\"]` table in `{{config}}` sets the prefix.\n\n")
	b.WriteString("| Repo | Prefix | IDs | New Local Issue file |\n|---|---|---|---|\n")
	for _, r := range prefixed {
		up := strings.ToUpper(r.Prefix)
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s-<n>` | `{{issues}}/%s-<n>.md` |\n", r.Key, up, up, r.Prefix)
	}
	b.WriteString("\n- Name a new Local Issue file for a Repo with a prefix `<prefix>-<n>.md`, in lower case. Never write a `local-<n>.md` file for that Repo.\n" +
		"- A `<PREFIX>-<n>` ID is a Local Issue ID, even though it has the form of a Linear ID.\n" +
		"- Each other Repo keeps `LOCAL-<n>` Local Issues and `AH-<n>` ad hoc Tasks.\n")
	return []byte(b.String())
}

func agentFiles(role []byte, settings, issuesDir, configFile, self, sessions string, tracked []config.TrackedRepo, prefixed []config.PrefixedRepo) ([]byte, string, error) {
	out := slices.Concat(role, linearSection, githubSection, localSection, trackersSection(tracked), prefixesSection(prefixed))
	out = bytes.ReplaceAll(out, []byte("{{issues}}"), []byte(issuesDir))
	out = bytes.ReplaceAll(out, []byte("{{config}}"), []byte(configFile))
	out = bytes.ReplaceAll(out, []byte("{{sessions}}"), []byte(sessions))
	// The rules write /{{issues}}, as a rule path that starts with // is
	// absolute in Claude Code settings.
	for k, v := range map[string]string{
		"{{issues}}": filepath.ToSlash(issuesDir), "{{config}}": filepath.ToSlash(configFile),
		"{{configDir}}": filepath.ToSlash(filepath.Dir(configFile)), "{{lineup}}": self,
		"{{sessions}}": filepath.ToSlash(sessions),
	} {
		q, err := json.Marshal(v)
		if err != nil {
			return nil, "", err
		}
		settings = strings.ReplaceAll(settings, k, strings.Trim(string(q), `"`))
	}
	return out, settings, nil
}

type hubWindow struct {
	ID       string
	Label    string
	Blocks   []string // block labels
	BlockIDs []string
}

// renameFormerHub gives a Hub session under its former name the current one,
// unless a session already has the current name.
func renameFormerHub() error {
	if _, err := rexRun("session", "inspect", "--json", hubSession); err == nil || !strings.Contains(err.Error(), "not found") {
		return nil
	}
	if _, err := rexRun("session", "inspect", "--json", formerHubSession); err != nil {
		return nil
	}
	_, err := rexRun("session", "rename", formerHubSession, hubSession)
	return err
}

func hubWindows() (map[string]hubWindow, bool, error) {
	out, err := rexRun("session", "inspect", "--json", hubSession)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return nil, false, nil
		}
		return nil, false, err
	}
	var v struct {
		Windows []struct {
			ID     string `json:"window_id"`
			Label  string `json:"label"`
			Layers []struct {
				Blocks []struct {
					ID    string `json:"block_id"`
					Label string `json:"label"`
				} `json:"blocks"`
			} `json:"layers"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, false, err
	}
	ws := map[string]hubWindow{}
	for _, w := range v.Windows {
		hw := hubWindow{ID: w.ID, Label: w.Label}
		for _, l := range w.Layers {
			for _, b := range l.Blocks {
				hw.Blocks = append(hw.Blocks, b.Label)
				hw.BlockIDs = append(hw.BlockIDs, b.ID)
			}
		}
		ws[w.Label] = hw
	}
	return ws, true, nil
}

// openHub starts the Scheduler service, then creates the Hub session or adds
// back whichever of its tabs is gone. mode says which tabs that exist it opens
// again. A fresh open creates no Hub session. Each Board retries the socket
// until it is up.
func openHub(mode hubMode) error {
	if _, err := requireTools(); err != nil {
		return err
	}
	if err := startService(); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	claudeBin, err := exec.LookPath("claude")
	if err != nil {
		return fmt.Errorf("claude is required and is not on PATH")
	}
	// A bad config stops the open before it changes a tab.
	cfg, err := config.Load(configPath())
	if err != nil {
		return err
	}
	if err := renameFormerHub(); err != nil {
		return err
	}
	windows, exists, err := hubWindows()
	if err != nil {
		return err
	}
	if !exists && mode == hubFresh {
		fmt.Println("No Hub is open. Run lineup to open it.")
		return nil
	}
	rc := &rex.Client{}
	idle := func(block string) (bool, error) { return rc.IdleShell(context.Background(), hubSession, block) }
	var shell string
	if !exists {
		out, err := rexRun("session", "new", hubSession, "--window", "scratch", "--json")
		if err != nil {
			return err
		}
		var v struct {
			Windows []struct {
				ID string `json:"window_id"`
			} `json:"initial_windows"`
		}
		json.Unmarshal(out, &v)
		if len(v.Windows) > 0 {
			shell = v.Windows[0].ID
		}
	}

	for _, label := range retiredTabs {
		if w, ok := windows[label]; ok {
			if _, err := rexRun("window", "close", "-s", hubSession, w.ID); err != nil {
				return err
			}
			delete(windows, label)
		}
	}
	for i, t := range agentTabs {
		// The files are written on every run, as the agent reads them only
		// when it starts.
		dir, err := prepareAgent(t)
		if err != nil {
			return err
		}
		if w, ok := renamed(windows, t.window); ok {
			if _, err := rexRun("window", "rename", "-s", hubSession, w.ID, t.window); err != nil {
				return err
			}
			windows[t.window] = w
		}
		if w, ok := windows[t.window]; ok && mode.reopens(w, t, idle) {
			// A close of the window would end this lineup before the tab opens
			// again, so a copy in its own session runs the whole open again (ARCH-REX-011).
			if slices.Contains(w.BlockIDs, os.Getenv("REX_BLOCK")) {
				log := filepath.Join(stateDir(), "hub.log")
				if err := detachHub(self, mode.args(), log); err != nil {
					return err
				}
				fmt.Printf("lineup reopens the %s tab from a background process, because this command runs in it. Its log is %s.\n", t.window, log)
				return nil
			}
			if _, err := rexRun("window", "close", "-s", hubSession, w.ID); err != nil {
				return err
			}
			delete(windows, t.window)
		}
		if _, ok := windows[t.window]; !ok {
			if err := openAgentTab(t, dir, self, claudeBin, t.window == activeTab, mode, cfg.Layout()); err != nil {
				return err
			}
		}
		// Each run moves every tab to its place, so a Hub from before a new
		// tab order takes the new order too.
		if _, err := rexRun("window", "move", "-s", hubSession, t.window, "--index", strconv.Itoa(i+1)); err != nil {
			return err
		}
	}
	if shell != "" {
		rexRun("window", "close", "-s", hubSession, shell)
	}
	fmt.Printf("The Hub is open in the Rex session %q.\n", hubSession)
	return nil
}

// detachHub starts bin with args in a new session, so the close of the
// caller's tab does not end it. The copy runs in no tab, so it gets no
// REX_BLOCK. It appends its output to log. Tests replace it.
var detachHub = startDetached

func startDetached(bin string, args []string, log string) error {
	if err := os.MkdirAll(filepath.Dir(log), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = f, f
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "REX_BLOCK=") })
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// openAgentTab opens the tab, with the agent in dir, the folder that
// prepareAgent wrote, on the side and at the size that layout sets. Only a
// repair continues the agent's conversation (ARCH-ORCH-005).
func openAgentTab(t agentTab, dir, self, claudeBin string, focus bool, mode hubMode, layout config.Layout) error {
	cmd := agentArgv(os.Getenv("CLAUDE_CONFIG_DIR"), claudeBin, t.window)
	if mode == hubRepair && hasConversation(os.Getenv("CLAUDE_CONFIG_DIR"), dir) {
		cmd = append(cmd, "--continue")
	}
	out, err := rexRun(slices.Concat([]string{"window", "new", "-s", hubSession, t.window,
		"--focus=" + strconv.FormatBool(focus), "--json", "--", self}, t.boardArgs)...)
	if err != nil {
		return err
	}
	view, err := firstBlock(out)
	if err != nil {
		return err
	}
	if _, err := rexRun("block", "rename", "-s", hubSession, view, t.view); err != nil {
		return err
	}
	split, err := rexRun(slices.Concat([]string{"split", "-s", hubSession, "-b", view, "--split", agentSplits[layout.AgentSide],
		"--ratio", strconv.Itoa(layout.AgentSize), "--focus=false", "--json", "-c", dir, "--"}, cmd)...)
	if err != nil {
		return err
	}
	agent, err := firstBlock(split)
	if err != nil {
		return err
	}
	if _, err := rexRun("block", "rename", "-s", hubSession, agent, t.agent); err != nil {
		return err
	}
	theme, _ := json.Marshal(map[string]string{"background": t.bg, "scheme": "dark"})
	_, err = rexRun("block", "call", "-s", hubSession, "-b", agent, "set_theme", string(theme))
	return err
}

// agentArgv runs Claude on the profile of the shell that opened the Hub. An
// empty CLAUDE_CONFIG_DIR is not the default profile: Claude reads it as the
// working folder, so the default profile unsets the variable.
func agentArgv(configDir, claudeBin, name string) []string {
	env := []string{"env", "CLAUDE_CONFIG_DIR=" + configDir}
	if configDir == "" {
		env = []string{"env", "-u", "CLAUDE_CONFIG_DIR"}
	}
	return slices.Concat(env, []string{claudeBin}, claude.SessionFlags(name))
}

// hasConversation reports whether Claude has a conversation for dir to
// continue. Without one, `claude --continue` exits at once.
func hasConversation(configDir, dir string) bool {
	found, _ := filepath.Glob(filepath.Join(sessionsDir(configDir, dir), "*.jsonl"))
	return len(found) > 0
}

// sessionsDir is the folder where Claude, on the profile configDir, keeps
// the sessions of the folder dir, one JSONL file for each session.
func sessionsDir(configDir, dir string) string {
	if configDir == "" {
		home, _ := os.UserHomeDir()
		configDir = filepath.Join(home, ".claude")
	}
	return filepath.Join(configDir, "projects", strings.NewReplacer("/", "-", ".", "-").Replace(dir))
}

func firstBlock(out []byte) (string, error) {
	var v struct {
		BlockIDs []string `json:"block_ids"`
		BlockID  string   `json:"block_id"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return "", fmt.Errorf("rex reply %q: %w", out, err)
	}
	if v.BlockID != "" {
		return v.BlockID, nil
	}
	if len(v.BlockIDs) == 0 {
		return "", fmt.Errorf("rex reply %q has no block", out)
	}
	return v.BlockIDs[0], nil
}

func runBoard(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("usage: lineup board")
	}
	opts := boardOptions(configPath())
	opts.Notify = func(text string) { board.Toast(os.Stdout, text) }
	opts.Status = func(n int) { board.Status(os.Stdout, n) }
	var err error
	if opts.Preview, err = boardPreview(); err != nil {
		return err
	}
	return board.Run(socketPath(), filepath.Join(stateDir(), "board.json"), opts)
}

// boardPreview is the preview layer of the Board in its Rex block, or nil
// outside Rex. The layer runs lineup preview on a file in the state
// directory, with the Board's process ID (ARCH-REX-014).
func boardPreview() (board.Preview, error) {
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return nil, nil
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	file := filepath.Join(stateDir(), "preview")
	return board.NewPreview(&rex.Client{}, block, file, []string{self, "preview", file, strconv.Itoa(os.Getpid())}), nil
}

// runPreview is the viewer in the Board's preview layer. It paints the
// Worker of the Task that the file names until the Board's process is gone
// (ARCH-REX-014).
func runPreview(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("%w: lineup preview <file> <board-pid>", errUsage)
	}
	pid, err := strconv.Atoi(args[1])
	if err != nil {
		return fmt.Errorf("%w: lineup preview <file> <board-pid>: %v", errUsage, err)
	}
	size := func() (int, int) {
		w, h, err := term.GetSize(int(os.Stdout.Fd()))
		if err != nil {
			return 80, 24
		}
		return w, h
	}
	return board.RunPreview(args[0], pid, scheduler.Client{Path: socketPath()}, os.Stdout, size)
}

// repoRoutes reads the Repo that the user picked for each Linear Project, as
// its key, and the keys of the Repos whose Tracker is Linear. A pick holds a
// checkout path, a key, or a folder name, so it resolves as lineup add --repo
// does, and a pick that names no checkout is left out (PROD-BOARD-043).
func repoRoutes(g *config.Global) (board.RepoRoutes, error) {
	path, err := config.DefaultRepoChoicesPath()
	if err != nil {
		return board.RepoRoutes{}, err
	}
	picks, err := config.NewRepoChoices(path).All()
	if err != nil {
		return board.RepoRoutes{}, err
	}
	r := board.RepoRoutes{Projects: map[string]string{}, Linear: g.KeysFor(scheduler.KindLinear)}
	for id, name := range picks {
		if repo, err := g.FindCheckout(name); err == nil {
			r.Projects[id], _ = g.RepoTracker(repo)
		}
	}
	return r, nil
}

// boardOptions reads the config file for the Board. A file that does not load
// means defaults, and ConfigErr says why.
func boardOptions(path string) board.Options {
	opts := board.Options{Destinations: filepath.Join(stateDir(), "destinations.json"), ViewFile: filepath.Join(stateDir(), "board-view.json")}
	g, err := config.Load(path)
	if err != nil {
		opts.ConfigErr = "config: " + err.Error()
		return opts
	}
	opts.StartSkills = g.StartSkills()
	opts.Repos = g.CheckoutsFor
	opts.LocalIssues = g.LocalIssuesDir()
	opts.LocalPrefixes = g.Prefixes()
	opts.Teams = g.TeamKeys()
	opts.TeamRepos = g.ReposForTeam
	opts.RepoRoutes = func() (board.RepoRoutes, error) { return repoRoutes(g) }
	opts.GitHub = board.GitHub{
		Login:     func() (string, bool, error) { return github.TrackerLogin(stateDir()) },
		Backlog:   g.GitHubBacklogLabel(),
		Checkouts: g.Checkouts,
	}
	b, berr := g.Board()
	opts.Board = b
	if berr != nil {
		opts.ConfigErr = "config: " + berr.Error() + " (default layout)"
	}
	return opts
}
