package board

import (
	"cmp"
	"slices"
	"strings"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// This file holds the scope of the Board: the one Repo that the Task view
// shows, or the one Project that the Project view shows. The right and left
// arrows step it, and it lives for this run only (PROD-BOARD-034).

// scopeKeys maps the ID of each Task row and Issue row to its scope in view
// v: the Repo that its Repo column shows in the Task view, and its Project in
// the Project view. A Task with no Project of its own takes the Project of its
// Linear Issue, and a QA Task the Project of its build Task (PROD-BOARD-029).
// A row with no Repo or no Project maps to "".
func (m Model) scopeKeys(v view) map[string]string {
	keys := map[string]string{}
	if v == viewTask {
		for _, t := range m.tasks {
			keys[t.ID] = t.Repo
		}
		for _, r := range m.issues {
			keys[r.ID] = r.Repo
		}
		return keys
	}
	names := m.mine.projectNames()
	for _, t := range m.tasks {
		project := cmp.Or(t.Project, names[t.ID])
		// A QA Task's ID is QA- and its build Task's ID.
		if build, ok := strings.CutPrefix(t.ID, "QA-"); ok && t.Kind == lifecycle.KindQA {
			project = cmp.Or(project, names[build])
		}
		keys[t.ID] = project
	}
	for _, r := range m.issues {
		if r.lin != nil && r.lin.Project != nil {
			keys[r.ID] = r.lin.Project.Name
		}
	}
	return keys
}

// narrowToScope sets the scopes that the arrows step through: the scope of
// each row that shows, once, in name order. Then it keeps only the rows of
// the scope of the view that shows. A scope with no row stays set, and the
// Board then shows no row (PROD-BOARD-034).
func (m *Model) narrowToScope() {
	keys := m.scopeKeys(m.view)
	var names []string
	for _, t := range m.tasks {
		if m.listed(t.Group) && keys[t.ID] != "" {
			names = append(names, keys[t.ID])
		}
	}
	for _, r := range m.issues {
		if m.listed(r.Group) && keys[r.ID] != "" {
			names = append(names, keys[r.ID])
		}
	}
	slices.SortFunc(names, byName)
	m.scopes = slices.Compact(names)
	if s := m.scope[m.view]; s != "" {
		m.tasks = slices.DeleteFunc(m.tasks, func(t scheduler.TaskView) bool { return keys[t.ID] != s })
		m.issues = slices.DeleteFunc(m.issues, func(r issueRow) bool { return keys[r.ID] != s })
	}
}

// stepScope moves the scope of the view that shows d steps through all and
// then each scope, and wraps at the ends. A scope with no row steps as all
// does (PROD-BOARD-034).
func (m Model) stepScope(d int) Model {
	stops := append([]string{""}, m.scopes...)
	i := max(slices.Index(stops, m.scope[m.view]), 0)
	m.scope[m.view] = stops[(i+d+len(stops))%len(stops)]
	m.setBoard(m.board)
	return m
}
