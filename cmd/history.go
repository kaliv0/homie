package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/kaliv0/homie/assets/ascii"
	"github.com/kaliv0/homie/internal/clipboard"
	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/daemon"
	"github.com/kaliv0/homie/internal/finder"
	"github.com/kaliv0/homie/internal/ipc"
	"github.com/kaliv0/homie/internal/log"
)

var (
	listHistoryCmd = &cobra.Command{
		Use:   "history",
		Short: "List clipboard history",
		Long: `List clipboard history
  Use <tab> to pin and select multiple entries`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// the daemon writes the selection -> fail before the finder opens
			if !daemon.SocketReady() {
				return ipc.ErrDaemonUnavailable
			}

			output, err := fetchDisplayHistory(cfg)
			if err != nil {
				return err
			}
			if len(output) == 0 {
				return nil
			}

			sockPath, err := config.SocketPath()
			if err != nil {
				return err
			}
			if err = clipboard.WriteSelection(sockPath, output); err != nil {
				return err
			}

			shouldPaste, err := cmd.Flags().GetBool("paste")
			if err != nil {
				return fmt.Errorf("failed to get 'paste' flag: %w", err)
			}
			if !shouldPaste {
				return nil
			}
			return pasteText(output)
		},
	}

	clearHistoryCmd = &cobra.Command{
		Use:                   "clear",
		Short:                 "Clear clipboard history",
		DisableFlagsInUseLine: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			db, err := openDB()
			if err != nil {
				return err
			}
			defer closeDB(db)

			return db.Reset()
		},
	}
)

func fetchDisplayHistory(cfg *config.Config) (string, error) {
	db, err := openDB()
	if err != nil {
		return "", err
	}
	defer closeDB(db)
	return finder.ListHistory(db, finder.ListOptions{
		PromptPosition:      cfg.PromptPosition,
		Limit:               cfg.Limit,
		MinSearchMatches:    cfg.MinSearchMatches,
		PreviewWidthPercent: cfg.PreviewWidthPercent,
		ExactMatchOnly:      cfg.ExactMatchOnly,
		PreviewLineWrap:     cfg.PreviewLineWrap,
	})
}

func pasteText(text string) error {
	targetPane := os.Getenv("HOMIE_TARGET_PANE")
	if targetPane == "" {
		fmt.Print(text)
		return nil
	}

	// paste inside tmux
	loadBuf := exec.Command("tmux", "load-buffer", "-")
	loadBuf.Stdin = strings.NewReader(text)
	if err := loadBuf.Run(); err != nil {
		return fmt.Errorf("failed to load tmux buffer: %w", err)
	}

	pasteBuf := exec.Command("tmux", "paste-buffer", "-t", targetPane, "-dp")
	if err := pasteBuf.Run(); err != nil {
		_ = exec.Command("tmux", "delete-buffer").Run()
		return fmt.Errorf("failed to paste to tmux pane %q: %w", targetPane, err)
	}
	return nil
}

func init() {
	listHistoryCmd.Flags().IntP(
		"limit",
		"l",
		config.DefaultLimit,
		"Limit the number of clipboard history items displayed",
	)
	listHistoryCmd.Flags().BoolP(
		"paste",
		"p",
		false,
		"Paste selected history item",
	)
	listHistoryCmd.Flags().IntP(
		"matches",
		"m",
		config.DefaultMinSearchMatches,
		"Minimum number of matches when doing fuzzy search",
	)
	listHistoryCmd.Flags().BoolP(
		"wrap",
		"w",
		config.DefaultPreviewLineWrap,
		"Soft-wrap long preview lines",
	)

	listHistoryCmd.SetHelpTemplate(ascii.Donut + "\n" + listHistoryCmd.HelpTemplate())
	clearHistoryCmd.SetHelpTemplate(ascii.Thumbsup + "\n" + clearHistoryCmd.HelpTemplate())

	rootCmd.AddCommand(listHistoryCmd)
	rootCmd.AddCommand(clearHistoryCmd)

	if err := viper.BindPFlag(config.Limit, listHistoryCmd.Flags().Lookup("limit")); err != nil {
		log.Fatal(err)
	}
	if err := viper.BindPFlag(config.MinSearchMatches, listHistoryCmd.Flags().Lookup("matches")); err != nil {
		log.Fatal(err)
	}
	if err := viper.BindPFlag(config.PreviewLineWrap, listHistoryCmd.Flags().Lookup("wrap")); err != nil {
		log.Fatal(err)
	}
}
