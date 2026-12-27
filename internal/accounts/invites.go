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

// IssueInvite issues an invite for email on behalf of the administrator admin, who acts from client, and revokes any
// earlier open invite for the same address. The event invite_issued is recorded in the same transaction. It returns
// the invite and its URL: the public URL, the link page and the token in the fragment. The URL is shown once to the
// administrator and must never be logged or stored. It returns [ErrAccountExists], changing nothing, when email has an
// account. A configured administrator without an account is invited like anybody else.
//
// The caller must have established that admin is a signed-in administrator, and that email is an address.
func (l *Links) IssueInvite(
	ctx context.Context,
	admin uuid.UUID,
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
