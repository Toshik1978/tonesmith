package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// ErrLastAdministrator is returned when disabling or deleting an account would leave no configured administrator with
// an active account.
var ErrLastAdministrator = errors.New("accounts: the instance must keep an active administrator")

// ErrOwnAccount is returned when an administrator asks to disable, enable or delete their own account among the others,
// or for a reset link of their own: that would skip the confirmation that these ask for in one's own account, or undo
// that another administrator is disabling theirs.
var ErrOwnAccount = errors.New("accounts: administrators cannot do this to their own account")

// Account is a user with what an administrator is shown about them: data of the account, nothing the user owns.
type Account struct {
	User

	// Status is [StatusActive] or [StatusDisabled].
	Status string
	// LastSignInAt is when the user last signed in, in UTC; nil when they never have.
	LastSignInAt *time.Time
	// ResetLinkExpiresAt is when the open reset link of the account ends, in UTC; nil when there is none.
	ResetLinkExpiresAt *time.Time
}

// UserAdminConfig holds what a [UserAdmin] service needs.
type UserAdminConfig struct {
	// DB is the database; each change runs in one transaction on it.
	DB *store.DB
	// Admins decides which accounts are administrators, of whom one must stay active.
	Admins Admins
	// Clock times the security events.
	Clock clock.Clock
}

// UserAdmin carries out what an administrator does to accounts: list them, disable, enable and delete one, and end its
// sessions. Each change and its security event are stored in one transaction, which locks the account before anything
// that belongs to it. It does not ask who calls: that actor is a signed-in administrator is established by the caller.
// It is safe for concurrent use.
type UserAdmin struct {
	db     *store.DB
	admins Admins
	clock  clock.Clock
}

// NewUserAdmin returns a UserAdmin service built from cfg.
func NewUserAdmin(cfg UserAdminConfig) *UserAdmin {
	return &UserAdmin{db: cfg.DB, admins: cfg.Admins, clock: cfg.Clock}
}

// List returns every account, disabled ones included, oldest first.
func (a *UserAdmin) List(ctx context.Context) ([]Account, error) {
	rows, err := dbq.New(a.db).ListUsers(ctx, a.clock.Now())
	if err != nil {
		return nil, fmt.Errorf("listing the users: %w", err)
	}

	list := make([]Account, len(rows))
	for i, row := range rows {
		list[i] = Account{
			User: userOf(row.User), Status: row.User.Status,
			LastSignInAt: utc(row.User.LastSignInAt), ResetLinkExpiresAt: utc(row.ResetLinkExpiresAt),
		}
	}

	return list, nil
}

// utc returns t in UTC, or nil for nil.
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}

	return new(t.UTC())
}

// Disable disables the account id on behalf of the administrator actor, who acts from client, and records
// user_disabled. In the same transaction every session of the user ends, and their open reset link and the links they
// issued are revoked, so none works again when the account is enabled; an administrator may disable an account because
// one of them leaked.
// Disabling a disabled account changes and records nothing. It returns [ErrOwnAccount] when actor is id,
// [ErrUserNotFound] for an unknown user and [ErrLastAdministrator] for the last active administrator.
func (a *UserAdmin) Disable(ctx context.Context, actor, id uuid.UUID, client auth.ClientInfo) error {
	if actor == id {
		return ErrOwnAccount
	}

	err := a.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		user, txErr := lockForRemoval(ctx, queries, a.admins, id)
		if txErr != nil || user.Status == StatusDisabled {
			return txErr
		}

		txErr = queries.SetUserStatus(ctx, dbq.SetUserStatusParams{ID: id, Status: StatusDisabled})
		if txErr != nil {
			return fmt.Errorf("storing the status: %w", txErr)
		}

		if txErr = queries.DeleteSessionsForUser(ctx, id); txErr != nil {
			return fmt.Errorf("ending the sessions: %w", txErr)
		}

		txErr = queries.RevokeUnusedLinksOf(ctx, dbq.RevokeUnusedLinksOfParams{UserID: id, RevokedAt: a.clock.Now()})
		if txErr != nil {
			return fmt.Errorf("revoking the links: %w", txErr)
		}

		return a.record(ctx, tx, securitylog.UserDisabled, actor, id, client)
	})
	if err != nil {
		return fmt.Errorf("disabling a user: %w", err)
	}

	return nil
}

// Enable enables the disabled account id on behalf of the administrator actor, who acts from client, and records
// user_enabled. Enabling an active account changes and records nothing. It returns [ErrOwnAccount] when actor is id, so
// that a request under way cannot undo that they are being disabled, and [ErrUserNotFound] for an unknown user.
func (a *UserAdmin) Enable(ctx context.Context, actor, id uuid.UUID, client auth.ClientInfo) error {
	if actor == id {
		return ErrOwnAccount
	}

	err := a.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		user, txErr := lockUser(ctx, queries, id)
		if txErr != nil || user.Status == StatusActive {
			return txErr
		}

		txErr = queries.SetUserStatus(ctx, dbq.SetUserStatusParams{ID: id, Status: StatusActive})
		if txErr != nil {
			return fmt.Errorf("storing the status: %w", txErr)
		}

		return a.record(ctx, tx, securitylog.UserEnabled, actor, id, client)
	})
	if err != nil {
		return fmt.Errorf("enabling a user: %w", err)
	}

	return nil
}

// EndSessions ends every session of the account id, and the unused links issued from them, on behalf of the
// administrator actor, who acts from client, and records sessions_ended. It returns [ErrUserNotFound] for an unknown
// user.
func (a *UserAdmin) EndSessions(ctx context.Context, actor, id uuid.UUID, client auth.ClientInfo) error {
	err := a.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		if _, txErr := lockUser(ctx, queries, id); txErr != nil {
			return txErr
		}

		if txErr := queries.DeleteSessionsForUser(ctx, id); txErr != nil {
			return fmt.Errorf("ending the sessions: %w", txErr)
		}

		txErr := queries.RevokeUnusedLinksIssuedBy(ctx, dbq.RevokeUnusedLinksIssuedByParams{
			IssuedBy: id, RevokedAt: a.clock.Now(),
		})
		if txErr != nil {
			return fmt.Errorf("revoking the links they issued: %w", txErr)
		}

		return a.record(ctx, tx, securitylog.SessionsEnded, actor, id, client)
	})
	if err != nil {
		return fmt.Errorf("ending a user's sessions: %w", err)
	}

	return nil
}

// Delete deletes the account id, with everything that belongs to the person, on behalf of the administrator actor, who
// acts from client, and records user_deleted. It returns [ErrOwnAccount] when actor is id, [ErrUserNotFound] for an
// unknown user and [ErrLastAdministrator] for the last active administrator.
func (a *UserAdmin) Delete(ctx context.Context, actor, id uuid.UUID, client auth.ClientInfo) error {
	if actor == id {
		return ErrOwnAccount
	}

	err := a.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		user, txErr := lockForRemoval(ctx, queries, a.admins, id)
		if txErr != nil {
			return txErr
		}

		txErr = securitylog.NewRecorder(tx, a.clock).Record(ctx, securitylog.Event{
			Kind: securitylog.UserDeleted, ActorUserID: actor, TargetUserID: id, IP: client.IP,
		})
		if txErr != nil {
			return fmt.Errorf("recording the deletion: %w", txErr)
		}

		return deleteAccount(ctx, queries, user)
	})
	if err != nil {
		return fmt.Errorf("deleting a user: %w", err)
	}

	return nil
}

// record stores, in tx, the security event kind of what actor did to the account target from client.
func (a *UserAdmin) record(
	ctx context.Context,
	tx store.Tx,
	kind securitylog.Kind,
	actor, target uuid.UUID,
	client auth.ClientInfo,
) error {
	err := securitylog.NewRecorder(tx, a.clock).Record(ctx, securitylog.Event{
		Kind: kind, ActorUserID: actor, TargetUserID: target, IP: client.IP,
	})
	if err != nil {
		return fmt.Errorf("recording the %s event: %w", kind, err)
	}

	return nil
}

// lockForRemoval locks the account id, which is about to be disabled or deleted, and returns it. It returns
// [ErrLastAdministrator] when it is the only one of admins with an active account.
//
// For an administrator, the rows of all administrators are locked first and the decision is taken on them: of two
// changes that remove different administrators, the later waits for the earlier and sees what it left.
func lockForRemoval(ctx context.Context, queries *dbq.Queries, admins Admins, id uuid.UUID) (dbq.User, error) {
	user, err := queries.GetUserByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return dbq.User{}, ErrUserNotFound
	}

	if err != nil {
		return dbq.User{}, fmt.Errorf("looking up the user: %w", err)
	}

	// An address never changes, so what it says before the row is locked still holds afterwards.
	if admins.IsAdmin(user.Email) {
		rows, err := queries.LockUsersByEmails(ctx, admins.emails)
		if err != nil {
			return dbq.User{}, fmt.Errorf("locking the administrators: %w", err)
		}

		active := slices.DeleteFunc(rows, func(row dbq.LockUsersByEmailsRow) bool { return row.Status != StatusActive })
		if len(active) == 1 && active[0].ID == id {
			return dbq.User{}, ErrLastAdministrator
		}
	}

	return lockUser(ctx, queries, id)
}

// deleteAccount deletes user, whose row the transaction of queries has locked, with everything that belongs to the
// person: what refers to the account goes with its row, and what names them by their address is removed here. Security
// events stay, without the account and the address.
func deleteAccount(ctx context.Context, queries *dbq.Queries, user dbq.User) error {
	// The sessions first: the deletion of the row would take the links before them.
	if err := queries.DeleteSessionsForUser(ctx, user.ID); err != nil {
		return fmt.Errorf("ending the sessions: %w", err)
	}

	// The links next: an action on one that is under way is waited for, and its event is then there to be emptied.
	if err := queries.DeleteOneTimeLinksForEmail(ctx, user.Email); err != nil {
		return fmt.Errorf("removing the links: %w", err)
	}

	bucket := auth.AccountBucket(user.Email)
	if err := queries.DeleteAuthThrottle(ctx, bucket); err != nil {
		return fmt.Errorf("removing the failed sign-ins: %w", err)
	}

	if err := queries.DeleteRecordedRefusal(ctx, bucket); err != nil {
		return fmt.Errorf("removing the recorded refusals: %w", err)
	}

	if err := queries.ForgetTargetEmail(ctx, user.Email); err != nil {
		return fmt.Errorf("emptying the address in the security events: %w", err)
	}

	if err := queries.DeleteUser(ctx, user.ID); err != nil {
		return fmt.Errorf("deleting the user: %w", err)
	}

	return nil
}
