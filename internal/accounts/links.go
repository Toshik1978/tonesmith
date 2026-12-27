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

// The purposes of the links this package handles.
const (
	// PurposeSetup creates the account of a configured administrator who has none. The operator issues it.
	PurposeSetup Purpose = "setup"
	// PurposeInvite creates the account of a person whom an administrator invited.
	PurposeInvite Purpose = "invite"
	// PurposeReset sets a new password for an existing account. An administrator or the operator issues it.
	PurposeReset Purpose = "reset"
)

const (
	// setupLinkLifetime is how long a setup link stays open.
	setupLinkLifetime = 24 * time.Hour
	// linkPath is the web page that opens a link; the token follows it in the URL fragment, so it never reaches
	// access logs or Referer headers.
	linkPath = "/link#"
)

var (
	// ErrLinkGone is returned for a token that does not name an open link: unknown, expired, used, revoked, or no
	// longer valid (a setup link whose email, or a link whose issuer, has left the administrator list, a reset link of
	// a disabled account). The cases are deliberately indistinguishable.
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
	// InviteTTL is how long an invite stays open after it is issued. Only issuing invites needs it.
	InviteTTL time.Duration
	// ResetTTL is how long a reset link stays open after it is issued. Only issuing reset links needs it.
	ResetTTL time.Duration
	// Clock times issue, expiry and use.
	Clock clock.Clock
	// Random supplies the link tokens.
	Random clock.Random
}

// Links issues, inspects, revokes and completes one-time links. Only the SHA-256 of a token is stored, a new link
// revokes the earlier open one of the same purpose for the same address or user, and completion succeeds at most once
// per link, however many callers race for it. It does not ask who calls: the caller of an operation for administrators
// or for the operator establishes that first. It is safe for concurrent use.
type Links struct {
	db        *store.DB
	admins    Admins
	hasher    *auth.Hasher
	policy    *auth.PasswordPolicy
	sessions  *auth.Sessions
	publicURL string
	inviteTTL time.Duration
	resetTTL  time.Duration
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
	// Email is the address the link is for; for a reset link, the address of the account.
	Email string
	// ExpiresAt is when the link stops being usable.
	ExpiresAt time.Time

	// userID is the account a reset link is for; [uuid.Nil] for the other purposes.
	userID uuid.UUID
}

// CompleteLinkInput is what the holder of a link submits to complete it.
type CompleteLinkInput struct {
	// Token is the token from the link's URL fragment.
	Token string
	// DisplayName is the new account's name; it is trimmed of surrounding white space. A reset link ignores it.
	DisplayName string
	// Password is the new account's password, or the new password of the account that a reset link is for; it must
	// satisfy the password policy.
	Password string
	// Client is the client completing the link, which the new session and the sign-in event record.
	Client auth.ClientInfo
}

// Completion is the result of completing a link.
type Completion struct {
	// UserID is the account the link created, or whose password it set.
	UserID uuid.UUID
	// Started is the sign-in that waits for a code, after a reset link of an account with an authenticator app; nil
	// when the user is signed in. While it is set there is no session: Session and Token are empty.
	Started *auth.StartedSignIn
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
		inviteTTL: cfg.InviteTTL,
		resetTTL:  cfg.ResetTTL,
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

	link, url, err = l.issue(ctx, issueInput{
		purpose: PurposeSetup, email: email, lifetime: setupLinkLifetime, event: securitylog.SetupLinkIssued,
	})
	if err != nil {
		return Link{}, "", fmt.Errorf("issuing a setup link: %w", err)
	}

	return link, url, nil
}

// InspectLink describes the open link that token names, or returns [ErrLinkGone].
func (l *Links) InspectLink(ctx context.Context, token string) (Link, error) {
	return l.openLink(ctx, token)
}

// CompleteLink uses the open link that token names. A setup or invite link creates the active account for the link's
// email with the given name and password, recording invite_used for an invite. A reset link sets the password of its
// account, ends every session of the account and records password_changed; the name is ignored. Either way it then
// signs the user in, setting the time of the last sign-in and recording sign_in_succeeded, except for an account with
// an authenticator app: its reset link signs nobody in but returns [Completion.Started]. All of it happens in the
// transaction that marks the link used, so concurrent completions of one link succeed once and a completion does
// everything or nothing.
//
// While password sign-in is off a reset link and an invite are refused with [auth.ErrPasswordSignInOff], before the
// password is looked at, and stay open: the invitee can join through an identity provider instead. A setup link works
// all the same, as the configured administrator it creates has no other way in; the password is kept for when password
// sign-in is on.
//
// It returns [ErrLinkGone] when the link is not open (or another completion won, or the account of a reset link is
// disabled or gone), [ErrInvalidDisplayName] or an error matching [auth.ErrWeakPassword] for unacceptable input,
// [auth.ErrBusy] when the password got no turn to be hashed, and [ErrAccountExists] when the email of a setup or invite
// link gained an account meanwhile; in all those cases nothing changes.
func (l *Links) CompleteLink(ctx context.Context, input CompleteLinkInput) (Completion, error) {
	// Looked at first, so that only the holder of an open link can make the service hash a password.
	link, err := l.openLink(ctx, input.Token)
	if err != nil {
		return Completion{}, err
	}

	if err = l.requirePasswordFor(ctx, l.db, link.Purpose); err != nil {
		return Completion{}, fmt.Errorf("completing a %s link: %w", link.Purpose, err)
	}

	var displayName string

	if link.Purpose != PurposeReset {
		displayName, err = normalizeDisplayName(input.DisplayName)
		if err != nil {
			return Completion{}, err
		}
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

		if link.Purpose == PurposeReset {
			completion, txErr = l.resetPassword(ctx, tx, link, hash, input.Client)
		} else {
			completion, txErr = l.createAccount(ctx, tx, link, displayName, hash, input.Client)
		}

		return txErr
	})
	if err != nil {
		return Completion{}, fmt.Errorf("completing a %s link: %w", link.Purpose, err)
	}

	return completion, nil
}

// requirePasswordFor returns [auth.ErrPasswordSignInOff] when a link of purpose takes no password now, read in db.
func (l *Links) requirePasswordFor(ctx context.Context, db dbq.DBTX, purpose Purpose) error {
	if purpose == PurposeSetup {
		return nil
	}

	return auth.RequirePasswordSignIn(ctx, db) //nolint:wrapcheck // wrapped by the callers
}

// issueInput is what issuing a link takes.
type issueInput struct {
	purpose Purpose
	// email is the address a setup link or an invite is for, in any spelling; userID is the account a reset link is
	// for.
	email    string
	userID   uuid.UUID
	lifetime time.Duration
	// issuer is who issues the link, and client where they act from; both are zero for the operator, who is no actor.
	issuer Issuer
	client auth.ClientInfo
	// event is the kind of security event that records the issue.
	event securitylog.Kind
}

// issue stores a new link in place of any open one of the same purpose for the same target, records it, and returns it
// with its URL. It returns, changing nothing, [ErrAccountExists] when the address of a setup link or an invite has an
// account, [ErrUserNotFound] when the user of a reset link does not exist, and [auth.ErrNoSession] when the session of
// the issuer has ended.
func (l *Links) issue(ctx context.Context, input issueInput) (Link, string, error) {
	input.email = auth.NormalizeEmail(input.email)

	token, err := clock.NewToken(l.random)
	if err != nil {
		return Link{}, "", fmt.Errorf("generating the token: %w", err)
	}

	var link Link

	err = l.db.InTx(ctx, func(tx store.Tx) error {
		now := l.clock.Now()
		link = Link{
			ID: uuid.NewV7(), Purpose: input.purpose, Email: input.email, ExpiresAt: now.Add(input.lifetime),
			userID: input.userID,
		}

		// What ends the sessions of the issuer also ends their unused links, so none may be stored after it.
		if input.issuer != (Issuer{}) {
			lockErr := auth.LockSession(ctx, tx, input.issuer.UserID, input.issuer.SessionID, now)
			if lockErr != nil {
				return lockErr //nolint:wrapcheck // wrapped by the caller
			}
		}

		return l.storeLink(ctx, tx, &link, token, now, input)
	})
	if err != nil {
		return Link{}, "", fmt.Errorf("storing a new link: %w", err)
	}

	return link, l.publicURL + linkPath + token, nil
}

// takeResetTarget takes the account of a reset link in tx, as [takeUserTarget] does, and returns
// [auth.ErrPasswordSignInOff] while password sign-in is off.
func takeResetTarget(ctx context.Context, tx store.Tx, link *Link, now time.Time) error {
	if err := takeUserTarget(ctx, dbq.New(tx), link, now); err != nil {
		return err
	}

	// Read under the lock of the user, which turning password sign-in off takes too.
	return auth.RequirePasswordSignIn(ctx, tx) //nolint:wrapcheck // wrapped by the caller
}

// storeLink stores link, named by token and issued at now as input says, in tx. For a reset link it fills in the
// address of the account.
func (l *Links) storeLink(
	ctx context.Context,
	tx store.Tx,
	link *Link,
	token string,
	now time.Time,
	input issueInput,
) error {
	queries := dbq.New(tx)

	// The link and its event name the target by the user when there is one, and by the address otherwise.
	var (
		email  *string
		userID *uuid.UUID
	)

	if link.Purpose == PurposeReset {
		if err := takeResetTarget(ctx, tx, link, now); err != nil {
			return err
		}

		userID = &link.userID
	} else {
		if err := takeEmailTarget(ctx, queries, *link, now); err != nil {
			return err
		}

		email = &link.Email
	}

	var issuedBy *uuid.UUID
	if input.issuer != (Issuer{}) {
		issuedBy = &input.issuer.UserID
	}

	err := queries.CreateOneTimeLink(ctx, dbq.CreateOneTimeLinkParams{
		ID:        link.ID,
		Purpose:   string(link.Purpose),
		TokenHash: hashToken(token),
		Email:     email,
		UserID:    userID,
		IssuedBy:  issuedBy,
		CreatedAt: now,
		ExpiresAt: link.ExpiresAt,
	})
	if err != nil {
		return fmt.Errorf("storing the link: %w", err)
	}

	event := securitylog.Event{
		Kind:         input.event,
		ActorUserID:  input.issuer.UserID,
		TargetUserID: link.userID,
		IP:           input.client.IP,
		Detail:       linkDetail(link.ID),
	}
	if email != nil {
		event.TargetEmail = *email
	}

	err = securitylog.NewRecorder(tx, l.clock).Record(ctx, event)
	if err != nil {
		return fmt.Errorf("recording the link: %w", err)
	}

	return nil
}

// takeEmailTarget revokes the open link of link's purpose for its address, in the transaction of queries, and returns
// [ErrAccountExists] when the address has an account.
func takeEmailTarget(ctx context.Context, queries *dbq.Queries, link Link, now time.Time) error {
	// Issuing for one address is serialised, so that of two issues at once the later one ends the earlier one's link.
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
	return refuseExistingAccount(ctx, queries, link.Email)
}

// openLink returns the link that token names if it is open now, and [ErrLinkGone] otherwise.
func (l *Links) openLink(ctx context.Context, token string) (Link, error) {
	row, err := dbq.New(l.db).GetOneTimeLinkByTokenHash(ctx, hashToken(token))
	if errors.Is(err, sql.ErrNoRows) {
		return Link{}, ErrLinkGone
	}

	if err != nil {
		return Link{}, fmt.Errorf("looking up the link: %w", err)
	}

	if row.UsedAt != nil || row.RevokedAt != nil || !l.clock.Now().Before(row.ExpiresAt) {
		return Link{}, ErrLinkGone
	}

	return l.describe(ctx, row)
}

// describe returns the open link stored as row, or [ErrLinkGone] when its target may not use it now.
func (l *Links) describe(ctx context.Context, row dbq.OneTimeLink) (Link, error) {
	link := Link{ID: row.ID, Purpose: Purpose(row.Purpose), ExpiresAt: row.ExpiresAt.UTC()}

	if err := l.requireIssuer(ctx, row.IssuedBy); err != nil {
		return Link{}, err
	}

	switch {
	case link.Purpose == PurposeReset && row.UserID != nil:
		user, err := activeAccount(dbq.New(l.db).GetUserByID(ctx, *row.UserID))
		if err != nil {
			return Link{}, err
		}

		link.Email, link.userID = user.Email, user.ID
	case row.Email != nil && l.valid(link.Purpose, *row.Email):
		link.Email = *row.Email
	default:
		return Link{}, ErrLinkGone
	}

	return link, nil
}

// requireIssuer returns [ErrLinkGone] when the user id, who issued a link, is no longer an administrator. Disabling or
// deleting them ends their links; that they left the configured list only shows here. The operator has no id.
func (l *Links) requireIssuer(ctx context.Context, id *uuid.UUID) error {
	if id == nil {
		return nil
	}

	issuer, err := activeAccount(dbq.New(l.db).GetUserByID(ctx, *id))
	if err != nil {
		return err
	}

	if !l.admins.IsAdmin(issuer.Email) {
		return ErrLinkGone
	}

	return nil
}

// valid reports whether an open link of purpose for the address email may still be used. A setup link may only while
// its address is a configured administrator, since administrator rights are evaluated afresh each time.
func (l *Links) valid(purpose Purpose, email string) bool {
	switch purpose {
	case PurposeSetup:
		return l.admins.IsAdmin(email)
	case PurposeInvite:
		return true
	case PurposeReset:
		// A reset link is for a user, never for an address: one found here is refused like any unknown purpose.
	}

	return false
}

// createAccount claims link in tx and stores what completing it with a password stores: the account, its password, the
// session and the events.
func (l *Links) createAccount(
	ctx context.Context,
	tx store.Tx,
	link Link,
	displayName, hash string,
	client auth.ClientInfo,
) (Completion, error) {
	// The account has no row yet that turning password sign-in off could lock, so both take this lock, and the setting
	// is read after it.
	if err := dbq.New(tx).SharePasswordSignInSwitch(ctx); err != nil {
		return Completion{}, fmt.Errorf("locking the password sign-in switch: %w", err)
	}

	if err := l.requirePasswordFor(ctx, tx, link.Purpose); err != nil {
		return Completion{}, err
	}

	userID, err := l.claimAccount(ctx, tx, link, displayName, client)
	if err != nil {
		return Completion{}, err
	}

	err = dbq.New(tx).CreatePasswordCredential(ctx, dbq.CreatePasswordCredentialParams{
		UserID: userID, Hash: hash, UpdatedAt: l.clock.Now(),
	})
	if err != nil {
		return Completion{}, fmt.Errorf("storing the password: %w", err)
	}

	return l.signIn(ctx, tx, link, userID, client)
}

// claimAccount marks link, a setup link or an invite, used in tx and creates the account of its address with
// displayName, recording invite_used for an invite. It is what every way of completing such a link shares.
func (l *Links) claimAccount(
	ctx context.Context,
	tx store.Tx,
	link Link,
	displayName string,
	client auth.ClientInfo,
) (uuid.UUID, error) {
	queries := dbq.New(tx)
	now := l.clock.Now()

	if err := claimLink(ctx, queries, link.ID, now); err != nil {
		return uuid.Nil(), err
	}

	// The new user's row is this transaction's own from here on, before anything refers to it.
	userID, err := createUser(ctx, queries, link.Email, displayName, now)
	if err != nil {
		return uuid.Nil(), err
	}

	if link.Purpose == PurposeInvite {
		err = l.recordInviteUsed(ctx, tx, link.ID, userID, client)
		if err != nil {
			return uuid.Nil(), err
		}
	}

	return userID, nil
}

// signIn signs in userID, who completed link: it records the time of the sign-in, creates the session and records
// sign_in_succeeded, all in tx.
func (l *Links) signIn(
	ctx context.Context,
	tx store.Tx,
	link Link,
	userID uuid.UUID,
	client auth.ClientInfo,
) (Completion, error) {
	_, err := dbq.New(tx).SetUserLastSignIn(ctx, dbq.SetUserLastSignInParams{ID: userID, LastSignInAt: l.clock.Now()})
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
		Detail:       map[string]string{"method": string(link.Purpose) + "_link", "link_id": link.ID.String()},
	})
	if err != nil {
		return Completion{}, fmt.Errorf("recording the sign-in: %w", err)
	}

	return Completion{UserID: userID, Session: session, Token: token}, nil
}

// claimLink marks the open link id used at now, in the transaction of queries, or returns [ErrLinkGone].
func claimLink(ctx context.Context, queries *dbq.Queries, id uuid.UUID, now time.Time) error {
	// The conditional update locks the link's row, so of several transactions claiming one link exactly one succeeds.
	rows, err := queries.MarkOneTimeLinkUsed(ctx, dbq.MarkOneTimeLinkUsedParams{ID: id, UsedAt: now})
	if err != nil {
		return fmt.Errorf("marking the link used: %w", err)
	}

	if rows == 0 {
		return ErrLinkGone
	}

	return nil
}

// linkDetail is the detail of a security event about a link: its ID, never its token.
func linkDetail(id uuid.UUID) map[string]string {
	return map[string]string{"link_id": id.String()}
}

// hashToken returns the SHA-256 of a link token, the only form in which tokens are stored.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))

	return sum[:]
}
