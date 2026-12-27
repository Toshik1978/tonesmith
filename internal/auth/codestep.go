package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// startedSignInTTL is how long after the password a sign-in waits for its code.
const startedSignInTTL = 10 * time.Minute

// The second steps of a sign-in, as the security events name them.
const (
	secondCode         = "code"
	secondRecoveryCode = "recovery_code"
)

// ErrSignInExpired is returned for a code without a sign-in that waits for it: its token names none, its time is over,
// it was finished, or it ended because the password, the authenticator app, the sessions or the account changed. The
// person starts again with the password.
var ErrSignInExpired = errors.New("auth: no sign-in is waiting for a code")

// appCodeFormat is a code of an authenticator app; everything else is taken for a recovery code.
var appCodeFormat = regexp.MustCompile(`^\d{6}$`)

// StartedSignIn is a sign-in that passed the password and waits for a code. It is no session.
type StartedSignIn struct {
	// Token names the sign-in; it goes into the cookie of [NewStartedSignInCookie] and must never be logged or stored.
	Token string
	// ExpiresAt is when the sign-in stops waiting.
	ExpiresAt time.Time
}

// CodeSignInInput is what a person submits to finish a started sign-in.
type CodeSignInInput struct {
	// Token is the token of the started sign-in, from its cookie.
	Token string
	// Code is a code of the authenticator app or a recovery code. It must never be logged or stored.
	Code string
	// Client is the client signing in; its address is throttled and recorded, and the new session records both.
	Client ClientInfo
}

// CodeSignInResult is a sign-in that a code finished.
type CodeSignInResult struct {
	// UserID is the user signed in.
	UserID uuid.UUID
	// Session is the new session.
	Session Session
	// Token names Session; it goes into the session cookie and must never be logged or stored.
	Token string
	// RecoveryCodeUsed reports whether the code was a recovery code.
	RecoveryCodeUsed bool
	// RecoveryCodesLeft is how many recovery codes of the user are not used.
	RecoveryCodesLeft int
}

// StartCodeStepIn starts, in tx, the step of the code for userID, who just proved to know their password or set a new
// one by a reset link. It returns false, storing nothing, for a user without a confirmed authenticator app: only then
// may the caller sign them in. The caller has locked the user's row in tx, so that no app is set up or removed, and
// nothing ends the sessions of the user, before tx ends.
func (s *Sessions) StartCodeStepIn(ctx context.Context, tx store.Tx, userID uuid.UUID) (StartedSignIn, bool, error) {
	queries := dbq.New(tx)

	needed, err := queries.IsAuthenticatorConfirmed(ctx, userID)
	if err != nil {
		return StartedSignIn{}, false, fmt.Errorf("looking up the authenticator: %w", err)
	}

	if !needed {
		return StartedSignIn{}, false, nil
	}

	token, err := clock.NewToken(s.random)
	if err != nil {
		return StartedSignIn{}, false, fmt.Errorf("generating the token of the started sign-in: %w", err)
	}

	started := StartedSignIn{Token: token, ExpiresAt: s.clock.Now().Add(startedSignInTTL)}

	err = queries.CreateStartedSignIn(ctx, dbq.CreateStartedSignInParams{
		ID: uuid.NewV7(), TokenHash: hashToken(token), UserID: userID, ExpiresAt: started.ExpiresAt,
	})
	if err != nil {
		return StartedSignIn{}, false, fmt.Errorf("storing the started sign-in: %w", err)
	}

	return started, true, nil
}

// FinishWithCode signs in the user whose started sign-in input names, with a code of their authenticator app or a
// recovery code, which it uses up. In one transaction it ends the started sign-in, records the time of the sign-in,
// creates the session, records sign_in_succeeded with the second step, and recovery_code_used for a recovery code,
// clears the account's throttle count and takes the attempt back from the source's.
//
// A code is throttled like a password: it counts against the account and the source before it is checked. A wrong one
// stays counted, is recorded as sign_in_failed and returns [ErrWrongCode]; while the account or the source is blocked
// it returns a [*ThrottledError]. The sign-in goes on waiting after both. It returns [ErrSignInExpired], counting and
// recording nothing, when none is waiting. While password sign-in is off the step of a sign-in started before is
// refused with [ErrPasswordSignInOff], its code unchecked and uncounted. Any other error says that the attempt was not
// decided, as in [PasswordSignIn.SignIn]. Once the attempt is counted, it no longer ends with ctx: a client that hangs
// up must not thereby keep a wrong code off the record.
func (s *PasswordSignIn) FinishWithCode(ctx context.Context, input CodeSignInInput) (CodeSignInResult, error) {
	started, err := dbq.New(s.db).GetStartedSignIn(ctx, dbq.GetStartedSignInParams{
		TokenHash: hashToken(input.Token), Now: s.clock.Now(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return CodeSignInResult{}, ErrSignInExpired
	}

	if err != nil {
		return CodeSignInResult{}, fmt.Errorf("signing in: looking up the started sign-in: %w", err)
	}

	attempt := signInAttempt{
		account: signInAccount{userID: started.UserID}, email: NormalizeEmail(started.Email), client: input.Client,
	}

	reservation, err := s.admitWhileOn(ctx, attempt)
	if err != nil {
		return CodeSignInResult{}, err
	}

	ctx, cancel := Settling(ctx)
	defer cancel()

	result, err := s.useCode(ctx, started.ID, started.UserID, input, reservation)

	switch {
	case err == nil:
		return result, nil
	case errors.Is(err, ErrWrongCode):
		if err = s.recordFailure(ctx, s.db, attempt, reasonWrongCode); err != nil {
			return CodeSignInResult{}, fmt.Errorf("signing in: %w", err)
		}

		return CodeSignInResult{}, ErrWrongCode
	case errors.Is(err, ErrPasswordSignInOff):
		return CodeSignInResult{}, takeBack(ctx, s.throttle, reservation, s.refuseOff(ctx, attempt))
	case errors.Is(err, errCommit):
		return CodeSignInResult{}, err
	default:
		return CodeSignInResult{}, takeBack(ctx, s.throttle, reservation, fmt.Errorf("signing in with a code: %w", err))
	}
}

// useCode finishes the started sign-in startedID of userID with the code of input in one transaction, which a refusal
// rolls back: the sign-in goes on waiting then. It returns [ErrWrongCode] for a wrong code, [ErrSignInExpired] when the
// sign-in ended meanwhile, and an error that matches errCommit when the transaction may or may not have taken effect.
func (s *PasswordSignIn) useCode(
	ctx context.Context,
	startedID, userID uuid.UUID,
	input CodeSignInInput,
	reservation Reservation,
) (CodeSignInResult, error) {
	var (
		result CodeSignInResult
		// committing says that the transaction got as far as its COMMIT.
		committing bool
	)

	err := s.db.InTx(ctx, func(tx store.Tx) error {
		committing = false

		err := s.claimStartedSignIn(ctx, tx, startedID, userID)
		if err != nil {
			return err
		}

		result, err = s.signInWithCodeIn(ctx, tx, userID, input)
		if err != nil {
			return err
		}

		// Last, so that the locks of the buckets, which every attempt on them waits for, are held briefly.
		err = s.throttle.RecordSuccessIn(ctx, tx, reservation)
		committing = err == nil

		return err
	})

	switch {
	case err == nil:
		return result, nil
	case committing:
		return CodeSignInResult{}, fmt.Errorf("%w: %w", errCommit, err)
	default:
		return CodeSignInResult{}, err //nolint:wrapcheck // FinishWithCode wraps it.
	}
}

// claimStartedSignIn ends the started sign-in startedID of userID in tx, or returns [ErrSignInExpired] when it is over
// by now. It locks the account first, as everything that ends its sessions, and with them this sign-in, does, and reads
// the time afterwards, so that waiting for the lock does not stretch the life of the sign-in.
func (s *PasswordSignIn) claimStartedSignIn(ctx context.Context, tx store.Tx, startedID, userID uuid.UUID) error {
	status, err := lockUser(ctx, tx, userID)
	if errors.Is(err, ErrNoSession) || (err == nil && status != userStatusActive) {
		return ErrSignInExpired
	}

	if err != nil {
		return err
	}

	// Asked under the lock of the user, which turning password sign-in off takes too.
	if off := RequirePasswordSignIn(ctx, tx); off != nil {
		return off
	}

	// Of two requests that finish one sign-in, the later one finds it gone.
	rows, err := dbq.New(tx).DeleteStartedSignIn(ctx, dbq.DeleteStartedSignInParams{
		ID: startedID, Now: s.clock.Now(),
	})
	if err != nil {
		return fmt.Errorf("ending the started sign-in: %w", err)
	}

	if rows == 0 {
		return ErrSignInExpired
	}

	return nil
}

// signInWithCodeIn checks the code of input, one of the authenticator app of userID or else a recovery code, which it
// uses up, and signs the user in, in tx, which has locked their row.
func (s *PasswordSignIn) signInWithCodeIn(
	ctx context.Context,
	tx store.Tx,
	userID uuid.UUID,
	input CodeSignInInput,
) (CodeSignInResult, error) {
	second, err := s.checkSecondIn(ctx, tx, userID, compactCode(input.Code), input.Client)
	if err != nil {
		return CodeSignInResult{}, err
	}

	left, err := dbq.New(tx).CountRecoveryCodesLeft(ctx, userID)
	if err != nil {
		return CodeSignInResult{}, fmt.Errorf("counting the recovery codes: %w", err)
	}

	session, token, err := s.createSession(ctx, tx, userID, input.Client, second)
	if err != nil {
		return CodeSignInResult{}, err
	}

	return CodeSignInResult{
		UserID: userID, Session: session, Token: token,
		RecoveryCodeUsed: second == secondRecoveryCode, RecoveryCodesLeft: int(left),
	}, nil
}

// checkSecondIn accepts code in tx and returns which second step it was. The use of a recovery code is recorded as
// recovery_code_used.
func (s *PasswordSignIn) checkSecondIn(
	ctx context.Context,
	tx store.Tx,
	userID uuid.UUID,
	code string,
	client ClientInfo,
) (string, error) {
	if appCodeFormat.MatchString(code) {
		return secondCode, s.codes.CheckCodeIn(ctx, tx, userID, code)
	}

	if err := s.codes.UseRecoveryCodeIn(ctx, tx, userID, code); err != nil {
		return "", err
	}

	return secondRecoveryCode, s.codes.record(ctx, tx, securitylog.RecoveryCodeUsed, userID, client)
}
