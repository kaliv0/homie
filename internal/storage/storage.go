package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"
)

const (
	maxDbConnections = 2
	connMaxTimespan  = 5 * time.Minute
	dbBusyTimeout    = 3 * time.Second
	journalMode      = "WAL"
	dbSync           = "NORMAL"
)

const dbFilePerm = 0o600

// ClipboardItem represents a clipboard entry persisted in the database.
type ClipboardItem struct {
	ID        int       `db:"id"`
	ClipText  string    `db:"clip_text"`
	TextHash  string    `db:"text_hash"`
	TimeStamp time.Time `db:"time_stamp"`
	Sensitive bool      `db:"sensitive"`
}

// Repository wraps database access for clipboard items.
type Repository struct {
	db     *sqlx.DB
	dbPath string
}

// sqliteDSN appends go-sqlite3 options. _txlock=immediate makes Begin/Beginx use BEGIN IMMEDIATE.
func sqliteDSN(dbPath string) string {
	sep := "?"
	if strings.Contains(dbPath, "?") {
		sep = "&"
	}
	return dbPath + sep + "_txlock=immediate"
}

// NewRepository opens the SQLite database at dbPath.
// Call AutoMigrate from the daemon start path after open.
func NewRepository(dbPath string) (*Repository, error) {
	// create db if not exists
	db, err := sqlx.Connect("sqlite3", sqliteDSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database at %q: %w", dbPath, err)
	}

	// verify connection
	if err = db.Ping(); err != nil {
		closeErr := db.Close()
		return nil, errors.Join(fmt.Errorf("failed to ping database at %q: %w", dbPath, err), closeErr)
	}

	// set SQLite connection pool settings suited for a single-file DB
	db.SetMaxOpenConns(maxDbConnections)
	db.SetMaxIdleConns(maxDbConnections)
	db.SetConnMaxLifetime(connMaxTimespan)
	db.SetConnMaxIdleTime(connMaxTimespan)

	// set SQLite pragmas
	pragmas := []string{
		fmt.Sprintf(`PRAGMA busy_timeout = %d`, dbBusyTimeout.Milliseconds()),
		fmt.Sprintf(`PRAGMA journal_mode = %s`, journalMode),
		fmt.Sprintf(`PRAGMA synchronous = %s`, dbSync),
	}

	for _, pragma := range pragmas {
		if _, err = db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("failed to set pragma %q: %w", pragma, err)
		}
	}

	return &Repository{db, dbPath}, nil
}

// AutoMigrate creates the clipboard_items table if it doesn't exist.
// Also adds the sensitive column on older databases.
func (r *Repository) AutoMigrate() error {
	_, err := r.db.Exec(`
		CREATE TABLE IF NOT EXISTS clipboard_items (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			clip_text TEXT NOT NULL,
			text_hash TEXT NOT NULL,
			time_stamp DATETIME NOT NULL,
			sensitive INTEGER NOT NULL DEFAULT 0
		)
	`)
	if err != nil {
		return fmt.Errorf("failed to create clipboard_items table: %w", err)
	}
	if err := r.ensureSensitiveColumn(); err != nil {
		return err
	}
	// Create index on time_stamp for better query performance
	_, err = r.db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_time_stamp ON clipboard_items(time_stamp);
		CREATE INDEX IF NOT EXISTS idx_text_hash ON clipboard_items(text_hash)
	`)
	if err != nil {
		return fmt.Errorf("failed to create index idx_time_stamp on clipboard_items: %w", err)
	}
	return nil
}

func (r *Repository) ensureSensitiveColumn() error {
	var count int
	err := r.db.Get(&count, `
		SELECT COUNT(*) FROM pragma_table_info('clipboard_items') WHERE name = 'sensitive'
	`)
	if err != nil {
		return fmt.Errorf("failed to check sensitive column: %w", err)
	}
	if count > 0 {
		return nil
	}
	_, err = r.db.Exec(`ALTER TABLE clipboard_items ADD COLUMN sensitive INTEGER NOT NULL DEFAULT 0`)
	if err != nil {
		// tolerate races / already-exists from a concurrent open
		if strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return nil
		}
		return fmt.Errorf("failed to add sensitive column: %w", err)
	}
	return nil
}

// SetDBFilesPermissions sets mode 0600 on the database file and on WAL sidecars (-wal, -shm).
func (r *Repository) SetDBFilesPermissions() error {
	if r.dbPath == "" {
		return nil
	}
	paths := []string{r.dbPath, r.dbPath + "-wal", r.dbPath + "-shm"}
	for i, path := range paths {
		err := os.Chmod(path, dbFilePerm)
		if err == nil || (os.IsNotExist(err) && i > 0) {
			continue
		}
		return fmt.Errorf("chmod %q to %d: %w", path, dbFilePerm, err)
	}
	return nil
}

// Read returns clipboard items ordered by timestamp descending.
func (r *Repository) Read(offset, limit int) ([]ClipboardItem, error) {
	var items []ClipboardItem
	err := r.db.Select(&items, `
		SELECT id, clip_text, text_hash, time_stamp, sensitive
		FROM clipboard_items
		ORDER BY time_stamp DESC
		LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("failed to read clipboard items (offset=%d, limit=%d): %w", offset, limit, err)
	}
	return items, nil
}

// Write inserts a new clipboard item or updates timestamp and sensitive flag on dedup.
// Retries the whole SELECT+mutate on SQLite busy/locked.
func (r *Repository) Write(item []byte, sensitive bool) error {
	return withBusyRetry(func() error {
		return r.writeOnce(item, sensitive)
	})
}

// writeOnce runs one SELECT + INSERT/UPDATE attempt.
// Begin is IMMEDIATE via DSN _txlock -> serialize upsert vs concurrent writers (tmux + daemon).
func (r *Repository) writeOnce(item []byte, sensitive bool) error {
	sum := sha256.Sum256(item)
	textHash := hex.EncodeToString(sum[:])

	tx, err := r.db.Beginx()
	if err != nil {
		return fmt.Errorf("failed to begin write tx (hash=%s): %w", textHash, err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("failed to rollback write tx (hash=%s): %w", textHash, rbErr))
		}
	}()

	var existingItem ClipboardItem
	err = tx.Get(&existingItem, `
		SELECT id, clip_text, text_hash, time_stamp, sensitive
		FROM clipboard_items
		WHERE text_hash = ?
	`, textHash)

	sensInt := 0
	if sensitive {
		sensInt = 1
	}

	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.Exec(`
			INSERT INTO clipboard_items (clip_text, text_hash, time_stamp, sensitive)
			VALUES (?, ?, ?, ?)
		`, string(item), textHash, time.Now(), sensInt)
		if err != nil {
			return fmt.Errorf("failed to insert clipboard item (hash=%s, length=%d): %w", textHash, len(item), err)
		}
	} else if err != nil {
		return fmt.Errorf("failed to check for existing clipboard item (hash=%s): %w", textHash, err)
	} else {
		_, err = tx.Exec(`
			UPDATE clipboard_items
			SET time_stamp = ?, sensitive = ?
			WHERE id = ?
		`, time.Now(), sensInt, existingItem.ID)
		if err != nil {
			return fmt.Errorf("failed to update timestamp for clipboard item (id=%d, hash=%s): %w",
				existingItem.ID, textHash, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit write tx (hash=%s): %w", textHash, err)
	}
	return nil
}

// DeleteExpiredSensitive removes sensitive rows older than ttlSeconds.
func (r *Repository) DeleteExpiredSensitive(ttlSeconds int) error {
	_, err := r.db.Exec(`
		DELETE FROM clipboard_items
		WHERE sensitive = 1
		  AND time_stamp < datetime('now', ?, 'localtime')
	`, fmt.Sprintf("-%d seconds", ttlSeconds))
	if err != nil {
		return fmt.Errorf("failed to delete expired sensitive clipboard items (ttl=%d seconds): %w", ttlSeconds, err)
	}
	return nil
}

// DeleteExcess removes the oldest records.
func (r *Repository) DeleteExcess(deleteCount int) error {
	_, err := r.db.Exec(`
		DELETE FROM clipboard_items
		WHERE id IN (
			SELECT id FROM clipboard_items
			ORDER BY time_stamp
			LIMIT ?
		)
	`, deleteCount)
	if err != nil {
		return fmt.Errorf("failed to delete excess clipboard items (count=%d): %w", deleteCount, err)
	}
	return nil
}

// DeleteOldest removes records older than the given TTL.
func (r *Repository) DeleteOldest(ttl int) error {
	_, err := r.db.Exec(`
		DELETE FROM clipboard_items
		WHERE time_stamp < datetime('now', concat(?, ' days'), 'localtime')
	`, "-"+strconv.Itoa(ttl))
	if err != nil {
		return fmt.Errorf("failed to delete oldest clipboard items (ttl=%d days): %w", ttl, err)
	}
	return nil
}

// Count returns the total number of records.
func (r *Repository) Count() (int, error) {
	var count int
	err := r.db.Get(&count, `SELECT COUNT(*) FROM clipboard_items`)
	if err != nil {
		return 0, fmt.Errorf("failed to count clipboard items: %w", err)
	}
	return count, nil
}

// Reset deletes all records.
func (r *Repository) Reset() error {
	_, err := r.db.Exec(`DELETE FROM clipboard_items`)
	if err != nil {
		return fmt.Errorf("failed to reset clipboard history: %w", err)
	}
	return nil
}

// Close releases the database connection.
func (r *Repository) Close() error {
	return r.db.Close()
}

// CleanupConfig holds settings for history cleanup.
type CleanupConfig struct {
	TTL       int
	Keep      int
	Threshold int
}

// CleanOldHistory trims clipboard history based on ttl or threshold settings.
func CleanOldHistory(db *Repository, cfg CleanupConfig) error {
	// ttl takes precedence over 'size limit' strategy
	if cfg.TTL > 0 {
		return db.DeleteOldest(cfg.TTL)
	}

	total, err := db.Count()
	if err != nil {
		return err
	}

	if total <= cfg.Threshold || cfg.Keep >= total {
		return nil
	}
	return db.DeleteExcess(total - cfg.Keep)
}
