package cmd

import (
	"context"
	"fmt"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	gclip "golang.design/x/clipboard"

	"github.com/kaliv0/homie/assets/ascii"
	"github.com/kaliv0/homie/internal/clipboard"
	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/daemon"
	"github.com/kaliv0/homie/internal/log"
	"github.com/kaliv0/homie/internal/storage"
)

const (
	sensitiveSweepInterval   = 10 * time.Second
	sensitiveSweepIdleWindow = 1 * time.Second
)

var (
	startDaemonCmd = &cobra.Command{
		Use:                   "start",
		Short:                 "Start clipboard manager",
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			running, _, err := daemon.Status(cfg)
			if err != nil {
				return err
			}
			if running {
				if log.Verbose() {
					log.Println("homie daemon is already running")
				}
				return nil
			}
			if err := spawnDaemon(cmd); err != nil {
				return err
			}
			if log.Verbose() {
				log.Println("homie daemon started")
			}
			return nil
		},
	}

	restartDaemonCmd = &cobra.Command{
		Use:                   "restart",
		Short:                 "Restart clipboard manager",
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := daemon.Stop(cfg); err != nil {
				return err
			}
			if err := spawnDaemon(cmd); err != nil {
				return err
			}
			if log.Verbose() {
				log.Println("homie daemon restarted")
			}
			return nil
		},
	}

	runCmd = &cobra.Command{
		Use:    "run",
		Hidden: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runProcess(cfg)
		},
	}

	stopCmd = &cobra.Command{
		Use:                   "stop",
		Short:                 "Stop clipboard manager",
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := daemon.Stop(cfg); err != nil {
				return err
			}
			if log.Verbose() {
				log.Println("homie daemon stopped")
			}
			return nil
		},
	}

	statusCmd = &cobra.Command{
		Use:                   "status",
		Short:                 "Show clipboard manager daemon status",
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			running, pid, err := daemon.Status(cfg)
			if err != nil {
				return err
			}
			if running {
				fmt.Printf("running (pid %d)\n", pid)
				return nil
			}
			fmt.Println("not running")
			return nil
		},
	}
)

func spawnDaemon(cmd *cobra.Command) error {
	return daemon.Start(cfg, cmd.Root().Name(), "run")
}

func runProcess(cfg *config.Config) error {
	lock, err := daemon.Acquire(cfg)
	if err != nil {
		return err
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil {
			log.Println(releaseErr)
		}
	}()

	db, err := openDB()
	if err != nil {
		return err
	}
	defer closeDB(db)

	if err := db.AutoMigrate(); err != nil {
		return err
	}
	if err := db.SetDBFilesPermissions(); err != nil {
		return err
	}

	cleanup := storage.CleanupConfig{
		TTL:       cfg.TTL,
		Keep:      cfg.Keep,
		Threshold: cfg.Threshold,
	}
	if err := storage.CleanOldHistory(db, cleanup); err != nil {
		log.Println(err)
	}
	if err := db.DeleteExpiredSensitive(cfg.SensitiveTTLSeconds); err != nil && log.Verbose() {
		log.Println(err)
	}

	// Ignore SIGHUP so the daemon survives terminal/session closure (e.g. tmux exit)
	signal.Ignore(syscall.SIGHUP)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	var sweepWG sync.WaitGroup
	// Cancel first, then wait for sweep, then closeDB (defer LIFO).
	defer func() {
		stop()
		sweepWG.Wait()
	}()

	var lastWriteAt atomic.Int64 // unix nano; 0 means no watch write yet
	sweepWG.Go(func() {
		sweepExpiredSensitive(ctx, db, cfg.SensitiveTTLSeconds, &lastWriteAt)
	})

	if err := gclip.Init(); err != nil {
		return fmt.Errorf("failed to initialize clipboard: %w", err)
	}
	writer := clipboard.ClassifyWriter{
		DB:  db,
		Cfg: cfg,
		OnStored: func() {
			lastWriteAt.Store(time.Now().UnixNano())
		},
	}
	return clipboard.TrackClipboard(ctx, writer, gclip.Watch(ctx, gclip.FmtText))
}

// shouldSkipSensitiveSweep is true when a watch write landed within idleWindow.
func shouldSkipSensitiveSweep(now, lastWrite time.Time, idleWindow time.Duration) bool {
	if lastWrite.IsZero() {
		return false
	}
	return now.Sub(lastWrite) < idleWindow
}

// sweepExpiredSensitive deletes expired sensitive rows on a ticker until ctx cancel.
// Skips a tick when a daemon watch write succeeded within the idle window.
func sweepExpiredSensitive(ctx context.Context, db *storage.Repository, ttlSeconds int, lastWriteAt *atomic.Int64) {
	ticker := time.NewTicker(sensitiveSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var lastWrite time.Time
			if ns := lastWriteAt.Load(); ns != 0 {
				lastWrite = time.Unix(0, ns)
			}
			if shouldSkipSensitiveSweep(time.Now(), lastWrite, sensitiveSweepIdleWindow) {
				continue
			}
			if err := db.DeleteExpiredSensitive(ttlSeconds); err != nil && log.Verbose() {
				log.Println(err)
			}
		}
	}
}

func init() {
	startDaemonCmd.SetHelpTemplate(ascii.Run + "\n" + startDaemonCmd.HelpTemplate())
	restartDaemonCmd.SetHelpTemplate(ascii.Run + "\n" + restartDaemonCmd.HelpTemplate())
	stopCmd.SetHelpTemplate(ascii.Axe + "\n" + stopCmd.HelpTemplate())
	statusCmd.SetHelpTemplate(ascii.Wonder + "\n" + statusCmd.HelpTemplate())

	rootCmd.AddCommand(startDaemonCmd)
	rootCmd.AddCommand(restartDaemonCmd)
	rootCmd.AddCommand(runCmd)
	rootCmd.AddCommand(stopCmd)
	rootCmd.AddCommand(statusCmd)
}
