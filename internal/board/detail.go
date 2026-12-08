package board

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/gclunies/lineup/internal/scheduler"
)

// showTask opens the detail pane on the Task row t with its ticket: the
// description of its Issue, or the request of an ad hoc Task (PROD-BOARD-012).
func (m Model) showTask(t scheduler.TaskView) (tea.Model, tea.Cmd) {
	facts := []string{t.Stage, t.Repo}
	if t.PRNumber > 0 {
		facts = append(facts, fmt.Sprintf("#%d", t.PRNumber))
	}
	facts = slices.DeleteFunc(facts, func(s string) bool { return s == "" })
	head := fmt.Sprintf(" %s  %s\n %s\n\n", bold.Render(t.ID), t.Title, strings.Join(facts, " · "))
	c, id := m.client, t.ID
	return m.openDetail(id, head, func(context.Context) (string, error) {
		var text string
		err := c.Do(scheduler.Request{Op: "ticket", Task: id}, &text)
		return text, err
	})
}

// openDetail opens the detail pane with head at the top, then reads the
// Markdown below it off the render path. key names the text to the renderer.
func (m Model) openDetail(key, head string, read func(context.Context) (string, error)) (tea.Model, tea.Cmd) {
	m.detail = true
	m.detailGen++
	m.vp.SetContent(head + dim.Render(" loading…"))
	m.vp.GotoTop()
	gen, md, width := m.detailGen, m.md, max(m.width-4, 20)
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		text, err := read(ctx)
		if err != nil {
			return detailMsg{gen: gen, text: head + bad.Render(" "+err.Error())}
		}
		lines := md.Lines(key, text, width)
		if len(lines) == 0 {
			return detailMsg{gen: gen, text: head + dim.Render(" no description")}
		}
		return detailMsg{gen: gen, text: head + " " + strings.Join(lines, "\n ")}
	}
}
