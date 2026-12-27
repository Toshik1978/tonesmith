package auth

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"strings"
	"time"
	"uuid"

	"github.com/authelia/otp"
	"github.com/authelia/otp/totp"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// authenticatorIssuer is the name that an authenticator app shows above the email address of the user.
	authenticatorIssuer = "ToneSmith"
	// authenticatorKeyBytes is the length of the key of an authenticator.
	authenticatorKeyBytes = 20
	// qrCodeSize is the width and the height of the QR code in pixels.
	qrCodeSize = 256
)

var (
	// ErrAuthenticatorExists is returned for the start of a setup by a user who has a confirmed authenticator.
	ErrAuthenticatorExists = errors.New("auth: an authenticator is set up already")
	// ErrPasswordRequired is returned for the start of a setup by a user without a password, who has nothing that an
	// authenticator would protect.
	ErrPasswordRequired = errors.New("auth: an authenticator needs a password to protect")
	// ErrNoAuthenticatorSetup is returned for the confirmation of a setup that was not started, or is confirmed.
	ErrNoAuthenticatorSetup = errors.New("auth: no setup of an authenticator is waiting")
	// ErrNoAuthenticator is returned for new recovery codes of a user without a confirmed authenticator.
	ErrNoAuthenticator = errors.New("auth: no authenticator is set up")
	// ErrWrongCode is returned for a code that is not one of the user's authenticator now, or was accepted before.
	ErrWrongCode = errors.New("auth: the code is not correct")
)

// errNoAuthenticatorKey reports a confirmed authenticator whose key is not stored. No code can be right for it, so it
// is a failure of the service and not a wrong code.
var errNoAuthenticatorKey = errors.New("auth: the confirmed authenticator has no key")

// AuthenticatorsConfig holds what an [Authenticators] service needs.
type AuthenticatorsConfig struct {
	// DB is the database the authenticators, sessions and security events are stored in.
	DB *store.DB
	// Settings keeps the key of each authenticator, the internal secret settings.AuthenticatorKeyKey.
	Settings *settings.Service
	// Clock times the changes and the codes.
	Clock clock.Clock
	// Random makes the keys.
	Random clock.Random
}

// Authenticators manages the authenticator apps that protect the passwords, at most one per user, and checks their
// codes. Every method acts on the user it is given alone. It is safe for concurrent use.
type Authenticators struct {
	db       *store.DB
	settings *settings.Service
	clock    clock.Clock
	random   clock.Random
}

// AuthenticatorSetup is what a user needs to add their account to an authenticator app. It holds the key, so it is
// shown to the user once and must never be logged or stored.
type AuthenticatorSetup struct {
	// Key is the key in base32, for typing.
	Key string
	// QRCode is the same key as a QR code, a PNG image.
	QRCode []byte
}

// NewAuthenticators returns an Authenticators service built from cfg.
func NewAuthenticators(cfg AuthenticatorsConfig) *Authenticators {
	return &Authenticators{db: cfg.DB, settings: cfg.Settings, clock: cfg.Clock, random: cfg.Random}
}

// Start starts the setup of an authenticator for userID from session sessionID and returns its new key. Nothing changes
// for the user's sign-in before [Authenticators.Confirm]; starting again replaces the key. It returns [ErrNoSession] or
// [ErrReconfirmationRequired] without a recent sign-in, [ErrPasswordRequired] for a user without a password and
// [ErrAuthenticatorExists] while an authenticator is confirmed.
func (a *Authenticators) Start(ctx context.Context, userID, sessionID uuid.UUID) (AuthenticatorSetup, error) {
	var setup AuthenticatorSetup

	err := a.db.InTx(ctx, func(tx store.Tx) error {
		now := a.clock.Now()

		if err := LockRecentSession(ctx, tx, userID, sessionID, now); err != nil {
			return err
		}

		queries := dbq.New(tx)

		account, err := queries.GetPasswordChangeAccount(ctx, userID)
		if err != nil {
			return fmt.Errorf("looking up the account: %w", err)
		}

		if account.Hash == nil {
			return ErrPasswordRequired
		}

		rows, err := queries.StartAuthenticator(ctx, dbq.StartAuthenticatorParams{UserID: userID, CreatedAt: now})
		if err != nil {
			return fmt.Errorf("storing the setup: %w", err)
		}

		if rows == 0 {
			return ErrAuthenticatorExists
		}

		if setup, err = a.newSetup(account.Email); err != nil {
			return err
		}

		raw, err := json.Marshal(setup.Key)
		if err != nil {
			return fmt.Errorf("encoding the key: %w", err)
		}

		if err = a.settings.PutInternalIn(ctx, tx, userID, settings.AuthenticatorKeyKey, raw); err != nil {
			return fmt.Errorf("storing the key: %w", err)
		}

		return nil
	})
	if err != nil {
		return AuthenticatorSetup{}, fmt.Errorf("starting the setup of an authenticator: %w", err)
	}

	return setup, nil
}

// Confirm confirms the setup that userID started, with a code of the authenticator, from session sessionID: from now on
// their password asks for a code. It ends every other session of the user and records authenticator_added, all in one
// transaction. It returns [ErrNoSession] or [ErrReconfirmationRequired] without a recent sign-in,
// [ErrNoAuthenticatorSetup] when no setup is waiting and [ErrWrongCode] for a wrong code, changing nothing.
//
// Wrong codes are not limited here: only a recent session gets this far, and it could as well start a new setup and
// learn its key.
func (a *Authenticators) Confirm(
	ctx context.Context,
	userID, sessionID uuid.UUID,
	code string,
	client ClientInfo,
) ([]string, error) {
	var codes []string

	err := a.db.InTx(ctx, func(tx store.Tx) error {
		now := a.clock.Now()

		if err := LockRecentSession(ctx, tx, userID, sessionID, now); err != nil {
			return err
		}

		queries := dbq.New(tx)

		rows, err := queries.ConfirmAuthenticator(ctx, dbq.ConfirmAuthenticatorParams{UserID: userID, ConfirmedAt: now})
		if err != nil {
			return fmt.Errorf("storing the confirmation: %w", err)
		}

		if rows == 0 {
			return ErrNoAuthenticatorSetup
		}

		err = a.CheckCodeIn(ctx, tx, userID, code)
		if err != nil {
			return err // the confirmation is rolled back
		}

		if endErr := EndOtherSessions(ctx, tx, userID, sessionID); endErr != nil {
			return endErr
		}

		if codes, err = a.makeRecoveryCodes(ctx, tx, userID); err != nil {
			return err
		}

		return a.record(ctx, tx, securitylog.AuthenticatorAdded, userID, client)
	})
	if err != nil {
		return nil, fmt.Errorf("confirming the authenticator: %w", err)
	}

	return codes, nil
}

// Remove removes the authenticator of userID, or the setup that waits, at their request from session sessionID, so that
// the password signs in by itself again. When it was confirmed, it ends their other sessions and records
// authenticator_removed. Without one it changes nothing. It returns [ErrNoSession] or [ErrReconfirmationRequired]
// without a recent sign-in.
func (a *Authenticators) Remove(ctx context.Context, userID, sessionID uuid.UUID, client ClientInfo) error {
	err := a.db.InTx(ctx, func(tx store.Tx) error {
		if err := LockRecentSession(ctx, tx, userID, sessionID, a.clock.Now()); err != nil {
			return err
		}

		// Looked up ahead of the removal, because the sessions are locked before the credentials.
		confirmed, err := dbq.New(tx).IsAuthenticatorConfirmed(ctx, userID)
		if err != nil {
			return fmt.Errorf("looking up the authenticator: %w", err)
		}

		if confirmed {
			if endErr := EndOtherSessions(ctx, tx, userID, sessionID); endErr != nil {
				return endErr
			}
		}

		if _, err = a.RemoveIn(ctx, tx, userID); err != nil || !confirmed {
			return err
		}

		return a.record(ctx, tx, securitylog.AuthenticatorRemoved, userID, client)
	})
	if err != nil {
		return fmt.Errorf("removing the authenticator: %w", err)
	}

	return nil
}

// AddedAt returns when userID confirmed their authenticator, in UTC, or nil without a confirmed one: a setup that
// waits for its first code is none.
func (a *Authenticators) AddedAt(ctx context.Context, userID uuid.UUID) (*time.Time, error) {
	confirmedAt, err := dbq.New(a.db).GetAuthenticatorConfirmedAt(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // Having none is an answer, not an error.
	}

	if err != nil {
		return nil, fmt.Errorf("looking up the authenticator: %w", err)
	}

	return new(confirmedAt.UTC()), nil
}

// CheckCodeIn accepts code as one of the confirmed authenticator of userID in tx, the caller's transaction: a code of
// the current time step or the one before or after, later than the last one accepted, so that each code works once.
// Spaces do not matter. It returns [ErrWrongCode] for any other code, and for a user without a confirmed
// authenticator; a confirmed one without a key is another error. Of two transactions with one code, one succeeds. The
// caller locks the user's row first and limits the attempts.
func (a *Authenticators) CheckCodeIn(ctx context.Context, tx store.Tx, userID uuid.UUID, code string) error {
	key, found, err := a.settings.SecretIn(ctx, tx, settings.ScopeUser, userID, settings.AuthenticatorKeyKey)
	if err != nil {
		return fmt.Errorf("reading the key of the authenticator: %w", err)
	}

	if !found {
		return refuseWithoutKey(ctx, tx, userID)
	}

	ok, step, err := totp.ValidateCustomStep(compactCode(code), key, a.clock.Now(), totp.ValidateOpts{
		Skew: 1, Digits: otp.DigitsSix,
	})
	if err != nil && !errors.Is(err, otp.ErrValidateInputInvalidLength) {
		return fmt.Errorf("checking the code: %w", err)
	}

	if !ok {
		return ErrWrongCode
	}

	rows, err := dbq.New(tx).UseAuthenticatorStep(ctx, dbq.UseAuthenticatorStepParams{
		UserID: userID, Step: int64(step), //nolint:gosec // half-minutes since 1970
	})
	if err != nil {
		return fmt.Errorf("recording the use of the code: %w", err)
	}

	if rows == 0 {
		return ErrWrongCode
	}

	return nil
}

// refuseWithoutKey returns why no code is accepted for userID, whose key is not stored: errNoAuthenticatorKey when
// their authenticator is confirmed, and [ErrWrongCode] when they have none.
func refuseWithoutKey(ctx context.Context, tx store.Tx, userID uuid.UUID) error {
	confirmed, err := dbq.New(tx).IsAuthenticatorConfirmed(ctx, userID)
	if err != nil {
		return fmt.Errorf("looking up the authenticator: %w", err)
	}

	if confirmed {
		return errNoAuthenticatorKey
	}

	return ErrWrongCode
}

// compactCode returns code without white space: apps show a code as "123 456".
func compactCode(code string) string {
	return strings.Join(strings.Fields(code), "")
}

// RemoveIn deletes the authenticator of userID, or the setup that waits, with its key and recovery codes in tx, the
// caller's transaction, ends the sign-ins that wait for one of its codes, and returns whether it was confirmed. It asks
// nothing about who calls, ends no session and records nothing: the caller establishes the right to remove, locks the
// user's row first and records the removal.
func (a *Authenticators) RemoveIn(ctx context.Context, tx store.Tx, userID uuid.UUID) (bool, error) {
	confirmed, err := dbq.New(tx).DeleteAuthenticator(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("deleting the authenticator: %w", err)
	}

	if err = a.settings.DeleteInternalIn(ctx, tx, userID, settings.AuthenticatorKeyKey); err != nil {
		return false, fmt.Errorf("deleting the key: %w", err)
	}

	if err = dbq.New(tx).DeleteRecoveryCodes(ctx, userID); err != nil {
		return false, fmt.Errorf("deleting the recovery codes: %w", err)
	}

	if err = dbq.New(tx).DeleteStartedSignInsForUser(ctx, userID); err != nil {
		return false, fmt.Errorf("ending the started sign-ins: %w", err)
	}

	return confirmed, nil
}

// newSetup returns a setup with a new key for the user with email.
func (a *Authenticators) newSetup(email string) (AuthenticatorSetup, error) {
	secret, err := a.random.Bytes(authenticatorKeyBytes)
	if err != nil {
		return AuthenticatorSetup{}, fmt.Errorf("making the key: %w", err)
	}

	key, err := totp.Generate(totp.GenerateOpts{Issuer: authenticatorIssuer, AccountName: email, Secret: secret})
	if err != nil {
		return AuthenticatorSetup{}, fmt.Errorf("making the key: %w", err)
	}

	code, err := key.Image(qrCodeSize, qrCodeSize)
	if err != nil {
		return AuthenticatorSetup{}, fmt.Errorf("drawing the QR code: %w", err)
	}

	var image bytes.Buffer
	if err = png.Encode(&image, code); err != nil {
		return AuthenticatorSetup{}, fmt.Errorf("encoding the QR code: %w", err)
	}

	return AuthenticatorSetup{Key: key.Secret(), QRCode: image.Bytes()}, nil
}

// record records a security event of kind by and about userID in tx.
func (a *Authenticators) record(
	ctx context.Context,
	tx store.Tx,
	kind securitylog.Kind,
	userID uuid.UUID,
	client ClientInfo,
) error {
	err := securitylog.NewRecorder(tx, a.clock).Record(ctx, securitylog.Event{
		Kind: kind, ActorUserID: userID, TargetUserID: userID, IP: client.IP,
	})
	if err != nil {
		return fmt.Errorf("recording the %s event: %w", kind, err)
	}

	return nil
}
