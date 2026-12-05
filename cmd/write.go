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
		// tmux copy-pipe appends a trailing newline -> strip it
		text := strings.TrimRight(string(data), "\n")
		if strings.TrimSpace(text) == "" {
			return nil
		}
		// pushe selection to the system clipboard -> daemon watch path persists
		return clipboard.WriteSelection(text)
	},
}

func init() {
	rootCmd.AddCommand(writeCmd)
}
