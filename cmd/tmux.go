package cmd

import (
	_ "embed"
	"os"

	"github.com/spf13/cobra"

	"github.com/kaliv0/homie/assets/ascii"
)

//go:embed scripts/tmux_config
var tmuxConfig string

var generateTmuxConfigCmd = &cobra.Command{
	Use:   "tmux",
	Short: "Generate a tmux integration script",
	Long: `To enable tmux integration append to your .tmux.conf:
$ homie tmux >> "$HOME/.tmux.conf"

Then reload from inside a running tmux session:
$ tmux source-file "$HOME/.tmux.conf"

Requires tmux 3.2+ (for display-popup)`,
	DisableFlagsInUseLine: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cmd.SetOut(os.Stdout)
		cmd.Println(tmuxConfig)
		return nil
	},
}

func init() {
	generateTmuxConfigCmd.SetHelpTemplate(ascii.Icecream + "\n" + generateTmuxConfigCmd.HelpTemplate())
	rootCmd.AddCommand(generateTmuxConfigCmd)
}
