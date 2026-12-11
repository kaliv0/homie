// Package ipc is the Unix-socket protocol between Homie CLI and the daemon.
package ipc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

const (
	socketFilePerm = 0o600
	socketDirPerm  = 0o700
	maxPayload     = 16 << 20 // 16 MiB
	dialTimeout    = time.Second
	frameTimeout   = 5 * time.Second
	acceptRetry    = 100 * time.Millisecond
)

// ErrDaemonUnavailable means the CLI could not reach the daemon socket.
var ErrDaemonUnavailable = errors.New("homie daemon is not running (run: homie restart)")

// Handle applies a clipboard set request from a CLI client.
type Handle func(payload []byte) error

// Listen binds the Unix socket at path, replacing a stale socket file.
func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), socketDirPerm); err != nil {
		return nil, fmt.Errorf("ipc: create socket dir: %w", err)
	}
	_ = os.Remove(path)

	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("ipc: listen %q: %w", path, err)
	}
	if err := os.Chmod(path, socketFilePerm); err != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("ipc: chmod socket: %w", err)
	}
	return ln, nil
}

// Serve accepts connections on ln until ctx is done or ln is closed.
// path is removed when Serve returns.
func Serve(ctx context.Context, ln net.Listener, path string, handle Handle) error {
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer func() {
		stop()
		_ = ln.Close()
		_ = os.Remove(path)
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return fmt.Errorf("ipc: accept: %w", err)
			}
			// e.g. EMFILE: wait and retry on the same listener.
			time.Sleep(acceptRetry)
			continue
		}
		go serveConn(conn, handle)
	}
}

func serveConn(conn net.Conn, handle Handle) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(frameTimeout))

	payload, err := readFrame(conn)
	if err == nil {
		err = handle(payload)
	}
	if err != nil {
		_ = writeFrame(conn, []byte(err.Error()))
		return
	}
	_ = writeFrame(conn, nil)
}

// Call sends payload to the daemon and waits for an empty OK response.
func Call(path string, payload []byte) error {
	if len(payload) > maxPayload {
		return fmt.Errorf("ipc: payload too large (%d bytes)", len(payload))
	}

	conn, err := net.DialTimeout("unix", path, dialTimeout)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDaemonUnavailable, err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(frameTimeout))

	if err := writeFrame(conn, payload); err != nil {
		return fmt.Errorf("ipc: write request: %w", err)
	}
	resp, err := readFrame(conn)
	if err != nil {
		return fmt.Errorf("ipc: read response: %w", err)
	}
	if len(resp) > 0 {
		return errors.New(string(resp))
	}
	return nil
}

func writeFrame(w io.Writer, b []byte) error {
	if len(b) > maxPayload {
		return fmt.Errorf("frame too large (%d bytes)", len(b))
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(b)))
	bufs := net.Buffers{hdr[:], b}
	_, err := bufs.WriteTo(w)
	return err
}

func readFrame(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > maxPayload {
		return nil, fmt.Errorf("frame too large (%d bytes)", n)
	}
	if n == 0 {
		return nil, nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}
