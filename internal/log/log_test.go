package log

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// resetLog restores default package logger state after the test.
func resetLog(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		_ = defaultLogger.Close()
	})
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// captureStderr redirects os.Stderr while fn runs and returns what was written.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = orig }()
	fn()
	_ = w.Close()
	data, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestConfigure_WritesToFileOnly(t *testing.T) {
	resetLog(t)
	path := filepath.Join(t.TempDir(), "homie.log")

	stderr := captureStderr(t, func() {
		Configure(path)
		Printf("printf-%s\n", "line")
		Println("println-line")
	})

	if stderr != "" {
		t.Fatalf("stderr = %q, want nothing", stderr)
	}
	got := readLog(t, path)
	for _, want := range []string{"printf-line", "println-line", "log_test.go:"} {
		if !strings.Contains(got, want) {
			t.Errorf("log = %q, want %q", got, want)
		}
	}
	if strings.Contains(got, logPrefix) {
		t.Errorf("log = %q, want no %q prefix in file", got, logPrefix)
	}
}

func TestConfigure_LazyOpen(t *testing.T) {
	resetLog(t)
	dir := filepath.Join(t.TempDir(), "state", "homie")
	path := filepath.Join(dir, "homie.log")

	Configure(path)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("dir exists before first write: %v", err)
	}

	Println("first")
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != logDirPerm {
		t.Errorf("dir mode = %#o, want %#o", got, logDirPerm)
	}
	fi, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != logFilePerm {
		t.Errorf("log file mode = %#o, want %#o", got, logFilePerm)
	}
}

func TestUnconfigured_WritesToStderr(t *testing.T) {
	resetLog(t)
	stderr := captureStderr(t, func() {
		Configure("") // rebuild the stderr logger on the captured pipe
		Println("early")
	})
	if stderr != logPrefix+"early\n" {
		t.Fatalf("stderr = %q, want %q", stderr, logPrefix+"early\n")
	}
}

func TestConfigure_DevNull(t *testing.T) {
	resetLog(t)
	stderr := captureStderr(t, func() {
		Configure(os.DevNull)
		Println("discarded")
	})
	if stderr != "" {
		t.Fatalf("stderr = %q, want nothing", stderr)
	}
	if err := Trim(0); err != nil {
		t.Fatalf("Trim on %s: %v", os.DevNull, err)
	}
}

func TestConfigure_OpenFailureFallsBackToStderr(t *testing.T) {
	resetLog(t)
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, logFilePerm); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(blocker, "homie.log") // parent is a file -> open fails

	stderr := captureStderr(t, func() {
		Configure(path)
		Println("one")
		Println("two")
	})

	if n := strings.Count(stderr, "open log file"); n != 1 {
		t.Errorf("open failure reported %d times, want 1: %q", n, stderr)
	}
	for _, want := range []string{"one", "two"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	}
}

func TestClose_ReleasesFile(t *testing.T) {
	l := New("")
	path := filepath.Join(t.TempDir(), "homie.log")
	l.Configure(path)
	_ = l.output().Output(1, "before")

	before := readLog(t, path)
	_ = captureStderr(t, func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
		_ = l.output().Output(1, "after-close")
	})
	if after := readLog(t, path); after != before {
		t.Fatalf("log file changed after Close: before=%q after=%q", before, after)
	}
	if !strings.Contains(before, "before") {
		t.Fatalf("missing before line: %q", before)
	}
}

func TestConfigure_ReportsCloseFailure(t *testing.T) {
	l := New(filepath.Join(t.TempDir(), "homie.log"))
	_ = l.output().Output(1, "open")
	_ = l.logFile.Close()

	stderr := captureStderr(t, func() { l.Configure("") })
	if !strings.Contains(stderr, "close log file") {
		t.Fatalf("stderr = %q, want close failure", stderr)
	}
}

func TestClose_NoFile(t *testing.T) {
	if err := New("").Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTrim(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		max     int64
		wantLen int64
	}{
		{"under cap", 10, 100, 10},
		{"at cap", 100, 100, 100},
		{"over cap", 101, 100, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetLog(t)
			path := filepath.Join(t.TempDir(), "homie.log")
			if err := os.WriteFile(path, make([]byte, tt.size), logFilePerm); err != nil {
				t.Fatal(err)
			}
			Configure(path)
			if err := Trim(tt.max); err != nil {
				t.Fatal(err)
			}
			fi, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if fi.Size() != tt.wantLen {
				t.Fatalf("size = %d, want %d", fi.Size(), tt.wantLen)
			}
		})
	}

	t.Run("missing file", func(t *testing.T) {
		resetLog(t)
		Configure(filepath.Join(t.TempDir(), "homie.log"))
		if err := Trim(0); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("no log path", func(t *testing.T) {
		resetLog(t)
		Configure("")
		if err := Trim(0); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("stat error", func(t *testing.T) {
		resetLog(t)
		blocker := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(blocker, nil, logFilePerm); err != nil {
			t.Fatal(err)
		}
		Configure(filepath.Join(blocker, "homie.log"))
		if err := Trim(0); err == nil {
			t.Fatal("expected stat error when the parent is a file")
		}
	})

	t.Run("open append handle keeps writing at new end", func(t *testing.T) {
		resetLog(t)
		path := filepath.Join(t.TempDir(), "homie.log")
		f, err := OpenFile(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if _, err := f.Write(make([]byte, 200)); err != nil {
			t.Fatal(err)
		}
		Configure(path)
		if err := Trim(100); err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("after\n"); err != nil {
			t.Fatal(err)
		}
		if got := readLog(t, path); got != "after\n" {
			t.Fatalf("log = %q, want %q (no hole)", got, "after\n")
		}
	})
}

func TestFatal(t *testing.T) {
	if os.Getenv("HOMIE_TEST_FATAL") == "1" {
		Configure(os.Getenv("HOMIE_TEST_FATAL_LOG"))
		Fatal("fatal-line")
		return
	}

	run := func(t *testing.T, logPath string, stderrToLog bool) string {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestFatal$")
		cmd.Env = append(os.Environ(), "HOMIE_TEST_FATAL=1", "HOMIE_TEST_FATAL_LOG="+logPath)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if stderrToLog {
			f, err := OpenFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			cmd.Stderr = f
		}
		err := cmd.Run()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 1 {
			t.Fatalf("Fatal exit = %v, want exit status 1", err)
		}
		return stderr.String()
	}

	t.Run("stderr and file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "homie.log")
		stderr := run(t, path, false)
		if !strings.Contains(stderr, logPrefix+"fatal-line") {
			t.Errorf("stderr = %q, want %q", stderr, logPrefix+"fatal-line")
		}
		got := readLog(t, path)
		if !strings.Contains(got, "fatal-line") || !strings.Contains(got, "log_test.go:") {
			t.Errorf("log = %q, want fatal-line with caller", got)
		}
	})

	t.Run("open failure prints once", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(blocker, nil, logFilePerm); err != nil {
			t.Fatal(err)
		}
		stderr := run(t, filepath.Join(blocker, "homie.log"), false)
		if n := strings.Count(stderr, "fatal-line"); n != 1 {
			t.Errorf("fatal-line printed %d times, want 1: %q", n, stderr)
		}
	})

	t.Run("stderr is the log file -> one line", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "homie.log")
		run(t, path, true)
		got := readLog(t, path)
		if n := strings.Count(got, "fatal-line"); n != 1 {
			t.Errorf("fatal-line logged %d times, want 1: %q", n, got)
		}
	})
}

func TestWithPath(t *testing.T) {
	base := errors.New("daemon down")
	tests := []struct {
		name string
		path string
		err  error
		want string
	}{
		{"adds path", "/tmp/homie.log", base, "daemon down (see /tmp/homie.log)"},
		{"logging off", os.DevNull, base, "daemon down"},
		{"no path", "", base, "daemon down"},
		{"nil stays nil", "/tmp/homie.log", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetLog(t)
			Configure(tt.path)
			got := WithPath(tt.err)
			if tt.err == nil {
				if got != nil {
					t.Fatalf("WithPath(nil) = %v, want nil", got)
				}
				return
			}
			if got.Error() != tt.want {
				t.Errorf("WithPath = %q, want %q", got, tt.want)
			}
			if !errors.Is(got, base) {
				t.Error("WithPath must keep the wrapped error")
			}
		})
	}
}
