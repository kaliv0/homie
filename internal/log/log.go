package log

import (
	"fmt"
	stdlog "log"
	"os"
	"path/filepath"
	"sync"
)

const (
	logFileFlags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	logFilePerm  = 0o600
	logDirPerm   = 0o700
	fileFlags    = stdlog.LstdFlags | stdlog.Lshortfile
)

const ErrPrefix = "homie: "

const logPrefix = "D'OH: "
const calldepth = 2

// Logger writes to an append-only log file once configured, stderr before that.
// The file is opened lazily on the first write.
type Logger struct {
	mu      sync.Mutex
	std     *stdlog.Logger
	logFile *os.File
	logPath string // configured path, empty means stderr only
	opened  bool   // open of logPath was attempted
}

// New initializes Logger with an optional log file path.
func New(filePath string) *Logger {
	l := &Logger{}
	l.Configure(filePath)
	return l
}

// Configure sets the log file path -> the file is opened on the first write.
func (l *Logger) Configure(filePath string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := l.closeFile(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "%sclose log file %q: %v\n", ErrPrefix, l.logPath, err)
	}
	l.logPath, l.opened = filePath, false
	l.std = stderrLogger()
}

// Path returns the configured log file path.
func (l *Logger) Path() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.logPath
}

// Close closes the log file if open and points the logger back at stderr.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	err := l.closeFile()
	l.logPath, l.opened = "", false
	l.std = stderrLogger()
	return err
}

// output returns the current logger, opening the log file on first use.
func (l *Logger) output() *stdlog.Logger {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.openLocked()
	return l.std
}

// fileOutput returns the file logger or nil -> sameAsStderr is set when stderr already points at the log file.
func (l *Logger) fileOutput() (std *stdlog.Logger, sameAsStderr bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.openLocked()
	if l.logFile == nil {
		return nil, false
	}
	fi, err1 := l.logFile.Stat()
	si, err2 := os.Stderr.Stat()
	return l.std, err1 == nil && err2 == nil && os.SameFile(fi, si)
}

// openLocked opens logPath once -> reports failure on stderr and keeps logging there.
func (l *Logger) openLocked() {
	if l.opened || l.logPath == "" {
		return
	}
	l.opened = true
	f, err := OpenFile(l.logPath)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "%sopen log file %q: %v\n", ErrPrefix, l.logPath, err)
		return
	}
	l.logFile = f
	l.std = stdlog.New(f, "", fileFlags)
}

// closeFile closes log file if open.
func (l *Logger) closeFile() error {
	if l.logFile == nil {
		return nil
	}
	err := l.logFile.Close()
	l.logFile = nil
	return err
}

func stderrLogger() *stdlog.Logger {
	return stdlog.New(os.Stderr, logPrefix, 0)
}

// OpenFile opens path for appending (0o600) and creates missing parent dirs (0o700).
func OpenFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), logDirPerm); err != nil {
		return nil, err
	}
	return os.OpenFile(path, logFileFlags, logFilePerm)
}

// Trim empties the log file when it is a regular file larger than maxBytes.
// Writers use O_APPEND -> they keep writing at the new end.
func Trim(maxBytes int64) error {
	path := Path()
	if path == "" {
		return nil
	}
	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() <= maxBytes {
		return nil
	}
	return os.Truncate(path, 0)
}

// WithPath appends the log path to err so the user knows where to look -> unchanged when nil or logging is off.
func WithPath(err error) error {
	if p := Path(); err != nil && p != "" && p != os.DevNull {
		return fmt.Errorf("%w (see %s)", err, p)
	}
	return err
}

var defaultLogger = New("")

// Configure sets the log file path on default logger.
// Called only at process start.
func Configure(filePath string) {
	defaultLogger.Configure(filePath)
}

// Path returns the log file path of default logger.
func Path() string {
	return defaultLogger.Path()
}

// Printf calls Printf on default logger.
/* NB: Calldepth 2 skips the following wrappers -> Lshortfile reports caller's file and line. */
func Printf(format string, v ...any) {
	_ = defaultLogger.output().Output(calldepth, fmt.Sprintf(format, v...))
}

// Println calls Println on default logger.
func Println(v ...any) {
	_ = defaultLogger.output().Output(calldepth, fmt.Sprintln(v...))
}

// Fatal writes the error to stderr and the log file, then exits with status 1.
func Fatal(v ...any) {
	msg := fmt.Sprint(v...)
	fileLog, sameAsStderr := defaultLogger.fileOutput()
	if !sameAsStderr {
		_, _ = fmt.Fprintln(os.Stderr, logPrefix+msg)
	}
	if fileLog != nil {
		_ = fileLog.Output(calldepth, msg)
	}
	os.Exit(1)
}
