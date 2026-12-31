package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/kaliv0/go-clipx"
	"github.com/spf13/cobra"

	"github.com/kaliv0/homie/assets/ascii"
	"github.com/kaliv0/homie/internal/clipboard"
	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/daemon"
	"github.com/kaliv0/homie/internal/ipc"
	"github.com/kaliv0/homie/internal/log"
	"github.com/kaliv0/homie/internal/storage"
)

var (
	startDaemonCmd = &cobra.Command{
		Use:                   "start",
		Short:                 "Start clipboard manager",
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			running, _, err := daemon.Status()
			if err != nil {
				return err
			}
			if running {
				return nil
			}
			return spawnDaemon(cmd)
		},
	}

	restartDaemonCmd = &cobra.Command{
		Use:                   "restart",
		Short:                 "Restart clipboard manager",
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := daemon.Stop(); err != nil {
				return err
			}
			return spawnDaemon(cmd)
		},
	}

	runCmd = &cobra.Command{
		Use:    "run",
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			err := runProcess(cfg)
			if err != nil {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), err) // daemon.Start reads it
			}
			return err
		},
	}

	stopCmd = &cobra.Command{
		Use:                   "stop",
		Short:                 "Stop clipboard manager",
		DisableFlagsInUseLine: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			return daemon.Stop()
		},
	}

	statusCmd = &cobra.Command{
		Use:                   "status",
		Short:                 "Show clipboard manager daemon status",
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			running, pid, err := daemon.Status()
			if err != nil {
				return err
			}
			if running && daemon.SocketReady() {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "running (pid %d)\n", pid)
				return nil
			}
			if running {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "running (pid %d) but socket missing. Run: 'homie restart'\n", pid)
				return nil
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "not running")
			return nil
		},
	}
)

// maxLogBytes caps log file -> daemon empties it at startup when larger.
const maxLogBytes = 1 << 20

func spawnDaemon(cmd *cobra.Command) error {
	return daemon.Start(log.Path(), cmd.Root().Name(), "run")
}

func runProcess(cfg *config.Config) error {
	lock, err := daemon.Acquire()
	if err != nil {
		return err
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil {
			log.Println(releaseErr)
		}
	}()
	if err := log.Trim(maxLogBytes); err != nil {
		log.Println(err)
	}
	log.Printf("daemon started (pid %d)\n", os.Getpid())
	defer log.Println("daemon stopped")

	db, err := openDB(true)
	if err != nil {
		return err
	}
	defer closeDB(db)

	// Ignore SIGHUP so the daemon survives terminal/session closure (e.g. tmux exit)
	signal.Ignore(syscall.SIGHUP)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := clipx.Init(); err != nil {
		return fmt.Errorf("failed to initialize clipboard: %w", err)
	}

	// bind before housekeeping, so a failed bind exits before any cleanup
	sockPath, err := config.SocketPath()
	if err != nil {
		return err
	}
	ln, err := ipc.Listen(sockPath)
	if err != nil {
		return err
	}

	var wg sync.WaitGroup
	wg.Go(func() { housekeep(ctx, db, cfg, time.Duration(cfg.CleanupInterval)*time.Hour) })
	err = clipboard.RunDaemon(ctx, clipboard.OsClipboard{}, db, ln, sockPath)
	// cancel ctx so housekeeping exits even when RunDaemon returned on its own
	stop()
	wg.Wait()
	return err
}

// housekeep cleans history at start, then trims the log and history every interval until ctx is done.
func housekeep(ctx context.Context, db *storage.Repository, cfg *config.Config, interval time.Duration) {
	cleanHistory(db, cfg)
	daemon.RunEvery(ctx, interval, func() {
		if err := log.Trim(maxLogBytes); err != nil {
			log.Println(err)
		}
		cleanHistory(db, cfg)
	})
}

// cleanHistory trims history per the ttl or size settings and logs failures.
func cleanHistory(db *storage.Repository, cfg *config.Config) {
	if err := storage.CleanOldHistory(db, storage.CleanupConfig{
		TTL: cfg.TTL, Keep: cfg.Keep, Threshold: cfg.Threshold,
	}); err != nil {
		log.Println(err)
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
