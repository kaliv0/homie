package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

func setupTestDB(t *testing.T) *Repository {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	repo := TestRepository(t, dbPath)
	t.Cleanup(func() { _ = repo.Close() })
	return repo
}

// insertItem inserts a row directly -> bypasses Write so tests control the timestamp.
func insertItem(t *testing.T, repo *Repository, text string, ts time.Time) {
	t.Helper()
	_, err := repo.db.Exec(
		`INSERT INTO clipboard_items (clip_text, text_hash, time_stamp) VALUES (?, ?, ?)`,
		text, "hash-"+text, ts)
	if err != nil {
		t.Fatalf("insertItem(%q) failed: %v", text, err)
	}
}

// seedItems inserts item-0..item-(n-1) with timestamps spaced 1s apart -> item-(n-1) is newest.
func seedItems(t *testing.T, repo *Repository, n int) {
	t.Helper()
	base := time.Now().Add(-time.Duration(n-1) * time.Second)
	for i := range n {
		insertItem(t, repo, fmt.Sprintf("item-%d", i), base.Add(time.Duration(i)*time.Second))
	}
}

// insertOldItems inserts n items with a timestamp daysAgo in the past.
func insertOldItems(t *testing.T, repo *Repository, n, daysAgo int) {
	t.Helper()
	ts := time.Now().Add(-time.Duration(daysAgo) * 24 * time.Hour)
	for i := range n {
		insertItem(t, repo, fmt.Sprintf("old-%d", i), ts)
	}
}

// assertCount asserts the total count of items in the repo.
func assertCount(t *testing.T, repo *Repository, expected int) {
	t.Helper()
	count, err := repo.Count()
	if err != nil {
		t.Fatalf("Count() failed: %v", err)
	}
	if count != expected {
		t.Errorf("expected count=%d, got %d", expected, count)
	}
}

// mustRead calls repo.Read and fails the test on error.
func mustRead(t *testing.T, repo *Repository, offset, limit int) []ClipboardItem {
	t.Helper()
	items, err := repo.Read(offset, limit)
	if err != nil {
		t.Fatalf("Read(%d, %d) failed: %v", offset, limit, err)
	}
	return items
}

func assertClipTexts(t *testing.T, items []ClipboardItem, want []string) {
	t.Helper()
	if len(items) != len(want) {
		t.Fatalf("expected %d items, got %d", len(want), len(items))
	}
	for i, w := range want {
		if items[i].ClipText != w {
			t.Errorf("item[%d]: want %q, got %q", i, w, items[i].ClipText)
		}
	}
}

func TestSqliteDSN(t *testing.T) {
	t.Parallel()
	tests := []struct {
		path, want string
	}{
		{"/tmp/homie.db", "/tmp/homie.db?_txlock=immediate"},
		{"/tmp/homie.db?mode=rwc", "/tmp/homie.db?mode=rwc&_txlock=immediate"},
	}
	for _, tt := range tests {
		if got := sqliteDSN(tt.path); got != tt.want {
			t.Errorf("sqliteDSN(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}

func TestNewRepository(t *testing.T) {
	t.Parallel()
	dbPath := setupTestDB(t).dbPath

	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("expected database file at %q: %v", dbPath, err)
	}
}

func TestNewRepository_InvalidPath(t *testing.T) {
	t.Parallel()
	_, err := NewRepository("/nonexistent/path/to/db.sqlite")
	if err == nil {
		t.Fatal("expected error for invalid path, got nil")
	}
}

func TestAutoMigrate(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "migrate.db")
	repo, err := NewRepository(dbPath)
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	if err := repo.AutoMigrate(); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}

	for _, obj := range []struct{ kind, name string }{
		{"table", "clipboard_items"},
		{"index", "idx_time_stamp"},
		{"index", "idx_text_hash"},
	} {
		var name string
		err := repo.db.Get(&name, `SELECT name FROM sqlite_master WHERE type = ? AND name = ?`, obj.kind, obj.name)
		if err != nil {
			t.Errorf("expected %s %s to exist: %v", obj.kind, obj.name, err)
		}
	}
}

func TestSetDBFilesPermissions(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	repo := setupTestDB(t)
	dbPath := repo.dbPath

	if err := repo.SetDBFilesPermissions(); err != nil {
		t.Fatalf("SetDBFilesPermissions: %v", err)
	}

	for _, path := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("%q: expected mode 0600, got %04o", path, perm)
		}
	}
}

func TestWrite(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		texts []string
	}{
		{"insert", []string{"hello world"}},
		{"empty", []string{""}},
		{"large", []string{strings.Repeat("a", 10000)}},
		{"special characters", []string{
			"hello\nworld",
			"tab\there",
			"quote'test",
			`double"quote`,
			"emoji 🎉",
			"null\x00byte",
			"unicode: こんにちは",
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := setupTestDB(t)
			for _, text := range tt.texts {
				if err := repo.Write([]byte(text), false); err != nil {
					t.Fatalf("Write(%q) failed: %v", text, err)
				}
			}
			want := slices.Clone(tt.texts)
			slices.Reverse(want) // Read is newest-first
			assertClipTexts(t, mustRead(t, repo, 0, len(want)+1), want)
		})
	}
}

func TestWrite_Deduplication(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)

	if err := repo.Write([]byte("same"), false); err != nil {
		t.Fatalf("first Write() failed: %v", err)
	}
	ts1 := mustRead(t, repo, 0, 10)[0].TimeStamp

	if err := repo.Write([]byte("same"), false); err != nil {
		t.Fatalf("second Write() failed: %v", err)
	}
	items := mustRead(t, repo, 0, 10)
	if len(items) != 1 {
		t.Fatalf("expected 1 item after dedup, got %d", len(items))
	}
	if !items[0].TimeStamp.After(ts1) {
		t.Errorf("expected updated timestamp to be after original: %v vs %v", items[0].TimeStamp, ts1)
	}
}

func TestWrite_MultipleUniqueItems(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	for i := range 20 {
		if err := repo.Write(fmt.Appendf(nil, "item-%d", i), false); err != nil {
			t.Fatalf("Write(item-%d) failed: %v", i, err)
		}
	}
	assertCount(t, repo, 20)
}

func TestRead_Ordering(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	seedItems(t, repo, 3)

	assertClipTexts(t, mustRead(t, repo, 0, 10), []string{"item-2", "item-1", "item-0"})
}

func TestRead_Limits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		numItems int
		offset   int
		limit    int
		wantLen  int
	}{
		{"zero limit", 3, 0, 0, 0},
		{"limit one", 5, 0, 1, 1},
		{"limit larger than count", 3, 0, 100, 3},
		{"offset beyond count", 3, 10, 5, 0},
		{"offset partial", 5, 3, 10, 2},
		{"empty table", 0, 0, 10, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := setupTestDB(t)
			seedItems(t, repo, tt.numItems)

			if items := mustRead(t, repo, tt.offset, tt.limit); len(items) != tt.wantLen {
				t.Errorf("expected %d items, got %d", tt.wantLen, len(items))
			}
		})
	}
}

func TestDeleteExcess(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		numItems    int
		deleteCount int
		wantCount   int
		wantTexts   []string // newest-first, when set
	}{
		{"delete some", 5, 2, 3, []string{"item-4", "item-3", "item-2"}},
		{"delete zero", 5, 0, 5, nil},
		{"delete more than total", 3, 10, 0, nil},
		{"delete exact total", 5, 5, 0, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := setupTestDB(t)
			seedItems(t, repo, tt.numItems)

			if err := repo.DeleteExcess(tt.deleteCount); err != nil {
				t.Fatalf("DeleteExcess(%d) failed: %v", tt.deleteCount, err)
			}
			assertCount(t, repo, tt.wantCount)
			if tt.wantTexts != nil {
				assertClipTexts(t, mustRead(t, repo, 0, 10), tt.wantTexts)
			}
		})
	}
}

func TestDeleteOldest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		oldDays   int
		oldCount  int
		newCount  int
		ttl       int
		wantCount int
	}{
		{"removes old items", 10, 1, 1, 7, 1},
		{"keeps recent with ttl=0", 0, 0, 1, 0, 1},
		{"removes all old", 30, 3, 0, 7, 0},
		{"mixed ages", 20, 2, 3, 7, 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := setupTestDB(t)
			insertOldItems(t, repo, tt.oldCount, tt.oldDays)
			if tt.ttl == 0 && tt.newCount > 0 {
				// ttl=0 deletes rows with time_stamp before SQLite now.
				// Seed ahead of now -> avoids flaky deletes from Go/SQLite clock skew.
				for i := range tt.newCount {
					insertItem(t, repo, fmt.Sprintf("item-%d", i), time.Now().Add(time.Minute))
				}
			} else {
				seedItems(t, repo, tt.newCount)
			}

			if err := repo.DeleteOldest(tt.ttl); err != nil {
				t.Fatalf("DeleteOldest(%d) failed: %v", tt.ttl, err)
			}
			assertCount(t, repo, tt.wantCount)
		})
	}
}

func TestReset(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)

	if err := repo.Write([]byte("before-reset"), false); err != nil {
		t.Fatalf("Write() failed: %v", err)
	}
	if err := repo.Reset(); err != nil {
		t.Fatalf("Reset() failed: %v", err)
	}
	assertCount(t, repo, 0)

	if err := repo.Write([]byte("after-reset"), false); err != nil {
		t.Fatalf("Write() after reset failed: %v", err)
	}
	assertClipTexts(t, mustRead(t, repo, 0, 10), []string{"after-reset"})
}

func TestCleanOldHistory_TTL(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	seedItems(t, repo, 10)
	insertOldItems(t, repo, 2, 20)
	// TTL=7 removes only the 2 old items. threshold=5 would trim more but is ignored.
	cfg := CleanupConfig{TTL: 7, Threshold: 5, Keep: 5}
	if err := CleanOldHistory(repo, cfg); err != nil {
		t.Fatalf("CleanOldHistory() failed: %v", err)
	}
	assertCount(t, repo, 10)
}

func TestWrite_SensitiveRoundTrip(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)

	if err := repo.Write([]byte("secret-token"), true); err != nil {
		t.Fatalf("Write(sensitive) failed: %v", err)
	}
	if err := repo.Write([]byte("normal-text"), false); err != nil {
		t.Fatalf("Write(normal) failed: %v", err)
	}

	items := mustRead(t, repo, 0, 10)
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	byText := map[string]ClipboardItem{}
	for _, item := range items {
		byText[item.ClipText] = item
	}
	if !byText["secret-token"].Sensitive {
		t.Error("expected secret-token to be sensitive")
	}
	if byText["normal-text"].Sensitive {
		t.Error("expected normal-text not to be sensitive")
	}
}

func TestWrite_DedupUpdatesSensitive(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)

	if err := repo.Write([]byte("same"), false); err != nil {
		t.Fatalf("first Write() failed: %v", err)
	}
	if mustRead(t, repo, 0, 1)[0].Sensitive {
		t.Fatal("expected first write not sensitive")
	}

	if err := repo.Write([]byte("same"), true); err != nil {
		t.Fatalf("second Write() failed: %v", err)
	}
	items := mustRead(t, repo, 0, 10)
	if len(items) != 1 {
		t.Fatalf("expected 1 item after dedup, got %d", len(items))
	}
	if !items[0].Sensitive {
		t.Error("expected dedup Write to set sensitive=true")
	}

	if err := repo.Write([]byte("same"), false); err != nil {
		t.Fatalf("third Write() failed: %v", err)
	}
	if mustRead(t, repo, 0, 1)[0].Sensitive {
		t.Error("expected dedup Write to clear sensitive flag")
	}
}

func TestDeleteExpiredSensitive(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)

	old := time.Now().Add(-2 * time.Minute)
	fresh := time.Now()
	_, err := repo.db.Exec(
		`INSERT INTO clipboard_items (clip_text, text_hash, time_stamp, sensitive) VALUES (?, ?, ?, 1)`,
		"old-secret", "hash-old-secret", old)
	if err != nil {
		t.Fatalf("insert old sensitive: %v", err)
	}
	_, err = repo.db.Exec(
		`INSERT INTO clipboard_items (clip_text, text_hash, time_stamp, sensitive) VALUES (?, ?, ?, 1)`,
		"fresh-secret", "hash-fresh-secret", fresh)
	if err != nil {
		t.Fatalf("insert fresh sensitive: %v", err)
	}
	_, err = repo.db.Exec(
		`INSERT INTO clipboard_items (clip_text, text_hash, time_stamp, sensitive) VALUES (?, ?, ?, 0)`,
		"old-normal", "hash-old-normal", old)
	if err != nil {
		t.Fatalf("insert old normal: %v", err)
	}

	if err := repo.DeleteExpiredSensitive(30); err != nil {
		t.Fatalf("DeleteExpiredSensitive: %v", err)
	}

	items := mustRead(t, repo, 0, 10)
	got := map[string]bool{}
	for _, item := range items {
		got[item.ClipText] = true
	}
	if got["old-secret"] {
		t.Error("expected old sensitive row deleted")
	}
	if !got["fresh-secret"] {
		t.Error("expected fresh sensitive row kept")
	}
	if !got["old-normal"] {
		t.Error("expected normal row untouched")
	}
}

func TestWrite_DeleteExpiredSensitive_Concurrent(t *testing.T) {
	repo := setupTestDB(t)
	errCh := make(chan error, 8*40)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 20 {
				if err := repo.Write(fmt.Appendf(nil, "item-%d-%d-%d", g, i, time.Now().UnixNano()), i%2 == 0); err != nil {
					errCh <- err
				}
				if err := repo.DeleteExpiredSensitive(10); err != nil {
					errCh <- err
				}
			}
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent Write/DeleteExpiredSensitive: %v", err)
	}
}

func TestWrite_ConcurrentSameHash_NoDuplicate(t *testing.T) {
	repo := setupTestDB(t)
	const n = 16
	errCh := make(chan error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if err := repo.Write([]byte("tmux-yank-same"), i%2 == 0); err != nil {
				errCh <- err
			}
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent Write: %v", err)
	}
	assertCount(t, repo, 1)
}

func TestCleanOldHistory_Threshold(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		numItems  int
		threshold int
		keep      int
		wantCount int
		wantTexts []string // when set, verify surviving rows (newest-first)
	}{
		{"trims to keep", 10, 5, 5, 5, []string{"item-9", "item-8", "item-7", "item-6", "item-5"}},
		{"under threshold no-op", 5, 10, 3, 5, nil},
		{"keep reaches total no-op", 5, 3, 5, 5, nil},
		{"keep zero wipes when over threshold", 10, 5, 0, 0, nil},
		{"threshold zero trims to keep", 10, 0, 3, 3, []string{"item-9", "item-8", "item-7"}},
		{"threshold zero keep zero wipes all", 5, 0, 0, 0, nil},
		{"empty db", 0, 0, 0, 0, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := setupTestDB(t)
			seedItems(t, repo, tt.numItems)

			cfg := CleanupConfig{TTL: 0, Threshold: tt.threshold, Keep: tt.keep}
			if err := CleanOldHistory(repo, cfg); err != nil {
				t.Fatalf("CleanOldHistory() failed: %v", err)
			}
			assertCount(t, repo, tt.wantCount)
			if tt.wantTexts != nil {
				assertClipTexts(t, mustRead(t, repo, 0, 10), tt.wantTexts)
			}
		})
	}
}
