package accounts_test

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

func TestGetReturnsTheAccountOfAnID(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	users := accounts.NewUsers(store.NewDB(f.pool), f.clock)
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
	users := accounts.NewUsers(store.NewDB(f.pool), f.clock)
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

	_, err := accounts.NewUsers(store.NewDB(f.pool), f.clock).Get(ctx, uuid.NewV7())
	if !errors.Is(err, context.Canceled) || errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("Get = %v, want the database's failure", err)
	}
}

func TestByEmailDoesNotTakeADatabaseFailureForAMissingAccount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := accounts.NewUsers(store.NewDB(f.pool), f.clock).ByEmail(ctx, "bob@example.com")
	if !errors.Is(err, context.Canceled) || errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("ByEmail = %v, want the database's failure", err)
	}
}

func TestSetDisplayNameTrimsAndStoresTheNameOfThatAccountAlone(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	users := accounts.NewUsers(store.NewDB(f.pool), f.clock)
	ctx := context.Background()
	bob := f.member(t, "bob@example.com")
	ada := f.member(t, "ada@example.com")

	got, err := users.SetDisplayName(ctx, bob, " \u00a0Grace Hopper\u3000", auth.ClientInfo{})
	if err != nil || got.ID != bob || got.DisplayName != "Grace Hopper" || got.Email != "bob@example.com" {
		t.Errorf("SetDisplayName = %+v, %v; want bob renamed Grace Hopper", got, err)
	}

	if stored, err := users.Get(ctx, bob); err != nil || stored != got {
		t.Errorf("Get = %+v, %v; want %+v", stored, err, got)
	}

	if other, err := users.Get(ctx, ada); err != nil || other.DisplayName == "Grace Hopper" {
		t.Errorf("Get of the other account = %+v, %v; want it unchanged", other, err)
	}
}

func TestSetDisplayNameRefusesAnInvalidNameAndAnUnknownAccount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	users := accounts.NewUsers(store.NewDB(f.pool), f.clock)
	ctx := context.Background()
	id := f.member(t, "bob@example.com")

	before, err := users.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	for _, name := range []string{"  ", "Grace\aHopper", "Grace\xffHopper"} {
		_, err = users.SetDisplayName(ctx, id, name, auth.ClientInfo{})
		if !errors.Is(err, accounts.ErrInvalidDisplayName) {
			t.Errorf("SetDisplayName(%q) = %v, want accounts.ErrInvalidDisplayName", name, err)
		}
	}

	if after, getErr := users.Get(ctx, id); getErr != nil || after != before {
		t.Errorf("Get = %+v, %v; want the account unchanged", after, getErr)
	}

	_, err = users.SetDisplayName(ctx, uuid.NewV7(), "Grace", auth.ClientInfo{})
	if !errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("SetDisplayName of an unknown ID = %v, want accounts.ErrUserNotFound", err)
	}
}

func TestHasPasswordTellsWhetherAPasswordIsStored(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	users := accounts.NewUsers(store.NewDB(f.pool), f.clock)
	ctx := context.Background()
	id := f.member(t, "bob@example.com")

	if _, err := f.pool.Exec(ctx, "DELETE FROM password_credentials WHERE user_id = $1", id); err != nil {
		t.Fatalf("removing the password: %v", err)
	}

	if has, err := users.HasPassword(ctx, id); err != nil || has {
		t.Errorf("HasPassword without one = %t, %v; want false", has, err)
	}

	_, err := f.pool.Exec(ctx, "INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, 'x', $2)",
		id, issuedAt())
	if err != nil {
		t.Fatalf("storing a password: %v", err)
	}

	if has, err := users.HasPassword(ctx, id); err != nil || !has {
		t.Errorf("HasPassword with one = %t, %v; want true", has, err)
	}

	if _, err := users.HasPassword(ctx, uuid.NewV7()); !errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("HasPassword of an unknown ID = %v, want accounts.ErrUserNotFound", err)
	}
}

// A change of the name is a change of the account, so it is recorded, without either name; giving the name the account
// has already changes and records nothing.
func TestSetDisplayNameRecordsAChangeOfTheName(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	users := accounts.NewUsers(store.NewDB(f.pool), f.clock)
	ctx := context.Background()
	id := f.member(t, "bob@example.com")
	client := auth.ClientInfo{IP: netip.MustParseAddr("198.51.100.9")}

	for _, name := range []string{"Grace Hopper", "Grace Hopper", "  Grace Hopper "} {
		if _, err := users.SetDisplayName(ctx, id, name, client); err != nil {
			t.Fatalf("SetDisplayName(%q): %v", name, err)
		}
	}

	want := []storedEvent{{
		Kind: "display_name_changed", HasActor: true, HasTarget: true, Detail: "{}", OccurredAt: issuedAt(),
	}}
	if got := f.events(t); !slices.Equal(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}

	const theirs = "SELECT count(*) FROM security_events WHERE actor_user_id = $1 AND target_user_id = $1 AND ip = $2"
	if n := f.count(t, theirs, id, client.IP); n != 1 {
		t.Errorf("events by and about the user from the client = %d, want 1", n)
	}
}

// The name and its event are stored together or not at all.
func TestSetDisplayNameKeepsTheNameWhenTheChangeCannotBeRecorded(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	users := accounts.NewUsers(store.NewDB(f.pool), f.clock)
	ctx := context.Background()
	id := f.member(t, "bob@example.com")

	before, err := users.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	f.exec(t, "ALTER TABLE security_events RENAME TO hidden_events")

	if _, err = users.SetDisplayName(ctx, id, "Grace Hopper", auth.ClientInfo{}); err == nil {
		t.Error("SetDisplayName = nil error, want the failure to record")
	}

	if after, getErr := users.Get(ctx, id); getErr != nil || after != before {
		t.Errorf("Get = %+v, %v; want the account unchanged", after, getErr)
	}
}
