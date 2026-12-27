package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// errSchemaNotCurrent is what an operation answers when the migrations have not been applied.
var errSchemaNotCurrent = errors.New("the database schema is not current; run `tonesmith migrate` first")

// newAdminCommand returns the admin subcommand, the operator's way to act on the service from outside it. cfg is the
// configuration that the root loads before an operation runs.
//
// It is a plain subcommand of the binary, so it runs with no shell, for example
// `docker exec <container> /tonesmith admin setup-link --email admin@example.com`.
func newAdminCommand(cfg *config.Config) *cobra.Command {
	admin := &cobra.Command{
		Use:   "admin",
		Short: "Operator commands",
		// Without a RunE the library answers `admin` and `admin frobnicate` with its help and exit code 0, but
		// neither names an operation.
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unknown operation %q", args[0])
			}

			return errors.New("an operation is required")
		},
	}

	admin.AddCommand(newSetupLinkCommand(cfg))

	return admin
}

// newSetupLinkCommand returns the setup-link operation, which issues a setup link for the configured administrator
// named by --email and prints its URL, and nothing else, to stdout. The URL carries the one-time token, so it is
// never logged: the logger writes to stderr and no log record mentions the link.
//
// The database schema must already be current (the service applies migrations on start, or `tonesmith migrate`
// does); the command does not migrate implicitly. Exit codes: 0 when the link was printed, 2 for a usage or
// configuration error or an email that is not a configured administrator, 1 for any other failure, including an
// email that already has an account.
func newSetupLinkCommand(cfg *config.Config) *cobra.Command {
	var email string

	cmd := &cobra.Command{
		Use:   "setup-link --email <email>",
		Short: "Print a one-time setup link for a configured administrator",
		// The email is checked with the arguments, before the root loads the settings, so that a command line
		// without it is a usage error whatever the settings are.
		Args: cobra.MatchAll(cobra.NoArgs, func(*cobra.Command, []string) error {
			if email == "" {
				return errors.New("--email is required")
			}

			return nil
		}),
		Annotations: map[string]string{needsSettings: ""},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return issueSetupLink(cmd, cfg, email)
		},
	}

	cmd.Flags().StringVar(&email, "email", "", "email address of the configured administrator (required)")

	return cmd
}

// issueSetupLink connects to the database, issues the link and prints it.
func issueSetupLink(cmd *cobra.Command, cfg *config.Config, email string) error {
	ctx := cmd.Context()

	pool, err := store.Open(ctx, cfg.DatabaseURL.Reveal(), cfg.DBMaxConns)
	if err != nil {
		return runtimeFailure(err)
	}
	defer pool.Close()

	links := accounts.NewLinks(accounts.LinksConfig{
		DB:        store.NewDB(pool),
		Admins:    accounts.NewAdmins(cfg.AdminEmails),
		PublicURL: cfg.PublicURL,
		Clock:     clock.RealClock{},
		Random:    clock.RealRandom{},
	})

	link, url, err := links.IssueSetupLink(ctx, email)

	switch {
	case errors.Is(err, accounts.ErrNotAdministrator):
		return usageFailure(errors.New("email is not a configured administrator"))
	case errors.Is(err, accounts.ErrAccountExists):
		return runtimeFailure(errors.New("an account with this email already exists"))
	case store.IsSchemaMissing(err):
		return runtimeFailure(errSchemaNotCurrent)
	case err != nil:
		return runtimeFailure(err)
	}

	// The record names the link by its ID and expiry, never by its URL or token.
	logger := observability.NewLogger(cmd.ErrOrStderr(), cfg.LogLevel, observability.WithCorrelation)
	logger.InfoContext(ctx, "setup link issued", "link_id", link.ID.String(), "expires_at", link.ExpiresAt)
	fmt.Fprintln(cmd.OutOrStdout(), url)

	return nil
}
