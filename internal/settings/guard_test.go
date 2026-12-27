package settings_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// Guards and effects run in the transaction of the change they belong to (001/FR-046).

// guardLog is what the test guards saw of the changes they checked.
type guardLog struct {
	changes []settings.Change
	// titles is the instance ui.title that each check read in the transaction it was given, "" when none is stored.
	titles []string
}

// errEastRefused is the refusal of the test guard of ui.region, which refuses the region east.
var errEastRefused = errors.New("the east is refused")

// errDefaultTitle is the refusal of the test guard of ui.title, which refuses its default.
var errDefaultTitle = errors.New("the default title is refused")

// guardedService returns a service on the fixture's database whose instance settings ui.region and ui.title are
// guarded: the region east and the default title are refused. Every check is logged.
func (f *serviceFixture) guardedService(t *testing.T) (*settings.Service, *guardLog) {
	t.Helper()

	log := &guardLog{}
	check := func(refuse func(any) bool, refusal error) func(context.Context, pgx.Tx, settings.Change) error {
		return func(ctx context.Context, tx pgx.Tx, change settings.Change) error {
			var title string

			err := tx.QueryRow(ctx, `SELECT coalesce((SELECT value #>> '{}' FROM settings
				WHERE scope = 'instance' AND key = 'ui.title'), '')`).Scan(&title)
			if err != nil {
				return fmt.Errorf("reading the title: %w", err)
			}

			log.changes, log.titles = append(log.changes, change), append(log.titles, title)

			if refuse(change.Value) {
				return refusal
			}

			return nil
		}
	}

	service := settings.NewService(settings.Config{
		DB:       store.NewDB(f.pool),
		Registry: serviceRegistry(t),
		Keyring:  f.keyring,
		Clock:    f.clock,
		Guards: []settings.Guard{
			{
				Scope: settings.ScopeInstance, Key: "ui.region",
				Check: check(func(v any) bool { return v == "east" }, errEastRefused),
			},
			{
				Scope: settings.ScopeInstance, Key: "ui.title",
				Check: check(func(v any) bool { return v == "Apply" }, errDefaultTitle),
			},
		},
	})

	return service, log
}

func TestAGuardChecksEachChangeOfItsSettingWithTheValueInEffectAfterIt(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	service, log := f.guardedService(t)
	ctx := context.Background()

	put(t, service, f.admin, settings.ScopeInstance, "ui.region", `"west"`)

	if err := service.Delete(ctx, f.admin, settings.ScopeInstance, "ui.region"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Settings without a guard, and settings of the same key in another scope, are not checked.
	put(t, service, f.admin, settings.ScopeInstance, "ui.hook", `"`+hookValue+`"`)
	put(t, service, f.ada, settings.ScopeUser, "ui.title", `"Apply"`)

	// Removing a value checks the default it brings back.
	want := []settings.Change{
		{Actor: f.admin, Scope: settings.ScopeInstance, Key: "ui.region", Value: "west"},
		{Actor: f.admin, Scope: settings.ScopeInstance, Key: "ui.region", Value: "north"},
	}
	if !slices.Equal(log.changes, want) {
		t.Errorf("checked changes = %+v, want %+v", log.changes, want)
	}
}

func TestAChangeAGuardRefusesStoresAndRecordsNothing(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	service, _ := f.guardedService(t)
	ctx := context.Background()

	put(t, service, f.admin, settings.ScopeInstance, "ui.region", `"west"`)
	put(t, service, f.admin, settings.ScopeInstance, "ui.title", `"Hello"`)

	eventsBefore := len(f.events(t))

	if _, err := service.Put(ctx, f.admin, settings.ScopeInstance, "ui.region", json.RawMessage(`"east"`)); !errors.Is(
		err, errEastRefused,
	) {
		t.Errorf("Put of the region east = %v, want the guard's refusal", err)
	}

	if err := service.Delete(ctx, f.admin, settings.ScopeInstance, "ui.title"); !errors.Is(err, errDefaultTitle) {
		t.Errorf("Delete bringing back the default title = %v, want the guard's refusal", err)
	}

	err := f.inTransaction(t, func(tx pgx.Tx) error {
		_, putErr := service.PutIn(ctx, tx, f.admin, settings.ScopeInstance, "ui.region", json.RawMessage(`"east"`))
		if !errors.Is(putErr, errEastRefused) {
			t.Errorf("PutIn of the region east = %v, want the guard's refusal", putErr)
		}

		delErr := service.DeleteIn(ctx, tx, f.admin, settings.ScopeInstance, "ui.title")
		if !errors.Is(delErr, errDefaultTitle) {
			t.Errorf("DeleteIn bringing back the default title = %v, want the guard's refusal", delErr)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("transaction: %v", err)
	}

	if region := get(t, service, f.admin, settings.ScopeInstance, "ui.region"); region.Value != "west" {
		t.Errorf("ui.region = %v after the refusals, want west", region.Value)
	}

	if title := get(t, service, f.admin, settings.ScopeInstance, "ui.title"); title.Value != "Hello" {
		t.Errorf("ui.title = %v after the refusals, want Hello", title.Value)
	}

	if n := len(f.events(t)); n != eventsBefore {
		t.Errorf("%d events recorded by refused changes, want none", n-eventsBefore)
	}
}

func TestAGuardChecksInTheTransactionOfTheChange(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	service, log := f.guardedService(t)
	ctx := context.Background()
	rollback := errors.New("roll back")

	// The caller's transaction stores a title first: a guard that runs in it sees that title, not yet committed.
	err := f.inTransaction(t, func(tx pgx.Tx) error {
		_, putErr := service.PutIn(ctx, tx, f.admin, settings.ScopeInstance, "ui.title", json.RawMessage(`"Draft"`))
		if putErr != nil {
			t.Fatalf("PutIn of the title: %v", putErr)
		}

		_, putErr = service.PutIn(ctx, tx, f.admin, settings.ScopeInstance, "ui.region", json.RawMessage(`"west"`))
		if putErr != nil {
			t.Fatalf("PutIn of the region: %v", putErr)
		}

		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction = %v, want the rollback", err)
	}

	// The title's own check ran before the title was stored; the region's ran after it, in the same transaction.
	if want := []string{"", "Draft"}; !slices.Equal(log.titles, want) {
		t.Errorf("titles the checks read = %q, want %q", log.titles, want)
	}
}

// errEffectFailed is the failure of the test effect of ui.title, which fails for the title "Broken".
var errEffectFailed = errors.New("the effect failed")

// followedService returns a service on the fixture's database whose instance settings ui.region and ui.title have the
// effect follow, and whose region east is refused by a guard.
func (f *serviceFixture) followedService(
	t *testing.T,
	follow func(context.Context, store.Tx, settings.Change) error,
) *settings.Service {
	t.Helper()

	return settings.NewService(settings.Config{
		DB: store.NewDB(f.pool), Registry: serviceRegistry(t), Keyring: f.keyring, Clock: f.clock,
		Guards: []settings.Guard{{
			Scope: settings.ScopeInstance, Key: "ui.region",
			Check: func(_ context.Context, _ store.Tx, change settings.Change) error {
				if change.Value == "east" {
					return errEastRefused
				}

				return nil
			},
		}},
		Effects: []settings.Effect{
			{Scope: settings.ScopeInstance, Key: "ui.region", Follow: follow},
			{Scope: settings.ScopeInstance, Key: "ui.title", Follow: follow},
		},
	})
}

// TestAnEffectFollowsEachStoredChangeOfItsSetting proves that an effect sees each change of its setting once it is
// stored, in the transaction of the change: not a removal of nothing, not a change a guard refused, and its failure
// stores nothing.
func TestAnEffectFollowsEachStoredChangeOfItsSetting(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	var (
		changes []settings.Change
		stored  []string
	)

	follow := func(ctx context.Context, tx store.Tx, change settings.Change) error {
		var value string

		err := tx.QueryRow(ctx, `SELECT coalesce((SELECT value #>> '{}' FROM settings
			WHERE scope = 'instance' AND key = $1), '')`, change.Key).Scan(&value)
		if err != nil {
			return fmt.Errorf("reading the value: %w", err)
		}

		changes, stored = append(changes, change), append(stored, value)

		if change.Value == "Broken" {
			return errEffectFailed
		}

		return nil
	}

	service := f.followedService(t, follow)

	put(t, service, f.admin, settings.ScopeInstance, "ui.region", `"west"`)

	if _, err := service.Put(ctx, f.admin, settings.ScopeInstance, "ui.region", json.RawMessage(`"east"`)); !errors.Is(
		err, errEastRefused,
	) {
		t.Errorf("Put of the region east = %v, want the guard's refusal", err)
	}

	for range 2 {
		if err := service.Delete(ctx, f.admin, settings.ScopeInstance, "ui.region"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
	}

	put(t, service, f.ada, settings.ScopeUser, "ui.title", `"Apply"`)

	if _, err := service.Put(ctx, f.admin, settings.ScopeInstance, "ui.title", json.RawMessage(`"Broken"`)); !errors.Is(
		err, errEffectFailed,
	) {
		t.Errorf("Put of a title whose effect fails = %v, want its failure", err)
	}

	if title := get(t, service, f.admin, settings.ScopeInstance, "ui.title"); title.Set {
		t.Errorf("ui.title = %v after its effect failed, want nothing stored", title.Value)
	}

	// The put and the one removal of ui.region only: the event of the failed change went with it.
	f.requireEventCount(t, 2)

	want := []settings.Change{
		{Actor: f.admin, Scope: settings.ScopeInstance, Key: "ui.region", Value: "west"},
		{Actor: f.admin, Scope: settings.ScopeInstance, Key: "ui.region", Value: "north"},
		{Actor: f.admin, Scope: settings.ScopeInstance, Key: "ui.title", Value: "Broken"},
	}
	if !slices.Equal(changes, want) {
		t.Errorf("followed changes = %+v, want %+v", changes, want)
	}

	if wantStored := []string{"west", "", "Broken"}; !slices.Equal(stored, wantStored) {
		t.Errorf("values the effects read = %q, want %q: each after its change was stored", stored, wantStored)
	}
}

// requireEventCount fails the test unless the security log holds n events.
func (f *serviceFixture) requireEventCount(t *testing.T, n int) {
	t.Helper()

	if events := f.events(t); len(events) != n {
		t.Errorf("events = %+v, want %d: none for a change that was refused or undone", events, n)
	}
}

// A service that was built without the guard of the password sign-in switch cannot turn it off (001/FR-033).
func TestAGuardedSettingDoesNotLeaveItsDefaultWithoutItsGuard(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	service := settings.NewService(settings.Config{
		DB: store.NewDB(f.pool), Registry: settings.Default(), Clock: f.clock,
	})
	ctx := context.Background()

	for _, actor := range []settings.Actor{f.admin, settings.OperatorActor()} {
		_, err := service.Put(ctx, actor, settings.ScopeInstance, settings.PasswordSignInKey, json.RawMessage("false"))
		if !errors.Is(err, settings.ErrUnguarded) {
			t.Errorf("Put(false) by %+v = %v, want ErrUnguarded", actor, err)
		}
	}

	on, err := settings.PasswordSignIn(ctx, f.pool)
	if err != nil || !on {
		t.Errorf("PasswordSignIn = %v, %v; want true", on, err)
	}

	_, err = service.Put(ctx, settings.OperatorActor(), settings.ScopeInstance, settings.PasswordSignInKey,
		json.RawMessage("true"))
	if err != nil {
		t.Errorf("Put(true) = %v", err)
	}
}

// The operator is no user: no user settings, and nobody is named as the one who changed an instance setting.
func TestTheOperatorHasNoSettingsOfTheirOwn(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	_, err := f.service.List(context.Background(), settings.OperatorActor(), settings.ScopeUser)
	if !errors.Is(err, settings.ErrForbidden) {
		t.Errorf("List(user) = %v, want ErrForbidden", err)
	}
}

// A stored value that does not fit the declaration, which only a direct edit of the database leaves, is read alike by
// every reader: as the default, on (001/FR-034).
func TestAStoredNullLeavesPasswordSignInOnForEveryReader(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	service := settings.NewService(settings.Config{
		DB: store.NewDB(f.pool), Registry: settings.Default(), Clock: f.clock,
	})
	ctx := context.Background()

	_, err := f.pool.Exec(
		ctx,
		"INSERT INTO settings (scope, key, value, updated_at) VALUES ('instance', $1, 'null', now())",
		settings.PasswordSignInKey,
	)
	if err != nil {
		t.Fatalf("storing null: %v", err)
	}

	alone, err := settings.PasswordSignIn(ctx, f.pool)
	if err != nil {
		t.Fatalf("PasswordSignIn: %v", err)
	}

	served, err := service.Boolean(ctx, settings.ScopeInstance, uuid.Nil(), settings.PasswordSignInKey)
	if err != nil {
		t.Fatalf("Boolean: %v", err)
	}

	if !alone || !served {
		t.Errorf("PasswordSignIn = %t, Boolean = %t; want both true", alone, served)
	}
}
