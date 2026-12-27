package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// passwordMethod is the sign-in method that the security events of this service name in their detail.
	passwordMethod = "password"
	// maxEmailLength is the most characters of an email address that a sign-in accepts.
	maxEmailLength = 254
	// settleTimeout bounds the writes that count an attempt and settle it, which go on when the request is gone.
	settleTimeout = 5 * time.Second
	// maxHashChecks is how many stored hashes one attempt checks its password against, should the hash be replaced
	// each time before the sign-in is stored. One rehash by another sign-in needs two.
	maxHashChecks = 3
)

// dummyPassword is what the dummy hash is made of. Its verification result is never used, so the value is no
// secret: knowing it signs no one in.
const dummyPassword = "dummy password for sign-ins with nothing to check"

// ErrInvalidCredentials is the one failure of a password sign-in that was checked: the email names no account,
// the account has no password, the password is wrong, or the account is disabled. The cases are deliberately
// indistinguishable, so [PasswordSignIn.SignIn] returns this very value, unwrapped, for each of them.
var ErrInvalidCredentials = errors.New("auth: invalid email or password")

// ErrAccountNotActive reports that the account to sign in is disabled or gone.
var ErrAccountNotActive = errors.New("auth: account is no longer active")

// errCommit marks the failure of a sign-in's COMMIT, which may or may not have stored it.
var errCommit = errors.New("auth: the sign-in may or may not be stored")

// passwordSignInOffSubject starts the subject of the refusals recorded while password sign-in is off; the source
// follows.
const passwordSignInOffSubject = "password_sign_in_off"

// errHashUnsteady reports that the stored hash was replaced every time the password had been checked against it.
var errHashUnsteady = errors.New("auth: the stored password hash kept changing")

// passwordChangedError reports that the stored hash is no longer the one the password was checked against.
type passwordChangedError struct {
	// hash is the one stored now; empty when the account has no password any more.
	hash string
}

// Error describes the change.
func (*passwordChangedError) Error() string { return "auth: the stored password hash changed" }

// failureReason says why a sign-in failed. It is recorded in the sign_in_failed event for administrators and never
// shown to the person signing in, who only ever sees [ErrInvalidCredentials] or a [ThrottledError].
type failureReason string

const (
	reasonUnknownEmail    failureReason = "unknown_email"
	reasonNoPassword      failureReason = "no_password"
	reasonWrongPassword   failureReason = "wrong_password"
	reasonAccountDisabled failureReason = "account_disabled"
	reasonThrottled       failureReason = "throttled"
	// reasonPasswordSignInOff is a sign-in refused because password sign-in is off.
	reasonPasswordSignInOff failureReason = "password_sign_in_off"
	// reasonWrongCode is a wrong code or recovery code after the right password.
	reasonWrongCode failureReason = "wrong_code"
	// reasonWrongCurrentPassword is a signed-in user's wrong password, which [Account] checks.
	reasonWrongCurrentPassword failureReason = "wrong_current_password"
)

// PasswordSignInConfig holds what a [PasswordSignIn] service needs.
type PasswordSignInConfig struct {
	// DB is the database the accounts, sessions and security events are stored in.
	DB *store.DB
	// Hasher verifies passwords and rehashes those stored with other parameters.
	Hasher *Hasher
	// Throttle limits repeated failures per account and per source.
	Throttle *Throttle
	// Sessions creates the session of a successful sign-in.
	Sessions *Sessions
	// Authenticators checks the codes of the accounts that have an authenticator app.
	Authenticators *Authenticators
	// Clock times the sign-in.
	Clock clock.Clock
}

// PasswordSignIn signs users in with their email and password. Every attempt that is checked costs one argon2id
// verification, of a dummy hash when there is no stored password to check, so neither the answer nor its timing
// reveals whether an email has an account. Attempts are refused unchecked while the account or the source is
// throttled; every other attempt counts against both before its password is checked, so concurrent attempts cannot
// outrun the count. A success clears the account's count and takes its attempt back from the source's, whose earlier
// failures stay, so one valid account does not let a source go on guessing others. For an account with an authenticator
// app the right password only starts the sign-in, and [PasswordSignIn.FinishWithCode] finishes it; only that is a
// success. It is safe for concurrent use.
type PasswordSignIn struct {
	db        *store.DB
	hasher    *Hasher
	throttle  *Throttle
	sessions  *Sessions
	codes     *Authenticators
	clock     clock.Clock
	dummyHash string
}

// SignInInput is what a person submits to sign in.
type SignInInput struct {
	// Email names the account; surrounding white space and letter case are ignored.
	Email string
	// Password is checked against the account's password hash. It must never be logged or stored.
	Password string
	// Client is the client signing in; its address is throttled and recorded, and the new session records both.
	Client ClientInfo
}

// SignInResult is what a right password led to: a session, or a sign-in that waits for a code.
type SignInResult struct {
	// UserID is the user signed in, or signing in.
	UserID uuid.UUID
	// Started is the sign-in that waits for a code; nil when the user is signed in. While it is set there is no
	// session: Session and Token are empty.
	Started *StartedSignIn
	// Session is the new session.
	Session Session
	// Token names Session; it goes into the session cookie and must never be logged or stored.
	Token string
}

// signInAccount is what a sign-in found for the email it names.
type signInAccount struct {
	// userID is the account's ID; [uuid.Nil] when the email names none.
	userID uuid.UUID
	// active reports whether the account may sign in.
	active bool
	// hash is the stored password hash; empty when there is no account or it has no password.
	hash string
}

// signInAttempt is one attempt: the account it names, and what its events say.
type signInAttempt struct {
	account signInAccount
	// email is the address in the spelling under which accounts are stored, so that an event that names it can be found
	// by it later.
	email string
	ip    netip.Addr
}

// NewPasswordSignIn returns a PasswordSignIn service built from cfg. It makes the dummy hash with cfg.Hasher, so
// the dummy verification costs what verifying a current hash costs.
func NewPasswordSignIn(ctx context.Context, cfg PasswordSignInConfig) (*PasswordSignIn, error) {
	dummyHash, err := cfg.Hasher.Hash(ctx, dummyPassword)
	if err != nil {
		return nil, fmt.Errorf("making the dummy password hash: %w", err)
	}

	return &PasswordSignIn{
		db:        cfg.DB,
		hasher:    cfg.Hasher,
		throttle:  cfg.Throttle,
		sessions:  cfg.Sessions,
		codes:     cfg.Authenticators,
		clock:     cfg.Clock,
		dummyHash: dummyHash,
	}, nil
}

// ErrAttemptStillCounted accompanies the error of an attempt on a password that was not a wrong one and yet stays
// counted as a failure, because settling it failed. That is a failure of the service, whatever kept the attempt from
// being decided.
var ErrAttemptStillCounted = errors.New("auth: the sign-in attempt stays counted")

// SignIn signs in the active user whose email and password input carries. On success it records the sign-in time,
// rehashes a password stored with other parameters, clears the account's throttle count, takes the attempt back from
// the source's, creates the session and records sign_in_succeeded, all in one transaction. A password that was replaced
// or removed while it was checked is a wrong one. Once the password is found right, that transaction no longer ends
// with ctx.
//
// An account with an authenticator app gets no session but [SignInResult.Started]. Nobody is signed in yet, so no time
// of a sign-in and no event is stored, and the attempt is taken back: it is no failure, and the failures counted before
// it stay.
//
// While password sign-in is off every attempt is refused with exactly [ErrPasswordSignInOff], whatever it carries: no
// password
// is checked and nothing is counted. The refusal is recorded as sign_in_failed once per source and quarter of an hour.
// An attempt that was being checked when password sign-in was turned off is taken back and refused the same.
//
// It returns a [*ThrottledError] while the account or the source is blocked, and exactly [ErrInvalidCredentials] for
// every other failure while password sign-in is on; both record sign_in_failed, a block only once. Input that no
// account can have (an email over 254 characters, with a NUL or not in UTF-8, or a password over 256 characters) is
// answered at once, touching nothing, so it never becomes a throttle bucket or an event: with [ErrInvalidCredentials],
// or as every attempt is while password sign-in is off.
//
// Any other error says that the attempt was not decided, and it counts as no failure: [ErrBusy] when it got no turn to
// be checked, the error of ctx when that ended first, or a failure of the service itself. The person can try again.
// When the attempt cannot be taken back, the error matches [ErrAttemptStillCounted] too.
// Only when the COMMIT of a success fails is the attempt left as that transaction left it, counted unless it was
// stored after all: settling it again could take somebody else's failure off the source.
func (s *PasswordSignIn) SignIn(ctx context.Context, input SignInInput) (SignInResult, error) {
	if !acceptable(input) {
		return SignInResult{}, s.refuseUnacceptable(ctx)
	}

	account, err := s.lookup(ctx, input.Email)
	if err != nil {
		return SignInResult{}, err
	}

	attempt := signInAttempt{account: account, email: NormalizeEmail(input.Email), ip: input.Client.IP}

	reservation, err := s.admitWhileOn(ctx, attempt)
	if err != nil {
		return SignInResult{}, err
	}

	return s.conclude(ctx, attempt, input, reservation)
}

// Offered reports whether signing in with a password is offered, which is whether password sign-in is on.
func (s *PasswordSignIn) Offered(ctx context.Context) (bool, error) {
	on, err := settings.PasswordSignIn(ctx, s.db)
	if err != nil {
		return false, fmt.Errorf("reading whether password sign-in is on: %w", err)
	}

	return on, nil
}

// conclude checks the password of an admitted attempt and settles it. It checks again when the hash was replaced before
// the sign-in was stored: another sign-in may merely have rehashed the same password.
func (s *PasswordSignIn) conclude(
	ctx context.Context,
	attempt signInAttempt,
	input SignInInput,
	reservation Reservation,
) (SignInResult, error) {
	for range maxHashChecks {
		reason, err := s.check(ctx, attempt.account, input.Password)
		if err != nil {
			return SignInResult{}, takeBack(ctx, s.throttle, reservation, err)
		}

		if reason != "" {
			return SignInResult{}, s.refuse(ctx, attempt, reason)
		}

		result, err := s.succeed(ctx, attempt, input, reservation)
		if err == nil {
			return result, nil
		}

		if changed, ok := errors.AsType[*passwordChangedError](err); ok {
			attempt.account.hash = changed.hash

			continue
		}

		switch {
		case errors.Is(err, ErrPasswordSignInOff):
			return SignInResult{}, takeBack(ctx, s.throttle, reservation, s.refuseOff(ctx, attempt))
		case errors.Is(err, ErrAccountNotActive):
			return SignInResult{}, s.refuse(ctx, attempt, reasonAccountDisabled)
		case errors.Is(err, errCommit):
			return SignInResult{}, err
		default:
			return SignInResult{}, takeBack(ctx, s.throttle, reservation, err)
		}
	}

	return SignInResult{}, takeBack(ctx, s.throttle, reservation, fmt.Errorf("signing in: %w", errHashUnsteady))
}

// admitWhileOn counts attempt as [PasswordSignIn.admit] does while password sign-in is on, and otherwise refuses it
// uncounted as [PasswordSignIn.refuseOff] does. Like the count, the refusal does not end with ctx: a client that hangs
// up must not keep an attempt that goes on off the record.
func (s *PasswordSignIn) admitWhileOn(ctx context.Context, attempt signInAttempt) (Reservation, error) {
	settling, cancel := Settling(ctx)
	defer cancel()

	err := RequirePasswordSignIn(settling, s.db)
	if errors.Is(err, ErrPasswordSignInOff) {
		return Reservation{}, s.refuseOff(settling, attempt)
	}

	if err != nil {
		return Reservation{}, fmt.Errorf("signing in: %w", err)
	}

	return s.admit(ctx, attempt)
}

// refuseOff refuses an attempt because password sign-in is off and returns [ErrPasswordSignInOff], or the error that
// kept the refusal from being recorded. Nothing counts these attempts, so they are recorded once per source and quarter
// of an hour.
func (s *PasswordSignIn) refuseOff(ctx context.Context, attempt signInAttempt) error {
	err := RecordRefusalOnce(ctx, s.db, s.clock.Now(), passwordSignInOffSubject, attempt.ip,
		func(ctx context.Context, tx store.Tx) error {
			return s.recordFailure(ctx, tx, attempt, reasonPasswordSignInOff)
		})
	if err != nil {
		return fmt.Errorf("signing in: %w", err)
	}

	return ErrPasswordSignInOff
}

// refuseUnacceptable returns the error for input that no account can have, recording nothing:
// [ErrPasswordSignInOff] while password sign-in is off, as every attempt is then answered alike, and otherwise
// [ErrInvalidCredentials].
func (s *PasswordSignIn) refuseUnacceptable(ctx context.Context) error {
	on, err := s.Offered(ctx)

	switch {
	case err != nil:
		return fmt.Errorf("signing in: %w", err)
	case !on:
		return ErrPasswordSignInOff
	default:
		return ErrInvalidCredentials
	}
}

// acceptable reports whether input could name an account and its password. The database stores neither a NUL nor
// invalid UTF-8, and the address becomes part of a key there, so its length is bounded before anything sees it.
func acceptable(input SignInInput) bool {
	return utf8.ValidString(input.Email) && !strings.ContainsRune(input.Email, 0) &&
		utf8.RuneCountInString(input.Email) <= maxEmailLength &&
		utf8.RuneCountInString(input.Password) <= MaxPasswordLength
}

// Settling returns the context of a write that counts an attempt or settles it. It outlives ctx: a client that hangs
// up must not thereby keep a failure off the record, nor leave an unchecked attempt counted.
func Settling(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
}

// admit counts attempt against the account and the source and returns the reservation that settles it, or records and
// returns its refusal as a [*ThrottledError].
func (s *PasswordSignIn) admit(ctx context.Context, attempt signInAttempt) (Reservation, error) {
	ctx, cancel := Settling(ctx)
	defer cancel()

	reservation, err := s.throttle.Reserve(ctx, signInBuckets(attempt.email, attempt.ip)...)
	if throttled, ok := errors.AsType[*ThrottledError](err); ok {
		// Once per block, so that a client that keeps trying cannot fill the security events.
		err = recordOnce(ctx, s.db, refusalPeriods{ends: throttled.blocks}, func(tx store.Tx) error {
			return s.recordFailure(ctx, tx, attempt, reasonThrottled)
		})
		if err != nil {
			return Reservation{}, fmt.Errorf("signing in: %w", err)
		}

		return Reservation{}, throttled
	}

	if err != nil {
		return Reservation{}, fmt.Errorf("signing in: %w", err)
	}

	return reservation, nil
}

// signInBuckets returns the buckets that an attempt on the password of email from ip counts against.
func signInBuckets(email string, ip netip.Addr) []string {
	buckets := []string{AccountBucket(email)}
	if source, ok := SourceBucket(ip); ok {
		buckets = append(buckets, source)
	}

	return buckets
}

// takeBack settles an attempt that cause kept from being decided, and returns cause, joined with
// [ErrAttemptStillCounted] and the error that kept the attempt counted, if any.
func takeBack(ctx context.Context, throttle *Throttle, reservation Reservation, cause error) error {
	ctx, cancel := Settling(ctx)
	defer cancel()

	if err := throttle.TakeBack(ctx, reservation); err != nil {
		return errors.Join(cause, fmt.Errorf("%w: %w", ErrAttemptStillCounted, err))
	}

	return cause
}

// refuse records the failed attempt, whose password was checked, and returns [ErrInvalidCredentials], or the error that
// kept the failure from being recorded. Every such attempt is recorded: it was counted, so the throttle bounds them.
func (s *PasswordSignIn) refuse(ctx context.Context, attempt signInAttempt, reason failureReason) error {
	ctx, cancel := Settling(ctx)
	defer cancel()

	if err := s.recordFailure(ctx, s.db, attempt, reason); err != nil {
		return fmt.Errorf("signing in: %w", err)
	}

	return ErrInvalidCredentials
}

// lookup returns what is stored for the account email names, in one query. It asks for the spelling that the account's
// bucket has: the database may lower-case letters outside ASCII differently, and two spellings that find one account
// must not be counted apart.
func (s *PasswordSignIn) lookup(ctx context.Context, email string) (signInAccount, error) {
	row, err := dbq.New(s.db).GetPasswordSignInByEmail(ctx, NormalizeEmail(email))
	if errors.Is(err, sql.ErrNoRows) {
		return signInAccount{}, nil
	}

	if err != nil {
		return signInAccount{}, fmt.Errorf("signing in: looking up the account: %w", err)
	}

	account := signInAccount{userID: row.ID, active: row.Status == userStatusActive}
	if row.Hash != nil {
		account.hash = *row.Hash
	}

	return account, nil
}

// check verifies password against account and returns why the sign-in fails, or "" when it may go on. It runs
// exactly one argon2id verification on every path: of the dummy hash when there is no stored hash, and of the
// stored hash even for a disabled account, so the timing reveals neither.
func (s *PasswordSignIn) check(ctx context.Context, account signInAccount, password string) (failureReason, error) {
	if account.hash == "" {
		if _, err := s.hasher.Verify(ctx, password, s.dummyHash); err != nil {
			return "", fmt.Errorf("signing in: verifying the dummy hash: %w", err)
		}

		if account.userID == uuid.Nil() {
			return reasonUnknownEmail, nil
		}

		return reasonNoPassword, nil
	}

	ok, err := s.hasher.Verify(ctx, password, account.hash)
	if err != nil {
		return "", fmt.Errorf("signing in: verifying the password: %w", err)
	}

	switch {
	case !ok:
		return reasonWrongPassword, nil
	case !account.active:
		return reasonAccountDisabled, nil
	default:
		return "", nil
	}
}

// recordFailure records sign_in_failed, on db, for attempt. The event targets the account, or the email when it names
// none; it never holds the password.
func (s *PasswordSignIn) recordFailure(
	ctx context.Context,
	db dbq.DBTX,
	attempt signInAttempt,
	reason failureReason,
) error {
	event := securitylog.Event{TargetUserID: attempt.account.userID, IP: attempt.ip}
	if attempt.account.userID == uuid.Nil() {
		event.TargetEmail = attempt.email
	}

	return recordFailure(ctx, db, s.clock, event, reason)
}

// recordFailure records on db the sign_in_failed event of a password, which says whom it concerns and where it came
// from.
func recordFailure(
	ctx context.Context,
	db dbq.DBTX,
	clk clock.Clock,
	event securitylog.Event,
	reason failureReason,
) error {
	event.Kind = securitylog.SignInFailed
	event.Detail = map[string]string{"method": passwordMethod, "reason": string(reason)}

	if err := securitylog.NewRecorder(db, clk).Record(ctx, event); err != nil {
		return fmt.Errorf("recording the failure: %w", err)
	}

	return nil
}

// succeed signs in the account of attempt, whose password input carries and was verified, or starts the step of the
// code when the account has an authenticator app. The password is rehashed first when its stored hash was made with
// other parameters; then one transaction does the rest. It changes nothing and returns ErrAccountNotActive when the
// account was disabled or deleted after the check, or a [*passwordChangedError] when its password was. An error that
// matches errCommit leaves open whether the transaction took effect.
func (s *PasswordSignIn) succeed(
	ctx context.Context,
	attempt signInAttempt,
	input SignInInput,
	reservation Reservation,
) (SignInResult, error) {
	rehashed, err := s.rehash(ctx, attempt.account.hash, input.Password)
	if err != nil {
		return SignInResult{}, err
	}

	// The transaction settles the attempt, so it must not be cut off by a client that hangs up.
	ctx, cancel := Settling(ctx)
	defer cancel()

	var (
		result SignInResult
		// committing says that the transaction got as far as its COMMIT.
		committing bool
	)

	err = s.db.InTx(ctx, func(tx store.Tx) error {
		committing = false
		result = SignInResult{UserID: attempt.account.userID}

		txErr := s.confirmPasswordIn(ctx, tx, attempt.account, rehashed)
		if txErr != nil {
			return txErr
		}

		// The buckets are settled last, so that their locks, which every attempt on them waits for, are held briefly.
		started, needed, txErr := s.sessions.StartCodeStepIn(ctx, tx, attempt.account.userID)
		switch {
		case txErr != nil:
			return txErr
		case needed:
			result.Started = &started
			txErr = s.throttle.TakeBackIn(ctx, tx, reservation)
		default:
			result.Session, result.Token, txErr = s.createSession(ctx, tx, attempt.account.userID, input.Client, "")
			if txErr != nil {
				return txErr
			}

			txErr = s.throttle.RecordSuccessIn(ctx, tx, reservation)
		}

		committing = txErr == nil

		return txErr
	})

	switch {
	case err == nil:
		return result, nil
	case committing:
		return SignInResult{}, fmt.Errorf("signing in: %w: %w", errCommit, err)
	default:
		return SignInResult{}, fmt.Errorf("signing in: %w", err)
	}
}

// confirmPasswordIn locks account in tx and returns ErrAccountNotActive unless it is still active,
// [ErrPasswordSignInOff] when password sign-in was turned off meanwhile, or a [*passwordChangedError] unless its
// password is still the one that was verified. It stores rehashed, unless empty, in place of that hash.
func (s *PasswordSignIn) confirmPasswordIn(
	ctx context.Context,
	tx store.Tx,
	account signInAccount,
	rehashed string,
) error {
	// The user's row is locked first, before their credentials and sessions.
	status, err := lockUser(ctx, tx, account.userID)
	if errors.Is(err, ErrNoSession) || (err == nil && status != userStatusActive) {
		return ErrAccountNotActive
	}

	if err != nil {
		return err
	}

	// Asked under the lock of the user, which turning password sign-in off takes too.
	if err := RequirePasswordSignIn(ctx, tx); err != nil {
		return err
	}

	if changed := requireHash(ctx, tx, account.userID, account.hash); changed != nil {
		return changed
	}

	return s.storeRehashed(ctx, tx, account, rehashed)
}

// createSession signs userID in, in tx, which has locked their row, with second as the step that followed the password,
// or "" for none.
func (s *PasswordSignIn) createSession(
	ctx context.Context,
	tx store.Tx,
	userID uuid.UUID,
	client ClientInfo,
	second string,
) (Session, string, error) {
	detail := map[string]string{"method": passwordMethod}
	if second != "" {
		detail["second"] = second
	}

	return s.sessions.SignInIn(ctx, tx, userID, client, s.clock.Now(), detail)
}

// requireHash locks the password of userID in tx and returns a [*passwordChangedError] unless its hash is verified, the
// one a password was checked against (empty: they had none). That was read long before, and a password that was reset
// meanwhile must neither sign anybody in nor confirm a change.
func requireHash(ctx context.Context, tx store.Tx, userID uuid.UUID, verified string) error {
	hash, err := dbq.New(tx).LockPasswordHash(ctx, userID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("reading the password again: %w", err)
	}

	if hash != verified {
		return &passwordChangedError{hash: hash}
	}

	return nil
}

// rehash returns password hashed with the current parameters when the stored hash was made with others, and ""
// when the stored hash is current or too many passwords are being checked to make another.
func (s *PasswordSignIn) rehash(ctx context.Context, stored, password string) (string, error) {
	needed, err := s.hasher.NeedsRehash(stored)
	if err != nil {
		return "", fmt.Errorf("signing in: reading the stored hash: %w", err)
	}

	if !needed {
		return "", nil
	}

	rehashed, err := s.hasher.Hash(ctx, password)
	if errors.Is(err, ErrBusy) {
		return "", nil // the password is right, so the user signs in; a later sign-in rehashes it
	}

	if err != nil {
		return "", fmt.Errorf("signing in: rehashing the password: %w", err)
	}

	return rehashed, nil
}

// storeRehashed stores rehashed, unless empty, in place of the verified hash of account in tx.
func (s *PasswordSignIn) storeRehashed(ctx context.Context, tx store.Tx, account signInAccount, rehashed string) error {
	if rehashed == "" {
		return nil
	}

	_, err := dbq.New(tx).RehashPasswordCredential(ctx, dbq.RehashPasswordCredentialParams{
		Hash: rehashed, UpdatedAt: s.clock.Now(), UserID: account.userID, VerifiedHash: account.hash,
	})
	if err != nil {
		return fmt.Errorf("storing the rehashed password: %w", err)
	}

	return nil
}
