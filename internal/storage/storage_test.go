package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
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
)

func setupTestDB(t *testing.T) *Repository {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")

	repo, err := NewRepository(dbPath)
	if err != nil {
		t.Fatalf("NewRepository(%q) failed: %v", dbPath, err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	if err := repo.AutoMigrate(); err != nil {
		t.Fatalf("AutoMigrate() failed: %v", err)
	}
	return repo
}

// insertItem inserts a row directly -> bypasses Write so tests control the timestamp.
func insertItem(t *testing.T, repo *Repository, text string, ts time.Time) {
	t.Helper()
	_, err := repo.db.Exec(
		`INSERT INTO clipboard_items (clip_text, text_hash, time_stamp) VALUES (?, ?, ?)`,
		text, hashOf(text), ts.UnixNano())
	if err != nil {
		t.Fatalf("insertItem(%q) failed: %v", text, err)
	}
}

// hashOf returns the text_hash Write stores for text.
func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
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
func mustRead(t *testing.T, repo *Repository, after *ClipboardItem, limit int) []ClipboardItem {
	t.Helper()
	items, err := repo.Read(after, limit)
	if err != nil {
		t.Fatalf("Read(limit=%d) failed: %v", limit, err)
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

func TestNewRepository_PragmasPerConnection(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	ctx := context.Background()

	conns := make([]*sql.Conn, 0, maxDbConnections)
	for range maxDbConnections {
		conn, err := repo.db.Conn(ctx)
		if err != nil {
			t.Fatalf("Conn() failed: %v", err)
		}
		conns = append(conns, conn)
	}
	defer func() {
		for _, conn := range conns {
			_ = conn.Close()
		}
	}()

	for i, conn := range conns {
		var busyTimeout, synchronous int
		var journal string
		if err := conn.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
			t.Fatalf("conn %d: PRAGMA busy_timeout failed: %v", i, err)
		}
		if err := conn.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&synchronous); err != nil {
			t.Fatalf("conn %d: PRAGMA synchronous failed: %v", i, err)
		}
		if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journal); err != nil {
			t.Fatalf("conn %d: PRAGMA journal_mode failed: %v", i, err)
		}
		if want := int(dbBusyTimeout.Milliseconds()); busyTimeout != want {
			t.Errorf("conn %d: busy_timeout = %d, want %d", i, busyTimeout, want)
		}
		if synchronous != 1 { // NORMAL
			t.Errorf("conn %d: synchronous = %d, want 1 (NORMAL)", i, synchronous)
		}
		if !strings.EqualFold(journal, journalMode) {
			t.Errorf("conn %d: journal_mode = %q, want %q", i, journal, journalMode)
		}
	}
}

func TestNewRepository_PathWithQuestionMark(t *testing.T) {
	t.Parallel()
	_, err := NewRepository(filepath.Join(t.TempDir(), "odd?.db"))
	if err == nil {
		t.Fatal("expected error for path containing '?', got nil")
	}
}

func TestAutoMigrate(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)

	for _, obj := range []struct{ kind, name string }{
		{"table", "clipboard_items"},
		{"index", "idx_time_stamp"},
	} {
		var name string
		err := repo.db.Get(&name, `SELECT name FROM sqlite_master WHERE type = ? AND name = ?`, obj.kind, obj.name)
		if err != nil {
			t.Errorf("expected %s %s to exist: %v", obj.kind, obj.name, err)
		}
	}
}

func TestAutoMigrate_UniqueTextHash(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	insertItem(t, repo, "dup", time.Now())

	_, err := repo.db.Exec(
		`INSERT INTO clipboard_items (clip_text, text_hash, time_stamp) VALUES (?, ?, ?)`,
		"dup", hashOf("dup"), time.Now().UnixNano())
	if err == nil {
		t.Fatal("expected UNIQUE constraint error for a repeated text_hash, got nil")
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
		if perm := info.Mode().Perm(); perm != dbFilePerm {
			t.Errorf("%q: expected mode %04o, got %04o", path, dbFilePerm, perm)
		}
	}
}

func TestAutoMigrate_IndexNameTaken(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	if _, err := repo.db.Exec(`DROP INDEX idx_time_stamp; CREATE TABLE idx_time_stamp (x)`); err != nil {
		t.Fatal(err)
	}
	if err := repo.AutoMigrate(); err == nil {
		t.Fatal("expected error when idx_time_stamp is taken by a table")
	}
}

func TestSetDBFilesPermissions_Errors(t *testing.T) {
	t.Parallel()
	if err := (&Repository{}).SetDBFilesPermissions(); err != nil {
		t.Errorf("empty path: expected nil, got %v", err)
	}
	missing := &Repository{dbPath: filepath.Join(t.TempDir(), "missing.db")}
	if err := missing.SetDBFilesPermissions(); err == nil {
		t.Error("missing db file: expected error, got nil")
	}
}

func TestRepository_ClosedDB(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	_ = repo.Close()

	for name, call := range map[string]func() error{
		"AutoMigrate":     repo.AutoMigrate,
		"Read":            func() error { _, err := repo.Read(nil, 1); return err },
		"DeleteExcess":    func() error { return repo.DeleteExcess(1) },
		"DeleteOldest":    func() error { return repo.DeleteOldest(1) },
		"Count":           func() error { _, err := repo.Count(); return err },
		"Reset":           repo.Reset,
		"CleanOldHistory": func() error { return CleanOldHistory(repo, CleanupConfig{Threshold: 1}) },
	} {
		if err := call(); err == nil {
			t.Errorf("%s on closed db: expected error, got nil", name)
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
				if err := repo.Write([]byte(text)); err != nil {
					t.Fatalf("Write(%q) failed: %v", text, err)
				}
			}
			want := slices.Clone(tt.texts)
			slices.Reverse(want) // Read is newest-first
			assertClipTexts(t, mustRead(t, repo, nil, len(want)+1), want)
		})
	}
}

func TestWrite_Deduplication(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)

	if err := repo.Write([]byte("same")); err != nil {
		t.Fatalf("first Write() failed: %v", err)
	}
	ts1 := mustRead(t, repo, nil, 10)[0].TimeStamp

	if err := repo.Write([]byte("same")); err != nil {
		t.Fatalf("second Write() failed: %v", err)
	}
	items := mustRead(t, repo, nil, 10)
	if len(items) != 1 {
		t.Fatalf("expected 1 item after dedup, got %d", len(items))
	}
	if items[0].TimeStamp <= ts1 {
		t.Errorf("expected updated timestamp to be after original: %v vs %v", items[0].TimeStamp, ts1)
	}
}

func TestWrite_ConcurrentSameText(t *testing.T) {
	t.Parallel()
	for round := range 20 {
		repo := setupTestDB(t)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for range 8 {
			wg.Go(func() {
				<-start
				if err := repo.Write([]byte("same")); err != nil {
					t.Errorf("round %d: Write() failed: %v", round, err)
				}
			})
		}
		close(start)
		wg.Wait()
		assertCount(t, repo, 1)
	}
}

func TestWrite_MultipleUniqueItems(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	for i := range 20 {
		if err := repo.Write(fmt.Appendf(nil, "item-%d", i)); err != nil {
			t.Fatalf("Write(item-%d) failed: %v", i, err)
		}
	}
	assertCount(t, repo, 20)
}

func TestRead_Ordering(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	seedItems(t, repo, 3)

	assertClipTexts(t, mustRead(t, repo, nil, 10), []string{"item-2", "item-1", "item-0"})
}

func TestRead_OrderingAcrossDST(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	// after clocks go back, a later item can have an earlier wall time: 03:30 EEST, then 02:45 EET
	before := time.Date(2026, 10, 25, 3, 30, 0, 0, time.FixedZone("EEST", 3*60*60))
	after := before.Add(15 * time.Minute).In(time.FixedZone("EET", 2*60*60))
	insertItem(t, repo, "before", before)
	insertItem(t, repo, "after", after)

	assertClipTexts(t, mustRead(t, repo, nil, 10), []string{"after", "before"})
}

func TestRead_Limits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		numItems int
		limit    int
		wantLen  int
	}{
		{"zero limit", 3, 0, 0},
		{"limit one", 5, 1, 1},
		{"limit larger than count", 3, 100, 3},
		{"empty table", 0, 10, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := setupTestDB(t)
			seedItems(t, repo, tt.numItems)

			if items := mustRead(t, repo, nil, tt.limit); len(items) != tt.wantLen {
				t.Errorf("expected %d items, got %d", tt.wantLen, len(items))
			}
		})
	}
}

func TestRead_After(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	seedItems(t, repo, 5)

	page1 := mustRead(t, repo, nil, 2)
	assertClipTexts(t, page1, []string{"item-4", "item-3"})
	page2 := mustRead(t, repo, &page1[1], 2)
	assertClipTexts(t, page2, []string{"item-2", "item-1"})
	page3 := mustRead(t, repo, &page2[1], 2)
	assertClipTexts(t, page3, []string{"item-0"})
	assertClipTexts(t, mustRead(t, repo, &page3[0], 2), nil)
}

// TestRead_AfterWithChanges changes history between pages, like the daemon while the finder is open.
func TestRead_AfterWithChanges(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(t *testing.T, repo *Repository)
		want   []string
	}{
		{"new item", func(t *testing.T, repo *Repository) {
			insertItem(t, repo, "new", time.Now().Add(time.Hour))
		}, []string{"item-2", "item-1", "item-0"}},
		{"older item copied again", func(t *testing.T, repo *Repository) {
			if err := repo.Write([]byte("item-1")); err != nil {
				t.Fatalf("Write() failed: %v", err)
			}
		}, []string{"item-2", "item-0"}},
		{"newest items deleted", func(t *testing.T, repo *Repository) {
			if _, err := repo.db.Exec(`DELETE FROM clipboard_items WHERE clip_text IN ('item-4', 'item-3')`); err != nil {
				t.Fatalf("delete failed: %v", err)
			}
		}, []string{"item-2", "item-1", "item-0"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := setupTestDB(t)
			seedItems(t, repo, 5)

			page1 := mustRead(t, repo, nil, 2)
			tt.change(t, repo)
			assertClipTexts(t, mustRead(t, repo, &page1[1], 10), tt.want)
		})
	}
}

func TestRead_AfterSameTimestamp(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	ts := time.Now()
	for _, text := range []string{"a", "b", "c"} {
		insertItem(t, repo, text, ts)
	}

	page1 := mustRead(t, repo, nil, 2)
	assertClipTexts(t, page1, []string{"c", "b"}) // equal timestamps: higher id first
	assertClipTexts(t, mustRead(t, repo, &page1[1], 2), []string{"a"})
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
				assertClipTexts(t, mustRead(t, repo, nil, 10), tt.wantTexts)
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
			seedItems(t, repo, tt.newCount)

			if err := repo.DeleteOldest(tt.ttl); err != nil {
				t.Fatalf("DeleteOldest(%d) failed: %v", tt.ttl, err)
			}
			assertCount(t, repo, tt.wantCount)
		})
	}
}

func TestDeleteOldest_Boundary(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)
	cutoff := time.Now().AddDate(0, 0, -7)
	insertItem(t, repo, "just-inside", cutoff.Add(time.Minute))
	insertItem(t, repo, "just-outside", cutoff.Add(-time.Minute))

	if err := repo.DeleteOldest(7); err != nil {
		t.Fatalf("DeleteOldest(7) failed: %v", err)
	}
	assertClipTexts(t, mustRead(t, repo, nil, 10), []string{"just-inside"})
}

func TestReset(t *testing.T) {
	t.Parallel()
	repo := setupTestDB(t)

	if err := repo.Write([]byte("before-reset")); err != nil {
		t.Fatalf("Write() failed: %v", err)
	}
	if err := repo.Reset(); err != nil {
		t.Fatalf("Reset() failed: %v", err)
	}
	assertCount(t, repo, 0)

	if err := repo.Write([]byte("after-reset")); err != nil {
		t.Fatalf("Write() after reset failed: %v", err)
	}
	assertClipTexts(t, mustRead(t, repo, nil, 10), []string{"after-reset"})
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
				assertClipTexts(t, mustRead(t, repo, nil, 10), tt.wantTexts)
			}
		})
	}
}

// TestWrite_ErrorsHideContent checks storage errors never carry clipboard text or its hash -> they end up in the log.
func TestWrite_ErrorsHideContent(t *testing.T) {
	const secret = "hunter2-secret"
	hash := hashOf(secret)

	block := func(t *testing.T, repo *Repository, op string) {
		t.Helper()
		stmt := fmt.Sprintf(`CREATE TRIGGER block_%[1]s BEFORE %[1]s ON clipboard_items
			BEGIN SELECT RAISE(ABORT, 'blocked'); END`, op)
		if _, err := repo.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name  string
		setup func(t *testing.T, repo *Repository)
	}{
		{"insert", func(t *testing.T, repo *Repository) { block(t, repo, "INSERT") }},
		{"update", func(t *testing.T, repo *Repository) {
			if err := repo.Write([]byte(secret)); err != nil {
				t.Fatal(err)
			}
			block(t, repo, "UPDATE")
		}},
		{"closed db", func(t *testing.T, repo *Repository) { _ = repo.Close() }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := setupTestDB(t)
			tt.setup(t, repo)

			err := repo.Write([]byte(secret))
			if err == nil {
				t.Fatal("expected write error")
			}
			if msg := err.Error(); strings.Contains(msg, secret) || strings.Contains(msg, hash) {
				t.Fatalf("error leaks clipboard content: %q", msg)
			}
		})
	}
}
