package cmd

import (
	"cmp"
	"fmt"
	"runtime"
	"runtime/debug"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/kaliv0/homie/assets/ascii"
	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/daemon"
	"github.com/kaliv0/homie/internal/log"
)

var cfg *config.Config

// populated by CI
var version = ""

// Version returns the app version from ldflags, module build info, or "dev".
func Version() string {
	var biVersion string
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "(devel)" {
		biVersion = bi.Main.Version
	}
	return cmp.Or(version, biVersion, "dev")
}

var rootCmd = &cobra.Command{
	Use:           "homie",
	Short:         "Terminal-based clipboard manager",
	SilenceErrors: true,
	SilenceUsage:  true,
	PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
		switch runtime.GOOS {
		case "linux", "darwin":
		default:
			return daemon.ErrUnsupportedPlatform
		}

		if err := config.ReadConfig(); err != nil {
			return err
		}

		var warnings []config.Warning
		cfg, warnings = config.Parse(viper.GetViper())
		log.Configure(cfg.LogFile)
		terminal, logged := config.Route(warnings, cmd == runCmd)
		for _, w := range terminal {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), log.ErrPrefix+w.Msg)
		}
		for _, w := range logged {
			log.Println(w.Msg)
		}
		return nil
	},
}

// Execute runs the root cobra command. Fatal stays here so RunE handlers can return errors.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		log.Fatal(err)
	}
}

func init() {
	rootCmd.Version = Version()

	help := rootCmd.HelpFunc()
	rootCmd.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd == rootCmd {
			// print Banner only for 'homie -h'
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), ascii.Banner)
		}
		help(cmd, args)
	})
}
