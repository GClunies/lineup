package board

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/gclunies/lineup/internal/scheduler"
)

// Preview is the Rex floating layer that shows a Worker's live screen over
// the Board's tab (PROD-BOARD-038).
type Preview interface {
	// Want records the Task whose Worker the layer must show, or "" for no
	// layer. It must not block.
	Want(task string)
	// Sync converges the layer on the last Task that Want recorded.
	Sync() error
}

// Layers is the part of rex.Client that the preview uses.
type Layers interface {
	BlockPlace(ctx context.Context, block string) (session, window string, err error)
	NewLayer(ctx context.Context, session, window string, bounds [4]float64, label string, argv []string) (string, error)
	CloseLayer(ctx context.Context, session, layer string) error
}

// previewBounds is the top 70% of the Board's tab, so the last rows and the
// footer of the Board stay in sight below the layer.
var previewBounds = [4]float64{0, 0, 1, 0.7}

// layerPreview is the preview layer of the Board's Rex block. The layer runs
// the viewer, which paints the Worker of the Task that file names, so a move
// to another Task rewrites the file and keeps the layer (ARCH-REX-014).
type layerPreview struct {
	rex   Layers
	block string
	file  string
	argv  []string

	wantMu sync.Mutex
	want   string

	// mu runs one Sync at a time, and guards the Board block's place and
	// the open layer, which is "" when none is open.
	mu              sync.Mutex
	session, window string
	layer           string
}

// NewPreview is the preview of the Board in the Rex block. Its layer runs
// argv, which paints the Worker of the Task that file names. It makes its
// first Rex call when it opens a layer (PROD-BOARD-017).
func NewPreview(rex Layers, block, file string, argv []string) Preview {
	return &layerPreview{rex: rex, block: block, file: file, argv: argv}
}

func (p *layerPreview) Want(task string) {
	p.wantMu.Lock()
	defer p.wantMu.Unlock()
	p.want = task
}

// Sync compares the last Want with the layer that it knows is open, and
// makes only the difference. So a Sync that runs late, twice, or after a
// failed call leaves the layer as the last Want asks.
func (p *layerPreview) Sync() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.wantMu.Lock()
	task := p.want
	p.wantMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if task == "" {
		if p.layer == "" {
			return nil
		}
		if err := p.rex.CloseLayer(ctx, p.session, p.layer); err != nil {
			return err
		}
		p.layer = ""
		return nil
	}
	// One rename, so the viewer never reads half an ID.
	tmp := p.file + ".tmp"
	if err := os.WriteFile(tmp, []byte(task), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p.file); err != nil {
		return err
	}
	if p.layer != "" {
		return nil
	}
	if p.session == "" {
		s, w, err := p.rex.BlockPlace(ctx, p.block)
		if err != nil {
			return err
		}
		p.session, p.window = s, w
	}
	layer, err := p.rex.NewLayer(ctx, p.session, p.window, previewBounds, "preview", p.argv)
	if err != nil {
		return err
	}
	p.layer = layer
	return nil
}

const (
	viewerTick   = 100 * time.Millisecond
	captureEvery = 500 * time.Millisecond
	// viewerMinRun keeps the viewer up for a moment, because Rex keeps a
	// layer whose command exits within about 0.1 s.
	viewerMinRun = time.Second
)

// RunPreview is the viewer in the preview layer. It paints the live screen
// of the Worker whose Task the file names, and captures it again when the
// file names another Task and every 500 ms. It returns nil once the Board's
// process is gone, so Rex drops the layer (ARCH-REX-014). size gives the
// width and the height of the layer's block.
func RunPreview(file string, board int, c Client, out io.Writer, size func() (w, h int)) error {
	started := time.Now()
	io.WriteString(out, "\x1b[?25l") // hide the cursor
	var task, shown string
	var captured time.Time
	for !gone(board) || time.Since(started) < viewerMinRun {
		raw, err := os.ReadFile(file)
		if id := strings.TrimSpace(string(raw)); id != task || time.Since(captured) >= captureEvery {
			task, captured = id, time.Now()
			var screen string
			if err == nil {
				err = c.Do(scheduler.Request{Op: "capture", Task: id}, &screen)
			}
			w, h := size()
			if s := paintPreview(id, screen, err, w, h); s != shown {
				if _, err := io.WriteString(out, s); err != nil {
					return err
				}
				shown = s
			}
		}
		time.Sleep(viewerTick)
	}
	return nil
}

// gone reports whether no process has the ID.
func gone(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

// paintPreview is one frame of the viewer, h lines of w columns: the Task's
// ID, then the last lines of the Worker's screen, or the error. Each line
// narrower than w erases the rest of its line, and the frame erases the
// lines below it, so nothing of an older frame stays.
func paintPreview(task, screen string, err error, w, h int) string {
	w, h = max(w, 1), max(h, 1)
	if err != nil {
		screen = err.Error()
	}
	body := strings.Split(strings.TrimRight(screen, "\n"), "\n")
	lines := append([]string{bold.Render(task)}, body[max(len(body)-(h-1), 0):]...)
	for i, l := range lines {
		l = ansi.Truncate(l, w, "")
		if ansi.StringWidth(l) < w {
			l += "\x1b[K"
		}
		lines[i] = l
	}
	return "\x1b[H" + strings.Join(lines, "\r\n") + "\x1b[J"
}
