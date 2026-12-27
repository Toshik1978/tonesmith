package settings_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The secret values the tests store. They are made up and protect nothing.
const (
	tokenValue = "not a real token"
	hookValue  = "https://hooks.example.com/abc123"
	// vaultValue is what the tests keep in the internal setting.
	vaultValue = "not a real private key"
	// vaultKey is the internal user secret of the test registry.
	vaultKey = "ui.vault"
	// botKey is the internal instance secret of the test registry.
	botKey = "ui.bot"
)

// serviceRegistry declares made-up keys of every type in both scopes, secrets that differ only in key or scope, and
// an instance secret per slug: what the service must handle for any declaration (001/FR-045).
func serviceRegistry(t *testing.T) *settings.Registry {
	t.Helper()

	registry, err := settings.NewRegistry(
		settings.Declaration{
			Key: "ui.title", Scope: settings.ScopeInstance, Type: settings.TypeString, Default: "Apply", MaxLength: 10,
		},
		settings.Declaration{
			Key: "ui.region", Scope: settings.ScopeInstance, Type: settings.TypeString, Default: "north", MaxLength: 10,
		},
		settings.Declaration{Key: "ui.hook", Scope: settings.ScopeInstance, Type: settings.TypeSecret},
		settings.Declaration{
			Key: "hook." + settings.SlugPlaceholder + ".url", Scope: settings.ScopeInstance, Type: settings.TypeSecret,
		},
		settings.Declaration{
			Key:     "ui.theme",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeString,
			Default: "auto",
			Check:   oneOfTheThemes,
		},
		settings.Declaration{Key: "ui.verbose", Scope: settings.ScopeUser, Type: settings.TypeBoolean, Default: false},
		settings.Declaration{Key: "ui.title", Scope: settings.ScopeUser, Type: settings.TypeString},
		settings.Declaration{
			Key:     "ui.pages",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeInteger,
			Minimum: 1,
			Maximum: 9,
			Default: 3,
		},
		settings.Declaration{
			Key: "ui.layout", Scope: settings.ScopeUser, Type: settings.TypeChoice, Choices: []string{"wide", "narrow"},
		},
		settings.Declaration{Key: "ui.token", Scope: settings.ScopeUser, Type: settings.TypeSecret},
		settings.Declaration{Key: "ui.key", Scope: settings.ScopeUser, Type: settings.TypeSecret},
		settings.Declaration{Key: "ui.hook", Scope: settings.ScopeUser, Type: settings.TypeSecret},
		settings.Declaration{
			Key: "hook." + settings.SlugPlaceholder + ".url", Scope: settings.ScopeUser, Type: settings.TypeSecret,
		},
		settings.Declaration{Key: vaultKey, Scope: settings.ScopeUser, Type: settings.TypeSecret, Internal: true},
		settings.Declaration{Key: botKey, Scope: settings.ScopeInstance, Type: settings.TypeSecret, Internal: true},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	return registry
}

func changedAt() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

// serviceFixture is a settings service on a fresh database with the test registry, a fake clock and one key.
type serviceFixture struct {
	pool    *pgxpool.Pool
	clock   *clock.FakeClock
	keyring *secrets.Keyring
	service *settings.Service
	admin   settings.Actor
	ada     settings.Actor
	bob     settings.Actor
}

func newServiceFixture(t *testing.T) *serviceFixture {
	t.Helper()

	pool := testutil.MigratedPool(t)
	f := &serviceFixture{pool: pool, clock: clock.NewFakeClock(changedAt()), keyring: newKeyring(t, "k1")}
	f.service = f.serviceWith(t, f.keyring)
	f.admin = settings.Actor{UserID: f.user(t, "admin@example.com"), Admin: true}
	f.ada = settings.Actor{UserID: f.user(t, "ada@example.com")}
	f.bob = settings.Actor{UserID: f.user(t, "bob@example.com")}

	// Every test of the package starts here, so the secret values its tests store are registered by default.
	testutil.RegisterSecret(t, tokenValue, hookValue, vaultValue)

	return f
}

// serviceWith returns a service on the fixture's database, registry and clock that encrypts with keyring.
func (f *serviceFixture) serviceWith(t *testing.T, keyring *secrets.Keyring) *settings.Service {
	t.Helper()

	return settings.NewService(settings.Config{
		DB:       store.NewDB(f.pool),
		Registry: serviceRegistry(t),
		Keyring:  keyring,
		Clock:    f.clock,
	})
}

// newKeyring returns a keyring with one made-up key per ID, the first primary. A key's bytes follow from its ID, so
// keyrings that name the same ID hold the same key.
func newKeyring(t *testing.T, ids ...string) *secrets.Keyring {
	t.Helper()

	keys := make([]config.EncryptionKey, 0, len(ids))
	for _, id := range ids {
		key := sha256.Sum256([]byte(id))
		keys = append(keys, config.EncryptionKey{ID: id, Key: key[:]})
	}

	testutil.RegisterEncryptionKeys(t, keys...)

	keyring, err := secrets.NewKeyring(keys, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	return keyring
}

func (f *serviceFixture) user(t *testing.T, email string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()

	_, err := f.pool.Exec(context.Background(),
		`INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, $2, 'Someone', 'active', $3)`,
		id, email, changedAt())
	if err != nil {
		t.Fatalf("creating the user %q: %v", email, err)
	}

	return id
}

// storedRow is what the tests compare of a settings row.
type storedRow struct {
	Value      *string
	Ciphertext []byte
	KeyID      *string
	UpdatedAt  time.Time
	UpdatedBy  *uuid.UUID
}

// row returns the stored row of a setting, and whether there is one. owner is uuid.Nil() for instance settings.
func (f *serviceFixture) row(t *testing.T, scope settings.Scope, owner uuid.UUID, key string) (storedRow, bool) {
	t.Helper()

	rows, err := f.pool.Query(context.Background(), `
		SELECT value::text, ciphertext, key_id, updated_at, updated_by FROM settings
		WHERE scope = $1 AND coalesce(user_id, '00000000-0000-0000-0000-000000000000'::uuid) = $2 AND key = $3`,
		string(scope), owner, key)
	if err != nil {
		t.Fatalf("reading the settings row: %v", err)
	}

	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[storedRow])
	if err != nil {
		t.Fatalf("reading the settings row: %v", err)
	}

	if len(found) == 0 {
		return storedRow{}, false
	}

	return found[0], true
}

// rowCount counts the stored settings rows.
func (f *serviceFixture) rowCount(t *testing.T) int {
	t.Helper()

	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM settings").Scan(&n); err != nil {
		t.Fatalf("counting settings: %v", err)
	}

	return n
}

// settingEvent is what the tests compare of a security event.
type settingEvent struct {
	Kind      string
	Actor     string // the actor's ID, empty when there is none
	HasTarget bool
	Detail    string
}

func (f *serviceFixture) events(t *testing.T) []settingEvent {
	t.Helper()

	rows, err := f.pool.Query(context.Background(),
		`SELECT kind, coalesce(actor_user_id::text, ''), target_user_id IS NOT NULL, detail::text
		FROM security_events ORDER BY occurred_at, id`)
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[settingEvent])
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	return events
}

func put(t *testing.T, s *settings.Service, actor settings.Actor, scope settings.Scope, key, value string,
) settings.View {
	t.Helper()

	view, err := s.Put(context.Background(), actor, scope, key, json.RawMessage(value))
	if err != nil {
		t.Fatalf("Put(%s %s): %v", scope, key, err)
	}

	return view
}

func get(t *testing.T, s *settings.Service, actor settings.Actor, scope settings.Scope, key string) settings.View {
	t.Helper()

	view, err := s.Get(context.Background(), actor, scope, key)
	if err != nil {
		t.Fatalf("Get(%s %s): %v", scope, key, err)
	}

	return view
}

// requireView fails the test unless got is want; times are compared as instants.
func requireView(t *testing.T, what string, got, want settings.View) {
	t.Helper()

	if !sameInstant(got.UpdatedAt, want.UpdatedAt) {
		t.Fatalf("%s updated at %v, want %v", what, got.UpdatedAt, want.UpdatedAt)
	}

	if got.Key != want.Key || got.Type != want.Type || got.Secret != want.Secret || got.Value != want.Value ||
		got.Set != want.Set {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

// sameInstant reports whether a and b are both nil or the same instant.
func sameInstant(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}

	return a.Equal(*b)
}

func TestGetReturnsTheDefaultUntilAValueIsStoredAndAgainAfterItIsRemoved(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	byDefault := settings.View{Key: "ui.theme", Type: settings.TypeString, Value: "auto"}
	requireView(t, "before Put", get(t, f.service, f.ada, settings.ScopeUser, "ui.theme"), byDefault)

	f.clock.Advance(time.Minute)

	now := f.clock.Now()
	stored := byDefault
	stored.Value, stored.Set, stored.UpdatedAt = "dark", true, &now

	requireView(t, "Put", put(t, f.service, f.ada, settings.ScopeUser, "ui.theme", `"dark"`), stored)
	requireView(t, "after Put", get(t, f.service, f.ada, settings.ScopeUser, "ui.theme"), stored)

	if err := f.service.Delete(ctx, f.ada, settings.ScopeUser, "ui.theme"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	requireView(t, "after Delete", get(t, f.service, f.ada, settings.ScopeUser, "ui.theme"), byDefault)

	if err := f.service.Delete(ctx, f.ada, settings.ScopeUser, "ui.theme"); err != nil {
		t.Errorf("deleting a setting that is not stored = %v, want nil", err)
	}
}

func TestASettingWithoutDefaultHasNoValueUntilOneIsStored(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	if view := get(t, f.service, f.ada, settings.ScopeUser, "ui.title"); view.Value != nil || view.Set {
		t.Fatalf("Get = %+v, want no value", view)
	}
}

func TestPutStoresTheTypedValue(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	for _, tc := range []struct {
		key, raw string
		want     any
		stored   string
	}{
		{key: "ui.region", raw: ` "south" `, want: "south", stored: `"south"`},
		{key: "ui.title", raw: `"Jobs"`, want: "Jobs", stored: `"Jobs"`},
	} {
		view := put(t, f.service, f.admin, settings.ScopeInstance, tc.key, tc.raw)
		if view.Value != tc.want {
			t.Errorf("Put(%s, %s).Value = %#v, want %#v", tc.key, tc.raw, view.Value, tc.want)
		}

		row, _ := f.row(t, settings.ScopeInstance, uuid.Nil(), tc.key)
		if row.Value == nil || *row.Value != tc.stored || row.Ciphertext != nil || row.KeyID != nil {
			t.Errorf("stored row of %s = %+v, want the plain value %s", tc.key, row, tc.stored)
		}
	}

	if view := put(t, f.service, f.ada, settings.ScopeUser, "ui.verbose", `true`); view.Value != any(true) {
		t.Errorf("Put(ui.verbose).Value = %#v, want true", view.Value)
	}
}

func TestWholeNumbersAndChoicesAreStoredReadBackAndShownWithTheirDeclaration(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	view := put(t, f.service, f.ada, settings.ScopeUser, "ui.pages", `5`)

	got := fmt.Sprintf("%v %T %v %v %v", view.Value, view.Value, view.Default, *view.Minimum, *view.Maximum)
	if got != "5 int64 3 1 9" {
		t.Errorf("Put(ui.pages) = %q, want the value 5 as int64, the default 3 and the limits 1 and 9", got)
	}

	read, err := f.service.Get(ctx, f.ada, settings.ScopeUser, "ui.pages")
	if err != nil || read.Value != any(int64(5)) || !read.Set {
		t.Errorf("Get(ui.pages) = %+v, %v; want the stored 5", read, err)
	}

	layout := put(t, f.service, f.ada, settings.ScopeUser, "ui.layout", `"narrow"`)
	if layout.Value != any("narrow") || layout.Default != nil {
		t.Errorf("Put(ui.layout) = %+v, want narrow and no default", layout)
	}

	if !slices.Equal(layout.Choices, []string{"wide", "narrow"}) {
		t.Errorf("choices of ui.layout = %v, want wide and narrow", layout.Choices)
	}

	_, err = f.service.Put(ctx, f.ada, settings.ScopeUser, "ui.pages", json.RawMessage(`10`))
	if !errors.Is(err, settings.ErrInvalidValue) {
		t.Errorf("Put(ui.pages, 10) error = %v, want ErrInvalidValue", err)
	}
}

func TestAStoredChoiceThatIsNoLongerOfferedIsNamedWhileTheDefaultApplies(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	put(t, f.service, f.ada, settings.ScopeUser, "ui.layout", `"narrow"`)

	if got := get(t, f.service, f.ada, settings.ScopeUser, "ui.layout").Retired; got != "" {
		t.Errorf("Retired of an offered choice = %q, want none", got)
	}

	restore := func(value string) settings.View {
		t.Helper()

		_, err := f.pool.Exec(context.Background(), "UPDATE settings SET value = $1 WHERE key = $2", value, "ui.layout")
		if err != nil {
			t.Fatalf("storing %s: %v", value, err)
		}

		return get(t, f.service, f.ada, settings.ScopeUser, "ui.layout")
	}

	if view := restore(`"slanted"`); view.Retired != "slanted" || view.Value != view.Default || view.Set {
		t.Errorf("a retired choice = %+v, want slanted named and the default in effect", view)
	}

	if view := restore(`5`); view.Retired != "" || view.Set {
		t.Errorf("a stored value of another type = %+v, want nothing named", view)
	}

	if view := put(t, f.service, f.ada, settings.ScopeUser, "ui.layout", `"wide"`); view.Retired != "" || !view.Set {
		t.Errorf("after another choice = %+v, want wide and nothing retired", view)
	}
}

func TestPutRefusesAnInvalidValueAndStoresNothing(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	for _, tc := range []struct {
		actor settings.Actor
		scope settings.Scope
		key   string
		raw   string
	}{
		{f.admin, settings.ScopeInstance, "ui.region", `80`},
		{f.admin, settings.ScopeInstance, "ui.title", `"longer than ten"`},
		{f.admin, settings.ScopeInstance, "ui.title", `"nul \u0000 inside"`},
		{f.admin, settings.ScopeInstance, "ui.hook", `""`},
		{f.ada, settings.ScopeUser, "ui.theme", `"sepia"`},
		{f.ada, settings.ScopeUser, "ui.verbose", `null`},
		{f.ada, settings.ScopeUser, "ui.token", `42`},
		{f.ada, settings.ScopeUser, "ui.title", `{`},
	} {
		_, err := f.service.Put(ctx, tc.actor, tc.scope, tc.key, json.RawMessage(tc.raw))
		if !errors.Is(err, settings.ErrInvalidValue) {
			t.Errorf("Put(%s %s, %s) = %v, want ErrInvalidValue", tc.scope, tc.key, tc.raw, err)
		}
	}

	if n := f.rowCount(t); n != 0 {
		t.Errorf("%d settings stored, want none", n)
	}

	if events := f.events(t); len(events) != 0 {
		t.Errorf("events = %+v, want none for refused changes", events)
	}
}

func TestUndeclaredKeysAreUnknown(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	for _, tc := range []struct {
		actor settings.Actor
		scope settings.Scope
		key   string
	}{
		{f.ada, settings.ScopeUser, "ui.missing"},
		{f.ada, settings.ScopeUser, "ui.region"},      // declared for the instance only
		{f.admin, settings.ScopeInstance, "ui.theme"}, // declared for users only
		{f.admin, settings.ScopeInstance, "hook.Bad Slug.url"},
	} {
		if _, err := f.service.Get(ctx, tc.actor, tc.scope, tc.key); !errors.Is(err, settings.ErrUnknownSetting) {
			t.Errorf("Get(%s %s) = %v, want ErrUnknownSetting", tc.scope, tc.key, err)
		}

		_, err := f.service.Put(ctx, tc.actor, tc.scope, tc.key, json.RawMessage(`"x"`))
		if !errors.Is(err, settings.ErrUnknownSetting) {
			t.Errorf("Put(%s %s) = %v, want ErrUnknownSetting", tc.scope, tc.key, err)
		}

		if err = f.service.Delete(ctx, tc.actor, tc.scope, tc.key); !errors.Is(err, settings.ErrUnknownSetting) {
			t.Errorf("Delete(%s %s) = %v, want ErrUnknownSetting", tc.scope, tc.key, err)
		}
	}
}

func TestASecretIsStoredEncryptedAndItsViewCarriesNoValue(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	at := changedAt()
	want := settings.View{Key: "ui.token", Type: settings.TypeSecret, Secret: true, Set: true, UpdatedAt: &at}

	stored := put(t, f.service, f.ada, settings.ScopeUser, "ui.token", `"`+tokenValue+`"`)
	requireView(t, "Put", stored, want)
	requireView(t, "Get", get(t, f.service, f.ada, settings.ScopeUser, "ui.token"), want)

	if printed := fmt.Sprintf("%#v", stored); strings.Contains(printed, tokenValue) {
		t.Errorf("the view %s contains the secret", printed)
	}

	requireSealed(t, f, tokenValue)
}

// requireSealed fails the test unless Ada's ui.token is stored as ciphertext under k1 that does not contain secret
// in the clear, and decrypts to secret.
func requireSealed(t *testing.T, f *serviceFixture, secret string) {
	t.Helper()

	row, found := f.row(t, settings.ScopeUser, f.ada.UserID, "ui.token")
	if !found || row.Value != nil || row.KeyID == nil || *row.KeyID != "k1" || len(row.Ciphertext) == 0 {
		t.Fatalf("stored row = %+v, want ciphertext under k1 and no plain value", row)
	}

	if bytes.Contains(row.Ciphertext, []byte(secret)) {
		t.Error("the ciphertext contains the secret in the clear")
	}

	got, found, err := f.service.Secret(context.Background(), settings.ScopeUser, f.ada.UserID, "ui.token")
	if err != nil || !found || got != secret {
		t.Errorf("Secret = %q, %v, %v; want the stored secret", got, found, err)
	}
}

func TestASecretCanBeReplacedAndRemoved(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	put(t, f.service, f.admin, settings.ScopeInstance, "ui.hook", `"`+hookValue+`"`)
	f.clock.Advance(time.Hour)

	view := put(t, f.service, f.admin, settings.ScopeInstance, "ui.hook", `"https://hooks.example.com/new"`)
	if !view.UpdatedAt.Equal(f.clock.Now()) {
		t.Errorf("UpdatedAt = %v, want the time of the replacement %v", view.UpdatedAt, f.clock.Now())
	}

	secret, found, err := f.service.Secret(ctx, settings.ScopeInstance, uuid.Nil(), "ui.hook")
	if err != nil || !found || secret != "https://hooks.example.com/new" {
		t.Fatalf("Secret after replacing = %q, %v, %v; want the new value", secret, found, err)
	}

	if err = f.service.Delete(ctx, f.admin, settings.ScopeInstance, "ui.hook"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if _, found, err = f.service.Secret(ctx, settings.ScopeInstance, uuid.Nil(), "ui.hook"); err != nil || found {
		t.Errorf("Secret after removing: found %v, %v; want not found", found, err)
	}

	if view = get(t, f.service, f.admin, settings.ScopeInstance, "ui.hook"); view.Set || view.UpdatedAt != nil {
		t.Errorf("Get after removing = %+v, want not set", view)
	}
}

func TestSecretRefusesPlainSettings(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	put(t, f.service, f.ada, settings.ScopeUser, "ui.title", `"Mine"`)

	_, _, err := f.service.Secret(context.Background(), settings.ScopeUser, f.ada.UserID, "ui.title")
	if !errors.Is(err, settings.ErrUnknownSetting) {
		t.Errorf("Secret of a plain setting = %v, want ErrUnknownSetting", err)
	}
}

// moveCiphertext copies the sealed secret of one setting row into another, as someone with write access to the
// database might, to make one row's secret pass for another's.
func (f *serviceFixture) moveCiphertext(t *testing.T, scope settings.Scope, owner *uuid.UUID, key string,
	from storedRow,
) {
	t.Helper()

	_, err := f.pool.Exec(context.Background(), `
		INSERT INTO settings (scope, user_id, key, ciphertext, key_id, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		string(scope), owner, key, from.Ciphertext, from.KeyID, changedAt())
	if err != nil {
		t.Fatalf("copying the ciphertext: %v", err)
	}
}

func TestACiphertextMovedToAnotherRowDoesNotDecrypt(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	put(t, f.service, f.ada, settings.ScopeUser, "ui.token", `"`+tokenValue+`"`)
	put(t, f.service, f.admin, settings.ScopeInstance, "ui.hook", `"`+hookValue+`"`)

	adaToken, _ := f.row(t, settings.ScopeUser, f.ada.UserID, "ui.token")
	instanceHook, _ := f.row(t, settings.ScopeInstance, uuid.Nil(), "ui.hook")

	bob := f.bob.UserID
	f.moveCiphertext(t, settings.ScopeUser, &bob, "ui.token", adaToken)             // another user
	f.moveCiphertext(t, settings.ScopeUser, &f.ada.UserID, "ui.key", adaToken)      // another key
	f.moveCiphertext(t, settings.ScopeUser, &f.ada.UserID, "ui.hook", instanceHook) // another scope

	for _, tc := range []struct {
		name  string
		owner uuid.UUID
		key   string
	}{
		{"to another user", bob, "ui.token"},
		{"to another key", f.ada.UserID, "ui.key"},
		{"from the instance to a user", f.ada.UserID, "ui.hook"},
	} {
		secret, _, err := f.service.Secret(ctx, settings.ScopeUser, tc.owner, tc.key)
		if !errors.Is(err, secrets.ErrDecrypt) || secret != "" {
			t.Errorf("%s: Secret = %q, %v; want ErrDecrypt", tc.name, secret, err)
		}
	}

	// The originals still decrypt: the failures come from the associated data, not from damaged ciphertext.
	if secret, _, err := f.service.Secret(ctx, settings.ScopeUser, f.ada.UserID, "ui.token"); secret != tokenValue {
		t.Errorf("the original secret = %q, %v; want it to decrypt", secret, err)
	}
}

func TestInstanceSettingsAreForAdministratorsOnly(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()
	put(t, f.service, f.admin, settings.ScopeInstance, "ui.title", `"Before"`)

	eventsBefore := len(f.events(t))

	for _, actor := range []settings.Actor{f.ada, {}} {
		if _, err := f.service.List(ctx, actor, settings.ScopeInstance); !errors.Is(err, settings.ErrForbidden) {
			t.Errorf("List as %v = %v, want ErrForbidden", actor, err)
		}

		_, err := f.service.Get(ctx, actor, settings.ScopeInstance, "ui.title")
		if !errors.Is(err, settings.ErrForbidden) {
			t.Errorf("Get as %v = %v, want ErrForbidden", actor, err)
		}

		_, err = f.service.Put(ctx, actor, settings.ScopeInstance, "ui.title", json.RawMessage(`"After"`))
		if !errors.Is(err, settings.ErrForbidden) {
			t.Errorf("Put as %v = %v, want ErrForbidden", actor, err)
		}

		err = f.service.Delete(ctx, actor, settings.ScopeInstance, "ui.title")
		if !errors.Is(err, settings.ErrForbidden) {
			t.Errorf("Delete as %v = %v, want ErrForbidden", actor, err)
		}
	}

	if view := get(t, f.service, f.admin, settings.ScopeInstance, "ui.title"); view.Value != "Before" {
		t.Errorf("the instance setting is %v, want it unchanged", view.Value)
	}

	if n := len(f.events(t)); n != eventsBefore {
		t.Errorf("%d events recorded by refused changes, want none", n-eventsBefore)
	}
}

func TestAnAdministratorsChangesToInstanceSettingsAreRecordedWithTheKeyOnly(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	put(t, f.service, f.admin, settings.ScopeInstance, "ui.title", `"Hello"`)
	put(t, f.service, f.admin, settings.ScopeInstance, "ui.hook", `"`+hookValue+`"`)

	if err := f.service.Delete(ctx, f.admin, settings.ScopeInstance, "ui.hook"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Removing what is not stored changes nothing, so it records nothing.
	if err := f.service.Delete(ctx, f.admin, settings.ScopeInstance, "ui.region"); err != nil {
		t.Fatalf("Delete of an unset setting: %v", err)
	}

	// The detail is the key and nothing else: neither the value nor the secret.
	admin := f.admin.UserID.String()
	want := []settingEvent{
		{Kind: "instance_setting_changed", Actor: admin, Detail: `{"key": "ui.title"}`},
		{Kind: "instance_setting_changed", Actor: admin, Detail: `{"key": "ui.hook"}`},
		{Kind: "instance_setting_changed", Actor: admin, Detail: `{"key": "ui.hook"}`},
	}

	if events := f.events(t); !slices.Equal(events, want) {
		t.Errorf("events = %+v, want %+v", events, want)
	}
}

func TestUserSettingChangesRecordNoSecurityEvent(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	// An administrator's own user settings are not instance settings.
	put(t, f.service, f.admin, settings.ScopeUser, "ui.theme", `"dark"`)
	put(t, f.service, f.ada, settings.ScopeUser, "ui.token", `"`+tokenValue+`"`)

	if events := f.events(t); len(events) != 0 {
		t.Errorf("events = %+v, want none", events)
	}
}

func TestPutRecordsWhoChangedTheSettingAndWhen(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	put(t, f.service, f.admin, settings.ScopeInstance, "ui.title", `"One"`)
	f.clock.Advance(time.Minute)

	other := settings.Actor{UserID: f.user(t, "ops@example.com"), Admin: true}
	put(t, f.service, other, settings.ScopeInstance, "ui.title", `"Two"`)

	row, _ := f.row(t, settings.ScopeInstance, uuid.Nil(), "ui.title")
	if row.UpdatedBy == nil || *row.UpdatedBy != other.UserID || !row.UpdatedAt.Equal(f.clock.Now()) {
		t.Errorf("row = %+v, want updated by the second admin at %v", row, f.clock.Now())
	}

	put(t, f.service, f.ada, settings.ScopeUser, "ui.theme", `"light"`)

	row, _ = f.row(t, settings.ScopeUser, f.ada.UserID, "ui.theme")
	if row.UpdatedBy == nil || *row.UpdatedBy != f.ada.UserID {
		t.Errorf("row = %+v, want updated by its owner", row)
	}
}

func TestOneUserCannotReadAnothersSettings(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	put(t, f.service, f.ada, settings.ScopeUser, "ui.theme", `"dark"`)
	put(t, f.service, f.ada, settings.ScopeUser, "ui.token", `"`+tokenValue+`"`)

	// Bob sees his own defaults, not Ada's values.
	if view := get(t, f.service, f.bob, settings.ScopeUser, "ui.theme"); view.Value != "auto" || view.Set {
		t.Errorf("Bob's theme = %+v, want his default", view)
	}

	if view := get(t, f.service, f.bob, settings.ScopeUser, "ui.token"); view.Set {
		t.Errorf("Bob's token = %+v, want not set", view)
	}

	list, err := f.service.List(ctx, f.bob, settings.ScopeUser)
	if err != nil || slices.ContainsFunc(list, func(view settings.View) bool { return view.Set }) {
		t.Errorf("Bob's list = %+v, %v; want nothing set", list, err)
	}
}

func TestOneUserCannotChangeAnothersSettings(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	put(t, f.service, f.ada, settings.ScopeUser, "ui.theme", `"dark"`)
	put(t, f.service, f.ada, settings.ScopeUser, "ui.token", `"`+tokenValue+`"`)

	// Bob's changes touch his own rows only.
	put(t, f.service, f.bob, settings.ScopeUser, "ui.theme", `"light"`)

	if err := f.service.Delete(ctx, f.bob, settings.ScopeUser, "ui.token"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if view := get(t, f.service, f.ada, settings.ScopeUser, "ui.theme"); view.Value != "dark" {
		t.Errorf("Ada's theme = %v after Bob's change, want dark", view.Value)
	}

	if view := get(t, f.service, f.ada, settings.ScopeUser, "ui.token"); !view.Set {
		t.Error("Ada's token was removed by Bob's Delete")
	}
}

func TestAnActorWithoutAUserHasNoSettings(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	_, err := f.service.List(ctx, settings.Actor{Admin: true}, settings.ScopeUser)
	if !errors.Is(err, settings.ErrForbidden) {
		t.Errorf("List without a user = %v, want ErrForbidden", err)
	}

	_, err = f.service.Put(ctx, settings.Actor{}, settings.ScopeUser, "ui.theme", json.RawMessage(`"dark"`))
	if !errors.Is(err, settings.ErrForbidden) {
		t.Errorf("Put without a user = %v, want ErrForbidden", err)
	}
}

// The keys of a pattern declaration belong to the object their slug names, such as an identity provider's client
// secret, and are shown and changed there: the generic list leaves them out.
func TestListShowsTheFixedSettingsOfTheScopeOnly(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	put(t, f.service, f.admin, settings.ScopeInstance, "ui.region", `"south"`)
	f.putIn(t, "hook.beta.url", `"`+hookValue+`"`)
	f.putIn(t, "hook.alpha.url", `"`+hookValue+`"`)

	list, err := f.service.List(ctx, f.admin, settings.ScopeInstance)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	type summary struct {
		key   string
		value any
		set   bool
	}

	got := make([]summary, 0, len(list))
	for _, view := range list {
		got = append(got, summary{view.Key, view.Value, view.Set})
	}

	want := []summary{
		{"ui.hook", nil, false},
		{"ui.region", "south", true},
		{"ui.title", "Apply", false},
	}

	if !slices.Equal(got, want) {
		t.Errorf("List = %+v, want %+v", got, want)
	}
}

// Put and Delete change the fixed settings only: a key of a pattern declaration changes only together with the
// object its slug names, in the owner's transaction (PutIn, DeleteIn). Otherwise a secret could be stored for a slug
// that no object has, and an object made later under that slug would silently take it up.
func TestPutAndDeleteRefuseTheKeysOfPatternDeclarations(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	_, err := f.service.Put(ctx, f.admin, settings.ScopeInstance, "hook.corp.url", json.RawMessage(`"`+hookValue+`"`))
	if !errors.Is(err, settings.ErrUnknownSetting) || f.rowCount(t) != 0 {
		t.Errorf("Put of a pattern key = %v, leaving %d rows; want ErrUnknownSetting and none", err, f.rowCount(t))
	}

	// Who may not change the scope is told so, as for any other key.
	_, err = f.service.Put(ctx, f.ada, settings.ScopeInstance, "hook.corp.url", json.RawMessage(`"`+hookValue+`"`))
	if !errors.Is(err, settings.ErrForbidden) {
		t.Errorf("Put of a pattern key by a non-administrator = %v, want ErrForbidden", err)
	}

	f.putIn(t, "hook.corp.url", `"`+hookValue+`"`)

	err = f.service.Delete(ctx, f.ada, settings.ScopeInstance, "hook.corp.url")
	if !errors.Is(err, settings.ErrForbidden) {
		t.Errorf("Delete of a pattern key by a non-administrator = %v, want ErrForbidden", err)
	}

	err = f.service.Delete(ctx, f.admin, settings.ScopeInstance, "hook.corp.url")
	if !errors.Is(err, settings.ErrUnknownSetting) || f.rowCount(t) != 1 {
		t.Errorf(
			"Delete of a pattern key = %v, leaving %d rows; want ErrUnknownSetting and the row",
			err,
			f.rowCount(t),
		)
	}
}

// putIn stores value as the instance setting key in a transaction of its own, as the owner of a pattern key does.
func (f *serviceFixture) putIn(t *testing.T, key, value string) {
	t.Helper()

	err := f.inTransaction(t, func(tx pgx.Tx) error {
		_, putErr := f.service.PutIn(context.Background(), tx, f.admin, settings.ScopeInstance, key,
			json.RawMessage(value))

		return putErr //nolint:wrapcheck // reported below
	})
	if err != nil {
		t.Fatalf("PutIn(%s): %v", key, err)
	}
}

func TestSecretsWrittenUnderEarlierKeysStillDecryptAndAreReportedInUse(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	keys := store.NewSettingKeys(f.pool)

	if ids, err := keys.KeyIDsInUse(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("KeyIDsInUse before any secret = %v, %v; want none", ids, err)
	}

	put(t, f.service, f.ada, settings.ScopeUser, "ui.token", `"`+tokenValue+`"`)
	put(t, f.service, f.ada, settings.ScopeUser, "ui.title", `"plain"`)

	// The operator rotates: k2 becomes primary and k1 stays to decrypt what was written under it.
	rotated := f.serviceWith(t, newKeyring(t, "k2", "k1"))
	put(t, rotated, f.admin, settings.ScopeInstance, "ui.hook", `"`+hookValue+`"`)

	if secret, _, err := rotated.Secret(ctx, settings.ScopeUser, f.ada.UserID, "ui.token"); secret != tokenValue {
		t.Errorf("the secret written under k1 = %q, %v; want it to decrypt after the rotation", secret, err)
	}

	ids, err := keys.KeyIDsInUse(ctx)
	if err != nil || !slices.Equal(ids, []string{"k1", "k2"}) {
		t.Errorf("KeyIDsInUse = %v, %v; want [k1 k2]", ids, err)
	}

	// The keyring refuses to start without a key that a stored secret still needs.
	err = newKeyring(t, "k2").Verify(ctx, store.NewKeyChecks(f.pool), f.clock, keys)
	if !errors.Is(err, secrets.ErrMissingKey) || !strings.Contains(err.Error(), `"k1"`) {
		t.Errorf("Verify without k1 = %v, want ErrMissingKey naming k1", err)
	}
}

// inTransaction runs change in a transaction of f's database and commits it, or rolls it back when change returns
// an error, which it returns.
func (f *serviceFixture) inTransaction(t *testing.T, change func(tx pgx.Tx) error) error {
	t.Helper()

	var changeErr error

	err := pgx.BeginFunc(context.Background(), f.pool, func(tx pgx.Tx) error {
		changeErr = change(tx)

		return changeErr
	})
	if err != nil && changeErr == nil {
		t.Fatalf("committing: %v", err)
	}

	return changeErr
}

func TestChangesInACallersTransactionAreRolledBackWithIt(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()
	key, value := "hook.corp.url", json.RawMessage(`"`+hookValue+`"`)
	rollback := errors.New("roll back")

	err := f.inTransaction(t, func(tx pgx.Tx) error {
		if _, putErr := f.service.PutIn(ctx, tx, f.admin, settings.ScopeInstance, key, value); putErr != nil {
			t.Fatalf("PutIn: %v", putErr)
		}

		// The transaction sees its own change.
		secret, found, secretErr := f.service.SecretIn(ctx, tx, settings.ScopeInstance, uuid.Nil(), key)
		if secretErr != nil || !found || secret != hookValue {
			t.Errorf("SecretIn in the transaction = %q, %v, %v; want the stored value", secret, found, secretErr)
		}

		return rollback
	})
	if !errors.Is(err, rollback) || f.rowCount(t) != 0 || len(f.events(t)) != 0 {
		t.Fatalf("after the rollback (%v): %d rows and events %v, want none", err, f.rowCount(t), f.events(t))
	}
}

func TestGetInSeesTheChangesOfTheCallersTransaction(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()
	key := "ui.hook"
	rollback := errors.New("roll back")

	err := f.inTransaction(t, func(tx pgx.Tx) error {
		_, putErr := f.service.PutIn(ctx, tx, f.admin, settings.ScopeInstance, key,
			json.RawMessage(`"`+hookValue+`"`))
		if putErr != nil {
			t.Fatalf("PutIn: %v", putErr)
		}

		view, getErr := f.service.GetIn(ctx, tx, f.admin, settings.ScopeInstance, key)
		if getErr != nil || !view.Set || view.Value != nil {
			t.Errorf("GetIn in the transaction = %+v, %v; want %s set, without its value", view, getErr, key)
		}

		_, getErr = f.service.GetIn(ctx, tx, settings.Actor{UserID: f.admin.UserID}, settings.ScopeInstance, key)
		if !errors.Is(getErr, settings.ErrForbidden) {
			t.Errorf("GetIn by someone who is no administrator = %v, want ErrForbidden", getErr)
		}

		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction = %v, want the rollback", err)
	}

	if view := get(t, f.service, f.admin, settings.ScopeInstance, key); view.Set {
		t.Errorf("Get after the rollback = %+v, want %s not set", view, key)
	}
}

func TestListInSeesTheChangesOfTheCallersTransaction(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()
	key := "ui.hook"
	rollback := errors.New("roll back")

	err := f.inTransaction(t, func(tx pgx.Tx) error {
		_, putErr := f.service.PutIn(ctx, tx, f.admin, settings.ScopeInstance, key,
			json.RawMessage(`"`+hookValue+`"`))
		if putErr != nil {
			t.Fatalf("PutIn: %v", putErr)
		}

		views, listErr := f.service.ListIn(ctx, tx, f.admin, settings.ScopeInstance)
		if i := slices.IndexFunc(views, func(v settings.View) bool { return v.Key == key }); listErr != nil || i < 0 ||
			!views[i].Set || views[i].Value != nil {
			t.Errorf("ListIn in the transaction = %+v, %v; want %s set, without its value", views, listErr, key)
		}

		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction = %v, want the rollback", err)
	}
}

func viewKeys(views []settings.View) []string {
	keys := make([]string, len(views))
	for i := range views {
		keys[i] = views[i].Key
	}

	return keys
}

func TestChangesInACallersTransactionAreCommittedWithIt(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()
	key, value := "hook.corp.url", json.RawMessage(`"`+hookValue+`"`)

	err := f.inTransaction(t, func(tx pgx.Tx) error {
		_, putErr := f.service.PutIn(ctx, tx, f.admin, settings.ScopeInstance, key, value)

		return putErr //nolint:wrapcheck // reported below
	})
	if err != nil {
		t.Fatalf("PutIn: %v", err)
	}

	if secret, found, secretErr := f.service.Secret(ctx, settings.ScopeInstance, uuid.Nil(), key); secretErr != nil ||
		!found || secret != hookValue {
		t.Fatalf("Secret after PutIn = %q, %v, %v; want the stored value", secret, found, secretErr)
	}

	err = f.inTransaction(t, func(tx pgx.Tx) error {
		return f.service.DeleteIn(ctx, tx, f.admin, settings.ScopeInstance, key)
	})
	if n := f.rowCount(t); err != nil || n != 0 {
		t.Errorf("DeleteIn = %v, leaving %d rows; want none", err, n)
	}

	changed := settingEvent{Kind: "instance_setting_changed", Actor: f.admin.UserID.String(), Detail: `{"key": "` +
		key + `"}`}
	if got := f.events(t); !slices.Equal(got, []settingEvent{changed, changed}) {
		t.Errorf("events = %v, want two changes of %s", got, key)
	}
}

func TestChangesInACallersTransactionAreRefusedLikeOthers(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()

	err := f.inTransaction(t, func(tx pgx.Tx) error {
		_, putErr := f.service.PutIn(ctx, tx, f.ada, settings.ScopeInstance, "ui.hook", json.RawMessage(`"x"`))
		if !errors.Is(putErr, settings.ErrForbidden) {
			t.Errorf("PutIn by a user = %v, want ErrForbidden", putErr)
		}

		_, putErr = f.service.PutIn(ctx, tx, f.admin, settings.ScopeInstance, "ui.hook", json.RawMessage(`""`))
		if !errors.Is(putErr, settings.ErrInvalidValue) {
			t.Errorf("PutIn of an empty secret = %v, want ErrInvalidValue", putErr)
		}

		if _, listErr := f.service.ListIn(ctx, tx, f.ada, settings.ScopeInstance); !errors.Is(listErr,
			settings.ErrForbidden) {
			t.Errorf("ListIn of instance settings by a user = %v, want ErrForbidden", listErr)
		}

		if delErr := f.service.DeleteIn(ctx, tx, f.admin, settings.ScopeInstance, "no.such"); !errors.Is(delErr,
			settings.ErrUnknownSetting) {
			t.Errorf("DeleteIn of an undeclared key = %v, want ErrUnknownSetting", delErr)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("transaction: %v", err)
	}
}

// The event of a change of an instance setting carries the address the administrator acts from, where one is known.
func TestAnInstanceSettingChangeRecordsTheAddressOfItsActor(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := context.Background()
	admin := f.admin
	admin.IP = netip.MustParseAddr("198.51.100.4")

	put(t, f.service, admin, settings.ScopeInstance, "ui.title", `"Draft"`)

	if err := f.service.Delete(ctx, admin, settings.ScopeInstance, "ui.title"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	put(t, f.service, f.admin, settings.ScopeInstance, "ui.title", `"Unknown"`)

	rows, err := f.pool.Query(ctx, `SELECT coalesce(host(ip), '') FROM security_events
		WHERE kind = 'instance_setting_changed' ORDER BY occurred_at, id`)
	if err != nil {
		t.Fatalf("reading the addresses of the events: %v", err)
	}

	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("reading the addresses of the events: %v", err)
	}

	if want := []string{"198.51.100.4", "198.51.100.4", ""}; !slices.Equal(got, want) {
		t.Errorf("addresses of the events = %q, want %q", got, want)
	}
}

func TestIntegerReturnsTheValueInEffect(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	integer := func(scope settings.Scope, owner uuid.UUID, key string) (int64, error) {
		return f.service.Integer(t.Context(), scope, owner, key)
	}

	if got, err := integer(settings.ScopeUser, f.ada.UserID, "ui.pages"); err != nil || got != 3 {
		t.Errorf("Integer without a stored value = %d, %v; want the default 3", got, err)
	}

	if _, err := f.service.Put(t.Context(), f.ada, settings.ScopeUser, "ui.pages", json.RawMessage("7")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	if got, err := integer(settings.ScopeUser, f.ada.UserID, "ui.pages"); err != nil || got != 7 {
		t.Errorf("Integer = %d, %v; want 7", got, err)
	}

	if got, err := integer(settings.ScopeUser, f.bob.UserID, "ui.pages"); err != nil || got != 3 {
		t.Errorf("Integer of another user = %d, %v; want the default 3", got, err)
	}
}

func TestIntegerRefusesWhatIsNoWholeNumberOfAUser(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	_, err := f.service.Integer(t.Context(), settings.ScopeUser, uuid.Nil(), "ui.pages")
	if !errors.Is(err, settings.ErrForbidden) {
		t.Errorf("Integer of no user: %v, want ErrForbidden", err)
	}

	for _, key := range []string{"ui.theme", "ui.token", "ui.unknown"} {
		_, err = f.service.Integer(t.Context(), settings.ScopeUser, f.ada.UserID, key)
		if !errors.Is(err, settings.ErrUnknownSetting) {
			t.Errorf("Integer(%s): %v, want ErrUnknownSetting", key, err)
		}
	}
}

func TestChoiceRefusesWhatIsNoChoiceWithADefault(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	// ui.layout is a choice without a default; the others are no choice at all.
	for _, key := range []string{"ui.layout", "ui.pages", "ui.token", "ui.unknown"} {
		_, err := f.service.Choice(t.Context(), settings.ScopeUser, f.ada.UserID, key)
		if !errors.Is(err, settings.ErrUnknownSetting) {
			t.Errorf("Choice(%s): %v, want ErrUnknownSetting", key, err)
		}
	}
}

// What is written here must stay readable by whoever builds the binding from the stored row again, such as the move of
// secrets to a new key: the scope, the owner as a canonical ID (none for the instance) and the key.
func TestASecretIsBoundToTheScopeOwnerAndKeyOfItsRow(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	put(t, f.service, f.ada, settings.ScopeUser, "ui.token", `"`+tokenValue+`"`)
	put(t, f.service, f.admin, settings.ScopeInstance, "ui.hook", `"`+hookValue+`"`)

	for _, tc := range []struct {
		owner   uuid.UUID
		binding secrets.Binding
		want    string
	}{
		{f.ada.UserID, secrets.Binding{Scope: "user", Owner: f.ada.UserID.String(), Name: "ui.token"}, tokenValue},
		{uuid.Nil(), secrets.Binding{Scope: "instance", Name: "ui.hook"}, hookValue},
	} {
		row, _ := f.row(t, settings.Scope(tc.binding.Scope), tc.owner, tc.binding.Name)
		if row.KeyID == nil {
			t.Fatalf("%s is not stored as a secret", tc.binding.Name)
		}

		got, err := f.keyring.Decrypt(*row.KeyID, row.Ciphertext, tc.binding)
		if err != nil || string(got) != tc.want {
			t.Errorf("Decrypt of %s = %q, %v; want %q", tc.binding.Name, got, err, tc.want)
		}
	}
}

// A change that depends on a setting reads it in its own transaction.
func TestBooleanInReadsInTheTransaction(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := t.Context()

	err := store.NewDB(f.pool).InTx(ctx, func(tx store.Tx) error {
		_, err := f.service.PutIn(ctx, tx, f.ada, settings.ScopeUser, "ui.verbose", json.RawMessage(`true`))
		requireNoError(t, "PutIn", err)

		got, err := f.service.BooleanIn(ctx, tx, settings.ScopeUser, f.ada.UserID, "ui.verbose")
		requireNoError(t, "BooleanIn", err)
		requireEqual(t, "BooleanIn", got, true)

		return nil
	})
	requireNoError(t, "InTx", err)
}

func TestTheReadersOfTextsAndBooleansReturnTheValueInEffect(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)

	// An instance setting has no owner, whatever the caller names.
	text := func() string {
		got, err := f.service.Text(t.Context(), settings.ScopeInstance, f.ada.UserID, "ui.title")
		requireNoError(t, "Text", err)

		return got
	}
	boolean := func(owner settings.Actor) bool {
		got, err := f.service.Boolean(t.Context(), settings.ScopeUser, owner.UserID, "ui.verbose")
		requireNoError(t, "Boolean", err)

		return got
	}

	requireEqual(t, "Text without a stored value", text(), "Apply")
	requireEqual(t, "Boolean without a stored value", boolean(f.ada), false)

	put(t, f.service, f.admin, settings.ScopeInstance, "ui.title", `"Hello"`)
	put(t, f.service, f.ada, settings.ScopeUser, "ui.verbose", `true`)

	requireEqual(t, "Text", text(), "Hello")
	requireEqual(t, "Boolean", boolean(f.ada), true)
	requireEqual(t, "Boolean of another user", boolean(f.bob), false)
}

func TestTheReadersRefuseAnotherTypeNoDefaultAndNoUser(t *testing.T) {
	t.Parallel()

	f := newServiceFixture(t)
	ctx := t.Context()

	_, err := f.service.Boolean(ctx, settings.ScopeUser, uuid.Nil(), "ui.verbose")
	requireError(t, "Boolean of no user", err, settings.ErrForbidden)

	_, err = f.service.Boolean(ctx, settings.ScopeUser, f.ada.UserID, "ui.theme")
	requireError(t, "Boolean of a text", err, settings.ErrUnknownSetting)

	_, err = f.service.Text(ctx, settings.ScopeUser, f.ada.UserID, "ui.title")
	requireError(t, "Text without a default", err, settings.ErrUnknownSetting)
}
