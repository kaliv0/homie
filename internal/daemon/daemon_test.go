package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kaliv0/homie/internal/config"
)

// deadPID is assumed to belong to no running process.
const deadPID = 999999

// TestMain pins XDG_RUNTIME_DIR to one temp dir before the first config.PIDPath() call.
// PIDPath is resolved once per process (like DBPath), so all tests share this dir.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(runHelperDaemon())
	}
	if os.Getenv(failEnv) == "1" {
		fmt.Println("boom\nsecond line")
		os.Exit(1)
	}
	dir, err := os.MkdirTemp("", "homie-daemon-test-")
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = os.Setenv("XDG_RUNTIME_DIR", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

const (
	helperEnv = "HOMIE_TEST_DAEMON"
	failEnv   = "HOMIE_TEST_DAEMON_FAIL"
)

// runHelperDaemon stands in for "homie run" when the test binary is run via Start.
func runHelperDaemon() int {
	lock, err := Acquire()
	if err != nil {
		return 1
	}
	defer func() { _ = lock.Release() }()
	sockPath, err := config.SocketPath()
	if err != nil {
		return 1
	}
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return 1
	}
	defer func() { _ = ln.Close() }()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM)
	<-sig
	return 0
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

// assertRunning checks Status reports a daemon running with pid want.
func assertRunning(t *testing.T, want int) {
	t.Helper()
	running, pid, err := Status()
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if !running || pid != want {
		t.Fatalf("expected running with pid %d, got running=%v pid=%d", want, running, pid)
	}
}

func TestAcquire_Release(t *testing.T) {
	setup(t)

	lock, err := Acquire()
	if err != nil {
		t.Fatalf("Acquire() failed: %v", err)
	}
	assertRunning(t, os.Getpid())

	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}

	running, _, err := Status()
	if err != nil {
		t.Fatalf("Status() after release failed: %v", err)
	}
	if running {
		t.Fatal("expected not running after release")
	}
}

func TestRelease_KeepsEmptyPidfile(t *testing.T) {
	path, _ := setup(t)

	lock, err := Acquire()
	if err != nil {
		t.Fatalf("Acquire() failed: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("expected pidfile to remain after Release: %v", err)
	}
	if fi.Size() != 0 {
		t.Fatalf("expected empty pidfile after Release, got %d bytes", fi.Size())
	}
}

// TestRelease_RestartRace covers a new daemon that opens the pidfile while the old one is releasing it.
func TestRelease_RestartRace(t *testing.T) {
	path, _ := setup(t)

	old, err := Acquire()
	if err != nil {
		t.Fatalf("Acquire() failed: %v", err)
	}
	next, err := os.OpenFile(path, pidFileFlags, pidFilePerm) // new daemon opened the pidfile
	if err != nil {
		t.Fatalf("open pidfile: %v", err)
	}
	t.Cleanup(func() { _ = next.Close() })

	if err := old.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	if err := syscall.Flock(int(next.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("new daemon flock: %v", err)
	}
	if _, err := fmt.Fprintf(next, "%d\n", os.Getpid()); err != nil {
		t.Fatalf("write pid: %v", err)
	}
	assertRunning(t, os.Getpid())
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

// holdLock takes LOCK_EX on path through its own fd, like a Status probe or a running daemon.
// The returned func unlocks and closes it.
func holdLock(t *testing.T, path string) func() {
	t.Helper()
	f, err := os.OpenFile(path, pidFileFlags, pidFilePerm)
	if err != nil {
		t.Fatalf("open pidfile: %v", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		t.Fatalf("flock pidfile: %v", err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
}

func TestAcquire_WaitsOutBriefLock(t *testing.T) {
	path, _ := setup(t)
	unlock := holdLock(t, path)
	time.AfterFunc(lockWait/3, unlock)

	lock, err := Acquire()
	if err != nil {
		t.Fatalf("Acquire() during a brief lock failed: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
}

func TestStatus_WaitsForPid(t *testing.T) {
	path, _ := setup(t)
	unlock := holdLock(t, path) // locked and empty, like a daemon between Truncate and writing its pid
	t.Cleanup(unlock)
	time.AfterFunc(lockWait/3, func() { // no t.Fatal off the test goroutine
		_ = os.WriteFile(path, fmt.Appendf(nil, "%d\n", os.Getpid()), pidFilePerm)
	})

	assertRunning(t, os.Getpid())
}

func TestStatus_LockedEmptyPidfile(t *testing.T) {
	path, _ := setup(t)
	t.Cleanup(holdLock(t, path))

	if _, _, err := Status(); err == nil {
		t.Fatal("expected error for a pidfile that stays empty, got nil")
	}
}

func TestStatus_ConcurrentProbe(t *testing.T) {
	path, _ := setup(t)
	writePIDFile(t, path, deadPID) // stale pidfile left by a crashed daemon

	// another Status probe in flight holds a shared lock
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open pidfile: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		t.Fatalf("flock pidfile: %v", err)
	}

	running, _, err := Status()
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if running {
		t.Fatal("expected not running: a concurrent probe is not a daemon")
	}
}

func TestRunEvery(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	finished := make(chan struct{})
	go func() {
		RunEvery(ctx, 5*time.Millisecond, func() { calls.Add(1) })
		close(finished)
	}()

	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("RunEvery did not return after cancel")
	}
	if calls.Load() < 2 {
		t.Fatalf("expected at least 2 calls, got %d", calls.Load())
	}
}

func TestRunEvery_Disabled(t *testing.T) {
	t.Parallel()
	called := false
	RunEvery(context.Background(), 0, func() { called = true }) // returns at once
	if called {
		t.Fatal("expected no call when interval is 0")
	}
}

func TestStartStop(t *testing.T) {
	setup(t)
	t.Setenv(helperEnv, "1")
	logPath := filepath.Join(t.TempDir(), "homie.log")

	if err := Start(logPath, os.Args[0], "homie", "run"); err != nil {
		t.Fatalf("Start() failed: %v", err)
	}
	running, pid, err := Status()
	if err != nil || !running || pid == os.Getpid() {
		t.Fatalf("Status() = running=%v pid=%d err=%v, want the helper daemon", running, pid, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	if err := Stop(); err != nil {
		t.Fatalf("Stop() failed: %v", err)
	}
	if running, _, _ := Status(); running {
		t.Fatal("expected not running after Stop")
	}
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("expected Start to create the log file: %v", err)
	}
}

func TestStart_errors(t *testing.T) {
	setup(t)

	if err := Start("", filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("missing binary: expected error, got nil")
	}
	if err := Start("", "true"); err == nil || err.Error() != "daemon exited (exit status 0)" {
		t.Errorf("binary that exits without an error: got %v, want its exit status", err)
	}
	if err := Start("", "sleep", "4"); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("binary that hangs: got %v, want a timeout", err)
	}
}

func TestStart_ReturnsDaemonError(t *testing.T) {
	setup(t)
	t.Setenv(failEnv, "1")

	begin := time.Now()
	err := Start("", os.Args[0])
	if want := "daemon exited (exit status 1): boom\nsecond line"; err == nil || err.Error() != want {
		t.Errorf("Start() = %v, want %q", err, want)
	}
	if took := time.Since(begin); took > daemonTimeout/2 {
		t.Errorf("Start() took %s, want it to return once the daemon exits", took)
	}
}

// TestStart_OtherDaemon covers a spawned daemon that exits because another one holds the lock.
func TestStart_OtherDaemon(t *testing.T) {
	tests := []struct {
		name        string
		listenAfter time.Duration
	}{
		{"running", 0},
		{"still starting", 700 * time.Millisecond}, // long enough for the spawned one to exit first
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, sockPath := setup(t)
			t.Setenv(helperEnv, "1")
			lock, err := Acquire()
			if err != nil {
				t.Fatalf("Acquire() failed: %v", err)
			}
			t.Cleanup(func() { _ = lock.Release() })
			begin := time.Now()
			listening := make(chan error, 1)
			time.AfterFunc(tt.listenAfter, func() {
				ln, err := net.Listen("unix", sockPath)
				if err == nil {
					t.Cleanup(func() { _ = ln.Close() })
				}
				listening <- err
			})

			if err := Start("", os.Args[0], "homie", "run"); err != nil {
				t.Errorf("Start() = %v, want success once the other daemon is ready", err)
			}
			if took := time.Since(begin); took < tt.listenAfter {
				t.Errorf("Start() returned after %s, before the other daemon was ready", took)
			}
			if err := <-listening; err != nil {
				t.Fatalf("Listen() failed: %v", err)
			}
		})
	}
}

func TestStop_RefusesNonHomieProcess(t *testing.T) {
	path, _ := setup(t)
	t.Cleanup(holdLock(t, path))
	writePIDFile(t, path, os.Getpid())

	if err := Stop(); err == nil {
		t.Fatal("expected Stop to refuse a pid that is not a homie daemon")
	}
}

func TestAcquire_PidfileNotOpenable(t *testing.T) {
	path, _ := setup(t)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })

	if _, err := Acquire(); err == nil {
		t.Fatal("expected error when the pidfile path is a directory")
	}
}

func TestStatusStop_PidfileNotReadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read any file")
	}
	tests := []struct {
		name string
		call func() error
	}{
		{"Status", func() error { _, _, err := Status(); return err }},
		{"Stop reports the Status error", Stop},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, _ := setup(t)
			if err := os.WriteFile(path, nil, 0); err != nil {
				t.Fatal(err)
			}
			if err := tt.call(); err == nil {
				t.Fatal("expected error for an unreadable pidfile")
			}
		})
	}
}

func TestStop_NotRunning(t *testing.T) {
	tests := []struct {
		name    string
		pidfile bool
	}{
		{"no pidfile", false},
		{"stale pidfile", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, _ := setup(t)
			if tt.pidfile {
				writePIDFile(t, path, deadPID)
			}
			if err := Stop(); err != nil {
				t.Fatalf("Stop() failed: %v", err)
			}
		})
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

func TestProcessArgs_EmptyCmdline(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux-only: kernel threads have an empty /proc/<pid>/cmdline")
	}
	if data, err := os.ReadFile("/proc/2/cmdline"); err != nil || len(data) != 0 {
		t.Skip("pid 2 is not a kernel thread here")
	}
	args, err := processArgs(2)
	if err != nil || args != nil {
		t.Fatalf("processArgs(2) = %q, %v, want nil, nil", args, err)
	}
}

func TestAcquire_PidfileNotTruncatable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("relies on Linux refusing to truncate /dev/null")
	}
	path, _ := setup(t)
	if err := os.Symlink(os.DevNull, path); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		lock, err := Acquire()
		if err == nil {
			_ = lock.Release()
			t.Fatal("expected error when the pidfile cannot be truncated")
		}
		// a second Acquire fails the same way, so the first one released its lock
		if errors.Is(err, ErrAlreadyRunning) {
			t.Fatalf("Acquire() = %v, want the truncate error", err)
		}
	}
}

func TestReadPID_Missing(t *testing.T) {
	t.Parallel()

	if _, err := readPID(filepath.Join(t.TempDir(), "missing.pid")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("readPID() error = %v, want %v", err, os.ErrNotExist)
	}
}
