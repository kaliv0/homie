package ipc

import (
	"bytes"
	"context"
	"errors"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestCallServe_roundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "homie.sock")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ln, err := Listen(path)
	if err != nil {
		t.Fatalf("Listen() failed: %v", err)
	}

	var mu sync.Mutex
	var got []byte
	errCh := make(chan error, 1)
	go func() {
		errCh <- Serve(ctx, ln, path, func(payload []byte) error {
			mu.Lock()
			got = append([]byte(nil), payload...)
			mu.Unlock()
			return nil
		})
	}()

	payload := []byte("hello\nworld")
	if err := Call(path, payload); err != nil {
		t.Fatalf("Call() failed: %v", err)
	}

	mu.Lock()
	if !bytes.Equal(got, payload) {
		t.Fatalf("handler got %q, want %q", got, payload)
	}
	mu.Unlock()

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Serve() failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return")
	}
}

func TestCallServe_handlerError(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "homie.sock")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ln, err := Listen(path)
	if err != nil {
		t.Fatalf("Listen() failed: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- Serve(ctx, ln, path, func([]byte) error {
			return errors.New("boom")
		})
	}()

	err = Call(path, []byte("x"))
	if err == nil || err.Error() != "boom" {
		t.Fatalf("Call() error = %v, want boom", err)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Serve() failed: %v", err)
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

	path := filepath.Join(t.TempDir(), "homie.sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatalf("Listen() failed: %v", err)
	}
	defer func() { _ = ln.Close() }()

	conn, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatalf("Dial() failed: %v", err)
	}
	_ = conn.Close()
}

func TestReadWriteFrame(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	want := []byte("abc")
	if err := writeFrame(&buf, want); err != nil {
		t.Fatalf("writeFrame() failed: %v", err)
	}
	got, err := readFrame(&buf)
	if err != nil {
		t.Fatalf("readFrame() failed: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	buf.Reset()
	if err := writeFrame(&buf, nil); err != nil {
		t.Fatalf("writeFrame(nil) failed: %v", err)
	}
	got, err = readFrame(&buf)
	if err != nil {
		t.Fatalf("readFrame() empty failed: %v", err)
	}
	if got != nil {
		t.Fatalf("got %q, want nil", got)
	}
}
