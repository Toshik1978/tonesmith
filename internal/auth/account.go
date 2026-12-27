package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// ReconfirmationWindow is how recently the user of a session must have signed in (sessions.authenticated_at) for the
// session alone to confirm a sensitive action.
const ReconfirmationWindow = 5 * time.Minute

var (
	// ErrCurrentPasswordRequired is returned when a user who has a password does not give it where it is asked for.
	ErrCurrentPasswordRequired = errors.New("auth: the current password is required")
	// ErrWrongCurrentPassword is returned when a signed-in user gives a password that is not theirs, or no longer is
	// because it was replaced meanwhile.
	ErrWrongCurrentPassword = errors.New("auth: the current password is not correct")
	// ErrReconfirmationRequired is returned for a sensitive action that only a recent sign-in confirms, from a session
	// whose user signed in more than [ReconfirmationWindow] ago; they must sign in again first.
	ErrReconfirmationRequired = errors.New("auth: a recent sign-in is required")
)

// AccountConfig holds what an [Account] service needs.
type AccountConfig struct {
	// DB is the database the accounts, sessions and security events are stored in.
	DB *store.DB
	// Hasher verifies the current password and hashes the new one.
	Hasher *Hasher
	// Policy decides whether a new password is acceptable.
	Policy *PasswordPolicy
	// Throttle limits wrong current passwords. It counts them in the buckets of the sign-in.
	Throttle *Throttle
	// Clock times the changes.
	Clock clock.Clock
}

// Account is what signed-in users do to the security of their own account: they change their password, see and end
// their sessions, and confirm who they are before a sensitive action. Every method acts on the user it is given, and
// only on that user's rows. It is safe for concurrent use.
//
// A current password is verified and throttled like the password of a sign-in: the attempt is counted against the
// sign-in buckets of the user's email and the client's address before the password is checked, so guessing it here is
// no faster than on the sign-in page, and while either bucket is blocked it is refused unchecked with a
// [*ThrottledError]. A wrong one stays counted, is recorded as sign_in_failed and returns [ErrWrongCurrentPassword]; a
// right one is settled at once, as at sign-in, whatever becomes of the request afterwards: without an authenticator app
// it is a success, which clears the account's count; with one it is only no failure, so the wrong codes counted before
// it stay. An attempt that could not be decided counts as no failure, as in [PasswordSignIn.SignIn]. A password over
// 256 characters cannot be right and is refused at once, uncounted.
type Account struct {
	db       *store.DB
	hasher   *Hasher
	policy   *PasswordPolicy
	throttle *Throttle
	clock    clock.Clock
}

// ChangePasswordInput is a signed-in user's request to set or change their password.
type ChangePasswordInput struct {
	// UserID is the signed-in user.
	UserID uuid.UUID
	// SessionID is the session the request comes from; it is the one session the change keeps.
	SessionID uuid.UUID
	// CurrentPassword is the user's password, required when they have one; empty when not given. It must never be
	// logged or stored.
	CurrentPassword string
	// NewPassword is the password to set; it must pass the password policy. It must never be logged or stored.
	NewPassword string
	// Client is the client making the change; its address is throttled and recorded.
	Client ClientInfo
}

// ReconfirmInput is a signed-in user's confirmation of who they are, asked before a sensitive action.
type ReconfirmInput struct {
	// UserID is the signed-in user.
	UserID uuid.UUID
	// SessionID is the session the request comes from.
	SessionID uuid.UUID
	// Password is the user's password, required when they have one and password sign-in is on; empty when not given,
	// and ignored for a user who has none and while password sign-in is off. It must never be logged or stored.
	Password string
	// Client is the client making the request; its address is throttled and recorded.
	Client ClientInfo
}

// Reconfirmation is a confirmation that [Account.Reconfirm] accepted so far. [Reconfirmation.CompleteIn] completes it
// in the transaction of the action it confirms.
type Reconfirmation struct {
	userID    uuid.UUID
	sessionID uuid.UUID
	// byPassword says that the user confirmed with their password, so no recent sign-in is needed.
	byPassword bool
	clock      clock.Clock
}

// NewAccount returns an Account service built from cfg.
func NewAccount(cfg AccountConfig) *Account {
	return &Account{db: cfg.DB, hasher: cfg.Hasher, policy: cfg.Policy, throttle: cfg.Throttle, clock: cfg.Clock}
}

// ChangePassword sets the new password of input's user, ends every other session of the user and records
// password_changed, all in one transaction.
//
// The new password is checked against the policy first, so a weak one is refused (with an error matching
// [ErrWeakPassword]) before anything else is looked at. A user who has a password must give it as the current password
// ([ErrCurrentPasswordRequired] otherwise), see [Account] for how it is checked. A user who has none sets one only
// from a session that signed in within [ReconfirmationWindow] ([ErrReconfirmationRequired] otherwise): a session
// alone, perhaps a stolen one, must not add a lasting way into the account.
//
// While password sign-in is off every change, a first password included, is refused with [ErrPasswordSignInOff] before
// anything is checked, and the stored password is kept.
//
// It returns [ErrNoSession] when the user is gone or the session is not, or no longer, one of theirs, changing nothing.
func (a *Account) ChangePassword(ctx context.Context, input ChangePasswordInput) error {
	if err := RequirePasswordSignIn(ctx, a.db); err != nil {
		return fmt.Errorf("changing the password: %w", err)
	}

	if err := a.policy.Check(input.NewPassword); err != nil {
		return err
	}

	email, stored, err := a.lookup(ctx, input.UserID)
	if err != nil {
		return fmt.Errorf("changing the password: %w", err)
	}

	var hash string

	for range maxHashChecks {
		if stored != "" {
			err = a.verify(ctx, input.UserID, email, stored, input.CurrentPassword, input.Client)
			if err != nil {
				return err
			}
		}

		if hash == "" {
			hash, err = a.hashNew(ctx, input, stored == "")
			if err != nil {
				return fmt.Errorf("changing the password: %w", err)
			}
		}

		err = a.storePassword(ctx, input, stored, hash)

		// A sign-in may merely have rehashed the same password, so the one given is checked against the new hash.
		changed, ok := errors.AsType[*passwordChangedError](err)
		if !ok {
			return err
		}

		stored = changed.hash
	}

	return fmt.Errorf("changing the password: %w", errHashUnsteady)
}

// Reconfirm checks the half of input's confirmation that must not wait in a transaction: a user who has a password
// must give it ([ErrCurrentPasswordRequired] otherwise), see [Account] for how it is checked. A user who has none
// confirms with a recent sign-in instead, which [Reconfirmation.CompleteIn] checks, and so does every user while
// password sign-in is off: a kept password is then neither asked for nor checked. It returns [ErrNoSession] when the
// user is gone.
func (a *Account) Reconfirm(ctx context.Context, input ReconfirmInput) (Reconfirmation, error) {
	email, stored, err := a.lookup(ctx, input.UserID)
	if err != nil {
		return Reconfirmation{}, fmt.Errorf("re-confirming: %w", err)
	}

	on, err := settings.PasswordSignIn(ctx, a.db)
	if err != nil {
		return Reconfirmation{}, fmt.Errorf("re-confirming: %w", err)
	}

	byPassword := stored != "" && on
	if byPassword {
		err = a.verify(ctx, input.UserID, email, stored, input.Password, input.Client)
		if err != nil {
			return Reconfirmation{}, err
		}
	}

	return Reconfirmation{
		userID: input.UserID, sessionID: input.SessionID, byPassword: byPassword, clock: a.clock,
	}, nil
}

// CompleteIn completes the confirmation in tx, the transaction of the action it confirms, and locks the session until
// that ends, so the session cannot end before the action is stored. The caller locks the user's row first. The session
// must still be one of the user's ([ErrNoSession] otherwise); of a user who gave no password, or whose password no
// longer counts because password sign-in was turned off since, it must also have signed in within
// [ReconfirmationWindow] ([ErrReconfirmationRequired] otherwise).
func (r Reconfirmation) CompleteIn(ctx context.Context, tx store.Tx) error {
	session, err := lockSession(ctx, tx, r.userID, r.sessionID)
	if err != nil {
		return err
	}

	if r.byPassword {
		// Read under the lock of the user, which turning password sign-in off takes too.
		on, err := settings.PasswordSignIn(ctx, tx)
		if err != nil {
			return fmt.Errorf("re-confirming: %w", err)
		}

		if on {
			return nil
		}
	}

	return requireRecent(session.AuthenticatedAt, r.clock.Now())
}

// ListSessions returns the sessions of userID that are valid now, most recently used first.
func (a *Account) ListSessions(ctx context.Context, userID uuid.UUID) ([]Session, error) {
	rows, err := dbq.New(a.db).ListValidSessionsForUser(ctx, dbq.ListValidSessionsForUserParams{
		UserID: userID, Now: a.clock.Now(),
	})
	if err != nil {
		return nil, fmt.Errorf("listing the sessions: %w", err)
	}

	sessions := make([]Session, len(rows))
	for i := range rows {
		sessions[i] = describeSession(rows[i])
	}

	return sessions, nil
}

// EndAllSessions signs userID out everywhere at their request from client: it ends every session of the user, the
// one the request comes from included, and the unused links that were issued from them, and records sessions_ended, in
// one transaction. It returns [ErrNoSession] when
// the user is gone.
func (a *Account) EndAllSessions(ctx context.Context, userID uuid.UUID, client ClientInfo) error {
	err := a.db.InTx(ctx, func(tx store.Tx) error {
		if _, txErr := lockUser(ctx, tx, userID); txErr != nil {
			return txErr
		}

		queries := dbq.New(tx)

		if txErr := queries.DeleteSessionsForUser(ctx, userID); txErr != nil {
			return fmt.Errorf("deleting the sessions: %w", txErr)
		}

		txErr := queries.RevokeUnusedLinksIssuedBy(ctx, dbq.RevokeUnusedLinksIssuedByParams{
			IssuedBy: userID, RevokedAt: a.clock.Now(),
		})
		if txErr != nil {
			return fmt.Errorf("revoking the links they issued: %w", txErr)
		}

		return securitylog.NewRecorder(tx, a.clock).Record(ctx, securitylog.Event{
			Kind: securitylog.SessionsEnded, ActorUserID: userID, TargetUserID: userID, IP: client.IP,
		})
	})
	if err != nil {
		return fmt.Errorf("ending all sessions: %w", err)
	}

	return nil
}

// lookup returns the email of userID and their password hash, empty when they have no password.
func (a *Account) lookup(ctx context.Context, userID uuid.UUID) (email, hash string, err error) {
	row, err := dbq.New(a.db).GetPasswordChangeAccount(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNoSession
	}

	if err != nil {
		return "", "", fmt.Errorf("looking up the account: %w", err)
	}

	if row.Hash != nil {
		hash = *row.Hash
	}

	return row.Email, hash, nil
}

// verify checks password, given by userID from client as their current one, against stored, their password hash, and
// settles the attempt as [Account] describes.
func (a *Account) verify(
	ctx context.Context,
	userID uuid.UUID,
	email, stored, password string,
	client ClientInfo,
) error {
	switch {
	case password == "":
		return ErrCurrentPasswordRequired
	case utf8.RuneCountInString(password) > MaxPasswordLength:
		return ErrWrongCurrentPassword
	}

	reservation, err := a.admit(ctx, userID, email, client)
	if err != nil {
		return err
	}

	ok, err := a.hasher.Verify(ctx, password, stored)
	if err != nil {
		return takeBack(ctx, a.throttle, reservation, fmt.Errorf("verifying the current password: %w", err))
	}

	// The attempt is decided, so a client that hangs up must not keep it from being recorded or settled.
	ctx, cancel := Settling(ctx)
	defer cancel()

	if !ok {
		err = recordFailure(ctx, a.db, a.clock, securitylog.Event{TargetUserID: userID, IP: client.IP},
			reasonWrongCurrentPassword)
		if err != nil {
			return fmt.Errorf("verifying the current password: %w", err)
		}

		return ErrWrongCurrentPassword
	}

	err = a.db.InTx(ctx, func(tx store.Tx) error {
		return a.settleRightPasswordIn(ctx, tx, userID, reservation)
	})
	if err != nil {
		return fmt.Errorf("verifying the current password: %w: %w", ErrAttemptStillCounted, err)
	}

	return nil
}

// settleRightPasswordIn settles in tx an attempt on the current password of userID that was right. With an
// authenticator app the password is half of the proof, so it must not clear the wrong codes counted against the
// account: the attempt is only taken back. Without one it is a success.
func (a *Account) settleRightPasswordIn(
	ctx context.Context,
	tx store.Tx,
	userID uuid.UUID,
	reservation Reservation,
) error {
	queries := dbq.New(tx)

	// The buckets first: a wrong code counted before this lock was counted with the app confirmed, which the next
	// statement then sees, and one counted afterwards waits for this transaction.
	if err := lockBuckets(ctx, queries, reservation.buckets()); err != nil {
		return err
	}

	protected, err := queries.IsAuthenticatorConfirmed(ctx, userID)
	if err != nil {
		return fmt.Errorf("looking up the authenticator: %w", err)
	}

	if protected {
		return a.throttle.TakeBackIn(ctx, tx, reservation)
	}

	return a.throttle.RecordSuccessIn(ctx, tx, reservation)
}

// admit counts an attempt on the current password of userID and returns the reservation that settles it, or records
// and returns its refusal as a [*ThrottledError].
func (a *Account) admit(ctx context.Context, userID uuid.UUID, email string, client ClientInfo) (Reservation, error) {
	ctx, cancel := Settling(ctx)
	defer cancel()

	reservation, err := a.throttle.Reserve(ctx, a.throttle.attemptBuckets(userID, email, client)...)
	if throttled, ok := errors.AsType[*ThrottledError](err); ok {
		err = recordOnce(ctx, a.db, refusalPeriods{ends: throttled.blocks}, func(tx store.Tx) error {
			return recordFailure(ctx, tx, a.clock, securitylog.Event{TargetUserID: userID, IP: client.IP},
				reasonThrottled)
		})
		if err != nil {
			return Reservation{}, fmt.Errorf("verifying the current password: %w", err)
		}

		return Reservation{}, throttled
	}

	if err != nil {
		return Reservation{}, fmt.Errorf("verifying the current password: %w", err)
	}

	return reservation, nil
}

// lockToStorePassword locks the row of userID in tx and returns [ErrNoSession] unless the account is active, and
// [ErrPasswordSignInOff] when password sign-in was turned off meanwhile: turning it off takes the same lock.
func lockToStorePassword(ctx context.Context, tx store.Tx, userID uuid.UUID) error {
	status, err := lockUser(ctx, tx, userID)
	if err != nil {
		return err
	}

	if status != userStatusActive {
		return ErrNoSession
	}

	return RequirePasswordSignIn(ctx, tx)
}

// hashNew returns the hash of input's new password. For a first password it asks for the recent sign-in before the
// expensive hashing; [Account.storePassword] asks again where the password is stored.
func (a *Account) hashNew(ctx context.Context, input ChangePasswordInput, first bool) (string, error) {
	if first {
		err := a.db.InTx(ctx, func(tx store.Tx) error {
			return LockRecentSession(ctx, tx, input.UserID, input.SessionID, a.clock.Now())
		})
		if err != nil {
			return "", fmt.Errorf("asking for a recent sign-in: %w", err)
		}
	}

	hash, err := a.hasher.Hash(ctx, input.NewPassword)
	if err != nil {
		return "", fmt.Errorf("hashing the new password: %w", err)
	}

	return hash, nil
}

// storePassword stores hash as the password of input's user in place of verified, the hash the current password was
// checked against (empty for a user who had no password), ends the other sessions, the open reset link and the unused
// links the user issued, and records the change. It changes
// nothing and returns a [*passwordChangedError] when another hash is stored by now.
func (a *Account) storePassword(ctx context.Context, input ChangePasswordInput, verified, hash string) error {
	err := a.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)
		now := a.clock.Now()

		// The user's row is locked first, before their sessions and credentials. A sign-in under way either is stored
		// before, and its session ends here, or finds the password changed.
		if err := lockToStorePassword(ctx, tx, input.UserID); err != nil {
			return err
		}

		session, err := lockSession(ctx, tx, input.UserID, input.SessionID)
		if err != nil {
			return err
		}

		if verified == "" {
			if stale := requireRecent(session.AuthenticatedAt, now); stale != nil {
				return stale
			}
		}

		if endErr := EndOtherSessions(ctx, tx, input.UserID, input.SessionID); endErr != nil {
			return endErr
		}

		if changed := requireHash(ctx, tx, input.UserID, verified); changed != nil {
			return changed
		}

		if revokeErr := revokeLinks(ctx, queries, input.UserID, now); revokeErr != nil {
			return revokeErr
		}

		err = queries.UpsertPasswordCredential(ctx, dbq.UpsertPasswordCredentialParams{
			UserID: input.UserID, Hash: hash, UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("storing the password: %w", err)
		}

		return securitylog.NewRecorder(tx, a.clock).Record(ctx, securitylog.Event{
			Kind:        securitylog.PasswordChanged,
			ActorUserID: input.UserID, TargetUserID: input.UserID, IP: input.Client.IP,
		})
	})
	if err != nil {
		return fmt.Errorf("changing the password: %w", err)
	}

	return nil
}

// EndOtherSessions ends in tx every session of userID but keptID, and the sign-ins that wait for a code. Setting up
// an authenticator app, and changing or removing a way to sign in, calls it, so that nobody stays signed in by a way
// that is gone. The caller has locked
// the user's row and touches their links and credentials only afterwards, which is the order of locks.
func EndOtherSessions(ctx context.Context, tx store.Tx, userID, keptID uuid.UUID) error {
	err := dbq.New(tx).DeleteOtherSessionsForUser(ctx, dbq.DeleteOtherSessionsForUserParams{
		UserID: userID, KeptID: keptID,
	})
	if err != nil {
		return fmt.Errorf("ending the other sessions: %w", err)
	}

	return nil
}

// revokeLinks revokes the open reset link of userID, which would replace what they sign in with, and the unused links
// that they issued. The caller has ended the sessions already: the links come after them in the order of locks.
func revokeLinks(ctx context.Context, queries *dbq.Queries, userID uuid.UUID, now time.Time) error {
	err := queries.RevokeUnusedLinksOf(ctx, dbq.RevokeUnusedLinksOfParams{UserID: userID, RevokedAt: now})
	if err != nil {
		return fmt.Errorf("revoking the links: %w", err)
	}

	return nil
}

// lockUser locks the row of userID in tx and returns their status, or [ErrNoSession] when they are gone.
func lockUser(ctx context.Context, tx store.Tx, userID uuid.UUID) (string, error) {
	user, err := dbq.New(tx).LockUser(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoSession
	}

	if err != nil {
		return "", fmt.Errorf("locking the user: %w", err)
	}

	return user.Status, nil
}

// lockSession locks session id of userID in tx and returns when its user signed in and when it expires, or
// [ErrNoSession] when it is not one of theirs.
func lockSession(
	ctx context.Context,
	tx store.Tx,
	userID, id uuid.UUID,
) (dbq.LockSessionAuthenticatedAtRow, error) {
	session, err := dbq.New(tx).LockSessionAuthenticatedAt(ctx, dbq.LockSessionAuthenticatedAtParams{
		ID: id, UserID: userID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return dbq.LockSessionAuthenticatedAtRow{}, ErrNoSession
	}

	if err != nil {
		return dbq.LockSessionAuthenticatedAtRow{}, fmt.Errorf("locking the session: %w", err)
	}

	return session, nil
}

// LockSession locks userID and then their session id in tx for a change that the session asked for: the user must be
// active, and the session theirs and not expired at now ([ErrNoSession] otherwise). Both stay locked until tx ends, so
// changes of one user's ways to sign in run one after another and the session cannot end before the change is stored.
// It does not ask how long ago the user signed in; [LockRecentSession] does.
func LockSession(ctx context.Context, tx store.Tx, userID, id uuid.UUID, now time.Time) error {
	_, err := lockLiveSession(ctx, tx, userID, id, now)

	return err
}

// LockRecentSession is [LockSession] for a change of what signs the user in: they must also have signed in within
// [ReconfirmationWindow] before now ([ErrReconfirmationRequired] otherwise).
func LockRecentSession(ctx context.Context, tx store.Tx, userID, id uuid.UUID, now time.Time) error {
	authenticatedAt, err := lockLiveSession(ctx, tx, userID, id, now)
	if err != nil {
		return err
	}

	return requireRecent(authenticatedAt, now)
}

// lockLiveSession does the work of [LockSession] and returns when the user signed in.
func lockLiveSession(ctx context.Context, tx store.Tx, userID, id uuid.UUID, now time.Time) (time.Time, error) {
	status, err := lockUser(ctx, tx, userID)
	if err != nil {
		return time.Time{}, err
	}

	if status != userStatusActive {
		return time.Time{}, ErrNoSession
	}

	session, err := lockSession(ctx, tx, userID, id)
	if err != nil {
		return time.Time{}, err
	}

	if !now.Before(session.IdleExpiresAt) || !now.Before(session.AbsoluteExpiresAt) {
		return time.Time{}, ErrNoSession
	}

	return session.AuthenticatedAt, nil
}

// RequireRecentAuthentication returns [ErrReconfirmationRequired] unless the user of session, as a request read it,
// signed in within [ReconfirmationWindow] before now. It refuses early, without a lock: where the change is stored at
// once, [LockRecentSession] decides.
func RequireRecentAuthentication(session Session, now time.Time) error {
	return requireRecent(session.AuthenticatedAt, now)
}

// requireRecent returns [ErrReconfirmationRequired] when authenticatedAt is more than [ReconfirmationWindow] before
// now.
func requireRecent(authenticatedAt, now time.Time) error {
	if now.Sub(authenticatedAt) > ReconfirmationWindow {
		return ErrReconfirmationRequired
	}

	return nil
}
