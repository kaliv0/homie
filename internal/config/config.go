package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/viper"
)

// ~/.homierc keys
const (
	LogFile             = "log_file"
	Limit               = "limit"
	TTL                 = "ttl"
	Keep                = "keep"
	Threshold           = "threshold"
	MinSearchMatches    = "min_search_matches"
	PromptPosition      = "prompt_position"
	PreviewWidthPercent = "preview_width_percent"
	ExactMatchOnly      = "exact_match_only"
	PreviewLineWrap     = "preview_line_wrap"
	CleanupInterval     = "cleanup_interval"
)

const (
	xdgConf       = "XDG_CONFIG_HOME"
	xdgRuntime    = "XDG_RUNTIME_DIR"
	xdgState      = "XDG_STATE_HOME"
	tmpDirEnv     = "TMPDIR"
	appConfPath   = "$HOME/"
	homeDirPrefix = "~/"

	dbConfDirPerm = 0o700
	dbConfDirName = ".config"
	dbSubdirName  = "homie"
	dbFileName    = "homie.db"

	stateDirName = ".local/state"
	logFileName  = "homie.log"

	runtimeDirPerm = 0o700
	pidFileName    = "homie.pid"
	socketFileName = "homie.sock"

	confFileName = ".homierc"
	confFileType = "yaml"
)

// runDir is the systemd-logind per-user runtime root.
var runDir = "/run/user"

// ReadConfig loads configuration from ~/.homierc once.
var ReadConfig = sync.OnceValue(readConfig)

func readConfig() error {
	setDefaults(viper.GetViper())

	viper.SetConfigName(confFileName)
	viper.SetConfigType(confFileType)
	viper.AddConfigPath(appConfPath)
	if err := viper.ReadInConfig(); err != nil {
		if _, ok := errors.AsType[viper.ConfigFileNotFoundError](err); !ok {
			return fmt.Errorf("failed to read config file %s from %s: %w", confFileName, appConfPath, err)
		}
	}
	return nil
}

// setDefaults registers default values for all ~/.homierc keys.
func setDefaults(v *viper.Viper) {
	v.SetDefault(LogFile, "")
	v.SetDefault(TTL, DefaultTTL)
	v.SetDefault(Limit, DefaultLimit)
	v.SetDefault(Keep, DefaultKeep)
	v.SetDefault(Threshold, DefaultThreshold)
	v.SetDefault(MinSearchMatches, DefaultMinSearchMatches)
	v.SetDefault(PromptPosition, DefaultPromptPosition)
	v.SetDefault(PreviewWidthPercent, DefaultPreviewWidthPercent)
	v.SetDefault(PreviewLineWrap, DefaultPreviewLineWrap)
	v.SetDefault(ExactMatchOnly, true)
	v.SetDefault(CleanupInterval, DefaultCleanupInterval)
}

var (
	once    sync.Once
	dbPath  string
	pathErr error
)

// DBPath returns the absolute path to the SQLite database file.
func DBPath() (string, error) {
	once.Do(func() {
		var subDirsList []string
		if xdgHome := os.Getenv(xdgConf); xdgHome != "" {
			subDirsList = append(subDirsList, xdgHome)
		} else {
			homeDir, err := os.UserHomeDir()
			if err != nil {
				pathErr = fmt.Errorf("failed to get user home directory: %w", err)
				return
			}
			subDirsList = append(subDirsList, homeDir, dbConfDirName)
		}
		subDirsList = append(subDirsList, dbSubdirName)
		configDir := filepath.Join(subDirsList...)
		if err := os.MkdirAll(configDir, dbConfDirPerm); err != nil {
			pathErr = fmt.Errorf("failed to create config directory %q: %w", configDir, err)
			return
		}
		dbPath = filepath.Join(configDir, dbFileName)
	})
	return dbPath, pathErr
}

var (
	pidOnce    sync.Once
	pidPath    string
	pidPathErr error
)

// PIDPath returns the absolute path to the daemon pidfile (not user-configurable).
func PIDPath() (string, error) {
	pidOnce.Do(func() {
		dir := runtimeDir()
		if err := os.MkdirAll(dir, runtimeDirPerm); err != nil {
			pidPathErr = fmt.Errorf("failed to create runtime directory %q: %w", dir, err)
			return
		}
		pidPath = filepath.Join(dir, pidFileName)
	})
	return pidPath, pidPathErr
}

// SocketPath returns the daemon Unix socket path, next to the pidfile.
func SocketPath() (string, error) {
	pid, err := PIDPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(pid), socketFileName), nil
}

// resolvePaths expands ~ in log_file -> empty or relative means the default log path.
// Relative paths are rejected because each process would resolve them against its own working dir.
func (c *Config) resolvePaths() error {
	c.LogFile = expandHomePath(c.LogFile)
	if filepath.IsAbs(c.LogFile) {
		return nil
	}
	var relErr error
	if c.LogFile != "" {
		relErr = fmt.Errorf("path %q is not absolute, using the default", c.LogFile)
	}
	path, err := defaultLogPath()
	c.LogFile = path
	if err != nil {
		return fmt.Errorf("%w, logging to stderr", err)
	}
	return relErr
}

// defaultLogPath returns $XDG_STATE_HOME/homie/homie.log or ~/.local/state/homie/homie.log.
func defaultLogPath() (string, error) {
	stateDir := os.Getenv(xdgState)
	if stateDir == "" {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("failed to resolve default log path: %w", err)
		}
		stateDir = filepath.Join(homeDir, stateDirName)
	}
	return filepath.Join(stateDir, dbSubdirName, logFileName), nil
}

// runtimeDir picks the first usable per-user directory for the pidfile and socket.
func runtimeDir() string {
	if xdg := os.Getenv(xdgRuntime); xdg != "" && isDir(xdg) {
		return xdg
	}
	uid := strconv.Itoa(os.Getuid())
	switch runtime.GOOS {
	case "linux":
		if d := filepath.Join(runDir, uid); isDir(d) {
			return d
		}
	case "darwin":
		if tmp := os.Getenv(tmpDirEnv); tmp != "" && isDir(tmp) {
			return tmp
		}
	}
	if cache, err := os.UserCacheDir(); err == nil {
		return filepath.Join(cache, dbSubdirName)
	}
	return filepath.Join(os.TempDir(), dbSubdirName+"-"+uid)
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func expandHomePath(p string) string {
	if p == "" || !strings.HasPrefix(p, homeDirPrefix) {
		return p
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(homeDir, strings.TrimPrefix(p, homeDirPrefix))
}
