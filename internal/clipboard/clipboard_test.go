package clipboard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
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
		wantErr   bool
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
			wantErr: true, wantCalls: 1},
		{name: "write error on second item", in: []clipx.Data{text("first"), text("second"), text("third")}, failOn: 2,
			want: []string{"first"}, wantErr: true, wantCalls: 2},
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
			err := TrackClipboard(t.Context(), writer, &lastPick{}, ch)

			wantErr := errWatchEnded // ch is closed after the items
			if tt.wantErr {
				wantErr = errWrite
			}
			if !errors.Is(err, wantErr) {
				t.Fatalf("TrackClipboard() = %v, want %v", err, wantErr)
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
		if err := TrackClipboard(ctx, &mockWriter{}, &lastPick{}, changes); err != nil {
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
			go func() { done <- TrackClipboard(ctx, writer, &lastPick{}, ch) }()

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

func TestHistoryWriter(t *testing.T) {
	t.Parallel()

	inner := &syncWriter{fail: true}
	gaveUp := 0
	s := NewHistoryWriter(inner, func() { gaveUp++ })

	// Failures are swallowed, and a success resets the count.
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
	onCall  func(method string) // runs first in every call, may block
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
	f.called("Write")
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
			saveCurrent(t.Context(), tt.clip, NewHistoryWriter(history, func() {}), &lastPick{})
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
			err := HandleSelection(fc, history, &lastPick{})([]byte(tt.payload))
			if (err != nil) != tt.wantErr {
				t.Fatalf("handle(%q) error = %v, wantErr %v", tt.payload, err, tt.wantErr)
			}
			if !slices.Equal(history.items, tt.wantSaved) {
				t.Fatalf("saved %q, want %q", history.items, tt.wantSaved)
			}
			if tt.wantSaved != nil && fc.written != tt.payload {
				t.Fatalf("clipboard = %q, want %q", fc.written, tt.payload)
			}
		})
	}
}

// Each step is an action and its text. All of them share one clipboard, history and lastPick.
func TestLastPick(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		steps string
		want  string
	}{
		{name: "own report skipped", steps: "pick:P report:P", want: "P"},
		{name: "only the first report skipped", steps: "pick:P report:P report:P", want: "P P"},
		{name: "copy in between", steps: "pick:P report:X report:P", want: "P X P"},
		{name: "two picks, both reported", steps: "pick:P pick:Q report:P report:Q", want: "P Q P Q"},
		{name: "just before the lifetime ends", steps: "pick:P wait:4999ms report:P", want: "P"},
		{name: "after the lifetime", steps: "pick:P wait:5s report:P", want: "P P"},
		{name: "slow write and save", steps: "slowpick:P wait:4s report:P", want: "P"},
		{name: "copies do not set it", steps: "report:P report:P", want: "P P"},
		{name: "sensitive clears it", steps: "pick:P secret:S report:P", want: "P P"},
		{name: "blank clears it", steps: "pick:P report: report:P", want: "P P"},
		{name: "failed write not remembered", steps: "failpick:P report:P", want: "P"},
		{name: "failed write keeps the last pick", steps: "pick:P failpick:Q report:P", want: "P"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var last lastPick
				var delay time.Duration
				fc := &fakeClipboard{onCall: func(string) { time.Sleep(delay) }}
				saved := &mockWriter{}
				history := writerFunc(func(item []byte) error {
					time.Sleep(delay)
					return saved.Write(item)
				})
				for step := range strings.SplitSeq(tt.steps, " ") {
					action, arg, _ := strings.Cut(step, ":")
					delay, fc.writeErr = 0, nil
					var err, wantErr error
					switch action {
					case "failpick":
						fc.writeErr, wantErr = errWrite, errWrite
						err = HandleSelection(fc, history, &last)([]byte(arg))
					case "slowpick":
						delay = lastPickTTL
						err = HandleSelection(fc, history, &last)([]byte(arg))
					case "pick":
						err = HandleSelection(fc, history, &last)([]byte(arg))
					case "report":
						err = saveChange(history, &last, text(arg))
					case "secret":
						item := text(arg)
						item.Sensitive = true
						err = saveChange(history, &last, item)
					case "wait":
						var d time.Duration
						d, err = time.ParseDuration(arg)
						time.Sleep(d)
					default:
						t.Fatalf("unknown step %q", step)
					}
					if !errors.Is(err, wantErr) {
						t.Fatalf("%s: error = %v, want %v", step, err, wantErr)
					}
				}
				if got := strings.Join(saved.items, " "); got != tt.want {
					t.Errorf("saved %q, want %q", got, tt.want)
				}
			})
		})
	}
}

func TestLastPick_ReportDuringPick(t *testing.T) {
	t.Parallel()

	for _, stage := range []string{"write", "save"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			var last lastPick
			entered, release := make(chan struct{}, 2), make(chan struct{}) // a second save must not block
			block := func() {
				entered <- struct{}{}
				<-release
			}
			fc := &fakeClipboard{}
			saved := &syncWriter{}
			var history Writer = saved
			if stage == "write" {
				fc.onCall = func(string) { block() }
			} else {
				history = writerFunc(func(item []byte) error {
					block()
					return saved.Write(item)
				})
			}
			changes := make(chan clipx.Data)
			go func() { _ = TrackClipboard(t.Context(), history, &last, changes) }()
			picked := make(chan error, 1)
			go func() { picked <- HandleSelection(fc, history, &last)([]byte("P")) }()

			<-entered
			changes <- text("P")
			select {
			case changes <- text(" "): // received only after the report is handled
				t.Error("report was handled before the pick finished")
			case <-time.After(20 * time.Millisecond):
			}
			close(release)
			if err := waitDone(t, picked); err != nil {
				t.Fatalf("pick failed: %v", err)
			}
			changes <- text(" ")
			if got := saved.saved(); !slices.Equal(got, []string{"P"}) {
				t.Errorf("saved %q, want one P", got)
			}
		})
	}
}

// The pick lands between the last startup read and the startup save.
func TestLastPick_PickDuringStartupSave(t *testing.T) {
	t.Parallel()

	var last lastPick
	history := &mockWriter{}
	w := NewHistoryWriter(history, func() {})
	fc := &fakeClipboard{reads: []string{"X"}}
	reads := 0
	fc.onCall = func(method string) {
		if method != "Read" {
			return
		}
		if reads++; reads == 2 {
			if err := HandleSelection(fc, w, &last)([]byte("P")); err != nil {
				t.Errorf("pick failed: %v", err)
			}
		}
	}
	saveCurrent(t.Context(), fc, w, &last)
	if err := saveChange(w, &last, text("P")); err != nil {
		t.Fatalf("saveChange() = %v, want nil", err)
	}
	if want := []string{"P", "X", "P"}; !slices.Equal(history.items, want) {
		t.Errorf("saved %q, want %q", history.items, want)
	}
}

func TestLastPick_FailingSaveCountsOnce(t *testing.T) {
	t.Parallel()

	var last lastPick
	w := NewHistoryWriter(&syncWriter{fail: true}, func() {})
	if err := HandleSelection(&fakeClipboard{}, w, &last)([]byte("P")); err != nil {
		t.Fatalf("pick failed: %v", err)
	}
	if err := saveChange(w, &last, text("P")); err != nil {
		t.Fatalf("saveChange() = %v, want nil", err)
	}
	if got := w.fails.Load(); got != 1 {
		t.Errorf("counted %d failures, want 1", got)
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
	fc.changes <- text("picked") // our own pick, reported by Watch
	fc.changes <- text(" ")
	if got, want := history.saved(), []string{"present", "copied", "picked"}; !slices.Equal(got, want) {
		t.Fatalf("saved %q, want %q", got, want)
	}
	if fc.written != "picked" {
		t.Errorf("clipboard = %q, want %q", fc.written, "picked")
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
			history := &syncWriter{}
			path, done := startDaemon(t, ctx, fc, history)
			<-hanging
			if err := WriteSelection(path, "picked"); err != nil {
				t.Fatalf("WriteSelection() failed: %v", err)
			}
			if got := history.saved(); !slices.Equal(got, []string{"picked"}) {
				t.Fatalf("saved %q, want only the pick", got)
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
