// Package rex wraps the rex CLI, for a Rex server at API revision 7 or
// later. Every call runs rex as a subprocess with exec and never through a
// shell.
package rex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// A Client runs the rex CLI.
type Client struct {
	// Bin is the rex binary to run. An empty Bin runs rex from the PATH.
	Bin string
}

// A Session is one session of the Rex server.
type Session struct{ ID, Label string }

// A Window is a tab that NewWindow opened: its session, its ID, and the ID
// of the block that runs its command.
type Window struct{ SessionID, WindowID, BlockID string }

// A WindowView is one tab of a SessionView, with the blocks of all its
// layers.
type WindowView struct {
	ID, Label string
	BlockIDs  []string
	// Labels holds the label of each block in BlockIDs, such as side or shell.
	Labels []string
}

// A SessionView is one session as View reads it, with its tabs.
type SessionView struct {
	ID, Label string
	Windows   []WindowView
}

// A StatusRecord is an OSC 7501 program status record of a block. State is
// the program's state, such as working, idle, or blocked. Kind says what a
// blocked program waits for, such as permission or question. Msg is the
// program's message.
type StatusRecord struct {
	State string `json:"state"`
	Kind  string `json:"kind"`
	Msg   string `json:"msg"`
}

func (c *Client) bin() string {
	if c.Bin == "" {
		return "rex"
	}
	return c.Bin
}

func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.bin(), args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("rex %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

var targetNotFound = regexp.MustCompile(`target "[^"]*" not found`)

// IsNotFound reports whether err says that a rex target is missing. A missing
// rex binary or a down server is not a missing target.
func IsNotFound(err error) bool {
	return err != nil && targetNotFound.MatchString(err.Error())
}

// Sessions lists the sessions of the Rex server.
func (c *Client) Sessions(ctx context.Context) ([]Session, error) {
	out, err := c.run(ctx, "session", "ls", "--json")
	if err != nil {
		return nil, err
	}
	var v struct {
		Sessions []struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, err
	}
	var ss []Session
	for _, s := range v.Sessions {
		ss = append(ss, Session{ID: s.ID, Label: s.Label})
	}
	return ss, nil
}

// sessionMu keeps two Task setups for one Repo from both missing the session
// and both creating it.
var sessionMu sync.Mutex

// EnsureSession returns the session with label. A new session starts with a
// shell window, which this call closes so that the session holds only Task tabs.
func (c *Client) EnsureSession(ctx context.Context, label string) (string, error) {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	ss, err := c.Sessions(ctx)
	if err != nil {
		return "", err
	}
	for _, s := range ss {
		if s.Label == label {
			return s.ID, nil
		}
	}
	out, err := c.run(ctx, "session", "new", label, "--json")
	if err != nil {
		return "", err
	}
	var v struct {
		ID      string `json:"session_id"`
		Windows []struct {
			ID string `json:"window_id"`
		} `json:"initial_windows"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return "", err
	}
	for _, w := range v.Windows {
		if err := c.CloseWindow(ctx, v.ID, w.ID); err != nil {
			return "", err
		}
	}
	return v.ID, nil
}

// RenameSession gives the session the label, unless another session has it.
// Rex lets two sessions share a label, and EnsureSession would then find
// either one. A missing session is no error.
func (c *Client) RenameSession(ctx context.Context, session, label string) error {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	ss, err := c.Sessions(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(ss, func(s Session) bool { return s.Label == label }) ||
		!slices.ContainsFunc(ss, func(s Session) bool { return s.ID == session }) {
		return nil
	}
	_, err = c.run(ctx, "session", "rename", session, label)
	return err
}

// NewWindow opens a tab that runs argv. With keep, the tab stays open after
// argv exits, so another block can take its place.
func (c *Client) NewWindow(ctx context.Context, session, label, cwd string, env map[string]string, argv []string, keep bool) (Window, error) {
	args := []string{"window", "new", "-s", session, label, "--focus=false", "--json"}
	if keep {
		args = append(args, "--keep-open")
	}
	if cwd != "" {
		args = append(args, "-c", cwd)
	}
	out, err := c.run(ctx, append(append(args, "--"), withEnv(env, argv)...)...)
	if err != nil {
		return Window{}, err
	}
	var v struct {
		WindowID string   `json:"window_id"`
		BlockIDs []string `json:"block_ids"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return Window{}, err
	}
	if len(v.BlockIDs) == 0 {
		return Window{}, errors.New("rex window new returned no block")
	}
	return Window{SessionID: session, WindowID: v.WindowID, BlockID: v.BlockIDs[0]}, nil
}

// withEnv sets env for argv. Rex starts argv through a login shell that runs no
// direnv, so env is set by prefixing argv with env K=V.
func withEnv(env map[string]string, argv []string) []string {
	if len(env) == 0 {
		return argv
	}
	out := []string{"env"}
	for _, k := range slices.Sorted(maps.Keys(env)) {
		out = append(out, k+"="+env[k])
	}
	return append(out, argv...)
}

// Split opens argv in a new block labeled side to the right of block, with
// half of the tab, and keeps the focus where it is. It returns the new
// block's ID.
func (c *Client) Split(ctx context.Context, session, block, cwd string, argv []string) (string, error) {
	return c.split(ctx, session, block, cwd, "side", nil, argv)
}

// NewBlock opens argv in a new block of block's tab, as Split does. The new
// block gets the label of a new tab's block.
func (c *Client) NewBlock(ctx context.Context, session, block, cwd string, env map[string]string, argv []string) (string, error) {
	return c.split(ctx, session, block, cwd, "", env, argv)
}

func (c *Client) split(ctx context.Context, session, block, cwd, label string, env map[string]string, argv []string) (string, error) {
	args := []string{"split", "-s", session, "-b", block, "--split", "right", "--ratio", "50", "--focus=false", "--json"}
	if label != "" {
		args = append(args, "--label", label)
	}
	if cwd != "" {
		args = append(args, "-c", cwd)
	}
	out, err := c.run(ctx, append(append(args, "--"), withEnv(env, argv)...)...)
	if err != nil {
		return "", err
	}
	var v struct {
		BlockIDs []string `json:"block_ids"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return "", err
	}
	if len(v.BlockIDs) == 0 {
		return "", errors.New("rex split returned no block")
	}
	return v.BlockIDs[0], nil
}

// CloseBlock closes one block. Its tab stays while it holds another block.
func (c *Client) CloseBlock(ctx context.Context, session, block string) error {
	_, err := c.run(ctx, "block", "close", "-s", session, block)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// CloseWindow closes the tab and its blocks. A missing tab is no error.
func (c *Client) CloseWindow(ctx context.Context, session, windowID string) error {
	_, err := c.run(ctx, "window", "close", "-s", session, windowID)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// RenameWindow gives the tab the label. A missing tab is no error.
func (c *Client) RenameWindow(ctx context.Context, session, window, label string) error {
	_, err := c.run(ctx, "window", "rename", "-s", session, window, label)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// MoveWindow moves the tab right after the tab after, or first when after is
// "". A missing tab is no error.
func (c *Client) MoveWindow(ctx context.Context, session, window, after string) error {
	place := []string{"--index", "1"}
	if after != "" {
		place = []string{"--after", after}
	}
	_, err := c.run(ctx, append([]string{"window", "move", "-s", session, window}, place...)...)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// MoveWindowTo moves the tab to the end of the session to, and its blocks
// keep running.
func (c *Client) MoveWindowTo(ctx context.Context, session, window, to string) error {
	_, err := c.run(ctx, "window", "move", "-s", session, window, "--to", to)
	return err
}

// DestroySession kills the session and its tabs. A missing session is no
// error.
func (c *Client) DestroySession(ctx context.Context, session string) error {
	_, err := c.run(ctx, "session", "kill", session)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// View reads the tabs of the session and the blocks of each tab.
func (c *Client) View(ctx context.Context, session string) (SessionView, error) {
	out, err := c.run(ctx, "session", "inspect", "--json", session)
	if err != nil {
		return SessionView{}, err
	}
	var v struct {
		ID      string `json:"session_id"`
		Label   string `json:"label"`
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
		return SessionView{}, err
	}
	sv := SessionView{ID: v.ID, Label: v.Label}
	for _, w := range v.Windows {
		wv := WindowView{ID: w.ID, Label: w.Label}
		for _, l := range w.Layers {
			for _, b := range l.Blocks {
				wv.BlockIDs = append(wv.BlockIDs, b.ID)
				wv.Labels = append(wv.Labels, b.Label)
			}
		}
		sv.Windows = append(sv.Windows, wv)
	}
	return sv, nil
}

// WindowOf returns the window that holds the block.
func (c *Client) WindowOf(ctx context.Context, block string) (string, error) {
	_, window, err := c.BlockPlace(ctx, block)
	return window, err
}

// BlockPlace returns the session and the window that hold the block. The
// caller knows no session, so the block ID is also the -s value
// (ARCH-REX-001).
func (c *Client) BlockPlace(ctx context.Context, block string) (session, window string, err error) {
	out, err := c.run(ctx, "block", "inspect", "-s", block, block, "--json")
	if err != nil {
		return "", "", err
	}
	var v struct {
		SessionID string `json:"session_id"`
		Block     struct {
			WindowID string `json:"window_id"`
		} `json:"block"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return "", "", err
	}
	return v.SessionID, v.Block.WindowID, nil
}

// NewLayer opens a floating layer over the window at bounds, as [x, y, w, h]
// fractions of the window. The layer holds one block with the label, which
// runs argv with no shell. The focus stays where it is. Rex closes the
// layer when argv exits, also at once, because no exit counts as quick.
func (c *Client) NewLayer(ctx context.Context, session, window string, bounds [4]float64, label string, argv []string) (string, error) {
	in, err := json.Marshal(map[string]any{
		"session_id": session, "window_id": window, "bounds": bounds, "focus": false,
		"layout": map[string]any{"block": map[string]any{
			"flavor": "com.superlogical.terminal.shell", "label": label,
			"options": map[string]any{"shell": "none", "command": argv,
				"exit": map[string]any{"on_completion": true, "quick_exit_threshold_ms": 0}},
		}},
	})
	if err != nil {
		return "", err
	}
	out, err := c.run(ctx, "api", "call", "-s", session, "session.new_layer", string(in))
	if err != nil {
		return "", err
	}
	var v struct {
		LayerID string `json:"layer_id"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return "", err
	}
	if v.LayerID == "" {
		return "", errors.New("rex session.new_layer returned no layer")
	}
	return v.LayerID, nil
}

// CloseLayer closes a floating layer and its blocks. A layer or a session
// that is gone is no error.
func (c *Client) CloseLayer(ctx context.Context, session, layer string) error {
	in, err := json.Marshal(map[string]string{"session_id": session, "layer_id": layer})
	if err != nil {
		return err
	}
	_, err = c.run(ctx, "api", "call", "-s", session, "session.close_layer", string(in))
	if IsNotFound(err) || err != nil && strings.Contains(err.Error(), "code=not_found") {
		return nil
	}
	return err
}

// ProgramStatus returns the program status records of the block.
func (c *Client) ProgramStatus(ctx context.Context, session, block string) ([]StatusRecord, error) {
	out, err := c.run(ctx, "block", "call", "-s", session, "-b", block, "program_status")
	if err != nil {
		return nil, err
	}
	var v struct {
		Records []StatusRecord `json:"records"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, err
	}
	return v.Records, nil
}

// loginShell is the program that Rex starts in a plain tab on macOS.
const loginShell = "/usr/bin/login"

// IdleShell reports whether a block holds only the login shell of a plain tab,
// with no program in its foreground. Rex restores every block that way after a
// restart, so a program that lineup started there no longer runs.
func (c *Client) IdleShell(ctx context.Context, session, block string) (bool, error) {
	out, err := c.run(ctx, "block", "call", "-s", session, "-b", block, "process")
	if err != nil {
		return false, err
	}
	return idleShell(out)
}

// idleShell reads the record of the process method. Ancestors lists the
// foreground program's parents up to the block's own child, so the shell
// itself in the foreground has one ancestor, the login shell.
func idleShell(out []byte) (bool, error) {
	var v struct {
		Child struct {
			Path string `json:"path"`
		} `json:"child"`
		Ancestors []json.RawMessage `json:"ancestors"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return false, err
	}
	return v.Child.Path == loginShell && len(v.Ancestors) <= 1, nil
}

// Process is the program in a block's foreground: its name, such as hunk, and
// its process ID.
type Process struct {
	Name string
	PID  int
}

// Foreground returns the program in a block's foreground, or the zero Process
// in a kept block whose command exited.
func (c *Client) Foreground(ctx context.Context, session, block string) (Process, error) {
	out, err := c.run(ctx, "block", "call", "-s", session, "-b", block, "process")
	if err != nil {
		return Process{}, err
	}
	return foreground(out)
}

// foreground reads the record of the process method. A program that the user
// typed in a plain tab's shell is in the foreground too.
func foreground(out []byte) (Process, error) {
	var v struct {
		Foreground struct {
			Name string `json:"name"`
			PID  int    `json:"pid"`
		} `json:"foreground"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return Process{}, err
	}
	return Process(v.Foreground), nil
}

// LastExit returns the exit code of a block's command after it exits in a block
// that Rex keeps open. exited is false while a program runs in the block.
func (c *Client) LastExit(ctx context.Context, session, block string) (code int, exited bool, err error) {
	out, err := c.run(ctx, "block", "call", "-s", session, "-b", block, "process")
	if err != nil {
		return 0, false, err
	}
	return lastExit(out)
}

// lastExit reads the record of the process method. A kept block whose command
// exited has a last exit and no child.
func lastExit(out []byte) (int, bool, error) {
	var v struct {
		LastExit *struct {
			ExitCode int `json:"exit_code"`
		} `json:"last_exit"`
		Child *struct{} `json:"child"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return 0, false, err
	}
	if v.LastExit == nil || v.Child != nil {
		return 0, false, nil
	}
	return v.LastExit.ExitCode, true, nil
}

// Type writes each part to the block, then presses Enter. Claude reads text and
// Enter in one write as a paste, so a short pause follows each write. After a
// failure, Type clears the input box, so a retry does not append to a half-typed
// prompt.
func (c *Client) Type(ctx context.Context, session, block string, parts ...string) error {
	err := c.typeParts(ctx, session, block, append(parts, "\r"))
	if err != nil {
		c.clearInput(ctx, session, block, parts)
	}
	return err
}

func (c *Client) typeParts(ctx context.Context, session, block string, parts []string) error {
	for _, part := range parts {
		if err := c.write(ctx, session, block, part); err != nil {
			return err
		}
		select {
		case <-time.After(150 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Claude's Ctrl+U deletes the cursor's line, then the line break before it, so
// each line of parts needs two presses.
func (c *Client) clearInput(ctx context.Context, session, block string, parts []string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for range 2 * (1 + strings.Count(strings.Join(parts, ""), "\n")) {
		if c.write(ctx, session, block, "\x15") != nil {
			return
		}
	}
}

func (c *Client) write(ctx context.Context, session, block, data string) error {
	args, err := json.Marshal(map[string]string{"data": data})
	if err != nil {
		return err
	}
	_, err = c.run(ctx, "block", "call", "-s", session, "-b", block, "write", string(args))
	return err
}

// Capture returns the screen and the scrollback of the block as plain text.
func (c *Client) Capture(ctx context.Context, session, block string) (string, error) {
	out, err := c.run(ctx, "capture", "-s", session, "-b", block)
	return string(out), err
}

// Focus makes the block the focused block of its session.
func (c *Client) Focus(ctx context.Context, session, block string) error {
	_, err := c.run(ctx, "focus", "-s", session, block)
	return err
}

// Show makes the Rex app display the window. Focus changes only the session's
// own focus, which the app shows only while it displays that session. The app
// takes actions only with Remote Control on in its settings.
func (c *Client) Show(ctx context.Context, session, window string) error {
	_, err := c.run(ctx, "do", "session.select", "session_id="+session, "window_id="+window)
	return err
}

// ServerInstance returns the id of the running Rex server. It changes when
// the server restarts, and then every Worker is gone.
func (c *Client) ServerInstance(ctx context.Context) (string, error) {
	out, err := c.run(ctx, "server", "status", "--json")
	if err != nil {
		return "", err
	}
	var v struct {
		ID string `json:"instance_id"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return "", err
	}
	if v.ID == "" {
		return "", errors.New("rex server status has no instance_id")
	}
	return v.ID, nil
}
