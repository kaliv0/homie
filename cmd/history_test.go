package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/daemon"
	"github.com/kaliv0/homie/internal/finder"
	"github.com/kaliv0/homie/internal/ipc"
)

func TestHistory_BeforeFinder(t *testing.T) {
	for _, args := range [][]string{
		{"history", "--limit", "-1"},
		{"history", "--matches", "0"},
	} {
		if _, err := execute(t, args...); err == nil || errors.Is(err, ipc.ErrDaemonUnavailable) {
			t.Errorf("homie %s: error = %v, want a flag error", strings.Join(args, " "), err)
		}
	}
	if _, err := execute(t, "history"); !errors.Is(err, ipc.ErrDaemonUnavailable) {
		t.Errorf("homie history without daemon: error = %v, want %v", err, ipc.ErrDaemonUnavailable)
	}
}

type listFunc = func(finder.HistoryReader, finder.ListOptions) (string, error)

func withListHistory(t *testing.T, fake listFunc) {
	t.Helper()
	orig := listHistory
	listHistory = fake
	t.Cleanup(func() { listHistory = orig })
}

func TestHistory(t *testing.T) {
	t.Cleanup(func() { _, _ = execute(t, "stop") })
	mustExecute(t, "start")
	sink := os.Getenv(sinkEnv)

	var gotOpts finder.ListOptions
	pick := func(text string, err error) listFunc {
		return func(_ finder.HistoryReader, opts finder.ListOptions) (string, error) {
			gotOpts = opts
			return text, err
		}
	}
	tests := []struct {
		name      string
		args      []string
		find      listFunc
		wantOut   string
		wantSink  string
		wantLimit int
		wantErr   bool
	}{
		{name: "selection goes to the daemon", find: pick("picked", nil), wantSink: "picked", wantLimit: config.DefaultLimit},
		{name: "nothing selected", find: pick("", nil), wantLimit: config.DefaultLimit},
		{name: "finder error", find: pick("", errors.New("no tty")), wantErr: true, wantLimit: config.DefaultLimit},
		{name: "paste prints the selection", args: []string{"--paste"}, find: pick("picked", nil),
			wantOut: "picked", wantSink: "picked", wantLimit: config.DefaultLimit},
		{name: "limit flag overrides config", args: []string{"--limit", "7"}, find: pick("", nil), wantLimit: 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOMIE_TARGET_PANE", "")
			withListHistory(t, tt.find)
			_ = os.Remove(sink)

			out, err := execute(t, append([]string{"history"}, tt.args...)...)
			if (err != nil) != tt.wantErr {
				t.Fatalf("history error = %v, wantErr %v", err, tt.wantErr)
			}
			if out != tt.wantOut {
				t.Errorf("output = %q, want %q", out, tt.wantOut)
			}
			if got, _ := os.ReadFile(sink); string(got) != tt.wantSink {
				t.Errorf("daemon got %q, want %q", got, tt.wantSink)
			}
			if gotOpts.Limit != tt.wantLimit {
				t.Errorf("finder limit = %d, want %d", gotOpts.Limit, tt.wantLimit)
			}
		})
	}

	t.Run("daemon stops while the finder is open", func(t *testing.T) {
		withListHistory(t, func(finder.HistoryReader, finder.ListOptions) (string, error) {
			return "picked", daemon.Stop()
		})
		if _, err := execute(t, "history"); !errors.Is(err, ipc.ErrDaemonUnavailable) {
			t.Fatalf("history error = %v, want %v", err, ipc.ErrDaemonUnavailable)
		}
	})
}

func TestClear(t *testing.T) {
	db, err := openDB(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write([]byte("old")); err != nil {
		t.Fatal(err)
	}
	closeDB(db)

	mustExecute(t, "clear")

	db, err = openDB(false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB(db)
	if n, err := db.Count(); err != nil || n != 0 {
		t.Fatalf("after clear: count = %d, err = %v, want 0", n, err)
	}
}

func TestPasteText(t *testing.T) {
	t.Run("no tmux pane", func(t *testing.T) {
		t.Setenv("HOMIE_TARGET_PANE", "")
		var out bytes.Buffer
		if err := pasteText(&out, "hi"); err != nil || out.String() != "hi" {
			t.Fatalf("pasteText = %q, %v, want %q", out.String(), err, "hi")
		}
	})

	tests := []struct {
		name     string
		failOn   string
		wantErr  bool
		wantCall string
	}{
		{name: "pastes into the pane", wantCall: "paste-buffer -t %1 -dp"},
		{name: "load-buffer fails", failOn: "load-buffer", wantErr: true},
		{name: "paste-buffer fails", failOn: "paste-buffer", wantErr: true, wantCall: "delete-buffer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := fakeTmux(t, tt.failOn)
			t.Setenv("HOMIE_TARGET_PANE", "%1")

			err := pasteText(&bytes.Buffer{}, "hi")
			if (err != nil) != tt.wantErr {
				t.Fatalf("pasteText error = %v, wantErr %v", err, tt.wantErr)
			}
			if got, _ := os.ReadFile(calls); !strings.Contains(string(got), tt.wantCall) {
				t.Fatalf("tmux calls = %q, want %q", got, tt.wantCall)
			}
		})
	}
}

// fakeTmux puts a tmux script first on PATH that logs its arguments and fails for failOn.
func fakeTmux(t *testing.T, failOn string) (callsFile string) {
	t.Helper()
	dir := t.TempDir()
	callsFile = filepath.Join(dir, "calls")
	script := fmt.Sprintf("#!/bin/sh\necho \"$@\" >> %q\n[ \"$1\" = %q ] && exit 1\nexit 0\n", callsFile, failOn)
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return callsFile
}
