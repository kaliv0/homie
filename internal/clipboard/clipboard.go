package clipboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kaliv0/go-clipx"

	"github.com/kaliv0/homie/internal/ipc"
	"github.com/kaliv0/homie/internal/log"
)

// startupTimeout limits all queries of saveCurrent together, as each of them can block a pick.
const startupTimeout = time.Second

// maxSaveFailures is how many saves in a row may fail before HistoryWriter gives up.
const maxSaveFailures = 5

// lastPickTTL is how long a report from Watch can still be taken for our own pick.
const lastPickTTL = 5 * time.Second

// errWatchEnded means the watch stopped on its own, for example because it could not connect.
var errWatchEnded = errors.New("clipboard watch ended unexpectedly")

// Writer persists clipboard content.
type Writer interface {
	Write(item []byte) error
}

// HistoryWriter persists history best-effort: failures are logged, not returned.
// After maxSaveFailures in a row it calls giveUp.
type HistoryWriter struct {
	w      Writer
	giveUp func()
	fails  atomic.Int32

	mu  sync.Mutex
	err error // set once when giving up
}

// NewHistoryWriter wraps w. giveUp must be safe to call more than once.
func NewHistoryWriter(w Writer, giveUp func()) *HistoryWriter {
	return &HistoryWriter{w: w, giveUp: giveUp}
}

// Write saves item and always returns nil.
func (h *HistoryWriter) Write(item []byte) error {
	if err := h.w.Write(item); err != nil {
		log.Println(err)
		if h.fails.Add(1) >= maxSaveFailures {
			h.mu.Lock()
			if h.err == nil {
				h.err = fmt.Errorf("giving up: history saves keep failing: %w", err)
			}
			h.mu.Unlock()
			h.giveUp()
		}
		return nil
	}
	h.fails.Store(0)
	return nil
}

// Err is the reason HistoryWriter gave up, or nil.
func (h *HistoryWriter) Err() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.err
}

// Clipboard is the clipboard the daemon watches and writes.
type Clipboard interface {
	Read(ctx context.Context, f clipx.Format) ([]byte, error)
	Write(ctx context.Context, f clipx.Format, b []byte) (<-chan struct{}, error)
	Sensitive(ctx context.Context) (bool, error)
	Watch(ctx context.Context, f clipx.Format) <-chan clipx.Data
}

// OsClipboard is the real system clipboard.
type OsClipboard struct{}

func (OsClipboard) Read(ctx context.Context, f clipx.Format) ([]byte, error) {
	return clipx.Read(ctx, f)
}

func (OsClipboard) Write(ctx context.Context, f clipx.Format, b []byte) (<-chan struct{}, error) {
	return clipx.Write(ctx, f, b)
}

func (OsClipboard) Sensitive(ctx context.Context) (bool, error) {
	return clipx.Sensitive(ctx)
}

func (OsClipboard) Watch(ctx context.Context, f clipx.Format) <-chan clipx.Data {
	return clipx.Watch(ctx, f)
}

// lastPick is the last text homie put on the clipboard itself. Watch reports it like any other copy.
// mu also covers the history saves. It is never held while reading the clipboard, as that can hang.
type lastPick struct {
	mu   sync.Mutex
	text []byte
	at   time.Time
}

// HandleSelection puts non-blank text from the CLI on the clipboard, saves it to history
// and remembers it in last.
func HandleSelection(clip Clipboard, history Writer, last *lastPick) ipc.Handle {
	return func(payload []byte) error {
		if len(bytes.TrimSpace(payload)) == 0 {
			return nil
		}
		last.mu.Lock()
		defer last.mu.Unlock()
		if _, err := clip.Write(context.Background(), clipx.FmtText, payload); err != nil {
			return fmt.Errorf("failed to write to clipboard: %w", err)
		}
		err := history.Write(payload)
		// set after the save, so that a slow write does not use up the lifetime
		last.text, last.at = payload, time.Now()
		return err
	}
}

// RunDaemon serves CLI selections on ln and saves clipboard changes to history until ctx is done.
// It owns ln: the listener is closed and sockPath removed on return.
func RunDaemon(ctx context.Context, clip Clipboard, history Writer, ln net.Listener, sockPath string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	writer := NewHistoryWriter(history, cancel)

	var last lastPick
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := ipc.Serve(ctx, ln, sockPath, HandleSelection(clip, writer, &last)); err != nil {
			log.Println(err)
		}
	})

	// can take seconds if the clipboard owner hangs, so picks are served before it
	changes := clip.Watch(ctx, clipx.FmtText)
	saveCurrent(ctx, clip, writer, &last)
	err := TrackClipboard(ctx, writer, &last, changes)
	// cancel ctx so ipc.Serve exits even when TrackClipboard returned on its own
	cancel()
	wg.Wait()
	if err == nil {
		err = writer.Err() // non-zero exit when saves kept failing
	}
	return err
}

// saveCurrent saves the text already on the clipboard, which Watch does not report.
// Any failure skips it.
func saveCurrent(ctx context.Context, clip Clipboard, w *HistoryWriter, last *lastPick) {
	ctx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	b, err := clip.Read(ctx, clipx.FmtText)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return
	}
	if secret, err := clip.Sensitive(ctx); err != nil || secret {
		return
	}
	// a password replaced before the check would pass as not sensitive
	if again, err := clip.Read(ctx, clipx.FmtText); err != nil || !bytes.Equal(again, b) {
		return
	}
	// clears last, so that a pick made since the read is saved again, above b
	_ = saveChange(w, last, clipx.Data{Bytes: b}) // always nil
}

// TrackClipboard persists clipboard text changes until ctx is done.
// It fails if changes is closed before that.
func TrackClipboard(ctx context.Context, w Writer, last *lastPick, changes <-chan clipx.Data) error {
	for {
		select {
		case item, ok := <-changes:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				return errWatchEnded
			}
			// HistoryWriter always returns nil -> kept for other Writers.
			if err := saveChange(w, last, item); err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		}
	}
}

// saveChange saves an item from Watch or saveCurrent, unless it is sensitive, blank or our own last pick.
// Any item clears last, so that only the first report after a pick can be skipped.
func saveChange(w Writer, last *lastPick, item clipx.Data) error {
	last.mu.Lock()
	defer last.mu.Unlock()
	own := bytes.Equal(item.Bytes, last.text) && time.Since(last.at) < lastPickTTL
	last.text = nil
	if own || item.Sensitive || len(bytes.TrimSpace(item.Bytes)) == 0 {
		return nil
	}
	return w.Write(item.Bytes)
}

// WriteSelection asks the daemon to own the selection and persist the text.
func WriteSelection(socketPath, text string) error {
	if err := ipc.Call(socketPath, []byte(text)); err != nil {
		return fmt.Errorf("failed to write to clipboard: %w", err)
	}
	return nil
}
