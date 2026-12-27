package oidc

// This file holds the switch that turns password sign-in off and on: the rule on turning it off, and what an
// administrator is told before they do.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

var (
	// ErrNoEnabledProvider refuses turning password sign-in off while no identity provider is enabled.
	ErrNoEnabledProvider = errors.New("oidc: password sign-in needs an enabled identity provider to be turned off")
	// ErrAdminIdentityRequired refuses turning password sign-in off unless the acting administrator can sign in
	// without a password, by a passkey or an identity at an enabled provider. The operator at the command line is no
	// such administrator.
	ErrAdminIdentityRequired = errors.New("oidc: password sign-in can be turned off only by an administrator who " +
		"can sign in without a password")
)

// PasswordSignInGuard returns the guard of the instance setting [settings.PasswordSignInKey], which every settings
// service that may turn it off needs. Turning password sign-in on, or removing the stored value so that the default,
// on, applies, is never refused. Turning it off is refused with [ErrNoEnabledProvider] while no provider is enabled,
// and then with [ErrAdminIdentityRequired] unless the acting administrator has an active account with a way to sign in
// without a password. Users who have none are no reason to refuse; [Providers.PasswordSignInStatus] counts them.
//
// The guard locks what it judges, in this order, until the change commits: the switch itself, against accounts that
// are being created with a password; the rows of all users, in ID order; the enabled providers. So a change that uses
// a password or takes a way to sign in away, which locks its user first and a provider after that, either commits
// before the guard reads, or reads password sign-in as off.
func PasswordSignInGuard() settings.Guard {
	return settings.Guard{Scope: settings.ScopeInstance, Key: settings.PasswordSignInKey, Check: checkPasswordSignInOff}
}

// PasswordSignInStatus is password sign-in as an administrator sees it.
type PasswordSignInStatus struct {
	// On is whether password sign-in is on.
	On bool
	// Refusal is why turning it off would be refused for the administrator now, [ErrNoEnabledProvider] or
	// [ErrAdminIdentityRequired], or nil when it would not be.
	Refusal error
	// UsersWithoutIdentity counts the active users who cannot sign in while it is off: those without a passkey and
	// without an identity at an enabled provider.
	UsersWithoutIdentity int64
}

// PasswordSignInStatus returns password sign-in as the administrator admin sees it, all of it read at one moment. It
// locks nothing and promises nothing: the change itself is judged again when it is made.
func (p *Providers) PasswordSignInStatus(ctx context.Context, admin uuid.UUID) (PasswordSignInStatus, error) {
	var status PasswordSignInStatus

	err := p.db.InSnapshot(ctx, func(tx store.Tx) error {
		var err error

		status = PasswordSignInStatus{}
		queries := dbq.New(tx)

		status.On, err = p.settings.BooleanIn(
			ctx, tx, settings.ScopeInstance, uuid.Nil(), settings.PasswordSignInKey,
		)
		if err != nil {
			return fmt.Errorf("reading whether password sign-in is on: %w", err)
		}

		users, err := queries.ListActiveUserIDs(ctx)
		if err != nil {
			return fmt.Errorf("listing the users: %w", err)
		}

		for _, user := range users {
			can, canErr := auth.CanSignIn(ctx, queries, user, false)
			if canErr != nil {
				return canErr //nolint:wrapcheck // wrapped below
			}

			if !can {
				status.UsersWithoutIdentity++
			}
		}

		enabled, err := queries.ListEnabledIdentityProviders(ctx)
		if err != nil {
			return fmt.Errorf("listing the enabled providers: %w", err)
		}

		status.Refusal, err = refusalToTurnOff(ctx, queries, len(enabled), admin, slices.Contains(users, admin))

		return err
	})
	if err != nil {
		return PasswordSignInStatus{}, fmt.Errorf("reading the state of password sign-in: %w", err)
	}

	return status, nil
}

// checkPasswordSignInOff is the check of [PasswordSignInGuard].
func checkPasswordSignInOff(ctx context.Context, tx store.Tx, change settings.Change) error {
	if on, isBool := change.Value.(bool); isBool && on {
		return nil
	}

	queries := dbq.New(tx)

	if err := queries.LockPasswordSignInSwitch(ctx); err != nil {
		return fmt.Errorf("locking the switch: %w", err)
	}

	users, err := queries.LockAllUsers(ctx)
	if err != nil {
		return fmt.Errorf("locking the users: %w", err)
	}

	enabled, err := queries.LockEnabledIdentityProviders(ctx)
	if err != nil {
		return fmt.Errorf("locking the providers: %w", err)
	}

	// The operator has no account, so no ID of theirs is found.
	admin := change.Actor.UserID
	active := slices.ContainsFunc(users, func(user dbq.LockAllUsersRow) bool {
		return user.ID == admin && user.Status == accounts.StatusActive
	})

	refusal, err := refusalToTurnOff(ctx, queries, len(enabled), admin, active)
	if err != nil {
		return err
	}

	return refusal
}

// refusalToTurnOff returns why turning password sign-in off is refused, or nil, with enabled providers in number, for
// the administrator admin, whose account is active or not. The second error says that it could not be judged.
func refusalToTurnOff(
	ctx context.Context,
	queries *dbq.Queries,
	enabled int,
	admin uuid.UUID,
	active bool,
) (refusal, err error) {
	if enabled == 0 {
		return ErrNoEnabledProvider, nil
	}

	if !active {
		return ErrAdminIdentityRequired, nil
	}

	can, err := auth.CanSignIn(ctx, queries, admin, false)
	if err != nil {
		return nil, err //nolint:wrapcheck // wrapped by the callers
	}

	if !can {
		return ErrAdminIdentityRequired, nil
	}

	return nil, nil
}
