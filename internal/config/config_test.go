package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"

	"github.com/spf13/viper"
)

// resetDBPath resets the sync.Once state and sets the XDG env var for DBPath tests.
func resetDBPath(t *testing.T, xdg string) {
	t.Helper()
	once = sync.Once{}
	dbPath = ""
	pathErr = nil
	t.Setenv(xdgConf, xdg)
}

// mustDBPath calls DBPath and fails the test on error.
func mustDBPath(t *testing.T) string {
	t.Helper()
	path, err := DBPath()
	if err != nil {
		t.Fatalf("DBPath() failed: %v", err)
	}
	return path
}

func TestDBPath(t *testing.T) {
	tests := []struct {
		name string
		// xdg and want take the temp dir as root
		xdg  func(root string) string
		want func(root string) string
	}{
		{
			name: "with XDG",
			xdg:  func(root string) string { return root },
			want: func(root string) string { return filepath.Join(root, dbSubdirName, dbFileName) },
		},
		{
			name: "XDG with nested path",
			xdg:  func(root string) string { return filepath.Join(root, "deep", "nested", "config") },
			want: func(root string) string {
				return filepath.Join(root, "deep", "nested", "config", dbSubdirName, dbFileName)
			},
		},
		{
			name: "without XDG falls back to HOME",
			xdg:  func(string) string { return "" },
			want: func(root string) string { return filepath.Join(root, dbConfDirName, dbSubdirName, dbFileName) },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("HOME", root)
			resetDBPath(t, tt.xdg(root))

			path := mustDBPath(t)
			if want := tt.want(root); path != want {
				t.Errorf("expected path=%q, got %q", want, path)
			}

			dir := filepath.Dir(path)
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatalf("expected directory %q to be created: %v", dir, err)
			}
			if !info.IsDir() {
				t.Errorf("expected %q to be a directory", dir)
			}
			if info.Mode().Perm() != dbConfDirPerm {
				t.Errorf("expected permissions %o, got %o", dbConfDirPerm, info.Mode().Perm())
			}
		})
	}
}

func TestDBPath_Idempotent(t *testing.T) {
	resetDBPath(t, t.TempDir())

	path1 := mustDBPath(t)
	path2 := mustDBPath(t)

	if path1 != path2 {
		t.Errorf("DBPath() not idempotent: %q != %q", path1, path2)
	}
}

// resetPIDPath resets the sync.Once state and sets XDG_RUNTIME_DIR for PIDPath tests.
func resetPIDPath(t *testing.T, xdg string) {
	t.Helper()
	pidOnce = sync.Once{}
	pidPath = ""
	pidPathErr = nil
	t.Setenv(xdgRuntime, xdg)
}

// mustPIDPath calls PIDPath and fails the test on error.
func mustPIDPath(t *testing.T) string {
	t.Helper()
	path, err := PIDPath()
	if err != nil {
		t.Fatalf("PIDPath() failed: %v", err)
	}
	return path
}

func TestPIDPath(t *testing.T) {
	t.Run("with XDG_RUNTIME_DIR", func(t *testing.T) {
		xdg := t.TempDir()
		resetPIDPath(t, xdg)

		if got, want := mustPIDPath(t), filepath.Join(xdg, pidFileName); got != want {
			t.Errorf("expected path=%q, got %q", want, got)
		}
	})

	t.Run("creates fallback directory", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("linux-only fallback")
		}
		resetPIDPath(t, "")
		orig := runDir
		runDir = t.TempDir() // no $UID subdir -> falls through to cache dir
		t.Cleanup(func() { runDir = orig })
		cache := t.TempDir()
		t.Setenv("XDG_CACHE_HOME", cache)

		path := mustPIDPath(t)
		if want := filepath.Join(cache, dbSubdirName, pidFileName); path != want {
			t.Errorf("expected path=%q, got %q", want, path)
		}
		dir := filepath.Dir(path)
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("expected directory %q to be created: %v", dir, err)
		}
		if info.Mode().Perm() != runtimeDirPerm {
			t.Errorf("expected permissions %o, got %o", runtimeDirPerm, info.Mode().Perm())
		}
	})
}

func TestPIDPath_Idempotent(t *testing.T) {
	resetPIDPath(t, t.TempDir())

	path1 := mustPIDPath(t)
	path2 := mustPIDPath(t)

	if path1 != path2 {
		t.Errorf("PIDPath() not idempotent: %q != %q", path1, path2)
	}
}

func TestSocketPath_nextToPIDPath(t *testing.T) {
	xdg := t.TempDir()
	resetPIDPath(t, xdg)

	got, err := SocketPath()
	if err != nil {
		t.Fatalf("SocketPath() failed: %v", err)
	}
	if want := filepath.Join(xdg, socketFileName); got != want {
		t.Errorf("expected path=%q, got %q", want, got)
	}
}

func TestRuntimeDir_fallbacks(t *testing.T) {
	uid := strconv.Itoa(os.Getuid())

	// isolate each case: fake /run/user root, fake cache dir, no runtime dir
	isolate := func(t *testing.T) (runRoot, cache string) {
		t.Helper()
		runRoot = t.TempDir()
		orig := runDir
		runDir = runRoot
		t.Cleanup(func() { runDir = orig })
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
		t.Setenv("XDG_RUNTIME_DIR", "")
		cache, err := os.UserCacheDir()
		if err != nil {
			t.Fatal(err)
		}
		return runRoot, cache
	}

	t.Run("XDG_RUNTIME_DIR set but missing falls through", func(t *testing.T) {
		_, cache := isolate(t)
		t.Setenv("XDG_RUNTIME_DIR", filepath.Join(t.TempDir(), "missing"))
		if runtime.GOOS == "darwin" {
			t.Setenv("TMPDIR", "")
		}
		if got, want := runtimeDir(), filepath.Join(cache, dbSubdirName); got != want {
			t.Fatalf("runtimeDir() = %q, want %q", got, want)
		}
	})

	t.Run("linux uses existing /run/user/$UID", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("linux-only fallback")
		}
		runRoot, _ := isolate(t)
		want := filepath.Join(runRoot, uid)
		if err := os.Mkdir(want, runtimeDirPerm); err != nil {
			t.Fatal(err)
		}
		if got := runtimeDir(); got != want {
			t.Fatalf("runtimeDir() = %q, want %q", got, want)
		}
	})

	t.Run("linux without /run/user/$UID uses cache dir", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("linux-only fallback")
		}
		_, cache := isolate(t)
		if got, want := runtimeDir(), filepath.Join(cache, dbSubdirName); got != want {
			t.Fatalf("runtimeDir() = %q, want %q", got, want)
		}
	})

	t.Run("no cache dir uses temp dir", func(t *testing.T) {
		isolate(t)
		t.Setenv("HOME", "")
		t.Setenv("XDG_CACHE_HOME", "")
		if runtime.GOOS == "darwin" {
			t.Setenv("TMPDIR", "")
		}
		if got, want := runtimeDir(), filepath.Join(os.TempDir(), dbSubdirName+"-"+uid); got != want {
			t.Fatalf("runtimeDir() = %q, want %q", got, want)
		}
	})

	t.Run("darwin uses TMPDIR", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("darwin-only fallback")
		}
		isolate(t)
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		if got := runtimeDir(); got != tmp {
			t.Fatalf("runtimeDir() = %q, want %q", got, tmp)
		}
	})
}

func TestPaths_homeUnset(t *testing.T) {
	t.Setenv("HOME", "")

	resetDBPath(t, "")
	if _, err := DBPath(); err == nil {
		t.Error("DBPath: expected error without HOME and XDG_CONFIG_HOME")
	}

	t.Setenv(xdgState, "")
	c := Config{}
	if err := c.resolvePaths(); err == nil {
		t.Error("resolvePaths: expected error without HOME and XDG_STATE_HOME")
	}

	if got := expandHomePath("~/homie.log"); got != "~/homie.log" {
		t.Errorf("expandHomePath = %q, want the path unchanged", got)
	}
}

func TestPaths_dirNotCreatable(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	resetDBPath(t, file)
	if _, err := DBPath(); err == nil {
		t.Error("DBPath: expected error when the config dir is under a file")
	}

	resetPIDPath(t, "")
	orig := runDir
	runDir = t.TempDir()
	t.Cleanup(func() { runDir = orig })
	t.Setenv("XDG_CACHE_HOME", file)
	if _, err := PIDPath(); err == nil {
		t.Error("PIDPath: expected error when the runtime dir is under a file")
	}
	if _, err := SocketPath(); err == nil {
		t.Error("SocketPath: expected the PIDPath error")
	}
}

func TestReadConfig(t *testing.T) {
	tests := []struct {
		name      string
		rc        string
		wantErr   bool
		wantLimit int
	}{
		{"missing file", "", false, DefaultLimit},
		{"valid file", "limit: 5\n", false, 5},
		{"invalid yaml", "limit: [\n", true, DefaultLimit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			home := t.TempDir()
			t.Setenv("HOME", home)
			if tt.rc != "" {
				if err := os.WriteFile(filepath.Join(home, confFileName), []byte(tt.rc), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			err := readConfig()
			if (err != nil) != tt.wantErr {
				t.Fatalf("readConfig() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got := viper.GetInt(Limit); got != tt.wantLimit {
				t.Errorf("limit = %d, want %d", got, tt.wantLimit)
			}
		})
	}
}
