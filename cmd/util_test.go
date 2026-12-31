package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/daemon"
	"github.com/kaliv0/homie/internal/ipc"
	"github.com/kaliv0/homie/internal/storage"
)

const (
	cliEnv        = "HOMIE_TEST_CLI"
	fakeDaemonEnv = "HOMIE_TEST_DAEMON"
	sinkEnv       = "HOMIE_TEST_SINK"
)

// TestMain pins homie's paths and puts a "homie" symlink to this binary on PATH, so "homie start" runs runFakeDaemon.
// With cliEnv set it runs the real CLI instead.
func TestMain(m *testing.M) {
	if os.Getenv(cliEnv) == "1" {
		Execute()
		os.Exit(0)
	}
	if os.Getenv(fakeDaemonEnv) == "1" {
		os.Exit(runFakeDaemon())
	}
	os.Exit(setupAndRun(m))
}

func setupAndRun(m *testing.M) int {
	root, err := os.MkdirTemp("", "homie-cmd-test-")
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(root) }()

	bin := filepath.Join(root, "bin")
	self, err := os.Executable()
	if err == nil {
		err = os.Mkdir(bin, 0o700)
	}
	if err == nil {
		err = os.Symlink(self, filepath.Join(bin, "homie"))
	}
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}

	for key, val := range map[string]string{
		"HOME":            root,
		"XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_STATE_HOME":  filepath.Join(root, "state"),
		"XDG_RUNTIME_DIR": root,
		"PATH":            bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		fakeDaemonEnv:     "1",
		sinkEnv:           filepath.Join(root, "sink"),
	} {
		_ = os.Setenv(key, val)
	}
	return m.Run()
}

// runFakeDaemon stands in for "homie run", saving each payload to $HOMIE_TEST_SINK instead of the clipboard.
func runFakeDaemon() int {
	lock, err := daemon.Acquire()
	if err != nil {
		return 1
	}
	defer func() { _ = lock.Release() }()
	sockPath, err := config.SocketPath()
	if err != nil {
		return 1
	}
	ln, err := ipc.Listen(sockPath)
	if err != nil {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	sink := os.Getenv(sinkEnv)
	if err := ipc.Serve(ctx, ln, sockPath, func(payload []byte) error {
		return os.WriteFile(sink, payload, 0o600)
	}); err != nil {
		return 1
	}
	return 0
}

func execute(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return executeWithInput(t, "", args...)
}

func executeWithInput(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	resetFlags(rootCmd)
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetIn(strings.NewReader(stdin))
	rootCmd.SetArgs(args)
	err := rootCmd.Execute()
	return out.String(), err
}

// resetFlags undoes values left by an earlier execute: cobra flags are package-level state.
func resetFlags(c *cobra.Command) {
	c.Flags().VisitAll(func(f *pflag.Flag) {
		_ = f.Value.Set(f.DefValue)
		f.Changed = false
	})
	for _, sub := range c.Commands() {
		resetFlags(sub)
	}
}

func mustExecute(t *testing.T, args ...string) string {
	t.Helper()
	out, err := execute(t, args...)
	if err != nil {
		t.Fatalf("homie %s failed: %v", strings.Join(args, " "), err)
	}
	return out
}

type outputCase struct {
	args    []string
	want    string
	wantErr bool
}

func checkOutput(t *testing.T, tests []outputCase) {
	t.Helper()
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			out, err := execute(t, tt.args...)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !strings.Contains(out, tt.want) {
				t.Errorf("output missing %q", tt.want)
			}
		})
	}
}

func mustOpenDB(t *testing.T, withSetup bool) *storage.Repository {
	t.Helper()
	db, err := openDB(withSetup)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeDB(db) })
	return db
}

func writeItems(t *testing.T, db *storage.Repository, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if err := db.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
}
