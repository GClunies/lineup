package rex

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func newTestSession(t *testing.T) (*Client, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test")
	}
	if _, err := exec.LookPath("rex"); err != nil {
		t.Skip("rex not on PATH")
	}
	c := &Client{}
	label := fmt.Sprintf("lineup-test-%d", time.Now().UnixNano())
	id, err := c.EnsureSession(context.Background(), label)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.DestroySession(context.Background(), id); err != nil {
			t.Errorf("destroy session: %v", err)
		}
	})
	return c, id
}

// subscribe starts the event stream and waits until Rex delivers events, so
// that later events are not missed.
func subscribe(t *testing.T, c *Client) (<-chan Event, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ch, err := c.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	return ch, cancel
}

func waitFor(t *testing.T, ch <-chan Event, d time.Duration, match func(Event) bool) Event {
	t.Helper()
	timeout := time.After(d)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("event stream closed")
			}
			if match(ev) {
				return ev
			}
		case <-timeout:
			t.Fatal("timed out waiting for event")
		}
	}
}

func TestChildExitedThenBlockClosed(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()

	view, err := c.View(ctx, sess)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Windows) != 0 {
		t.Fatalf("new session has windows %+v, want none", view.Windows)
	}

	ch, _ := subscribe(t, c)
	w, err := c.NewWindow(ctx, sess, "exit3", "", nil, []string{"sh", "-c", "sleep 2; exit 3"}, false)
	if err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, ch, 15*time.Second, func(e Event) bool { return e.Kind == ChildExited && e.BlockID == w.BlockID })
	if ev.ExitCode != 3 || ev.SessionID != sess {
		t.Fatalf("got %+v, want exit code 3 in %s", ev, sess)
	}
	waitFor(t, ch, 15*time.Second, func(e Event) bool { return e.Kind == BlockClosed && e.BlockID == w.BlockID })
	waitFor(t, ch, 15*time.Second, func(e Event) bool { return e.Kind == WindowClosed && e.WindowID == w.WindowID })
}

func TestNewWindowEnvCwdAndClose(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// The child waits for gate, so View runs before Rex closes the window at the exit.
	ch, _ := subscribe(t, c)
	env := map[string]string{"LINEUP_CODE": "5"}
	gate := filepath.Join(t.TempDir(), "go")
	script := `while [ ! -e "$2" ]; do sleep 0.05; done; test "$(pwd -P)" = "$1" && exit $LINEUP_CODE; exit 9`
	w, err := c.NewWindow(ctx, sess, "env", dir, env, []string{"sh", "-c", script, "sh", dir, gate}, false)
	if err != nil {
		t.Fatal(err)
	}

	view, err := c.View(ctx, sess)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Windows) != 1 || view.Windows[0].Label != "env" || view.Windows[0].BlockIDs[0] != w.BlockID {
		t.Fatalf("view %+v does not hold window env with block %s", view, w.BlockID)
	}

	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, ch, 15*time.Second, func(e Event) bool { return e.Kind == ChildExited && e.BlockID == w.BlockID })
	if ev.ExitCode != 5 {
		t.Fatalf("exit code %d, want 5 from env LINEUP_CODE", ev.ExitCode)
	}

	if err := c.CloseWindow(ctx, sess, w.WindowID); err != nil {
		t.Fatal(err)
	}
	if err := c.CloseWindow(ctx, sess, w.WindowID); err != nil {
		t.Fatalf("second close: %v", err)
	}
	ss, err := c.Sessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range ss {
		found = found || s.ID == sess
	}
	if !found {
		t.Fatal("session missing from Sessions")
	}
}

// New tabs open in order at the end of the session. A tab moves first or
// right after another tab, and takes a new label. A label keeps a leading
// zero-width space and the spaces after it, though Rex trims a leading space.
// A tab that closed is no error.
func TestMoveWindowAndRenameWindowArrangeTheTabs(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()
	var ids []string
	for _, label := range []string{"a", "b", "\u200b  └ c"} {
		w, err := c.NewWindow(ctx, sess, label, "", nil, []string{"sleep", "30"}, false)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, w.WindowID)
	}
	labels := func() []string {
		t.Helper()
		v, err := c.View(ctx, sess)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, w := range v.Windows {
			out = append(out, w.Label)
		}
		return out
	}
	if got, want := labels(), []string{"a", "b", "\u200b  └ c"}; !slices.Equal(got, want) {
		t.Fatalf("new tabs %q, want %q", got, want)
	}
	if err := c.MoveWindow(ctx, sess, ids[2], ""); err != nil {
		t.Fatal(err)
	}
	if err := c.MoveWindow(ctx, sess, ids[0], ids[2]); err != nil {
		t.Fatal(err)
	}
	if err := c.RenameWindow(ctx, sess, ids[1], "│ └ b"); err != nil {
		t.Fatal(err)
	}
	if got, want := labels(), []string{"\u200b  └ c", "a", "│ └ b"}; !slices.Equal(got, want) {
		t.Fatalf("tabs %q, want %q", got, want)
	}
	if err := c.CloseWindow(ctx, sess, ids[1]); err != nil {
		t.Fatal(err)
	}
	if err := c.MoveWindow(ctx, sess, ids[1], ""); err != nil {
		t.Fatalf("move of a closed tab: %v", err)
	}
	if err := c.RenameWindow(ctx, sess, ids[1], "b"); err != nil {
		t.Fatalf("rename of a closed tab: %v", err)
	}
}

func TestMoveWindowToTakesTheTabToAnotherSessionWithItsBlockRunning(t *testing.T) {
	c, from := newTestSession(t)
	_, to := newTestSession(t)
	ctx := context.Background()
	w, err := c.NewWindow(ctx, from, "task", "", nil, []string{"sleep", "30"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.MoveWindowTo(ctx, from, w.WindowID, to); err != nil {
		t.Fatal(err)
	}
	holds := func(session string) (label string, block bool) {
		t.Helper()
		v, err := c.View(ctx, session)
		if err != nil {
			t.Fatal(err)
		}
		for _, win := range v.Windows {
			if win.ID == w.WindowID {
				return win.Label, slices.Contains(win.BlockIDs, w.BlockID)
			}
		}
		return "", false
	}
	if label, block := holds(to); label != "task" || !block {
		t.Fatalf("the session %s holds the tab %q with its block %v, want the tab task with its block", to, label, block)
	}
	if label, _ := holds(from); label != "" {
		t.Fatalf("the session %s still holds the moved tab", from)
	}
}

func TestSplitRunsBesideItsAnchor(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ch, _ := subscribe(t, c)
	w, err := c.NewWindow(ctx, sess, "anchor", "", nil, []string{"sleep", "30"}, false)
	if err != nil {
		t.Fatal(err)
	}
	split, err := c.Split(ctx, sess, w.BlockID, dir, []string{"sh", "-c", `test "$(pwd -P)" = "$1"`, "sh", dir})
	if err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, ch, 15*time.Second, func(e Event) bool { return e.Kind == ChildExited && e.BlockID == split })
	if ev.ExitCode != 0 {
		t.Fatalf("exit code %d, want 0 from the split's folder", ev.ExitCode)
	}
	waitFor(t, ch, 15*time.Second, func(e Event) bool { return e.Kind == BlockClosed && e.BlockID == split })
	view, err := c.View(ctx, sess)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Windows) != 1 || len(view.Windows[0].BlockIDs) != 1 || view.Windows[0].BlockIDs[0] != w.BlockID {
		t.Fatalf("view %+v, want the window with its anchor block %s only", view, w.BlockID)
	}
}

// A split keeps its window open after the anchor block closes.
func TestAWindowOutlivesItsAnchorWhileASplitRuns(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()
	ch, _ := subscribe(t, c)
	w, err := c.NewWindow(ctx, sess, "anchor", "", nil, []string{"sleep", "2"}, false)
	if err != nil {
		t.Fatal(err)
	}
	split, err := c.Split(ctx, sess, w.BlockID, "", []string{"sleep", "30"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, ch, 15*time.Second, func(e Event) bool { return e.Kind == BlockClosed && e.BlockID == w.BlockID })
	view, err := c.View(ctx, sess)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Windows) != 1 || !slices.Equal(view.Windows[0].BlockIDs, []string{split}) || !slices.Equal(view.Windows[0].Labels, []string{"side"}) {
		t.Fatalf("view %+v, want the window with the split %s only, labeled side", view, split)
	}
	if p, err := c.Foreground(ctx, sess, split); err != nil || p.Name != "sleep" || p.PID == 0 {
		t.Fatalf("Foreground = %+v, %v, want sleep and its process ID", p, err)
	}
}

func TestWindowOfFindsTheTabOfEachBlock(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()
	w, err := c.NewWindow(ctx, sess, "anchor", "", nil, []string{"sleep", "30"}, false)
	if err != nil {
		t.Fatal(err)
	}
	split, err := c.Split(ctx, sess, w.BlockID, "", []string{"sleep", "30"})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{w.BlockID, split} {
		if got, err := c.WindowOf(ctx, b); err != nil || got != w.WindowID {
			t.Errorf("WindowOf(%s) = %q, %v, want %s", b, got, err, w.WindowID)
		}
	}
	if _, err := c.WindowOf(ctx, "block:00000000-0000-7000-8000-000000000000"); !IsNotFound(err) {
		t.Errorf("WindowOf of a missing block: err %v, want a missing target", err)
	}
}

func TestANewBlockTakesThePlaceOfAKeptBlock(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ch, _ := subscribe(t, c)
	w, err := c.NewWindow(ctx, sess, "setup", "", nil, []string{"sh", "-c", "sleep 1.5"}, true)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, ch, 15*time.Second, func(e Event) bool { return e.Kind == ChildExited && e.BlockID == w.BlockID })
	if code, exited, err := c.LastExit(ctx, sess, w.BlockID); err != nil || !exited || code != 0 {
		t.Fatalf("LastExit = %d, %v, %v, want 0 after the exit", code, exited, err)
	}

	gate := filepath.Join(t.TempDir(), "go")
	script := `while [ ! -e "$2" ]; do sleep 0.05; done; test "$(pwd -P)" = "$1" && exit $LINEUP_CODE; exit 9`
	block, err := c.NewBlock(ctx, sess, w.BlockID, dir, map[string]string{"LINEUP_CODE": "5"}, []string{"sh", "-c", script, "sh", dir, gate})
	if err != nil {
		t.Fatal(err)
	}
	if _, exited, err := c.LastExit(ctx, sess, block); err != nil || exited {
		t.Fatalf("LastExit = %v, %v, want a running block", exited, err)
	}
	if err := c.CloseBlock(ctx, sess, w.BlockID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ch, 15*time.Second, func(e Event) bool { return e.Kind == BlockClosed && e.BlockID == w.BlockID })
	view, err := c.View(ctx, sess)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Windows) != 1 || view.Windows[0].ID != w.WindowID || view.Windows[0].Label != "setup" || !slices.Equal(view.Windows[0].BlockIDs, []string{block}) {
		t.Fatalf("view %+v, want window %s labeled setup with the new block %s only", view, w.WindowID, block)
	}
	if err := c.CloseBlock(ctx, sess, w.BlockID); err != nil {
		t.Fatalf("second close: %v", err)
	}

	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, ch, 15*time.Second, func(e Event) bool { return e.Kind == ChildExited && e.BlockID == block })
	if ev.ExitCode != 5 {
		t.Fatalf("exit code %d, want 5 from env LINEUP_CODE in the new block's folder", ev.ExitCode)
	}
}

func TestDestroySessionIsIdempotent(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()
	if err := c.DestroySession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := c.DestroySession(ctx, sess); err != nil {
		t.Fatalf("second destroy: %v", err)
	}
}

// TestClaudeProgramStatus runs the real claude CLI, which costs tokens. It
// needs LINEUP_INTEGRATION=1 and LINEUP_TRUSTED_DIR, a folder that the profile in
// CLAUDE_CONFIG_DIR already trusts. A throwaway profile cannot authenticate.
func TestClaudeProgramStatus(t *testing.T) {
	if os.Getenv("LINEUP_INTEGRATION") != "1" {
		t.Skip("set LINEUP_INTEGRATION=1 to run claude")
	}
	dir, profile := os.Getenv("LINEUP_TRUSTED_DIR"), os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" || profile == "" {
		t.Skip("set LINEUP_TRUSTED_DIR and CLAUDE_CONFIG_DIR")
	}
	c, sess := newTestSession(t)
	ctx := context.Background()
	ch, _ := subscribe(t, c)

	claude := os.ExpandEnv("$HOME/.local/bin/claude")
	w, err := c.NewWindow(ctx, sess, "claude", dir,
		map[string]string{"CLAUDE_CONFIG_DIR": profile},
		[]string{claude, "--model", "haiku", "--permission-mode", "default"}, false)
	if err != nil {
		t.Fatal(err)
	}
	isStatus := func(state string) func(Event) bool {
		return func(e Event) bool {
			return e.Kind == ProgramStatusChanged && e.BlockID == w.BlockID && e.Status.State == state
		}
	}
	waitFor(t, ch, 45*time.Second, isStatus("idle"))

	if err := c.Type(ctx, sess, w.BlockID, "reply with the single word ok"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ch, 45*time.Second, isStatus("working"))
	waitFor(t, ch, 60*time.Second, isStatus("done"))

	if err := c.Type(ctx, sess, w.BlockID, "run the command: touch x"); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, ch, 60*time.Second, isStatus("blocked"))
	if ev.Status.Kind != "permission" || !strings.Contains(ev.Status.Msg, "touch x") {
		t.Fatalf("blocked event %+v, want kind permission naming the command", ev.Status)
	}

	rs, err := c.ProgramStatus(ctx, sess, w.BlockID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || rs[0].State != "blocked" || rs[0].Kind != "permission" {
		t.Fatalf("ProgramStatus %+v, want one blocked/permission record", rs)
	}
	screen, err := c.Capture(ctx, sess, w.BlockID)
	if err != nil || !strings.Contains(screen, "Do you want to proceed?") {
		t.Fatalf("Capture err=%v, screen lacks the permission prompt:\n%s", err, screen)
	}
	if err := c.Focus(ctx, sess, w.BlockID); err != nil {
		t.Fatalf("focus: %v", err)
	}
}

func TestIdleShellTellsAPlainTabFromAProgram(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()
	shell, err := c.NewWindow(ctx, sess, "shell", "", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	program, err := c.NewWindow(ctx, sess, "sleep", "", nil, []string{"sleep", "60"}, false)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		idle, err := c.IdleShell(ctx, sess, shell.BlockID)
		if err == nil && idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the plain tab: IdleShell = %v, %v, want true", idle, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if idle, err := c.IdleShell(ctx, sess, program.BlockID); err != nil || idle {
		t.Fatalf("the program's tab: IdleShell = %v, %v, want false", idle, err)
	}
}

// floating is a floating layer of a window, as session.view shows it.
type floating struct {
	ID     string
	Bounds [4]float64
	Labels []string // the label of each block
}

// floatingLayers lists the floating layers of the window, and names the
// window's focused block.
func floatingLayers(t *testing.T, c *Client, sess, window string) ([]floating, string) {
	t.Helper()
	out, err := c.run(context.Background(), "api", "call", "-s", sess, "session.view")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Windows []struct {
			ID      string `json:"window_id"`
			Focused string `json:"focused_block_id"`
			Layers  []struct {
				ID     string     `json:"layer_id"`
				Kind   string     `json:"kind"`
				Bounds [4]float64 `json:"bounds"`
				Blocks []struct {
					Label string `json:"label"`
				} `json:"blocks"`
			} `json:"layers"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	for _, w := range v.Windows {
		if w.ID != window {
			continue
		}
		var ls []floating
		for _, l := range w.Layers {
			if l.Kind != "floating" {
				continue
			}
			f := floating{ID: l.ID, Bounds: l.Bounds}
			for _, b := range l.Blocks {
				f.Labels = append(f.Labels, b.Label)
			}
			ls = append(ls, f)
		}
		return ls, w.Focused
	}
	t.Fatalf("session.view has no window %s:\n%s", window, out)
	return nil, ""
}

// A layer opens over the tab without the focus, and its block runs the
// command with each argument as given. A close removes it, and a close of
// the gone layer is no error.
func TestALayerOpensOverTheTabAndCloses(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()
	w, err := c.NewWindow(ctx, sess, "anchor", "", nil, []string{"sleep", "30"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if s, win, err := c.BlockPlace(ctx, w.BlockID); err != nil || s != sess || win != w.WindowID {
		t.Fatalf("BlockPlace = %q, %q, %v, want %s and %s", s, win, err, sess, w.WindowID)
	}
	mark := filepath.Join(t.TempDir(), "arg")
	bounds := [4]float64{0, 0, 1, 0.7}
	layer, err := c.NewLayer(ctx, sess, w.WindowID, bounds, "preview", []string{"sh", "-c", `printf %s "$1" > "$2"; sleep 30`, "sh", "two words; $HOME", mark})
	if err != nil {
		t.Fatal(err)
	}
	ls, focused := floatingLayers(t, c, sess, w.WindowID)
	if len(ls) != 1 || ls[0].ID != layer || ls[0].Bounds != bounds || !slices.Equal(ls[0].Labels, []string{"preview"}) {
		t.Fatalf("floating layers %+v, want one layer %s at %v with one block labeled preview", ls, layer, bounds)
	}
	if focused != w.BlockID {
		t.Errorf("the layer took the focus: the window focuses %s, want %s", focused, w.BlockID)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, _ := os.ReadFile(mark)
		if string(got) == "two words; $HOME" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the layer's command wrote %q, want the argument as given", got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := c.CloseLayer(ctx, sess, layer); err != nil {
		t.Fatal(err)
	}
	if ls, _ := floatingLayers(t, c, sess, w.WindowID); len(ls) != 0 {
		t.Fatalf("floating layers %+v after the close, want none", ls)
	}
	if err := c.CloseLayer(ctx, sess, layer); err != nil {
		t.Fatalf("a close of the gone layer: %v, want no error", err)
	}
}

// Rex drops a layer whose only block's command exits with code 0. The
// preview relies on it to go away when the Board is gone.
func TestALayerClosesWhenItsCommandExits(t *testing.T) {
	c, sess := newTestSession(t)
	ctx := context.Background()
	w, err := c.NewWindow(ctx, sess, "anchor", "", nil, []string{"sleep", "30"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.NewLayer(ctx, sess, w.WindowID, [4]float64{0, 0, 1, 0.7}, "preview", []string{"true"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		ls, _ := floatingLayers(t, c, sess, w.WindowID)
		if len(ls) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("floating layers %+v after the command exited, want none", ls)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
