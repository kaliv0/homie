package daemon

import (
	"errors"
	"fmt"
	"net"
	"os"
	"testing"

	"github.com/kaliv0/homie/internal/config"
)

// deadPID is assumed to belong to no running process.
const deadPID = 999999

// TestMain pins XDG_RUNTIME_DIR to one temp dir before the first config.PIDPath() call.
// PIDPath is resolved once per process (like DBPath), so all tests share this dir.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "homie-daemon-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = os.Setenv("XDG_RUNTIME_DIR", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// setup returns the pidfile and socket paths and removes both after the test.
func setup(t *testing.T) (pidPath, sockPath string) {
	t.Helper()
	pidPath, err := config.PIDPath()
	if err != nil {
		t.Fatalf("PIDPath() failed: %v", err)
	}
	sockPath, err = config.SocketPath()
	if err != nil {
		t.Fatalf("SocketPath() failed: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Remove(pidPath)
		_ = os.Remove(sockPath)
	})
	return pidPath, sockPath
}

func writePIDFile(t *testing.T, path string, pid int) {
	t.Helper()
	if err := os.WriteFile(path, fmt.Appendf(nil, "%d\n", pid), pidFilePerm); err != nil {
		t.Fatalf("failed to write pidfile: %v", err)
	}
}

func TestAcquire_Release(t *testing.T) {
	setup(t)

	lock, err := Acquire()
	if err != nil {
		t.Fatalf("Acquire() failed: %v", err)
	}

	running, pid, err := Status()
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if !running || pid != os.Getpid() {
		t.Fatalf("expected running with pid %d, got running=%v pid=%d", os.Getpid(), running, pid)
	}

	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}

	running, _, err = Status()
	if err != nil {
		t.Fatalf("Status() after release failed: %v", err)
	}
	if running {
		t.Fatal("expected not running after release")
	}
}

func TestAcquire_AlreadyRunning(t *testing.T) {
	setup(t)

	lock, err := Acquire()
	if err != nil {
		t.Fatalf("first Acquire() failed: %v", err)
	}
	t.Cleanup(func() { _ = lock.Release() })

	_, err = Acquire()
	if !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("expected ErrAlreadyRunning, got %v", err)
	}
}

func TestStop_NoPidfile(t *testing.T) {
	setup(t)

	if err := Stop(); err != nil {
		t.Fatalf("Stop() with no pidfile failed: %v", err)
	}
}

func TestStop_StalePidfile(t *testing.T) {
	path, _ := setup(t)
	writePIDFile(t, path, deadPID)

	if err := Stop(); err != nil {
		t.Fatalf("Stop() with stale pid failed: %v", err)
	}
}

func TestStatus_UnlockedPidfile(t *testing.T) {
	tests := []struct {
		name string
		pid  int
	}{
		{"dead pid", deadPID},
		{"live pid", os.Getpid()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, _ := setup(t)
			writePIDFile(t, path, tt.pid)

			running, _, err := Status()
			if err != nil {
				t.Fatalf("Status() failed: %v", err)
			}
			if running {
				t.Fatal("expected unlocked pidfile to report not running")
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("expected stale pidfile to remain: %v", err)
			}
		})
	}
}

func TestSocketReady(t *testing.T) {
	_, sockPath := setup(t)

	if SocketReady() {
		t.Fatal("expected SocketReady false with no socket")
	}

	// Regular file at the socket path does not count.
	if err := os.WriteFile(sockPath, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() failed: %v", err)
	}
	if SocketReady() {
		t.Fatal("expected SocketReady false for non-socket file")
	}
	_ = os.Remove(sockPath)

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen() failed: %v", err)
	}
	if !SocketReady() {
		t.Fatal("expected SocketReady true while listening")
	}
	_ = ln.Close()

	// Leftover sock inode with no listener is not ready.
	if SocketReady() {
		t.Fatal("expected SocketReady false for stale socket file")
	}
}

func TestIsHomieRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "homie run", args: []string{"homie", "run"}, want: true},
		{name: "full path", args: []string{"/usr/local/bin/homie", "run"}, want: true},
		{name: "extra args", args: []string{"homie", "run", "--foo"}, want: true},
		{name: "run before path", args: []string{"run", "/opt/homie"}, want: true},
		{name: "missing run", args: []string{"homie", "start"}, want: false},
		{name: "missing homie", args: []string{"other", "run"}, want: false},
		{name: "substring not basename", args: []string{"nothomie", "run"}, want: false},
		{name: "empty", args: nil, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := isHomieRun(tt.args); got != tt.want {
				t.Fatalf("isHomieRun(%q) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

func TestEnsureHomieDaemon(t *testing.T) {
	t.Parallel()

	t.Run("rejects this test process", func(t *testing.T) {
		t.Parallel()
		if err := ensureHomieDaemon(os.Getpid()); err == nil {
			t.Fatal("expected error for non-homie test process")
		}
	})

	t.Run("rejects dead pid", func(t *testing.T) {
		t.Parallel()
		if err := ensureHomieDaemon(deadPID); err == nil {
			t.Fatal("expected error for dead pid")
		}
	})
}
