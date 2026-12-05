package clipboard

import (
	"path/filepath"
	"testing"

	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/storage"
)

func setupPersistDB(t *testing.T) *storage.Repository {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	repo := storage.TestRepository(t, dbPath)
	t.Cleanup(func() { _ = repo.Close() })
	return repo
}

func assertPersistCount(t *testing.T, repo *storage.Repository, expected int) {
	t.Helper()
	count, err := repo.Count()
	if err != nil {
		t.Fatalf("Count() failed: %v", err)
	}
	if count != expected {
		t.Errorf("expected count=%d, got %d", expected, count)
	}
}

func mustPersistRead(t *testing.T, repo *storage.Repository) []storage.ClipboardItem {
	t.Helper()
	items, err := repo.Read(0, 10)
	if err != nil {
		t.Fatalf("Read(0, 10) failed: %v", err)
	}
	return items
}

func TestPersist(t *testing.T) {
	t.Parallel()

	secret := "ghp_1234567890ab"
	normal := "hello clipboard"

	tests := []struct {
		name      string
		cfg       *config.Config
		text      string
		wantCount int
		wantSens  bool
	}{
		{
			name: "store_short marks sensitive",
			cfg: &config.Config{
				SensitiveDetect: true,
				SensitiveAction: config.SensitiveActionStoreShort,
			},
			text:      secret,
			wantCount: 1,
			wantSens:  true,
		},
		{
			name: "skip does not persist",
			cfg: &config.Config{
				SensitiveDetect: true,
				SensitiveAction: config.SensitiveActionSkip,
			},
			text:      secret,
			wantCount: 0,
		},
		{
			name: "detect off stores as normal",
			cfg: &config.Config{
				SensitiveDetect: false,
				SensitiveAction: config.SensitiveActionStoreShort,
			},
			text:      secret,
			wantCount: 1,
			wantSens:  false,
		},
		{
			name: "normal text stored",
			cfg: &config.Config{
				SensitiveDetect: true,
				SensitiveAction: config.SensitiveActionStoreShort,
			},
			text:      normal,
			wantCount: 1,
			wantSens:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := setupPersistDB(t)
			if err := Persist(repo, tt.cfg, []byte(tt.text)); err != nil {
				t.Fatalf("Persist() failed: %v", err)
			}
			assertPersistCount(t, repo, tt.wantCount)
			if tt.wantCount == 0 {
				return
			}
			items := mustPersistRead(t, repo)
			if items[0].Sensitive != tt.wantSens {
				t.Errorf("expected Sensitive=%v, got %v", tt.wantSens, items[0].Sensitive)
			}
		})
	}
}

func TestPersist_skipLeavesExisting(t *testing.T) {
	t.Parallel()
	repo := setupPersistDB(t)
	text := []byte("ghp_1234567890ab")

	storeCfg := &config.Config{
		SensitiveDetect: true,
		SensitiveAction: config.SensitiveActionStoreShort,
	}
	if err := Persist(repo, storeCfg, text); err != nil {
		t.Fatalf("Persist() store_short failed: %v", err)
	}

	skipCfg := &config.Config{
		SensitiveDetect: true,
		SensitiveAction: config.SensitiveActionSkip,
	}
	if err := Persist(repo, skipCfg, text); err != nil {
		t.Fatalf("Persist() skip failed: %v", err)
	}

	assertPersistCount(t, repo, 1)
	items := mustPersistRead(t, repo)
	if !items[0].Sensitive {
		t.Error("expected existing sensitive row to stay unchanged after skip")
	}
}

func TestClassifyWriter(t *testing.T) {
	t.Parallel()
	repo := setupPersistDB(t)
	w := ClassifyWriter{
		DB: repo,
		Cfg: &config.Config{
			SensitiveDetect: true,
			SensitiveAction: config.SensitiveActionSkip,
		},
	}
	if err := w.Write([]byte("ghp_1234567890ab")); err != nil {
		t.Fatalf("ClassifyWriter.Write() failed: %v", err)
	}
	assertPersistCount(t, repo, 0)
}

func TestClassifyWriter_OnStored(t *testing.T) {
	t.Parallel()

	t.Run("called after store", func(t *testing.T) {
		t.Parallel()
		repo := setupPersistDB(t)
		called := 0
		w := ClassifyWriter{
			DB: repo,
			Cfg: &config.Config{
				SensitiveDetect: true,
				SensitiveAction: config.SensitiveActionStoreShort,
			},
			OnStored: func() { called++ },
		}
		if err := w.Write([]byte("hello")); err != nil {
			t.Fatalf("Write() failed: %v", err)
		}
		if called != 1 {
			t.Fatalf("OnStored calls = %d, want 1", called)
		}
	})

	t.Run("not called on skip", func(t *testing.T) {
		t.Parallel()
		repo := setupPersistDB(t)
		called := 0
		w := ClassifyWriter{
			DB: repo,
			Cfg: &config.Config{
				SensitiveDetect: true,
				SensitiveAction: config.SensitiveActionSkip,
			},
			OnStored: func() { called++ },
		}
		if err := w.Write([]byte("ghp_1234567890ab")); err != nil {
			t.Fatalf("Write() failed: %v", err)
		}
		if called != 0 {
			t.Fatalf("OnStored calls = %d, want 0", called)
		}
	})
}
