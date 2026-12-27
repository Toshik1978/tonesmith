package accounts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// Purpose is what a one-time link is for.
type Purpose string

// PurposeSetup creates the account of a configured administrator who has none. The operator issues it.
const PurposeSetup Purpose = "setup"

const (
	// setupLinkLifetime is how long a setup link stays open.
	setupLinkLifetime = 24 * time.Hour
	// linkPath is the web page that opens a link; the token follows it in the URL fragment, so it never reaches
	// access logs or Referer headers.
	linkPath = "/link#"
)

var (
	// ErrLinkGone is returned for a token that does not name an open link: unknown, expired, used, revoked, or no
	// longer valid (a setup link whose email has left the administrator list). The cases are deliberately
	// indistinguishable.
	ErrLinkGone = errors.New("accounts: link is not open")
	// ErrNotAdministrator is returned when a setup link is requested for an email that is not a configured
	// administrator.
	ErrNotAdministrator = errors.New("accounts: email is not a configured administrator")
)

// LinksConfig holds what a [Links] service needs.
type LinksConfig struct {
	// DB is the database; issuing and completing run in transactions on it.
	DB *store.DB
	// Admins decides which emails may receive a setup link.
	Admins Admins
	// Hasher hashes the password set when a link is completed.
	Hasher *auth.Hasher
	// Policy checks that password first.
	Policy *auth.PasswordPolicy
	// Sessions signs in the user whose link is completed. Only completing links needs it.
	Sessions *auth.Sessions
	// PublicURL is the external base URL, without a trailing slash, that issued links point to.
	PublicURL string
	// Clock times issue, expiry and use.
	Clock clock.Clock
	// Random supplies the link tokens.
	Random clock.Random
}

// Links issues, inspects and completes one-time links. Only the SHA-256 of a token is stored, a new link revokes the
// earlier open one for the same address, and completion succeeds at most once per link, however many callers race for
// it. It is safe for concurrent use.
type Links struct {
	db        *store.DB
	admins    Admins
	hasher    *auth.Hasher
	policy    *auth.PasswordPolicy
	sessions  *auth.Sessions
	publicURL string
	clock     clock.Clock
	random    clock.Random
}

// Link describes a one-time link without its token: what issuing returns alongside the URL, and what inspecting
// shows the person who holds the token.
type Link struct {
	// ID identifies the link.
	ID uuid.UUID
	// Purpose is what the link is for.
	Purpose Purpose
	// Email is the address the link is for.
	Email string
	// ExpiresAt is when the link stops being usable.
	ExpiresAt time.Time
}

// CompleteLinkInput is what the holder of a link submits to complete it.
type CompleteLinkInput struct {
	// Token is the token from the link's URL fragment.
	Token string
	// DisplayName is the new account's name; it is trimmed of surrounding white space.
	DisplayName string
	// Password is the new account's password; it must satisfy the password policy.
	Password string
	// Client is the client completing the link, which the new session and the sign-in event record.
	Client auth.ClientInfo
}

// Completion is the result of completing a link.
type Completion struct {
	// UserID is the account the link created.
	UserID uuid.UUID
	// Session is the session that signs the user in.
	Session auth.Session
	// Token names Session; it goes into the session cookie and must never be logged or stored.
	Token string
}

// NewLinks returns a Links service built from cfg.
func NewLinks(cfg LinksConfig) *Links {
	return &Links{
		db:        cfg.DB,
		admins:    cfg.Admins,
		hasher:    cfg.Hasher,
		policy:    cfg.Policy,
		sessions:  cfg.Sessions,
		publicURL: cfg.PublicURL,
		clock:     cfg.Clock,
		random:    cfg.Random,
	}
}

// IssueSetupLink issues a setup link for email, which must be a configured administrator without an account, and
// revokes any earlier open setup link for it. The event setup_link_issued is recorded in the same transaction. It
// returns the link and its URL: the public URL, the link page and the token in the fragment. The URL is shown once to
// whoever asked for it and must never be logged or stored. It returns [ErrNotAdministrator] or [ErrAccountExists],
// changing nothing, when the link may not be issued.
func (l *Links) IssueSetupLink(ctx context.Context, email string) (link Link, url string, err error) {
	if !l.admins.IsAdmin(email) {
		return Link{}, "", ErrNotAdministrator
	}

	email = auth.NormalizeEmail(email)

	token, err := clock.NewToken(l.random)
	if err != nil {
		return Link{}, "", fmt.Errorf("issuing a setup link: generating the token: %w", err)
	}

	err = l.db.InTx(ctx, func(tx store.Tx) error {
		now := l.clock.Now()
		link = Link{ID: uuid.NewV7(), Purpose: PurposeSetup, Email: email, ExpiresAt: now.Add(setupLinkLifetime)}

		return l.storeLink(ctx, tx, link, token, now)
	})
	if err != nil {
		return Link{}, "", fmt.Errorf("issuing a setup link: %w", err)
	}

	return link, l.publicURL + linkPath + token, nil
}

// InspectLink describes the open link that token names, or returns [ErrLinkGone].
func (l *Links) InspectLink(ctx context.Context, token string) (Link, error) {
	return l.openLink(ctx, token)
}

// CompleteLink uses the open link that token names: it creates the active account for the link's email with the given
// name and password and signs the user in, setting the time of the last sign-in and recording sign_in_succeeded. All of
// it happens in the transaction that marks the link used, so concurrent completions of one link succeed once and a
// completion does everything or nothing.
//
// It returns [ErrLinkGone] when the link is not open (or another completion won), [ErrInvalidDisplayName] or an error
// matching [auth.ErrWeakPassword] for unacceptable input, [auth.ErrBusy] when the password got no turn to be hashed,
// and [ErrAccountExists] when the email gained an account meanwhile; in all those cases nothing changes.
func (l *Links) CompleteLink(ctx context.Context, input CompleteLinkInput) (Completion, error) {
	// Looked at first, so that only the holder of an open link can make the service hash a password.
	link, err := l.openLink(ctx, input.Token)
	if err != nil {
		return Completion{}, err
	}

	displayName, err := normalizeDisplayName(input.DisplayName)
	if err != nil {
		return Completion{}, err
	}

	if err = l.policy.Check(input.Password); err != nil {
		return Completion{}, fmt.Errorf("checking the password: %w", err)
	}

	// Hashing is slow on purpose, so it is done before the transaction and holds no lock.
	hash, err := l.hasher.Hash(ctx, input.Password)
	if err != nil {
		return Completion{}, fmt.Errorf("hashing the password: %w", err)
	}

	var completion Completion

	err = l.db.InTx(ctx, func(tx store.Tx) error {
		var txErr error

		completion, txErr = l.createAccount(ctx, tx, link, displayName, hash, input.Client)

		return txErr
	})
	if err != nil {
		return Completion{}, fmt.Errorf("completing a setup link: %w", err)
	}

	return completion, nil
}

// storeLink stores link, named by token and issued at now, in tx, in place of any open one for its address, and records
// it. It returns [ErrAccountExists] when the address has an account.
func (l *Links) storeLink(ctx context.Context, tx store.Tx, link Link, token string, now time.Time) error {
	queries := dbq.New(tx)

	if err := queries.LockOneTimeLinkTarget(ctx, string(link.Purpose)+":"+link.Email); err != nil {
		return fmt.Errorf("locking the address: %w", err)
	}

	err := queries.RevokeOpenOneTimeLinksForEmail(ctx, dbq.RevokeOpenOneTimeLinksForEmailParams{
		Purpose: string(link.Purpose), Email: link.Email, RevokedAt: now,
	})
	if err != nil {
		return fmt.Errorf("revoking the open link: %w", err)
	}

	// Asked after revoking: that waits for a completion of the earlier link that is under way, whose account is then
	// seen here.
	if refusal := refuseExistingAccount(ctx, queries, link.Email); refusal != nil {
		return refusal
	}

	err = queries.CreateOneTimeLink(ctx, dbq.CreateOneTimeLinkParams{
		ID:        link.ID,
		Purpose:   string(link.Purpose),
		TokenHash: hashToken(token),
		Email:     link.Email,
		CreatedAt: now,
		ExpiresAt: link.ExpiresAt,
	})
	if err != nil {
		return fmt.Errorf("storing the link: %w", err)
	}

	// The operator issues it, who is no actor.
	err = securitylog.NewRecorder(tx, l.clock).Record(ctx, securitylog.Event{
		Kind:        securitylog.SetupLinkIssued,
		TargetEmail: link.Email,
		Detail:      map[string]string{"link_id": link.ID.String()},
	})
	if err != nil {
		return fmt.Errorf("recording the link: %w", err)
	}

	return nil
}

// openLink returns the link that token names if it is open now, and [ErrLinkGone] otherwise. A setup link is open only
// while its email is a configured administrator, since administrator rights are evaluated afresh each time.
func (l *Links) openLink(ctx context.Context, token string) (Link, error) {
	row, err := dbq.New(l.db).GetOneTimeLinkByTokenHash(ctx, hashToken(token))
	if errors.Is(err, sql.ErrNoRows) {
		return Link{}, ErrLinkGone
	}

	if err != nil {
		return Link{}, fmt.Errorf("looking up the link: %w", err)
	}

	if Purpose(row.Purpose) != PurposeSetup || row.Email == nil || row.UsedAt != nil || row.RevokedAt != nil ||
		!l.clock.Now().Before(row.ExpiresAt) || !l.admins.IsAdmin(*row.Email) {
		return Link{}, ErrLinkGone
	}

	return Link{ID: row.ID, Purpose: PurposeSetup, Email: *row.Email, ExpiresAt: row.ExpiresAt.UTC()}, nil
}

// createAccount claims link in tx and stores what completing it stores: the account, its password, the session and the
// sign-in event.
func (l *Links) createAccount(
	ctx context.Context,
	tx store.Tx,
	link Link,
	displayName, hash string,
	client auth.ClientInfo,
) (Completion, error) {
	queries := dbq.New(tx)
	now := l.clock.Now()

	// The conditional update locks the link's row, so of several transactions claiming one link exactly one succeeds.
	rows, err := queries.MarkOneTimeLinkUsed(ctx, dbq.MarkOneTimeLinkUsedParams{ID: link.ID, UsedAt: now})
	if err != nil {
		return Completion{}, fmt.Errorf("marking the link used: %w", err)
	}

	if rows == 0 {
		return Completion{}, ErrLinkGone
	}

	// The new user's row is this transaction's own from here on, before their password and session refer to it.
	userID, err := createUser(ctx, queries, link.Email, displayName, now)
	if err != nil {
		return Completion{}, err
	}

	err = queries.CreatePasswordCredential(ctx, dbq.CreatePasswordCredentialParams{
		UserID: userID, Hash: hash, UpdatedAt: now,
	})
	if err != nil {
		return Completion{}, fmt.Errorf("storing the password: %w", err)
	}

	_, err = queries.SetUserLastSignIn(ctx, dbq.SetUserLastSignInParams{ID: userID, LastSignInAt: now})
	if err != nil {
		return Completion{}, fmt.Errorf("recording the sign-in time: %w", err)
	}

	session, token, err := l.sessions.CreateIn(ctx, tx, userID, client)
	if err != nil {
		return Completion{}, fmt.Errorf("signing in: %w", err)
	}

	err = securitylog.NewRecorder(tx, l.clock).Record(ctx, securitylog.Event{
		Kind:         securitylog.SignInSucceeded,
		ActorUserID:  userID,
		TargetUserID: userID,
		IP:           client.IP,
		Detail:       map[string]string{"method": "setup_link", "link_id": link.ID.String()},
	})
	if err != nil {
		return Completion{}, fmt.Errorf("recording the sign-in: %w", err)
	}

	return Completion{UserID: userID, Session: session, Token: token}, nil
}

// hashToken returns the SHA-256 of a link token, the only form in which tokens are stored.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))

	return sum[:]
}
