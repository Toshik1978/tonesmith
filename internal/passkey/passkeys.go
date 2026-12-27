// Package passkey manages the passkeys with which users sign in in place of email and password. It is the only package
// that knows the WebAuthn library: the options for the browser and the answers of a device pass through it as JSON.
package passkey

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/names"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// relyingPartyName is the name of the service that a device may show beside a passkey.
	relyingPartyName = "ToneSmith"
	// ceremonyLifetime is how long the user has to answer on their device.
	ceremonyLifetime = 5 * time.Minute
	// maxPasskeys is how many passkeys a user can have.
	maxPasskeys = 20
	// oneAccountKey is the unique constraint by which a passkey belongs to one account.
	oneAccountKey = "passkeys_credential_id_key"
)

var (
	// ErrUnavailable is returned while the host of the public URL is neither a domain name nor localhost, but an IP
	// address or a single name such as nas: it cannot have passkeys.
	ErrUnavailable = errors.New("passkey: an instance without a domain name cannot have passkeys")
	// ErrLimitReached is returned for one more passkey of a user who has as many as they can.
	ErrLimitReached = errors.New("passkey: the user has the most passkeys allowed")
	// ErrRefused is returned for every answer of a device that does not hold, and for one to a ceremony that is
	// unknown, used, expired or of another session. The error names a cause, for the log and not for the client; it is
	// a text of the service that quotes nothing of the answer.
	ErrRefused = errors.New("passkey: the answer of the device is refused")
	// ErrExists is returned for a passkey that is added already, to this account or to another.
	ErrExists = errors.New("passkey: the passkey is in use already")
	// ErrInvalidName is returned for a name that is empty, too long, not valid UTF-8 or has control characters.
	ErrInvalidName = errors.New("passkey: a name has 1 to 80 characters without control characters")
	// ErrNotFound is returned for a passkey that is not one of the user's.
	ErrNotFound = errors.New("passkey: no such passkey")
)

// Config holds what a [Passkeys] service needs.
type Config struct {
	// DB is the database the passkeys, ceremonies and security events are stored in.
	DB *store.DB
	// Sessions signs in the user whose passkey answers.
	Sessions *auth.Sessions
	// Settings tells whether password sign-in is on, which decides whether a password is another way to sign in.
	Settings *settings.Service
	// PublicURL is the external base URL of the instance. Its host is what the passkeys belong to.
	PublicURL string
	// Clock times the ceremonies and the changes.
	Clock clock.Clock
	// Random makes the challenges.
	Random clock.Random
}

// Passkeys manages the passkeys of the users and signs them in with them. Every method that is given a user acts on
// them alone. It is safe for concurrent use.
type Passkeys struct {
	db       *store.DB
	sessions *auth.Sessions
	settings *settings.Service
	// webAuthn is nil when the instance cannot have passkeys.
	webAuthn *webauthn.WebAuthn
	clock    clock.Clock
	random   clock.Random
}

// Passkey is a passkey as its user sees it.
type Passkey struct {
	ID        uuid.UUID
	Name      string
	CreatedAt time.Time
	// LastUsedAt is when it last signed in; nil before the first time.
	LastUsedAt *time.Time
}

// Ceremony is what a browser needs to ask the device of the user.
type Ceremony struct {
	// ID comes back with the answer of the device.
	ID uuid.UUID
	// Options are the options for the browser as JSON.
	Options json.RawMessage
}

// FinishInput is what finishes the addition of a passkey.
type FinishInput struct {
	// UserID is the signed-in user.
	UserID uuid.UUID
	// SessionID is the session the request comes from, the one that started the ceremony.
	SessionID uuid.UUID
	// CeremonyID is the ID of the [Ceremony] the device answered.
	CeremonyID uuid.UUID
	// Credential is the answer of the device as JSON.
	Credential json.RawMessage
	// Name is what the user calls the passkey.
	Name string
	// Client is who sent the answer.
	Client auth.ClientInfo
}

// New returns a Passkeys service built from cfg. A host that cannot have passkeys is no error: see
// [Passkeys.Available].
func New(cfg Config) (*Passkeys, error) {
	p := &Passkeys{db: cfg.DB, sessions: cfg.Sessions, settings: cfg.Settings, clock: cfg.Clock, random: cfg.Random}

	publicURL, err := url.Parse(cfg.PublicURL)
	if err != nil {
		return nil, fmt.Errorf("reading the public URL: %w", err)
	}

	// Browsers use the host in lower case.
	host := strings.ToLower(publicURL.Hostname())
	if protocol.ValidateRPID(host) != nil {
		return p, nil //nolint:nilerr // the rest of the service works at such a host, only without passkeys
	}

	p.webAuthn, err = webauthn.New(&webauthn.Config{
		RPID:                  host,
		RPDisplayName:         relyingPartyName,
		RPOrigins:             []string{publicURL.Scheme + "://" + publicURL.Host},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		},
		// Some password managers answer with the output of an extension that was not asked for. No output is read, so
		// one more is harmless.
		ExtensionsUnsolicitedOutputPolicy: protocol.UnsolicitedOutputPolicyIgnore,
		// The browser is told how long it has. The expiry itself is that of the stored ceremony.
		Timeouts: webauthn.TimeoutsConfig{
			Registration: webauthn.TimeoutConfig{Timeout: ceremonyLifetime},
			Login:        webauthn.TimeoutConfig{Timeout: ceremonyLifetime},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("setting up passkeys for the host of the public URL: %w", err)
	}

	return p, nil
}

// Available reports whether the instance can have passkeys: whether the host of its public URL is a domain name or
// localhost. Without them none can be added; those added at an earlier host can still be listed, renamed and removed.
func (p *Passkeys) Available() bool { return p.webAuthn != nil }

// List returns the passkeys of userID, the first added first.
func (p *Passkeys) List(ctx context.Context, userID uuid.UUID) ([]Passkey, error) {
	rows, err := dbq.New(p.db).ListPasskeys(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("listing the passkeys: %w", err)
	}

	list := make([]Passkey, len(rows))
	for i := range rows {
		list[i] = describe(rows[i])
	}

	return list, nil
}

// Start starts adding a passkey for userID from session sessionID, who has 5 minutes to finish it in this session. An
// earlier start of the session that was not finished is replaced. It returns [ErrUnavailable], [auth.ErrNoSession] or
// [auth.ErrReconfirmationRequired] without a recent sign-in, and [ErrLimitReached].
func (p *Passkeys) Start(ctx context.Context, userID, sessionID uuid.UUID) (Ceremony, error) {
	if !p.Available() {
		return Ceremony{}, ErrUnavailable
	}

	var ceremony Ceremony

	err := p.db.InTx(ctx, func(tx store.Tx) error {
		now := p.clock.Now()

		if err := auth.LockRecentSession(ctx, tx, userID, sessionID, now); err != nil {
			return err //nolint:wrapcheck // wrapped once, below
		}

		queries := dbq.New(tx)

		existing, err := queries.ListPasskeys(ctx, userID)
		if err != nil {
			return fmt.Errorf("listing the passkeys: %w", err)
		}

		if len(existing) >= maxPasskeys {
			return ErrLimitReached
		}

		account, err := queries.GetUserByID(ctx, userID)
		if err != nil {
			return fmt.Errorf("looking up the user: %w", err)
		}

		options, data, err := p.begin(account, existing)
		if err != nil {
			return fmt.Errorf("making the options: %w", err)
		}

		ceremony = Ceremony{ID: uuid.NewV7(), Options: options}

		err = queries.CreatePasskeyAddition(ctx, dbq.CreatePasskeyAdditionParams{
			ID: ceremony.ID, SessionID: sessionID, Data: data, ExpiresAt: now.Add(ceremonyLifetime),
		})
		if err != nil {
			return fmt.Errorf("storing the ceremony: %w", err)
		}

		return nil
	})
	if err != nil {
		return Ceremony{}, fmt.Errorf("starting to add a passkey: %w", err)
	}

	return ceremony, nil
}

// Finish adds the passkey that a device made for the ceremony of input's session, and records passkey_added. It returns
// [ErrUnavailable] and [ErrInvalidName], which leave the ceremony open, and [ErrRefused], [ErrLimitReached],
// [ErrExists], [auth.ErrNoSession] and [auth.ErrReconfirmationRequired], which use it up.
func (p *Passkeys) Finish(ctx context.Context, input FinishInput) (Passkey, error) {
	if !p.Available() {
		return Passkey{}, ErrUnavailable
	}

	name, err := normalizeName(input.Name)
	if err != nil {
		return Passkey{}, err
	}

	input.Name = name

	// Taken on its own, so that a refused answer uses the ceremony up.
	data, err := dbq.New(p.db).ConsumePasskeyAddition(ctx, dbq.ConsumePasskeyAdditionParams{
		ID: input.CeremonyID, SessionID: input.SessionID, Now: p.clock.Now(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Passkey{}, fmt.Errorf("%w: the session has no such open ceremony", ErrRefused)
	}

	if err != nil {
		return Passkey{}, fmt.Errorf("taking the ceremony: %w", err)
	}

	credential, err := p.verify(input.UserID, data, input.Credential)
	if err != nil {
		return Passkey{}, err
	}

	var added Passkey

	err = p.db.InTx(ctx, func(tx store.Tx) error {
		added, err = p.store(ctx, tx, credential, input)

		return err
	})
	if err != nil {
		return Passkey{}, fmt.Errorf("adding a passkey: %w", err)
	}

	return added, nil
}

// Rename renames the passkey id of userID. It returns [ErrInvalidName], [ErrNotFound] when id is not one of the user's
// passkeys, and [auth.ErrNoSession] when the user is gone. A name signs nobody in, so no recent sign-in is needed.
func (p *Passkeys) Rename(ctx context.Context, userID, id uuid.UUID, name string) (Passkey, error) {
	name, err := normalizeName(name)
	if err != nil {
		return Passkey{}, err
	}

	var renamed Passkey

	err = p.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		// The user's row comes first in every change of an account, its deletion included.
		_, lockErr := queries.LockUser(ctx, userID)
		if errors.Is(lockErr, sql.ErrNoRows) {
			return auth.ErrNoSession
		}

		if lockErr != nil {
			return fmt.Errorf("locking the user: %w", lockErr)
		}

		row, updateErr := queries.RenamePasskey(ctx, dbq.RenamePasskeyParams{ID: id, UserID: userID, Name: name})
		if errors.Is(updateErr, sql.ErrNoRows) {
			return ErrNotFound
		}

		if updateErr != nil {
			return fmt.Errorf("storing the name: %w", updateErr)
		}

		renamed = describe(row)

		return nil
	})
	if err != nil {
		return Passkey{}, fmt.Errorf("renaming a passkey: %w", err)
	}

	return renamed, nil
}

// Remove removes the passkey id of userID at their request from session sessionID, ends their other sessions and
// records passkey_removed, in one transaction. It returns [ErrNotFound] when id is not one of the user's passkeys,
// [auth.ErrLastSignInMethod] when they
// could not sign in without it, and [auth.ErrNoSession] or [auth.ErrReconfirmationRequired] without a recent sign-in.
func (p *Passkeys) Remove(ctx context.Context, userID, sessionID, id uuid.UUID, client auth.ClientInfo) error {
	err := p.db.InTx(ctx, func(tx store.Tx) error {
		// The user's lock is also what orders this against the removal of another way to sign in.
		if err := auth.LockRecentSession(ctx, tx, userID, sessionID, p.clock.Now()); err != nil {
			return err //nolint:wrapcheck // wrapped once, below
		}

		if err := auth.EndOtherSessions(ctx, tx, userID, sessionID); err != nil {
			return err //nolint:wrapcheck // wrapped once, below
		}

		queries := dbq.New(tx)

		rows, err := queries.DeletePasskey(ctx, dbq.DeletePasskeyParams{ID: id, UserID: userID})
		if err != nil {
			return fmt.Errorf("deleting the passkey: %w", err)
		}

		if rows == 0 {
			return ErrNotFound
		}

		passwordsCount, err := p.settings.BooleanIn(
			ctx, tx, settings.ScopeInstance, uuid.Nil(), settings.PasswordSignInKey,
		)
		if err != nil {
			return fmt.Errorf("reading whether password sign-in is on: %w", err)
		}

		can, err := auth.CanSignIn(ctx, queries, userID, passwordsCount)
		if err != nil {
			return err //nolint:wrapcheck // wrapped once, below
		}

		if !can {
			return auth.ErrLastSignInMethod // the deletion is rolled back
		}

		return p.record(ctx, tx, securitylog.PasskeyRemoved, userID, client, nil)
	})
	if err != nil {
		return fmt.Errorf("removing a passkey: %w", err)
	}

	return nil
}

// begin returns the options that ask a device for a passkey of account, on none that has one of existing, and what the
// library must get back with the answer, both as JSON.
func (p *Passkeys) begin(account dbq.User, existing []dbq.Passkey) (options, data []byte, err error) {
	challenge, err := p.random.Bytes(protocol.ChallengeLength)
	if err != nil {
		return nil, nil, fmt.Errorf("making the challenge: %w", err)
	}

	exclusions := make([]protocol.CredentialDescriptor, len(existing))
	for i := range existing {
		exclusions[i] = protocol.CredentialDescriptor{
			Type: protocol.PublicKeyCredentialType, CredentialID: existing[i].CredentialID,
		}
	}

	creation, ceremony, err := p.webAuthn.BeginRegistration(owner(account), webauthn.WithExclusions(exclusions),
		func(options *protocol.PublicKeyCredentialCreationOptions) error {
			options.Challenge = challenge

			return nil
		})
	if err != nil {
		return nil, nil, fmt.Errorf("beginning the registration: %w", err)
	}

	return encode(creation.Response, ceremony)
}

// encode returns what the browser gets for a ceremony and what the library must get back with the answer, as JSON.
func encode(forBrowser any, ceremony *webauthn.SessionData) (options, data []byte, err error) {
	if options, err = json.Marshal(forBrowser); err != nil {
		return nil, nil, fmt.Errorf("encoding the options: %w", err)
	}

	if data, err = json.Marshal(ceremony); err != nil {
		return nil, nil, fmt.Errorf("encoding the ceremony: %w", err)
	}

	return options, data, nil
}

// verify returns the credential in answer, the answer of a device to the ceremony of userID with data, or an error that
// matches [ErrRefused].
func (p *Passkeys) verify(userID uuid.UUID, data, answer []byte) (*webauthn.Credential, error) {
	var ceremony webauthn.SessionData
	if err := json.Unmarshal(data, &ceremony); err != nil {
		return nil, fmt.Errorf("decoding the ceremony: %w", err)
	}

	parsed, err := protocol.ParseCredentialCreationResponseBytes(answer)
	if err != nil {
		return nil, refused(causeUnreadable)
	}

	credential, err := p.webAuthn.CreateCredential(owner{ID: userID}, ceremony, parsed)
	if err != nil {
		return nil, refused(p.mismatch(
			ceremony.Challenge, parsed.Response.CollectedClientData, parsed.Response.AttestationObject.AuthData,
		))
	}

	return credential, nil
}

// store stores credential as a passkey of input's user in tx and records passkey_added. The lock on the user keeps the
// limit when several are added at once.
func (p *Passkeys) store(
	ctx context.Context,
	tx store.Tx,
	credential *webauthn.Credential,
	input FinishInput,
) (Passkey, error) {
	// The sign-in was recent at the start of the ceremony and may no longer be.
	if err := auth.LockRecentSession(ctx, tx, input.UserID, input.SessionID, p.clock.Now()); err != nil {
		return Passkey{}, err //nolint:wrapcheck // wrapped by the caller
	}

	queries := dbq.New(tx)

	existing, err := queries.ListPasskeys(ctx, input.UserID)
	if err != nil {
		return Passkey{}, fmt.Errorf("listing the passkeys: %w", err)
	}

	if len(existing) >= maxPasskeys {
		return Passkey{}, ErrLimitReached
	}

	record, err := json.Marshal(credential)
	if err != nil {
		return Passkey{}, fmt.Errorf("encoding the credential: %w", err)
	}

	row, err := queries.CreatePasskey(ctx, dbq.CreatePasskeyParams{
		ID: uuid.NewV7(), UserID: input.UserID, CredentialID: credential.ID, Credential: record, Name: input.Name,
		CreatedAt: p.clock.Now(),
	})
	if store.IsUniqueViolation(err, oneAccountKey) {
		return Passkey{}, ErrExists
	}

	if err != nil {
		return Passkey{}, fmt.Errorf("storing the passkey: %w", err)
	}

	return describe(row), p.record(ctx, tx, securitylog.PasskeyAdded, input.UserID, input.Client, nil)
}

// record records a security event of kind by and about userID, who may be nobody known, in tx.
func (p *Passkeys) record(
	ctx context.Context,
	tx store.Tx,
	kind securitylog.Kind,
	userID uuid.UUID,
	client auth.ClientInfo,
	detail map[string]string,
) error {
	err := securitylog.NewRecorder(tx, p.clock).Record(ctx, securitylog.Event{
		Kind: kind, ActorUserID: userID, TargetUserID: userID, IP: client.IP, Detail: detail,
	})
	if err != nil {
		return fmt.Errorf("recording the %s event: %w", kind, err)
	}

	return nil
}

// normalizeName applies the rule of [names.Normalize] to the name of a passkey.
func normalizeName(name string) (string, error) {
	normalized, err := names.Normalize(name)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidName, err)
	}

	return normalized, nil
}

// describe returns the passkey of row as its user sees it.
func describe(row dbq.Passkey) Passkey {
	return Passkey{ID: row.ID, Name: row.Name, CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt}
}

// owner is a user as the library sees them.
type owner dbq.User

// WebAuthnID returns the user handle: the 16 bytes of the ID.
func (o owner) WebAuthnID() []byte { return o.ID[:] }

// WebAuthnName returns the email address, by which a device tells the accounts of one service apart.
func (o owner) WebAuthnName() string { return o.Email }

// WebAuthnDisplayName returns the display name.
func (o owner) WebAuthnDisplayName() string { return o.DisplayName }

// WebAuthnCredentials returns none: adding a passkey does not read them.
func (owner) WebAuthnCredentials() []webauthn.Credential { return nil }
