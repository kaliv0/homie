package cmd

import (
	"context"
	"fmt"
	"os/signal"
	"sync"
	"syscall"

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
			if err := daemon.Stop(); err != nil {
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
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := daemon.Stop(); err != nil {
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

func spawnDaemon(cmd *cobra.Command) error {
	return daemon.Start(cmd.Root().Name(), "run")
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

	if err := storage.CleanOldHistory(db, storage.CleanupConfig{
		TTL: cfg.TTL, Keep: cfg.Keep, Threshold: cfg.Threshold,
	}); err != nil {
		log.Println(err)
	}

	err = clipboard.TrackClipboard(ctx, writer, watcher.Watch(ctx))
	stop()
	wg.Wait()
	if err == nil {
		err = writer.Err() // non-zero exit when saves kept failing
	}
	return err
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
