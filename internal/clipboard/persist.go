package clipboard

import (
	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/sensitive"
	"github.com/kaliv0/homie/internal/storage"
)

// Persist classifies text when detect is on, then writes or skips.
// skip returns nil so TrackClipboard keeps running.
func Persist(db *storage.Repository, cfg *config.Config, text []byte) error {
	return persist(db, cfg, text, nil)
}

func persist(db *storage.Repository, cfg *config.Config, text []byte, onStored func()) error {
	isSensitive := false
	if cfg.SensitiveDetect {
		isSensitive = sensitive.IsSensitive(string(text))
	}
	if isSensitive && cfg.SensitiveAction == config.SensitiveActionSkip {
		return nil
	}
	if err := db.Write(text, isSensitive); err != nil {
		return err
	}
	if onStored != nil {
		onStored()
	}
	return nil
}

// ClassifyWriter adapts Repository + config for TrackClipboard.
type ClassifyWriter struct {
	DB  *storage.Repository
	Cfg *config.Config
	// OnStored runs after a successful Repository.Write (not on skip).
	OnStored func()
}

// Write implements Writer.
func (w ClassifyWriter) Write(item []byte) error {
	return persist(w.DB, w.Cfg, item, w.OnStored)
}
