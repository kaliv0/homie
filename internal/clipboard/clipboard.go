package clipboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/kaliv0/go-clipx"

	"github.com/kaliv0/homie/internal/ipc"
	"github.com/kaliv0/homie/internal/log"
)

// startupTimeout limits all queries of saveCurrent together, as each of them can block a pick.
const startupTimeout = time.Second

// maxSaveFailures is how many saves in a row may fail before TrackClipboard gives up.
const maxSaveFailures = 5

// errWatchEnded means the watch stopped on its own, for example because it could not connect.
var errWatchEnded = errors.New("clipboard watch ended unexpectedly")

// Writer persists clipboard content.
type Writer interface {
	Write(item []byte) error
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

// HandleSelection puts non-blank text from the CLI on the clipboard.
func HandleSelection(clip Clipboard) ipc.Handle {
	return func(payload []byte) error {
		if len(bytes.TrimSpace(payload)) == 0 {
			return nil
		}
		_, err := clip.Write(context.Background(), clipx.FmtText, payload)
		return err
	}
}

// RunDaemon serves CLI selections on ln and saves clipboard changes to history until ctx is done.
// It owns ln: the listener is closed and sockPath removed on return.
func RunDaemon(ctx context.Context, clip Clipboard, history Writer, ln net.Listener, sockPath string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	wg.Go(func() {
		if err := ipc.Serve(ctx, ln, sockPath, HandleSelection(clip)); err != nil {
			log.Println(err)
		}
	})

	// can take seconds if the clipboard owner hangs, so picks are served before it
	changes := clip.Watch(ctx, clipx.FmtText)
	saveCurrent(ctx, clip, history)
	err := TrackClipboard(ctx, history, changes)
	// cancel ctx so ipc.Serve exits even when TrackClipboard returned on its own
	cancel()
	wg.Wait()
	return err
}

// saveCurrent saves the text already on the clipboard, which Watch does not report.
// Any failure skips it.
func saveCurrent(ctx context.Context, clip Clipboard, w Writer) {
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
	if err := w.Write(b); err != nil {
		log.Println(err)
	}
}

// TrackClipboard saves reported text, unless it is sensitive or blank, until ctx is done.
func TrackClipboard(ctx context.Context, w Writer, changes <-chan clipx.Data) error {
	fails := 0
	for {
		select {
		case item, ok := <-changes:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				return errWatchEnded
			}
			if item.Sensitive || len(bytes.TrimSpace(item.Bytes)) == 0 {
				continue
			}
			if err := w.Write(item.Bytes); err != nil {
				log.Println(err)
				if fails++; fails >= maxSaveFailures {
					return fmt.Errorf("giving up: history saves keep failing: %w", err)
				}
				continue
			}
			fails = 0
		case <-ctx.Done():
			return nil
		}
	}
}

// WriteSelection asks the daemon to own the selection.
func WriteSelection(socketPath, text string) error {
	if err := ipc.Call(socketPath, []byte(text)); err != nil {
		return fmt.Errorf("failed to write to clipboard: %w", err)
	}
	return nil
}
