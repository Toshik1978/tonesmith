package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// maxDisplayNameLength is the most characters a display name may have once trimmed.
	maxDisplayNameLength = 80
	// usersEmailKey is the unique index that keeps one account per email, ignoring case.
	usersEmailKey = "users_email_lower_key"
)

// The statuses of an account.
const (
	// StatusActive is an account that may sign in.
	StatusActive = "active"
	// StatusDisabled is an account that an administrator disabled; it cannot sign in.
	StatusDisabled = "disabled"
)

var (
	// ErrAccountExists is returned when an account would be made for an email that already has one.
	ErrAccountExists = errors.New("accounts: an account with this email already exists")
	// ErrInvalidDisplayName is returned for a display name that is empty once trimmed, longer than 80 characters,
	// not valid UTF-8 or contains control characters.
	ErrInvalidDisplayName = errors.New("accounts: invalid display name")
	// ErrUserNotFound is returned for a user ID or an email that names no account.
	ErrUserNotFound = errors.New("accounts: no such user")
)

// User is an account as the rest of the service sees it. Whether the user is an administrator is not part of it: that
// is asked of [Admins] on every request.
type User struct {
	// ID identifies the user.
	ID uuid.UUID
	// Email is the user's address, as it is stored.
	Email string
	// DisplayName is the name the user chose.
	DisplayName string
	// CreatedAt is when the account was made, in UTC.
	CreatedAt time.Time
}

// Users reads the accounts and changes what users may change about their own. It is safe for concurrent use.
type Users struct {
	db    *store.DB
	clock clock.Clock
}

// NewUsers returns a Users service on db; now times the security events of its changes.
func NewUsers(db *store.DB, now clock.Clock) *Users {
	return &Users{db: db, clock: now}
}

// Get returns the account that id names, or [ErrUserNotFound].
func (u *Users) Get(ctx context.Context, id uuid.UUID) (User, error) {
	row, err := dbq.New(u.db).GetUserByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUserNotFound
	}

	if err != nil {
		return User{}, fmt.Errorf("looking up the user: %w", err)
	}

	return userOf(row), nil
}

// ByEmail returns the account of email, in whatever spelling it is given, or [ErrUserNotFound].
func (u *Users) ByEmail(ctx context.Context, email string) (User, error) {
	row, err := dbq.New(u.db).GetUserByEmail(ctx, auth.NormalizeEmail(email))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUserNotFound
	}

	if err != nil {
		return User{}, fmt.Errorf("looking up the user: %w", err)
	}

	return userOf(row), nil
}

// HasPassword reports whether user id has a password, or returns [ErrUserNotFound].
func (u *Users) HasPassword(ctx context.Context, id uuid.UUID) (bool, error) {
	row, err := dbq.New(u.db).GetPasswordChangeAccount(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrUserNotFound
	}

	if err != nil {
		return false, fmt.Errorf("looking up the password: %w", err)
	}

	return row.Hash != nil, nil
}

// SetDisplayName changes the name of user id at their own request from client, records display_name_changed in the
// same transaction and returns the account as now stored. The name is trimmed of surrounding white space, Unicode
// included, and must then have 1 to 80 characters of valid UTF-8 and no control characters ([ErrInvalidDisplayName]
// otherwise). The name the account has already changes and records nothing. It returns [ErrUserNotFound] for an unknown
// id.
func (u *Users) SetDisplayName(ctx context.Context, id uuid.UUID, name string, client auth.ClientInfo) (User, error) {
	displayName, err := normalizeDisplayName(name)
	if err != nil {
		return User{}, err
	}

	var row dbq.User

	err = u.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		// Locked first, so that of two changes at once each is compared with what the other left.
		current, txErr := lockUser(ctx, queries, id)
		if txErr != nil {
			return txErr
		}

		if current.DisplayName == displayName {
			row = current

			return nil
		}

		row, txErr = queries.SetUserDisplayName(ctx, dbq.SetUserDisplayNameParams{ID: id, DisplayName: displayName})
		if txErr != nil {
			return fmt.Errorf("storing the name: %w", txErr)
		}

		return securitylog.NewRecorder(tx, u.clock).Record(ctx, securitylog.Event{
			Kind: securitylog.DisplayNameChanged, ActorUserID: id, TargetUserID: id, IP: client.IP,
		})
	})
	if err != nil {
		return User{}, fmt.Errorf("changing the display name: %w", err)
	}

	return userOf(row), nil
}

// userOf describes a stored user.
func userOf(row dbq.User) User {
	return User{ID: row.ID, Email: row.Email, DisplayName: row.DisplayName, CreatedAt: row.CreatedAt.UTC()}
}

// lockUser returns the account id with its row locked until the transaction of queries ends, or [ErrUserNotFound].
func lockUser(ctx context.Context, queries *dbq.Queries, id uuid.UUID) (dbq.User, error) {
	user, err := queries.LockUser(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return dbq.User{}, ErrUserNotFound
	}

	if err != nil {
		return dbq.User{}, fmt.Errorf("locking the user: %w", err)
	}

	return user, nil
}

// refuseExistingAccount returns [ErrAccountExists] when email has an account.
func refuseExistingAccount(ctx context.Context, queries *dbq.Queries, email string) error {
	count, err := queries.CountUsersByEmail(ctx, email)
	if err != nil {
		return fmt.Errorf("looking up the account: %w", err)
	}

	if count > 0 {
		return ErrAccountExists
	}

	return nil
}

// createUser creates the active account for email, which must be in the spelling of [auth.NormalizeEmail], named
// displayName at now. It returns the new ID, or [ErrAccountExists] when email has an account.
func createUser(
	ctx context.Context,
	queries *dbq.Queries,
	email, displayName string,
	now time.Time,
) (uuid.UUID, error) {
	id := uuid.NewV7()

	err := queries.CreateUser(ctx, dbq.CreateUserParams{
		ID: id, Email: email, DisplayName: displayName, CreatedAt: now,
	})
	if store.IsUniqueViolation(err, usersEmailKey) {
		return uuid.Nil(), ErrAccountExists
	}

	if err != nil {
		return uuid.Nil(), fmt.Errorf("creating the user: %w", err)
	}

	return id, nil
}

// normalizeDisplayName trims name of leading and trailing white space, Unicode included, and checks the result: 1 to
// 80 characters, valid UTF-8, no control characters.
func normalizeDisplayName(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", fmt.Errorf("%w: not valid UTF-8", ErrInvalidDisplayName)
	}

	trimmed := strings.TrimSpace(name)

	switch length := utf8.RuneCountInString(trimmed); {
	case length == 0:
		return "", fmt.Errorf("%w: empty", ErrInvalidDisplayName)
	case length > maxDisplayNameLength:
		return "", fmt.Errorf("%w: longer than %d characters", ErrInvalidDisplayName, maxDisplayNameLength)
	case strings.ContainsFunc(trimmed, unicode.IsControl):
		return "", fmt.Errorf("%w: contains control characters", ErrInvalidDisplayName)
	}

	return trimmed, nil
}
