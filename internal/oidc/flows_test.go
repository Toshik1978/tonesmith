package oidc_test

// The tests in this file prove 001/FR-021, 001/FR-027, 001/FR-028, 001/FR-029 and 001/FR-032.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

const (
	flowPublicURL = "https://tonesmith.example.com"
	corpSlug      = "corp"
	adminAddress  = "admin@example.com"
	inviteeEmail  = "newcomer@example.com"
	// fakeEmail is the email the fake provider reports for its default user.
	fakeEmail = "user@example.com"
	// storedHash stands for a password hash; these tests never check a password.
	storedHash = "$argon2id$v=19$m=64,t=1,p=1$c2FsdA$aGFzaA"
)

// testClient is the browser that runs every flow in these tests.
func testClient() auth.ClientInfo {
	return auth.ClientInfo{UserAgent: "Test Browser", IP: netip.MustParseAddr("192.0.2.10")}
}

type flowFixture struct {
	pool     *pgxpool.Pool
	queries  *dbq.Queries
	clock    *clock.FakeClock
	fake     *fakeoidc.Provider
	settings *settings.Service
	sessions *auth.Sessions
	links    *accounts.Links
	flows    *oidc.Flows
	config   oidc.FlowsConfig // what flows was built from
	admin    uuid.UUID
	provider dbq.IdentityProvider
}

// newFlowFixture returns the flow service on a fresh database with one enabled provider, corp, backed by a fake
// provider whose client secret is stored as the instance secret setting.
func newFlowFixture(t *testing.T) *flowFixture {
	t.Helper()

	pool := testutil.MigratedPool(t)
	clk := clock.NewFakeClock(startedAt())
	random := clock.NewFakeRandom()
	f := &flowFixture{pool: pool, queries: dbq.New(pool), clock: clk, fake: fakeoidc.New(t, clk)}

	verifier, err := oidc.NewVerifier(oidc.Config{
		Logger: testutil.NewLogCapture(t).Logger(), Clock: clk, HTTPClient: f.fake.Client(),
		RequestTimeout: requestTimeout, RetryBaseDelay: time.Millisecond, RetryMaxDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}

	policy, err := auth.NewPasswordPolicy()
	if err != nil {
		t.Fatalf("NewPasswordPolicy: %v", err)
	}

	f.settings = settings.NewService(settings.Config{
		DB: store.NewDB(pool), Registry: settings.Default(), Keyring: newKeyring(t), Clock: clk,
	})
	f.sessions = auth.NewSessions(auth.SessionsConfig{
		DB: store.NewDB(
			pool,
		),
		Clock:           clk,
		Random:          random,
		IdleTimeout:     14 * 24 * time.Hour,
		AbsoluteTimeout: 30 * 24 * time.Hour,
	})
	f.links = accounts.NewLinks(accounts.LinksConfig{
		DB:     store.NewDB(pool),
		Admins: accounts.NewAdmins([]string{adminAddress}),
		Hasher: auth.NewHasher(
			random,
			auth.HashParams{Memory: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32},
			1,
		),
		Policy:    policy,
		Sessions:  f.sessions,
		PublicURL: flowPublicURL,
		InviteTTL: 7 * 24 * time.Hour,
		ResetTTL:  24 * time.Hour,
		Clock:     clk,
		Random:    random,
	})
	f.config = oidc.FlowsConfig{
		DB:        store.NewDB(pool),
		Verifier:  verifier,
		Providers: f.providers(),
		Settings:  f.settings,
		Sessions:  f.sessions,
		Links:     f.links,
		Clock:     clk,
		Random:    random,
	}
	f.flows = oidc.NewFlows(f.config)

	f.admin = f.user(t, adminAddress, true)
	f.provider = f.addProvider(t, corpSlug, f.fake.Issuer(), true)
	f.putClientSecret(t, corpSlug, fakeoidc.ClientSecret)

	return f
}

// providers returns the administration of providers on the database of f.
func (f *flowFixture) providers() *oidc.Providers {
	return oidc.NewProviders(oidc.ProvidersConfig{
		DB: store.NewDB(f.pool), Settings: f.settings, PublicURL: flowPublicURL, Clock: f.clock,
	})
}

// disableProvider turns corp off, whatever that leaves its users.
func (f *flowFixture) disableProvider(t *testing.T) {
	t.Helper()

	if _, err := f.pool.Exec(context.Background(), "UPDATE identity_providers SET enabled = false"); err != nil {
		t.Errorf("disabling the provider: %v", err)
	}
}

// passwordSignIn stores whether password sign-in is on.
func (f *flowFixture) passwordSignIn(t *testing.T, on bool) {
	t.Helper()

	_, err := f.pool.Exec(context.Background(), "DELETE FROM settings WHERE key = $1", settings.PasswordSignInKey)
	if err != nil {
		t.Fatalf("forgetting the password sign-in switch: %v", err)
	}

	_, err = f.pool.Exec(context.Background(), `
		INSERT INTO settings (scope, key, value, updated_at) VALUES ('instance', $1, to_jsonb($2::boolean), $3)
`,
		settings.PasswordSignInKey, on, f.clock.Now())
	if err != nil {
		t.Fatalf("storing the password sign-in switch: %v", err)
	}
}

// withPasskey gives userID a passkey.
func (f *flowFixture) withPasskey(t *testing.T, userID uuid.UUID) {
	t.Helper()

	id := uuid.NewV7()

	_, err := f.pool.Exec(context.Background(), `INSERT INTO passkeys
		(id, user_id, credential_id, credential, name, created_at) VALUES ($1, $2, $3, '{}', 'Laptop', $4)`,
		id, userID, id[:], f.clock.Now())
	if err != nil {
		t.Fatalf("storing a passkey: %v", err)
	}
}

// newKeyring returns a keyring with one made-up key.
func newKeyring(t *testing.T) *secrets.Keyring {
	t.Helper()

	key := sha256.Sum256([]byte("k1"))
	keys := []config.EncryptionKey{{ID: "k1", Key: key[:]}}
	testutil.RegisterEncryptionKeys(t, keys...)

	keyring, err := secrets.NewKeyring(keys, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	return keyring
}

// addProvider stores a provider for issuer under slug.
func (f *flowFixture) addProvider(t *testing.T, slug, issuer string, enabled bool) dbq.IdentityProvider {
	t.Helper()

	provider, err := f.queries.CreateIdentityProvider(context.Background(), dbq.CreateIdentityProviderParams{
		ID: uuid.NewV7(), Slug: slug, DisplayName: "Corp ID", Issuer: issuer,
		ClientID: fakeoidc.ClientID, Scopes: []string{"openid", "email", "profile"}, Enabled: enabled,
		CreatedAt: startedAt(),
	})
	if err != nil {
		t.Fatalf("CreateIdentityProvider(%q): %v", slug, err)
	}

	return provider
}

// putClientSecret stores secret as the client secret of the provider slug.
func (f *flowFixture) putClientSecret(t *testing.T, slug, secret string) {
	t.Helper()

	testutil.RegisterSecret(t, secret)

	raw, err := json.Marshal(secret)
	if err != nil {
		t.Fatalf("encoding the secret: %v", err)
	}

	// A client secret is stored in the transaction that changes its provider, as Providers does.
	err = pgx.BeginFunc(context.Background(), f.pool, func(tx pgx.Tx) error {
		_, putErr := f.settings.PutIn(context.Background(), tx, settings.Actor{UserID: f.admin, Admin: true},
			settings.ScopeInstance, "oidc."+slug+".client_secret", raw)

		return putErr //nolint:wrapcheck // reported below
	})
	if err != nil {
		t.Fatalf("storing the client secret of %s: %v", slug, err)
	}
}

// user creates an active user, with a password credential when withPassword, and returns its ID.
func (f *flowFixture) user(t *testing.T, email string, withPassword bool) uuid.UUID {
	t.Helper()

	ctx := context.Background()

	userID := uuid.NewV7()

	err := f.queries.CreateUser(ctx, dbq.CreateUserParams{
		ID: userID, Email: email, DisplayName: "Someone", CreatedAt: startedAt(),
	})
	if err != nil {
		t.Fatalf("CreateUser(%q): %v", email, err)
	}

	if withPassword {
		err = f.queries.UpsertPasswordCredential(ctx, dbq.UpsertPasswordCredentialParams{
			UserID: userID, Hash: storedHash, UpdatedAt: startedAt(),
		})
		if err != nil {
			t.Fatalf("UpsertPasswordCredential: %v", err)
		}
	}

	return userID
}

// session signs userID in and returns the session.
func (f *flowFixture) session(t *testing.T, userID uuid.UUID) *auth.Session {
	t.Helper()

	session, token, err := f.sessions.Create(context.Background(), userID, testClient())
	if err != nil {
		t.Fatalf("Sessions.Create: %v", err)
	}

	testutil.RegisterSecret(t, token)

	return &session
}

// linkIdentity links the identity subject at provider to userID directly in the database.
func (f *flowFixture) linkIdentity(
	t *testing.T,
	userID uuid.UUID,
	provider dbq.IdentityProvider,
	subject string,
) dbq.ExternalIdentity {
	t.Helper()

	identity := dbq.ExternalIdentity{
		ID: uuid.NewV7(), UserID: userID, ProviderID: provider.ID, Issuer: provider.Issuer, Subject: subject,
		LinkedAt: startedAt(),
	}

	err := f.queries.CreateExternalIdentity(context.Background(), dbq.CreateExternalIdentityParams{
		ID: identity.ID, UserID: userID, ProviderID: provider.ID, Issuer: provider.Issuer, Subject: subject,
		LinkedAt: identity.LinkedAt,
	})
	if err != nil {
		t.Fatalf("CreateExternalIdentity(%q): %v", subject, err)
	}

	return identity
}

// issuedInvite is an invite as its invitee's browser holds it: the ID the server tells and the token of the link.
type issuedInvite struct {
	id    uuid.UUID
	token string
}

// issuing returns admin with a new session to issue links from, or the operator for [uuid.Nil].
func (f *flowFixture) issuing(t *testing.T, admin uuid.UUID) accounts.Issuer {
	t.Helper()

	if admin == uuid.Nil() {
		return accounts.Issuer{}
	}

	session, token, err := f.sessions.Create(context.Background(), admin, auth.ClientInfo{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	testutil.RegisterSecret(t, token)

	return accounts.Issuer{UserID: admin, SessionID: session.ID}
}

// invite issues an invite for email and returns it.
func (f *flowFixture) invite(t *testing.T, email string) issuedInvite {
	t.Helper()

	link, linkURL, err := f.links.IssueInvite(context.Background(), f.issuing(t, f.admin), email, testClient())
	if err != nil {
		t.Fatalf("IssueInvite(%q): %v", email, err)
	}

	_, token, _ := strings.Cut(linkURL, "#")
	testutil.RegisterSecret(t, token)

	return issuedInvite{id: link.ID, token: token}
}

// providerCallback is what the provider sends the browser back with.
type providerCallback struct {
	code, state string
}

// authorize starts a flow and plays the browser at the provider up to the callback.
func (f *flowFixture) authorize(t *testing.T, input oidc.StartInput) providerCallback {
	t.Helper()

	authURL, _, err := f.flows.Start(context.Background(), input)
	if err != nil {
		t.Fatalf("Start(%s): %v", input.Intent, err)
	}

	registerFlowSecrets(t, authURL)

	code, state, err := f.fake.Authorize(context.Background(), authURL)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	return providerCallback{code: code, state: state}
}

// finish brings cb back to the corp callback from a browser signed in with session (nil when signed out).
func (f *flowFixture) finish(t *testing.T, cb providerCallback, session *auth.Session) (oidc.Completion, error) {
	t.Helper()

	return f.flows.Finish(context.Background(), oidc.CallbackInput{ //nolint:wrapcheck // compared with sentinels
		ProviderSlug: corpSlug, State: cb.state, Code: cb.code, Session: session, Bound: true, Client: testClient(),
	})
}

// run starts a flow with input and finishes it from a browser signed in with session.
func (f *flowFixture) run(t *testing.T, input oidc.StartInput, session *auth.Session) (oidc.Completion, error) {
	t.Helper()

	return f.finish(t, f.authorize(t, input), session)
}

// registerFlowSecrets registers the state and nonce a flow sends to the provider in authURL.
func registerFlowSecrets(t *testing.T, authURL string) {
	t.Helper()

	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parsing the authorization URL: %v", err)
	}

	testutil.RegisterSecret(t, parsed.Query().Get("state"), parsed.Query().Get("nonce"))
}

func signInInput() oidc.StartInput {
	return oidc.StartInput{ProviderSlug: corpSlug, Intent: oidc.IntentSignIn}
}

func linkInput(session *auth.Session) oidc.StartInput {
	return oidc.StartInput{ProviderSlug: corpSlug, Intent: oidc.IntentLink, Session: session}
}

func inviteInput(invite issuedInvite) oidc.StartInput {
	return oidc.StartInput{ProviderSlug: corpSlug, Intent: oidc.IntentInvite, InviteToken: invite.token}
}

// flowEvent is what the tests compare of a security event.
type flowEvent struct {
	Kind           string
	Actor, Target  *uuid.UUID
	HasTargetEmail bool
	IP             *netip.Addr
	Detail         map[string]any
}

// events returns the security events of the given kinds, oldest first.
func (f *flowFixture) events(t *testing.T, kinds ...string) []flowEvent {
	t.Helper()

	rows, err := f.pool.Query(context.Background(), `
		SELECT kind, actor_user_id, target_user_id, target_email IS NOT NULL, ip, detail
		FROM security_events WHERE kind = ANY ($1) ORDER BY occurred_at, id`, kinds)
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (flowEvent, error) {
		var (
			event  flowEvent
			detail []byte
		)

		scanErr := row.Scan(&event.Kind, &event.Actor, &event.Target, &event.HasTargetEmail, &event.IP, &detail)
		if scanErr != nil {
			return event, fmt.Errorf("scanning: %w", scanErr)
		}

		if decodeErr := json.Unmarshal(detail, &event.Detail); decodeErr != nil {
			return event, fmt.Errorf("decoding the detail: %w", decodeErr)
		}

		return event, nil
	})
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	return events
}

// eventText returns every stored security event as text, to check what none of them may contain.
func (f *flowFixture) eventText(t *testing.T) string {
	t.Helper()

	var text string

	err := f.pool.QueryRow(context.Background(),
		"SELECT coalesce(string_agg(to_jsonb(security_events)::text, ' '), '') FROM security_events").Scan(&text)
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	return text
}

// identities returns the identities linked to userID.
func (f *flowFixture) identities(t *testing.T, userID uuid.UUID) []dbq.ListExternalIdentitiesForUserRow {
	t.Helper()

	rows, err := f.queries.ListExternalIdentitiesForUser(context.Background(), userID)
	if err != nil {
		t.Fatalf("ListExternalIdentitiesForUser: %v", err)
	}

	return rows
}

// count returns the result of a count(*) query.
func (f *flowFixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()

	var n int
	if err := f.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return n
}

func (f *flowFixture) flowCount(t *testing.T) int {
	t.Helper()

	return f.count(t, "SELECT count(*) FROM oidc_flows")
}

func (f *flowFixture) sessionCount(t *testing.T, userID uuid.UUID) int {
	t.Helper()

	return f.count(t, "SELECT count(*) FROM sessions WHERE user_id = $1", userID)
}

// onlyEvent returns the one security event of kinds, failing unless there is exactly one and it is of kind want.
func (f *flowFixture) onlyEvent(t *testing.T, want string, kinds ...string) flowEvent {
	t.Helper()

	events := f.events(t, kinds...)
	if len(events) != 1 || events[0].Kind != want {
		t.Fatalf("events = %+v, want one %s", events, want)
	}

	return events[0]
}

// requireEvents checks that the security events of kinds are exactly kinds, in order, each by userID to userID.
func (f *flowFixture) requireEvents(t *testing.T, userID uuid.UUID, kinds ...string) []flowEvent {
	t.Helper()

	events := f.events(t, kinds...)
	if len(events) != len(kinds) {
		t.Fatalf("events = %+v, want %v", events, kinds)
	}

	for i, kind := range kinds {
		if events[i].Kind != kind {
			t.Errorf("event %d = %s, want %s", i, events[i].Kind, kind)
		}

		requireActorAndTarget(t, events[i], userID, userID)
	}

	return events
}

// requireNoneInEvents checks that no stored security event contains any of values.
func (f *flowFixture) requireNoneInEvents(t *testing.T, values ...string) {
	t.Helper()

	text := f.eventText(t)

	for _, value := range values {
		if strings.Contains(text, value) {
			t.Errorf("a security event holds %q: %s", value, text)
		}
	}
}

// requireSignedIn checks that completion's token names its session, a valid session of userID for the test browser.
func (f *flowFixture) requireSignedIn(t *testing.T, completion oidc.Completion, userID uuid.UUID) {
	t.Helper()

	validated, err := f.sessions.Validate(context.Background(), completion.Token)
	if err != nil || validated.ID != completion.Session.ID || validated.UserID != userID {
		t.Fatalf("the returned token names session %+v (%v), want %v of %v", validated, err, completion.Session.ID,
			userID)
	}

	if validated.IP != testClient().IP || validated.UserAgent != testClient().UserAgent {
		t.Errorf("session client = %v %q, want the browser's", validated.IP, validated.UserAgent)
	}
}

// requireLastSignIn checks that userID last signed in now.
func (f *flowFixture) requireLastSignIn(t *testing.T, userID uuid.UUID) {
	t.Helper()

	user, err := f.queries.GetUserByID(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}

	requireNow(t, "last_sign_in_at", user.LastSignInAt, f.clock.Now())
}

// onlyIdentity returns the one identity linked to userID, failing unless there is exactly one.
func (f *flowFixture) onlyIdentity(t *testing.T, userID uuid.UUID) dbq.ListExternalIdentitiesForUserRow {
	t.Helper()

	linked := f.identities(t, userID)
	if len(linked) != 1 {
		t.Fatalf("%d identities linked, want 1", len(linked))
	}

	return linked[0]
}

// inviteOpen reports whether invite is open now.
func (f *flowFixture) inviteOpen(t *testing.T, invite issuedInvite) bool {
	t.Helper()

	_, err := f.links.OpenInvite(context.Background(), invite.token)
	if err != nil && !errors.Is(err, accounts.ErrLinkGone) {
		t.Fatalf("OpenInvite: %v", err)
	}

	return err == nil
}

// startFlow starts a flow with input, checks that it sends the browser to the provider without the PKCE verifier,
// and returns the query of the authorization URL and the stored flow.
func (f *flowFixture) startFlow(t *testing.T, input oidc.StartInput) (url.Values, dbq.OidcFlow) {
	t.Helper()

	authURL, state, err := f.flows.Start(context.Background(), input)
	if err != nil {
		t.Fatalf("Start(%s): %v", input.Intent, err)
	}

	if !strings.HasPrefix(authURL, f.fake.Issuer()+string(fakeoidc.AuthorizationEndpoint)+"?") {
		t.Errorf("Start(%s) URL %q is not the provider's authorization endpoint", input.Intent, authURL)
	}

	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse %q: %v", authURL, err)
	}

	flowID, err := uuid.Parse(parsed.Query().Get("state"))
	if err != nil {
		t.Fatalf("Start(%s) state %q is not a flow ID: %v", input.Intent, parsed.Query().Get("state"), err)
	}

	if state != flowID.String() {
		t.Errorf("Start(%s) state = %q, want the state of the URL %q", input.Intent, state, flowID)
	}

	var stored dbq.OidcFlow

	err = f.pool.QueryRow(
		context.Background(),
		"SELECT provider_id, intent, session_id, link_id, nonce, pkce_verifier, expires_at FROM oidc_flows WHERE id = $1",
		flowID,
	).Scan(&stored.ProviderID, &stored.Intent, &stored.SessionID, &stored.LinkID, &stored.Nonce,
		&stored.PkceVerifier, &stored.ExpiresAt)
	if err != nil {
		t.Fatalf("reading the flow of Start(%s): %v", input.Intent, err)
	}

	if strings.Contains(authURL, stored.PkceVerifier) {
		t.Errorf("Start(%s) URL reveals the PKCE verifier", input.Intent)
	}

	return parsed.Query(), stored
}

func requireNow(t *testing.T, field string, got *time.Time, now time.Time) {
	t.Helper()

	if got == nil || !got.Equal(now) {
		t.Errorf("%s = %v, want %v", field, got, now)
	}
}

func requireIP(t *testing.T, event flowEvent) {
	t.Helper()

	if event.IP == nil || *event.IP != testClient().IP {
		t.Errorf("%s IP = %v, want %v", event.Kind, event.IP, testClient().IP)
	}
}

func requireCompletion(t *testing.T, completion oidc.Completion, intent oidc.Intent, userID uuid.UUID) {
	t.Helper()

	if completion.Intent != intent || completion.UserID != userID {
		t.Errorf("completion = %+v, want %s of %v", completion, intent, userID)
	}
}

func requireError(t *testing.T, err, want error) {
	t.Helper()

	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func requireDetail(t *testing.T, event flowEvent, want map[string]any) {
	t.Helper()

	if len(event.Detail) != len(want) {
		t.Errorf("%s detail = %v, want %v", event.Kind, event.Detail, want)

		return
	}

	for key, value := range want {
		if event.Detail[key] != value {
			t.Errorf("%s detail = %v, want %v", event.Kind, event.Detail, want)

			return
		}
	}
}

func requireActorAndTarget(t *testing.T, event flowEvent, actor, target uuid.UUID) {
	t.Helper()

	if event.Actor == nil || *event.Actor != actor || event.Target == nil || *event.Target != target {
		t.Errorf("%s actor %v, target %v; want %v and %v", event.Kind, event.Actor, event.Target, actor, target)
	}
}

func TestStartStoresTheFlowAndRedirectsToTheProvider(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	session := f.session(t, ada)
	inv := f.invite(t, inviteeEmail)

	for _, tc := range []struct {
		input         oidc.StartInput
		session, link *uuid.UUID
	}{
		{input: signInInput()},
		{input: linkInput(session), session: &session.ID},
		{input: inviteInput(inv), link: &inv.id},
	} {
		query, stored := f.startFlow(t, tc.input)

		if got, want := query.Get("redirect_uri"), flowPublicURL+"/auth/oidc/corp/callback"; got != want {
			t.Errorf("Start(%s) redirect_uri = %q, want %q", tc.input.Intent, got, want)
		}

		if query.Get("nonce") != stored.Nonce {
			t.Errorf("Start(%s) nonce = %q, want the flow's %q", tc.input.Intent, query.Get("nonce"), stored.Nonce)
		}

		if stored.ProviderID != f.provider.ID || stored.Intent != string(tc.input.Intent) {
			t.Errorf("flow = provider %v intent %q, want %v %q", stored.ProviderID, stored.Intent, f.provider.ID,
				tc.input.Intent)
		}

		if !stored.ExpiresAt.Equal(startedAt().Add(10 * time.Minute)) {
			t.Errorf("flow expires at %v, want 10 minutes after %v", stored.ExpiresAt, startedAt())
		}

		if !reflect.DeepEqual(stored.SessionID, tc.session) || !reflect.DeepEqual(stored.LinkID, tc.link) {
			t.Errorf("Start(%s) flow session %v, link %v", tc.input.Intent, stored.SessionID, stored.LinkID)
		}
	}
}

func TestStartRefusesAnUnknownOrDisabledProvider(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.addProvider(t, "off", f.fake.Issuer(), false)

	for _, slug := range []string{"unknown", "off"} {
		_, _, err := f.flows.Start(context.Background(), oidc.StartInput{ProviderSlug: slug, Intent: oidc.IntentSignIn})
		requireError(t, err, oidc.ErrProviderNotFound)
	}

	if n := f.flowCount(t); n != 0 {
		t.Errorf("%d flows stored, want none", n)
	}
}

func TestStartRefusesAnUnknownIntent(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)

	_, _, err := f.flows.Start(context.Background(), oidc.StartInput{ProviderSlug: corpSlug, Intent: "register"})
	requireError(t, err, oidc.ErrUnknownIntent)
}

func TestStartWithAnUnavailableOrUnconfiguredProviderStoresNoFlow(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.fake.FailNext(fakeoidc.DiscoveryEndpoint, 10)

	_, _, err := f.flows.Start(context.Background(), signInInput())
	requireError(t, err, oidc.ErrProviderUnavailable)

	if errors.Is(err, oidc.ErrClientSecretMissing) {
		t.Errorf("an unreachable provider: error %v matches ErrClientSecretMissing", err)
	}

	f.addProvider(t, "nosecret", f.fake.Issuer(), true)

	_, _, err = f.flows.Start(
		context.Background(),
		oidc.StartInput{ProviderSlug: "nosecret", Intent: oidc.IntentSignIn},
	)
	requireError(t, err, oidc.ErrClientSecretMissing)
	requireError(t, err, oidc.ErrProviderUnavailable)

	// A secret that no configured key decrypts is as good as none: the remedy is the same.
	_, err = f.pool.Exec(context.Background(),
		`UPDATE settings SET key_id = 'gone' WHERE key = 'oidc.corp.client_secret'`)
	if err != nil {
		t.Fatalf("replacing the key of the client secret: %v", err)
	}

	_, _, err = f.flows.Start(context.Background(), signInInput())
	requireError(t, err, oidc.ErrClientSecretMissing)
	requireError(t, err, oidc.ErrProviderUnavailable)

	if n := f.flowCount(t); n != 0 {
		t.Errorf("%d flows stored, want none", n)
	}
}

// signInFrom is a sign-in started at address.
func signInFrom(address string) oidc.StartInput {
	input := signInInput()
	input.Client = auth.ClientInfo{UserAgent: "Test Browser", IP: netip.MustParseAddr(address)}

	return input
}

// start starts a flow with input that must be accepted.
func (f *flowFixture) start(t *testing.T, input oidc.StartInput) {
	t.Helper()

	authURL, _, err := f.flows.Start(context.Background(), input)
	if err != nil {
		t.Fatalf("Start(%s) from %v: %v", input.Intent, input.Client.IP, err)
	}

	registerFlowSecrets(t, authURL)
}

// requireTooManyFlows checks that a start with input is refused because of the flows in progress, and stores none.
func (f *flowFixture) requireTooManyFlows(t *testing.T, input oidc.StartInput) {
	t.Helper()

	before := f.flowCount(t)

	authURL, state, err := f.flows.Start(context.Background(), input)
	requireError(t, err, oidc.ErrTooManyFlows)

	if authURL != "" || state != "" {
		t.Errorf("the refused Start(%s) returned a URL or a state", input.Intent)
	}

	if n := f.flowCount(t); n != before {
		t.Errorf("%d flows stored after the refused Start(%s), want %d as before", n, input.Intent, before)
	}
}

// copyOnlyFlow adds n copies of the only stored flow, which differ from it in their ID only.
func (f *flowFixture) copyOnlyFlow(t *testing.T, n int) {
	t.Helper()

	_, err := f.pool.Exec(context.Background(), `
		INSERT INTO oidc_flows (id, provider_id, intent, nonce, pkce_verifier, expires_at, source)
		SELECT gen_random_uuid(), provider_id, intent, nonce, pkce_verifier, expires_at, source
		FROM oidc_flows, generate_series(1, $1)`, n)
	if err != nil {
		t.Fatalf("copying the stored flow %d times: %v", n, err)
	}
}

func TestStartLimitsTheFlowsInProgressPerSource(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	input := signInInput()
	input.Client = testClient()

	cb := f.authorize(t, input)
	f.copyOnlyFlow(t, 98)

	f.start(t, input) // the hundredth
	f.requireTooManyFlows(t, input)

	if n := f.flowCount(t); n != 100 {
		t.Fatalf("%d flows stored, want 100", n)
	}

	f.start(t, signInFrom("192.0.2.11"))

	// A flow that comes back from the provider frees its place, whether or not it signs anybody in.
	_, err := f.finish(t, cb, nil)
	requireError(t, err, oidc.ErrSignInRefused)
	f.start(t, input)
	f.requireTooManyFlows(t, input)

	// One that never does frees it when it expires, and the next start removes it.
	f.clock.Advance(oidc.FlowLifetime)
	f.start(t, input)

	if n := f.flowCount(t); n != 1 {
		t.Errorf("%d flows stored after the others expired, want only the new one", n)
	}
}

// A subscriber holds a whole /64 network of IPv6 addresses, so changing the address within it is no way around the
// limit.
func TestStartLimitsAnIPv6NetworkAsOneSource(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.start(t, signInFrom("2001:db8:1:2::1"))
	f.copyOnlyFlow(t, 99)

	f.requireTooManyFlows(t, signInFrom("2001:db8:1:2:ffff::9"))
	f.start(t, signInFrom("2001:db8:1:3::1"))
}

func TestStartLimitHoldsForEveryIntentAndOnlyForAKnownSource(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	link := linkInput(f.session(t, f.user(t, "ada@example.com", true)))
	invite := inviteInput(f.invite(t, inviteeEmail))
	signIn := signInInput()
	signIn.Client, link.Client, invite.Client = testClient(), testClient(), testClient()

	f.start(t, signIn)
	f.copyOnlyFlow(t, 99)

	f.requireTooManyFlows(t, link)
	f.requireTooManyFlows(t, invite)

	// Clients whose address is unknown are no source: they neither share a limit nor use up another's.
	if _, err := f.pool.Exec(context.Background(), "UPDATE oidc_flows SET source = NULL"); err != nil {
		t.Fatalf("forgetting the sources: %v", err)
	}

	f.start(t, signInInput())
	f.start(t, signIn)
}

// Starts run at the same time as each other, as the hourly cleanup and as a sign-out that ends its flows, so a start
// must not wait for an expired flow that somebody else is already removing, or two of them could deadlock.
func TestStartDoesNotWaitForAnExpiredFlowThatIsBeingRemoved(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.start(t, signInInput())
	f.clock.Advance(oidc.FlowLifetime)

	tx, err := f.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err = tx.Exec(context.Background(), "DELETE FROM oidc_flows"); err != nil {
		t.Fatalf("removing the expired flow: %v", err)
	}

	// The transaction stays open, so a start that waits for it only ends with this deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	authURL, _, err := f.flows.Start(ctx, signInInput())
	if err != nil {
		t.Fatalf("Start while the expired flow is being removed: %v", err)
	}

	registerFlowSecrets(t, authURL)
}

func TestSignInWithALinkedIdentitySignsInItsUser(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	identity := f.linkIdentity(t, ada, f.provider, "fake-subject")

	f.clock.Advance(time.Hour)

	cb := f.authorize(t, signInInput())

	completion, err := f.finish(t, cb, nil)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}

	requireCompletion(t, completion, oidc.IntentSignIn, ada)

	if completion.IdentityID != identity.ID {
		t.Errorf("completion identity = %v, want %v", completion.IdentityID, identity.ID)
	}

	f.requireSignedIn(t, completion, ada)
	f.requireLastSignIn(t, ada)
	requireNow(t, "identity last_used_at", f.onlyIdentity(t, ada).ExternalIdentity.LastUsedAt, f.clock.Now())

	event := f.onlyEvent(t, "sign_in_succeeded", "sign_in_succeeded", "sign_in_failed")
	requireActorAndTarget(t, event, ada, ada)
	requireDetail(t, event, map[string]any{"method": "oidc", "provider": corpSlug})
	requireIP(t, event)
	f.requireNoneInEvents(t, cb.code, cb.state, completion.Token)

	if n := f.flowCount(t); n != 0 {
		t.Errorf("%d flows left, want the finished flow removed", n)
	}
}

func TestSignInWithAnUnlinkedIdentityIsRefusedEvenWhenItsEmailHasAnAccount(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	owner := f.user(t, fakeEmail, true) // the email the provider reports for its user
	other := f.addProvider(t, "other", "https://other.example.com", true)
	f.linkIdentity(t, owner, other, "fake-subject")              // same subject, another issuer
	f.linkIdentity(t, owner, f.provider, "another-fake-subject") // same issuer, another subject

	_, err := f.run(t, signInInput(), nil)
	requireError(t, err, oidc.ErrSignInRefused)

	if n := f.sessionCount(t, owner); n != 0 {
		t.Errorf("%d sessions created, want none", n)
	}

	if n := f.count(t, "SELECT count(*) FROM users"); n != 2 {
		t.Errorf("%d users, want no account created", n)
	}

	event := f.onlyEvent(t, "sign_in_failed", "sign_in_succeeded", "sign_in_failed")
	if event.Actor != nil || event.Target != nil || event.HasTargetEmail {
		t.Errorf("sign_in_failed = %+v; an unlinked identity names no account and no email", event)
	}

	requireDetail(t, event, map[string]any{"method": "oidc", "provider": corpSlug, "reason": "unlinked_identity"})
	requireIP(t, event)
}

func TestSignInOfADisabledUserIsRefused(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	f.linkIdentity(t, ada, f.provider, "fake-subject")

	err := f.queries.SetUserStatus(context.Background(), dbq.SetUserStatusParams{ID: ada, Status: "disabled"})
	if err != nil {
		t.Fatalf("SetUserStatus: %v", err)
	}

	_, err = f.run(t, signInInput(), nil)
	requireError(t, err, oidc.ErrSignInRefused)

	if n := f.sessionCount(t, ada); n != 0 {
		t.Errorf("%d sessions created for a disabled user, want none", n)
	}

	event := f.onlyEvent(t, "sign_in_failed", "sign_in_succeeded", "sign_in_failed")
	if event.Target == nil || *event.Target != ada {
		t.Errorf("sign_in_failed target = %v, want %v", event.Target, ada)
	}

	requireDetail(t, event, map[string]any{"method": "oidc", "provider": corpSlug, "reason": "account_disabled"})
}

func TestSignInThatTheProviderDeniesOrFailsToVerifyIsRefused(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	f.linkIdentity(t, ada, f.provider, "fake-subject")

	cb := f.authorize(t, signInInput())

	completion, err := f.flows.Finish(context.Background(), oidc.CallbackInput{
		ProviderSlug: corpSlug, State: cb.state, Error: "access_denied", Bound: true, Client: testClient(),
	})
	requireError(t, err, oidc.ErrProviderDenied)
	requireOnlyIntent(t, completion, oidc.IntentSignIn)

	cb = f.authorize(t, signInInput())
	cb.code = "forged-code"

	completion, err = f.finish(t, cb, nil)
	requireError(t, err, oidc.ErrCodeRejected)
	requireOnlyIntent(t, completion, oidc.IntentSignIn)

	if n := f.sessionCount(t, ada); n != 0 {
		t.Errorf("%d sessions created, want none", n)
	}

	events := f.events(t, "sign_in_succeeded", "sign_in_failed")
	reasons := make([]any, 0, len(events))

	for _, event := range events {
		reasons = append(reasons, event.Detail["reason"])
	}

	if len(reasons) != 2 || reasons[0] != "provider_denied" || reasons[1] != "not_verified" {
		t.Errorf("sign-in failure reasons = %v, want [provider_denied not_verified]", reasons)
	}
}

// failSignIn runs a sign-in at slug from address that the provider sends back with an error, or with a made-up code.
func (f *flowFixture) failSignIn(t *testing.T, slug, address string, denied bool) {
	t.Helper()

	input := signInFrom(address)
	input.ProviderSlug = slug

	callback := oidc.CallbackInput{
		ProviderSlug: slug, State: f.authorize(t, input).state, Bound: true, Client: input.Client, Code: "made-up-code",
	}
	want := oidc.ErrCodeRejected

	if denied {
		callback.Code, callback.Error, want = "", "access_denied", oidc.ErrProviderDenied
	}

	_, err := f.flows.Finish(context.Background(), callback)
	requireError(t, err, want)
}

// A failure is recorded again only for another provider, reason or source, an IPv6 source being its /64 network, or in
// the next quarter of an hour.
func TestAFailedSignInIsRecordedOncePerProviderReasonSourceAndPeriod(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.addProvider(t, "other", f.fake.Issuer(), true)
	f.putClientSecret(t, "other", fakeoidc.ClientSecret)

	steps := []struct {
		name          string
		after         time.Duration
		slug, address string
		denied        bool
		recorded      int // the events stored after the step
	}{
		{"the first failure", 0, corpSlug, "192.0.2.10", true, 1},
		{"the same again", 0, corpSlug, "192.0.2.10", true, 1},
		{"another reason", 0, corpSlug, "192.0.2.10", false, 2},
		{"another provider", 0, "other", "192.0.2.10", true, 3},
		{"another address", 0, corpSlug, "192.0.2.11", true, 4},
		{"an IPv6 address", 0, corpSlug, "2001:db8:0:1::1", true, 5},
		{"another address of its /64 network", 0, corpSlug, "2001:db8:0:1::2", true, 5},
		{"another /64 network", 0, corpSlug, "2001:db8:0:2::1", true, 6},
		{"the end of the period", 15*time.Minute - time.Second, corpSlug, "192.0.2.10", true, 6},
		{"the next period", time.Second, corpSlug, "192.0.2.10", true, 7},
	}

	for _, step := range steps {
		f.clock.Advance(step.after)
		f.failSignIn(t, step.slug, step.address, step.denied)

		if got := len(f.events(t, "sign_in_failed")); got != step.recorded {
			t.Errorf("%s: %d sign_in_failed events, want %d", step.name, got, step.recorded)
		}
	}
}

// requireOnlyIntent checks that completion, returned with an error, tells only what the flow was for.
func requireOnlyIntent(t *testing.T, completion oidc.Completion, intent oidc.Intent) {
	t.Helper()

	if completion != (oidc.Completion{Intent: intent}) {
		t.Errorf("completion with the error = %+v, want only the intent %s", completion, intent)
	}
}

func TestFinishRefusesAnUnknownUsedExpiredOrForeignState(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	f.linkIdentity(t, ada, f.provider, "fake-subject")
	other := f.addProvider(t, "other", "https://other.example.com", true)

	cb := f.authorize(t, signInInput())
	if _, err := f.finish(t, cb, nil); err != nil {
		t.Fatalf("first Finish: %v", err)
	}

	completion, err := f.finish(t, cb, nil)
	requireError(t, err, oidc.ErrFlowGone) // used
	requireOnlyIntent(t, completion, "")   // the intent of a flow that is gone is unknown

	for _, state := range []string{"", "not-a-flow", uuid.NewV7().String()} {
		_, err = f.finish(t, providerCallback{code: cb.code, state: state}, nil)
		requireError(t, err, oidc.ErrFlowGone)
	}

	// The state must be the flow ID exactly as issued, not another spelling of it.
	fresh := f.authorize(t, signInInput())

	_, err = f.finish(t, providerCallback{code: fresh.code, state: "{" + fresh.state + "}"}, nil)
	requireError(t, err, oidc.ErrFlowGone)

	expired := f.authorize(t, signInInput())
	f.clock.Advance(oidc.FlowLifetime)

	_, err = f.finish(t, expired, nil)
	requireError(t, err, oidc.ErrFlowGone)

	// A flow started for one provider cannot be finished at another's callback.
	foreign := uuid.NewV7()

	_, err = f.queries.CreateOidcFlow(context.Background(), dbq.CreateOidcFlowParams{
		ID: foreign, ProviderID: other.ID, Intent: string(oidc.IntentSignIn), Nonce: "nonce",
		PkceVerifier: strings.Repeat("v", 43), ExpiresAt: f.clock.Now().Add(oidc.FlowLifetime), MaxOpen: 1,
	})
	if err != nil {
		t.Fatalf("CreateOidcFlow: %v", err)
	}

	_, err = f.finish(t, providerCallback{code: "any", state: foreign.String()}, nil)
	requireError(t, err, oidc.ErrFlowGone)

	_, err = f.flows.Finish(context.Background(), oidc.CallbackInput{
		ProviderSlug: "unknown", State: cb.state, Code: cb.code, Bound: true, Client: testClient(),
	})
	requireError(t, err, oidc.ErrProviderNotFound)

	if n := f.sessionCount(t, ada); n != 1 {
		t.Errorf("%d sessions, want only the first sign-in's", n)
	}

	if n := len(f.events(t, "sign_in_failed")); n != 0 {
		t.Errorf("%d sign_in_failed events for callbacks without a flow, want none", n)
	}
}

// A browser keeps the state of the flow it started. Nobody finishes the flow of another browser, and nobody uses it up.
func TestFinishRefusesABrowserThatDidNotStartTheFlow(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	session := f.session(t, ada)

	for name, started := range map[string]struct {
		input oidc.StartInput
		in    *auth.Session
	}{
		"a sign-in in a signed-out browser": {signInInput(), nil},
		"a link in its own session":         {linkInput(session), session},
		"an invite in a signed-in browser":  {inviteInput(f.invite(t, inviteeEmail)), session},
	} {
		cb := f.authorize(t, started.input)
		before := f.flowCount(t)

		completion, err := f.flows.Finish(context.Background(), oidc.CallbackInput{
			ProviderSlug: corpSlug, State: cb.state, Code: cb.code, Session: started.in, Client: testClient(),
		})
		if !errors.Is(err, oidc.ErrFlowGone) || completion != (oidc.Completion{}) {
			t.Errorf("%s: Finish = %+v, %v; want nothing but %v", name, completion, err, oidc.ErrFlowGone)
		}

		if after := f.flowCount(t); after != before {
			t.Errorf("%s: %d flows are open, want %d", name, after, before)
		}
	}

	if got := f.fake.Requests(fakeoidc.TokenEndpoint); got != 0 {
		t.Errorf("%d codes redeemed, want none", got)
	}
}

// A sign-in would replace the session of whoever is signed in, so none starts from a session, whatever the provider.
func TestSignInIsNotStartedFromASession(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.addProvider(t, "disabled", "https://disabled.example.com", false)
	session := f.session(t, f.user(t, "ada@example.com", true))

	for _, slug := range []string{corpSlug, "disabled", "unknown"} {
		_, _, err := f.flows.Start(context.Background(), oidc.StartInput{
			ProviderSlug: slug, Intent: oidc.IntentSignIn, Session: session, Client: testClient(),
		})
		requireError(t, err, oidc.ErrAlreadySignedIn)
	}

	if n := f.flowCount(t); n != 0 {
		t.Errorf("%d flows stored, want none", n)
	}

	if got := f.fake.Requests(fakeoidc.DiscoveryEndpoint); got != 0 {
		t.Errorf("the provider was contacted %d times, want never", got)
	}
}

// A sign-in that comes back to a browser that signed in meanwhile ends there: its flow is used up, the code is not
// redeemed and nobody is signed in, whatever became of the provider and of the state the browser kept.
func TestSignInEndsInABrowserThatSignedInMeanwhile(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		bound       bool
		oidcError   string
		providerOff bool
	}{
		"in the tab that started last":      {bound: true},
		"in a tab that started before it":   {bound: false},
		"with an error of the provider":     {bound: true, oidcError: "access_denied"},
		"after the provider was turned off": {bound: true, providerOff: true},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			bob := f.user(t, "bob@example.com", true)
			f.linkIdentity(t, bob, f.provider, "fake-subject")
			ada := f.user(t, "ada@example.com", true)

			cb := f.authorize(t, signInInput())
			session := f.session(t, ada)

			if tt.providerOff {
				_, err := f.pool.Exec(context.Background(), "UPDATE identity_providers SET enabled = false")
				if err != nil {
					t.Fatalf("disabling the provider: %v", err)
				}
			}

			completion, err := f.flows.Finish(context.Background(), oidc.CallbackInput{
				ProviderSlug: corpSlug, State: cb.state, Code: cb.code, Error: tt.oidcError, Session: session,
				Bound: tt.bound, Client: testClient(),
			})
			requireError(t, err, oidc.ErrAlreadySignedIn)
			requireOnlyIntent(t, completion, oidc.IntentSignIn)

			if got := f.fake.Requests(fakeoidc.TokenEndpoint); got != 0 {
				t.Errorf("%d codes redeemed, want none", got)
			}

			if n := f.flowCount(t); n != 0 {
				t.Errorf("%d flows left, want the sign-in's used up", n)
			}

			if n := f.sessionCount(t, bob); n != 0 {
				t.Errorf("%d sessions of the identity's user, want none", n)
			}

			if n := len(f.events(t, "sign_in_succeeded", "sign_in_failed")); n != 0 {
				t.Errorf("%d events recorded, want none", n)
			}
		})
	}
}

func TestLinkAddsTheIdentityToTheSignedInUser(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	session := f.session(t, ada)
	f.fake.SetUser(fakeoidc.User{Subject: "ada-at-corp", Email: "ada@corp.example.com", Name: "Ada"})
	f.clock.Advance(time.Minute)

	completion, err := f.run(t, linkInput(session), session)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}

	requireCompletion(t, completion, oidc.IntentLink, ada)

	if completion.Token != "" {
		t.Error("a link returned a new session; it keeps the one it came from")
	}

	want := identityState{
		ID: completion.IdentityID, ProviderID: f.provider.ID, ProviderName: "Corp ID", Issuer: f.fake.Issuer(),
		Subject: "ada-at-corp", EmailHint: "ada@corp.example.com", LinkedAt: f.clock.Now(),
	}
	if got := identityStateOf(f.onlyIdentity(t, ada)); got != want {
		t.Errorf("linked identity = %+v, want %+v", got, want)
	}

	if n := f.sessionCount(t, ada); n != 1 {
		t.Errorf("%d sessions, want linking to keep the one session", n)
	}

	event := f.onlyEvent(t, "identity_linked", "identity_linked", "sign_in_succeeded")
	requireActorAndTarget(t, event, ada, ada)
	requireDetail(t, event, map[string]any{"provider": corpSlug, "identity_id": completion.IdentityID.String()})
	requireIP(t, event)

	// The linked identity now signs Ada in.
	signedIn, err := f.run(t, signInInput(), nil)
	if err != nil || signedIn.UserID != ada {
		t.Errorf("sign-in with the linked identity = %+v, %v; want Ada", signedIn, err)
	}
}

// identityState is what the tests compare of a linked identity.
type identityState struct {
	ID, ProviderID                           uuid.UUID
	ProviderName, Issuer, Subject, EmailHint string
	LinkedAt                                 time.Time
	Used                                     bool
}

func identityStateOf(row dbq.ListExternalIdentitiesForUserRow) identityState {
	identity := row.ExternalIdentity
	state := identityState{
		ID: identity.ID, ProviderID: identity.ProviderID, ProviderName: row.ProviderName, Issuer: identity.Issuer,
		Subject: identity.Subject, LinkedAt: identity.LinkedAt.UTC(), Used: identity.LastUsedAt != nil,
	}

	if identity.EmailHint != nil {
		state.EmailHint = *identity.EmailHint
	}

	return state
}

func TestLinkKeepsAnOverlongEmailOutOfTheHint(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	session := f.session(t, ada)
	f.fake.SetUser(fakeoidc.User{Subject: "ada-at-corp", Email: strings.Repeat("a", 250) + "@example.com"})

	if _, err := f.run(t, linkInput(session), session); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	if hint := f.identities(t, ada)[0].ExternalIdentity.EmailHint; hint != nil {
		t.Errorf("email_hint = %q, want none for an email over 254 characters", *hint)
	}
}

func TestLinkRequiresTheSessionThatStartedIt(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	bob := f.user(t, "bob@example.com", true)
	adaSession, bobSession := f.session(t, ada), f.session(t, bob)

	_, _, err := f.flows.Start(context.Background(), oidc.StartInput{ProviderSlug: corpSlug, Intent: oidc.IntentLink})
	requireError(t, err, oidc.ErrSessionRequired)

	// Ada starts the link; the callback reaches a browser that is signed out, or signed in as Bob.
	for _, session := range []*auth.Session{nil, bobSession} {
		_, err = f.run(t, linkInput(adaSession), session)
		requireError(t, err, oidc.ErrSessionRequired)
	}

	if got := f.fake.Requests(fakeoidc.TokenEndpoint); got != 0 {
		t.Errorf("%d codes redeemed, want none for a callback from another browser", got)
	}

	if len(f.identities(t, ada))+len(f.identities(t, bob)) != 0 {
		t.Error("an identity was linked from a browser that did not start the link")
	}

	// Signing out ends the link flows the session started.
	cb := f.authorize(t, linkInput(adaSession))

	err = f.sessions.Delete(context.Background(), ada, adaSession.ID)
	if err != nil {
		t.Fatalf("Sessions.Delete: %v", err)
	}

	_, err = f.finish(t, cb, adaSession)
	requireError(t, err, oidc.ErrFlowGone)
}

// holdEvents holds up the writing of security events until the function that it returns is called.
func (f *flowFixture) holdEvents(t *testing.T) (release func()) {
	t.Helper()

	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	if _, err = holder.Exec(t.Context(), "LOCK TABLE security_events IN SHARE MODE"); err != nil {
		t.Fatalf("locking the security events: %v", err)
	}

	return func() {
		t.Helper()

		if err := holder.Rollback(t.Context()); err != nil {
			t.Fatalf("Rollback: %v", err)
		}
	}
}

// A sign-out that has ended the session but is not stored yet comes first: a change of the linked identities that this
// session asked for waits for it, and is refused.
func TestASessionThatIsEndingChangesNoLinkedIdentity(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		// prepare returns the change, which calls end before it looks at the session.
		prepare    func(t *testing.T, f *flowFixture, session *auth.Session, end func()) (change func() error)
		want       error
		identities int
	}{
		"linking": {func(t *testing.T, f *flowFixture, session *auth.Session, end func()) func() error {
			t.Helper()

			// The flow ends with its session, so the session ends once the callback has taken the flow.
			cb := f.authorize(t, linkInput(session))
			f.fake.SetClaims(func(map[string]any) { end() })

			return func() error {
				_, err := f.finish(t, cb, session)

				return err
			}
		}, oidc.ErrSessionRequired, 0},
		"unlinking": {func(t *testing.T, f *flowFixture, session *auth.Session, end func()) func() error {
			t.Helper()

			identity := f.linkIdentity(t, session.UserID, f.provider, "ada-subject")

			return func() error {
				end()

				return f.flows.Unlink(t.Context(), *session, identity.ID, testClient())
			}
		}, auth.ErrNoSession, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			ada := f.user(t, "ada@example.com", true)
			session := f.session(t, ada)

			signOut, err := f.pool.Begin(t.Context())
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}

			t.Cleanup(func() { _ = signOut.Rollback(context.Background()) })

			change := tc.prepare(t, f, session, func() {
				_, endErr := signOut.Exec(t.Context(), "DELETE FROM sessions WHERE id = $1", session.ID)
				if endErr != nil {
					t.Errorf("ending the session: %v", endErr)
				}
			})

			// A change that does not wait for the sign-out waits to be recorded, so that the sign-out is stored first.
			release := f.holdEvents(t)
			changed := make(chan error, 1)

			go func() {
				defer close(changed) // A failed check in the change ends the goroutine before it sends.

				changed <- change()
			}()

			testutil.AwaitLockWaiters(t, f.pool, 1)

			if err = signOut.Commit(t.Context()); err != nil {
				t.Fatalf("Commit: %v", err)
			}

			release()
			requireError(t, <-changed, tc.want)

			if n := len(f.identities(t, ada)); n != tc.identities {
				t.Errorf("%d identities after the refused change, want %d", n, tc.identities)
			}
		})
	}
}

// An identity that is linked keeps signing in to the account, so a session that was left open must not be enough to
// link one. The refusal comes before the provider is looked up, so it tells nothing about it.
func TestLinkRequiresARecentSignIn(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.addProvider(t, "disabled", "https://disabled.example.com", false)
	ada := f.user(t, "ada@example.com", true)
	session := f.session(t, ada)

	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	for _, slug := range []string{corpSlug, "disabled", "unknown"} {
		_, _, err := f.flows.Start(context.Background(), oidc.StartInput{
			ProviderSlug: slug, Intent: oidc.IntentLink, Session: session, Client: testClient(),
		})
		requireError(t, err, auth.ErrReconfirmationRequired)

		_, _, err = f.flows.Start(context.Background(), oidc.StartInput{ProviderSlug: slug, Intent: oidc.IntentLink})
		requireError(t, err, oidc.ErrSessionRequired)
	}

	if n := f.flowCount(t); n != 0 {
		t.Errorf("%d flows stored, want none", n)
	}

	if got := f.fake.Requests(fakeoidc.DiscoveryEndpoint); got != 0 {
		t.Errorf("the provider was contacted %d times, want never", got)
	}

	// A new sign-in is recent again.
	again := f.session(t, ada)
	if _, err := f.run(t, linkInput(again), again); err != nil {
		t.Errorf("linking after signing in again: %v", err)
	}
}

// The sign-in must be recent when the link starts. The way to the provider may take longer than what is left of that
// time: the flow is bound to the session, which only has to be there still when the identity is stored.
func TestALinkThatStartedInTimeMayTakeLongerAtTheProvider(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	session := f.session(t, ada)

	f.clock.Advance(auth.ReconfirmationWindow)
	cb := f.authorize(t, linkInput(session))
	f.clock.Advance(oidc.FlowLifetime - time.Second)

	completion, err := f.finish(t, cb, session)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}

	requireCompletion(t, completion, oidc.IntentLink, ada)

	if n := len(f.identities(t, ada)); n != 1 {
		t.Errorf("%d identities, want the linked one", n)
	}
}

// The request read the session before the provider was asked: it is looked at again when the identity is stored.
func TestALinkWhoseSessionIsGoneWhenTheIdentityIsStoredIsRefused(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]string{
		"ended":                       "DELETE FROM sessions WHERE id = $1 AND created_at <= $2",
		"expired by not being used":   "UPDATE sessions SET idle_expires_at = $2 WHERE id = $1",
		"expired however much it was": "UPDATE sessions SET absolute_expires_at = $2 WHERE id = $1",
		"of a user who was disabled": `UPDATE users SET status = 'disabled'
			WHERE id = (SELECT user_id FROM sessions WHERE id = $1 AND created_at <= $2)`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			ada := f.user(t, "ada@example.com", true)
			session := f.session(t, ada)
			cb := f.authorize(t, linkInput(session))

			f.clock.Advance(time.Minute)
			f.fake.SetClaims(func(map[string]any) {
				if _, err := f.pool.Exec(context.Background(), end, session.ID, f.clock.Now()); err != nil {
					t.Errorf("ending the session: %v", err)
				}
			})

			_, err := f.finish(t, cb, session)
			requireError(t, err, oidc.ErrSessionRequired)

			if n := len(f.identities(t, ada)); n != 0 {
				t.Errorf("%d identities, want none", n)
			}
		})
	}
}

func TestLinkRefusesAnIdentityLinkedToAnotherAccount(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	bob := f.user(t, "bob@example.com", true)
	f.linkIdentity(t, bob, f.provider, "fake-subject")
	session := f.session(t, ada)

	completion, err := f.run(t, linkInput(session), session)
	requireError(t, err, oidc.ErrIdentityLinkedElsewhere)
	requireOnlyIntent(t, completion, oidc.IntentLink)

	if len(f.identities(t, ada)) != 0 || len(f.identities(t, bob)) != 1 {
		t.Error("the identity moved or was duplicated")
	}

	if n := len(f.events(t, "identity_linked")); n != 0 {
		t.Errorf("%d identity_linked events, want none", n)
	}
}

func TestLinkRefusesASecondIdentityAtTheSameProvider(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	session := f.session(t, ada)
	f.linkIdentity(t, ada, f.provider, "ada-first")

	_, err := f.run(t, linkInput(session), session) // the provider now signs in fake-subject
	requireError(t, err, oidc.ErrProviderAlreadyLinked)

	f.fake.SetUser(fakeoidc.User{Subject: "ada-first"})

	_, err = f.run(t, linkInput(session), session) // the identity that is already linked
	requireError(t, err, oidc.ErrProviderAlreadyLinked)

	if n := len(f.identities(t, ada)); n != 1 {
		t.Errorf("%d identities, want the first one only", n)
	}
}

func TestInviteCreatesTheAccountWithTheIdentityLinked(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	inv := f.invite(t, inviteeEmail)
	f.fake.SetUser(
		fakeoidc.User{Subject: "newcomer-at-corp", Email: "someone.else@example.com", Name: " Grace Hopper "},
	)
	f.clock.Advance(time.Hour)

	completion, err := f.run(t, inviteInput(inv), nil)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}

	user, err := f.queries.GetUserByEmail(context.Background(), inviteeEmail)
	if err != nil {
		t.Fatalf("the invited account was not created: %v", err)
	}

	requireCompletion(t, completion, oidc.IntentInvite, user.ID)

	if user.DisplayName != "Grace Hopper" || user.Status != "active" {
		t.Errorf("user = %+v, want active Grace Hopper", user)
	}

	f.requireLastSignIn(t, user.ID)
	f.requireSignedIn(t, completion, user.ID)

	if n := f.count(t, "SELECT count(*) FROM password_credentials WHERE user_id = $1", user.ID); n != 0 {
		t.Errorf("%d passwords, want none", n)
	}

	linked := f.onlyIdentity(t, user.ID).ExternalIdentity
	if linked.Subject != "newcomer-at-corp" || linked.ID != completion.IdentityID {
		t.Errorf("linked identity = %+v, want newcomer-at-corp", linked)
	}

	if f.inviteOpen(t, inv) {
		t.Error("the invite is still open, want it used")
	}

	events := f.requireEvents(t, user.ID, "invite_used", "identity_linked", "sign_in_succeeded")
	requireDetail(t, events[0], map[string]any{"link_id": inv.id.String()})
	requireDetail(t, events[1], map[string]any{"provider": corpSlug, "identity_id": completion.IdentityID.String()})
	requireDetail(t, events[2], map[string]any{"method": "oidc", "provider": corpSlug})
}

func TestInviteWithoutAUsableNameNamesTheAccountAfterTheInvitedEmail(t *testing.T) {
	t.Parallel()

	for name, claim := range map[string]string{"no name": "", "control characters": "Grace\x00Hopper"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			inv := f.invite(t, inviteeEmail)
			f.fake.SetUser(fakeoidc.User{Subject: "newcomer-at-corp", Name: claim})

			if _, err := f.run(t, inviteInput(inv), nil); err != nil {
				t.Fatalf("Finish: %v", err)
			}

			user, err := f.queries.GetUserByEmail(context.Background(), inviteeEmail)
			if err != nil || user.DisplayName != "newcomer" {
				t.Errorf("display name = %q (%v), want newcomer", user.DisplayName, err)
			}
		})
	}
}

func TestInviteRequiresAnOpenInvite(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)

	_, _, err := f.flows.Start(context.Background(), inviteInput(issuedInvite{token: strings.Repeat("A", 43)}))
	requireError(t, err, accounts.ErrLinkGone)

	revoked := f.invite(t, "revoked@example.com")
	err = f.links.RevokeInvite(context.Background(), f.admin, revoked.id, testClient())
	if err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}

	_, _, err = f.flows.Start(context.Background(), inviteInput(revoked))
	requireError(t, err, accounts.ErrLinkGone)

	// The ID of an open invite is no token: it reaches logs and lists, and starts nothing.
	open := f.invite(t, "open@example.com")
	_, _, err = f.flows.Start(context.Background(), inviteInput(issuedInvite{token: open.id.String()}))
	requireError(t, err, accounts.ErrLinkGone)

	// An invite revoked while its invitee is at the provider creates no account.
	inv := f.invite(t, inviteeEmail)
	cb := f.authorize(t, inviteInput(inv))

	err = f.links.RevokeInvite(context.Background(), f.admin, inv.id, testClient())
	if err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}

	_, err = f.finish(t, cb, nil)
	requireError(t, err, accounts.ErrLinkGone)

	if _, err := f.queries.GetUserByEmail(context.Background(), inviteeEmail); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetUserByEmail error = %v, want no account", err)
	}
}

// An invite signs its invitee in, so it is not started from a session, which it would replace.
func TestInviteIsNotStartedFromASession(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)

	input := inviteInput(f.invite(t, inviteeEmail))
	input.Session = f.session(t, ada)

	_, _, err := f.flows.Start(context.Background(), input)
	requireError(t, err, oidc.ErrSignedIn)

	if n := f.flowCount(t); n != 0 {
		t.Errorf("%d flows stored, want none", n)
	}
}

// An invite comes back to a browser that signed in while the invitee was at the provider: the new account's session
// would replace the one that is there.
func TestInviteIsNotFinishedInABrowserThatSignedInMeanwhile(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	inv := f.invite(t, inviteeEmail)
	cb := f.authorize(t, inviteInput(inv))

	ada := f.user(t, "ada@example.com", true)

	completion, err := f.finish(t, cb, f.session(t, ada))
	requireError(t, err, oidc.ErrSignedIn)
	requireOnlyIntent(t, completion, oidc.IntentInvite)

	if got := f.fake.Requests(fakeoidc.TokenEndpoint); got != 0 {
		t.Errorf("%d codes redeemed, want none for an invite that comes back to a signed-in browser", got)
	}

	_, err = f.queries.GetUserByEmail(context.Background(), inviteeEmail)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetUserByEmail error = %v, want no account", err)
	}

	if !f.inviteOpen(t, inv) {
		t.Error("the invite is no longer open")
	}

	if n := len(f.events(t, "invite_used", "identity_linked", "sign_in_succeeded", "sign_in_failed")); n != 0 {
		t.Errorf("%d events recorded for a refused invite, want none", n)
	}

	// The flow is consumed, and the same invite still completes in a signed-out browser.
	_, err = f.finish(t, cb, nil)
	requireError(t, err, oidc.ErrFlowGone)

	if _, err = f.run(t, inviteInput(inv), nil); err != nil {
		t.Errorf("Finish of the same invite in a signed-out browser: %v", err)
	}
}

func TestInviteWithAnIdentityLinkedElsewhereKeepsTheInviteOpen(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	bob := f.user(t, "bob@example.com", true)
	f.linkIdentity(t, bob, f.provider, "fake-subject")
	inv := f.invite(t, inviteeEmail)

	_, err := f.run(t, inviteInput(inv), nil)
	requireError(t, err, oidc.ErrIdentityLinkedElsewhere)

	if _, err := f.queries.GetUserByEmail(context.Background(), inviteeEmail); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetUserByEmail error = %v, want no account", err)
	}

	if !f.inviteOpen(t, inv) {
		t.Error("the invite is no longer open")
	}

	if n := len(f.events(t, "invite_used", "identity_linked", "sign_in_succeeded")); n != 0 {
		t.Errorf("%d events recorded for a refused invite, want none", n)
	}
}

func TestInviteForAnEmailThatGainedAnAccountIsRefused(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	inv := f.invite(t, inviteeEmail)
	cb := f.authorize(t, inviteInput(inv))
	f.user(t, inviteeEmail, true)

	_, err := f.finish(t, cb, nil)
	requireError(t, err, accounts.ErrAccountExists)
}

func TestUnlinkRemovesTheIdentityAndRecordsTheEvent(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	identity := f.linkIdentity(t, ada, f.provider, "fake-subject")
	f.session(t, ada) // another one, for the unlinking to end

	if err := f.flows.Unlink(context.Background(), *f.session(t, ada), identity.ID, testClient()); err != nil {
		t.Fatalf("Unlink: %v", err)
	}

	if n := len(f.identities(t, ada)); n != 0 {
		t.Errorf("%d identities left, want none", n)
	}

	var sessions int

	err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM sessions WHERE user_id = $1", ada).Scan(&sessions)
	if err != nil || sessions != 1 {
		t.Errorf("%d sessions, %v; want the current one only", sessions, err)
	}

	events := f.events(t, "identity_unlinked")
	if len(events) != 1 {
		t.Fatalf("events = %+v, want one identity_unlinked", events)
	}

	requireActorAndTarget(t, events[0], ada, ada)
	requireDetail(t, events[0], map[string]any{"provider": corpSlug, "identity_id": identity.ID.String()})

	if events[0].IP == nil || *events[0].IP != testClient().IP {
		t.Errorf("event IP = %v, want %v", events[0].IP, testClient().IP)
	}

	_, err = f.run(t, signInInput(), nil)
	requireError(t, err, oidc.ErrSignInRefused)
}

func TestUnlinkKeepsTheLastSignInMethod(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	grace := f.user(t, "grace@example.com", false)
	first := f.linkIdentity(t, grace, f.provider, "grace-at-corp")
	other := f.addProvider(t, "other", "https://other.example.com", true)
	second := f.linkIdentity(t, grace, other, "grace-at-other")

	session := *f.session(t, grace)

	if err := f.flows.Unlink(context.Background(), session, second.ID, testClient()); err != nil {
		t.Fatalf("Unlink of one of two identities: %v", err)
	}

	err := f.flows.Unlink(context.Background(), session, first.ID, testClient())
	requireError(t, err, auth.ErrLastSignInMethod)

	if n := len(f.identities(t, grace)); n != 1 {
		t.Errorf("%d identities left, want the last one kept", n)
	}

	if n := len(f.events(t, "identity_unlinked")); n != 1 {
		t.Errorf("%d identity_unlinked events, want only the first unlink's", n)
	}
}

// An identity counts as a remaining way in only while it can sign in: its provider is enabled. The administration of
// providers counts ways in the same way.
func TestUnlinkKeepsTheLastIdentityThatCanSignIn(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		// other makes grace's identity at the other provider what the case needs.
		other     func(t *testing.T, f *flowFixture, other dbq.IdentityProvider)
		wantError error
	}{
		{name: "the other provider signs in", other: func(*testing.T, *flowFixture, dbq.IdentityProvider) {}},
		{
			name: "the other provider is disabled",
			other: func(t *testing.T, f *flowFixture, other dbq.IdentityProvider) {
				t.Helper()

				const disable = "UPDATE identity_providers SET enabled = false WHERE id = $1"

				if _, err := f.pool.Exec(context.Background(), disable, other.ID); err != nil {
					t.Fatalf("disabling other: %v", err)
				}
			},
			wantError: auth.ErrLastSignInMethod,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			grace := f.user(t, "grace@example.com", false)
			identity := f.linkIdentity(t, grace, f.provider, "grace-at-corp")
			other := f.addProvider(t, "other", "https://other.example.com", true)
			f.linkIdentity(t, grace, other, "grace-at-other")
			tc.other(t, f, other)

			err := f.flows.Unlink(context.Background(), *f.session(t, grace), identity.ID, testClient())
			requireError(t, err, tc.wantError)
		})
	}
}

// While password sign-in is off a kept password is not a way to sign in, so a user with a password cannot unlink their
// last identity that signs in until password sign-in is turned back on.
func TestUnlinkWhilePasswordSignInIsOffKeepsTheLastIdentityDespiteAPassword(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.linkIdentity(t, f.admin, f.provider, "admin-at-corp")
	ada := f.user(t, "ada@example.com", true)
	identity := f.linkIdentity(t, ada, f.provider, "ada-at-corp")
	session := *f.session(t, ada)

	f.passwordSignIn(t, false)

	err := f.flows.Unlink(context.Background(), session, identity.ID, testClient())
	requireError(t, err, auth.ErrLastSignInMethod)

	if n := len(f.identities(t, ada)); n != 1 {
		t.Errorf("ada has %d identities, want hers kept", n)
	}

	if n := len(f.events(t, "identity_unlinked")); n != 0 {
		t.Errorf("%d identity_unlinked events, want none", n)
	}

	f.passwordSignIn(t, true)

	if err = f.flows.Unlink(context.Background(), session, identity.ID, testClient()); err != nil {
		t.Fatalf("Unlink while password sign-in is on: %v", err)
	}
}

// A passkey is a way to sign in that remains, so the last identity can go, with password sign-in off.
func TestUnlinkWithAPasskeyKeepsAWayInWhilePasswordSignInIsOff(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.linkIdentity(t, f.admin, f.provider, "admin-at-corp")
	grace := f.user(t, "grace@example.com", false)
	identity := f.linkIdentity(t, grace, f.provider, "grace-at-corp")
	session := *f.session(t, grace)

	f.passwordSignIn(t, false)

	err := f.flows.Unlink(context.Background(), session, identity.ID, testClient())
	requireError(t, err, auth.ErrLastSignInMethod)

	f.withPasskey(t, grace)

	if err = f.flows.Unlink(context.Background(), session, identity.ID, testClient()); err != nil {
		t.Fatalf("Unlink with a passkey left: %v", err)
	}

	if n := len(f.identities(t, grace)); n != 0 {
		t.Errorf("grace has %d identities, want none", n)
	}
}

func TestConcurrentUnlinksKeepTheLastSignInMethod(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	grace := f.user(t, "grace@example.com", false)
	other := f.addProvider(t, "other", "https://other.example.com", true)
	ids := []uuid.UUID{
		f.linkIdentity(t, grace, f.provider, "grace-at-corp").ID,
		f.linkIdentity(t, grace, other, "grace-at-other").ID,
	}
	// Both unlinks come from one session: each ends the others.
	session := *f.session(t, grace)

	// Holding the identities' rows makes both unlinks wait at the latest when they delete, so they are certainly in
	// flight together: each could count two identities unless the user's sign-in methods are counted one at a time.
	ctx := context.Background()

	blocker, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = blocker.Rollback(ctx) })

	_, err = blocker.Exec(ctx, "SELECT 1 FROM external_identities WHERE user_id = $1 FOR UPDATE", grace)
	if err != nil {
		t.Fatalf("locking the identities: %v", err)
	}

	errs := make([]error, len(ids))

	var wg sync.WaitGroup

	for i, id := range ids {
		wg.Go(func() { errs[i] = f.flows.Unlink(ctx, session, id, testClient()) })
	}

	testutil.AwaitLockWaiters(t, f.pool, len(ids))

	if err := blocker.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	wg.Wait()

	succeeded := 0

	for _, err := range errs {
		switch {
		case err == nil:
			succeeded++
		case !errors.Is(err, auth.ErrLastSignInMethod):
			t.Errorf("Unlink: %v", err)
		}
	}

	if succeeded != 1 || len(f.identities(t, grace)) != 1 {
		t.Errorf("%d unlinks succeeded, %d identities left; want 1 and 1", succeeded, len(f.identities(t, grace)))
	}
}

func TestUnlinkTouchesOnlyTheUsersOwnIdentities(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	bob := f.user(t, "bob@example.com", true)
	bobs := f.linkIdentity(t, bob, f.provider, "bob-at-corp")

	session := *f.session(t, ada)

	for _, id := range []uuid.UUID{bobs.ID, uuid.NewV7()} {
		err := f.flows.Unlink(context.Background(), session, id, testClient())
		requireError(t, err, oidc.ErrIdentityNotFound)
	}

	if n := len(f.identities(t, bob)); n != 1 {
		t.Errorf("Bob has %d identities, want his one kept", n)
	}

	if n := len(f.events(t, "identity_unlinked")); n != 0 {
		t.Errorf("%d identity_unlinked events, want none", n)
	}
}

func TestUnlinkRequiresARecentSignIn(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	identity := f.linkIdentity(t, ada, f.provider, "fake-subject")
	session := *f.session(t, ada)

	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	err := f.flows.Unlink(context.Background(), session, identity.ID, testClient())
	requireError(t, err, auth.ErrReconfirmationRequired)

	if n := len(f.identities(t, ada)); n != 1 {
		t.Errorf("%d identities left, want the identity kept", n)
	}

	if n := len(f.events(t, "identity_unlinked")); n != 0 {
		t.Errorf("%d identity_unlinked events, want none", n)
	}

	// A new sign-in is recent again.
	if err := f.flows.Unlink(context.Background(), *f.session(t, ada), identity.ID, testClient()); err != nil {
		t.Fatalf("Unlink after signing in again: %v", err)
	}

	if n := len(f.identities(t, ada)); n != 0 {
		t.Errorf("%d identities left, want none", n)
	}
}

func TestUnlinkRequiresASessionOfTheUser(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	identity := f.linkIdentity(t, ada, f.provider, "fake-subject")
	session := *f.session(t, ada)

	if err := f.sessions.Delete(context.Background(), ada, session.ID); err != nil {
		t.Fatalf("Sessions.Delete: %v", err)
	}

	err := f.flows.Unlink(context.Background(), session, identity.ID, testClient())
	requireError(t, err, auth.ErrNoSession)

	if n := len(f.identities(t, ada)); n != 1 {
		t.Errorf("%d identities left, want the identity kept", n)
	}
}

// requirePresented checks the client secrets that issuer, named name, has received.
func requirePresented(t *testing.T, name string, issuer *fakeoidc.Provider, want ...string) {
	t.Helper()

	if got := issuer.PresentedSecrets(); !slices.Equal(got, want) {
		t.Errorf("%s received the client secrets %q, want %q", name, got, want)
	}
}

// finishDuring brings cb back to the callback, from a browser signed in with session (nil when signed out), and runs
// change while it is being answered: the callback has looked its provider up and waits for its flow. It returns the
// error that the callback returned.
func (f *flowFixture) finishDuring(
	t *testing.T,
	cb providerCallback,
	session *auth.Session,
	change func(),
) error {
	t.Helper()

	ctx := context.Background()

	blocker, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = blocker.Rollback(ctx) })

	if _, err = blocker.Exec(ctx, "SELECT 1 FROM oidc_flows FOR UPDATE"); err != nil {
		t.Fatalf("locking the flow: %v", err)
	}

	finished := make(chan error, 1)

	go func() {
		_, finishErr := f.finish(t, cb, session)
		finished <- finishErr
	}()

	testutil.AwaitLockWaiters(t, f.pool, 1)
	change()

	if err = blocker.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	return <-finished
}

// A provider that is disabled while a callback is being answered gets no code and no secret any more.
func TestAProviderDisabledDuringACallbackReceivesNothing(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)

	err := f.finishDuring(t, f.authorize(t, signInInput()), nil, func() {
		f.disableProvider(t)
	})
	requireError(t, err, oidc.ErrProviderNotFound)
	requirePresented(t, "the disabled provider", f.fake)
	f.requireProviderGoneRecorded(t)
}

// The same for a provider that is deleted: its event names the provider by its slug, so it can still be stored.
func TestAProviderDeletedDuringACallbackReceivesNothing(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	cb := f.authorize(t, signInInput())

	// A deletion takes the flows of the provider along, so it counts here only when it comes between the moment the
	// callback takes its flow and the moment it reads the configuration. The database deletes the provider just then.
	_, err := f.pool.Exec(context.Background(), `
		CREATE FUNCTION delete_provider() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN DELETE FROM identity_providers WHERE id = OLD.provider_id; RETURN NULL; END $$;
		CREATE TRIGGER delete_provider AFTER DELETE ON oidc_flows FOR EACH ROW EXECUTE FUNCTION delete_provider()`)
	if err != nil {
		t.Fatalf("creating the trigger: %v", err)
	}

	completion, err := f.finish(t, cb, nil)
	requireError(t, err, oidc.ErrProviderNotFound)
	requireOnlyIntent(t, completion, oidc.IntentSignIn)
	requirePresented(t, "the deleted provider", f.fake)
	f.requireProviderGoneRecorded(t)
}

// requireProviderGoneRecorded checks that the only failed sign-in recorded is one at corp, which was gone.
func (f *flowFixture) requireProviderGoneRecorded(t *testing.T) {
	t.Helper()

	event := f.onlyEvent(t, "sign_in_failed", "sign_in_failed")
	requireDetail(t, event, map[string]any{"method": "oidc", "provider": corpSlug, "reason": "provider_gone"})
	requireIP(t, event)
}

// The provider has checked who signs in, so the code of an authenticator app is not asked for on top.
func TestSignInThroughAProviderAsksForNoCodeOfTheAuthenticatorApp(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	f.linkIdentity(t, ada, f.provider, "fake-subject")

	_, err := f.pool.Exec(context.Background(),
		"INSERT INTO authenticators (user_id, created_at, confirmed_at) VALUES ($1, $2, $2)", ada, f.clock.Now())
	if err != nil {
		t.Fatalf("storing the authenticator: %v", err)
	}

	completion, err := f.run(t, signInInput(), nil)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}

	f.requireSignedIn(t, completion, ada)
}

// What the provider answers is checked again when it is stored: it may have been turned off while it was asked.
func TestAProviderTurnedOffWhileItAnswersChangesNothing(t *testing.T) {
	t.Parallel()

	for _, intent := range []oidc.Intent{oidc.IntentSignIn, oidc.IntentLink, oidc.IntentInvite} {
		t.Run(string(intent), func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			ada := f.user(t, "ada@example.com", true)

			var session *auth.Session

			input := signInInput()

			switch intent {
			case oidc.IntentSignIn:
				f.linkIdentity(t, ada, f.provider, "fake-subject")
			case oidc.IntentLink:
				session = f.session(t, ada)
				input = linkInput(session)
			case oidc.IntentInvite:
				input = inviteInput(f.invite(t, inviteeEmail))
			}

			before := f.count(t, "SELECT count(*) FROM external_identities")
			sessions := f.count(t, "SELECT count(*) FROM sessions")
			cb := f.authorize(t, input)
			f.fake.SetClaims(func(map[string]any) { f.disableProvider(t) })

			_, err := f.finish(t, cb, session)
			requireError(t, err, oidc.ErrProviderNotFound)

			if n := f.count(t, "SELECT count(*) FROM external_identities"); n != before {
				t.Errorf("%d identities, want %d", n, before)
			}

			if n := f.count(t, "SELECT count(*) FROM sessions"); n != sessions {
				t.Errorf("%d sessions, want %d", n, sessions)
			}

			if n := f.count(t, "SELECT count(*) FROM users"); n != 2 {
				t.Errorf("%d users, want no account created", n)
			}

			if intent == oidc.IntentSignIn {
				f.requireProviderGoneRecorded(t)
			}
		})
	}
}

// A client that hangs up while the provider is asked must not thereby keep a refused sign-in off the record.
func TestARefusedSignInIsRecordedWhenTheClientHangsUp(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	cb := f.authorize(t, signInInput())

	ctx, hangUp := context.WithCancel(context.Background())
	defer hangUp()

	f.fake.SetClaims(func(map[string]any) { hangUp() })

	_, err := f.flows.Finish(ctx, oidc.CallbackInput{
		ProviderSlug: corpSlug, State: cb.state, Code: cb.code, Bound: true, Client: testClient(),
	})
	requireError(t, err, oidc.ErrSignInRefused)

	event := f.onlyEvent(t, "sign_in_failed", "sign_in_failed")
	requireDetail(t, event, map[string]any{"method": "oidc", "provider": corpSlug, "reason": "unlinked_identity"})
}

// The email is only shown to the user, so one that could not be shown as it is, or not be stored, is left out.
func TestLinkKeepsAnEmailWithUnprintableCharactersOutOfTheHint(t *testing.T) {
	t.Parallel()

	for name, email := range map[string]string{
		"a NUL": "ada\x00@example.com", "a line break": "ada\n@example.com", "a direction override": "ada\u202e@example.com",
		"spaces only": "   ",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			ada := f.user(t, "ada@example.com", true)
			session := f.session(t, ada)
			f.fake.SetUser(fakeoidc.User{Subject: "ada-at-corp", Email: email})

			if _, err := f.run(t, linkInput(session), session); err != nil {
				t.Fatalf("Finish: %v", err)
			}

			if hint := f.onlyIdentity(t, ada).ExternalIdentity.EmailHint; hint != nil {
				t.Errorf("email_hint = %q, want none", *hint)
			}
		})
	}
}

func TestASubjectThatIsNoneOfOpenIDConnectIsRefused(t *testing.T) {
	t.Parallel()

	for name, subject := range map[string]string{"too long": strings.Repeat("s", 256), "a NUL": "ada\x00"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			ada := f.user(t, "ada@example.com", true)
			session := f.session(t, ada)
			f.fake.SetUser(fakeoidc.User{Subject: subject})

			_, err := f.run(t, linkInput(session), session)
			requireError(t, err, oidc.ErrInvalidIDToken)

			if n := len(f.identities(t, ada)); n != 0 {
				t.Errorf("%d identities, want none", n)
			}
		})
	}
}

// Of an invite's two ways to be completed, a password and a provider, one wins.
func TestAnInviteCompletedWithAPasswordMeanwhileIsGone(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	inv := f.invite(t, inviteeEmail)
	cb := f.authorize(t, inviteInput(inv))

	const password = "correct horse battery staple"

	testutil.RegisterSecret(t, password)
	f.fake.SetClaims(func(map[string]any) {
		completion, err := f.links.CompleteLink(context.Background(), accounts.CompleteLinkInput{
			Token: inv.token, DisplayName: "Grace", Password: password, Client: testClient(),
		})
		if err != nil {
			t.Errorf("CompleteLink: %v", err)

			return
		}

		testutil.RegisterSecret(t, completion.Token)
	})

	_, err := f.finish(t, cb, nil)
	requireError(t, err, accounts.ErrLinkGone)

	if n := f.count(t, "SELECT count(*) FROM external_identities"); n != 0 {
		t.Errorf("%d identities, want none", n)
	}
}

// A change of the provider that is under way is waited for, not overtaken: an invitee has no row of their own that the
// change could have locked, so only the lock on the provider holds them back.
func TestJoiningWaitsForAChangeOfTheProviderThatIsUnderWay(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	cb := f.authorize(t, inviteInput(f.invite(t, inviteeEmail)))
	change, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = change.Rollback(context.Background()) })

	if _, err = change.Exec(t.Context(), "UPDATE identity_providers SET enabled = false"); err != nil {
		t.Fatalf("disabling the provider: %v", err)
	}

	joined := make(chan error, 1)

	// Outside the change the provider still reads as enabled, so the code is redeemed.
	go func() {
		_, finishErr := f.finish(t, cb, nil)
		joined <- finishErr
	}()

	testutil.AwaitLockWaiters(t, f.pool, 1)

	if err = change.Commit(t.Context()); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	requireError(t, <-joined, oidc.ErrProviderNotFound)

	if n := f.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d users, want no account created", n)
	}
}

// Starts of one source take turns, so that two at once cannot both take the last free place.
func TestStartsAtOnceDoNotPassTheLimit(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	input := signInFrom("192.0.2.10")
	f.start(t, input)
	f.copyOnlyFlow(t, 98)

	// Holds a start between counting the flows and storing its own: the reference to the provider waits.
	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	if _, err = holder.Exec(t.Context(), "SELECT 1 FROM identity_providers FOR UPDATE"); err != nil {
		t.Fatalf("locking the provider: %v", err)
	}

	errs := make([]error, 2)

	var wg sync.WaitGroup

	for i := range errs {
		wg.Go(func() {
			authURL, state, startErr := f.flows.Start(context.Background(), input)
			if startErr == nil {
				registerFlowSecrets(t, authURL)
				testutil.RegisterSecret(t, state)
			}

			errs[i] = startErr
		})
	}

	testutil.AwaitLockWaiters(t, f.pool, len(errs))

	if err = holder.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	wg.Wait()

	if n := f.flowCount(t); n != 100 {
		t.Errorf("%d flows stored (errors %v), want 100", n, errs)
	}
}

// The identity is looked up before the user's row is locked, and looked up again under the lock: unlinking is how a
// user shuts out an account at the provider that somebody else controls, so a sign-in that waited for it must not
// outlive it.
func TestASignInBesideTheUnlinkingOfItsIdentityIsRefused(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	identity := f.linkIdentity(t, ada, f.provider, "fake-subject")
	session := f.session(t, ada)
	cb := f.authorize(t, signInInput())

	release := f.holdEvents(t)
	unlinked, signedIn := make(chan error, 1), make(chan error, 1)

	go func() { unlinked <- f.flows.Unlink(context.Background(), *session, identity.ID, testClient()) }()

	testutil.AwaitLockWaiters(t, f.pool, 1)

	go func() {
		defer close(signedIn)

		_, err := f.finish(t, cb, nil)
		signedIn <- err
	}()

	testutil.AwaitLockWaiters(t, f.pool, 2)
	release()

	if err := <-unlinked; err != nil {
		t.Fatalf("Unlink: %v", err)
	}

	requireError(t, <-signedIn, oidc.ErrSignInRefused)

	if n := f.sessionCount(t, ada); n != 1 {
		t.Errorf("%d sessions, want only the one that unlinked", n)
	}

	event := f.onlyEvent(t, "sign_in_failed", "sign_in_failed")
	requireDetail(t, event, map[string]any{"method": "oidc", "provider": corpSlug, "reason": "unlinked_identity"})
}

// A slug can be given to another provider while a callback is answered. That one must not be sent the code of the
// first, nor be shown a secret for it.
func TestASlugThatPassesToAnotherProviderDuringACallbackSendsItNothing(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	other := fakeoidc.New(t, f.clock)

	err := f.finishDuring(t, f.authorize(t, signInInput()), nil, func() {
		if _, err := f.pool.Exec(context.Background(), "UPDATE identity_providers SET slug = 'renamed'"); err != nil {
			t.Errorf("renaming the provider: %v", err)
		}

		f.addProvider(t, corpSlug, other.Issuer(), true)
	})
	requireError(t, err, oidc.ErrProviderNotFound)
	requirePresented(t, "the provider that now has the slug", other)
	requirePresented(t, "the provider of the flow", f.fake)

	for _, endpoint := range []fakeoidc.Endpoint{fakeoidc.DiscoveryEndpoint, fakeoidc.TokenEndpoint} {
		if n := other.Requests(endpoint); n != 0 {
			t.Errorf("the provider that now has the slug was asked at %s %d times, want never", endpoint, n)
		}
	}
}

// unrepeated returns f with its flows and the connections they use changed so that a deadlock is not ended in time to
// be repeated unseen: waiting for long ends with an error.
func (f *flowFixture) unrepeated(t *testing.T) *flowFixture {
	t.Helper()

	poolConfig := f.pool.Config()
	poolConfig.ConnConfig.RuntimeParams["deadlock_timeout"] = "1min"
	poolConfig.ConnConfig.RuntimeParams["lock_timeout"] = "10s"

	pool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	if err != nil {
		t.Fatalf("opening a pool: %v", err)
	}

	t.Cleanup(pool.Close)

	unrepeated := *f
	unrepeated.pool, unrepeated.config.DB = pool, store.NewDB(pool)
	unrepeated.flows = oidc.NewFlows(unrepeated.config)

	return &unrepeated
}

// A link locks the user before the provider, as the withdrawal of a provider does: a user who links one provider while
// another that they are linked through is withdrawn would otherwise hold what the withdrawal waits for, and wait for
// it.
func TestALinkBesideAProviderWithdrawalDoesNotDeadlock(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t).unrepeated(t)
	ada := f.user(t, "ada@example.com", true)
	other := f.addProvider(t, "other", "https://other.example.com", true)
	f.linkIdentity(t, ada, other, "ada-at-other")
	session := f.session(t, ada)
	cb := f.authorize(t, linkInput(session))

	// Lets the providers be shared but not changed, so the withdrawal stops between locking the users and the
	// providers.
	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	if _, err = holder.Exec(t.Context(), "SELECT 1 FROM identity_providers FOR KEY SHARE"); err != nil {
		t.Fatalf("locking the providers: %v", err)
	}

	withdrawn, linked := make(chan error, 1), make(chan error, 1)

	// Ada withdraws it herself, so that her session stays for the link.
	go func() { withdrawn <- f.providers().Delete(context.Background(), ada, other.ID, testClient()) }()

	testutil.AwaitLockWaiters(t, f.pool, 1)

	go func() {
		defer close(linked)

		_, finishErr := f.finish(t, cb, session)
		linked <- finishErr
	}()

	testutil.AwaitLockWaiters(t, f.pool, 2)

	if err = holder.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	if err = <-withdrawn; err != nil {
		t.Errorf("withdrawing the other provider: %v", err)
	}

	if err = <-linked; err != nil {
		t.Errorf("linking: %v", err)
	}
}

// The provider or the invite can go between the moment a start looks it up and the moment it stores the flow. The
// database takes it away just then.
func TestAStartWhoseProviderOrInviteIsGoneWhenTheFlowIsStoredIsRefused(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		remove string
		want   error
	}{
		"the provider": {"DELETE FROM identity_providers WHERE id = NEW.provider_id", oidc.ErrProviderNotFound},
		"the invite":   {"DELETE FROM one_time_links WHERE id = NEW.link_id", accounts.ErrLinkGone},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			input := inviteInput(f.invite(t, inviteeEmail))

			_, err := f.pool.Exec(context.Background(), `
				CREATE FUNCTION remove_it() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN `+tc.remove+`; RETURN NEW; END $$;
				CREATE TRIGGER remove_it BEFORE INSERT ON oidc_flows FOR EACH ROW EXECUTE FUNCTION remove_it()`)
			if err != nil {
				t.Fatalf("creating the trigger: %v", err)
			}

			_, _, err = f.flows.Start(context.Background(), input)
			requireError(t, err, tc.want)

			if n := f.flowCount(t); n != 0 {
				t.Errorf("%d flows stored, want none", n)
			}
		})
	}
}

// Both users find the identity free, so the database has to decide between them.
func TestAnIdentityLinkedByTwoUsersAtOnceGoesToOneOfThem(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada, bob := f.user(t, "ada@example.com", true), f.user(t, "bob@example.com", true)
	sessions := []*auth.Session{f.session(t, ada), f.session(t, bob)}
	callbacks := []providerCallback{
		f.authorize(t, linkInput(sessions[0])), f.authorize(t, linkInput(sessions[1])),
	}

	release := f.holdEvents(t)
	results := []chan error{make(chan error, 1), make(chan error, 1)}

	for i := range results {
		go func() {
			defer close(results[i])

			_, err := f.finish(t, callbacks[i], sessions[i])
			results[i] <- err
		}()

		// The first waits to record the link it has stored, the second for that link.
		testutil.AwaitLockWaiters(t, f.pool, i+1)
	}

	release()

	if err := <-results[0]; err != nil {
		t.Errorf("the first link: %v", err)
	}

	requireError(t, <-results[1], oidc.ErrIdentityLinkedElsewhere)

	if len(f.identities(t, ada)) != 1 || len(f.identities(t, bob)) != 0 {
		t.Errorf("identities: ada %d, bob %d; want 1 and 0", len(f.identities(t, ada)), len(f.identities(t, bob)))
	}
}

// The flow is taken before the code goes to the provider, so a callback that is repeated after a failure cannot send it
// a second time.
func TestACallbackRepeatedAfterARejectedCodeSendsNothingAgain(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	cb := f.authorize(t, signInInput())
	cb.code = "forged-code"

	_, err := f.finish(t, cb, nil)
	requireError(t, err, oidc.ErrCodeRejected)

	_, err = f.finish(t, cb, nil)
	requireError(t, err, oidc.ErrFlowGone)

	if n := f.fake.Requests(fakeoidc.TokenEndpoint); n != 1 {
		t.Errorf("%d token requests, want 1", n)
	}
}

// A display name has a limit, which the part of an address before the @ can pass.
func TestInviteCutsALongNameTakenFromTheEmail(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	email := strings.Repeat("n", 90) + "@example.com"
	inv := f.invite(t, email)
	f.fake.SetUser(fakeoidc.User{Subject: "newcomer-at-corp"})

	if _, err := f.run(t, inviteInput(inv), nil); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	user, err := f.queries.GetUserByEmail(context.Background(), email)
	if err != nil || user.DisplayName != strings.Repeat("n", 80) {
		t.Errorf("display name = %q (%v), want 80 characters of the address", user.DisplayName, err)
	}
}
