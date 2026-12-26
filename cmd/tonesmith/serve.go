package main

import (
	"io/fs"

	"github.com/spf13/cobra"

	"github.com/Toshik1978/tonesmith/internal/app"
	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/observability"
)

// newServeCommand returns the serve subcommand, which runs the service until the context is cancelled (main cancels
// it on SIGINT and SIGTERM) and then stops it within SHUTDOWN_TIMEOUT. cfg is the configuration that the root loads
// before the command runs; info is the build reported by the version endpoint; assets is the built web app (web.Dist
// in production).
//
// Exit codes: 0 after a clean stop, 2 for a usage or configuration error, 1 when the service cannot start (for
// example an unreachable database), fails while running or has to force its stop. The
// service logs JSON to stdout; errors go to stderr and never contain configuration values.
func newServeCommand(cfg *config.Config, info buildinfo.Info, assets fs.FS) *cobra.Command {
	return &cobra.Command{
		Use:         "serve",
		Short:       "Run the service (the default command)",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{needsSettings: ""},
		RunE: func(cmd *cobra.Command, _ []string) error {
			service, err := app.New(*cfg, app.Deps{
				Logger: observability.NewLogger(cmd.OutOrStdout(), cfg.LogLevel, observability.WithCorrelation),
				Clock:  clock.RealClock{},
				Random: clock.RealRandom{},
				Build:  info,
				Assets: assets,
			})
			if err == nil {
				err = service.Run(cmd.Context())
			}

			if err != nil {
				return runtimeFailure(err)
			}

			return nil
		},
	}
}
