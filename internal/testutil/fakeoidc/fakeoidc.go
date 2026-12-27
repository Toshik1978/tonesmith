// Package fakeoidc is an OpenID Connect provider for tests. It serves discovery, a key set, an
// authorization endpoint and a token endpoint over TLS, signs real ID tokens, and implements the authorization
// code flow with PKCE (S256) strictly enough to prove that a client sends what it must: codes are single use and
// bound to the client, the redirect URI and the code challenge.
//
// Tests choose who signs in ([Provider.SetUser]), change the ID tokens it issues ([Provider.SetClaims],
// [Provider.SignWithUnknownKey], [Provider.SignWithNone], [Provider.SignWithClientSecret], [Provider.OmitIDToken]),
// give it another issuer than its address ([Provider.NameIssuer]), rotate its key ([Provider.RotateKey]), choose how
// the client must authenticate at the token endpoint ([Provider.AcceptSecretInBodyOnly]), make endpoints fail,
// rate-limit, hang or redirect ([Provider.FailNext], [Provider.AnswerNext], [Provider.RateLimitNext],
// [Provider.Delay], [Provider.RedirectTokenRequests]) and tell the requests each endpoint received
// ([Provider.Requests]) and the client secrets that came with them ([Provider.PresentedSecrets]).
//
// Every secret of the flow it sees or makes (its client secret, the codes, access and ID tokens it issues and the
// PKCE verifiers it receives) is registered with the package's leak audit (see [testutil.RunWithLeakAudit]), so a
// client that logs or returns one fails the run.
// It must never be used outside tests. A test starts one in its own process ([New]); the end-to-end tests, whose
// service is a process of its own, run one as a program (internal/testutil/fakeoidc/provider, [Serve]).
package fakeoidc

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	// ClientID is the only client the fake provider knows.
	ClientID = "tonesmith-test-client"
	// ClientSecret authenticates ClientID at the token endpoint. It is a fixed test value, not a secret.
	ClientSecret = "fake-client-secret" //nolint:gosec // G101: a published test value.
	// tokenLifetime is how long the ID tokens the fake provider issues are valid.
	tokenLifetime = 5 * time.Minute

	firstKeyID = "fake-key-1"
	rsaBits    = 2048
)

// Endpoint names one of the fake provider's endpoints.
type Endpoint string

// The fake provider's endpoints, by the path they are served at.
const (
	DiscoveryEndpoint     Endpoint = "/.well-known/openid-configuration"
	JWKSEndpoint          Endpoint = "/jwks"
	AuthorizationEndpoint Endpoint = "/authorize"
	TokenEndpoint         Endpoint = "/token"
)

// User is the person who signs in at the fake provider. Empty Email and Name are left out of the ID token.
type User struct {
	Subject string
	Email   string
	Name    string
}

// failure is how the next requests to an endpoint fail.
type failure struct {
	remaining  int
	status     int
	retryAfter string // the Retry-After header; empty for none
}

// redirect is an answer that sends the client to another address.
type redirect struct {
	status int
	target string
}

// signing is how the provider signs the ID tokens it issues.
type signing int

const (
	// signRS256 signs with the published key, the way a provider does.
	signRS256 signing = iota
	// signNone issues unsigned tokens, with the algorithm "none".
	signNone
	// signHS256 signs with the client secret as an HMAC key.
	signHS256
)

// grant is what an authorization code stands for.
type grant struct {
	redirectURI string
	nonce       string
	challenge   string
	user        User
}

// Provider is a running fake OpenID provider. It is safe for concurrent use.
type Provider struct {
	server *httptest.Server
	clock  clock.Clock
	ended  chan struct{} // closed when the test ends

	mu          sync.Mutex
	key         *rsa.PrivateKey // signs ID tokens; its public half is the key set
	keyID       string
	rotations   int
	issuer      string
	user        User
	claimsHook  func(claims map[string]any)
	unknownKey  *rsa.PrivateKey // signs ID tokens instead of key when set; not in the key set
	signing     signing
	omitIDToken bool
	bodyOnly    bool // the token endpoint takes the client's credentials from the form only
	codes       map[string]grant
	failures    map[Endpoint]failure
	delays      map[Endpoint]time.Duration
	redirect    redirect // how the token endpoint answers, unless its status is 0
	requests    map[Endpoint]int
	presented   []string // the client secrets the token endpoint received, oldest first
	secrets     []string // issued or received since the last registration with the leak audit
}

// New starts a fake provider whose ID tokens are issued at clk's time; it stops when the test ends. Until
// [Provider.SetUser] says otherwise, subject "fake-subject" with email user@example.com signs in.
func New(tb testing.TB, clk clock.Clock) *Provider {
	tb.Helper()

	p := newProvider(clk, signingKey(tb))

	p.server = httptest.NewTLSServer(p.routes())
	p.issuer = p.server.URL

	testutil.RegisterSecret(tb, ClientSecret)
	// The handlers run outside the test's goroutine, so they collect what they issue and receive; the test's
	// goroutine registers it once the test ends, before the audit runs. Cleanups run last first: the server is
	// closed, and every handler has returned, before the registration.
	tb.Cleanup(func() { testutil.RegisterSecret(tb, p.takeSecrets()...) })
	tb.Cleanup(p.server.Close)
	// Close waits for every handler, so the delayed ones are released first: a client without a time limit of its
	// own then fails its test instead of hanging the run.
	tb.Cleanup(func() { close(p.ended) })

	return p
}

// newProvider returns a provider that signs with key and has no server yet.
func newProvider(clk clock.Clock, key *rsa.PrivateKey) *Provider {
	return &Provider{
		clock:    clk,
		key:      key,
		keyID:    firstKeyID,
		ended:    make(chan struct{}),
		user:     User{Subject: "fake-subject", Email: "user@example.com", Name: "Example User"},
		codes:    make(map[string]grant),
		failures: make(map[Endpoint]failure),
		delays:   make(map[Endpoint]time.Duration),
		requests: make(map[Endpoint]int),
	}
}

// Issuer returns the provider's issuer: the HTTPS URL of the server, until [Provider.NameIssuer] says otherwise.
func (p *Provider) Issuer() string {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.issuer
}

// NameIssuer makes issuer the provider's issuer from now on, in its discovery document and its ID tokens. The server
// stays where it is, and so do the endpoints that the document names: the client has to be led there to discover it.
func (p *Provider) NameIssuer(issuer string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.issuer = issuer
}

// Client returns an HTTP client that trusts the provider's TLS certificate.
func (p *Provider) Client() *http.Client { return p.server.Client() }

// SetUser makes u the person who signs in from now on.
func (p *Provider) SetUser(u User) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.user = u
}

// SetClaims makes hook edit the claims of every ID token issued from now on, just before it is signed.
func (p *Provider) SetClaims(hook func(claims map[string]any)) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.claimsHook = hook
}

// RotateKey replaces the signing key from now on, as a provider does: the key set holds the new key alone, under a
// new key ID, and ID tokens are signed with it.
func (p *Provider) RotateKey() {
	next, err := rsa.GenerateKey(rand.Reader, rsaBits)
	if err != nil {
		panic(fmt.Sprintf("fakeoidc: generating the next key: %v", err))
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.rotations++
	p.key, p.keyID = next, fmt.Sprintf("fake-key-%d", p.rotations+1)
}

// SignWithUnknownKey makes the provider sign ID tokens from now on with a key that is not in its key set, under
// the key ID of the published key. The key is made here, once, so that token requests stay fast.
func (p *Provider) SignWithUnknownKey() {
	other, err := rsa.GenerateKey(rand.Reader, rsaBits)
	if err != nil {
		panic(fmt.Sprintf("fakeoidc: generating the unknown key: %v", err))
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.unknownKey = other
}

// SignWithNone makes the provider issue ID tokens from now on with the header algorithm "none" and an empty
// signature, and advertise "none" next to RS256 in its discovery document. Only a provider that advertises the
// algorithm shows that the client, not the provider, decides which algorithms it accepts.
func (p *Provider) SignWithNone() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.signing = signNone
}

// SignWithClientSecret makes the provider sign ID tokens from now on with HS256, keyed by [ClientSecret], and
// advertise HS256 next to RS256 in its discovery document.
func (p *Provider) SignWithClientSecret() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.signing = signHS256
}

// AcceptSecretInBodyOnly makes the provider advertise only client_secret_post, and its token endpoint read
// client_id and client_secret from the form: a request with an Authorization header is answered with 401
// invalid_client.
func (p *Provider) AcceptSecretInBodyOnly() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.bodyOnly = true
}

// OmitIDToken makes the token endpoint answer from now on without an ID token.
func (p *Provider) OmitIDToken() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.omitIDToken = true
}

// FailNext makes the next n requests to e fail with 503 Service Unavailable.
func (p *Provider) FailNext(e Endpoint, n int) {
	p.AnswerNext(e, n, http.StatusServiceUnavailable)
}

// AnswerNext makes the next n requests to e fail with status.
func (p *Provider) AnswerNext(e Endpoint, n, status int) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.failures[e] = failure{remaining: n, status: status}
}

// RateLimitNext makes the next n requests to e fail with 429 Too Many Requests and, unless retryAfter is empty, a
// Retry-After header of retryAfter (delta-seconds or an HTTP date).
func (p *Provider) RateLimitNext(e Endpoint, n int, retryAfter string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.failures[e] = failure{remaining: n, status: http.StatusTooManyRequests, retryAfter: retryAfter}
}

// Delay makes every request to e from now on wait d before it is answered. A request whose client gives up, or that is
// still waiting when the test ends, gets no answer.
func (p *Provider) Delay(e Endpoint, d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.delays[e] = d
}

// RedirectTokenRequests makes the token endpoint answer every request from now on with status, a redirect to target,
// without checking it.
func (p *Provider) RedirectTokenRequests(status int, target string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.redirect = redirect{status: status, target: target}
}

// Requests returns how many requests e has received, failed ones included.
func (p *Provider) Requests(e Endpoint) int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.requests[e]
}

// PresentedSecrets returns the client secrets that the token endpoint has received, right or wrong, oldest first,
// whatever it answered: the one of the Authorization header and the one of the form, for each that a request carries.
func (p *Provider) PresentedSecrets() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	return slices.Clone(p.presented)
}

// Authorize plays the browser: it opens authURL, the provider's authorization URL, and returns the code and
// state the provider redirects back with. The current user consents at once.
func (p *Provider) Authorize(ctx context.Context, authURL string) (code, state string, err error) {
	client := *p.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, authURL, http.NoBody)
	if err != nil {
		return "", "", fmt.Errorf("building the authorization request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("requesting authorization: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusFound {
		return "", "", fmt.Errorf("authorization answered %s", resp.Status)
	}

	location, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		return "", "", fmt.Errorf("parsing the redirect: %w", err)
	}

	return location.Query().Get("code"), location.Query().Get("state"), nil
}

// routes serves the provider's endpoints.
func (p *Provider) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+string(DiscoveryEndpoint), p.endpoint(DiscoveryEndpoint, p.discovery))
	mux.HandleFunc("GET "+string(JWKSEndpoint), p.endpoint(JWKSEndpoint, p.jwks))
	mux.HandleFunc("GET "+string(AuthorizationEndpoint), p.endpoint(AuthorizationEndpoint, p.authorize))
	mux.HandleFunc("POST "+string(TokenEndpoint), p.endpoint(TokenEndpoint, p.token))

	return mux
}

// endpoint counts every request to e and applies its configured delay and failures before calling handle.
func (p *Provider) endpoint(e Endpoint, handle http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.requests[e]++
		delay := p.delays[e]

		fail := p.failures[e]
		if fail.remaining > 0 {
			p.failures[e] = failure{remaining: fail.remaining - 1, status: fail.status, retryAfter: fail.retryAfter}
		}
		p.mu.Unlock()

		// Before any way of not handling the request: a failed, redirected or given-up one is the likeliest for a
		// client to log. Reading the body here also lets the server notice a client that gives up during a delay.
		if e == TokenEndpoint {
			p.record(r)
		}

		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				// The client gave up: answer nothing, not an empty 200.
				panic(http.ErrAbortHandler)
			case <-p.ended:
				panic(http.ErrAbortHandler)
			}
		}

		if fail.remaining > 0 {
			if fail.retryAfter != "" {
				w.Header().Set("Retry-After", fail.retryAfter)
			}

			http.Error(w, http.StatusText(fail.status), fail.status)

			return
		}

		handle(w, r)
	}
}

// record keeps what a token request carries: its PKCE verifier for the leak audit, and its client secrets.
func (p *Provider) record(r *http.Request) {
	// A body that cannot be read carries nothing; the endpoint then refuses the request.
	_ = r.ParseForm()

	var presented []string
	if _, secret, ok := basicCredentials(r); ok {
		presented = append(presented, secret)
	}

	if r.PostForm.Has("client_secret") {
		presented = append(presented, r.PostForm.Get("client_secret"))
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.presented = append(p.presented, presented...)

	if verifier := r.PostForm.Get("code_verifier"); verifier != "" {
		p.secrets = append(p.secrets, verifier)
	}
}

func (p *Provider) discovery(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	mode, bodyOnly := p.signing, p.bodyOnly
	p.mu.Unlock()

	algs := []string{string(jose.RS256)}

	switch mode {
	case signRS256:
	case signNone:
		algs = append(algs, "none")
	case signHS256:
		algs = append(algs, string(jose.HS256))
	}

	authMethods := []string{"client_secret_basic"}
	if bodyOnly {
		authMethods = []string{"client_secret_post"}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                p.Issuer(),
		"authorization_endpoint":                p.server.URL + string(AuthorizationEndpoint),
		"token_endpoint":                        p.server.URL + string(TokenEndpoint),
		"jwks_uri":                              p.server.URL + string(JWKSEndpoint),
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": algs,
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": authMethods,
		"scopes_supported":                      []string{"openid", "email", "profile"},
	})
}

func (p *Provider) jwks(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	key, keyID := p.key, p.keyID
	p.mu.Unlock()

	writeJSON(w, http.StatusOK, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
		Key:       &key.PublicKey,
		KeyID:     keyID,
		Algorithm: string(jose.RS256),
		Use:       "sig",
	}}})
}

// authorize issues a code for the current user and redirects back to the client, as a provider does once the user
// has signed in and consented.
func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	redirectURI := query.Get("redirect_uri")

	switch {
	case query.Get("client_id") != ClientID:
		http.Error(w, "unknown client", http.StatusBadRequest)

		return
	case query.Get("response_type") != "code" || redirectURI == "":
		http.Error(w, "only the authorization code flow is supported", http.StatusBadRequest)

		return
	case query.Get("code_challenge_method") != "S256" || query.Get("code_challenge") == "":
		http.Error(w, "PKCE with S256 is required", http.StatusBadRequest)

		return
	case !slices.Contains(strings.Fields(query.Get("scope")), "openid"):
		http.Error(w, "the openid scope is required", http.StatusBadRequest)

		return
	}

	code := rand.Text()

	p.mu.Lock()
	p.secrets = append(p.secrets, code)
	p.codes[code] = grant{
		redirectURI: redirectURI,
		nonce:       query.Get("nonce"),
		challenge:   query.Get("code_challenge"),
		user:        p.user,
	}
	p.mu.Unlock()

	back, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, "malformed redirect URI", http.StatusBadRequest)

		return
	}

	params := back.Query()
	params.Set("code", code)
	params.Set("state", query.Get("state"))
	back.RawQuery = params.Encode()

	// A provider sends the browser to whatever redirect URI the client asked for; this fake registers none.
	http.Redirect(w, r, back.String(), http.StatusFound) //nolint:gosec // G710: see above.
}

// token redeems a code: once, for the client it was issued to, with the same redirect URI and the verifier of its
// code challenge.
func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	elsewhere := p.redirect
	p.mu.Unlock()

	if elsewhere.status != 0 {
		w.Header().Set("Location", elsewhere.target)
		w.WriteHeader(elsewhere.status)

		return
	}

	if !p.authenticated(r) {
		writeError(w, http.StatusUnauthorized, "invalid_client")

		return
	}

	if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "authorization_code" {
		writeError(w, http.StatusBadRequest, "unsupported_grant_type")

		return
	}

	issued, ok := p.redeem(r.PostForm)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_grant")

		return
	}

	accessToken := rand.Text()
	p.keepSecrets(accessToken)

	response := map[string]any{
		"access_token": accessToken,
		"token_type":   "Bearer",
		"expires_in":   int(tokenLifetime.Seconds()),
	}

	idToken, err := p.idToken(issued)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error")

		return
	}

	if idToken != "" {
		p.keepSecrets(idToken)
		response["id_token"] = idToken
	}

	writeJSON(w, http.StatusOK, response)
}

// authenticated reports whether r carries the client's credentials the way the token endpoint requires: in an
// Authorization header, or, once [Provider.AcceptSecretInBodyOnly] was called, in the form and nowhere else.
func (p *Provider) authenticated(r *http.Request) bool {
	p.mu.Lock()
	bodyOnly := p.bodyOnly
	p.mu.Unlock()

	var id, secret string

	if bodyOnly {
		if r.Header.Get("Authorization") != "" || r.ParseForm() != nil {
			return false
		}

		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	} else {
		var ok bool

		if id, secret, ok = basicCredentials(r); !ok {
			return false
		}
	}

	return id == ClientID && subtle.ConstantTimeCompare([]byte(secret), []byte(ClientSecret)) == 1
}

// basicCredentials reads the client's credentials from the Authorization header. A client form encodes both before
// it joins them (RFC 6749, section 2.3.1).
func basicCredentials(r *http.Request) (id, secret string, ok bool) {
	user, password, ok := r.BasicAuth()
	if !ok {
		return "", "", false
	}

	id, idErr := url.QueryUnescape(user)
	secret, secretErr := url.QueryUnescape(password)

	return id, secret, idErr == nil && secretErr == nil
}

// redeem consumes the code of a token request and returns its grant, unless the code is unknown or the request's
// redirect URI or code verifier does not match it.
func (p *Provider) redeem(form url.Values) (grant, bool) {
	code := form.Get("code")

	p.mu.Lock()
	issued, found := p.codes[code]
	delete(p.codes, code)
	p.mu.Unlock()

	if !found || issued.redirectURI != form.Get("redirect_uri") ||
		challengeOf(form.Get("code_verifier")) != issued.challenge {
		return grant{}, false
	}

	return issued, true
}

// keepSecrets collects values to register with the leak audit when the test ends.
func (p *Provider) keepSecrets(values ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.secrets = append(p.secrets, values...)
}

// takeSecrets returns the values collected for the leak audit and forgets them.
func (p *Provider) takeSecrets() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	taken := p.secrets
	p.secrets = nil

	return taken
}

// idToken signs the ID token for g, or returns "" when the provider is told to omit it.
func (p *Provider) idToken(g grant) (string, error) {
	p.mu.Lock()
	hook, unknownKey, omit, mode := p.claimsHook, p.unknownKey, p.omitIDToken, p.signing
	key, keyID := p.key, p.keyID
	p.mu.Unlock()

	if omit {
		return "", nil
	}

	now := p.clock.Now()
	claims := map[string]any{
		"iss": p.Issuer(),
		"sub": g.user.Subject,
		"aud": ClientID,
		"iat": now.Unix(),
		"exp": now.Add(tokenLifetime).Unix(),
	}

	if g.nonce != "" {
		claims["nonce"] = g.nonce
	}

	if g.user.Email != "" {
		claims["email"] = g.user.Email
	}

	if g.user.Name != "" {
		claims["name"] = g.user.Name
	}

	if hook != nil {
		hook(claims)
	}

	switch mode {
	case signNone:
		return signByHand("none", keyID, claims, nil)
	case signHS256:
		return signByHand(string(jose.HS256), keyID, claims, func(signingInput string) []byte {
			mac := hmac.New(sha256.New, []byte(ClientSecret))
			mac.Write([]byte(signingInput))

			return mac.Sum(nil)
		})
	case signRS256:
	}

	if unknownKey != nil {
		key = unknownKey
	}

	return sign(key, keyID, claims)
}

// signByHand makes a compact JWS of claims under the published key ID with the header algorithm alg, which go-jose
// refuses to sign with ("none") or with a key as short as the client secret (HS256). sum makes the signature of the
// signing input; nil means an empty one.
func signByHand(alg, keyID string, claims map[string]any, sum func(signingInput string) []byte) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": alg, "typ": "JWT", "kid": keyID})
	if err != nil {
		return "", fmt.Errorf("encoding the header: %w", err)
	}

	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("encoding the claims: %w", err)
	}

	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)

	var signature []byte
	if sum != nil {
		signature = sum(signingInput)
	}

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// sign makes a compact RS256 JWS of claims under the published key ID.
func sign(key *rsa.PrivateKey, keyID string, claims map[string]any) (string, error) {
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: keyID}},
		(&jose.SignerOptions{}).WithType("JWT"),
	)
	if err != nil {
		return "", fmt.Errorf("creating the signer: %w", err)
	}

	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("encoding the claims: %w", err)
	}

	signed, err := signer.Sign(payload)
	if err != nil {
		return "", fmt.Errorf("signing the ID token: %w", err)
	}

	token, err := signed.CompactSerialize()
	if err != nil {
		return "", fmt.Errorf("serializing the ID token: %w", err)
	}

	return token, nil
}

// challengeOf is the S256 code challenge of verifier (RFC 7636, section 4.2).
func challengeOf(verifier string) string {
	if verifier == "" {
		return ""
	}

	sum := sha256.Sum256([]byte(verifier))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// sharedKey makes the signing key of the providers once per process: generating one takes a noticeable time, and a test
// that wants a key that the provider does not publish asks for it with [Provider.SignWithUnknownKey].
//
//nolint:gochecknoglobals // One shared key per test binary is the point: it keeps every start of a provider fast.
var sharedKey = sync.OnceValues(func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, rsaBits) })

func signingKey(tb testing.TB) *rsa.PrivateKey {
	tb.Helper()

	key, err := sharedKey()
	if err != nil {
		tb.Fatalf("generating the fake provider's signing key: %v", err)
	}

	return key
}

// writeError answers with an OAuth 2.0 error response (RFC 6749, section 5.2).
func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	encoded, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "encoding the response: "+err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(encoded)
}
