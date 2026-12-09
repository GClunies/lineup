package config

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/lifecycle"
)

// Level is a place in the config file where a key can sit.
type Level int

const (
	// LevelTop is the top level of the file, for the keys that apply once.
	LevelTop Level = iota
	// LevelDefaults is the [defaults] table.
	LevelDefaults
	// LevelOwner is the [repos."<owner>/*"] table of an owner.
	LevelOwner
	// LevelRepo is the [repos."<owner>/<repo>"] table of one Repo.
	LevelRepo
)

var levelNames = []string{LevelTop: "top level", LevelDefaults: "[defaults]", LevelOwner: "owner/*", LevelRepo: "owner/repo"}

// String is the name of the level that an error gives: top level,
// [defaults], owner/*, or owner/repo.
func (l Level) String() string { return levelNames[l] }

// MarshalText writes the level as its String, so the JSON of lineup config
// keys names each level.
func (l Level) MarshalText() ([]byte, error) { return []byte(l.String()), nil }

// ValueType is the type of a key's value.
type ValueType string

// The types of a key's value.
const (
	// TypeInt is a whole number. Values, when set, lists the words that the
	// key takes in place of a number.
	TypeInt ValueType = "int"
	// TypeString is any string.
	TypeString ValueType = "string"
	// TypeBool is true or false.
	TypeBool ValueType = "bool"
	// TypeDuration is a duration such as 30s.
	TypeDuration ValueType = "duration"
	// TypeEnum is a string that is one of the key's Values.
	TypeEnum ValueType = "enum"
	// TypeList is a list of strings. Values, when set, lists the items it can hold.
	TypeList ValueType = "list"
	// TypeQueue is a [[review.queues]] entry, which the catalog shows and
	// does not edit.
	TypeQueue ValueType = "queue"
	// TypeNote is a row of the panel that is no key of the file. It says why
	// a group lacks a key, as the model of a Stage that keeps its Worker.
	TypeNote ValueType = "note"
)

// The restarts that apply a change. The Board and the Hub read some keys,
// and only lineup restart starts them again (PROD-CONFIG-007).
const (
	RestartAll       = "lineup restart"           // the Scheduler, the Board, and the Hub
	RestartScheduler = "lineup restart scheduler" // the Scheduler alone
)

// Key is one key of the config file.
type Key struct {
	// Path is the dotted path of the key inside its level. A part in angle
	// brackets, such as <stage>, stands for each key of a map.
	Path string `json:"path"`
	// Group lists the titles of the groups that hold the key in the config
	// panel, outermost first, and Label is the key's own plain name. A
	// placeholder of Path in them, such as <stage>, stands for the plain name
	// of that part of a concrete path.
	Group  []string  `json:"group"`
	Label  string    `json:"label"`
	Levels []Level   `json:"levels"`
	Type   ValueType `json:"type"`
	// Values are the values of an enum, the items that a list can hold, or
	// the words that an int key takes in place of a number.
	Values []string `json:"values,omitempty"`
	// Default is the text of the value when no level sets the key.
	Default string `json:"default"`
	Doc     string `json:"doc"`
	// Restart is the command that applies a change of the key.
	Restart string `json:"restart"`
	// Tracker is the one Tracker that the key works with, or "" for each.
	Tracker string `json:"tracker,omitempty"`
}

// Group is a top group of the config panel, and its doc: what the group is,
// and how it relates to the other groups.
type Group struct {
	Title string `json:"title"`
	Doc   string `json:"doc"`
}

// DefaultsGroup holds the [defaults] keys on the Global tab of the panel.
const DefaultsGroup = "Defaults for every Repo"

// Groups lists each top group of the catalog, and DefaultsGroup, in the
// order of the panel. A test ties it to the groups of the catalog.
var Groups = []Group{
	{"Folders and skills", "Where lineup finds your checkouts, and the skills that the Board offers when it starts a Task."},
	{"Local Tracker", "The Tracker whose Issues are files on this machine. Each Repo picks its one Tracker under Repo on the Repo tab."},
	{"Linear", "How lineup signs in to Linear, and the status that it gives a Linear Issue at each lifecycle event. Each Repo picks its Linear teams on the Repo tab."},
	{"GitHub labels", "The labels that lineup puts on a GitHub Issue at each lifecycle event, and the label that puts an Issue in Backlog."},
	{"Thresholds", "How much work of each kind you hold at one time. A start that you ask for past a threshold asks once, and a yes always starts it."},
	{"Review queues", "The PR filters whose PRs lineup reviews without being asked. The review threshold under Thresholds paces them."},
	{"Board and Hub layout", "The order of the Board's sections, the sections that start closed or out of sight, and the place of the LINEUP pane."},
	{DefaultsGroup, "The values that every Repo takes when its owner table and its own table do not set the key. The Repo tab shows each level for one Repo."},
	{"Repo", "The Tracker that gives the Repo its Issues, the Linear teams that map to it, and the prefix of its own IDs."},
	{"Polling", "How often the Scheduler polls."},
	{"Loop budgets", "How many automatic rounds a Task gets before it goes to Needs you. The review bot's cycles are under Review bot."},
	{"Review bot", "The review bot whose score is one more Merge requirement, and how many review cycles a Task gets to meet it."},
	{"Merge requirements", "What a PR must meet before its Task is Ready to land (the Landing bar). The review bot's score is one more requirement."},
	{"After a merge", "What lineup does with the tab and the worktree of a build Task after its PR merges."},
	{"QA after a merge", "Whether each merge of a build Task adds a QA Task, whose own Worker checks the merged change, and how long it waits for a verdict."},
	{"Workers", "The model, effort, and skill of the Worker in each Stage. Every Stage gives each value that a Stage does not set. Only the skill of Shaping does not come from Every Stage: it is grilling unless Stage Shaping sets it."},
}

// GroupDoc is the doc of the top group with the title, or "".
func GroupDoc(title string) string {
	for _, g := range Groups {
		if g.Title == title {
			return g.Doc
		}
	}
	return ""
}

var (
	top         = []Level{LevelTop}
	layerLevels = []Level{LevelDefaults, LevelOwner, LevelRepo}
)

// Catalog lists every key of the config file. A test ties it to the fields
// that the loader decodes, so a key cannot go missing from it.
var Catalog = []Key{
	{Path: "roots", Group: []string{"Folders and skills"}, Label: "Roots",
		Levels: top, Type: TypeList, Default: "none", Restart: RestartAll,
		Doc: "The folders that hold the checkouts. lineup finds each checkout in a root and up to two folders below it."},
	{Path: "start_skills", Group: []string{"Folders and skills"}, Label: "Start skills",
		Levels: top, Type: TypeList, Default: "none", Restart: RestartAll,
		Doc: "The skills that the Board offers when it starts a Task from an Issue."},
	{Path: "local_tracker", Group: []string{"Local Tracker"}, Label: "On",
		Levels: top, Type: TypeBool, Default: "false", Restart: RestartAll,
		Doc: "Turns the Local Tracker on beside Linear and GitHub. It is on by itself when no other Tracker is on."},
	{Path: "local_issues_dir", Group: []string{"Local Tracker"}, Label: "Issues folder",
		Levels: top, Type: TypeString, Default: "~/.local/share/lineup/issues", Restart: RestartAll,
		Doc: "The folder that holds the Issues of the Local Tracker."},
	{Path: "linear_client_id", Group: []string{"Linear"}, Label: "OAuth app",
		Levels: top, Type: TypeString, Default: "lineup's own app", Restart: RestartScheduler,
		Doc: "The Linear OAuth app that lineup login linear signs in with."},
	{Path: "linear.<workspace>.client_id", Group: []string{"Linear", "Workspace <workspace>"}, Label: "OAuth app",
		Levels: top, Type: TypeString, Default: "linear_client_id", Restart: RestartScheduler,
		Doc: "The Linear OAuth app of one workspace, in place of linear_client_id."},
	{Path: "linear.<workspace>.status.<team>.<event>", Group: []string{"Linear", "Workspace <workspace>", "Statuses for team <team>"}, Label: "<event>",
		Levels: top, Type: TypeString, Default: "no change", Restart: RestartScheduler,
		Doc: "The Linear status that lineup gives an Issue of the team at the lifecycle event."},
	{Path: "github.labels.<event>", Group: []string{"GitHub labels"}, Label: "<event>",
		Levels: top, Type: TypeString, Default: "none", Restart: RestartScheduler,
		Doc: "The label that lineup puts on a GitHub Issue at the lifecycle event."},
	{Path: "github.labels.backlog", Group: []string{"GitHub labels"}, Label: "Backlog",
		Levels: top, Type: TypeString, Default: backlogKey, Restart: RestartAll,
		Doc: "The label that puts a GitHub Issue in Backlog on the Board. An empty label puts each GitHub Issue in Up next."},
	{Path: "thresholds.projects", Group: []string{"Thresholds"}, Label: "Projects",
		Levels: top, Type: TypeInt, Values: thresholdWords, Default: thresholdText(lifecycle.ThresholdProjects), Restart: RestartScheduler,
		Doc: "How many Projects run at one time: their started Leads. A lineup shape past it asks once." + thresholdOffDoc},
	{Path: "thresholds.build", Group: []string{"Thresholds"}, Label: "Build Tasks",
		Levels: top, Type: TypeInt, Values: thresholdWords, Default: thresholdText(lifecycle.ThresholdBuild), Restart: RestartScheduler,
		Doc: "How many build Tasks you hold at one time, from Working through Ready to land. A start past it asks once, and a yes starts the Task. The Board header shows it, as in build 4/5." + thresholdOffDoc},
	{Path: "thresholds.review", Group: []string{"Thresholds"}, Label: "Review Tasks",
		Levels: top, Type: TypeInt, Values: thresholdWords, Default: thresholdText(lifecycle.ThresholdReview), Restart: RestartScheduler,
		Doc: "How many review Tasks that the queues added can be started at one time, in every queue together. A queue fill starts no review past it. Review Tasks never count toward build." + thresholdOffDoc},
	{Path: "thresholds.qa", Group: []string{"Thresholds"}, Label: "QA Tasks",
		Levels: top, Type: TypeInt, Values: thresholdWords, Default: thresholdText(lifecycle.ThresholdQA), Restart: RestartScheduler,
		Doc: "How many QA Tasks can be in Verifying at one time. A check that comes due past it waits. QA Tasks never count toward build." + thresholdOffDoc},
	{Path: "review.queues.<field>", Group: []string{"Review queues"}, Label: "Queue",
		Levels: top, Type: TypeQueue, Default: "none", Restart: RestartScheduler,
		Doc: "A review queue: a PR filter whose PRs lineup reviews without being asked. The queues fill in file order. Edit them in the file."},
	{Path: "board.order", Group: []string{"Board and Hub layout"}, Label: "Section order",
		Levels: top, Type: TypeList, Values: sectionKeys(), Default: listText(sectionKeys()), Restart: RestartAll,
		Doc: "The order of the Board's sections. Each section that the list leaves out follows in its default place."},
	{Path: "board.collapsed", Group: []string{"Board and Hub layout"}, Label: "Closed sections",
		Levels: top, Type: TypeList, Values: sectionKeys(), Default: listText(defaultCollapsed), Restart: RestartAll,
		Doc: "The sections that start closed. needs_you cannot be in the list."},
	{Path: "board.hidden", Group: []string{"Board and Hub layout"}, Label: "Hidden sections",
		Levels: top, Type: TypeList, Values: sectionKeys(), Default: listText(nil), Restart: RestartAll,
		Doc: "The sections that start out of sight. needs_you cannot be in the list."},
	{Path: "board.repo_order", Group: []string{"Board and Hub layout"}, Label: "Repo order",
		Levels: top, Type: TypeList, Default: listText(nil), Restart: RestartAll,
		Doc: "The order of the Repos in the Repo view, by the names that the Board shows. Each Repo that the list leaves out follows in alphabetical order."},
	{Path: "layout.agent_side", Group: []string{"Board and Hub layout"}, Label: "LINEUP pane side",
		Levels: top, Type: TypeEnum, Values: agentSideNames(), Default: string(AgentLeft), Restart: RestartAll,
		Doc: "The side of the my-lineup tab that the LINEUP pane takes. The Board takes the other side."},
	{Path: "layout.agent_size", Group: []string{"Board and Hub layout"}, Label: "LINEUP pane size",
		Levels: top, Type: TypeInt, Default: strconv.Itoa(defaultAgentSize), Restart: RestartAll,
		Doc: fmt.Sprintf("The percent of the my-lineup tab that the LINEUP pane takes, from %d to %d.", minAgentSize, maxAgentSize)},

	{Path: "tracker", Group: []string{"Repo"}, Label: "Tracker",
		Levels: []Level{LevelOwner, LevelRepo}, Type: TypeEnum, Values: TrackerKinds, Default: "none", Restart: RestartAll,
		Doc: "The one Tracker whose Issues the Repo takes. A Repo with none takes only ad hoc Tasks."},
	{Path: "teams", Group: []string{"Repo"}, Label: "Linear teams",
		Levels: []Level{LevelRepo}, Type: TypeList, Default: "none", Restart: RestartAll, Tracker: "linear",
		Doc: "The Linear teams whose Issues map to the Repo. It works only with the Linear Tracker."},
	{Path: "prefix", Group: []string{"Repo"}, Label: "ID prefix",
		Levels: []Level{LevelRepo}, Type: TypeString, Default: "none", Restart: RestartAll,
		Doc: "The prefix of the IDs of the Repo's Local Issues and ad hoc Tasks, as in HOD-3. It works with every Tracker. lineup refuses a prefix that equals a Linear team key, so these IDs never clash with the IDs of Linear Issues."},
	{Path: "poll_interval", Group: []string{"Polling"}, Label: "Poll interval",
		Levels: layerLevels, Type: TypeDuration, Default: defaultPollInterval.String(), Restart: RestartScheduler,
		Doc: "How often the Scheduler polls, as a duration such as 30s."},
	{Path: "budgets.ci_debug", Group: []string{"Loop budgets"}, Label: "CI loop",
		Levels: layerLevels, Type: TypeInt, Default: strconv.Itoa(defaultBudget), Restart: RestartScheduler,
		Doc: "How many CI loop rounds a Task gets before it goes to Needs you. A round is one CI debug Stage: it pushes a fix for the gating checks that failed."},
	{Path: "budgets.responding", Group: []string{"Loop budgets"}, Label: "Reply loop",
		Levels: layerLevels, Type: TypeInt, Default: strconv.Itoa(defaultBudget), Restart: RestartScheduler,
		Doc: "How many Reply loop rounds a Task gets before it goes to Needs you. A round is one Responding Stage: it answers people's reviews, review threads, and Feedback, and resolves a merge conflict. The budget fills again each time the Task reaches Ready to land."},
	{Path: "review_bot.name", Group: []string{"Review bot"}, Label: "Bot",
		Levels: layerLevels, Type: TypeEnum, Values: slices.Sorted(maps.Keys(github.ReviewBots)), Default: "none: no gate", Restart: RestartScheduler,
		Doc: "The review bot whose score is one more Merge requirement."},
	{Path: "review_bot.min_review_score", Group: []string{"Review bot"}, Label: "Min pass score",
		Levels: layerLevels, Type: TypeInt, Default: "the bot's top score", Restart: RestartScheduler,
		Doc: "The lowest score of the review bot that passes, from 1 to 5. A lower score starts a review cycle."},
	{Path: "review_bot.max_review_cycles", Group: []string{"Review bot"}, Label: "Max review cycles",
		Levels: layerLevels, Type: TypeInt, Default: strconv.Itoa(DefaultReviewCycles), Restart: RestartScheduler,
		Doc: "How many review cycles a Task gets before it goes to Needs you. A cycle answers the review bot after a low score, or after threads that only bots opened."},
	{Path: "landing_bar.checks", Group: []string{"Merge requirements"}, Label: "Checks",
		Levels: layerLevels, Type: TypeEnum, Values: lifecycle.CheckRuleNames(), Default: DefaultBar().Checks.String(), Restart: RestartScheduler,
		Doc: "The checks that must pass: the required checks of the base branch, or all checks."},
	{Path: "landing_bar.threads", Group: []string{"Merge requirements"}, Label: "Review threads",
		Levels: layerLevels, Type: TypeEnum, Values: lifecycle.ThreadRuleNames(), Default: DefaultBar().Threads.String(), Restart: RestartScheduler,
		Doc: "What each review thread needs: nothing, a resolve, or a resolve and the user's reply in each thread that someone else opened."},
	{Path: "landing_bar.approvals", Group: []string{"Merge requirements"}, Label: "Approvals",
		Levels: layerLevels, Type: TypeEnum, Values: lifecycle.ApprovalRuleNames(), Default: DefaultBar().Approvals.String(), Restart: RestartScheduler,
		Doc: "The reviews that must approve: the reviews that the base branch requires, or also each requested reviewer."},
	{Path: "merged.close_tab", Group: []string{"After a merge"}, Label: "Close the tab",
		Levels: layerLevels, Type: TypeBool, Default: "false", Restart: RestartScheduler,
		Doc: "Closes the tab of a build Task when its PR merges, once its Worker is idle."},
	{Path: "merged.keep_worktree_days", Group: []string{"After a merge"}, Label: "Days to keep the worktree",
		Levels: layerLevels, Type: TypeInt, Default: strconv.Itoa(defaultKeepWorktreeDays), Restart: RestartScheduler,
		Doc: fmt.Sprintf("How many days lineup keeps a worktree after it closes the tab of a merged build Task, or after a removal finds uncommitted changes, from 0 to %d. Then lineup commits the changes on the Task's branch and removes the worktree.", maxKeepWorktreeDays)},
	{Path: "qa.enabled", Group: []string{"QA after a merge"}, Label: "Check each merge",
		Levels: layerLevels, Type: TypeBool, Default: "false", Restart: RestartScheduler,
		Doc: "Adds a QA Task at each merge of a build Task in the Repo. Its own Worker checks the merged change and gives a verdict. A pass writes the Tracker event qa_passed."},
	{Path: "qa.max_wait", Group: []string{"QA after a merge"}, Label: "Max wait for a verdict",
		Levels: layerLevels, Type: TypeDuration, Default: "48h", Restart: RestartScheduler,
		Doc: "The longest time that a QA Task waits for a verdict, from the merge, as a duration such as 48h. Past it, the Task goes to QA failed."},
	{Path: "stage.<stage>.model", Group: []string{"Workers", "<stage>"}, Label: "Model",
		Levels: layerLevels, Type: TypeString, Default: defaultModel, Restart: RestartScheduler,
		Doc: "The model of the Worker. Only Every Stage and the Stage that a Worker starts in take a model."},
	{Path: "stage.<stage>.effort", Group: []string{"Workers", "<stage>"}, Label: "Effort",
		Levels: layerLevels, Type: TypeString, Default: defaultEffort, Restart: RestartScheduler,
		Doc: "The effort of the Worker. Only Every Stage and the Stage that a Worker starts in take an effort."},
	{Path: "stage.<stage>.skill", Group: []string{"Workers", "<stage>"}, Label: "Skill",
		Levels: layerLevels, Type: TypeString, Default: "none", Restart: RestartScheduler,
		Doc: "The skill that becomes the first slash command of the Stage prompt."},
	{Path: "stage.<stage>.command", Group: []string{"Workers", "<stage>"}, Label: "First command",
		Levels: layerLevels, Type: TypeString, Default: "none", Restart: RestartScheduler,
		Doc: "A command that the Stage prompt tells the Worker to run first."},
}

// thresholdWords are the words that a threshold takes in place of a number
// (PROD-LIFE-024).
var thresholdWords = []string{lifecycle.ThresholdOff}

const thresholdOffDoc = " Off means no threshold. lineup still counts the work, but it never asks before a start or holds a start back."

// thresholdText is the default of a threshold: its number, or off.
func thresholdText(k lifecycle.ThresholdKind) string {
	if n := defaultThresholds[k]; n > 0 {
		return strconv.Itoa(n)
	}
	return lifecycle.ThresholdOff
}

func sectionKeys() []string {
	out := make([]string, len(sections))
	for i, s := range sections {
		out[i] = s.key
	}
	return out
}

func agentSideNames() []string {
	out := make([]string, len(agentSides))
	for i, s := range agentSides {
		out[i] = string(s)
	}
	return out
}

// listText writes a list of strings as TOML writes it, as in ["a", "b"].
func listText(items []string) string {
	quoted := make([]string, len(items))
	for i, it := range items {
		quoted[i] = strconv.Quote(it)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// placeNames give the plain name of a part of a concrete path, by the
// placeholder that the part fits. A part of any other placeholder, such as a
// Linear workspace, is its own name.
var placeNames = map[string]func(part string) string{
	"<stage>": stageTitle,
	"<event>": func(ev string) string { return cmp.Or(eventNames[ev], ev) },
}

// eventNames are the plain names of the lifecycle events of a Tracker map.
var eventNames = map[string]string{"started": "At start", "in_review": "In review", "merged": "Merged", "qa_passed": "QA passed", "closed": "Closed"}

// trackerNames are the plain names of the Trackers.
var trackerNames = map[string]string{"linear": "Linear", "github": "GitHub", "local": "Local"}

// workerNotes give a row for each agent Stage that runs in the Worker of an
// earlier Stage, in place of the model and the effort that it cannot set
// (PROD-WORKER-002, PROD-CONFIG-015).
func workerNotes() []Setting {
	var out []Setting
	for _, st := range lifecycle.Stages() {
		if !st.Agent() || st.StartsWorker() {
			continue
		}
		first := lifecycle.KindBuild.FirstStage()
		if !lifecycle.KindBuild.Has(st) {
			first = lifecycle.KindReview.FirstStage()
		}
		k := Key{Path: "stage." + st.Key(), Group: []string{"Workers", stageTitle(st.Key())}, Label: "Model and effort",
			Levels: layerLevels, Type: TypeNote,
			Doc: fmt.Sprintf("%s runs in the Worker that %s started, so it keeps the model and the effort of that Worker. Set them under %s or %s.",
				st, first, stageTitle(first.Key()), stageTitle("default"))}
		out = append(out, Setting{Key: k, Path: k.Path, Group: k.Group, Label: k.Label,
			Off: "those of " + first.String() + " (same Worker)"})
	}
	return out
}

// stageTitle is the title of the group of a [stage.<key>] table.
func stageTitle(key string) string {
	if key == "default" {
		return "Every Stage"
	}
	if st, err := lifecycle.ParseStage(key); err == nil {
		return "Stage " + st.String()
	}
	return "Stage " + key
}

// place gives the groups and the label of a concrete path of the key, with
// the plain name of each part that fits a placeholder.
func (k Key) place(path string) (group []string, label string) {
	pattern, parts := strings.Split(k.Path, "."), strings.Split(path, ".")
	fill := func(s string) string {
		for i, p := range pattern {
			if !isPlaceholder(p) || i >= len(parts) {
				continue
			}
			name := parts[i]
			if f, ok := placeNames[p]; ok {
				name = f(name)
			}
			s = strings.ReplaceAll(s, p, name)
		}
		return s
	}
	for _, g := range k.Group {
		group = append(group, fill(g))
	}
	return group, fill(k.Label)
}

// isPlaceholder reports whether a part of a Path stands for each key of a map.
func isPlaceholder(part string) bool {
	return strings.HasPrefix(part, "<") && strings.HasSuffix(part, ">")
}

// keyFor is the catalog entry of a concrete path, such as stage.working.model.
// A path that equals an entry's Path beats one that only fits its
// placeholders, so github.labels.backlog is its own entry.
func keyFor(path string) (Key, bool) {
	parts := strings.Split(path, ".")
	fit := -1
	for i, k := range Catalog {
		if k.Path == path {
			return k, true
		}
		if fit < 0 && fits(strings.Split(k.Path, "."), parts) {
			fit = i
		}
	}
	if fit < 0 {
		return Key{}, false
	}
	return Catalog[fit], true
}

// fits reports whether the parts of a concrete path fit the parts of a
// Path, where a placeholder fits any part that is not empty.
func fits(pattern, parts []string) bool {
	if len(pattern) != len(parts) {
		return false
	}
	for i, p := range pattern {
		if parts[i] == "" || !isPlaceholder(p) && p != parts[i] {
			return false
		}
	}
	return true
}

// Encode turns what the user typed into the TOML text of the key's value.
// A list takes its items with commas between them, and an empty text is an
// empty list.
func (k Key) Encode(input string) (string, error) {
	input = strings.TrimSpace(input)
	switch k.Type {
	case TypeInt:
		if slices.Contains(k.Values, input) {
			return strconv.Quote(input), nil
		}
		n, err := strconv.Atoi(input)
		if err != nil {
			want := "a whole number"
			if len(k.Values) > 0 {
				want += " or " + strings.Join(k.Values, ", ")
			}
			return "", fmt.Errorf("%s: %q is not %s", k.Path, input, want)
		}
		return strconv.Itoa(n), nil
	case TypeBool:
		if input != "true" && input != "false" {
			return "", fmt.Errorf("%s: %q is not true or false", k.Path, input)
		}
		return input, nil
	case TypeList:
		if input == "" {
			return "[]", nil
		}
		v, err := tomlList(input)
		if err != nil {
			return "", fmt.Errorf("%s: %w", k.Path, err)
		}
		return v, nil
	case TypeQueue:
		return "", fmt.Errorf("%s: edit the review queues in the file", k.Path)
	}
	return strconv.Quote(input), nil
}
