package cmd

import (
	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/log"
	"github.com/kaliv0/homie/internal/storage"
)

// openDB opens the database, withSetup also creates the schema and restricts file permissions.
func openDB(withSetup bool) (*storage.Repository, error) {
	dbPath, err := config.DBPath()
	if err != nil {
		return nil, err
	}
	db, err := storage.NewRepository(dbPath)
	if err != nil || !withSetup {
		return db, err
	}
	if err := db.AutoMigrate(); err != nil {
		closeDB(db)
		return nil, err
	}
	if err := db.SetDBFilesPermissions(); err != nil {
		closeDB(db)
		return nil, err
	}
	return db, nil
}

func closeDB(db *storage.Repository) {
	if closeErr := db.Close(); closeErr != nil {
		log.Println(closeErr)
	}
}
