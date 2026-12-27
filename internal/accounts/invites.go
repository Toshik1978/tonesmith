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

// ErrInviteNotFound is returned when revoking something that is not an open invite: an unknown ID, an invite that was
// used, revoked or has expired, or a link of another purpose.
var ErrInviteNotFound = errors.New("accounts: no such open invite")

// Invite is a pending invite, without its token.
type Invite struct {
	// ID identifies the invite, for example to revoke it.
	ID uuid.UUID
	// Email is the address that was invited.
	Email string
	// CreatedAt is when the invite was issued, in UTC.
	CreatedAt time.Time
	// ExpiresAt is when the invite stops being usable, in UTC.
	ExpiresAt time.Time
}

// Issuer is the administrator who issues a link, and the session they do it from.
type Issuer struct {
	UserID, SessionID uuid.UUID
}

// IssueInvite issues an invite for email on behalf of the administrator admin, who acts from client, and revokes any
// earlier open invite for the same address. The event invite_issued is recorded in the same transaction. It returns
// the invite and its URL: the public URL, the link page and the token in the fragment. The URL is shown once to the
// administrator and must never be logged or stored. It returns [ErrAccountExists], changing nothing, when email has an
// account, and [auth.ErrNoSession] when the session of admin has ended. A configured administrator without an account
// is invited like anybody else.
//
// The caller must have established that admin is a signed-in administrator, and that email is an address.
func (l *Links) IssueInvite(
	ctx context.Context,
	admin Issuer,
	email string,
	client auth.ClientInfo,
) (link Link, url string, err error) {
	link, url, err = l.issue(ctx, issueInput{
		purpose: PurposeInvite, email: email, lifetime: l.inviteTTL, issuer: admin, client: client,
		event: securitylog.InviteIssued,
	})
	if err != nil {
		return Link{}, "", fmt.Errorf("issuing an invite: %w", err)
	}

	return link, url, nil
}

// RevokeInvite revokes the open invite id on behalf of the administrator admin, who acts from client, and records
// invite_revoked, in one transaction. It returns [ErrInviteNotFound] when id names no open invite, also when another
// revocation or the completion of the invite came first.
//
// The caller must have established that admin is a signed-in administrator.
func (l *Links) RevokeInvite(ctx context.Context, admin, id uuid.UUID, client auth.ClientInfo) error {
	err := l.db.InTx(ctx, func(tx store.Tx) error {
		email, err := dbq.New(tx).RevokeOpenInvite(ctx, dbq.RevokeOpenInviteParams{ID: id, RevokedAt: l.clock.Now()})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInviteNotFound
		}

		if err != nil {
			return fmt.Errorf("revoking the link: %w", err)
		}

		err = securitylog.NewRecorder(tx, l.clock).Record(ctx, securitylog.Event{
			Kind:        securitylog.InviteRevoked,
			ActorUserID: admin,
			TargetEmail: email,
			IP:          client.IP,
			Detail:      linkDetail(id),
		})
		if err != nil {
			return fmt.Errorf("recording the revocation: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("revoking an invite: %w", err)
	}

	return nil
}

// ListInvites returns the pending invites, which are the open ones, oldest first. The caller must have established
// that the one who asks is an administrator.
func (l *Links) ListInvites(ctx context.Context) ([]Invite, error) {
	rows, err := dbq.New(l.db).ListOpenInvites(ctx, l.clock.Now())
	if err != nil {
		return nil, fmt.Errorf("listing the open invites: %w", err)
	}

	invites := make([]Invite, len(rows))
	for i, row := range rows {
		invites[i] = Invite{
			ID: row.ID, Email: row.Email, CreatedAt: row.CreatedAt.UTC(), ExpiresAt: row.ExpiresAt.UTC(),
		}
	}

	return invites, nil
}

// OpenInvite describes the open invite that token names, and returns [ErrLinkGone] for any other token, also that of
// another kind of link. An invitee who joins through an identity provider proves the invite by its token, as one who
// sets a password does: the invite's ID reaches logs and lists, so it proves nothing.
func (l *Links) OpenInvite(ctx context.Context, token string) (Link, error) {
	link, err := l.openLink(ctx, token)
	if err != nil {
		return Link{}, err
	}

	if link.Purpose != PurposeInvite {
		return Link{}, ErrLinkGone
	}

	return link, nil
}

// CreateInvitedAccountIn completes the invite id in tx for an invitee who joins through an identity provider instead of
// setting a password: it uses the invite up, creates the active account for the invited address and records
// invite_used from client. The account is named name, the name the provider reports, when that can be a display name,
// and otherwise after the local part of the address. It has no way to sign in yet: the caller adds one, and signs the
// user in, in tx. It returns [ErrLinkGone] when the invite is not open, also when another completion came first, and
// [ErrAccountExists] when the address has an account meanwhile.
func (l *Links) CreateInvitedAccountIn(
	ctx context.Context,
	tx store.Tx,
	id uuid.UUID,
	name string,
	client auth.ClientInfo,
) (uuid.UUID, error) {
	email, err := dbq.New(tx).GetInviteEmail(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil(), ErrLinkGone
	}

	if err != nil {
		return uuid.Nil(), fmt.Errorf("looking up the invite: %w", err)
	}

	link := Link{ID: id, Purpose: PurposeInvite, Email: email}

	return l.claimAccount(ctx, tx, link, invitedName(name, email), client)
}

// recordInviteUsed records, in tx, that userID's account was made from the invite linkID. The new user is actor and
// target. They have an account now, so the event names them by ID: an address stored in it would outlive the account.
func (l *Links) recordInviteUsed(
	ctx context.Context,
	tx store.Tx,
	linkID, userID uuid.UUID,
	client auth.ClientInfo,
) error {
	err := securitylog.NewRecorder(tx, l.clock).Record(ctx, securitylog.Event{
		Kind:         securitylog.InviteUsed,
		ActorUserID:  userID,
		TargetUserID: userID,
		IP:           client.IP,
		Detail:       linkDetail(linkID),
	})
	if err != nil {
		return fmt.Errorf("recording the invite use: %w", err)
	}

	return nil
}
