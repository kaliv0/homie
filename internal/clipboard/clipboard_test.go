package clipboard

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kaliv0/go-clipx"

	"github.com/kaliv0/homie/internal/ipc"
)

var errWrite = errors.New("write failed")

// mockWriter records writes and returns errWrite on call number failOn (0 means never).
type mockWriter struct {
	items  []string
	calls  int
	failOn int
}

func (m *mockWriter) Write(item []byte) error {
	m.calls++
	if m.calls == m.failOn {
		return errWrite
	}
	m.items = append(m.items, string(item))
	return nil
}

type writerFunc func(item []byte) error

func (f writerFunc) Write(item []byte) error { return f(item) }

func text(s string) clipx.Data {
	return clipx.Data{Format: clipx.FmtText, Bytes: []byte(s)}
}

// waitDone returns the error sent on done, failing the test if nothing arrives in time.
func waitDone(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("goroutine did not return")
		return nil
	}
}

// syncWriter records history writes from several goroutines and fails while fail is set.
type syncWriter struct {
	mu    sync.Mutex
	items []string
	fail  bool
}

func (s *syncWriter) Write(item []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return errWrite
	}
	s.items = append(s.items, string(item))
	return nil
}

func (s *syncWriter) saved() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.items)
}

func TestTrackClipboard(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		in        []clipx.Data
		failOn    int
		want      []string
		wantCalls int
	}{
		{name: "receives items", in: []clipx.Data{text("item1"), text("item2"), text("item3")},
			want: []string{"item1", "item2", "item3"}, wantCalls: 3},
		{name: "no items", wantCalls: 0},
		{name: "skips nil", in: []clipx.Data{{Format: clipx.FmtText}}, wantCalls: 0},
		{name: "skips empty", in: []clipx.Data{text("")}, wantCalls: 0},
		{name: "skips spaces", in: []clipx.Data{text("   ")}, wantCalls: 0},
		{name: "skips sensitive", in: []clipx.Data{{Format: clipx.FmtText, Bytes: []byte("secret"), Sensitive: true}},
			wantCalls: 0},
		{name: "skips tabs and newlines", in: []clipx.Data{text("\t\n\r ")}, wantCalls: 0},
		{name: "keeps whitespace padded content", in: []clipx.Data{text("  hello  ")},
			want: []string{"  hello  "}, wantCalls: 1},
		{name: "empty item skipped continues", in: []clipx.Data{text("first"), text("  "), text("after-empty")},
			want: []string{"first", "after-empty"}, wantCalls: 2},
		{name: "write error", in: []clipx.Data{text("data")}, failOn: 1,
			wantCalls: 1},
		{name: "write error on second item", in: []clipx.Data{text("first"), text("second"), text("third")}, failOn: 2,
			want: []string{"first", "third"}, wantCalls: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ch := make(chan clipx.Data, len(tt.in))
			for _, item := range tt.in {
				ch <- item
			}
			close(ch)

			writer := &mockWriter{failOn: tt.failOn}
			err := TrackClipboard(t.Context(), writer, ch)

			if !errors.Is(err, errWatchEnded) { // ch is closed after the items
				t.Fatalf("TrackClipboard() = %v, want %v", err, errWatchEnded)
			}
			if writer.calls != tt.wantCalls {
				t.Errorf("Write calls = %d, want %d", writer.calls, tt.wantCalls)
			}
			if !slices.Equal(writer.items, tt.want) {
				t.Errorf("written = %q, want %q", writer.items, tt.want)
			}
		})
	}
}

func TestTrackClipboard_WatchClosedByShutdown(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	changes := make(chan clipx.Data)
	close(changes)
	for range 100 { // select picks either ready case at random
		if err := TrackClipboard(ctx, &mockWriter{}, changes); err != nil {
			t.Fatalf("TrackClipboard() = %v, want nil", err)
		}
	}
}

func TestTrackClipboard_Stops(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		send      []string
		wantItems int
	}{
		{name: "context cancellation"},
		{name: "context cancel during items", send: []string{"before-cancel"}, wantItems: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ch := make(chan clipx.Data)
			writer := &mockWriter{}

			done := make(chan error, 1)
			go func() { done <- TrackClipboard(ctx, writer, ch) }()

			for _, s := range tt.send {
				ch <- text(s)
			}
			cancel()
			if err := waitDone(t, done); err != nil {
				t.Fatalf("TrackClipboard() = %v, want nil", err)
			}
			if len(writer.items) != tt.wantItems {
				t.Errorf("expected %d items processed before stop, got %d", tt.wantItems, len(writer.items))
			}
		})
	}
}

func TestTrackClipboard_GivesUp(t *testing.T) {
	t.Parallel()

	items := strings.Fields("bad bad bad bad good bad bad bad bad bad late")
	ch := make(chan clipx.Data, len(items))
	for _, s := range items {
		ch <- text(s)
	}
	close(ch)
	var tried []string
	err := TrackClipboard(t.Context(), writerFunc(func(item []byte) error {
		tried = append(tried, string(item))
		if string(item) == "bad" {
			return errWrite
		}
		return nil
	}), ch)
	if !errors.Is(err, errWrite) {
		t.Fatalf("TrackClipboard() = %v, want wrapping %v", err, errWrite)
	}
	if want := items[:len(items)-1]; !slices.Equal(tried, want) {
		t.Errorf("tried to save %q, want %q", tried, want)
	}
}

// fakeClipboard answers each Read with the next of reads, repeating the last one.
type fakeClipboard struct {
	mu           sync.Mutex
	reads        []string
	readErr      error
	writeErr     error
	sensitive    bool
	sensitiveErr error
	written      string
	deadlines    []time.Time // of Read and Sensitive calls, zero if there was none

	changes chan clipx.Data
	onCall  func(method string) // runs first in Read, Sensitive and Watch, may block
}

func (f *fakeClipboard) called(method string) {
	if f.onCall != nil {
		f.onCall(method)
	}
}

func (f *fakeClipboard) Read(ctx context.Context, _ clipx.Format) ([]byte, error) {
	f.called("Read")
	f.mu.Lock()
	defer f.mu.Unlock()
	d, _ := ctx.Deadline()
	f.deadlines = append(f.deadlines, d)
	if f.readErr != nil || len(f.reads) == 0 {
		return nil, cmp.Or(f.readErr, clipx.ErrNoData)
	}
	b := []byte(f.reads[0])
	if len(f.reads) > 1 {
		f.reads = f.reads[1:]
	}
	return b, nil
}

func (f *fakeClipboard) Write(_ context.Context, _ clipx.Format, b []byte) (<-chan struct{}, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return nil, f.writeErr
	}
	f.written = string(b)
	return nil, nil
}

func (f *fakeClipboard) Sensitive(ctx context.Context) (bool, error) {
	f.called("Sensitive")
	f.mu.Lock()
	defer f.mu.Unlock()
	d, _ := ctx.Deadline()
	f.deadlines = append(f.deadlines, d)
	return f.sensitive, f.sensitiveErr
}

func (f *fakeClipboard) Watch(_ context.Context, _ clipx.Format) <-chan clipx.Data {
	f.called("Watch")
	return f.changes
}

func TestSaveCurrent(t *testing.T) {
	t.Parallel()

	errFake := errors.New("no answer")
	tests := []struct {
		name string
		clip *fakeClipboard
		want []string
	}{
		{name: "saved", clip: &fakeClipboard{reads: []string{"copied"}}, want: []string{"copied"}},
		{name: "sensitive", clip: &fakeClipboard{reads: []string{"secret"}, sensitive: true}},
		{name: "check fails", clip: &fakeClipboard{reads: []string{"secret"}, sensitiveErr: errFake}},
		{name: "changed between reads", clip: &fakeClipboard{reads: []string{"secret", "other"}}},
		{name: "blank", clip: &fakeClipboard{reads: []string{" \t\n"}}},
		{name: "read fails", clip: &fakeClipboard{readErr: errFake}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			history := &mockWriter{}
			saveCurrent(t.Context(), tt.clip, history)
			latest := time.Now().Add(time.Second)

			if !slices.Equal(history.items, tt.want) {
				t.Errorf("saved %q, want %q", history.items, tt.want)
			}
			for _, d := range tt.clip.deadlines {
				if d.IsZero() || d.After(latest) || !d.Equal(tt.clip.deadlines[0]) {
					t.Errorf("deadlines = %v, want one shared by all calls, at most 1 s away", tt.clip.deadlines)
				}
			}
		})
	}
}

func TestHandleSelection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		payload  string
		writeErr error
		want     string
	}{
		{name: "empty", payload: ""},
		{name: "spaces", payload: "  "},
		{name: "whitespace", payload: "\t\n"},
		{name: "text", payload: "hello", want: "hello"},
		{name: "publish fails", payload: "hello", writeErr: errWrite},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fc := &fakeClipboard{writeErr: tt.writeErr}
			if err := HandleSelection(fc)([]byte(tt.payload)); !errors.Is(err, tt.writeErr) {
				t.Fatalf("handle(%q) error = %v, want %v", tt.payload, err, tt.writeErr)
			}
			if fc.written != tt.want {
				t.Fatalf("clipboard = %q, want %q", fc.written, tt.want)
			}
		})
	}
}

func TestWriteSelection(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "homie.sock")
	if err := WriteSelection(path, "x"); !errors.Is(err, ipc.ErrDaemonUnavailable) {
		t.Fatalf("no daemon: error = %v, want %v", err, ipc.ErrDaemonUnavailable)
	}

	ln, err := ipc.Listen(path)
	if err != nil {
		t.Fatalf("Listen() failed: %v", err)
	}
	ctx := t.Context()
	got := make(chan string, 1)
	go func() {
		_ = ipc.Serve(ctx, ln, path, func(payload []byte) error {
			got <- string(payload)
			return nil
		})
	}()

	if err := WriteSelection(path, "hello"); err != nil {
		t.Fatalf("WriteSelection() failed: %v", err)
	}
	if text := <-got; text != "hello" {
		t.Fatalf("daemon got %q, want %q", text, "hello")
	}
}

func startDaemon(t *testing.T, ctx context.Context, fc *fakeClipboard, history Writer) (string, <-chan error) {
	t.Helper()
	// t.TempDir contains the test name, which can make the socket path too long on macOS
	dir, err := os.MkdirTemp("", "homie-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "homie.sock")
	ln, err := ipc.Listen(path)
	if err != nil {
		t.Fatalf("Listen() failed: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- RunDaemon(ctx, fc, history, ln, path) }()
	return path, done
}

func TestRunDaemon(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	fc := &fakeClipboard{reads: []string{"present"}, changes: make(chan clipx.Data)}
	history := &syncWriter{}
	path, done := startDaemon(t, ctx, fc, history)

	fc.changes <- text("copied")
	fc.changes <- clipx.Data{Format: clipx.FmtText, Bytes: []byte("secret"), Sensitive: true}
	fc.changes <- text(" ") // received only after the items before it are handled
	if got, want := history.saved(), []string{"present", "copied"}; !slices.Equal(got, want) {
		t.Fatalf("saved %q, want %q", got, want)
	}

	if err := WriteSelection(path, "picked"); err != nil {
		t.Fatalf("WriteSelection() failed: %v", err)
	}
	fc.mu.Lock()
	written := fc.written
	fc.mu.Unlock()
	if written != "picked" {
		t.Errorf("clipboard = %q, want %q", written, "picked")
	}
	if got, want := history.saved(), []string{"present", "copied"}; !slices.Equal(got, want) {
		t.Fatalf("before the report: saved %q, want %q", got, want)
	}
	fc.changes <- text("picked") // our own pick, reported by Watch
	fc.changes <- text(" ")
	if got, want := history.saved(), []string{"present", "copied", "picked"}; !slices.Equal(got, want) {
		t.Fatalf("saved %q, want %q", got, want)
	}

	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatalf("RunDaemon() = %v, want nil", err)
	}
	if err := WriteSelection(path, "late"); !errors.Is(err, ipc.ErrDaemonUnavailable) {
		t.Fatalf("after shutdown: error = %v, want %v", err, ipc.ErrDaemonUnavailable)
	}
}

func TestRunDaemon_WatchEnds(t *testing.T) {
	t.Parallel()

	fc := &fakeClipboard{changes: make(chan clipx.Data)}
	close(fc.changes)
	_, done := startDaemon(t, t.Context(), fc, &syncWriter{})
	if err := waitDone(t, done); !errors.Is(err, errWatchEnded) {
		t.Fatalf("RunDaemon() = %v, want %v", err, errWatchEnded)
	}
}

func TestRunDaemon_PickWhileClipboardHangs(t *testing.T) {
	t.Parallel()

	for _, method := range []string{"Watch", "Read", "Sensitive"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			hanging := make(chan struct{}, 2) // Read is called twice
			fc := &fakeClipboard{reads: []string{"present"}, onCall: func(m string) {
				if m == method {
					hanging <- struct{}{}
					<-ctx.Done()
				}
			}}
			path, done := startDaemon(t, ctx, fc, &syncWriter{})
			<-hanging
			if err := WriteSelection(path, "picked"); err != nil {
				t.Fatalf("WriteSelection() failed: %v", err)
			}
			fc.mu.Lock()
			written := fc.written
			fc.mu.Unlock()
			if written != "picked" {
				t.Errorf("clipboard = %q, want %q", written, "picked")
			}
			cancel()
			if err := waitDone(t, done); err != nil {
				t.Fatalf("RunDaemon() = %v, want nil", err)
			}
		})
	}
}

func TestRunDaemon_GivesUp(t *testing.T) {
	t.Parallel()

	fc := &fakeClipboard{changes: make(chan clipx.Data, maxSaveFailures)}
	for range maxSaveFailures {
		fc.changes <- text("copied")
	}
	path, done := startDaemon(t, t.Context(), fc, &syncWriter{fail: true})

	if err := waitDone(t, done); !errors.Is(err, errWrite) {
		t.Fatalf("RunDaemon() = %v, want wrapping %v", err, errWrite)
	}
	if err := WriteSelection(path, "late"); !errors.Is(err, ipc.ErrDaemonUnavailable) {
		t.Fatalf("after giving up: error = %v, want %v", err, ipc.ErrDaemonUnavailable)
	}
}
