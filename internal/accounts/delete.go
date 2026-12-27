package accounts

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// DeletionConfirmation is the text a user types, exactly, to confirm that they mean to delete their account.
const DeletionConfirmation = "DELETE"

// ErrDeletionNotConfirmed is returned for a deletion of one's own account whose confirmation text is not exactly
// [DeletionConfirmation].
var ErrDeletionNotConfirmed = errors.New("accounts: the deletion is not confirmed")

// AccountDeletionConfig holds what an [AccountDeletion] service needs.
type AccountDeletionConfig struct {
	// DB is the database; each deletion runs in one transaction on it.
	DB *store.DB
	// Admins decides which accounts are administrators, of whom one must stay active.
	Admins Admins
	// Account confirms that it is the user who asks.
	Account *auth.Account
	// Clock times the security events.
	Clock clock.Clock
	// WithoutReconfirmation leaves the re-confirmation out, so that the typed confirmation is all it takes. It is for
	// an instance whose users sign in outside it: they have no password here and no session whose age could count.
	// Account is not used then.
	WithoutReconfirmation bool
}

// AccountDeletion deletes accounts at the request of their own users. It is safe for concurrent use.
type AccountDeletion struct {
	db      *store.DB
	admins  Admins
	account *auth.Account
	clock   clock.Clock
	// withoutReconfirmation is [AccountDeletionConfig.WithoutReconfirmation].
	withoutReconfirmation bool
}

// DeleteAccountInput is a signed-in user's request to delete their own account.
type DeleteAccountInput struct {
	// UserID is the signed-in user, whose account is deleted.
	UserID uuid.UUID
	// SessionID is the session the request comes from.
	SessionID uuid.UUID
	// Confirmation is the text the user typed; it must be exactly [DeletionConfirmation].
	Confirmation string
	// Password is the user's password, required when they have one and password sign-in is on; empty when not given,
	// and ignored otherwise. It must never be logged or stored.
	Password string
	// Client is the client making the request; its address is throttled and recorded.
	Client auth.ClientInfo
}

// NewAccountDeletion returns an AccountDeletion service built from cfg.
func NewAccountDeletion(cfg AccountDeletionConfig) *AccountDeletion {
	return &AccountDeletion{
		db: cfg.DB, admins: cfg.Admins, account: cfg.Account, clock: cfg.Clock,
		withoutReconfirmation: cfg.WithoutReconfirmation,
	}
}

// Delete deletes the account of input's user, with everything that belongs to the person, which signs them out
// everywhere, and records account_deleted.
//
// The confirmation text is looked at first ([ErrDeletionNotConfirmed]). The user then confirms who they are as
// [auth.Account.Reconfirm] and [auth.Reconfirmation.CompleteIn] describe, whose errors are returned: with their
// password, or, when they have none or password sign-in is off, with a recent sign-in. It returns
// [ErrLastAdministrator] for the last active administrator, and [auth.ErrNoSession] when the user is gone or disabled
// or the session is not, or no longer, one of theirs. A refused deletion changes nothing. With
// [AccountDeletionConfig.WithoutReconfirmation] the confirmation text is enough, and there is no session to check.
func (d *AccountDeletion) Delete(ctx context.Context, input DeleteAccountInput) error {
	if input.Confirmation != DeletionConfirmation {
		return ErrDeletionNotConfirmed
	}

	// The password is verified before the transaction, which must not hold its locks for that long.
	completeIn, err := d.reconfirm(ctx, input)
	if err != nil {
		return fmt.Errorf("deleting one's account: %w", err)
	}

	err = d.db.InTx(ctx, func(tx store.Tx) error {
		// The account is locked first and then the session, the order of every change of an account.
		user, txErr := lockForRemoval(ctx, dbq.New(tx), d.admins, input.UserID)
		if errors.Is(txErr, ErrUserNotFound) {
			return auth.ErrNoSession
		}

		if txErr != nil {
			return txErr
		}

		// Disabled since the request was let in: an account that is deleted could be opened anew.
		if user.Status != StatusActive {
			return auth.ErrNoSession
		}

		if txErr = completeIn(ctx, tx); txErr != nil {
			return fmt.Errorf("confirming: %w", txErr)
		}

		return deleteAccount(ctx, tx, d.clock, user, securitylog.Event{
			Kind: securitylog.AccountDeleted, ActorUserID: user.ID, IP: input.Client.IP,
		})
	})
	if err != nil {
		return fmt.Errorf("deleting one's account: %w", err)
	}

	return nil
}

// reconfirm confirms that it is input's user who asks, and returns what completes the confirmation in the transaction
// of the deletion.
func (d *AccountDeletion) reconfirm(
	ctx context.Context,
	input DeleteAccountInput,
) (func(ctx context.Context, tx store.Tx) error, error) {
	if d.withoutReconfirmation {
		return func(context.Context, store.Tx) error { return nil }, nil
	}

	reconfirmation, err := d.account.Reconfirm(ctx, auth.ReconfirmInput{
		UserID: input.UserID, SessionID: input.SessionID, Password: input.Password, Client: input.Client,
	})
	if err != nil {
		return nil, err //nolint:wrapcheck // wrapped once, by the caller
	}

	return reconfirmation.CompleteIn, nil
}

// deleteAccount deletes user, whose row tx has locked, with everything that belongs to the person, and records event
// about it: what refers to the account goes with its row, and what names them by their address is removed here.
// Security events stay and name the account by its ID, without the address. Every deletion of an account goes through
// here.
func deleteAccount(
	ctx context.Context,
	tx store.Tx,
	now clock.Clock,
	user dbq.User,
	event securitylog.Event,
) error {
	queries := dbq.New(tx)

	event.TargetUserID = user.ID

	if err := securitylog.NewRecorder(tx, now).Record(ctx, event); err != nil {
		return fmt.Errorf("recording the deletion: %w", err)
	}

	// The sessions first: the deletion of the row would take the links before them.
	if err := queries.DeleteSessionsForUser(ctx, user.ID); err != nil {
		return fmt.Errorf("ending the sessions: %w", err)
	}

	// What names the person is written in this spelling, however the account spells the address.
	email := auth.NormalizeEmail(user.Email)

	// The links next: an action on one that is under way is waited for, and its event is then there to be emptied.
	if err := queries.DeleteOneTimeLinksForEmail(ctx, email); err != nil {
		return fmt.Errorf("removing the links: %w", err)
	}

	bucket := auth.AccountBucket(email)
	if err := queries.DeleteAuthThrottle(ctx, bucket); err != nil {
		return fmt.Errorf("removing the failed sign-ins: %w", err)
	}

	if err := queries.DeleteRecordedRefusal(ctx, bucket); err != nil {
		return fmt.Errorf("removing the recorded refusals: %w", err)
	}

	if err := queries.ForgetTargetEmail(ctx, email); err != nil {
		return fmt.Errorf("emptying the address in the security events: %w", err)
	}

	if err := queries.DeleteUser(ctx, user.ID); err != nil {
		return fmt.Errorf("deleting the user: %w", err)
	}

	return nil
}
