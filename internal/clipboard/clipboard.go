package clipboard

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	gclip "golang.design/x/clipboard"

	"github.com/kaliv0/homie/internal/ipc"
	"github.com/kaliv0/homie/internal/log"
)

// watchPoll is how often the clipboard is read.
const watchPoll = 250 * time.Millisecond

// readTimeout limits each clipboard query -> a slow read is skipped and retried on the next tick.
// Native Wayland: no timeout.
const readTimeout = time.Second

// maxSaveFailures is how many saves in a row may fail before HistoryWriter gives up.
const maxSaveFailures = 5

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

// sysClipboard is the clipboard a Watcher reads and writes.
type sysClipboard interface {
	Read(ctx context.Context, f gclip.Format) ([]byte, error)
	Write(ctx context.Context, f gclip.Format, b []byte) (<-chan struct{}, error)
	Sensitive(ctx context.Context) (bool, error)
}

// osClipboard is the real system clipboard.
type osClipboard struct{}

func (osClipboard) Read(ctx context.Context, f gclip.Format) ([]byte, error) {
	return gclip.Read(ctx, f)
}

func (osClipboard) Write(ctx context.Context, f gclip.Format, b []byte) (<-chan struct{}, error) {
	return gclip.Write(ctx, f, b)
}

func (osClipboard) Sensitive(ctx context.Context) (bool, error) {
	return gclip.Sensitive(ctx)
}

// Watcher polls the clipboard for text changes.
// Text set via Publish is not reported as a change.
type Watcher struct {
	mu      sync.Mutex
	last    []byte
	sysClip sysClipboard // nil means the system clipboard
}

func (w *Watcher) clip() sysClipboard {
	if w.sysClip == nil {
		return osClipboard{}
	}
	return w.sysClip
}

// Watch polls the clipboard until ctx is done.
func (w *Watcher) Watch(ctx context.Context) <-chan gclip.Data {
	out := make(chan gclip.Data, 4) // buffer -> clipboard polling continues during a slow save
	go func() {
		defer close(out)
		t := time.NewTicker(watchPoll)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				b, ok := w.poll(ctx)
				if !ok {
					continue
				}

				sctx, cancel := context.WithTimeout(ctx, readTimeout)
				secret, err := w.clip().Sensitive(sctx)
				cancel()
				if err != nil {
					continue // unknown -> treat as sensitive
				}

				select {
				case out <- gclip.Data{Format: gclip.FmtText, Bytes: b, Sensitive: secret}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}

// poll reads the clipboard and reports new, non-blank text.
// Read and compare share the lock with Publish -> published text is never reported.
func (w *Watcher) poll(ctx context.Context) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	w.mu.Lock()
	defer w.mu.Unlock()
	b, err := w.clip().Read(ctx, gclip.FmtText)
	if err != nil || len(bytes.TrimSpace(b)) == 0 || bytes.Equal(b, w.last) {
		return nil, false
	}
	w.last = b
	return b, true
}

// Publish puts text on the system clipboard without Watch reporting it.
func (w *Watcher) Publish(text []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := w.clip().Write(context.Background(), gclip.FmtText, text); err != nil {
		return fmt.Errorf("failed to write to clipboard: %w", err)
	}
	w.last = text
	return nil
}

// HandleSelection puts non-blank text from the CLI on the clipboard and saves it to history.
func HandleSelection(w *Watcher, history Writer) ipc.Handle {
	return func(payload []byte) error {
		if len(bytes.TrimSpace(payload)) == 0 {
			return nil
		}
		if err := w.Publish(payload); err != nil {
			return err
		}
		return history.Write(payload)
	}
}

// RunDaemon serves CLI selections on ln and saves clipboard changes to history until ctx is done.
// It owns ln: the listener is closed and sockPath removed on return.
func RunDaemon(ctx context.Context, w *Watcher, history Writer, ln net.Listener, sockPath string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	writer := NewHistoryWriter(history, cancel)

	var wg sync.WaitGroup
	wg.Go(func() {
		if err := ipc.Serve(ctx, ln, sockPath, HandleSelection(w, writer)); err != nil {
			log.Println(err)
		}
	})

	err := TrackClipboard(ctx, writer, w.Watch(ctx))
	// cancel ctx so ipc.Serve exits even when TrackClipboard returned on its own
	cancel()
	wg.Wait()
	if err == nil {
		err = writer.Err() // non-zero exit when saves kept failing
	}
	return err
}

// TrackClipboard watches for clipboard text changes and persists them.
func TrackClipboard(ctx context.Context, w Writer, changes <-chan gclip.Data) error {
	for {
		select {
		case item, ok := <-changes:
			if !ok {
				return nil
			}
			if item.Sensitive || len(bytes.TrimSpace(item.Bytes)) == 0 {
				continue
			}
			// HistoryWriter always returns nil -> kept for other Writers.
			if err := w.Write(item.Bytes); err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		}
	}
}

// WriteSelection asks the daemon to own the selection and persist the text.
func WriteSelection(socketPath, text string) error {
	if err := ipc.Call(socketPath, []byte(text)); err != nil {
		return fmt.Errorf("failed to write to clipboard: %w", err)
	}
	return nil
}
