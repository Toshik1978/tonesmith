package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"uuid"

	"github.com/spf13/cobra"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/settings"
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

	admin.AddCommand(newSetupLinkCommand(cfg), newResetLinkCommand(cfg), newRemoveAuthenticatorCommand(cfg),
		newEnablePasswordSignInCommand(cfg))

	return admin
}

// newSetupLinkCommand returns the setup-link operation, which issues a setup link for the configured administrator
// named by --email. Exit codes: 0 when the link was printed, 2 for a usage or configuration error or an email that is
// not a configured administrator, 1 for any other failure, including an email that already has an account.
func newSetupLinkCommand(cfg *config.Config) *cobra.Command {
	return newLinkCommand(cfg, linkOperation{
		use:       "setup-link",
		short:     "Print a one-time setup link for a configured administrator",
		emailHelp: "email address of the configured administrator (required)",
		issued:    "setup link issued",
		issue: func(
			ctx context.Context,
			_ *store.DB,
			links *accounts.Links,
			email string,
		) (accounts.Link, string, error) {
			return links.IssueSetupLink(ctx, email)
		},
	})
}

// newResetLinkCommand returns the reset-link operation, which issues a link that sets a new password for the account
// named by --email, whoever it is of: the way back in when no administrator can sign in to issue one. The link revokes
// the earlier open one, and its security event names no actor. A disabled account gets a link too, which works once
// the account is enabled. Exit codes: 0 when the link was printed, 2 for a usage or configuration error, 1 for any
// other failure, including an email without an account.
func newResetLinkCommand(cfg *config.Config) *cobra.Command {
	return newLinkCommand(cfg, linkOperation{
		use:       "reset-link",
		short:     "Print a one-time link that sets a new password for an account",
		emailHelp: "email address of the account (required)",
		issued:    "reset link issued",
		issue: func(
			ctx context.Context,
			db *store.DB,
			links *accounts.Links,
			email string,
		) (accounts.Link, string, error) {
			user, err := accounts.NewUsers(db, clock.RealClock{}).ByEmail(ctx, email)
			if err != nil {
				return accounts.Link{}, "", fmt.Errorf("finding the account: %w", err)
			}

			// The operator is no user: no actor, and no client that the command acts from.
			return links.IssueResetLink(ctx, accounts.Issuer{}, user.ID, auth.ClientInfo{})
		},
	})
}

// linkOperation is what one operation that prints a link has of its own.
type linkOperation struct {
	// use is the name of the operation, short its line in the help and emailHelp that of --email.
	use, short, emailHelp string
	// issued is the message of the log record of a new link.
	issued string
	// issue makes the link for email and returns it with its URL.
	issue func(ctx context.Context, db *store.DB, links *accounts.Links, email string) (accounts.Link, string, error)
}

// newLinkCommand returns the operation that issues a link for the address named by --email and prints its URL, and
// nothing else, to stdout. The URL carries the one-time token, so it is never logged: the logger writes to stderr and
// no log record mentions the URL.
func newLinkCommand(cfg *config.Config, operation linkOperation) *cobra.Command {
	return newEmailCommand(operation.use, operation.short, operation.emailHelp,
		func(cmd *cobra.Command, email string) error {
			return printNewLink(cmd, cfg, operation, email)
		})
}

// newEmailCommand returns the operation name, which acts on the address named by the required flag --email.
//
// The database schema must already be current (the service applies migrations on start, or `tonesmith migrate`
// does); no operation migrates implicitly.
func newEmailCommand(name, short, emailHelp string, run func(cmd *cobra.Command, email string) error) *cobra.Command {
	var email string

	cmd := &cobra.Command{
		Use:   name + " --email <email>",
		Short: short,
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
			return run(cmd, email)
		},
	}

	cmd.Flags().StringVar(&email, "email", "", emailHelp)

	return cmd
}

// printNewLink connects to the database, issues the link of operation for email and prints it.
func printNewLink(cmd *cobra.Command, cfg *config.Config, operation linkOperation, email string) error {
	ctx := cmd.Context()

	pool, err := store.Open(ctx, cfg.DatabaseURL.Reveal(), cfg.DBMaxConns)
	if err != nil {
		return runtimeFailure(err)
	}
	defer pool.Close()

	db := store.NewDB(pool)
	links := accounts.NewLinks(accounts.LinksConfig{
		DB:        db,
		Admins:    accounts.NewAdmins(cfg.AdminEmails),
		PublicURL: cfg.PublicURL,
		ResetTTL:  cfg.ResetLinkTTL,
		Clock:     clock.RealClock{},
		Random:    clock.RealRandom{},
	})

	link, url, err := operation.issue(ctx, db, links, email)
	if err != nil {
		return accountFailure(err)
	}

	// The record names the link by its ID and expiry, never by its URL or token.
	logger := observability.NewLogger(cmd.ErrOrStderr(), cfg.LogLevel, observability.WithCorrelation)
	logger.InfoContext(ctx, operation.issued, "link_id", link.ID.String(), "expires_at", link.ExpiresAt)
	fmt.Fprintln(cmd.OutOrStdout(), url)

	return nil
}

// accountFailure turns the error of an operation on an account into the failure that the command exits with.
func accountFailure(err error) error {
	switch {
	case errors.Is(err, accounts.ErrNotAdministrator):
		return usageFailure(errors.New("email is not a configured administrator"))
	case errors.Is(err, accounts.ErrAccountExists):
		return runtimeFailure(errors.New("an account with this email already exists"))
	case errors.Is(err, accounts.ErrUserNotFound):
		return runtimeFailure(errors.New("there is no account with this email"))
	case errors.Is(err, auth.ErrPasswordSignInOff):
		return runtimeFailure(errors.New(
			"password sign-in is off; turn it on first with `tonesmith admin enable-password-sign-in`",
		))
	case store.IsSchemaMissing(err):
		return runtimeFailure(errSchemaNotCurrent)
	default:
		return runtimeFailure(err)
	}
}

// newRemoveAuthenticatorCommand returns the remove-authenticator operation, the way back in for a user who lost their
// authenticator app and recovery codes when no administrator can remove it for them. It removes the app of the account
// named by --email, ends its sessions and records authenticator_removed with no actor, and prints one line that says
// what it did. Exit codes: 0 when the account has no app afterwards, whether or not it had one, 2 for a usage or
// configuration error, 1 for any other failure, including an email without an account.
func newRemoveAuthenticatorCommand(cfg *config.Config) *cobra.Command {
	return newEmailCommand("remove-authenticator", "Remove the authenticator app of an account",
		"email address of the account (required)",
		func(cmd *cobra.Command, email string) error { return removeAuthenticator(cmd, cfg, email) })
}

// removeAuthenticator connects to the database, removes the authenticator app and says what it did.
func removeAuthenticator(cmd *cobra.Command, cfg *config.Config, email string) error {
	ctx := cmd.Context()

	pool, err := store.Open(ctx, cfg.DatabaseURL.Reveal(), cfg.DBMaxConns)
	if err != nil {
		return runtimeFailure(err)
	}
	defer pool.Close()

	db := store.NewDB(pool)

	user, err := accounts.NewUsers(db, clock.RealClock{}).ByEmail(ctx, email)
	if err != nil {
		return accountFailure(err)
	}

	// A removal reads no key, so the settings get none to decrypt with.
	authenticators := auth.NewAuthenticators(auth.AuthenticatorsConfig{
		DB: db,
		Settings: settings.NewService(settings.Config{
			DB: db, Registry: settings.Default(), Clock: clock.RealClock{},
		}),
		Clock: clock.RealClock{},
	})
	admin := accounts.NewUserAdmin(accounts.UserAdminConfig{
		DB: db, Authenticators: authenticators, Clock: clock.RealClock{},
	})

	// The operator is no user: no actor, and no client that the command acts from.
	removed, err := admin.RemoveAuthenticator(ctx, uuid.Nil(), user.ID, auth.ClientInfo{})
	if err != nil {
		return accountFailure(err)
	}

	if !removed {
		fmt.Fprintln(cmd.OutOrStdout(), "the account has no authenticator app")

		return nil
	}

	logger := observability.NewLogger(cmd.ErrOrStderr(), cfg.LogLevel, observability.WithCorrelation)
	logger.InfoContext(ctx, "authenticator app removed", "user_id", user.ID.String())
	fmt.Fprintln(cmd.OutOrStdout(), "authenticator app removed")

	return nil
}

// newEnablePasswordSignInCommand returns the enable-password-sign-in operation, the way back in when nobody can sign in
// without a password, for example because the identity provider is down. It turns password sign-in on, records the
// change with no actor, and prints one line that says what it did. Stored passwords work again. Exit codes: 0 when
// password sign-in is on afterwards, whether or not it already was, 2 for a usage or configuration error, 1 for any
// other failure.
func newEnablePasswordSignInCommand(cfg *config.Config) *cobra.Command {
	return &cobra.Command{
		Use:         "enable-password-sign-in",
		Short:       "Turn password sign-in back on",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{needsSettings: ""},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return enablePasswordSignIn(cmd, cfg)
		},
	}
}

// enablePasswordSignIn connects to the database, turns password sign-in on unless it is, and says what it did.
func enablePasswordSignIn(cmd *cobra.Command, cfg *config.Config) error {
	ctx := cmd.Context()

	pool, err := store.Open(ctx, cfg.DatabaseURL.Reveal(), cfg.DBMaxConns)
	if err != nil {
		return runtimeFailure(err)
	}
	defer pool.Close()

	on, err := settings.PasswordSignIn(ctx, pool)
	if err != nil {
		return accountFailure(err)
	}

	if on {
		fmt.Fprintln(cmd.OutOrStdout(), "password sign-in is already on")

		return nil
	}

	// Turning it on writes no secret, so the settings get no key: the command works whatever the keys are.
	service := settings.NewService(settings.Config{
		DB: store.NewDB(pool), Registry: settings.Default(), Clock: clock.RealClock{},
	})

	_, err = service.Put(ctx, settings.OperatorActor(), settings.ScopeInstance, settings.PasswordSignInKey,
		json.RawMessage("true"))
	if err != nil {
		return accountFailure(err)
	}

	logger := observability.NewLogger(cmd.ErrOrStderr(), cfg.LogLevel, observability.WithCorrelation)
	logger.InfoContext(ctx, "password sign-in turned on")
	fmt.Fprintln(cmd.OutOrStdout(), "password sign-in is now on")

	return nil
}
