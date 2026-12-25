package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/kaliv0/homie/internal/clipboard"
	"github.com/kaliv0/homie/internal/config"
)

// used as a workaround to enable copying inside tmux session
var writeCmd = &cobra.Command{
	Use:    "write",
	Hidden: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		data, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return fmt.Errorf("failed to read stdin: %w", err)
		}
		// tmux copy-pipe appends a trailing newline -> strip it
		text := strings.TrimRight(string(data), "\n")
		if strings.TrimSpace(text) == "" {
			return nil
		}
		// daemon owns the selection and persists to the DB
		sockPath, err := config.SocketPath()
		if err != nil {
			return err
		}
		return clipboard.WriteSelection(sockPath, text)
	},
}

func init() {
	rootCmd.AddCommand(writeCmd)
}
