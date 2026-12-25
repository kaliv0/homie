package clipboard

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	gclip "golang.design/x/clipboard"

	"github.com/kaliv0/homie/internal/ipc"
)

var errWrite = errors.New("write failed")

// mockWriter records writes -> returns errWrite on call number failOn (0 means never).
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

func text(s string) gclip.Data {
	return gclip.Data{Format: gclip.FmtText, Bytes: []byte(s)}
}

// assertTrackClipboardDone waits for TrackClipboard to finish and expects a nil error.
func assertTrackClipboardDone(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("TrackClipboard did not return")
	}
}

func TestTrackClipboard(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		in        []gclip.Data
		failOn    int
		want      []string
		wantErr   bool
		wantCalls int
	}{
		{name: "receives items", in: []gclip.Data{text("item1"), text("item2"), text("item3")},
			want: []string{"item1", "item2", "item3"}, wantCalls: 3},
		{name: "no items", wantCalls: 0},
		{name: "skips nil", in: []gclip.Data{{Format: gclip.FmtText}}, wantCalls: 0},
		{name: "skips empty", in: []gclip.Data{text("")}, wantCalls: 0},
		{name: "skips spaces", in: []gclip.Data{text("   ")}, wantCalls: 0},
		{name: "skips sensitive", in: []gclip.Data{{Format: gclip.FmtText, Bytes: []byte("secret"), Sensitive: true}},
			wantCalls: 0},
		{name: "skips tabs and newlines", in: []gclip.Data{text("\t\n\r ")}, wantCalls: 0},
		{name: "keeps whitespace padded content", in: []gclip.Data{text("  hello  ")},
			want: []string{"  hello  "}, wantCalls: 1},
		{name: "empty item skipped continues", in: []gclip.Data{text("first"), text("  "), text("after-empty")},
			want: []string{"first", "after-empty"}, wantCalls: 2},
		{name: "write error", in: []gclip.Data{text("data")}, failOn: 1,
			wantErr: true, wantCalls: 1},
		{name: "write error on second item", in: []gclip.Data{text("first"), text("second"), text("third")}, failOn: 2,
			want: []string{"first"}, wantErr: true, wantCalls: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ch := make(chan gclip.Data, len(tt.in))
			for _, item := range tt.in {
				ch <- item
			}
			close(ch)

			writer := &mockWriter{failOn: tt.failOn}
			err := TrackClipboard(t.Context(), writer, ch)

			if tt.wantErr {
				if !errors.Is(err, errWrite) {
					t.Fatalf("expected write error, got %v", err)
				}
			} else if err != nil {
				t.Fatalf("TrackClipboard() failed: %v", err)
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

func TestTrackClipboard_ContextCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())

	done := make(chan error, 1)
	go func() {
		done <- TrackClipboard(ctx, &mockWriter{}, make(chan gclip.Data))
	}()

	cancel()
	assertTrackClipboardDone(t, done)
}

func TestTrackClipboard_ChannelClose(t *testing.T) {
	t.Parallel()
	ch := make(chan gclip.Data)

	done := make(chan error, 1)
	go func() {
		done <- TrackClipboard(t.Context(), &mockWriter{}, ch)
	}()

	close(ch)
	assertTrackClipboardDone(t, done)
}

func TestTrackClipboard_ContextCancelDuringItems(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())

	ch := make(chan gclip.Data)
	writer := &mockWriter{}

	done := make(chan error, 1)
	go func() {
		done <- TrackClipboard(ctx, writer, ch)
	}()

	ch <- text("before-cancel")
	cancel()
	assertTrackClipboardDone(t, done)

	if len(writer.items) != 1 {
		t.Errorf("expected 1 item processed before cancel, got %d", len(writer.items))
	}
}

// failingWriter fails while fail is true.
type failingWriter struct{ fail bool }

func (f *failingWriter) Write([]byte) error {
	if f.fail {
		return errWrite
	}
	return nil
}

func TestHistoryWriter(t *testing.T) {
	t.Parallel()

	inner := &failingWriter{fail: true}
	gaveUp := 0
	s := NewHistoryWriter(inner, func() { gaveUp++ })

	// Failures are swallowed; a success resets the count.
	for range maxSaveFailures - 1 {
		if err := s.Write([]byte("x")); err != nil {
			t.Fatalf("Write() = %v, want nil", err)
		}
	}
	inner.fail = false
	_ = s.Write([]byte("x"))
	inner.fail = true
	for range maxSaveFailures - 1 {
		_ = s.Write([]byte("x"))
	}
	if gaveUp != 0 || s.Err() != nil {
		t.Fatalf("gave up early: giveUp=%d Err=%v", gaveUp, s.Err())
	}

	_ = s.Write([]byte("x"))
	if gaveUp != 1 {
		t.Fatalf("giveUp called %d times, want 1", gaveUp)
	}
	if !errors.Is(s.Err(), errWrite) {
		t.Fatalf("Err() = %v, want wrapping %v", s.Err(), errWrite)
	}
}

type fakeClipboard struct {
	mu           sync.Mutex
	text         []byte
	readErr      error
	writeErr     error
	sensitive    bool
	sensitiveErr error
	reads        int
}

func (f *fakeClipboard) Read(context.Context, gclip.Format) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return slices.Clone(f.text), f.readErr
}

func (f *fakeClipboard) Write(_ context.Context, _ gclip.Format, b []byte) (<-chan struct{}, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return nil, f.writeErr
	}
	f.text = slices.Clone(b)
	return nil, nil
}

func (f *fakeClipboard) Sensitive(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sensitive, f.sensitiveErr
}

func (f *fakeClipboard) set(update func(f *fakeClipboard)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	update(f)
}

func (f *fakeClipboard) readCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

func TestWatcher_poll(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		last    string
		text    string
		readErr error
		wantOK  bool
	}{
		{name: "new text", last: "old", text: "new", wantOK: true},
		{name: "unchanged", last: "same", text: "same"},
		{name: "blank", text: " \t\n"},
		{name: "read error", text: "new", readErr: errors.New("no display")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := &Watcher{
				last:    []byte(tt.last),
				sysClip: &fakeClipboard{text: []byte(tt.text), readErr: tt.readErr},
			}
			got, ok := w.poll(context.Background())
			if ok != tt.wantOK {
				t.Fatalf("poll() ok = %v, want %v", ok, tt.wantOK)
			}
			if ok && (string(got) != tt.text || string(w.last) != tt.text) {
				t.Fatalf("poll() = %q, last = %q, want both %q", got, w.last, tt.text)
			}
		})
	}
}

func TestWatcher_Watch(t *testing.T) {
	t.Parallel()

	fc := &fakeClipboard{text: []byte("unknown"), sensitiveErr: errors.New("timeout")}
	w := &Watcher{sysClip: fc}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := w.Watch(ctx)

	deadline := time.Now().Add(2 * time.Second)
	// the second read means the first round, including its failed Sensitive check, is done
	for fc.readCount() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	fc.set(func(f *fakeClipboard) { f.text, f.sensitiveErr, f.sensitive = []byte("secret"), nil, true })

	select {
	case got := <-changes:
		if string(got.Bytes) != "secret" || !got.Sensitive {
			t.Fatalf("got %q sensitive=%v, want %q sensitive=true", got.Bytes, got.Sensitive, "secret")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no change reported")
	}

	cancel()
	for range changes {
	}
}

func TestWatcher_Publish(t *testing.T) {
	t.Parallel()

	fc := &fakeClipboard{}
	w := &Watcher{sysClip: fc}
	if err := w.Publish([]byte("mine")); err != nil {
		t.Fatalf("Publish() failed: %v", err)
	}
	if _, ok := w.poll(context.Background()); ok {
		t.Fatal("published text reported as a change")
	}

	fc.set(func(f *fakeClipboard) { f.writeErr = errors.New("denied") })
	if err := w.Publish([]byte("other")); err == nil {
		t.Fatal("expected Publish error")
	}
}

func TestHandleSelection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		payload   string
		writeErr  error
		wantErr   bool
		wantSaved []string
	}{
		{name: "empty", payload: ""},
		{name: "spaces", payload: "  "},
		{name: "whitespace", payload: "\t\n"},
		{name: "text", payload: "hello", wantSaved: []string{"hello"}},
		{name: "publish fails", payload: "hello", writeErr: errors.New("denied"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fc := &fakeClipboard{writeErr: tt.writeErr}
			history := &mockWriter{}
			err := HandleSelection(&Watcher{sysClip: fc}, history)([]byte(tt.payload))
			if (err != nil) != tt.wantErr {
				t.Fatalf("handle(%q) error = %v, wantErr %v", tt.payload, err, tt.wantErr)
			}
			if !slices.Equal(history.items, tt.wantSaved) {
				t.Fatalf("saved %q, want %q", history.items, tt.wantSaved)
			}
			if tt.wantSaved != nil && string(fc.text) != tt.payload {
				t.Fatalf("clipboard = %q, want %q", fc.text, tt.payload)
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

func (s *syncWriter) has(item string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.items, item)
}

func startDaemon(t *testing.T, ctx context.Context, fc *fakeClipboard, history Writer) (string, <-chan error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "homie.sock")
	ln, err := ipc.Listen(path)
	if err != nil {
		t.Fatalf("Listen() failed: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- RunDaemon(ctx, &Watcher{sysClip: fc}, history, ln, path) }()
	return path, done
}

func waitDone(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("RunDaemon did not return")
		return nil
	}
}

func TestRunDaemon(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	fc := &fakeClipboard{text: []byte("copied")}
	history := &syncWriter{}
	path, done := startDaemon(t, ctx, fc, history)

	deadline := time.Now().Add(2 * time.Second)
	for !history.has("copied") {
		if time.Now().After(deadline) {
			t.Fatal("clipboard change was not saved")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := WriteSelection(path, "picked"); err != nil {
		t.Fatalf("WriteSelection() failed: %v", err)
	}
	if !history.has("picked") {
		t.Fatal("selection was not saved")
	}
	var clip string
	fc.set(func(f *fakeClipboard) { clip = string(f.text) })
	if clip != "picked" {
		t.Errorf("clipboard = %q, want %q", clip, "picked")
	}

	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatalf("RunDaemon() = %v, want nil", err)
	}
	if err := WriteSelection(path, "late"); !errors.Is(err, ipc.ErrDaemonUnavailable) {
		t.Fatalf("after shutdown: error = %v, want %v", err, ipc.ErrDaemonUnavailable)
	}
}

func TestRunDaemon_GivesUp(t *testing.T) {
	t.Parallel()

	path, done := startDaemon(t, t.Context(), &fakeClipboard{}, &syncWriter{fail: true})
	for i := range maxSaveFailures {
		if err := WriteSelection(path, fmt.Sprintf("item-%d", i)); err != nil {
			t.Fatalf("WriteSelection(%d) failed: %v", i, err)
		}
	}

	if err := waitDone(t, done); !errors.Is(err, errWrite) {
		t.Fatalf("RunDaemon() = %v, want wrapping %v", err, errWrite)
	}
	if err := WriteSelection(path, "late"); !errors.Is(err, ipc.ErrDaemonUnavailable) {
		t.Fatalf("after giving up: error = %v, want %v", err, ipc.ErrDaemonUnavailable)
	}
}
