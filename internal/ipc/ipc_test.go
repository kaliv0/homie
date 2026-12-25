package ipc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// listen binds a socket in a temp dir and closes it after the test.
func listen(t *testing.T) (string, net.Listener) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "homie.sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatalf("Listen() failed: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return path, ln
}

func startServer(t *testing.T, handle Handle) (path string, stop func() error) {
	t.Helper()
	path, ln := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- Serve(ctx, ln, path, handle) }()

	stop = func() error {
		cancel()
		select {
		case err := <-errCh:
			return err
		case <-time.After(time.Second):
			t.Fatal("Serve did not return")
			return nil
		}
	}
	t.Cleanup(func() { cancel() })
	return path, stop
}

func TestCallServe_roundTrip(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var got []byte
	path, stop := startServer(t, func(payload []byte) error {
		mu.Lock()
		got = append([]byte(nil), payload...)
		mu.Unlock()
		return nil
	})

	payload := []byte("hello\nworld")
	if err := Call(path, payload); err != nil {
		t.Fatalf("Call() failed: %v", err)
	}
	mu.Lock()
	if !bytes.Equal(got, payload) {
		t.Fatalf("handler got %q, want %q", got, payload)
	}
	mu.Unlock()

	if err := stop(); err != nil {
		t.Fatalf("Serve() failed: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected socket removed after Serve returns, stat err = %v", err)
	}
}

func TestCallServe_handlerError(t *testing.T) {
	t.Parallel()

	path, stop := startServer(t, func([]byte) error { return errors.New("boom") })
	if err := Call(path, []byte("x")); err == nil || err.Error() != "boom" {
		t.Fatalf("Call() error = %v, want boom", err)
	}
	if err := stop(); err != nil {
		t.Fatalf("Serve() failed: %v", err)
	}
}

func TestCall_payloadTooLarge(t *testing.T) {
	t.Parallel()

	err := Call(filepath.Join(t.TempDir(), "unused.sock"), make([]byte, maxPayload+1))
	if err == nil || errors.Is(err, ErrDaemonUnavailable) {
		t.Fatalf("Call() error = %v, want payload too large", err)
	}
}

func TestCall_noResponse(t *testing.T) {
	t.Parallel()

	path, ln := listen(t)
	go func() {
		if conn, err := ln.Accept(); err == nil {
			_ = conn.Close()
		}
	}()

	if err := Call(path, []byte("x")); err == nil {
		t.Fatal("expected error when the server closes without replying")
	}
}

func TestCall_daemonDown(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "missing.sock")
	err := Call(path, []byte("x"))
	if !errors.Is(err, ErrDaemonUnavailable) {
		t.Fatalf("Call() error = %v, want %v", err, ErrDaemonUnavailable)
	}
}

func TestListen_bindsSocket(t *testing.T) {
	t.Parallel()

	path, _ := listen(t)

	conn, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatalf("Dial() failed: %v", err)
	}
	_ = conn.Close()
}

func TestListen_errors(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(filepath.Join(file, "homie.sock")); err == nil {
		t.Error("parent is a file: expected error, got nil")
	}

	readOnly := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(readOnly, 0o500); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if _, err := Listen(filepath.Join(readOnly, "homie.sock")); err == nil {
			t.Error("read-only dir: expected error, got nil")
		}
	}
}

type fakeListener struct {
	net.Listener
	errs []error
}

func (l *fakeListener) Accept() (net.Conn, error) {
	if len(l.errs) == 0 {
		return nil, net.ErrClosed
	}
	err := l.errs[0]
	l.errs = l.errs[1:]
	return nil, err
}

func (l *fakeListener) Close() error { return nil }

func TestServe_acceptErrors(t *testing.T) {
	t.Parallel()

	ln := &fakeListener{errs: []error{errors.New("too many open files")}}
	err := Serve(context.Background(), ln, filepath.Join(t.TempDir(), "homie.sock"), nil)
	if !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Serve() error = %v, want net.ErrClosed after the retry", err)
	}
}

func TestReadWriteFrame(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		payload []byte
		want    []byte
	}{
		{"text", []byte("abc"), []byte("abc")},
		{"empty reads back nil", nil, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := writeFrame(&buf, tt.payload); err != nil {
				t.Fatalf("writeFrame() failed: %v", err)
			}
			got, err := readFrame(&buf)
			if err != nil {
				t.Fatalf("readFrame() failed: %v", err)
			}
			if !bytes.Equal(got, tt.want) || (tt.want == nil && got != nil) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFrame_errors(t *testing.T) {
	t.Parallel()

	if err := writeFrame(io.Discard, make([]byte, maxPayload+1)); err == nil {
		t.Error("writeFrame: expected error for an oversized frame")
	}

	var oversized [4]byte
	binary.BigEndian.PutUint32(oversized[:], maxPayload+1)
	var short [4]byte
	binary.BigEndian.PutUint32(short[:], 5)

	for name, input := range map[string][]byte{
		"truncated header": {0, 0},
		"oversized length": oversized[:],
		"truncated body":   append(short[:], 'a', 'b'),
	} {
		if _, err := readFrame(bytes.NewReader(input)); err == nil {
			t.Errorf("readFrame %s: expected error, got nil", name)
		}
	}
}
