package accounts

import (
	"context"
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

// ErrAccountDisabled is returned for a sign-in to an account that an administrator disabled.
var ErrAccountDisabled = errors.New("accounts: the account is disabled")

// ExternalSignInConfig holds what an [ExternalSignIn] service needs.
type ExternalSignInConfig struct {
	// DB is the database.
	DB *store.DB
	// Clock times the accounts and the security events.
	Clock clock.Clock
	// Method names the login in the detail of the sign-in events.
	Method string
}

// ExternalSignIn opens the accounts of an instance whose users sign in outside it, at a login in front of the service.
// It trusts what it is told: the caller has checked who the visitor is and that they may use the instance. It is safe
// for concurrent use.
type ExternalSignIn struct {
	db     *store.DB
	clock  clock.Clock
	method string
}

// ExternalVisit is one request of a visitor whom the login let in.
type ExternalVisit struct {
	// Email is the visitor's address, which names their account whatever its letter case.
	Email string
	// SignedInAt is when the login let them in. All requests of one sign-in have the same time.
	SignedInAt time.Time
	// Client is where the request comes from; its address is recorded.
	Client auth.ClientInfo
}

// NewExternalSignIn returns an ExternalSignIn service built from cfg.
func NewExternalSignIn(cfg ExternalSignInConfig) *ExternalSignIn {
	return &ExternalSignIn{db: cfg.DB, clock: cfg.Clock, method: cfg.Method}
}

// Open returns the account of visit, which it creates when the email has none. The first request of each sign-in
// records the time of the sign-in and sign_in_succeeded; every other one only reads. It returns [ErrAccountDisabled]
// for a disabled account.
func (e *ExternalSignIn) Open(ctx context.Context, visit ExternalVisit) (User, error) {
	row, err := dbq.New(e.db).GetUserByEmail(ctx, visit.Email)
	if errors.Is(err, sql.ErrNoRows) {
		row, err = e.create(ctx, visit)
	}

	switch {
	case err != nil:
		return User{}, fmt.Errorf("opening the account: %w", err)
	case row.Status != StatusActive:
		return User{}, ErrAccountDisabled
	case row.LastSignInAt == nil || row.LastSignInAt.Before(visit.SignedInAt):
		if err = e.db.InTx(ctx, func(tx store.Tx) error { return e.recordIn(ctx, tx, row.ID, visit) }); err != nil {
			return User{}, fmt.Errorf("opening the account: %w", err)
		}
	}

	return userOf(row), nil
}

// create adds the account of visit, or returns the one that another request has added meanwhile.
func (e *ExternalSignIn) create(ctx context.Context, visit ExternalVisit) (dbq.User, error) {
	queries := dbq.New(e.db)

	_, err := createUser(ctx, queries, auth.NormalizeEmail(visit.Email), nameFor("", visit.Email), e.clock.Now())
	if err != nil && !errors.Is(err, ErrAccountExists) {
		return dbq.User{}, err
	}

	row, err := queries.GetUserByEmail(ctx, visit.Email)
	if err != nil {
		return dbq.User{}, fmt.Errorf("looking up the user: %w", err)
	}

	return row, nil
}

// recordIn records the sign-in of visit to the account id in tx, unless another request has recorded it.
func (e *ExternalSignIn) recordIn(ctx context.Context, tx store.Tx, id uuid.UUID, visit ExternalVisit) error {
	rows, err := dbq.New(tx).AdvanceUserLastSignIn(ctx, dbq.AdvanceUserLastSignInParams{
		ID: id, LastSignInAt: visit.SignedInAt,
	})
	if err != nil {
		return fmt.Errorf("recording the sign-in time: %w", err)
	}

	if rows == 0 {
		return nil
	}

	err = securitylog.NewRecorder(tx, e.clock).Record(ctx, securitylog.Event{
		Kind: securitylog.SignInSucceeded, ActorUserID: id, TargetUserID: id, IP: visit.Client.IP,
		Detail: map[string]string{"method": e.method},
	})
	if err != nil {
		return fmt.Errorf("recording the sign-in: %w", err)
	}

	return nil
}
