package configpanel

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/BurntSushi/toml"
	"github.com/charmbracelet/x/ansi"

	"github.com/gclunies/lineup/internal/config"
)

var (
	teal   = lipgloss.Color("#5fb3ad")
	pink   = lipgloss.Color("#f3a3b5")
	gray   = lipgloss.Color("#9aa3ad")
	dim    = lipgloss.NewStyle().Foreground(gray)
	bold   = lipgloss.NewStyle().Bold(true)
	good   = lipgloss.NewStyle().Foreground(teal)
	bad    = lipgloss.NewStyle().Foreground(pink)
	head   = lipgloss.NewStyle().Foreground(teal).Bold(true)
	selRow = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#e3f1ef")).Background(lipgloss.Color("#23403d"))
)

// View draws the panel on the alternate screen.
func (m Model) View() tea.View {
	v := tea.NewView(m.screen())
	v.AltScreen = true
	return v
}

// screen is the panel, or the help in its place, with each line cut to the
// width.
func (m Model) screen() string {
	lines := strings.Split(panelHelp, "\n")
	if m.mode != modeHelp {
		lines = m.panel()
	}
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.width, "…")
	}
	return strings.Join(lines, "\n")
}

// panelHelp lists every key of the panel (PROD-CONFIG-017).
const panelHelp = `
 lineup config panel keys

 On the rows
   j k  ↓ ↑         move the selection
   g G  home end    go to the first or the last row
   →                open a group, or go to the first row of an open group
   ←                close a group, or go to the group of a row
   enter            open or close a group, or edit a setting
   l  x             set or remove a setting at a level that you pick
   /                filter the rows; enter keeps the filter
   esc              clear the filter
   tab  shift+tab   switch between the Global tab and the Repo tab
   r                pick the Repo of the Repo tab
   ?                this help      ctrl+q  quit

 In the pickers and the editors
   j k  ← →  ↓ ↑  tab  shift+tab        move in the level picker
   h j k l  ← →  ↓ ↑  tab  shift+tab    move in the pick list
   ↓ ↑  ctrl+n ctrl+p  tab  shift+tab   move in the Repo picker; type to filter
   enter            pick or save; after a save, run the restart
   esc              go back; after a save, skip the restart

 press any key to go back`

// panel is the lines of the panel: the tabs, the rows, the detail, the
// status, and the footer.
func (m Model) panel() []string {
	rule := dim.Render(strings.Repeat("─", max(m.width, 1)))
	top := stack(bold.Render(" lineup config")+dim.Render("  "+m.file.Path), m.tabLine(), m.legend())
	if m.readOnly() {
		top = append(top, m.wrap(bad, "config: "+m.file.LoadErr.Error())...)
		top = append(top, bad.Render(" Read-only: fix the file, then open the panel again."))
	} else if m.tab == tabRepo && m.repo != "" && !m.file.SetUp(m.repo) {
		top = append(top, dim.Render(" "+m.repo+" is not set up. A save at "+m.repo+" writes its table."))
	}
	bottom := stack(m.detail(), rule, m.statusLines(), m.footer())
	h := max(m.height-len(top)-2-len(bottom), 3)
	var body []string
	switch m.mode {
	case modeRepos:
		body = m.repoList(h)
	case modeLevels:
		body = m.levelList()
	default:
		body = m.table(h)
	}
	for len(body) < h {
		body = append(body, "")
	}
	return stack(top, rule, body[:h], rule, bottom)
}

// wrap breaks the text into lines that fit the width, each in the style. It
// breaks at spaces, so HOD-3 stays whole.
func (m Model) wrap(style lipgloss.Style, text string) []string {
	var out []string
	text = strings.ReplaceAll(text, "-", nbHyphen)
	for _, l := range strings.Split(lipgloss.NewStyle().Width(max(m.width-2, 20)).Render(text), "\n") {
		l = strings.ReplaceAll(strings.TrimRight(l, " "), nbHyphen, "-")
		out = append(out, style.Render(" "+l))
	}
	return out
}

// nbHyphen is a hyphen that a line does not break at.
const nbHyphen = "\u2011"

// stack joins lines and lists of lines.
func stack(parts ...any) []string {
	var out []string
	for _, p := range parts {
		switch p := p.(type) {
		case string:
			out = append(out, p)
		case []string:
			out = append(out, p...)
		}
	}
	return out
}

// legend names the levels of the tab in their order, the last of which wins
// (PROD-CONFIG-013).
func (m Model) legend() []string {
	switch {
	case m.tab == tabGlobal:
		return m.wrap(dim, "A value in your file beats the "+config.BuiltIn+" value.")
	case m.repo == "":
		return nil
	}
	owner, _, _ := strings.Cut(m.repo, "/")
	names := []string{config.BuiltIn}
	for _, w := range []config.Where{{Level: config.LevelDefaults}, {Level: config.LevelOwner, Table: owner + "/*"}, {Level: config.LevelRepo}} {
		names = append(names, w.Name())
	}
	return m.wrap(dim, "Later wins: "+strings.Join(names, " → ")+" ("+m.repo+")")
}

func (m Model) tabLine() string {
	global, repo := " Global ", " Repo: "+cmp.Or(m.repo, "none")+" ▾ "
	if m.tab == tabGlobal {
		return " " + head.Render("["+global+"]") + "  " + dim.Render(repo+"   tab switches")
	}
	return " " + dim.Render(global) + "  " + head.Render("["+repo+"]") + dim.Render("   tab switches · r picks the Repo")
}

// table is the SETTING, VALUE, and SET IN columns of the rows in sight,
// with the selected row in sight. A closed group sums up its settings.
func (m Model) table(h int) []string {
	if len(m.rows) == 0 {
		switch {
		case m.tab == tabRepo && m.repo == "":
			return []string{dim.Render(" No checkout below roots. Set roots on the Global tab.")}
		case m.filter.Value() != "":
			return []string{m.filterLine(), dim.Render(" No setting matches the filter.")}
		}
		return nil
	}
	type cells struct{ name, value, in string }
	lines := make([]cells, len(m.rows))
	nameW, inW := len("SETTING"), len("SET IN")
	for i, r := range m.rows {
		var c cells
		marker := "  "
		switch {
		case r.set != nil && r.set.Off != "":
			c.value = r.set.Off
		case r.set != nil:
			c.value, c.in = plain(r.set.Value), r.set.SetIn()
		case m.isOpen(r.node):
			marker = "▾ "
		default:
			marker = "▸ "
			c.value, c.in = summary(r.node)
		}
		c.name = strings.Repeat("  ", r.depth) + marker + r.title
		lines[i] = c
		nameW, inW = max(nameW, ansi.StringWidth(c.name)), max(inW, ansi.StringWidth(c.in))
	}
	valW := len("VALUE")
	for _, c := range lines {
		valW = max(valW, ansi.StringWidth(c.value))
	}
	nameW, inW = min(nameW, max(m.width*2/5, 24)), min(inW, max(m.width/3, 14))
	valW = min(valW, max(m.width-nameW-inW-6, 10))
	cell := func(s string, w int) string { return fmt.Sprintf("%-*s", w, ansi.Truncate(s, w, "…")) }
	out := []string{dim.Render("  " + cell("SETTING", nameW) + "  " + cell("VALUE", valW) + "  SET IN")}
	if l := m.filterLine(); l != "" {
		out = append(out, l)
	}
	rows := make([]string, len(m.rows))
	for i, c := range lines {
		in := ansi.Truncate(c.in, inW, "…")
		line := cell(c.name, nameW) + "  " + cell(c.value, valW) + "  " + in
		r := m.rows[i]
		switch {
		case i == m.sel:
			rows[i] = selRow.Render("▶ " + line)
		case r.set == nil:
			rows[i] = "  " + bold.Render(cell(c.name, nameW)) + "  " + dim.Render(cell(c.value, valW)+"  "+in)
		case r.set.By == nil || r.set.Off != "":
			rows[i] = dim.Render("  " + line)
		default:
			rows[i] = "  " + line
		}
	}
	room := max(h-len(out), 1)
	start := min(max(m.sel-room/2, 0), max(len(rows)-room, 0))
	return append(out, rows[start:min(start+room, len(rows))]...)
}

// summary sums up the settings of a closed group: their values when it holds
// at most three and no subgroup, else how many of them a level sets. in is
// the place that sets them all, or mixed when they differ.
func summary(n *node) (value, in string) {
	// A setting that does not apply here is left out.
	leaves := slices.DeleteFunc(n.leaves(), func(s config.Setting) bool { return s.Off != "" })
	var values []string
	set, small := 0, len(leaves) <= 3
	for i, s := range leaves {
		values = append(values, plain(s.Value))
		if s.Key.Type == config.TypeQueue {
			small = false
		}
		if s.By != nil {
			set++
		}
		if where := s.SetIn(); i == 0 {
			in = where
		} else if where != in {
			in = "mixed"
		}
	}
	for _, k := range n.kids {
		small = small && k.set != nil
	}
	if small {
		return strings.Join(values, " · "), in
	}
	return fmt.Sprintf("%d of %d set", set, len(leaves)), in
}

// plain writes a TOML list of strings as its items with commas between them,
// and an empty list as none. Other text stays as it is.
func plain(text string) string {
	if !strings.HasPrefix(text, "[") {
		return text
	}
	var v struct{ V []string }
	if _, err := toml.Decode("V = "+text, &v); err != nil {
		return text
	}
	if len(v.V) == 0 {
		return "none"
	}
	return strings.Join(v.V, ", ")
}

func (m Model) filterLine() string {
	if m.mode != modeFilter && m.filter.Value() == "" {
		return ""
	}
	return " " + m.filter.View()
}

func (m Model) repoList(h int) []string {
	out := []string{" " + m.repoFilter.View()}
	choices := m.repoChoices()
	start := min(max(m.repoSel-(h-1)/2, 0), max(len(choices)-(h-1), 0))
	for i := start; i < len(choices) && len(out) < h; i++ {
		r := choices[i]
		line := r
		if !m.file.SetUp(r) {
			line += dim.Render("  not set up")
		}
		if i == m.repoSel {
			out = append(out, selRow.Render("▶  "+r)+strings.TrimPrefix(line, r))
		} else {
			out = append(out, "   "+line)
		}
	}
	if len(choices) == 0 {
		out = append(out, dim.Render("   No Repo matches."))
	}
	return out
}

func (m Model) levelList() []string {
	verb := "Set " + m.edit.Label + " at which level?"
	if m.remove {
		verb = "Remove " + m.edit.Label + " from which level?"
	}
	out := []string{" " + bold.Render(verb)}
	for i, w := range m.levels {
		line := w.Name() + m.levelNote(w)
		if i == m.levelAt {
			out = append(out, selRow.Render("▶  "+line))
		} else {
			out = append(out, "   "+line)
		}
	}
	return out
}

// levelNote says what a save at the level does besides the key.
func (m Model) levelNote(w config.Where) string {
	switch {
	case m.remove:
		return ""
	case w.Level == config.LevelRepo && !m.file.SetUp(w.Table):
		return dim.Render("  not set up: the save writes its table")
	case w.Level == config.LevelOwner && !m.file.SetUp(w.Table):
		return dim.Render("  no table yet: the save writes it")
	case slices.ContainsFunc(m.edit.SetAt(), func(s config.Where) bool { return s.Level == w.Level }):
		return dim.Render("  replaces its value")
	}
	return ""
}

// detail describes the selected row. A group gives its doc, when it is a top
// group, and names the rows that it holds (PROD-CONFIG-014).
// A setting gives its doc, its value at each level with the one that
// applies, the key as the file writes it where enter sets it, and the
// restart that a change needs (PROD-CONFIG-012).
func (m Model) detail() []string {
	r, ok := m.selectedRow()
	if !ok {
		return nil
	}
	// The pane keeps the height of the tallest detail of the tab, up to a
	// third of the screen, so the tree does not jump as the selection moves
	// and keeps most of a short screen.
	tallest := 0
	for i := range m.all {
		tallest = max(tallest, len(m.detailOf(&node{set: &m.all[i]})))
	}
	out := m.detailOf(r.node)
	for len(out) < min(tallest, m.height/3) {
		out = append(out, "")
	}
	return out
}

func (m Model) detailOf(r *node) []string {
	if r.set == nil {
		var titles []string
		for _, k := range r.kids {
			titles = append(titles, k.title)
		}
		var doc []string
		if d := config.GroupDoc(r.id); d != "" {
			doc = m.wrap(lipgloss.NewStyle(), d)
		}
		return stack(bold.Render(" "+r.id), doc, m.wrap(dim, "Holds "+strings.Join(titles, " · ")))
	}
	s := *r.set
	crumbs := slices.Concat(m.crumbs(s), []string{s.Label})
	out := stack(bold.Render(" "+strings.Join(crumbs, " › ")), m.wrap(lipgloss.NewStyle(), s.Key.Doc))
	if s.Key.Type == config.TypeNote {
		return out
	}

	type level struct{ name, value string }
	def := s.Key.Default
	if s.By == nil && s.Value != def {
		def += " (" + s.Value + ")"
	}
	levels := []level{{config.BuiltIn, def}}
	applies := 0
	for _, l := range s.Layers {
		name, value := s.Place(l), "·"
		if l.Set {
			value, applies = plain(l.Value), len(levels)
		}
		levels = append(levels, level{name, value})
	}
	nameW, valW := 0, 0
	for _, l := range levels {
		nameW, valW = max(nameW, ansi.StringWidth(l.name)), max(valW, ansi.StringWidth(l.value))
	}
	valW = min(valW, max(m.width-nameW-18, 10))
	for i, l := range levels {
		line := fmt.Sprintf("   %-*s  %-*s", nameW, l.name, valW, ansi.Truncate(l.value, valW, "…"))
		if i == applies {
			out = append(out, good.Render(line+"  ◀ applies"))
		} else {
			out = append(out, dim.Render(strings.TrimRight(line, " ")))
		}
	}

	k := s.Key
	fileKey := "File key: " + s.FileKey(s.Levels()[len(s.Levels())-1]) + " · " + string(k.Type)
	if len(k.Values) > 0 {
		fileKey += " · " + strings.Join(k.Values, ", ")
	}
	return stack(out, m.wrap(dim, fileKey), dim.Render(" Applies after: "+k.Restart))
}

// statusLines are the editor, the status, and the restart that waits.
func (m Model) statusLines() []string {
	var out []string
	at := m.at.Name() + m.levelNote(m.at)
	switch m.mode {
	case modePick:
		var items []string
		for i, c := range m.choices {
			if i == m.choice {
				items = append(items, head.Render("["+c+"]"))
			} else {
				items = append(items, " "+c+" ")
			}
		}
		out = append(out, " Set "+m.edit.Label+" in "+at+": "+strings.Join(items, " "))
	case modeInput:
		hint := ""
		if m.edit.Key.Type == config.TypeList {
			hint = dim.Render("  items with commas between them")
		}
		out = append(out, " Set "+m.edit.Label+" in "+at+":"+hint, " > "+m.input.View())
	}
	switch {
	case m.status != "" && m.bad:
		out = append(out, m.wrap(bad, m.status)...)
	case m.status != "":
		out = append(out, m.wrap(good, m.status)...)
	}
	if r := m.waitsFor(); r != "" {
		out = append(out, dim.Render(" The change waits for "+r+"."))
	}
	return out
}

func (m Model) footer() []string {
	var keys string
	switch m.mode {
	case modeFilter:
		keys = "type to filter · enter keep · esc clear"
	case modeRepos:
		keys = "type to filter · ↑/↓ or tab move · enter pick · esc cancel"
	case modeLevels:
		keys = "j/k or tab move · enter pick · esc cancel"
	case modePick:
		keys = "←/→ or tab choose · enter save · esc cancel"
	case modeInput:
		keys = "enter save · esc cancel"
	case modeSaved:
		keys = "enter runs it · esc skips"
	case modeRunning:
		keys = "the restart runs"
	default:
		return []string{m.rowHints()}
	}
	return m.wrap(dim, keys)
}

// rowHints names the keys of the selected row, then the keys of every row.
// It drops hints from the end to fit the width, and it always keeps "? all
// keys" (PROD-CONFIG-017).
func (m Model) rowHints() string {
	hints := []string{"enter edit", "l set at level", "x remove", "← group", "/ filter"}
	switch r, ok := m.selectedRow(); {
	case ok && r.set == nil:
		hints = []string{"→ or enter open", "← close", "/ filter"}
	case ok && r.set.Off != "":
		hints = []string{"← group", "/ filter"}
	}
	hints = append(hints, "g/G first/last", "tab switch tab")
	if m.picksRepo() {
		hints = append(hints, "r pick Repo")
	}
	const last = "? all keys"
	line := " "
	for _, h := range append(hints, "ctrl+q quit") {
		next := line + h + " · "
		if ansi.StringWidth(next+last) > m.width {
			break
		}
		line = next
	}
	return dim.Render(line + last)
}
