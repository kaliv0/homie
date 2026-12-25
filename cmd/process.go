package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	gclip "golang.design/x/clipboard"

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
		RunE: func(_ *cobra.Command, _ []string) error {
			return runProcess(cfg)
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
		RunE: func(_ *cobra.Command, _ []string) error {
			running, pid, err := daemon.Status()
			if err != nil {
				return err
			}
			if running && daemon.SocketReady() {
				fmt.Printf("running (pid %d)\n", pid)
				return nil
			}
			if running {
				fmt.Printf("running (pid %d) but socket missing. Run: 'homie restart'\n", pid)
				return nil
			}
			fmt.Println("not running")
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

	db, err := openDaemonDB()
	if err != nil {
		return err
	}
	defer closeDB(db)

	// Ignore SIGHUP so the daemon survives terminal/session closure (e.g. tmux exit)
	signal.Ignore(syscall.SIGHUP)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := gclip.Init(); err != nil {
		return fmt.Errorf("failed to initialize clipboard: %w", err)
	}

	// Bind before cleanup -> homie start sees the socket in time.
	sockPath, err := config.SocketPath()
	if err != nil {
		return err
	}
	ln, err := ipc.Listen(sockPath)
	if err != nil {
		return err
	}

	watcher := &clipboard.Watcher{}
	writer := clipboard.NewHistoryWriter(db, stop)
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := ipc.Serve(ctx, ln, sockPath, clipboard.HandleSelection(watcher, writer)); err != nil {
			log.Println(err)
		}
	})

	cleanHistory(db, cfg)
	wg.Go(func() {
		daemon.RunEvery(ctx, time.Duration(cfg.CleanupInterval)*time.Hour, func() {
			if err := log.Trim(maxLogBytes); err != nil {
				log.Println(err)
			}
			cleanHistory(db, cfg)
		})
	})

	err = clipboard.TrackClipboard(ctx, writer, watcher.Watch(ctx))
	// cancel ctx so ipc.Serve and housekeeping exit even when TrackClipboard returned on its own
	stop()
	wg.Wait()
	if err == nil {
		err = writer.Err() // non-zero exit when saves kept failing
	}
	return err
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
