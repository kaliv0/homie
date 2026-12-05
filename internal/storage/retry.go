package storage

import (
	"errors"
	"time"

	"github.com/mattn/go-sqlite3"
)

const (
	writeMaxAttempts  = 5
	writeRetryInitial = 10 * time.Millisecond
	writeRetryCap     = 100 * time.Millisecond
)

// isSQLiteBusy reports whether err is a SQLite busy or locked condition.
func isSQLiteBusy(err error) bool {
	var sqliteErr sqlite3.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	return sqliteErr.Code == sqlite3.ErrBusy || sqliteErr.Code == sqlite3.ErrLocked
}

// withBusyRetry runs op until it succeeds, hits a non-busy error, or exhausts attempts.
// Backoff starts at writeRetryInitial and doubles each retry, capped at writeRetryCap.
func withBusyRetry(op func() error) error {
	return withBusyRetrySleep(op, time.Sleep)
}

func withBusyRetrySleep(op func() error, sleep func(time.Duration)) error {
	backoff := writeRetryInitial
	var lastErr error
	for attempt := 1; attempt <= writeMaxAttempts; attempt++ {
		lastErr = op()
		if lastErr == nil {
			return nil
		}
		if !isSQLiteBusy(lastErr) {
			return lastErr
		}
		if attempt == writeMaxAttempts {
			break
		}
		sleep(backoff)
		backoff = nextWriteBackoff(backoff)
	}
	return lastErr
}

func nextWriteBackoff(current time.Duration) time.Duration {
	next := current * 2
	if next > writeRetryCap {
		return writeRetryCap
	}
	return next
}
