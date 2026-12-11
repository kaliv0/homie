package daemon

import (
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
	daemonTimeout     = 3 * time.Second
	socketDialTimeout = 100 * time.Millisecond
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
	path string
}

// Acquire opens the pidfile, takes an exclusive lock, and writes the current PID.
func Acquire(cfg *config.Config) (*Lock, error) {
	if err := cfg.PreparePIDFile(); err != nil {
		return nil, err
	}
	path := cfg.PIDFile

	f, err := os.OpenFile(path, pidFileFlags, pidFilePerm)
	if err != nil {
		return nil, err
	}

	// acquire lock
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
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

	return &Lock{file: f, path: path}, nil
}

// Release unlocks the pidfile, closes it, and removes it.
func (l *Lock) Release() error {
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	return errors.Join(l.file.Close(), os.Remove(l.path))
}

// Status reports whether a daemon holds the pidfile lock.
func Status(cfg *config.Config) (bool, int, error) {
	path := cfg.PIDFile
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

	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			pid, err := readPID(path)
			if err != nil {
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
func SocketReady(cfg *config.Config) bool {
	conn, err := net.DialTimeout("unix", cfg.SocketPath(), socketDialTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// Stop sends SIGTERM to the running daemon and waits until it releases the pidfile lock.
func Stop(cfg *config.Config) error {
	running, pid, err := Status(cfg)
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
	return waitUntilStopped(cfg)
}

// Start spawns binary args in a new session and waits until the daemon is ready.
func Start(cfg *config.Config, binary string, args ...string) error {
	cmd := exec.Command(binary, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start daemon process (command=%q %v): %w", binary, args, err)
	}
	defer func() {
		if err := cmd.Process.Release(); err != nil {
			log.Printf("failed to release daemon process: %v\n", err)
		}
	}()
	return waitUntilRunning(cfg)
}

func waitUntilStopped(cfg *config.Config) error {
	return waitUntil("stop", func() (bool, error) {
		running, _, err := Status(cfg)
		return !running, err
	})
}

func waitUntilRunning(cfg *config.Config) error {
	// Need the socket too: pidfile is locked before Listen.
	return waitUntil("start", func() (bool, error) {
		running, _, err := Status(cfg)
		if err != nil || !running {
			return false, err
		}
		return SocketReady(cfg), nil
	})
}

func waitUntil(action string, ready func() (bool, error)) error {
	deadline := time.Now().Add(daemonTimeout)
	for time.Now().Before(deadline) {
		ok, err := ready()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		time.Sleep(pollInterval)
	}
	return fmt.Errorf("timed out waiting for daemon to %s after %s", action, daemonTimeout)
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
		return fmt.Errorf("pid %d is not a homie daemon (args=%q), refusing SIGTERM",
			pid, strings.Join(args, " "))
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
