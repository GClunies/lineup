package board

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// keyLog wraps the Board, keeps the first key press and whether the Board
// returned a command for it, then quits.
type keyLog struct {
	Model
	key  string
	sent bool
}

func (k keyLog) Init() tea.Cmd { return nil }

func (k keyLog) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	t, cmd := k.Model.Update(msg)
	k.Model = t.(Model)
	if key, ok := msg.(tea.KeyPressMsg); ok {
		k.key, k.sent = key.String(), cmd != nil
		return k, tea.Quit
	}
	return k, cmd
}

// Rex sends shift+enter as a Kitty keyboard code, or as a modifyOtherKeys
// code when the program has not turned the Kitty protocol on. The Board reads
// each one as shift+enter, not enter. On a Task that does not need the user,
// shift+enter goes to the Worker, so the screen stays and the Board sends a
// command. enter would open the detail pane.
func TestTheBoardReadsShiftEnterAsItsOwnKey(t *testing.T) {
	for name, seq := range map[string]string{"kitty": "\x1b[13;2u", "modifyOtherKeys": "\x1b[27;2;13~"} {
		t.Run(name, func(t *testing.T) {
			f := &fakeClient{}
			m := newModel(f, fixture())
			m.sel = "ENG-601"
			before := m.View().Content
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			p := tea.NewProgram(keyLog{Model: m}, tea.WithContext(ctx), tea.WithInput(strings.NewReader(seq)),
				tea.WithOutput(io.Discard), tea.WithWindowSize(m.width, m.height))
			out, err := p.Run()
			if err != nil {
				t.Fatal(err)
			}
			got := out.(keyLog)
			if got.key != "shift+enter" {
				t.Fatalf("the Board read %q, want shift+enter", got.key)
			}
			if got.View().Content != before || !got.sent {
				t.Fatal("shift+enter changed the screen or sent no command")
			}
		})
	}
}
