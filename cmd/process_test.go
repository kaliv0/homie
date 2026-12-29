package cmd

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/daemon"
	"github.com/kaliv0/homie/internal/ipc"
	"github.com/kaliv0/homie/internal/log"
	"github.com/kaliv0/homie/internal/storage"
)

func TestStatus_SocketMissing(t *testing.T) {
	lock, err := daemon.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()

	want := fmt.Sprintf("running (pid %d) but socket missing", os.Getpid())
	if out := mustExecute(t, "status"); !strings.Contains(out, want) {
		t.Fatalf("status = %q, want %q", out, want)
	}
}

func TestDaemonLifecycle(t *testing.T) {
	t.Cleanup(func() { _, _ = execute(t, "stop") })
	sink := os.Getenv(sinkEnv)

	if out := mustExecute(t, "status"); out != "not running\n" {
		t.Fatalf("status before start = %q", out)
	}
	if _, err := executeWithInput(t, "hello", "write"); !errors.Is(err, ipc.ErrDaemonUnavailable) {
		t.Fatalf("write without daemon: error = %v, want %v", err, ipc.ErrDaemonUnavailable)
	}

	mustExecute(t, "start")
	mustExecute(t, "start")
	_, pid, _ := daemon.Status()
	if out := mustExecute(t, "status"); out != fmt.Sprintf("running (pid %d)\n", pid) {
		t.Fatalf("status after start = %q", out)
	}

	if _, err := executeWithInput(t, "hello\n", "write"); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	if got, _ := os.ReadFile(sink); string(got) != "hello" {
		t.Fatalf("daemon got %q, want %q (trailing newline stripped)", got, "hello")
	}
	if _, err := executeWithInput(t, " \n", "write"); err != nil {
		t.Fatalf("blank write failed: %v", err)
	}

	mustExecute(t, "restart")
	if _, newPID, _ := daemon.Status(); newPID == pid || newPID == 0 {
		t.Fatalf("restart: pid %d, want a new daemon (old pid %d)", newPID, pid)
	}

	mustExecute(t, "stop")
	if out := mustExecute(t, "status"); out != "not running\n" {
		t.Fatalf("status after stop = %q", out)
	}
}

// TestFailure_Stdout runs the real CLI with stderr on the log file, as daemon.Start does.
func TestFailure_Stdout(t *testing.T) {
	lock, err := daemon.Acquire() // makes run fail, and history has no socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	logFile, err := log.OpenFile(filepath.Join(os.Getenv("XDG_STATE_HOME"), "homie", "homie.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logFile.Close() })

	for arg, want := range map[string]string{
		"run":     daemon.ErrAlreadyRunning.Error() + "\n",
		"history": "",
	} {
		t.Run(arg, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], arg)
			cmd.Env = append(os.Environ(), cliEnv+"=1")
			cmd.Stderr = logFile
			out, err := cmd.Output()
			if err == nil || string(out) != want {
				t.Errorf("stdout = %q, err = %v, want %q and a failure", out, err, want)
			}
		})
	}
}

func waitForCount(t *testing.T, db *storage.Repository, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		n, err := db.Count()
		if err == nil && n == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("count = %d (err %v), want %d", n, err, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestHousekeep(t *testing.T) {
	db := mustOpenDB(t, true)
	cfg := &config.Config{Threshold: 1, Keep: 1}

	t.Run("no interval cleans once", func(t *testing.T) {
		writeItems(t, db, "a", "b", "c")
		housekeep(t.Context(), db, cfg, 0)
		waitForCount(t, db, 1)
	})

	t.Run("cleans again every interval", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			housekeep(ctx, db, cfg, 10*time.Millisecond)
		}()

		writeItems(t, db, "d")
		waitForCount(t, db, 1)
		// the first cleanup is done, so only a periodic run can trim these
		writeItems(t, db, "e", "f")
		waitForCount(t, db, 1)
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("housekeep did not stop after cancel")
		}
	})
}

func TestOpenDB_SchemaFails(t *testing.T) {
	dbPath, err := config.DBPath()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = raw.Exec(`DROP TABLE idx_time_stamp`)
		_ = raw.Close()
		if db, err := openDB(true); err == nil {
			closeDB(db)
		}
	})
	// a table holding the index's name makes AutoMigrate fail
	if _, err := raw.Exec(`DROP INDEX IF EXISTS idx_time_stamp; CREATE TABLE idx_time_stamp (x)`); err != nil {
		t.Fatal(err)
	}

	if db, err := openDB(true); err == nil {
		closeDB(db)
		t.Fatal("openDB(true) succeeded with the index name taken")
	}
}
