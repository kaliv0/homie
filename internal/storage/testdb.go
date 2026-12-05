package storage

import "testing"

// TestRepository opens dbPath with the current schema applied.
// For tests only. Production migrate stays on the daemon via AutoMigrate.
func TestRepository(t testing.TB, dbPath string) *Repository {
	t.Helper()
	repo, err := NewRepository(dbPath)
	if err != nil {
		t.Fatalf("NewRepository(%q) failed: %v", dbPath, err)
	}
	if err := applyFreshSchema(repo); err != nil {
		_ = repo.Close()
		t.Fatalf("applyFreshSchema: %v", err)
	}
	return repo
}

// applyFreshSchema creates the current clipboard_items schema (including sensitive).
// Unlike AutoMigrate it does not run upgrade ALTER paths.
func applyFreshSchema(r *Repository) error {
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
		return err
	}
	_, err = r.db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_time_stamp ON clipboard_items(time_stamp);
		CREATE INDEX IF NOT EXISTS idx_text_hash ON clipboard_items(text_hash)
	`)
	return err
}
