package oidc_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that administrators add, change, enable, disable and delete identity providers, whose
// issuer never changes (001/FR-026), that a provider which is some user's only way to sign in stays (001/FR-030),
// and that each change is recorded with it (001/FR-042).

const (
	instanceURL   = "https://tonesmith.example.com"
	acmeSecret    = "acme-client-secret-1f4e"
	rotatedSecret = "acme-client-secret-rotated-77aa"
	acmeIssuer    = "https://login.example.com/realms/acme"
)

func providerTime() time.Time { return time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC) }

func adminClient() auth.ClientInfo {
	return auth.ClientInfo{UserAgent: "Firefox", IP: netip.MustParseAddr("192.0.2.7")}
}

// providersFixture is the administration of providers on a fresh database, with an administrator who has a password.
type providersFixture struct {
	pool      *pgxpool.Pool
	clock     *clock.FakeClock
	settings  *settings.Service
	providers *oidc.Providers
	admin     uuid.UUID
}

func newProvidersFixture(t *testing.T) *providersFixture {
	t.Helper()
	testutil.RegisterSecret(t, acmeSecret, rotatedSecret)

	pool := testutil.MigratedPool(t)
	f := &providersFixture{pool: pool, clock: clock.NewFakeClock(providerTime())}
	f.settings = f.settingsWithKey(t, "k1")
	f.providers = f.providersOn(f.settings)
	f.admin = f.user(t, "admin@example.com", true)

	return f
}

// settingsWithKey returns a settings service on the database whose one encryption key is made up from id.
func (f *providersFixture) settingsWithKey(t *testing.T, id string) *settings.Service {
	t.Helper()

	key := sha256.Sum256([]byte(id))
	keys := []config.EncryptionKey{{ID: id, Key: key[:]}}
	testutil.RegisterEncryptionKeys(t, keys...)

	keyring, err := secrets.NewKeyring(keys, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	return settings.NewService(settings.Config{
		DB: store.NewDB(f.pool), Registry: settings.Default(), Keyring: keyring, Clock: f.clock,
	})
}

func (f *providersFixture) providersOn(service *settings.Service) *oidc.Providers {
	return oidc.NewProviders(oidc.ProvidersConfig{
		DB: store.NewDB(f.pool), Settings: service, PublicURL: instanceURL, Clock: f.clock,
	})
}

func (f *providersFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()

	if _, err := f.pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func (f *providersFixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()

	var n int
	if err := f.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return n
}

func (f *providersFixture) user(t *testing.T, email string, withPassword bool) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO users (id, email, display_name, status, created_at)
		VALUES ($1, $2, 'Test User', 'active', $3)`, id, email, providerTime())

	if withPassword {
		f.exec(t, "INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, 'hash', $2)",
			id, providerTime())
	}

	return id
}

func (f *providersFixture) passkey(t *testing.T, userID uuid.UUID) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO passkeys (id, user_id, credential_id, credential, name, created_at)
		VALUES ($1, $2, $3, '{}', 'Laptop', $4)`, id, userID, id[:], providerTime())

	return id
}

func (f *providersFixture) link(t *testing.T, userID, providerID uuid.UUID) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO external_identities (id, user_id, provider_id, issuer, subject, linked_at)
		SELECT $1, $2, id, issuer, $3, $4 FROM identity_providers WHERE id = $5`,
		id, userID, userID.String(), providerTime(), providerID)

	return id
}

// session signs userID in and returns the session.
func (f *providersFixture) session(t *testing.T, userID uuid.UUID) auth.Session {
	t.Helper()

	sessions := auth.NewSessions(auth.SessionsConfig{
		DB: store.NewDB(f.pool), Clock: f.clock, Random: clock.RealRandom{},
		IdleTimeout: 24 * time.Hour, AbsoluteTimeout: 48 * time.Hour,
	})

	session, token, err := sessions.Create(context.Background(), userID, adminClient())
	requireNoError(t, err)
	testutil.RegisterSecret(t, token)

	return session
}

// input is a valid configuration of a provider slug, without a client secret.
func input(slug string, enabled bool) oidc.ProviderInput {
	return oidc.ProviderInput{Slug: slug, DisplayName: "Acme Login", ClientID: "tonesmith", Enabled: &enabled}
}

func withSecret(in oidc.ProviderInput, secret string) oidc.ProviderInput {
	in.ClientSecret = &secret

	return in
}

// add adds a provider slug with the client secret acmeSecret.
func (f *providersFixture) add(t *testing.T, slug string, enabled bool) oidc.ProviderView {
	t.Helper()

	view, err := f.providers.Create(context.Background(), f.admin, "https://"+slug+".example.com",
		withSecret(input(slug, enabled), acmeSecret), adminClient())
	if err != nil {
		t.Fatalf("Create %s: %v", slug, err)
	}

	return view
}

func (f *providersFixture) update(id uuid.UUID, in oidc.ProviderInput) error {
	_, err := f.providers.Update(context.Background(), f.admin, id, in, adminClient())

	return err //nolint:wrapcheck // The test reports it as it is.
}

func (f *providersFixture) delete(id uuid.UUID) error {
	return f.providers.Delete( //nolint:wrapcheck // The test reports it as it is.
		context.Background(), f.admin, id, adminClient(),
	)
}

// requireClientSecret checks that the client secret stored for slug is want, or that none is stored when want is empty.
func (f *providersFixture) requireClientSecret(t *testing.T, slug, want string) {
	t.Helper()

	secret, found, err := f.settings.Secret(context.Background(), settings.ScopeInstance, uuid.Nil(),
		"oidc."+slug+".client_secret")
	if err != nil {
		t.Fatalf("reading the client secret of %s: %v", slug, err)
	}

	if secret != want || found != (want != "") {
		t.Errorf("client secret of %s = %q (stored: %v), want %q", slug, secret, found, want)
	}
}

// requireEvents checks the details of the provider_changed events, oldest first, each by the administrator.
func (f *providersFixture) requireEvents(t *testing.T, want ...map[string]string) {
	t.Helper()

	rows, err := f.pool.Query(context.Background(), `SELECT actor_user_id, host(ip), detail FROM security_events
		WHERE kind = 'provider_changed' ORDER BY id`)
	if err != nil {
		t.Fatalf("listing the events: %v", err)
	}

	defer rows.Close()

	got := []map[string]string{}

	for rows.Next() {
		var (
			actor  *uuid.UUID
			ip     string
			detail map[string]string
		)

		if err = rows.Scan(&actor, &ip, &detail); err != nil {
			t.Fatalf("reading an event: %v", err)
		}

		if actor == nil || *actor != f.admin || ip != "192.0.2.7" {
			t.Errorf("provider_changed by %v from %s, want by the administrator from their address", actor, ip)
		}

		got = append(got, detail)
	}

	if !slices.EqualFunc(got, want, func(a, b map[string]string) bool { return reflect.DeepEqual(a, b) }) {
		t.Errorf("provider_changed details = %v, want %v", got, want)
	}

	for _, secret := range []string{acmeSecret, rotatedSecret} {
		if n := f.count(t, "SELECT count(*) FROM security_events WHERE strpos(detail::text, $1) > 0", secret); n != 0 {
			t.Errorf("%d events hold a client secret", n)
		}
	}
}

func change(slug, action string) map[string]string {
	return map[string]string{"provider": slug, "action": action}
}

func requireErrorIs(t *testing.T, err, want error) {
	t.Helper()

	if !errors.Is(err, want) {
		t.Errorf("error = %v, want %v", err, want)
	}
}

func requireNoError(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCreateStoresTheProviderWithItsClientSecretAndRecordsTheChange(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	in := withSecret(input("acme", true), acmeSecret)
	in.DisplayName = "  Acme Login "

	view, err := f.providers.Create(context.Background(), f.admin, acmeIssuer, in, adminClient())
	requireNoError(t, err)

	want := oidc.ProviderView{
		ID: view.ID, Slug: "acme", DisplayName: "Acme Login", Issuer: acmeIssuer, ClientID: "tonesmith",
		Scopes: []string{"openid", "email", "profile"}, Enabled: true, ClientSecretSet: true,
		RedirectURI: instanceURL + "/auth/oidc/acme/callback",
	}
	if !reflect.DeepEqual(view, want) || view.ID == uuid.Nil() {
		t.Errorf("Create = %+v, want %+v", view, want)
	}

	f.requireClientSecret(t, "acme", acmeSecret)
	f.requireEvents(t, change("acme", "created"))

	secretEvents := f.count(t, `SELECT count(*) FROM security_events WHERE kind = 'instance_setting_changed'
		AND detail->>'key' = 'oidc.acme.client_secret'`)
	if secretEvents != 1 {
		t.Errorf("%d events of the stored client secret, want 1", secretEvents)
	}

	list, err := f.providers.List(context.Background(), f.admin)
	requireNoError(t, err)

	if !reflect.DeepEqual(list, []oidc.ProviderView{want}) {
		t.Errorf("List = %+v, want %+v", list, want)
	}
}

func TestCreateWithoutAClientSecretLeavesItUnset(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	in := input("acme", false)
	in.Scopes = []string{"openid", "groups"}

	view, err := f.providers.Create(context.Background(), f.admin, acmeIssuer, in, adminClient())
	requireNoError(t, err)

	if view.ClientSecretSet || view.Enabled || !slices.Equal(view.Scopes, []string{"openid", "groups"}) {
		t.Errorf("Create = %+v, want disabled, with the given scopes and no client secret", view)
	}

	f.requireClientSecret(t, "acme", "")
}

// requireInvalidFields checks that err names exactly fields, in order, each with a message.
func requireInvalidFields(t *testing.T, err error, fields ...string) {
	t.Helper()

	invalid, ok := errors.AsType[oidc.InvalidProviderError](err)
	if !ok || !errors.Is(err, oidc.ErrInvalidProvider) {
		t.Errorf("error = %v, want an InvalidProviderError", err)

		return
	}

	if got := invalid.Fields(); !slices.Equal(got, fields) {
		t.Errorf("invalid fields = %v, want %v", got, fields)
	}

	for field, message := range invalid {
		if message == "" {
			t.Errorf("the error for %s has no message", field)
		}
	}
}

func TestCreateRefusesAnInvalidConfiguration(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)

	for name, tc := range map[string]struct {
		change func(in *oidc.ProviderInput)
		field  string
	}{
		"slug with capitals":          {func(in *oidc.ProviderInput) { in.Slug = "Acme" }, "slug"},
		"slug too long":               {func(in *oidc.ProviderInput) { in.Slug = strings.Repeat("a", 41) }, "slug"},
		"slug with a dot":             {func(in *oidc.ProviderInput) { in.Slug = "a.b" }, "slug"},
		"blank display name":          {func(in *oidc.ProviderInput) { in.DisplayName = "   " }, "display_name"},
		"display name too long":       {func(in *oidc.ProviderInput) { in.DisplayName = strings.Repeat("é", 61) }, "display_name"},
		"control in the display name": {func(in *oidc.ProviderInput) { in.DisplayName = "Ac\nme" }, "display_name"},
		"empty client ID":             {func(in *oidc.ProviderInput) { in.ClientID = "" }, "client_id"},
		"control in the client ID":    {func(in *oidc.ProviderInput) { in.ClientID = "a\x00b" }, "client_id"},
		"client secret that is not UTF-8": {
			func(in *oidc.ProviderInput) { *in = withSecret(*in, "secret-\xff-value") }, "client_secret",
		},
		"empty client secret":          {func(in *oidc.ProviderInput) { *in = withSecret(*in, "") }, "client_secret"},
		"client secret without an end": {func(in *oidc.ProviderInput) { *in = withSecret(*in, strings.Repeat("s", 4097)) }, "client_secret"},
		"no scopes":                    {func(in *oidc.ProviderInput) { in.Scopes = []string{} }, "scopes"},
		"scopes without openid":        {func(in *oidc.ProviderInput) { in.Scopes = []string{"email"} }, "scopes"},
		"scope with a space":           {func(in *oidc.ProviderInput) { in.Scopes = []string{"openid", "a b"} }, "scopes"},
		"empty scope":                  {func(in *oidc.ProviderInput) { in.Scopes = []string{"openid", ""} }, "scopes"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			in := input("acme", true)
			tc.change(&in)

			_, err := f.providers.Create(context.Background(), f.admin, acmeIssuer, in, adminClient())
			requireInvalidFields(t, err, tc.field)
		})
	}

	for name, issuer := range map[string]string{
		"plain HTTP":       "http://login.example.com",
		"no host":          "https:///realms",
		"a port only":      "https://:8443",
		"a query":          "https://login.example.com/?a=b",
		"an empty query":   "https://login.example.com/?",
		"a fragment":       "https://login.example.com/#a",
		"an empty one":     "https://login.example.com/#",
		"credentials":      "https://u:p@login.example.com",
		"relative":         "login.example.com",
		"a trailing space": "https://login.example.com ",
		"not UTF-8":        "https://login.example.com/\xff",
	} {
		t.Run("issuer with "+name, func(t *testing.T) {
			t.Parallel()

			_, err := f.providers.Create(context.Background(), f.admin, issuer, input("acme", true), adminClient())
			requireInvalidFields(t, err, "issuer")
		})
	}
}

func TestCreateRefusesEveryInvalidFieldAtOnceAndStoresNothing(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)

	_, err := f.providers.Create(context.Background(), f.admin, "http://x",
		withSecret(oidc.ProviderInput{Slug: "A", Scopes: []string{}}, ""), adminClient())
	requireInvalidFields(t, err, "client_id", "client_secret", "display_name", "issuer", "scopes", "slug")

	if n := f.count(t, "SELECT (SELECT count(*) FROM identity_providers) + (SELECT count(*) FROM settings)"); n != 0 {
		t.Errorf("%d providers and settings stored, want none", n)
	}

	f.requireEvents(t)
}

func TestCreateRefusesATakenSlugAndKeepsTheOtherProvidersSecret(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	f.add(t, "acme", true)

	_, err := f.providers.Create(context.Background(), f.admin, acmeIssuer,
		withSecret(input("acme", true), rotatedSecret), adminClient())
	requireErrorIs(t, err, oidc.ErrSlugTaken)

	f.requireClientSecret(t, "acme", acmeSecret)
	f.requireEvents(t, change("acme", "created"))
}

func TestUpdateReplacesTheConfigurationAndKeepsTheIssuerAndAnOmittedClientSecret(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	created := f.add(t, "acme", true)
	f.clock.Advance(time.Hour)

	in := input("acme", true)
	in.DisplayName, in.ClientID, in.Scopes = "Acme SSO", "tonesmith-2", []string{"openid"}

	updated, err := f.providers.Update(context.Background(), f.admin, created.ID, in, adminClient())
	requireNoError(t, err)

	want := created
	want.DisplayName, want.ClientID, want.Scopes = "Acme SSO", "tonesmith-2", []string{"openid"}

	if !reflect.DeepEqual(updated, want) {
		t.Errorf("Update = %+v, want %+v", updated, want)
	}

	f.requireClientSecret(t, "acme", acmeSecret)

	timed := f.count(t, "SELECT count(*) FROM identity_providers WHERE created_at = $1 AND updated_at = $2",
		providerTime(), f.clock.Now())
	if timed != 1 {
		t.Error("the provider does not carry the times of its creation and its change")
	}

	requireNoError(t, f.update(created.ID, withSecret(in, rotatedSecret)))
	f.requireClientSecret(t, "acme", rotatedSecret)
	f.requireEvents(t, change("acme", "created"), change("acme", "updated"), change("acme", "updated"))
}

// A client secret is encrypted for the name of its setting, so a new slug needs it encrypted anew.
func TestRenamingTheSlugMovesTheClientSecretAndKeepsTheIdentities(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	created := f.add(t, "acme", true)
	ada := f.user(t, "ada@example.com", true)
	f.link(t, ada, created.ID)

	updated, err := f.providers.Update(
		context.Background(),
		f.admin,
		created.ID,
		input("acme-sso", true),
		adminClient(),
	)
	requireNoError(t, err)

	if updated.Slug != "acme-sso" || updated.RedirectURI != instanceURL+"/auth/oidc/acme-sso/callback" ||
		!updated.ClientSecretSet {
		t.Errorf("Update = %+v, want renamed with the client secret moved", updated)
	}

	f.requireClientSecret(t, "acme-sso", acmeSecret)
	f.requireClientSecret(t, "acme", "")

	if n := f.count(t, "SELECT count(*) FROM external_identities WHERE provider_id = $1", created.ID); n != 1 {
		t.Errorf("%d identities of the renamed provider, want 1", n)
	}

	renamed := change("acme-sso", "updated")
	renamed["previous_slug"] = "acme"
	f.requireEvents(t, change("acme", "created"), renamed)

	// A rename with a new secret leaves none behind either, and one without any stored moves nothing.
	requireNoError(t, f.update(created.ID, withSecret(input("acme", true), rotatedSecret)))
	f.requireClientSecret(t, "acme", rotatedSecret)
	f.requireClientSecret(t, "acme-sso", "")

	f.exec(t, "DELETE FROM settings WHERE key = 'oidc.acme.client_secret'")
	requireNoError(t, f.update(created.ID, input("acme-sso", true)))
	f.requireClientSecret(t, "acme-sso", "")
}

// holdEvents keeps every change from recording its event, and so from committing, until the returned func is called.
func (f *providersFixture) holdEvents(t *testing.T) func() {
	t.Helper()

	tx, err := f.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })

	if _, err = tx.Exec(context.Background(), "LOCK TABLE security_events IN EXCLUSIVE MODE"); err != nil {
		t.Fatalf("locking the events: %v", err)
	}

	return func() {
		if err := tx.Rollback(context.Background()); err != nil {
			t.Fatalf("Rollback: %v", err)
		}
	}
}

// inTurn runs first and, once it waits to commit, second, which waits for it; then it lets both go on.
func (f *providersFixture) inTurn(t *testing.T, first, second func() error) (firstErr, secondErr error) {
	t.Helper()

	var wg sync.WaitGroup

	release := f.holdEvents(t)

	wg.Go(func() { firstErr = first() })
	testutil.AwaitLockWaiters(t, f.pool, 1)
	wg.Go(func() { secondErr = second() })
	testutil.AwaitLockWaiters(t, f.pool, 2)
	release()
	wg.Wait()

	return firstErr, secondErr
}

// A change that comes while the provider is being renamed waits for the new slug, under which the client secret is by
// then: otherwise the secret would stay behind.
func TestAChangeDuringARenameTakesTheClientSecretAlong(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		change func(f *providersFixture, id uuid.UUID) error
		secret string // stored under the old slug afterwards
	}{
		"an update that still has the old slug": {func(f *providersFixture, id uuid.UUID) error {
			return f.update(id, input("acme", true))
		}, acmeSecret},
		"a deletion": {(*providersFixture).delete, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newProvidersFixture(t)
			id := f.add(t, "acme", true).ID

			renameErr, changeErr := f.inTurn(t,
				func() error { return f.update(id, input("acme-sso", true)) },
				func() error { return tc.change(f, id) })
			if renameErr != nil || changeErr != nil {
				t.Fatalf("the rename: %v; the change: %v; want both to succeed", renameErr, changeErr)
			}

			f.requireClientSecret(t, "acme", tc.secret)
			f.requireClientSecret(t, "acme-sso", "")
		})
	}
}

// A form that was opened before another administrator disabled the provider must not enable it again.
func TestUpdateWithoutEnabledKeepsWhetherTheProviderIsEnabled(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)

	for slug, enabled := range map[string]bool{"on": true, "off": false} {
		created := f.add(t, slug, enabled)
		change := input(slug, enabled)
		change.Enabled = nil

		updated, err := f.providers.Update(t.Context(), f.admin, created.ID, change, adminClient())
		if err != nil || updated.Enabled != enabled {
			t.Errorf("Update of the provider %s: enabled = %t, error %v", slug, updated.Enabled, err)
		}
	}
}

func TestUpdateRefusesAnUnknownProviderATakenSlugAndAnInvalidConfiguration(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	f.add(t, "acme", true)
	other := f.add(t, "other", true)

	requireErrorIs(t, f.update(uuid.NewV7(), input("new", true)), oidc.ErrProviderNotFound)
	requireErrorIs(t, f.update(uuid.NewV7(), input("new", false)), oidc.ErrProviderNotFound)
	requireErrorIs(t, f.update(other.ID, withSecret(input("acme", true), rotatedSecret)), oidc.ErrSlugTaken)

	// The fields are checked first, before the provider is looked up.
	invalid := input("other", true)
	invalid.ClientID = ""
	requireInvalidFields(t, f.update(other.ID, invalid), "client_id")
	requireInvalidFields(t, f.update(uuid.NewV7(), invalid), "client_id")

	f.requireClientSecret(t, "acme", acmeSecret)
	f.requireClientSecret(t, "other", acmeSecret)
	f.requireEvents(t, change("acme", "created"), change("other", "created"))
}

func TestDeleteRemovesTheProviderItsIdentitiesAndItsClientSecret(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	created := f.add(t, "acme", true)
	f.link(t, f.user(t, "ada@example.com", true), created.ID)

	requireNoError(t, f.delete(created.ID))

	left := f.count(t, `SELECT (SELECT count(*) FROM identity_providers) +
		(SELECT count(*) FROM external_identities) + (SELECT count(*) FROM settings)`)
	if left != 0 {
		t.Errorf("%d providers, identities and settings left, want none", left)
	}

	f.requireEvents(t, change("acme", "created"), change("acme", "deleted"))
	requireErrorIs(t, f.delete(created.ID), oidc.ErrProviderNotFound)
}

// withdrawals are the two changes that stop a provider signing people in.
func withdrawals() map[string]func(f *providersFixture, id uuid.UUID, slug string) error {
	return map[string]func(f *providersFixture, id uuid.UUID, slug string) error{
		"disabling": func(f *providersFixture, id uuid.UUID, slug string) error {
			return f.update(id, input(slug, false))
		},
		"deleting": func(f *providersFixture, id uuid.UUID, _ string) error { return f.delete(id) },
	}
}

// Whoever got in through the provider must not stay in without it.
func TestWithdrawingAProviderEndsTheSessionsOfItsUsers(t *testing.T) {
	t.Parallel()

	for name, withdraw := range withdrawals() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newProvidersFixture(t)
			provider := f.add(t, "acme", true)
			ada, bob := f.user(t, "ada@example.com", true), f.user(t, "bob@example.com", true)
			f.link(t, ada, provider.ID)
			f.link(t, f.admin, provider.ID)

			for _, user := range []uuid.UUID{ada, bob, f.admin} {
				f.session(t, user)
			}

			requireNoError(t, withdraw(f, provider.ID, "acme"))

			for user, want := range map[uuid.UUID]int{ada: 0, bob: 1, f.admin: 1} {
				if n := f.count(t, "SELECT count(*) FROM sessions WHERE user_id = $1", user); n != want {
					t.Errorf("%d sessions of %v, want %d", n, user, want)
				}
			}
		})
	}
}

func TestAProviderThatIsSomeonesOnlyWayToSignInStays(t *testing.T) {
	t.Parallel()

	for name, withdraw := range withdrawals() {
		for wayName, tc := range map[string]struct {
			arrange func(t *testing.T, f *providersFixture, userID uuid.UUID)
			want    error
		}{
			"nothing else": {want: auth.ErrLastSignInMethod},
			"a disabled provider besides": {func(t *testing.T, f *providersFixture, userID uuid.UUID) {
				t.Helper()
				f.link(t, userID, f.add(t, "off", false).ID)
			}, auth.ErrLastSignInMethod},
			"an enabled provider besides": {arrange: func(t *testing.T, f *providersFixture, userID uuid.UUID) {
				t.Helper()
				f.link(t, userID, f.add(t, "other", true).ID)
			}},
			"a password": {arrange: func(t *testing.T, f *providersFixture, userID uuid.UUID) {
				t.Helper()
				f.exec(t, "INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, 'h', $2)",
					userID, providerTime())
			}},
			"a passkey": {arrange: func(t *testing.T, f *providersFixture, userID uuid.UUID) {
				t.Helper()
				f.passkey(t, userID)
			}},
			// A disabled account signs in by no way at all, so no provider is its way in.
			"a disabled account": {arrange: func(t *testing.T, f *providersFixture, userID uuid.UUID) {
				t.Helper()
				f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", userID)
			}},
		} {
			t.Run(name+" with "+wayName, func(t *testing.T) {
				t.Parallel()

				f := newProvidersFixture(t)
				acme := f.add(t, "acme", true)
				grace := f.user(t, "grace@example.com", false)
				f.link(t, grace, acme.ID)

				if tc.arrange != nil {
					tc.arrange(t, f, grace)
				}

				err := withdraw(f, acme.ID, "acme")
				if tc.want == nil {
					requireNoError(t, err)

					return
				}

				requireErrorIs(t, err, tc.want)

				kept := f.count(t, `SELECT count(*) FROM identity_providers p
					JOIN external_identities i ON i.provider_id = p.id WHERE p.id = $1 AND p.enabled`, acme.ID)
				if kept != 1 {
					t.Error("the refused change did not leave the provider as it was")
				}

				f.requireClientSecret(t, "acme", acmeSecret)

				recorded := f.count(t, `SELECT count(*) FROM security_events
					WHERE kind = 'provider_changed' AND detail->>'action' <> 'created'`)
				if recorded != 0 {
					t.Errorf("%d events of the refused change, want none", recorded)
				}
			})
		}
	}
}

// While password sign-in is off a password is no way in.
func TestWhilePasswordSignInIsOffAPasswordDoesNotCount(t *testing.T) {
	t.Parallel()

	for name, withdraw := range withdrawals() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newProvidersFixture(t)
			acme := f.add(t, "acme", true)
			f.add(t, "other", true)
			ada := f.user(t, "ada@example.com", true)
			f.link(t, ada, acme.ID)
			f.passwordSignIn(t, false)

			requireErrorIs(t, withdraw(f, acme.ID, "acme"), auth.ErrLastSignInMethod)

			f.passkey(t, ada)
			requireNoError(t, withdraw(f, acme.ID, "acme"))
		})
	}
}

func (f *providersFixture) passwordSignIn(t *testing.T, on bool) {
	t.Helper()

	f.exec(t, "INSERT INTO settings (scope, key, value, updated_at) VALUES ('instance', $1, to_jsonb($2::boolean), $3)",
		settings.PasswordSignInKey, on, providerTime())
}

func TestWhilePasswordSignInIsOffTheLastEnabledProviderStays(t *testing.T) {
	t.Parallel()

	for name, withdraw := range withdrawals() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newProvidersFixture(t)
			acme := f.add(t, "acme", true)
			off := f.add(t, "off", false)
			f.passwordSignIn(t, false)

			requireErrorIs(t, withdraw(f, acme.ID, "acme"), auth.ErrPasswordSignInOff)

			// A change that keeps it signing people in is not refused, nor is one of a provider that signs in nobody.
			requireNoError(t, f.update(acme.ID, input("acme", true)))
			requireNoError(t, withdraw(f, off.ID, "off"))

			f.add(t, "other", true)
			requireNoError(t, withdraw(f, acme.ID, "acme"))
		})
	}
}

// Deleting a provider removes its identities, and with them the way back in that enabling it again would give.
func TestDeletingADisabledProviderLeavesNobodyWithoutAWayToSignIn(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	old := f.add(t, "old", false)
	grace := f.user(t, "grace@example.com", false)
	f.link(t, grace, old.ID)

	requireErrorIs(t, f.delete(old.ID), auth.ErrLastSignInMethod)

	f.passkey(t, grace)
	requireNoError(t, f.delete(old.ID))
}

// An identity that is linked while a change waits for the users counts as much as one that was there before.
func TestAUserWhoLinksWhileAProviderChangeWaitsIsNotLeftOut(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	acme := f.add(t, "acme", true)
	ada := f.user(t, "ada@example.com", true)
	f.link(t, ada, acme.ID)

	blocker, err := f.pool.Begin(context.Background())
	requireNoError(t, err)

	t.Cleanup(func() { _ = blocker.Rollback(context.Background()) })

	_, err = blocker.Exec(context.Background(), "SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE", ada)
	requireNoError(t, err)

	var (
		wg        sync.WaitGroup
		deleteErr error
	)

	wg.Go(func() { deleteErr = f.delete(acme.ID) })
	testutil.AwaitLockWaiters(t, f.pool, 1)
	f.link(t, f.user(t, "grace@example.com", false), acme.ID)
	requireNoError(t, blocker.Rollback(context.Background()))
	wg.Wait()

	requireErrorIs(t, deleteErr, auth.ErrLastSignInMethod)
}

// Of two changes that each take away one of the last two enabled providers, the later sees what the earlier left.
func TestTwoProviderChangesAtOnceKeepOneEnabledWhilePasswordSignInIsOff(t *testing.T) {
	t.Parallel()

	for name, withdraw := range withdrawals() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newProvidersFixture(t)
			acme := f.add(t, "acme", true)
			other := f.add(t, "other", true)
			f.passwordSignIn(t, false)

			firstErr, secondErr := f.inTurn(t,
				func() error { return withdraw(f, acme.ID, "acme") },
				func() error { return withdraw(f, other.ID, "other") })

			requireNoError(t, firstErr)
			requireErrorIs(t, secondErr, auth.ErrPasswordSignInOff)
		})
	}
}

// removals sets a user up with a way of their own beside an identity at acme, and returns how they remove it.
func (f *providersFixture) removals(t *testing.T) map[string]func(userID, session uuid.UUID) func() error {
	t.Helper()

	sessions := auth.NewSessions(auth.SessionsConfig{
		DB: store.NewDB(f.pool), Clock: f.clock, Random: clock.NewFakeRandom(),
		IdleTimeout: 24 * time.Hour, AbsoluteTimeout: 48 * time.Hour,
	})
	authenticators := auth.NewAuthenticators(auth.AuthenticatorsConfig{
		DB: store.NewDB(f.pool), Settings: f.settings, Clock: f.clock, Random: clock.NewFakeRandom(),
	})
	passkeys, err := passkey.New(passkey.Config{
		DB: store.NewDB(f.pool), Sessions: sessions, Settings: f.settings, PublicURL: instanceURL, Clock: f.clock,
		Random: clock.NewFakeRandom(),
	})
	requireNoError(t, err)

	flows := oidc.NewFlows(oidc.FlowsConfig{DB: store.NewDB(f.pool), Settings: f.settings, Clock: f.clock})

	return map[string]func(userID, session uuid.UUID) func() error{
		"the password": func(userID, id uuid.UUID) func() error {
			f.exec(t, "INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, 'h', $2)",
				userID, providerTime())

			return func() error {
				return authenticators.RemovePassword(context.Background(), userID, id, adminClient())
			}
		},
		"a passkey": func(userID, id uuid.UUID) func() error {
			passkeyID := f.passkey(t, userID)

			return func() error {
				return passkeys.Remove(context.Background(), userID, id, passkeyID, adminClient())
			}
		},
		"an identity": func(userID, id uuid.UUID) func() error {
			identity := f.link(t, userID, f.add(t, "other", true).ID)

			return func() error {
				return flows.Unlink(context.Background(), auth.Session{ID: id, UserID: userID}, identity, adminClient())
			}
		},
	}
}

// A removal of a way to sign in and a change of the user's provider decide one at a time: whichever comes second sees
// what the first did, so they cannot together leave the user without a way in.
func TestARemovalBesideAProviderChangeLeavesAWayToSignIn(t *testing.T) {
	t.Parallel()

	for _, way := range []string{"the password", "a passkey", "an identity"} {
		for name, withdraw := range withdrawals() {
			for _, removalFirst := range []bool{true, false} {
				order := map[bool]string{true: ", the removal first", false: ", the change first"}[removalFirst]

				t.Run("removing "+way+" beside "+name+order, func(t *testing.T) {
					t.Parallel()

					f := newProvidersFixture(t)
					acme := f.add(t, "acme", true)
					grace := f.user(t, "grace@example.com", false)
					f.link(t, grace, acme.ID)
					remove := f.removals(t)[way](grace, f.session(t, grace).ID)
					f.admin = grace // who changes the provider keeps their session, so only the way in is in question
					changeProvider := func() error { return withdraw(f, acme.ID, "acme") }

					first, second := changeProvider, remove
					if removalFirst {
						first, second = remove, changeProvider
					}

					firstErr, secondErr := f.inTurn(t, first, second)
					requireNoError(t, firstErr)
					requireErrorIs(t, secondErr, auth.ErrLastSignInMethod)
				})
			}
		}
	}
}

// Deleting a linked user and changing the provider wait for one another instead of deadlocking.
func TestDeletingALinkedUserBesideAProviderChange(t *testing.T) {
	t.Parallel()

	for name, withdraw := range withdrawals() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newProvidersFixture(t)
			acme := f.add(t, "acme", true)
			ada := f.user(t, "ada@example.com", true)
			f.link(t, ada, acme.ID)

			changeErr, deleteErr := f.inTurn(t,
				func() error { return withdraw(f, acme.ID, "acme") },
				func() error {
					_, err := f.pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", ada)

					return err //nolint:wrapcheck // The test reports it as it is.
				})

			requireNoError(t, changeErr)
			requireNoError(t, deleteErr)
		})
	}
}

func TestEnabledListsThePublicFieldsOfTheEnabledProviders(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	f.add(t, "off", false)

	for slug, name := range map[string]string{"zeta": "Acme Login", "acme": "Zeta Login"} {
		in := input(slug, true)
		in.DisplayName = name

		_, err := f.providers.Create(context.Background(), f.admin, acmeIssuer, in, adminClient())
		requireNoError(t, err)
	}

	enabled, err := f.providers.Enabled(context.Background())
	requireNoError(t, err)

	want := []oidc.PublicProvider{{Slug: "zeta", DisplayName: "Acme Login"}, {Slug: "acme", DisplayName: "Zeta Login"}}
	if !reflect.DeepEqual(enabled, want) {
		t.Errorf("Enabled = %+v, want %+v", enabled, want)
	}
}

func TestConfigurationHandsAnEnabledProviderWithItsSecretToTheVerifier(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	created := f.add(t, "acme", true)

	id, provider, err := f.providers.Configuration(context.Background(), "acme")
	requireNoError(t, err)

	want := oidc.Provider{
		Issuer: "https://acme.example.com", ClientID: "tonesmith", ClientSecret: acmeSecret,
		Scopes: []string{"openid", "email", "profile"}, RedirectURL: instanceURL + "/auth/oidc/acme/callback",
	}
	if id != created.ID || !reflect.DeepEqual(provider, want) {
		t.Errorf("Configuration = %v, %v, %v, want the stored configuration", id, provider.Scopes, provider.RedirectURL)
	}
}

func TestConfigurationRefusesWhatCannotSignIn(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	f.add(t, "acme", true)
	f.add(t, "off", false)

	_, err := f.providers.Create(context.Background(), f.admin, acmeIssuer, input("bare", true), adminClient())
	requireNoError(t, err)

	for _, slug := range []string{"off", "unknown", ""} {
		_, _, err = f.providers.Configuration(context.Background(), slug)
		requireErrorIs(t, err, oidc.ErrProviderNotFound)
	}

	_, _, err = f.providers.Configuration(context.Background(), "bare")
	requireErrorIs(t, err, oidc.ErrClientSecretMissing)
	requireErrorIs(t, err, oidc.ErrProviderUnavailable)

	// The key that the secret was encrypted under is gone.
	_, _, err = f.providersOn(f.settingsWithKey(t, "k2")).Configuration(context.Background(), "acme")
	requireErrorIs(t, err, oidc.ErrClientSecretMissing)

	if err != nil && !strings.Contains(err.Error(), "acme") {
		t.Errorf("error %q does not name the provider", err)
	}
}

func TestAControlCharacterInTheClientIDIsNamed(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	in := input("acme", true)
	in.ClientID = "tonesmith\n"

	_, err := f.providers.Create(context.Background(), f.admin, acmeIssuer, in, adminClient())

	invalid, ok := errors.AsType[oidc.InvalidProviderError](err)
	if !ok || !strings.Contains(invalid["client_id"], "control characters") {
		t.Errorf("error = %v, %v; want the client ID refused for its control characters", err, invalid)
	}
}

// A secret that does not decrypt under its own key is no usable secret, and cannot move with a rename.
func TestAClientSecretThatDoesNotDecrypt(t *testing.T) {
	t.Parallel()

	f := newProvidersFixture(t)
	created := f.add(t, "acme", true)
	f.exec(t, `UPDATE settings SET ciphertext = decode(repeat('00', 48), 'hex')
		WHERE key = 'oidc.acme.client_secret'`)

	_, _, err := f.providers.Configuration(context.Background(), "acme")
	requireErrorIs(t, err, oidc.ErrClientSecretMissing)
	requireErrorIs(t, err, secrets.ErrDecrypt)

	requireInvalidFields(t, f.update(created.ID, input("acme-sso", true)), "client_secret")

	// A new one replaces it, with the rename.
	requireNoError(t, f.update(created.ID, withSecret(input("acme-sso", true), rotatedSecret)))
	f.requireClientSecret(t, "acme-sso", rotatedSecret)
}
