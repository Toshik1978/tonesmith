package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// IssueResetLink issues a reset link for the account userID on behalf of actor, who acts from client, and revokes any
// earlier open reset link of the account. The zero actor is the operator: the link and the event then name
// nobody who issued it. The event reset_link_issued is recorded in the same transaction. It returns the link and its
// URL: the public URL, the link page and the token in the fragment. The URL is shown once to whoever asked for it and
// must never be logged or stored. It returns [ErrOwnAccount] when actor is userID, as the link would replace their
// password without asking for it, and [ErrUserNotFound] for an unknown user. A disabled account gets a link
// too, which cannot be used until the account is enabled. While password sign-in is off it returns
// [auth.ErrPasswordSignInOff] and issues nothing, and [auth.ErrNoSession] when the session of actor has ended.
//
// The caller must have established that actor is a signed-in administrator, or is the operator.
func (l *Links) IssueResetLink(
	ctx context.Context,
	actor Issuer,
	userID uuid.UUID,
	client auth.ClientInfo,
) (link Link, url string, err error) {
	if actor.UserID == userID {
		return Link{}, "", ErrOwnAccount
	}

	link, url, err = l.issue(ctx, issueInput{
		purpose: PurposeReset, userID: userID, lifetime: l.resetTTL, issuer: actor, client: client,
		event: securitylog.ResetLinkIssued,
	})
	if err != nil {
		return Link{}, "", fmt.Errorf("issuing a reset link: %w", err)
	}

	return link, url, nil
}

// RevokeResetLink revokes the open reset link of the account userID on behalf of the administrator actor, who acts from
// client, and records reset_link_revoked, in one transaction. With no open link it changes and records nothing. It
// returns [ErrUserNotFound] for an unknown user.
//
// The caller must have established that actor is a signed-in administrator.
func (l *Links) RevokeResetLink(ctx context.Context, actor, userID uuid.UUID, client auth.ClientInfo) error {
	err := l.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		if _, err := lockUser(ctx, queries, userID); err != nil {
			return err
		}

		id, err := queries.RevokeOpenResetLink(ctx, dbq.RevokeOpenResetLinkParams{
			UserID: userID, RevokedAt: l.clock.Now(),
		})
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("revoking the link: %w", err)
		}

		err = securitylog.NewRecorder(tx, l.clock).Record(ctx, securitylog.Event{
			Kind:         securitylog.ResetLinkRevoked,
			ActorUserID:  actor,
			TargetUserID: userID,
			IP:           client.IP,
			Detail:       linkDetail(id),
		})
		if err != nil {
			return fmt.Errorf("recording the revocation: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("revoking a reset link: %w", err)
	}

	return nil
}

// takeUserTarget locks the account that the reset link is for, revokes its unused link, in the transaction of queries,
// and gives link the address of the account. It returns [ErrUserNotFound] when there is no such account.
func takeUserTarget(ctx context.Context, queries *dbq.Queries, link *Link, now time.Time) error {
	user, err := lockUser(ctx, queries, link.userID)
	if err != nil {
		return err
	}

	err = queries.RevokeUnusedResetLink(ctx, dbq.RevokeUnusedResetLinkParams{UserID: user.ID, RevokedAt: now})
	if err != nil {
		return fmt.Errorf("revoking the open link: %w", err)
	}

	link.Email = user.Email

	return nil
}

// resetPassword claims the reset link in tx and stores what completing it stores: the password, the end of every
// session of the account, the events and the new session, or, for an account with an authenticator app, which the reset
// keeps, the step of the code in place of the session. The account is locked first, so a sign-in with the old
// password that is under way either is stored before, and its session ends here, or finds the password changed. It
// returns [ErrLinkGone] when the account is gone or disabled or the link is no longer open.
func (l *Links) resetPassword(
	ctx context.Context,
	tx store.Tx,
	link Link,
	hash string,
	client auth.ClientInfo,
) (Completion, error) {
	queries := dbq.New(tx)
	now := l.clock.Now()

	user, err := activeAccount(queries.LockUser(ctx, link.userID))
	if err != nil {
		return Completion{}, err
	}

	// Read under the lock of the user, which turning password sign-in off takes too.
	if off := auth.RequirePasswordSignIn(ctx, tx); off != nil {
		return Completion{}, off //nolint:wrapcheck // wrapped by the caller
	}

	// The sessions come before the link and the password, the order in which every change of an account takes them.
	if err = queries.DeleteSessionsForUser(ctx, user.ID); err != nil {
		return Completion{}, fmt.Errorf("ending the sessions: %w", err)
	}

	err = claimLink(ctx, queries, link.ID, now)
	if err != nil {
		return Completion{}, err
	}

	// Whoever had the account may have kept links that they issued from it.
	err = queries.RevokeUnusedLinksOf(ctx, dbq.RevokeUnusedLinksOfParams{UserID: user.ID, RevokedAt: now})
	if err != nil {
		return Completion{}, fmt.Errorf("revoking the links they issued: %w", err)
	}

	err = queries.UpsertPasswordCredential(ctx, dbq.UpsertPasswordCredentialParams{
		UserID: user.ID, Hash: hash, UpdatedAt: now,
	})
	if err != nil {
		return Completion{}, fmt.Errorf("storing the password: %w", err)
	}

	err = securitylog.NewRecorder(tx, l.clock).Record(ctx, securitylog.Event{
		Kind:         securitylog.PasswordChanged,
		ActorUserID:  user.ID,
		TargetUserID: user.ID,
		IP:           client.IP,
		Detail:       linkDetail(link.ID),
	})
	if err != nil {
		return Completion{}, fmt.Errorf("recording the password change: %w", err)
	}

	started, needed, err := l.sessions.StartCodeStepIn(ctx, tx, user.ID)
	if err != nil {
		return Completion{}, fmt.Errorf("starting the step of the code: %w", err)
	}

	if needed {
		return Completion{UserID: user.ID, Started: &started}, nil
	}

	return l.signIn(ctx, tx, link, user.ID, client)
}

// activeAccount judges the lookup of the account that a reset link is for: [ErrLinkGone] when there is none or it may
// not sign in.
func activeAccount(user dbq.User, err error) (dbq.User, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return dbq.User{}, ErrLinkGone
	}

	if err != nil {
		return dbq.User{}, fmt.Errorf("looking up the account: %w", err)
	}

	if user.Status != StatusActive {
		return dbq.User{}, ErrLinkGone
	}

	return user, nil
}
