package board

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// This file checks the preview: the keys that open, move, and close it, the
// Rex layer that shows it, and the viewer that paints the Worker's screen in
// the layer (PROD-BOARD-038).

// fakePreview records each Want and counts the Syncs. Sync fails with err.
type fakePreview struct {
	wants []string
	syncs int
	err   error
}

func (f *fakePreview) Want(task string) { f.wants = append(f.wants, task) }
func (f *fakePreview) Sync() error      { f.syncs++; return f.err }

// previewModel is the fixture Board in Rex, on ENG-588 in Needs you.
func previewModel() (Model, *fakePreview) {
	fp := &fakePreview{}
	m := newModel(&fakeClient{}, fixture())
	m.opts.Preview = fp
	return m, fp
}

// pressRun presses the keys, and runs each command that a key returns.
func pressRun(m Model, keys ...string) Model {
	for _, k := range keys {
		var cmd tea.Cmd
		m, cmd = press(m, k)
		m = run(m, cmd)
	}
	return m
}

// p on a Task row with a live Worker opens the preview of that Worker, and
// the footer then offers to close it (PROD-BOARD-038).
func TestPOpensThePreviewOfTheRowsWorker(t *testing.T) {
	m, fp := previewModel()
	if f := footerAt(m, 200); !strings.Contains(f, "p preview") {
		t.Fatalf("footer %q, want p preview", f)
	}
	m = pressRun(m, "p")
	if !slices.Equal(fp.wants, []string{"ENG-588"}) || fp.syncs != 1 {
		t.Fatalf("wants %q and %d syncs, want ENG-588 and one sync", fp.wants, fp.syncs)
	}
	if f := footerAt(m, 200); !strings.Contains(f, "p close the preview") || !strings.Contains(f, "esc close the preview") {
		t.Fatalf("footer %q, want p and esc close the preview", f)
	}
	if m.status != "" {
		t.Fatalf("status %q, want none", m.status)
	}
}

// While the preview is open, each move to another Task row shows that row's
// Worker in the same layer: no close comes between. A heading keeps the last
// Task (PROD-BOARD-038).
func TestAMoveShowsTheNextTaskInTheSamePreview(t *testing.T) {
	m, fp := previewModel()
	m = pressRun(m, "p", "j")
	if !slices.Equal(fp.wants, []string{"ENG-588", "ENG-590"}) {
		t.Fatalf("p then j: wants %q, want ENG-588 then ENG-590", fp.wants)
	}
	m = pressRun(m, "j")
	if _, onHeading := headingName(m.sel); !onHeading || len(fp.wants) != 2 {
		t.Fatalf("j onto %s: wants %q, want the heading and no new want", m.sel, fp.wants)
	}
	m = pressRun(m, "j")
	if m.sel != "ENG-601" || fp.wants[len(fp.wants)-1] != "ENG-601" {
		t.Fatalf("j onto %s: wants %q, want ENG-601 last", m.sel, fp.wants)
	}
	m, cmd := tap(t, m, "ENG-571")
	m = run(m, cmd)
	if fp.wants[len(fp.wants)-1] != "ENG-571" {
		t.Fatalf("a tap on ENG-571: wants %q, want ENG-571 last", fp.wants)
	}
	if slices.Contains(fp.wants, "") {
		t.Fatalf("wants %q, want no close while the preview follows the selection", fp.wants)
	}
}

// The rows keep the whole width while the preview is open, so a tap at the
// right end of a row selects it, and the preview follows (PROD-BOARD-038).
func TestATapAtTheRightEndOfARowSelectsItWhileThePreviewIsOpen(t *testing.T) {
	m, fp := previewModel()
	m = pressRun(m, "p")
	m, cmd := tapAt(m, m.width-2, lineWith(t, m, "ENG-592"))
	m = run(m, cmd)
	if m.sel != "ENG-592" || fp.wants[len(fp.wants)-1] != "ENG-592" {
		t.Fatalf("selection %s and wants %q, want ENG-592 for both", m.sel, fp.wants)
	}
}

// p again, or esc, closes the preview. esc closes it before it clears the
// filter, and the next esc clears the filter (PROD-BOARD-038, PROD-BOARD-031).
func TestPOrEscClosesThePreview(t *testing.T) {
	m, fp := previewModel()
	m = pressRun(m, "p", "p")
	if !slices.Equal(fp.wants, []string{"ENG-588", ""}) {
		t.Fatalf("p p: wants %q, want ENG-588 then none", fp.wants)
	}
	if f := footerAt(m, 200); !strings.Contains(f, "p preview") || strings.Contains(f, "close the preview") {
		t.Fatalf("footer %q after the close, want p preview", f)
	}

	m, fp = previewModel()
	m = pressRun(m, "/", "F", "i", "x", "enter", "p", "esc")
	if fp.wants[len(fp.wants)-1] != "" {
		t.Fatalf("esc: wants %q, want the close last", fp.wants)
	}
	if m.query() != "Fix" || !shows(m, "/ Fix") {
		t.Fatalf("esc cleared the filter %q with the preview open, want it kept:\n%s", m.query(), screen(m))
	}
	n := len(fp.wants)
	m = pressRun(m, "esc")
	if m.query() != "" || len(fp.wants) != n {
		t.Fatalf("the second esc: filter %q, wants %q, want the filter cleared and no want", m.query(), fp.wants)
	}
}

// p on a Task row with no live Worker opens no preview, and the status line
// says why. Outside Rex, p opens none and says that the preview needs Rex
// (PROD-BOARD-038).
func TestPWithNoWorkerOrNoRexOpensNoPreview(t *testing.T) {
	gone := tv("ENG-701", lifecycle.Working, "data", "Gone Worker", "", time.Minute)
	gone.Live = false
	fp := &fakePreview{}
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(1, 5), Tasks: []scheduler.TaskView{gone}})
	m.opts.Preview = fp
	m.sel = "ENG-701"
	if f := footerAt(m, 200); strings.Contains(f, "preview") {
		t.Fatalf("footer %q, want no preview on a row with no live Worker", f)
	}
	m = pressRun(m, "p")
	if len(fp.wants) != 0 || !strings.Contains(screen(m), "ENG-701 has no live Worker to preview") {
		t.Fatalf("wants %q, screen:\n%s\nwant no want and the reason", fp.wants, screen(m))
	}

	m = newModel(&fakeClient{}, fixture())
	m = pressRun(m, "p")
	if !strings.Contains(screen(m), "the preview needs Rex") {
		t.Fatalf("p outside Rex:\n%s\nwant the preview needs Rex", screen(m))
	}
}

// A move onto a Task row with no live Worker shows that row in the open
// preview, and the footer still offers to close it (PROD-BOARD-038).
func TestTheOpenPreviewFollowsOntoARowWithNoWorker(t *testing.T) {
	gone := tv("ENG-701", lifecycle.Working, "data", "Gone Worker", "", time.Minute)
	gone.Live = false
	fp := &fakePreview{}
	m := newModel(&fakeClient{}, scheduler.BoardView{Thresholds: builds(2, 5), Tasks: []scheduler.TaskView{tv("ENG-601", lifecycle.Working, "data", "Drop legacy views", "", 0), gone}})
	m.opts.Preview = fp
	m.sel = "ENG-601"
	m = pressRun(m, "p", "j")
	if m.sel != "ENG-701" || !slices.Equal(fp.wants, []string{"ENG-601", "ENG-701"}) {
		t.Fatalf("selection %s, wants %q, want ENG-701 shown in the preview", m.sel, fp.wants)
	}
	if f := footerAt(m, 200); !strings.Contains(f, "p close the preview") {
		t.Fatalf("footer %q, want p close the preview", f)
	}
}

// A preview that fails to open or move closes, and the status line names
// the error (PROD-BOARD-038).
func TestAFailedPreviewClosesAndSaysWhy(t *testing.T) {
	m, fp := previewModel()
	fp.err = errors.New("rex is down")
	m = pressRun(m, "p")
	if !strings.Contains(screen(m), "preview: rex is down") || !slices.Equal(fp.wants, []string{"ENG-588", ""}) {
		t.Fatalf("wants %q, screen:\n%s\nwant the close and the error", fp.wants, screen(m))
	}
	if f := footerAt(m, 200); strings.Contains(f, "close the preview") {
		t.Fatalf("footer %q, want the preview closed", f)
	}
}

// The help names what p and esc do with the preview (PROD-BOARD-037).
func TestTheHelpNamesThePreview(t *testing.T) {
	m, _ := previewModel()
	m, _ = press(m, "?")
	v := screen(m)
	if !strings.Contains(v, "p            open or close the live preview of the Worker's screen") || !strings.Contains(v, "esc          go back: close the preview") {
		t.Fatalf("the help does not name the preview:\n%s", v)
	}
}

// fakeLayers is a Rex that records each call that changed a layer. The
// Board's block is in session:1 and window:2. While gate is set, NewLayer
// signals entered and waits for gate.
type fakeLayers struct {
	mu                 sync.Mutex
	places             int
	calls              []string
	opened             []openedLayer
	failNew, failClose error
	entered, gate      chan struct{}
}

type openedLayer struct {
	session, window string
	bounds          [4]float64
	label           string
	argv            []string
}

func (f *fakeLayers) BlockPlace(_ context.Context, block string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.places++
	if block != "block:board" {
		return "", "", fmt.Errorf("block target %q not found", block)
	}
	return "session:1", "window:2", nil
}

func (f *fakeLayers) NewLayer(_ context.Context, session, window string, bounds [4]float64, label string, argv []string) (string, error) {
	if f.gate != nil {
		f.entered <- struct{}{}
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNew != nil {
		return "", f.failNew
	}
	f.opened = append(f.opened, openedLayer{session, window, bounds, label, slices.Clone(argv)})
	id := fmt.Sprintf("layer:%d", len(f.opened))
	f.calls = append(f.calls, "new "+id)
	return id, nil
}

func (f *fakeLayers) CloseLayer(_ context.Context, session, layer string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failClose != nil {
		return f.failClose
	}
	f.calls = append(f.calls, "close "+session+" "+layer)
	return nil
}

// newTestPreview is the preview of the Board in block:board, with its file
// in a temporary folder.
func newTestPreview(t *testing.T, f *fakeLayers) (Preview, string, []string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "preview")
	argv := []string{"/bin/lineup", "preview", file, "42"}
	return NewPreview(f, "block:board", file, argv), file, argv
}

func syncTo(t *testing.T, p Preview, task string) {
	t.Helper()
	p.Want(task)
	if err := p.Sync(); err != nil {
		t.Fatal(err)
	}
}

func taskIn(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The first Task opens one layer over the top of the Board's tab. Its block
// is labeled preview and runs the viewer, and the file names the Task
// (PROD-BOARD-038).
func TestTheFirstTaskOpensOneLayerOverTheBoardsTab(t *testing.T) {
	f := &fakeLayers{}
	p, file, argv := newTestPreview(t, f)
	syncTo(t, p, "ENG-1")
	want := openedLayer{"session:1", "window:2", [4]float64{0, 0, 1, 0.7}, "preview", argv}
	if len(f.opened) != 1 || f.opened[0].session != want.session || f.opened[0].window != want.window || f.opened[0].bounds != want.bounds ||
		f.opened[0].label != want.label || !slices.Equal(f.opened[0].argv, want.argv) {
		t.Fatalf("opened %+v, want one layer %+v", f.opened, want)
	}
	if got := taskIn(t, file); got != "ENG-1" {
		t.Fatalf("the file names %q, want ENG-1", got)
	}
}

// Another Task rewrites the file and keeps the layer (PROD-BOARD-038).
func TestAnotherTaskKeepsTheLayerAndRewritesTheFile(t *testing.T) {
	f := &fakeLayers{}
	p, file, _ := newTestPreview(t, f)
	syncTo(t, p, "ENG-1")
	syncTo(t, p, "ENG-2")
	if !slices.Equal(f.calls, []string{"new layer:1"}) || taskIn(t, file) != "ENG-2" {
		t.Fatalf("calls %q, file %q, want one layer and ENG-2", f.calls, taskIn(t, file))
	}
}

// No Task closes the open layer. With no layer open it calls nothing, and a
// Task after a close opens a new layer (PROD-BOARD-038).
func TestNoTaskClosesTheLayer(t *testing.T) {
	f := &fakeLayers{}
	p, _, _ := newTestPreview(t, f)
	syncTo(t, p, "ENG-1")
	syncTo(t, p, "")
	if !slices.Equal(f.calls, []string{"new layer:1", "close session:1 layer:1"}) {
		t.Fatalf("calls %q, want the layer opened then closed", f.calls)
	}
	syncTo(t, p, "")
	syncTo(t, p, "ENG-2")
	if !slices.Equal(f.calls, []string{"new layer:1", "close session:1 layer:1", "new layer:2"}) {
		t.Fatalf("calls %q, want no second close and a new layer", f.calls)
	}
}

// The preview calls Rex only to open a layer, and never before the first
// open (PROD-BOARD-017).
func TestNoLayerMakesNoRexCall(t *testing.T) {
	f := &fakeLayers{}
	p, _, _ := newTestPreview(t, f)
	syncTo(t, p, "")
	if f.places != 0 || len(f.calls) != 0 {
		t.Fatalf("%d block reads and calls %q, want none", f.places, f.calls)
	}
}

// Each Sync converges on the last Task wanted, so Syncs that run after a
// quick open and close leave no layer (PROD-BOARD-038).
func TestSyncsConvergeOnTheLastWant(t *testing.T) {
	f := &fakeLayers{}
	p, _, _ := newTestPreview(t, f)
	p.Want("ENG-1")
	p.Want("")
	for range 2 {
		if err := p.Sync(); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls %q, want no layer", f.calls)
	}
}

// A failed open or close returns the error, and the next Sync does it.
func TestTheNextSyncRetriesAFailedCall(t *testing.T) {
	f := &fakeLayers{failNew: errors.New("rex is down")}
	p, _, _ := newTestPreview(t, f)
	p.Want("ENG-1")
	if err := p.Sync(); err == nil {
		t.Fatal("Sync of a failed open returned no error")
	}
	f.failNew = nil
	syncTo(t, p, "ENG-1")
	f.failClose = errors.New("rex is down")
	p.Want("")
	if err := p.Sync(); err == nil {
		t.Fatal("Sync of a failed close returned no error")
	}
	f.failClose = nil
	syncTo(t, p, "")
	if !slices.Equal(f.calls, []string{"new layer:1", "close session:1 layer:1"}) {
		t.Fatalf("calls %q, want one open and one close", f.calls)
	}
}

// Want returns while a Sync waits on Rex, so a key never waits for Rex, and
// the next Sync shows the newer Task.
func TestWantDoesNotWaitForSync(t *testing.T) {
	f := &fakeLayers{entered: make(chan struct{}), gate: make(chan struct{})}
	p, file, _ := newTestPreview(t, f)
	p.Want("ENG-1")
	done := make(chan error, 1)
	go func() { done <- p.Sync() }()
	<-f.entered
	wanted := make(chan struct{})
	go func() { p.Want("ENG-2"); close(wanted) }()
	select {
	case <-wanted:
	case <-time.After(2 * time.Second):
		t.Fatal("Want waited for the Sync")
	}
	close(f.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f.gate = nil
	if err := p.Sync(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.calls, []string{"new layer:1"}) || taskIn(t, file) != "ENG-2" {
		t.Fatalf("calls %q, file %q, want one layer that shows ENG-2", f.calls, taskIn(t, file))
	}
}

// screenLines is what a paint shows, line by line.
func screenLines(paint string) []string {
	return strings.Split(strings.ReplaceAll(ansi.Strip(paint), "\r", ""), "\n")
}

// A paint shows the Task's ID, then the last lines of the Worker's screen
// that fit, each cut to the width. It starts at the top left, and each line
// and the space below erase what an older paint left (PROD-BOARD-038).
func TestAPaintShowsTheTaskThenTheEndOfTheScreen(t *testing.T) {
	out := paintPreview("ENG-1", "one\ntwo\nthree is long\nfour\n", nil, 10, 3)
	if got, want := screenLines(out), []string{"ENG-1", "three is l", "four"}; !slices.Equal(got, want) {
		t.Fatalf("paint shows %q, want %q", got, want)
	}
	if !strings.HasPrefix(out, "\x1b[H") || !strings.HasSuffix(out, "\x1b[J") {
		t.Fatalf("paint %q, want it to start at the top left and erase below", out)
	}
	for _, l := range strings.Split(out, "\r\n") {
		if ansi.StringWidth(l) < 10 && !strings.Contains(l, "\x1b[K") {
			t.Errorf("line %q is narrower than the width and erases nothing", l)
		}
	}
	if got := screenLines(paintPreview("ENG-1", "a\nb\n", nil, 10, 1)); !slices.Equal(got, []string{"ENG-1"}) {
		t.Fatalf("a paint one line high shows %q, want only the Task", got)
	}
}

// A capture that fails shows its error under the Task's ID, such as the
// Scheduler's answer for a Task with no tab (PROD-BOARD-038).
func TestAPaintShowsTheCaptureError(t *testing.T) {
	out := paintPreview("ENG-1", "", errors.New("ENG-1 has no open tab"), 40, 5)
	if got, want := screenLines(out), []string{"ENG-1", "ENG-1 has no open tab"}; !slices.Equal(got, want) {
		t.Fatalf("paint shows %q, want %q", got, want)
	}
}

// captureClient answers the capture op with the screen of the Task.
type captureClient func(task string) (string, error)

func (f captureClient) Do(req scheduler.Request, out any) error {
	if req.Op != "capture" {
		return fmt.Errorf("op %s, want capture", req.Op)
	}
	s, err := f(req.Task)
	*(out.(*string)) = s
	return err
}

func (captureClient) Watch(func(scheduler.BoardView) bool) error { return nil }

// lockedBuffer is a buffer that the viewer writes while the test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func waitShows(t *testing.T, out *lockedBuffer, text string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(ansi.Strip(out.String()), text) {
		if time.Now().After(deadline) {
			t.Fatalf("the viewer never showed %q:\n%q", text, out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The viewer shows the Worker of the Task that the file names, follows the
// file to the next Task, and exits once the Board's process is gone
// (PROD-BOARD-038).
func TestTheViewerFollowsTheFileAndExitsWithTheBoard(t *testing.T) {
	board := exec.Command("sleep", "30")
	if err := board.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { board.Process.Kill() })
	file := filepath.Join(t.TempDir(), "preview")
	os.WriteFile(file, []byte("ENG-1"), 0o600)
	var out lockedBuffer
	done := make(chan error, 1)
	go func() {
		done <- RunPreview(file, board.Process.Pid, captureClient(func(task string) (string, error) { return "screen of " + task, nil }), &out, func() (int, int) { return 40, 10 })
	}()
	waitShows(t, &out, "screen of ENG-1")
	os.WriteFile(file, []byte("ENG-2"), 0o600)
	waitShows(t, &out, "screen of ENG-2")
	board.Process.Kill()
	board.Wait()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the viewer returned %v, want nil, so Rex drops the layer", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer runs on after the Board is gone")
	}
}

// A viewer whose Board is already gone paints, then runs on for a moment
// before it exits. Rex keeps a layer whose command exits within about
// 0.1 s.
func TestTheViewerOfAGoneBoardRunsForAMoment(t *testing.T) {
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "preview")
	os.WriteFile(file, []byte("ENG-1"), 0o600)
	var out lockedBuffer
	start := time.Now()
	err := RunPreview(file, gone.Process.Pid, captureClient(func(string) (string, error) { return "screen", nil }), &out, func() (int, int) { return 40, 10 })
	if err != nil || time.Since(start) < 300*time.Millisecond || !strings.Contains(ansi.Strip(out.String()), "ENG-1") {
		t.Fatalf("RunPreview = %v after %v, painted %q, want nil after at least 300 ms and a paint", err, time.Since(start), out.String())
	}
}
