package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/kaliv0/homie/internal/clipboard"
)

// used as a workaround to enable copying inside tmux session
var writeCmd = &cobra.Command{
	Use:    "write",
	Hidden: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("failed to read stdin: %w", err)
		}
		// tmux copy-pipe appends a trailing newline -> strip it before persist
		text := strings.TrimRight(string(data), "\n")
		// check if we need to persist at all
		if strings.TrimSpace(text) == "" {
			return nil
		}

		if err := clipboard.WriteSelection(text); err != nil {
			return err
		}

		db, err := openDB()
		if err != nil {
			return err
		}
		defer closeDB(db)

		return clipboard.Persist(db, cfg, []byte(text))
	},
}

func init() {
	rootCmd.AddCommand(writeCmd)
}
