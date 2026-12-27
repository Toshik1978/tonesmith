package settings_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// An internal setting is the service's own (001/FR-047): the settings API neither lists nor reads nor writes it, and
// only the methods that name it write it.

// inTx runs change in a transaction on the fixture's database.
func (f *serviceFixture) inTx(change func(tx store.Tx) error) error {
	return store.NewDB(f.pool).InTx(context.Background(), change) //nolint:wrapcheck // the tests compare the errors
}

// putInternal stores value as the internal setting of owner, in a transaction of its own.
func (f *serviceFixture) putInternal(owner uuid.UUID, key, value string) error {
	return f.inTx(func(tx store.Tx) error {
		return f.service.PutInternalIn(context.Background(), tx, owner, key, json.RawMessage(`"`+value+`"`))
	})
}

// deleteInternal removes the internal setting of owner, in a transaction of its own.
func (f *serviceFixture) deleteInternal(owner uuid.UUID, key string) error {
	return f.inTx(func(tx store.Tx) error {
		return f.service.DeleteInternalIn(context.Background(), tx, owner, key)
	})
}

// requireError fails the test unless err is, or wraps, want.
func requireError(t *testing.T, what string, err, want error) {
	t.Helper()

	if !errors.Is(err, want) {
		t.Errorf("%s = %v, want %v", what, err, want)
	}
}

// requireSecret fails the test unless the secret of the user is set to value, or unset when value is empty.
func (f *serviceFixture) requireSecret(t *testing.T, owner uuid.UUID, value string) {
	t.Helper()

	got, set, err := f.service.Secret(context.Background(), settings.ScopeUser, owner, vaultKey)
	if err != nil || set != (value != "") || got != value {
		t.Errorf("Secret = %q, set %v, %v; want %q", got, set, err, value)
	}
}

func TestAnInternalSettingIsStoredEncryptedAndReadBackByTheService(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	if err := f.putInternal(f.ada.UserID, vaultKey, vaultValue); err != nil {
		t.Fatalf("PutInternalIn: %v", err)
	}

	stored, ok := f.row(t, settings.ScopeUser, f.ada.UserID, vaultKey)
	if !ok || stored.Value != nil || stored.KeyID == nil || *stored.KeyID != "k1" || len(stored.Ciphertext) == 0 {
		t.Fatalf("stored row = %+v, %v; want a ciphertext under k1 and no plain value", stored, ok)
	}

	if bytes.Contains(stored.Ciphertext, []byte(vaultValue)) {
		t.Error("the stored ciphertext holds the value in the clear")
	}

	requireEqual(t, "updated by", ptrString(stored.UpdatedBy), f.ada.UserID.String())
	requireEqual(t, "updated at", stored.UpdatedAt.UTC(), changedAt())

	f.requireSecret(t, f.ada.UserID, vaultValue)
	f.requireSecret(t, f.bob.UserID, "")

	if events := f.events(t); len(events) != 0 {
		t.Errorf("security events = %v, want none for a user's own setting", events)
	}
}

func TestAnInternalSettingIsNotListedThroughTheSettingsApi(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	if err := f.putInternal(f.ada.UserID, vaultKey, vaultValue); err != nil {
		t.Fatalf("PutInternalIn: %v", err)
	}

	views, err := f.service.List(ctx, f.ada, settings.ScopeUser)
	requireNoError(t, "List", err)

	if slices.Contains(viewKeys(views), vaultKey) {
		t.Errorf("List = %v, want the setting left out", viewKeys(views))
	}

	err = f.inTx(func(tx store.Tx) error {
		all, listErr := f.service.ListIn(ctx, tx, f.ada, settings.ScopeUser)
		requireNoError(t, "ListIn", listErr)

		if slices.Contains(viewKeys(all), vaultKey) {
			t.Errorf("ListIn = %v, want the setting left out", viewKeys(all))
		}

		return nil
	})
	requireNoError(t, "transaction", err)
}

func TestAnInternalSettingIsNotReadWrittenOrRemovedThroughTheSettingsApi(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()
	value := json.RawMessage(`"x"`)

	if err := f.putInternal(f.ada.UserID, vaultKey, vaultValue); err != nil {
		t.Fatalf("PutInternalIn: %v", err)
	}

	_, err := f.service.Get(ctx, f.ada, settings.ScopeUser, vaultKey)
	requireError(t, "Get", err, settings.ErrUnknownSetting)

	_, err = f.service.Put(ctx, f.ada, settings.ScopeUser, vaultKey, value)
	requireError(t, "Put", err, settings.ErrUnknownSetting)

	requireError(t, "Delete", f.service.Delete(ctx, f.ada, settings.ScopeUser, vaultKey), settings.ErrUnknownSetting)

	err = f.inTx(func(tx store.Tx) error {
		_, getErr := f.service.GetIn(ctx, tx, f.ada, settings.ScopeUser, vaultKey)
		requireError(t, "GetIn", getErr, settings.ErrUnknownSetting)

		_, putErr := f.service.PutIn(ctx, tx, f.ada, settings.ScopeUser, vaultKey, value)
		requireError(t, "PutIn", putErr, settings.ErrUnknownSetting)

		requireError(t, "DeleteIn", f.service.DeleteIn(ctx, tx, f.ada, settings.ScopeUser, vaultKey),
			settings.ErrUnknownSetting)

		return nil
	})
	requireNoError(t, "transaction", err)

	f.requireSecret(t, f.ada.UserID, vaultValue) // the attempts changed nothing
}

func TestAnInternalSettingIsRemovedByTheServiceAndOnlyForItsOwner(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	for _, user := range []settings.Actor{f.ada, f.bob} {
		if err := f.putInternal(user.UserID, vaultKey, vaultValue); err != nil {
			t.Fatalf("PutInternalIn: %v", err)
		}
	}

	requireNoError(t, "DeleteInternalIn", f.deleteInternal(f.ada.UserID, vaultKey))
	f.requireSecret(t, f.ada.UserID, "")
	f.requireSecret(t, f.bob.UserID, vaultValue)

	// A setting that is not stored is removed without a word.
	requireNoError(t, "DeleteInternalIn again", f.deleteInternal(f.ada.UserID, vaultKey))
}

func TestTheMethodsOfInternalSettingsRefuseWhatIsNotOne(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	for _, key := range []string{"ui.token", "ui.theme", "ui.hook", "ui.missing", "hook.alpha.url", botKey} {
		requireError(t, "PutInternalIn "+key, f.putInternal(f.ada.UserID, key, "x"), settings.ErrUnknownSetting)
		requireError(t, "DeleteInternalIn "+key, f.deleteInternal(f.ada.UserID, key), settings.ErrUnknownSetting)
	}

	requireError(t, "PutInternalIn for nobody", f.putInternal(uuid.Nil(), vaultKey, "x"), settings.ErrForbidden)
	requireError(t, "DeleteInternalIn for nobody", f.deleteInternal(uuid.Nil(), vaultKey), settings.ErrForbidden)
	requireError(
		t,
		"PutInternalIn of an empty secret",
		f.putInternal(f.ada.UserID, vaultKey, ""),
		settings.ErrInvalidValue,
	)

	if n := f.rowCount(t); n != 0 {
		t.Errorf("%d settings stored after refused changes, want none", n)
	}
}

func TestAnInternalSettingChangesWithTheTransactionOfItsCaller(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()
	rolledBack := errors.New("rolled back")

	err := f.inTx(func(tx store.Tx) error {
		put := json.RawMessage(`"` + vaultValue + `"`)
		requireNoError(t, "PutInternalIn", f.service.PutInternalIn(ctx, tx, f.ada.UserID, vaultKey, put))

		got, set, secretErr := f.service.SecretIn(ctx, tx, settings.ScopeUser, f.ada.UserID, vaultKey)
		if secretErr != nil || !set || got != vaultValue {
			t.Errorf("SecretIn in the transaction = %q, %v, %v; want the value it stored", got, set, secretErr)
		}

		return rolledBack
	})
	requireError(t, "transaction", err, rolledBack)

	if n := f.rowCount(t); n != 0 {
		t.Errorf("%d settings stored after the rollback, want none", n)
	}
}

func TestAnInternalSettingIsBoundToTheRowItWasStoredIn(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	if err := f.putInternal(f.ada.UserID, vaultKey, vaultValue); err != nil {
		t.Fatalf("PutInternalIn: %v", err)
	}

	_, err := f.pool.Exec(
		context.Background(),
		`UPDATE settings SET user_id = $1 WHERE key = $2`,
		f.bob.UserID,
		vaultKey,
	)
	requireNoError(t, "moving the row", err)

	_, _, err = f.service.Secret(context.Background(), settings.ScopeUser, f.bob.UserID, vaultKey)
	requireError(t, "Secret of a moved ciphertext", err, secrets.ErrDecrypt)
}

func requireNoError(t *testing.T, what string, err error) {
	t.Helper()

	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func requireEqual[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()

	if got != want {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func ptrString(id *uuid.UUID) string {
	if id == nil {
		return ""
	}

	return id.String()
}

// Nothing stores an internal setting of the instance through these methods; an administrator must not reach one either.
func TestAnInternalSettingOfTheInstanceAnswersAnAdministratorLikeAnUndeclaredOne(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	views, err := f.service.List(ctx, f.admin, settings.ScopeInstance)
	requireNoError(t, "List", err)

	if slices.Contains(viewKeys(views), botKey) {
		t.Errorf("List = %v, want the setting left out", viewKeys(views))
	}

	_, err = f.service.Get(ctx, f.admin, settings.ScopeInstance, botKey)
	requireError(t, "Get", err, settings.ErrUnknownSetting)

	_, err = f.service.Put(ctx, f.admin, settings.ScopeInstance, botKey, json.RawMessage(`"x"`))
	requireError(t, "Put", err, settings.ErrUnknownSetting)

	requireError(t, "Delete", f.service.Delete(ctx, f.admin, settings.ScopeInstance, botKey),
		settings.ErrUnknownSetting)

	if n := f.rowCount(t); n != 0 {
		t.Errorf("%d settings stored, want none", n)
	}
}
