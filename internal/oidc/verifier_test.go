package oidc_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/testutil"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

const (
	redirectURL = "https://tonesmith.example.com/auth/oidc/fake/callback"
	flowState   = "0b6f2c1e-5d0a-4f43-9a3e-2f61c1d6a7b8"
	// requestTimeout is the fixture's timeout for a request to the provider. It is far beyond what a healthy fake
	// provider needs even on a loaded machine: a request that reached it would be repeated and change the request
	// counts the tests compare.
	requestTimeout = 10 * time.Second
	// shortTimeout is the timeout of the tests about the timeout itself. It applies only to the call that hangs: see
	// hungCallProbe.
	shortTimeout = 300 * time.Millisecond
	// hangFor is how long a hung endpoint holds a request. A call that took half of it was not cut off by the
	// timeout, which is the only thing that can end it early.
	hangFor    = time.Minute
	fetchTries = 3
	// leeway is how far ahead of this clock a token may say it was made or becomes valid.
	leeway = 5 * time.Minute
)

// startedAt is the fake clock time at which every test signs in.
func startedAt() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

type fixture struct {
	fake     *fakeoidc.Provider
	clock    *clock.FakeClock
	logs     *testutil.LogCapture
	verifier *oidc.Verifier
	provider oidc.Provider
	waits    *waits
}

// waits records what the verifier waited between retries, and waits for none of it.
type waits struct {
	mu   sync.Mutex
	took []time.Duration
}

func (w *waits) sleep(ctx context.Context, d time.Duration) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.took = append(w.took, d)

	return ctx.Err() //nolint:wrapcheck // the test's stand-in for the wait
}

func (w *waits) all() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()

	return slices.Clone(w.took)
}

// fixtureConfig is what a [fixtureOption] changes: the verifier's configuration and the probe, if any, in front of
// its transport.
type fixtureConfig struct {
	verifier oidc.Config
	probe    *hungCallProbe
}

// fixtureOption changes the configuration newFixture gives the verifier.
type fixtureOption func(*fixtureConfig)

// withMaxDelay sets the longest wait between retries.
func withMaxDelay(d time.Duration) fixtureOption {
	return func(cfg *fixtureConfig) { cfg.verifier.RetryMaxDelay = d }
}

// withHungCall limits the calls to path to the shortTimeout, and them alone: see hungCallProbe.
func withHungCall(path fakeoidc.Endpoint) (fixtureOption, *hungCallProbe) {
	probe := &hungCallProbe{path: string(path), timeout: shortTimeout}

	return func(cfg *fixtureConfig) {
		cfg.verifier.RequestTimeout = shortTimeout
		cfg.probe = probe
	}, probe
}

// withTransportAround puts the transport that around makes in front of the provider's.
func withTransportAround(around func(http.RoundTripper) http.RoundTripper) fixtureOption {
	return func(cfg *fixtureConfig) {
		client := *cfg.verifier.HTTPClient
		client.Transport = around(client.Transport)
		cfg.verifier.HTTPClient = &client
	}
}

func newFixture(t *testing.T, options ...fixtureOption) *fixture {
	t.Helper()

	clk := clock.NewFakeClock(startedAt())
	fake := fakeoidc.New(t, clk)
	logs := testutil.NewLogCapture(t)

	cfg := fixtureConfig{verifier: oidc.Config{
		Logger:         logs.Logger(),
		Clock:          clk,
		HTTPClient:     fake.Client(),
		RequestTimeout: requestTimeout,
		FetchAttempts:  fetchTries,
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  4 * time.Millisecond,
	}}

	for _, option := range options {
		option(&cfg)
	}

	if cfg.probe != nil {
		client := *cfg.verifier.HTTPClient
		client.Transport = cfg.probe.around(client.Transport)
		cfg.verifier.HTTPClient = &client
	}

	verifier, err := oidc.NewVerifier(cfg.verifier)
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}

	waited := &waits{}
	oidc.SetSleep(verifier, waited.sleep)

	return &fixture{
		waits:    waited,
		fake:     fake,
		clock:    clk,
		logs:     logs,
		verifier: verifier,
		provider: oidc.Provider{
			Issuer:       fake.Issuer(),
			ClientID:     fakeoidc.ClientID,
			ClientSecret: fakeoidc.ClientSecret,
			Scopes:       []string{"openid", "email", "profile"},
			RedirectURL:  redirectURL,
		},
	}
}

// callback is what the provider sends back to the redirect URL.
type callback struct {
	code  string
	state string
}

// tryStart begins a sign-in with ctx: it makes the flow's secrets and asks for the authorization URL.
func (f *fixture) tryStart(ctx context.Context, t *testing.T) (oidc.AuthRequest, string, error) {
	t.Helper()

	req, err := oidc.NewAuthRequest(clock.NewFakeRandom(), flowState)
	if err != nil {
		t.Fatalf("NewAuthRequest: %v", err)
	}

	testutil.RegisterSecret(t, req.State, req.Nonce, req.PKCEVerifier)

	authURL, err := f.verifier.AuthorizationURL(ctx, f.provider, req)

	return req, authURL, err //nolint:wrapcheck // compared with the exact sentinels
}

// start begins a sign-in that must succeed.
func (f *fixture) start(t *testing.T) (oidc.AuthRequest, string) {
	t.Helper()

	req, authURL, err := f.tryStart(t.Context(), t)
	if err != nil {
		t.Fatalf("AuthorizationURL: %v", err)
	}

	return req, authURL
}

// exchange finishes the sign-in req started with cb.
func (f *fixture) exchange(t *testing.T, req oidc.AuthRequest, cb callback) (oidc.Identity, error) {
	t.Helper()

	return f.verifier.Exchange(t.Context(), f.provider, req, cb.code, cb.state) //nolint:wrapcheck // the sentinels
}

// signIn runs a sign-in through the fake provider up to the callback the browser would bring back.
func (f *fixture) signIn(t *testing.T) (oidc.AuthRequest, callback) {
	t.Helper()

	req, authURL := f.start(t)

	code, state, err := f.fake.Authorize(t.Context(), authURL)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	return req, callback{code: code, state: state}
}

func TestNewAuthRequestMakesStateNonceAndPKCEVerifier(t *testing.T) {
	t.Parallel()

	req, err := oidc.NewAuthRequest(clock.NewFakeRandom(), flowState)
	if err != nil {
		t.Fatalf("NewAuthRequest: %v", err)
	}

	if req.State != flowState {
		t.Errorf("State = %q, want %q", req.State, flowState)
	}

	// RFC 7636: a verifier is 43 to 128 unreserved characters; 32 random bytes in base64url make 43.
	if len(req.PKCEVerifier) != 43 || len(req.Nonce) != 43 {
		t.Errorf("verifier %q and nonce %q must be 43 characters", req.PKCEVerifier, req.Nonce)
	}

	if req.Nonce == req.PKCEVerifier {
		t.Error("nonce and PKCE verifier must be independent random values")
	}

	if _, err := oidc.NewAuthRequest(clock.NewFakeRandom(), ""); err == nil {
		t.Error("NewAuthRequest with an empty state succeeded")
	}
}

func TestAuthorizationURLRequestsCodeWithPKCES256AndNonce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	req, authURL := f.start(t)

	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse %q: %v", authURL, err)
	}

	if !strings.HasPrefix(authURL, f.fake.Issuer()+"/") {
		t.Errorf("URL %q is not at the provider's authorization endpoint", authURL)
	}

	challenge := sha256.Sum256([]byte(req.PKCEVerifier))
	want := map[string]string{
		"response_type":         "code",
		"client_id":             fakeoidc.ClientID,
		"redirect_uri":          redirectURL,
		"scope":                 "openid email profile",
		"state":                 flowState,
		"nonce":                 req.Nonce,
		"max_age":               "60",
		"code_challenge_method": "S256",
		"code_challenge":        base64.RawURLEncoding.EncodeToString(challenge[:]),
	}

	query := parsed.Query()
	for key, value := range want {
		if got := query.Get(key); got != value {
			t.Errorf("%s = %q, want %q", key, got, value)
		}
	}

	if query.Has("code_verifier") || strings.Contains(authURL, req.PKCEVerifier) {
		t.Error("the authorization URL reveals the PKCE verifier")
	}
}

func TestExchangeReturnsTheVerifiedIdentity(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.SetUser(fakeoidc.User{Subject: "subject-42", Email: "ada@example.com", Name: "Ada Lovelace"})

	req, cb := f.signIn(t)

	identity, err := f.exchange(t, req, cb)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	want := oidc.Identity{
		Issuer:  f.fake.Issuer(),
		Subject: "subject-42",
		Email:   "ada@example.com",
		Name:    "Ada Lovelace",

		AuthenticatedAt: f.clock.Now(), // the token does not say when
	}
	if identity != want {
		t.Errorf("identity = %+v, want %+v", identity, want)
	}
}

func TestExchangeTakesTheTimeOfTheSignInFromTheProvider(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		authTime float64
		want     func(now time.Time) time.Time
	}{
		"an earlier one": {
			authTime: -3600, want: func(now time.Time) time.Time { return now.Add(-time.Hour) },
		},
		"a later one counts as now":      {authTime: 60, want: func(now time.Time) time.Time { return now }},
		"one far off does not overflow":  {authTime: 1e30, want: func(now time.Time) time.Time { return now }},
		"one before 1970 is the longest": {authTime: -1e30, want: func(time.Time) time.Time { return time.Unix(0, 0) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			now := f.clock.Now()
			f.fake.SetClaims(func(claims map[string]any) { claims["auth_time"] = float64(now.Unix()) + tc.authTime })

			req, cb := f.signIn(t)

			identity, err := f.exchange(t, req, cb)
			if err != nil || !identity.AuthenticatedAt.Equal(tc.want(now)) {
				t.Errorf("AuthenticatedAt = %v, %v; want %v", identity.AuthenticatedAt, err, tc.want(now))
			}
		})
	}
}

// go-oidc accepts one issuer that is not spelled as configured: ID tokens of accounts.google.com may name it without
// the scheme. The identity has the provider's issuer all the same, the one it is stored and looked up with.
func TestExchangeNamesTheIssuerOfTheProviderWhenTheIDTokenLeavesItsSchemeOut(t *testing.T) {
	t.Parallel()

	const host = "accounts.google.com"

	elsewhere := &hostElsewhere{host: host}
	f := newFixture(t, withTransportAround(func(next http.RoundTripper) http.RoundTripper {
		elsewhere.next = next

		return elsewhere
	}))
	elsewhere.address = strings.TrimPrefix(f.fake.Issuer(), "https://")

	f.provider.Issuer = "https://" + host
	f.fake.NameIssuer(f.provider.Issuer)
	f.fake.SetClaims(func(claims map[string]any) { claims["iss"] = host })

	req, cb := f.signIn(t)

	identity, err := f.exchange(t, req, cb)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	if identity.Issuer != f.provider.Issuer {
		t.Errorf("Issuer = %q, want the provider's, %q", identity.Issuer, f.provider.Issuer)
	}
}

// hostElsewhere is a transport that takes the requests for host to the server at address.
type hostElsewhere struct {
	host, address string
	next          http.RoundTripper
}

func (h *hostElsewhere) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == h.host {
		req = req.Clone(req.Context())
		req.URL.Host = h.address
	}

	return h.next.RoundTrip(req) //nolint:wrapcheck // The test passes the request on as it is.
}

func TestExchangeLeavesOptionalClaimsEmpty(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.SetUser(fakeoidc.User{Subject: "subject-only"})

	req, cb := f.signIn(t)

	identity, err := f.exchange(t, req, cb)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	if identity.Subject != "subject-only" || identity.Email != "" || identity.Name != "" {
		t.Errorf("identity = %+v, want only the subject", identity)
	}
}

func TestExchangeRefusesAMismatchedStateBeforeRedeemingTheCode(t *testing.T) {
	t.Parallel()

	for name, state := range map[string]string{"other": "another-flow", "missing": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			req, cb := f.signIn(t)
			cb.state = state

			_, err := f.exchange(t, req, cb)
			if !errors.Is(err, oidc.ErrStateMismatch) {
				t.Fatalf("Exchange error = %v, want ErrStateMismatch", err)
			}

			if n := f.fake.Requests(fakeoidc.TokenEndpoint); n != 0 {
				t.Errorf("token endpoint called %d times, want 0", n)
			}
		})
	}
}

func TestExchangeRefusesACodeTheProviderRejects(t *testing.T) {
	t.Parallel()

	tests := map[string]func(req *oidc.AuthRequest, cb *callback, provider *oidc.Provider){
		"wrong PKCE verifier": func(req *oidc.AuthRequest, _ *callback, _ *oidc.Provider) {
			req.PKCEVerifier = strings.Repeat("v", 43)
		},
		"unknown code": func(_ *oidc.AuthRequest, cb *callback, _ *oidc.Provider) { cb.code = "forged" },
		"missing code": func(_ *oidc.AuthRequest, cb *callback, _ *oidc.Provider) { cb.code = "" },
		"other redirect": func(_ *oidc.AuthRequest, _ *callback, p *oidc.Provider) {
			p.RedirectURL = "https://tonesmith.example.com/elsewhere"
		},
	}

	for name, tamper := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			req, cb := f.signIn(t)
			provider := f.provider
			tamper(&req, &cb, &provider)

			_, err := f.verifier.Exchange(t.Context(), provider, req, cb.code, cb.state)
			if !errors.Is(err, oidc.ErrCodeRejected) {
				t.Fatalf("Exchange error = %v, want ErrCodeRejected", err)
			}

			// A refused exchange is never retried, not even with another client authentication style.
			if n := f.fake.Requests(fakeoidc.TokenEndpoint); n > 1 {
				t.Errorf("token endpoint called %d times, want at most 1", n)
			}
		})
	}
}

// The provider refuses the client itself, which the operator has another thing to put right for than a bad code.
func TestExchangeReportsRefusedClientCredentials(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	req, cb := f.signIn(t)
	f.provider.ClientSecret = "wrong-made-up-secret"

	_, err := f.exchange(t, req, cb)
	if !errors.Is(err, oidc.ErrClientRejected) || !errors.Is(err, oidc.ErrCodeRejected) {
		t.Fatalf("Exchange error = %v, want ErrClientRejected, which is ErrCodeRejected too", err)
	}

	if n := f.fake.Requests(fakeoidc.TokenEndpoint); n != 1 {
		t.Errorf("token endpoint called %d times, want 1", n)
	}
}

func TestExchangeRedeemsACodeOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	req, cb := f.signIn(t)

	if _, err := f.exchange(t, req, cb); err != nil {
		t.Fatalf("first Exchange: %v", err)
	}

	if _, err := f.exchange(t, req, cb); !errors.Is(err, oidc.ErrCodeRejected) {
		t.Fatalf("second Exchange error = %v, want ErrCodeRejected", err)
	}
}

// Each token is wrong in one way only, and is refused for that way.
func TestExchangeRefusesAnIDTokenThatFailsVerification(t *testing.T) {
	t.Parallel()

	claim := func(name string, value any) func(f *fixture) {
		return func(f *fixture) {
			f.fake.SetClaims(func(claims map[string]any) { claims[name] = value })
		}
	}
	without := func(name string) func(f *fixture) {
		return func(f *fixture) {
			f.fake.SetClaims(func(claims map[string]any) { delete(claims, name) })
		}
	}

	tests := map[string]struct {
		tamper func(f *fixture)
		want   error
	}{
		"wrong audience": {claim("aud", "another-client"), oidc.ErrWrongAudience},
		"several audiences without an authorized party": {
			claim("aud", []string{fakeoidc.ClientID, "another-client"}), oidc.ErrWrongAudience,
		},
		"several audiences for another party": {
			func(f *fixture) {
				f.fake.SetClaims(func(claims map[string]any) {
					claims["aud"] = []string{fakeoidc.ClientID, "another-client"}
					claims["azp"] = "another-client"
				})
			}, oidc.ErrWrongAudience,
		},
		"another authorized party": {claim("azp", "another-client"), oidc.ErrWrongAudience},
		"empty authorized party":   {claim("azp", ""), oidc.ErrWrongAudience},
		"expired":                  {claim("exp", startedAt().Add(-time.Minute).Unix()), oidc.ErrTokenExpired},
		"no expiry":                {without("exp"), oidc.ErrTokenExpired},
		"not yet valid":            {claim("nbf", startedAt().Add(time.Hour).Unix()), oidc.ErrTokenNotYetValid},
		"not yet valid, just beyond the leeway": {
			claim("nbf", startedAt().Add(leeway+time.Second).Unix()), oidc.ErrTokenNotYetValid,
		},
		"not valid for an age": {claim("nbf", 1e300), oidc.ErrTokenNotYetValid},
		"no time of issue":     {without("iat"), oidc.ErrMalformedToken},
		"issued beyond the leeway": {
			claim("iat", startedAt().Add(leeway+time.Second).Unix()), oidc.ErrTokenNotYetValid,
		},
		"issued in an age":      {claim("iat", 1e300), oidc.ErrTokenNotYetValid},
		"wrong issuer":          {claim("iss", "https://issuer.example.com"), oidc.ErrWrongIssuer},
		"wrong nonce":           {claim("nonce", "replayed-nonce"), oidc.ErrWrongNonce},
		"missing nonce":         {without("nonce"), oidc.ErrWrongNonce},
		"no subject":            {without("sub"), oidc.ErrNoSubject},
		"empty subject":         {claim("sub", ""), oidc.ErrNoSubject},
		"claim of a wrong type": {claim("name", 42), oidc.ErrMalformedToken},
		"unknown signing key":   {func(f *fixture) { f.fake.SignWithUnknownKey() }, oidc.ErrBadSignature},
		"no ID token":           {func(f *fixture) { f.fake.OmitIDToken() }, oidc.ErrNoIDToken},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			test.tamper(f)

			req, cb := f.signIn(t)

			_, err := f.exchange(t, req, cb)
			if !errors.Is(err, test.want) || !errors.Is(err, oidc.ErrInvalidIDToken) {
				t.Fatalf("Exchange error = %v, want %v, which is ErrInvalidIDToken too", err, test.want)
			}
		})
	}
}

func TestExchangeRefusesAForgeableSigningAlgorithmTheProviderAdvertises(t *testing.T) {
	t.Parallel()

	tests := map[string]func(f *fixture){
		"none":  func(f *fixture) { f.fake.SignWithNone() },
		"HS256": func(f *fixture) { f.fake.SignWithClientSecret() },
	}

	for name, sign := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			sign(f)

			req, cb := f.signIn(t)

			if _, err := f.exchange(t, req, cb); !errors.Is(err, oidc.ErrUnsupportedAlgorithm) {
				t.Fatalf("Exchange error = %v, want ErrUnsupportedAlgorithm", err)
			}

			// The algorithm alone refuses the token. Without the allow-list it would still be refused, but only
			// because no published key fits, after the key set was fetched.
			if n := f.fake.Requests(fakeoidc.JWKSEndpoint); n != 0 {
				t.Errorf(
					"key set requested %d times, want 0: a token is refused by its algorithm before any key is looked up",
					n,
				)
			}
		})
	}
}

func TestAClientErrorIsNotRetried(t *testing.T) {
	t.Parallel()

	t.Run("discovery", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		f.fake.AnswerNext(fakeoidc.DiscoveryEndpoint, 100, http.StatusNotFound)

		if _, _, err := f.tryStart(t.Context(), t); !errors.Is(err, oidc.ErrProviderStatus) {
			t.Fatalf("AuthorizationURL error = %v, want ErrProviderStatus", err)
		}

		if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n != 1 {
			t.Errorf("discovery requested %d times, want 1", n)
		}
	})

	t.Run("key set", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		f.fake.AnswerNext(fakeoidc.JWKSEndpoint, 100, http.StatusNotFound)

		req, cb := f.signIn(t)

		if _, err := f.exchange(t, req, cb); !errors.Is(err, oidc.ErrProviderStatus) {
			t.Fatalf("Exchange error = %v, want ErrProviderStatus", err)
		}

		if n := f.fake.Requests(fakeoidc.JWKSEndpoint); n != 1 {
			t.Errorf("key set requested %d times, want 1", n)
		}
	})
}

func TestExchangeSendsTheSecretInTheBodyWhenTheProviderAcceptsNothingElse(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.AcceptSecretInBodyOnly()

	req, cb := f.signIn(t)

	identity, err := f.exchange(t, req, cb)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	if identity.Subject != "fake-subject" {
		t.Errorf("subject = %q, want fake-subject", identity.Subject)
	}

	// A single request: the verifier knows the style from discovery and never tries the other one with a code.
	if n := f.fake.Requests(fakeoidc.TokenEndpoint); n != 1 {
		t.Errorf("token endpoint called %d times, want 1", n)
	}
}

func TestOneVerifierServesConcurrentSignIns(t *testing.T) {
	t.Parallel()

	const signIns = 16

	f := newFixture(t)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		secrets []string
	)

	for range signIns {
		wg.Go(func() {
			req, err := oidc.NewAuthRequest(clock.RealRandom{}, flowState)
			if err != nil {
				t.Errorf("NewAuthRequest: %v", err)

				return
			}

			mu.Lock()
			secrets = append(secrets, req.Nonce, req.PKCEVerifier)
			mu.Unlock()

			authURL, err := f.verifier.AuthorizationURL(t.Context(), f.provider, req)
			if err != nil {
				t.Errorf("AuthorizationURL: %v", err)

				return
			}

			code, state, err := f.fake.Authorize(t.Context(), authURL)
			if err != nil {
				t.Errorf("Authorize: %v", err)

				return
			}

			identity, err := f.verifier.Exchange(t.Context(), f.provider, req, code, state)
			if err != nil {
				t.Errorf("Exchange: %v", err)

				return
			}

			if identity.Subject != "fake-subject" {
				t.Errorf("subject = %q, want fake-subject", identity.Subject)
			}
		})
	}

	wg.Wait()

	// The audit registers from the test's own goroutine, which may fail the test.
	testutil.RegisterSecret(t, secrets...)
}

func TestExchangeChecksExpiryAgainstTheInjectedClock(t *testing.T) {
	t.Parallel()

	// startedAt lies in the past, so a token expiring a minute after it has expired by the wall clock: only the
	// injected clock accepts it.
	expiresAt := startedAt().Add(time.Minute)

	f := newFixture(t)
	f.fake.SetClaims(func(claims map[string]any) { claims["exp"] = expiresAt.Unix() })

	req, cb := f.signIn(t)

	if _, err := f.exchange(t, req, cb); err != nil {
		t.Fatalf("Exchange before expiry by the injected clock: %v", err)
	}

	f.clock.Set(expiresAt.Add(time.Second))

	req, cb = f.signIn(t)

	_, err := f.exchange(t, req, cb)
	if !errors.Is(err, oidc.ErrTokenExpired) {
		t.Fatalf("Exchange after expiry error = %v, want ErrTokenExpired", err)
	}
}

func TestDiscoveryIsRetriedWithBackoff(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.FailNext(fakeoidc.DiscoveryEndpoint, fetchTries-1)

	f.start(t)

	if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n != fetchTries {
		t.Errorf("discovery requested %d times, want %d", n, fetchTries)
	}

	if waited := f.waits.all(); !slices.Equal(waited, []time.Duration{time.Millisecond, 2 * time.Millisecond}) {
		t.Errorf("waited %v, want a doubling backoff", waited)
	}

	if !f.logs.Contains("retrying") || !f.logs.Contains(f.provider.Issuer) {
		t.Errorf("no retry was logged:\n%s", f.logs.String())
	}
}

func TestDiscoveryRetriesAreBounded(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.FailNext(fakeoidc.DiscoveryEndpoint, 100)

	_, _, err := f.tryStart(t.Context(), t)
	if !errors.Is(err, oidc.ErrProviderStatus) {
		t.Fatalf("AuthorizationURL error = %v, want ErrProviderStatus", err)
	}

	if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n != fetchTries {
		t.Errorf("discovery requested %d times, want %d", n, fetchTries)
	}
}

func TestDiscoveryIsCachedForItsTTL(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	f.start(t)
	f.clock.Advance(oidc.DefaultDiscoveryTTL - time.Second)
	f.start(t)

	if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n != 1 {
		t.Errorf("discovery requested %d times within the TTL, want 1", n)
	}

	f.clock.Advance(2 * time.Second)
	f.start(t)

	if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n != 2 {
		t.Errorf("discovery requested %d times after the TTL, want 2", n)
	}
}

// While a provider is down the sign-ins of a few seconds get the failure of the first one, so that anybody who starts
// many does not send the provider requests with each, and a provider that is back is found again soon.
func TestAFailedDiscoveryIsRememberedForAFewSeconds(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.FailNext(fakeoidc.DiscoveryEndpoint, fetchTries)

	for range 3 {
		if _, _, err := f.tryStart(t.Context(), t); !errors.Is(err, oidc.ErrProviderStatus) {
			t.Fatalf("AuthorizationURL error = %v, want ErrProviderStatus", err)
		}

		f.clock.Advance(oidc.DiscoveryFailureMemory / 3)
	}

	if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n != fetchTries {
		t.Errorf("discovery requested %d times, want %d", n, fetchTries)
	}

	f.clock.Advance(oidc.DiscoveryFailureMemory)
	f.start(t)
}

// An administrator who tries a provider out, signed in, must not be answered from memory.
func TestAFailedDiscoveryIsNotRememberedForABrowserThatIsSignedIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.FailNext(fakeoidc.DiscoveryEndpoint, fetchTries)

	if _, _, err := f.tryStart(t.Context(), t); !errors.Is(err, oidc.ErrProviderUnavailable) {
		t.Fatalf("AuthorizationURL error = %v, want ErrProviderUnavailable", err)
	}

	f.provider.AskAgain = true
	f.start(t)
}

// hangingUntilCancelled is a transport whose first request waits until its context ends, and records that it did; the
// requests after it are passed on.
type hangingUntilCancelled struct {
	next http.RoundTripper
	// entered is closed when the first request has arrived; ended is closed once its context has ended.
	entered, ended chan struct{}
	once           sync.Once
}

func (h *hangingUntilCancelled) RoundTrip(req *http.Request) (*http.Response, error) {
	first := false

	h.once.Do(func() { first = true })

	if !first {
		return h.next.RoundTrip(req) //nolint:wrapcheck // The test passes the request on as it is.
	}

	close(h.entered)
	<-req.Context().Done()
	close(h.ended)

	return nil, req.Context().Err() //nolint:wrapcheck // The test reports what ended the request, as a transport does.
}

// The discovery runs under the request that needs it: when that request gives up, its fetch ends with it, and the
// give-up is not a failure of the provider that the sign-ins after it would be answered with.
func TestACancelledRequestCancelsItsDiscovery(t *testing.T) {
	t.Parallel()

	transport := &hangingUntilCancelled{entered: make(chan struct{}), ended: make(chan struct{})}
	f := newFixture(t, withTransportAround(func(next http.RoundTripper) http.RoundTripper {
		transport.next = next

		return transport
	}))

	ctx, cancel := context.WithCancel(t.Context())
	gaveUp := make(chan error, 1)

	go func() {
		_, _, err := f.tryStart(ctx, t)
		gaveUp <- err
	}()

	<-transport.entered
	cancel()

	if err := <-gaveUp; !errors.Is(err, context.Canceled) {
		t.Errorf("the request that gave up got %v, want context.Canceled", err)
	}

	select {
	case <-transport.ended:
	default:
		t.Error("the request that gave up returned while its discovery was still fetching")
	}

	// Nothing is remembered of it: the next sign-in asks the provider at once, with no wait for a failure's memory.
	f.start(t)
}

func TestDiscoveryRefusesAnIssuerMismatch(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.provider.Issuer = f.fake.Issuer() + "/"

	if _, _, err := f.tryStart(t.Context(), t); !errors.Is(err, oidc.ErrIssuerMismatch) {
		t.Fatalf("AuthorizationURL error = %v, want ErrIssuerMismatch", err)
	}
}

func TestRateLimitedFetchWaitsForRetryAfter(t *testing.T) {
	t.Parallel()

	f := newFixture(t, withMaxDelay(2*time.Second))
	f.fake.RateLimitNext(fakeoidc.DiscoveryEndpoint, 1, "1")

	f.start(t)

	if waited := f.waits.all(); !slices.Equal(waited, []time.Duration{time.Second}) {
		t.Errorf("waited %v before the retry, want the Retry-After of 1s", waited)
	}

	if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n != 2 {
		t.Errorf("discovery requested %d times, want 2", n)
	}
}

func TestRateLimitedFetchWithoutRetryAfterIsRetriedWithBackoff(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.RateLimitNext(fakeoidc.JWKSEndpoint, fetchTries-1, "")

	req, cb := f.signIn(t)

	if _, err := f.exchange(t, req, cb); err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	if n := f.fake.Requests(fakeoidc.JWKSEndpoint); n != fetchTries {
		t.Errorf("JWKS requested %d times, want %d", n, fetchTries)
	}
}

func TestRetryAfterDateThatHasComeIsRetried(t *testing.T) {
	t.Parallel()

	// A Retry-After date that has come by the injected clock is retried at once. The next test's HTTP date shows the
	// other side: a date the wall clock has passed but the injected clock has not is waited for.
	f := newFixture(t)
	f.fake.RateLimitNext(fakeoidc.DiscoveryEndpoint, 1, startedAt().Format(http.TimeFormat))

	f.start(t)

	if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n != 2 {
		t.Errorf("discovery requested %d times, want 2", n)
	}
}

func TestRateLimitedFetchIsNotRetriedWhenRetryAfterExceedsTheMaxDelay(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"delta seconds": "120",
		// An hour after the fake clock's time, though long past by the wall clock.
		"HTTP date": startedAt().Add(time.Hour).Format(http.TimeFormat),
	}

	for name, retryAfter := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			const maxDelay = 30 * time.Second

			f := newFixture(t, withMaxDelay(maxDelay))
			f.fake.RateLimitNext(fakeoidc.DiscoveryEndpoint, 1, retryAfter)

			if _, _, err := f.tryStart(t.Context(), t); !errors.Is(err, oidc.ErrProviderStatus) {
				t.Fatalf("AuthorizationURL error = %v, want ErrProviderStatus", err)
			}

			if waited := f.waits.all(); len(waited) != 0 {
				t.Errorf("waited %v, want to give up at once", waited)
			}

			if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n != 1 {
				t.Errorf("discovery requested %d times, want 1", n)
			}
		})
	}
}

func TestKeySetFetchIsRetriedWithBackoff(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.FailNext(fakeoidc.JWKSEndpoint, fetchTries-1)

	req, cb := f.signIn(t)

	if _, err := f.exchange(t, req, cb); err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	if n := f.fake.Requests(fakeoidc.JWKSEndpoint); n != fetchTries {
		t.Errorf("JWKS requested %d times, want %d", n, fetchTries)
	}
}

func TestKeySetOutageReportsTheProviderUnavailable(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.FailNext(fakeoidc.JWKSEndpoint, 100)

	req, cb := f.signIn(t)

	_, err := f.exchange(t, req, cb)
	if !errors.Is(err, oidc.ErrProviderStatus) {
		t.Fatalf("Exchange error = %v, want ErrProviderStatus", err)
	}

	if n := f.fake.Requests(fakeoidc.JWKSEndpoint); n != fetchTries {
		t.Errorf("JWKS requested %d times, want %d", n, fetchTries)
	}
}

func TestTokenExchangeIsNeverRetried(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fake.FailNext(fakeoidc.TokenEndpoint, 1)

	req, cb := f.signIn(t)

	_, err := f.exchange(t, req, cb)
	if !errors.Is(err, oidc.ErrProviderStatus) {
		t.Fatalf("Exchange error = %v, want ErrProviderStatus", err)
	}

	if n := f.fake.Requests(fakeoidc.TokenEndpoint); n != 1 {
		t.Errorf("token endpoint called %d times, want exactly 1", n)
	}

	for _, secret := range []string{fakeoidc.ClientSecret, cb.code, req.PKCEVerifier} {
		if f.logs.Contains(secret) || strings.Contains(err.Error(), secret) {
			t.Errorf("a secret value appears in the logs or the error %q", err)
		}
	}
}

// A redirect of the token endpoint could take the client secret, the code and the PKCE verifier to another host, or to
// plain HTTP. It is not followed, whatever the configured client does with redirects.
func TestTheTokenExchangeFollowsNoRedirect(t *testing.T) {
	t.Parallel()

	clients := map[string]func(*http.Request, []*http.Request) error{
		"a client that says nothing of redirects": nil,
		"a client that follows them":              func(*http.Request, []*http.Request) error { return nil },
	}

	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, inBody := range []bool{false, true} {
			for name, checkRedirect := range clients {
				t.Run(fmt.Sprintf("%d, secret in the body %t, %s", status, inBody, name), func(t *testing.T) {
					t.Parallel()
					checkRedirectIsNotFollowed(t, status, inBody, checkRedirect)
				})
			}
		}
	}
}

// checkRedirectIsNotFollowed redeems a code at a token endpoint that answers with status, a redirect to a second server
// on the same host name, which is where Go's client would even take an Authorization header along. The second server
// must receive nothing. The secret goes in the body of the request when inBody, or else in its header.
func checkRedirectIsNotFollowed(
	t *testing.T,
	status int,
	inBody bool,
	checkRedirect func(*http.Request, []*http.Request) error,
) {
	t.Helper()

	var received atomic.Int32

	second := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		received.Add(1)

		_, _, inHeader := r.BasicAuth()
		t.Errorf("the second server received %s, with a client secret in the header %t, in the body %t", r.Method,
			inHeader, r.PostFormValue("client_secret") != "")
	}))
	t.Cleanup(second.Close)

	f := newFixture(t, func(cfg *fixtureConfig) {
		client := *cfg.verifier.HTTPClient
		client.CheckRedirect = checkRedirect
		cfg.verifier.HTTPClient = &client
	})
	if inBody {
		f.fake.AcceptSecretInBodyOnly()
	}

	f.fake.RedirectTokenRequests(status, second.URL+"/token?hint=made-up-query")

	req, cb := f.signIn(t)

	_, err := f.exchange(t, req, cb)
	if !errors.Is(err, oidc.ErrTokenEndpointRedirected) || !errors.Is(err, oidc.ErrProviderUnavailable) {
		t.Fatalf("Exchange error = %v, want ErrTokenEndpointRedirected, which is ErrProviderUnavailable too", err)
	}

	if n := received.Load(); n != 0 {
		t.Errorf("the second server received %d requests, want none", n)
	}

	if n := f.fake.Requests(fakeoidc.TokenEndpoint); n != 1 {
		t.Errorf("token endpoint called %d times, want exactly 1", n)
	}

	for _, value := range []string{fakeoidc.ClientSecret, cb.code, req.PKCEVerifier, "made-up-query"} {
		if f.logs.Contains(value) || strings.Contains(err.Error(), value) {
			t.Errorf("%q appears in the logs or the error %q", value, err)
		}
	}
}

// Discovery and key sets carry no secret, so a provider may redirect them.
func TestDiscoveryFollowsARedirect(t *testing.T) {
	t.Parallel()

	f := newFixture(t, withTransportAround(func(next http.RoundTripper) http.RoundTripper {
		return &redirectingOnce{next: next}
	}))

	f.start(t)

	if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n != 1 {
		t.Errorf("discovery reached the provider %d times, want once, after the redirect", n)
	}
}

// redirectingOnce is a transport that answers the first request with a redirect to the same address.
type redirectingOnce struct {
	next http.RoundTripper
	once sync.Once
}

func (r *redirectingOnce) RoundTrip(req *http.Request) (*http.Response, error) {
	var redirect *http.Response

	r.once.Do(func() {
		redirect = &http.Response{
			StatusCode: http.StatusFound, Header: http.Header{"Location": {req.URL.String()}}, Body: http.NoBody,
			Request: req,
		}
	})

	if redirect != nil {
		return redirect, nil
	}

	return r.next.RoundTrip(req) //nolint:wrapcheck // The test passes the request on as it is.
}

func TestEveryProviderCallHasATimeout(t *testing.T) {
	t.Parallel()

	// In each subtest one endpoint hangs, and the verifier's timeout applies to its requests alone (see
	// hungCallProbe). The probe fails a request that does not carry the configured timeout as its deadline, so a call
	// that has no timeout, or one longer than the configured, such as DefaultRequestTimeout, is caught at once.
	t.Run("discovery", func(t *testing.T) {
		t.Parallel()

		withHang, probe := withHungCall(fakeoidc.DiscoveryEndpoint)
		f := newFixture(t, withHang)
		f.fake.Delay(fakeoidc.DiscoveryEndpoint, hangFor)

		began := time.Now()

		if _, _, err := f.tryStart(t.Context(), t); !errors.Is(err, oidc.ErrProviderUnreachable) {
			t.Fatalf("AuthorizationURL error = %v, want ErrProviderUnreachable", err)
		}

		checkHungCall(t, probe, time.Since(began), fetchTries)
	})

	t.Run("token exchange", func(t *testing.T) {
		t.Parallel()

		withHang, probe := withHungCall(fakeoidc.TokenEndpoint)
		f := newFixture(t, withHang)
		req, cb := f.signIn(t)
		f.fake.Delay(fakeoidc.TokenEndpoint, hangFor)

		began := time.Now()

		if _, err := f.exchange(t, req, cb); !errors.Is(err, oidc.ErrProviderUnreachable) {
			t.Fatalf("Exchange error = %v, want ErrProviderUnreachable", err)
		}

		// A code is single use: the exchange is made once, not retried.
		checkHungCall(t, probe, time.Since(began), 1)
	})

	t.Run("key set", func(t *testing.T) {
		t.Parallel()

		withHang, probe := withHungCall(fakeoidc.JWKSEndpoint)
		f := newFixture(t, withHang)
		req, cb := f.signIn(t)
		f.fake.Delay(fakeoidc.JWKSEndpoint, hangFor)

		began := time.Now()

		if _, err := f.exchange(t, req, cb); !errors.Is(err, oidc.ErrProviderUnreachable) {
			t.Fatalf("Exchange error = %v, want ErrProviderUnreachable", err)
		}

		checkHungCall(t, probe, time.Since(began), fetchTries)
	})
}

// checkHungCall checks that the calls to the hung endpoint carried the configured timeout, were made wants times,
// each cut off by it, and that elapsed shows nothing waited for the hang to end.
func checkHungCall(t *testing.T, probe *hungCallProbe, elapsed time.Duration, wants int) {
	t.Helper()

	if problem := probe.problem(); problem != "" {
		t.Errorf("the hung call has no timeout of %v: %s", probe.timeout, problem)
	}

	if n := probe.calls(); n != wants {
		t.Errorf("the hung endpoint was called %d times, want %d", n, wants)
	}

	if elapsed >= hangFor/2 {
		t.Errorf("the call took %v despite the timeout", elapsed)
	}
}

func TestProviderCallsHonourTheCallersContext(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, _, err := f.tryStart(ctx, t); !errors.Is(err, oidc.ErrProviderUnavailable) {
		t.Fatalf("AuthorizationURL error = %v, want ErrProviderUnavailable", err)
	}

	if n := f.fake.Requests(fakeoidc.DiscoveryEndpoint); n > 1 {
		t.Errorf("discovery requested %d times after cancellation, want at most 1", n)
	}
}

func TestNewVerifierRequiresALoggerAndAClock(t *testing.T) {
	t.Parallel()

	logs := testutil.NewLogCapture(t)
	clk := clock.NewFakeClock(startedAt())

	if _, err := oidc.NewVerifier(oidc.Config{Clock: clk}); err == nil {
		t.Error("NewVerifier without a logger succeeded")
	}

	if _, err := oidc.NewVerifier(oidc.Config{Logger: logs.Logger()}); err == nil {
		t.Error("NewVerifier without a clock succeeded")
	}

	if _, err := oidc.NewVerifier(oidc.Config{Logger: logs.Logger(), Clock: clk}); err != nil {
		t.Errorf("NewVerifier with defaults: %v", err)
	}
}

// A caller that gives up ends its exchange too, and is told that it did, whichever request was waiting.
func TestACancelledRequestEndsItsExchange(t *testing.T) {
	t.Parallel()

	for name, path := range map[string]fakeoidc.Endpoint{
		"token": fakeoidc.TokenEndpoint,
		"keys":  fakeoidc.JWKSEndpoint,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			req, cb := f.signIn(t)
			f.fake.Delay(path, hangFor)

			ctx, cancel := context.WithCancel(t.Context())
			gaveUp := make(chan error, 1)

			go func() {
				_, err := f.verifier.Exchange(ctx, f.provider, req, cb.code, cb.state)
				gaveUp <- err
			}()

			for f.fake.Requests(path) == 0 {
				time.Sleep(time.Millisecond)
			}

			cancel()

			if err := <-gaveUp; !errors.Is(err, context.Canceled) {
				t.Errorf("Exchange error = %v, want context.Canceled", err)
			}
		})
	}
}

// The clock of a provider may be a little ahead.
func TestExchangeAcceptsATokenFromWithinTheLeeway(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"nbf", "iat"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.fake.SetClaims(func(claims map[string]any) { claims[name] = startedAt().Add(leeway).Unix() })

			if err := signInThrough(t, f); err != nil {
				t.Fatalf("sign-in: %v", err)
			}
		})
	}
}

// A token may name more audiences than this client, as long as it says that it was issued to this one.
func TestExchangeAcceptsATokenIssuedToThisClient(t *testing.T) {
	t.Parallel()

	for name, audience := range map[string][]string{
		"one audience":      {fakeoidc.ClientID},
		"several audiences": {"another-client", fakeoidc.ClientID},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.fake.SetClaims(func(claims map[string]any) {
				claims["aud"] = audience
				claims["azp"] = fakeoidc.ClientID
			})

			req, cb := f.signIn(t)

			if _, err := f.exchange(t, req, cb); err != nil {
				t.Fatalf("Exchange: %v", err)
			}
		})
	}
}

// A provider replaces its key: the next token is verified with the new one, long before discovery is read again.
func TestARotatedKeyIsAccepted(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	if err := signInThrough(t, f); err != nil {
		t.Fatalf("sign-in: %v", err)
	}

	f.fake.RotateKey()

	if err := signInThrough(t, f); err != nil {
		t.Fatalf("sign-in after the rotation: %v", err)
	}

	if d, k := f.fake.Requests(fakeoidc.DiscoveryEndpoint), f.fake.Requests(fakeoidc.JWKSEndpoint); d != 1 || k != 2 {
		t.Errorf("discovery requested %d times and the key set %d times, want 1 and 2", d, k)
	}
}

func TestTheKeySetIsReused(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for range 2 {
		if err := signInThrough(t, f); err != nil {
			t.Fatalf("sign-in: %v", err)
		}
	}

	if n := f.fake.Requests(fakeoidc.JWKSEndpoint); n != 1 {
		t.Errorf("key set requested %d times for two sign-ins, want 1", n)
	}
}
