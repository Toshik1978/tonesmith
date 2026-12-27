package passkey

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"uuid"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// maxOpenSignInsPerSource is how many sign-ins can be in progress at once for one source ([auth.SourceNetwork]).
	// Anybody can start one without an account, and each is a row until it is finished or expires.
	maxOpenSignInsPerSource = 100
	// sourceLockClass is the first key of the advisory locks that serialise the starts of one source ("pkey" in ASCII).
	sourceLockClass int32 = 0x706b6579
	// failedSignInSubject is the subject that failed sign-ins are recorded once for ([auth.RecordRefusalOnce]).
	failedSignInSubject = "passkey_sign_in"
)

// ErrTooManySignIns is returned for the start of a sign-in by a client whose source has as many in progress as one
// source may have. A place is free again when one of them finishes or expires.
var ErrTooManySignIns = errors.New("passkey: too many sign-ins in progress for this client's address")

// SignInInput is what finishes a sign-in.
type SignInInput struct {
	// CeremonyID is the ID of the [Ceremony] the device answered.
	CeremonyID uuid.UUID
	// Credential is the answer of the device as JSON.
	Credential json.RawMessage
	// Client is who sent the answer; the new session and the security events record it.
	Client auth.ClientInfo
}

// StartSignIn starts a sign-in with any passkey of the service, which client has 5 minutes to finish. It removes the
// expired ceremonies first, so that the table does not keep them until the hourly cleanup. It returns [ErrUnavailable]
// and [ErrTooManySignIns]; a client whose address is unknown is not limited.
func (p *Passkeys) StartSignIn(ctx context.Context, client auth.ClientInfo) (Ceremony, error) {
	if !p.Available() {
		return Ceremony{}, ErrUnavailable
	}

	options, data, err := p.beginSignIn()
	if err != nil {
		return Ceremony{}, fmt.Errorf("making the options for a sign-in: %w", err)
	}

	id := uuid.NewV7()
	if err = p.storeSignIn(ctx, id, data, client); err != nil {
		return Ceremony{}, fmt.Errorf("starting a sign-in with a passkey: %w", err)
	}

	return Ceremony{ID: id, Options: options}, nil
}

// FinishSignIn signs in the user whose passkey answered the ceremony, whether or not password sign-in is on and without
// a code of their authenticator. It creates the session, stores the use of the passkey and records sign_in_succeeded,
// in one transaction. Whatever does not hold is the one [ErrRefused], uses the ceremony up and is recorded as
// sign_in_failed, once per source and quarter of an hour, as anybody can repeat it. It returns [ErrUnavailable] too.
func (p *Passkeys) FinishSignIn(ctx context.Context, input SignInInput) (auth.SignInResult, error) {
	if !p.Available() {
		return auth.SignInResult{}, ErrUnavailable
	}

	result, err := p.finishSignIn(ctx, input)
	if err == nil {
		return result, nil
	}

	if errors.Is(err, ErrRefused) {
		recordErr := auth.RecordRefusalOnce(ctx, p.db, p.clock.Now(), failedSignInSubject, input.Client.IP,
			func(ctx context.Context, tx store.Tx) error {
				return p.record(ctx, tx, securitylog.SignInFailed, uuid.Nil(), input.Client, signInDetail())
			})
		if recordErr != nil {
			err = recordErr
		}
	}

	return auth.SignInResult{}, fmt.Errorf("signing in with a passkey: %w", err)
}

// storeSignIn stores the ceremony id of a sign-in by client with data, or returns [ErrTooManySignIns].
func (p *Passkeys) storeSignIn(ctx context.Context, id uuid.UUID, data []byte, client auth.ClientInfo) error {
	now := p.clock.Now()

	// On its own, so that no other start waits for the rows it removes.
	if _, err := dbq.New(p.db).DeleteExpiredPasskeyCeremonies(ctx, now); err != nil {
		return fmt.Errorf("removing the expired ceremonies: %w", err)
	}

	params := dbq.CreatePasskeySignInParams{
		ID: id, Data: data, ExpiresAt: now.Add(ceremonyLifetime), Now: now, MaxOpen: maxOpenSignInsPerSource,
	}

	source, known := auth.SourceNetwork(client.IP)
	if known {
		params.Source = &source
	}

	return p.db.InTx(ctx, func(tx store.Tx) error { //nolint:wrapcheck // StartSignIn wraps it.
		queries := dbq.New(tx)

		if known {
			// Before the count, which sees what the starts that held the lock stored.
			err := queries.LockPasskeySignInSource(ctx, dbq.LockPasskeySignInSourceParams{
				Class: sourceLockClass, Source: source,
			})
			if err != nil {
				return fmt.Errorf("locking the source: %w", err)
			}
		}

		stored, err := queries.CreatePasskeySignIn(ctx, params)
		if err != nil {
			return fmt.Errorf("storing the ceremony: %w", err)
		}

		if stored == 0 {
			return ErrTooManySignIns
		}

		return nil
	})
}

// beginSignIn returns the options that ask a device for any passkey of the service, and what the library must get back
// with the answer, both as JSON.
func (p *Passkeys) beginSignIn() (options, data []byte, err error) {
	challenge, err := p.random.Bytes(protocol.ChallengeLength)
	if err != nil {
		return nil, nil, fmt.Errorf("making the challenge: %w", err)
	}

	assertion, ceremony, err := p.webAuthn.BeginDiscoverableLogin(
		func(options *protocol.PublicKeyCredentialRequestOptions) error {
			options.Challenge = challenge

			return nil
		},
	)
	if err != nil {
		return nil, nil, fmt.Errorf("beginning the sign-in: %w", err)
	}

	return encode(assertion.Response, ceremony)
}

// finishSignIn takes the ceremony of input and signs in the user whose passkey answered it. It does not end with ctx: a
// client that hangs up must not thereby use a ceremony up and keep the refusal of its answer off the record.
func (p *Passkeys) finishSignIn(ctx context.Context, input SignInInput) (auth.SignInResult, error) {
	ctx, cancel := auth.Settling(ctx)
	defer cancel()

	data, err := dbq.New(p.db).ConsumePasskeySignIn(ctx, dbq.ConsumePasskeySignInParams{
		ID: input.CeremonyID, Now: p.clock.Now(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return auth.SignInResult{}, fmt.Errorf("%w: no such open ceremony", ErrRefused)
	}

	if err != nil {
		return auth.SignInResult{}, fmt.Errorf("taking the ceremony: %w", err)
	}

	var ceremony webauthn.SessionData
	if err = json.Unmarshal(data, &ceremony); err != nil {
		return auth.SignInResult{}, fmt.Errorf("decoding the ceremony: %w", err)
	}

	answer, err := protocol.ParseCredentialRequestResponseBytes(input.Credential)
	if err != nil {
		return auth.SignInResult{}, refused(causeUnreadable)
	}

	var result auth.SignInResult

	err = p.db.InTx(ctx, func(tx store.Tx) error {
		var txErr error

		result, txErr = p.signIn(ctx, tx, ceremony, answer, input.Client)

		return txErr
	})

	return result, err //nolint:wrapcheck // FinishSignIn wraps it.
}

// signIn signs in, in tx, the user that answer names, once their passkey proves it. Their row is locked first, as by
// everything that disables or deletes the account or removes a passkey, so that such a change is over or waits for the
// session.
func (p *Passkeys) signIn(
	ctx context.Context,
	tx store.Tx,
	ceremony webauthn.SessionData,
	answer *protocol.ParsedCredentialAssertionData,
	client auth.ClientInfo,
) (auth.SignInResult, error) {
	var userID uuid.UUID
	if len(answer.Response.UserHandle) != len(userID) {
		return auth.SignInResult{}, fmt.Errorf("%w: the answer names no user", ErrRefused)
	}

	copy(userID[:], answer.Response.UserHandle)

	queries := dbq.New(tx)

	_, err := queries.LockUser(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.SignInResult{}, fmt.Errorf("%w: there is no such user", ErrRefused)
	}

	if err != nil {
		return auth.SignInResult{}, fmt.Errorf("locking the user: %w", err)
	}

	row, err := queries.GetPasskeyByCredentialID(ctx, dbq.GetPasskeyByCredentialIDParams{
		CredentialID: answer.RawID, UserID: userID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return auth.SignInResult{}, fmt.Errorf("%w: the user has no such passkey", ErrRefused)
	}

	if err != nil {
		return auth.SignInResult{}, fmt.Errorf("looking up the passkey: %w", err)
	}

	record, err := p.verifySignIn(row, ceremony, answer)
	if err != nil {
		return auth.SignInResult{}, err
	}

	err = queries.SetPasskeyUsed(ctx, dbq.SetPasskeyUsedParams{
		ID: row.ID, UserID: userID, Credential: record, LastUsedAt: p.clock.Now(),
	})
	if err != nil {
		return auth.SignInResult{}, fmt.Errorf("storing the use of the passkey: %w", err)
	}

	session, token, err := p.sessions.SignInIn(ctx, tx, userID, client, signInDetail())
	if errors.Is(err, auth.ErrAccountNotActive) {
		return auth.SignInResult{}, fmt.Errorf("%w: %w", ErrRefused, err)
	}

	if err != nil {
		return auth.SignInResult{}, fmt.Errorf("creating the session: %w", err)
	}

	return auth.SignInResult{UserID: userID, Session: session, Token: token}, nil
}

// verifySignIn returns the record of the passkey of row, as JSON, as it is after answer, or an error that matches
// [ErrRefused] when answer does not hold for ceremony.
func (p *Passkeys) verifySignIn(
	row dbq.Passkey,
	ceremony webauthn.SessionData,
	answer *protocol.ParsedCredentialAssertionData,
) ([]byte, error) {
	user := signer{ID: row.UserID}
	if err := json.Unmarshal(row.Credential, &user.credential); err != nil {
		return nil, fmt.Errorf("decoding the credential: %w", err)
	}

	credential, err := p.webAuthn.ValidateDiscoverableLogin(
		func(_, _ []byte) (webauthn.User, error) { return user, nil }, ceremony, answer,
	)
	if err != nil {
		return nil, refused(p.mismatch(
			ceremony.Challenge, answer.Response.CollectedClientData, answer.Response.AuthenticatorData,
		))
	}

	// The library only warns of a counter that went back, by which a copy of the passkey shows.
	if credential.Authenticator.CloneWarning {
		return nil, fmt.Errorf("%w: the counter of the passkey went back", ErrRefused)
	}

	record, err := json.Marshal(credential)
	if err != nil {
		return nil, fmt.Errorf("encoding the credential: %w", err)
	}

	return record, nil
}

// signInDetail returns the detail of the security events of a sign-in.
func signInDetail() map[string]string { return map[string]string{"method": "passkey"} }

// signer is a user who signs in with credential, as the library sees them.
type signer struct {
	owner

	credential webauthn.Credential
}

// WebAuthnCredentials returns the passkey the device named.
func (s signer) WebAuthnCredentials() []webauthn.Credential {
	return []webauthn.Credential{s.credential}
}
