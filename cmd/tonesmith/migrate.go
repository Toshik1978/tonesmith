package main

import (
	"github.com/spf13/cobra"

	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// newMigrateCommand returns the migrate subcommand, which applies pending database migrations and exits. cfg is the
// configuration that the root loads before the command runs.
//
// Exit codes: 0 when the schema is current, 2 for a usage or configuration error, 1 when the database cannot be
// reached or a migration fails. Progress is logged as JSON on stdout; errors go to stderr and never contain
// configuration values.
func newMigrateCommand(cfg *config.Config) *cobra.Command {
	return &cobra.Command{
		Use:         "migrate",
		Short:       "Apply pending database migrations and exit",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{needsSettings: ""},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return migrate(cmd, cfg)
		},
	}
}

// migrate connects to the configured database and brings its schema up to date. It logs to stdout.
func migrate(cmd *cobra.Command, cfg *config.Config) error {
	ctx := cmd.Context()

	pool, err := store.Open(ctx, cfg.DatabaseURL.Reveal(), cfg.DBMaxConns)
	if err != nil {
		return runtimeFailure(err)
	}
	defer pool.Close()

	logger := observability.NewLogger(cmd.OutOrStdout(), cfg.LogLevel, observability.WithCorrelation)

	if err = store.Migrate(ctx, pool, logger); err != nil {
		return runtimeFailure(err)
	}

	return nil
}
