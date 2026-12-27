package auth

import (
	"context"
	"fmt"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// RemovePassword removes the password of userID at their request from session sessionID, with what protects it: the
// authenticator, or the setup that waits, its recovery codes and the sign-ins that wait for a code. It ends their other
// sessions, their open reset link and the unused links they issued, and records password_removed, and
// authenticator_removed when one was confirmed, all in one transaction. A
// user without a password is left as they are. It returns [ErrLastSignInMethod] when they have no other way to sign in,
// and [ErrNoSession] or [ErrReconfirmationRequired] without a recent sign-in.
func (a *Authenticators) RemovePassword(ctx context.Context, userID, sessionID uuid.UUID, client ClientInfo) error {
	err := a.db.InTx(ctx, func(tx store.Tx) error {
		// The user's lock is also what orders this against the removal of another way to sign in.
		if err := LockRecentSession(ctx, tx, userID, sessionID, a.clock.Now()); err != nil {
			return err
		}

		// Looked up first, without locking it: the sessions are ended before any credential is touched, and only when
		// there is a password to remove.
		account, err := dbq.New(tx).GetPasswordChangeAccount(ctx, userID)
		if err != nil {
			return fmt.Errorf("looking up the account: %w", err)
		}

		if account.Hash == nil {
			return nil
		}

		return a.dropPassword(ctx, tx, userID, sessionID, client)
	})
	if err != nil {
		return fmt.Errorf("removing the password: %w", err)
	}

	return nil
}

// CanSignInAgain reports whether userID has a way to sign in as things are now, see [CanSignIn].
func (a *Authenticators) CanSignInAgain(ctx context.Context, userID uuid.UUID) (bool, error) {
	passwordsCount, err := a.settings.Boolean(ctx, settings.ScopeInstance, uuid.Nil(), settings.PasswordSignInKey)
	if err != nil {
		return false, fmt.Errorf("reading whether password sign-in is on: %w", err)
	}

	return CanSignIn(ctx, dbq.New(a.db), userID, passwordsCount)
}

// PasswordRemovable reports whether userID has a way to sign in besides their password, so that
// [Authenticators.RemovePassword] would not refuse to remove it.
func (a *Authenticators) PasswordRemovable(ctx context.Context, userID uuid.UUID) (bool, error) {
	return CanSignIn(ctx, dbq.New(a.db), userID, false)
}

// dropPassword removes in tx the password of userID, at their request from session sessionID, with what went with it,
// and records the removal. The caller has locked the user's row and seen that there is a password. It returns
// [ErrLastSignInMethod] when there is no other way to sign in, and the caller then rolls tx back.
func (a *Authenticators) dropPassword(
	ctx context.Context,
	tx store.Tx,
	userID, sessionID uuid.UUID,
	client ClientInfo,
) error {
	queries := dbq.New(tx)

	// The order of locks: the user, their sessions, then their credentials.
	if err := EndOtherSessions(ctx, tx, userID, sessionID); err != nil {
		return err
	}

	if revokeErr := revokeLinks(ctx, queries, userID, a.clock.Now()); revokeErr != nil {
		return revokeErr
	}

	if err := queries.DeletePasswordCredential(ctx, userID); err != nil {
		return fmt.Errorf("deleting the password: %w", err)
	}

	// The password is gone, so it counts as no way in, whether password sign-in is on or off.
	can, err := CanSignIn(ctx, queries, userID, false)
	if err != nil {
		return err
	}

	if !can {
		return ErrLastSignInMethod
	}

	// The setup that waits goes too: its confirmation does not ask for a password again.
	confirmed, err := a.RemoveIn(ctx, tx, userID)
	if err != nil {
		return err
	}

	if err = a.record(ctx, tx, securitylog.PasswordRemoved, userID, client); err != nil || !confirmed {
		return err
	}

	return a.record(ctx, tx, securitylog.AuthenticatorRemoved, userID, client)
}
