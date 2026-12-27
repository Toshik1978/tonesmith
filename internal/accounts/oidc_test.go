package accounts_test

import (
	"context"
	"net/url"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

const (
	// raceSlug names the provider of these tests, and raceSubject who signs in at it.
	raceSlug    = "corp"
	raceSubject = "fake-subject"
)

// raceProvider is an identity provider of f with the flows that sign in through it.
type raceProvider struct {
	f     *fixture
	id    uuid.UUID
	fake  *fakeoidc.Provider
	flows *oidc.Flows
}

// provider adds an enabled identity provider, backed by a fake one.
func (f *fixture) provider(t *testing.T) raceProvider {
	t.Helper()
	testutil.RegisterSecret(t, fakeoidc.ClientSecret)

	fake := fakeoidc.New(t, f.clock)

	verifier, err := oidc.NewVerifier(oidc.Config{
		Logger: testutil.NewLogCapture(t).Logger(), Clock: f.clock, HTTPClient: fake.Client(),
	})
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}

	instance := settings.NewService(settings.Config{
		DB: store.NewDB(f.pool), Registry: settings.Default(), Keyring: raceKeyring(t), Clock: f.clock,
	})
	providers := oidc.NewProviders(oidc.ProvidersConfig{
		DB: store.NewDB(f.pool), Settings: instance, PublicURL: "https://tonesmith.example.com", Clock: f.clock,
	})
	secret := fakeoidc.ClientSecret

	view, err := providers.Create(
		context.Background(),
		f.createUser(t, "operator@example.com"),
		fake.Issuer(),
		oidc.ProviderInput{
			Slug:         raceSlug,
			DisplayName:  "Corp ID",
			ClientID:     fakeoidc.ClientID,
			ClientSecret: &secret,
			Enabled:      new(true),
		},
		issuerClient(),
	)
	if err != nil {
		t.Fatalf("adding the provider: %v", err)
	}

	return raceProvider{f: f, id: view.ID, fake: fake, flows: oidc.NewFlows(oidc.FlowsConfig{
		DB: store.NewDB(f.pool), Verifier: verifier, Providers: providers, Settings: instance, Sessions: f.sessions,
		Links: f.links, Clock: f.clock, Random: f.random,
	})}
}

// link links the fake provider's user to userID and returns the ID of the identity.
func (p raceProvider) link(t *testing.T, userID uuid.UUID) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	p.f.exec(t, `INSERT INTO external_identities (id, user_id, provider_id, issuer, subject, linked_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, id, userID, p.id, p.fake.Issuer(), raceSubject, p.f.clock.Now())

	return id
}

// flow starts a flow with input, plays the browser at the provider and returns what finishes it at the callback.
func (p raceProvider) flow(t *testing.T, input oidc.StartInput) func() error {
	t.Helper()

	input.ProviderSlug = raceSlug

	authURL, state, err := p.flows.Start(t.Context(), input)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parsing the authorization URL: %v", err)
	}

	testutil.RegisterSecret(t, state, parsed.Query().Get("nonce"))

	code, _, err := p.fake.Authorize(t.Context(), authURL)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	return func() error {
		completion, err := p.flows.Finish(context.Background(), oidc.CallbackInput{
			ProviderSlug: raceSlug, State: state, Code: code, Session: input.Session, Bound: true,
			Client: issuerClient(),
		})
		registerIfAny(t, completion.Token)

		return err //nolint:wrapcheck // compared by the test as it is
	}
}

// signedIn is the session the account asks from, as a request reads it.
func (a raceAccount) signedIn(t *testing.T) *auth.Session {
	t.Helper()

	now := a.f.clock.Now()

	return &auth.Session{ID: a.session, UserID: a.user, AuthenticatedAt: now}
}
