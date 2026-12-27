package accounts_test

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

func TestGetReturnsTheAccountOfAnID(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	users := accounts.NewUsers(store.NewDB(f.pool))
	ctx := context.Background()
	id := uuid.NewV7()

	err := f.queries.CreateUser(ctx, dbq.CreateUserParams{
		ID: id, Email: "bob@example.com", DisplayName: goodName, CreatedAt: issuedAt(),
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	got, err := users.Get(ctx, id)
	want := accounts.User{ID: id, Email: "bob@example.com", DisplayName: goodName, CreatedAt: issuedAt()}
	if err != nil || got != want {
		t.Errorf("Get = %+v, %v; want the account of bob@example.com", got, err)
	}

	if got, err = users.Get(ctx, uuid.NewV7()); !errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("Get of an unknown ID = %+v, %v; want accounts.ErrUserNotFound", got, err)
	}
}

func TestByEmailFindsTheAccountOfAnAddressInAnySpelling(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	users := accounts.NewUsers(store.NewDB(f.pool))
	ctx := context.Background()
	id := f.member(t, "bob@example.com")

	got, err := users.ByEmail(ctx, " Bob@Example.COM ")
	if err != nil || got.ID != id || got.Email != "bob@example.com" {
		t.Errorf("ByEmail = %+v, %v; want the account of bob@example.com", got, err)
	}

	if got, err = users.ByEmail(ctx, "nobody@example.com"); !errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("ByEmail of an unknown address = %+v, %v; want accounts.ErrUserNotFound", got, err)
	}
}

// A database that fails says nothing about the account.
func TestGetDoesNotTakeADatabaseFailureForAMissingAccount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := accounts.NewUsers(store.NewDB(f.pool)).Get(ctx, uuid.NewV7())
	if !errors.Is(err, context.Canceled) || errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("Get = %v, want the database's failure", err)
	}
}

func TestByEmailDoesNotTakeADatabaseFailureForAMissingAccount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := accounts.NewUsers(store.NewDB(f.pool)).ByEmail(ctx, "bob@example.com")
	if !errors.Is(err, context.Canceled) || errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("ByEmail = %v, want the database's failure", err)
	}
}
