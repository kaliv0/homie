package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/log"
)

const (
	pidFileFlags      = os.O_CREATE | os.O_RDWR
	pidFilePerm       = 0o600
	pollInterval      = 100 * time.Millisecond
	socketDialTimeout = 100 * time.Millisecond
	daemonTimeout     = 3 * time.Second
	lockWait          = 50 * time.Millisecond
	lockPoll          = 5 * time.Millisecond
	daemonArg         = "run"
	daemonBase        = "homie"
)

// ErrAlreadyRunning is returned when another daemon holds the pidfile lock.
var ErrAlreadyRunning = errors.New("daemon already running")

// ErrUnsupportedPlatform is returned when Homie runs on an unsupported OS.
var ErrUnsupportedPlatform = fmt.Errorf(
	"homie requires Linux or macOS (running on %s)",
	runtime.GOOS,
)

// Lock holds the pidfile open with an exclusive flock for the daemon lifetime.
type Lock struct {
	file *os.File
}

// Acquire opens the pidfile, takes an exclusive lock, and writes the current PID.
func Acquire() (*Lock, error) {
	path, err := config.PIDPath()
	if err != nil {
		return nil, err
	}

	f, err := os.OpenFile(path, pidFileFlags, pidFilePerm)
	if err != nil {
		return nil, err
	}

	// acquire lock, retrying while a Status probe briefly holds it
	if err = retry(func() error {
		return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}); err != nil {
		closeErr := f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrAlreadyRunning
		}
		return nil, errors.Join(err, closeErr)
	}
	// clear file (if stale there will old invalid pid)
	if err = f.Truncate(0); err != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		closeErr := f.Close()
		return nil, errors.Join(err, closeErr)
	}
	// write current pid
	if _, err = fmt.Fprintf(f, "%d\n", os.Getpid()); err != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		closeErr := f.Close()
		return nil, errors.Join(err, closeErr)
	}

	return &Lock{file: f}, nil
}

// Release empties the pidfile, then unlocks and closes it.
func (l *Lock) Release() error {
	truncErr := l.file.Truncate(0)
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	return errors.Join(truncErr, l.file.Close())
}

// Status reports whether a daemon holds the pidfile lock.
func Status() (bool, int, error) {
	path, err := config.PIDPath()
	if err != nil {
		return false, 0, err
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, 0, nil
		}
		return false, 0, err
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			log.Println(closeErr)
		}
	}()

	// shared lock: probes don't block each other, but a daemon's exclusive lock blocks them
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			// retry: a starting daemon truncates the pidfile before it writes its pid
			var pid int
			if err := retry(func() (err error) {
				pid, err = readPID(path)
				return err
			}); err != nil {
				return false, 0, err
			}
			return true, pid, nil
		}
		return false, 0, err
	}

	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false, 0, nil
}

// SocketReady reports whether something is accepting on the daemon IPC socket.
// A leftover sock file with no listener is not ready.
func SocketReady() bool {
	sockPath, err := config.SocketPath()
	if err != nil {
		return false
	}
	conn, err := net.DialTimeout("unix", sockPath, socketDialTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// Stop sends SIGTERM to the running daemon and waits until it releases the pidfile lock.
func Stop() error {
	running, pid, err := Status()
	if err != nil {
		return err
	}
	if running {
		if err := ensureHomieDaemon(pid); err != nil {
			return err
		}
		proc, err := os.FindProcess(pid)
		if err != nil {
			return err
		}
		if err := proc.Signal(syscall.SIGTERM); err != nil {
			return err
		}
	}
	return waitUntilStopped()
}

// Start spawns binary args in a new session and waits until the daemon is ready.
// The daemon's stdout and stderr go to logPath -> panics and crash traces land in the log.
func Start(logPath, binary string, args ...string) error {
	cmd := exec.Command(binary, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if logPath != "" {
		// O_APPEND keeps this fd valid when the daemon trims the log
		if f, err := log.OpenFile(logPath); err == nil {
			defer func() { _ = f.Close() }()
			cmd.Stdout, cmd.Stderr = f, f
		}
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start daemon process (command=%q %v): %w", binary, args, err)
	}
	defer func() {
		if err := cmd.Process.Release(); err != nil {
			log.Printf("failed to release daemon process: %v\n", err)
		}
	}()
	return log.WithPath(waitUntilRunning())
}

func waitUntilStopped() error {
	return waitUntil("stop", func() (bool, error) {
		running, _, err := Status()
		return !running, err
	})
}

func waitUntilRunning() error {
	// Need the socket too: pidfile is locked before Listen.
	return waitUntil("start", func() (bool, error) {
		running, _, err := Status()
		if err != nil || !running {
			return false, err
		}
		return SocketReady(), nil
	})
}

func waitUntil(action string, ready func() (bool, error)) error {
	ok, err := poll(daemonTimeout, pollInterval, ready)
	if err == nil && !ok {
		err = fmt.Errorf("timed out waiting for daemon to %s after %s", action, daemonTimeout)
	}
	return err
}

// retry calls fn until it succeeds or lockWait passes.
func retry(fn func() error) error {
	var last error
	_, _ = poll(lockWait, lockPoll, func() (bool, error) {
		last = fn()
		return last == nil, nil
	})
	return last
}

// poll calls fn every interval until it reports done, fails, or budget passes.
func poll(budget, interval time.Duration, fn func() (bool, error)) (bool, error) {
	deadline := time.Now().Add(budget)
	for {
		done, err := fn()
		if done || err != nil || !time.Now().Before(deadline) {
			return done, err
		}
		time.Sleep(interval)
	}
}

// RunEvery calls fn every interval until ctx is done; interval <= 0 returns at once.
func RunEvery(ctx context.Context, interval time.Duration, fn func()) {
	if interval <= 0 {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn()
		}
	}
}

func readPID(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(data)))
}

func ensureHomieDaemon(pid int) error {
	args, err := processArgs(pid)
	if err != nil {
		return fmt.Errorf("verify daemon pid %d: %w", pid, err)
	}
	if !isHomieRun(args) {
		return fmt.Errorf("pid %d is not a homie daemon, refusing SIGTERM", pid)
	}
	return nil
}

func isHomieRun(args []string) bool {
	hasHomie, hasRun := false, false
	for _, a := range args {
		hasHomie = hasHomie || filepath.Base(a) == daemonBase
		hasRun = hasRun || a == daemonArg
		if hasHomie && hasRun {
			return true
		}
	}
	return false
}
