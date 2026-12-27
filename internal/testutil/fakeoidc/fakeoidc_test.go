package fakeoidc_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

const (
	redirectURI = "https://app.example.com/callback"
	verifier    = "a-made-up-pkce-verifier-of-forty-three-chars"
	state       = "made-up-state"
	nonce       = "made-up-nonce"
)

func startedAt() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

func newProvider(t *testing.T) (*fakeoidc.Provider, *clock.FakeClock) {
	t.Helper()

	clk := clock.NewFakeClock(startedAt())

	return fakeoidc.New(t, clk), clk
}

// answer is a response whose body has been read.
type answer struct {
	status int
	header http.Header
	body   []byte
}

// json decodes the body as a JSON object.
func (a answer) json(t *testing.T) map[string]any {
	t.Helper()

	var decoded map[string]any
	if err := json.Unmarshal(a.body, &decoded); err != nil {
		t.Fatalf("status %d, body %q is not a JSON object: %v", a.status, a.body, err)
	}

	return decoded
}

// send performs req with the provider's client, without following redirects.
func send(t *testing.T, p *fakeoidc.Provider, req *http.Request) (answer, error) {
	t.Helper()

	client := *p.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := client.Do(req)
	if err != nil {
		return answer{}, fmt.Errorf("sending the request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the response: %v", err)
	}

	return answer{status: resp.StatusCode, header: resp.Header, body: body}, nil
}

func get(t *testing.T, p *fakeoidc.Provider, target string) answer {
	t.Helper()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, http.NoBody)
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}

	got, err := send(t, p, req)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}

	return got
}

func discovery(t *testing.T, p *fakeoidc.Provider) map[string]any {
	t.Helper()

	got := get(t, p, p.Issuer()+string(fakeoidc.DiscoveryEndpoint))
	if got.status != http.StatusOK {
		t.Fatalf("discovery answered %d", got.status)
	}

	return got.json(t)
}

func authorizationQuery() url.Values {
	sum := sha256.Sum256([]byte(verifier))

	return url.Values{
		"client_id":             {fakeoidc.ClientID},
		"response_type":         {"code"},
		"redirect_uri":          {redirectURI},
		"scope":                 {"openid email profile"},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
}

func authorizationURL(p *fakeoidc.Provider, query url.Values) string {
	return p.Issuer() + string(fakeoidc.AuthorizationEndpoint) + "?" + query.Encode()
}

// authorize returns a fresh code for the current user.
func authorize(t *testing.T, p *fakeoidc.Provider) string {
	t.Helper()

	code, _, err := p.Authorize(context.Background(), authorizationURL(p, authorizationQuery()))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	if code == "" {
		t.Fatal("Authorize returned no code")
	}

	return code
}

// tokenRequest is a request to the token endpoint, as a correct client sends it unless a test changes it.
type tokenRequest struct {
	url    string
	form   url.Values
	basic  bool // the credentials go into an Authorization header
	id     string
	secret string
}

func correctTokenRequest(p *fakeoidc.Provider, code string) tokenRequest {
	return tokenRequest{
		url: p.Issuer() + string(fakeoidc.TokenEndpoint),
		form: url.Values{
			"grant_type":    {"authorization_code"},
			"code":          {code},
			"redirect_uri":  {redirectURI},
			"code_verifier": {verifier},
		},
		basic:  true,
		id:     fakeoidc.ClientID,
		secret: fakeoidc.ClientSecret,
	}
}

func (r tokenRequest) build(ctx context.Context, t *testing.T) *http.Request {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, strings.NewReader(r.form.Encode()))
	if err != nil {
		t.Fatalf("building the token request: %v", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	if r.basic {
		// RFC 6749, section 2.3.1: both halves are form encoded first.
		req.SetBasicAuth(url.QueryEscape(r.id), url.QueryEscape(r.secret))
	}

	return req
}

func exchange(t *testing.T, p *fakeoidc.Provider, r tokenRequest) answer {
	t.Helper()

	got, err := send(t, p, r.build(context.Background(), t))
	if err != nil {
		t.Fatalf("token request: %v", err)
	}

	return got
}

// idToken runs a correct flow and returns the ID token.
func idToken(t *testing.T, p *fakeoidc.Provider) string {
	t.Helper()

	got := exchange(t, p, correctTokenRequest(p, authorize(t, p)))
	if got.status != http.StatusOK {
		t.Fatalf("token endpoint answered %d: %s", got.status, got.body)
	}

	token, ok := got.json(t)["id_token"].(string)
	if !ok {
		t.Fatalf("no ID token in %s", got.body)
	}

	return token
}

func keySet(t *testing.T, p *fakeoidc.Provider) jose.JSONWebKeySet {
	t.Helper()

	uri, _ := discovery(t, p)["jwks_uri"].(string)

	var keys jose.JSONWebKeySet
	if err := json.Unmarshal(get(t, p, uri).body, &keys); err != nil {
		t.Fatalf("decoding the key set: %v", err)
	}

	return keys
}

// verifyPublished checks token's RS256 signature against the published key that its header names.
func verifyPublished(t *testing.T, p *fakeoidc.Provider, token string) ([]byte, error) {
	t.Helper()

	signed, err := jose.ParseSignedCompact(token, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		return nil, fmt.Errorf("parsing the token: %w", err)
	}

	set := keySet(t, p)

	keys := set.Key(signed.Signatures[0].Header.KeyID)
	if len(keys) != 1 {
		t.Fatalf("the key set has %d keys under the token's key ID, want 1", len(keys))
	}

	payload, err := signed.Verify(keys[0])
	if err != nil {
		return nil, fmt.Errorf("checking the signature: %w", err)
	}

	return payload, nil
}

// part decodes the i-th part of a compact JWS as a JSON object, without checking the signature.
func part(t *testing.T, token string, i int) map[string]any {
	t.Helper()

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts, want 3", len(parts))
	}

	raw, err := base64.RawURLEncoding.DecodeString(parts[i])
	if err != nil {
		t.Fatalf("decoding part %d: %v", i, err)
	}

	return answer{body: raw}.json(t)
}

func claimsOf(t *testing.T, token string) map[string]any {
	t.Helper()

	return part(t, token, 1)
}

// wantClaims is what a correct token of the default user says at the start of the fake time.
func wantClaims(p *fakeoidc.Provider) map[string]any {
	return map[string]any{
		"iss":   p.Issuer(),
		"sub":   "fake-subject",
		"aud":   fakeoidc.ClientID,
		"iat":   float64(startedAt().Unix()),
		"exp":   float64(startedAt().Add(5 * time.Minute).Unix()),
		"nonce": nonce,
		"email": "user@example.com",
		"name":  "Example User",
	}
}

func requireClaims(t *testing.T, got, want map[string]any) {
	t.Helper()

	// Both sides are decoded JSON or made like it, with numbers as float64.
	if !maps.Equal(got, want) {
		t.Errorf("claims = %v, want %v", got, want)
	}
}

func requireStrings(t *testing.T, document map[string]any, key string, want ...string) {
	t.Helper()

	values, _ := document[key].([]any)

	got := make([]string, 0, len(values))
	for _, value := range values {
		s, _ := value.(string)
		got = append(got, s)
	}

	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", key, got, want)
	}
}

func TestDiscoveryDescribesTheProvider(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)

	if !strings.HasPrefix(p.Issuer(), "https://127.0.0.1:") && !strings.HasPrefix(p.Issuer(), "https://[::1]:") {
		t.Fatalf("Issuer() = %q, want an HTTPS address on loopback", p.Issuer())
	}

	document := discovery(t, p)

	for key, want := range map[string]string{
		"issuer":                 p.Issuer(),
		"authorization_endpoint": p.Issuer() + "/authorize",
		"token_endpoint":         p.Issuer() + "/token",
		"jwks_uri":               p.Issuer() + "/jwks",
	} {
		if document[key] != want {
			t.Errorf("%s = %v, want %q", key, document[key], want)
		}
	}

	requireStrings(t, document, "id_token_signing_alg_values_supported", "RS256")
	requireStrings(t, document, "code_challenge_methods_supported", "S256")
	requireStrings(t, document, "token_endpoint_auth_methods_supported", "client_secret_basic")
}

func TestACorrectFlowYieldsATokenThatVerifies(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)

	code, gotState, err := p.Authorize(context.Background(), authorizationURL(p, authorizationQuery()))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	if gotState != state {
		t.Errorf("state = %q, want %q", gotState, state)
	}

	got := exchange(t, p, correctTokenRequest(p, code))
	if got.status != http.StatusOK {
		t.Fatalf("token endpoint answered %d: %s", got.status, got.body)
	}

	response := got.json(t)
	if response["token_type"] != "Bearer" || response["access_token"] == "" || response["access_token"] == nil {
		t.Errorf("token response = %s, want a bearer access token", got.body)
	}

	token, _ := response["id_token"].(string)

	payload, err := verifyPublished(t, p, token)
	if err != nil {
		t.Fatalf("verifying the ID token: %v", err)
	}

	requireClaims(t, answer{body: payload}.json(t), wantClaims(p))
}

func TestEachTokenIsSignedForItsRequest(t *testing.T) {
	t.Parallel()

	p, clk := newProvider(t)
	clk.Advance(time.Hour)

	query := authorizationQuery()
	query.Set("nonce", "another-nonce")

	code, _, err := p.Authorize(context.Background(), authorizationURL(p, query))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	token, _ := exchange(t, p, correctTokenRequest(p, code)).json(t)["id_token"].(string)
	claims := claimsOf(t, token)

	if claims["nonce"] != "another-nonce" {
		t.Errorf("nonce = %v, want the one of the authorization request", claims["nonce"])
	}

	if want := float64(startedAt().Add(time.Hour + 5*time.Minute).Unix()); claims["exp"] != want {
		t.Errorf("exp = %v, want %v: the expiry follows the provider's clock", claims["exp"], want)
	}
}

func TestSetUserChoosesWhoSignsIn(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	p.SetUser(fakeoidc.User{Subject: "ada"})

	code := authorize(t, p)
	// The code stands for the person who consented, whoever is at the provider when it is redeemed.
	p.SetUser(fakeoidc.User{Subject: "grace", Email: "grace@example.com", Name: "Grace"})

	token, _ := exchange(t, p, correctTokenRequest(p, code)).json(t)["id_token"].(string)
	claims := claimsOf(t, token)

	if claims["sub"] != "ada" {
		t.Errorf("sub = %v, want ada", claims["sub"])
	}

	for _, name := range []string{"email", "name"} {
		if value, found := claims[name]; found {
			t.Errorf("claim %s = %v, want none for a user without it", name, value)
		}
	}
}

func TestTheAuthorizationEndpointRefusesAnIncompleteRequest(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)

	for name, change := range map[string]func(url.Values){
		"unknown client":      func(q url.Values) { q.Set("client_id", "another-client") },
		"implicit flow":       func(q url.Values) { q.Set("response_type", "id_token") },
		"no redirect URI":     func(q url.Values) { q.Del("redirect_uri") },
		"no code challenge":   func(q url.Values) { q.Del("code_challenge") },
		"plain PKCE":          func(q url.Values) { q.Set("code_challenge_method", "plain") },
		"no challenge method": func(q url.Values) { q.Del("code_challenge_method") },
		"no openid scope":     func(q url.Values) { q.Set("scope", "email profile") },
	} {
		query := authorizationQuery()
		change(query)

		if got := get(t, p, authorizationURL(p, query)); got.status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, got.status)
		}

		if _, _, err := p.Authorize(context.Background(), authorizationURL(p, query)); err == nil {
			t.Errorf("%s: Authorize succeeded", name)
		}
	}
}

func TestTheTokenEndpointEnforcesTheFlow(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)

	for name, tc := range map[string]struct {
		change func(*tokenRequest)
		status int
		code   string
	}{
		"wrong verifier": {
			func(r *tokenRequest) { r.form.Set("code_verifier", "another-pkce-verifier-of-forty-three-chars-") },
			http.StatusBadRequest, "invalid_grant",
		},
		"no verifier": {
			func(r *tokenRequest) { r.form.Del("code_verifier") },
			http.StatusBadRequest, "invalid_grant",
		},
		"another redirect URI": {
			func(r *tokenRequest) { r.form.Set("redirect_uri", "https://other.example.com/callback") },
			http.StatusBadRequest, "invalid_grant",
		},
		"unknown code": {
			func(r *tokenRequest) { r.form.Set("code", "a-made-up-code") },
			http.StatusBadRequest, "invalid_grant",
		},
		"another grant type": {
			func(r *tokenRequest) { r.form.Set("grant_type", "client_credentials") },
			http.StatusBadRequest, "unsupported_grant_type",
		},
		"wrong client secret": {
			func(r *tokenRequest) { r.secret = "another-client-secret" },
			http.StatusUnauthorized, "invalid_client",
		},
		"another client": {
			func(r *tokenRequest) { r.id = "another-client" },
			http.StatusUnauthorized, "invalid_client",
		},
		"no credentials": {
			func(r *tokenRequest) { r.basic = false },
			http.StatusUnauthorized, "invalid_client",
		},
		"credentials in the form": {
			func(r *tokenRequest) {
				r.basic = false
				r.form.Set("client_id", fakeoidc.ClientID)
				r.form.Set("client_secret", fakeoidc.ClientSecret)
			},
			http.StatusUnauthorized, "invalid_client",
		},
	} {
		request := correctTokenRequest(p, authorize(t, p))
		tc.change(&request)

		got := exchange(t, p, request)
		if got.status != tc.status || got.json(t)["error"] != tc.code {
			t.Errorf("%s: %d %s, want %d %s", name, got.status, got.body, tc.status, tc.code)
		}
	}
}

func TestACodeWorksOnce(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	request := correctTokenRequest(p, authorize(t, p))

	if got := exchange(t, p, request); got.status != http.StatusOK {
		t.Fatalf("first exchange: %d %s", got.status, got.body)
	}

	if got := exchange(t, p, request); got.status != http.StatusBadRequest {
		t.Errorf("second exchange: %d %s, want 400", got.status, got.body)
	}

	// A code that was presented with the wrong verifier is spent too.
	request = correctTokenRequest(p, authorize(t, p))
	request.form.Set("code_verifier", "another-pkce-verifier-of-forty-three-chars-")
	exchange(t, p, request)
	request.form.Set("code_verifier", verifier)

	if got := exchange(t, p, request); got.status != http.StatusBadRequest {
		t.Errorf("exchange after a failed one: %d %s, want 400", got.status, got.body)
	}
}

func TestAcceptSecretInBodyOnly(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	p.AcceptSecretInBodyOnly()

	requireStrings(t, discovery(t, p), "token_endpoint_auth_methods_supported", "client_secret_post")

	request := correctTokenRequest(p, authorize(t, p))
	if got := exchange(t, p, request); got.status != http.StatusUnauthorized {
		t.Errorf("credentials in the header: %d %s, want 401", got.status, got.body)
	}

	request = correctTokenRequest(p, authorize(t, p))
	request.form.Set("client_id", fakeoidc.ClientID)
	request.form.Set("client_secret", fakeoidc.ClientSecret)

	if got := exchange(t, p, request); got.status != http.StatusUnauthorized {
		t.Errorf("credentials in the header and the form: %d %s, want 401", got.status, got.body)
	}

	request = correctTokenRequest(p, authorize(t, p))
	request.basic = false
	request.form.Set("client_id", fakeoidc.ClientID)
	request.form.Set("client_secret", fakeoidc.ClientSecret)

	if got := exchange(t, p, request); got.status != http.StatusOK {
		t.Errorf("credentials in the form: %d %s, want 200", got.status, got.body)
	}
}

func TestPresentedSecretsTellsWhatTheTokenEndpointReceived(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)

	request := correctTokenRequest(p, authorize(t, p))
	request.basic = false
	exchange(t, p, request)

	if got := p.PresentedSecrets(); len(got) != 0 {
		t.Fatalf("PresentedSecrets() = %q after a request without credentials, want none", got)
	}

	request = correctTokenRequest(p, authorize(t, p))
	// The characters that change under form encoding show that the value is the client's, not its encoded form.
	request.secret = "wrong secret+with/marks="
	exchange(t, p, request)
	exchange(t, p, correctTokenRequest(p, authorize(t, p)))

	want := []string{"wrong secret+with/marks=", fakeoidc.ClientSecret}
	if got := p.PresentedSecrets(); !slices.Equal(got, want) {
		t.Errorf("PresentedSecrets() = %q, want %q", got, want)
	}
}

func TestARequestWithoutCredentialsPresentsNoSecret(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	p.AcceptSecretInBodyOnly()

	request := correctTokenRequest(p, authorize(t, p))
	request.basic = false
	exchange(t, p, request)

	if got := p.PresentedSecrets(); len(got) != 0 {
		t.Errorf("PresentedSecrets() = %q, want none", got)
	}
}

func TestATokenForARequestWithoutANonceHasNone(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	query := authorizationQuery()
	query.Del("nonce")

	code, _, err := p.Authorize(context.Background(), authorizationURL(p, query))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	token, _ := exchange(t, p, correctTokenRequest(p, code)).json(t)["id_token"].(string)
	want := wantClaims(p)
	delete(want, "nonce")
	requireClaims(t, claimsOf(t, token), want)
}

func TestSetClaimsChangesTheTokenAndKeepsItsSignatureGood(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	p.SetClaims(func(claims map[string]any) {
		claims["aud"] = "another-client"
		delete(claims, "nonce")
	})

	payload, err := verifyPublished(t, p, idToken(t, p))
	if err != nil {
		t.Fatalf("verifying: %v", err)
	}

	want := wantClaims(p)
	want["aud"] = "another-client"
	delete(want, "nonce")
	requireClaims(t, answer{body: payload}.json(t), want)
}

func TestSignWithUnknownKey(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	published := part(t, idToken(t, p), 0)

	p.SignWithUnknownKey()

	token := idToken(t, p)
	if _, err := verifyPublished(t, p, token); !errors.Is(err, jose.ErrCryptoFailure) {
		t.Errorf("verifying under the published key: %v, want a signature failure", err)
	}

	// Only the key differs: the header names the published key, and the claims are right.
	if header := part(t, token, 0); header["kid"] != published["kid"] || header["alg"] != "RS256" {
		t.Errorf("header = %v, want %v", header, published)
	}

	requireClaims(t, claimsOf(t, token), wantClaims(p))

	// RS256 is deterministic, so equal tokens show one unknown key, not one made for each token request, which
	// would be slow enough to trip a client's short time limit.
	if again := idToken(t, p); again != token {
		t.Error("two tokens over the same claims differ: the unknown key is made per request")
	}
}

func TestRotateKey(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	before := idToken(t, p)

	p.RotateKey()

	token := idToken(t, p)
	if _, err := verifyPublished(t, p, token); err != nil {
		t.Errorf("verifying a new token under the published key: %v", err)
	}

	old, next := part(t, before, 0)["kid"], part(t, token, 0)["kid"]
	if old == next {
		t.Errorf("both tokens name the key %v, want another one after the rotation", next)
	}

	if keys := keySet(t, p).Keys; len(keys) != 1 || keys[0].KeyID != next {
		t.Errorf("published keys %v, want the new one alone", keys)
	}

	requireClaims(t, claimsOf(t, token), wantClaims(p))
}

// requireOnlyAlg checks that header differs from the header of a correct token in its algorithm alone, so that a
// client can refuse the token for nothing else.
func requireOnlyAlg(t *testing.T, header, published map[string]any, alg string) {
	t.Helper()

	want := maps.Clone(published)
	want["alg"] = alg

	if !maps.Equal(header, want) {
		t.Errorf("header = %v, want %v", header, want)
	}
}

func TestSignWithNone(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	published := part(t, idToken(t, p), 0)
	p.SignWithNone()

	requireStrings(t, discovery(t, p), "id_token_signing_alg_values_supported", "RS256", "none")

	token := idToken(t, p)
	requireOnlyAlg(t, part(t, token, 0), published, "none")

	if !strings.HasSuffix(token, ".") {
		t.Error("the token has a signature, want an empty one")
	}

	requireClaims(t, claimsOf(t, token), wantClaims(p))
}

func TestSignWithClientSecret(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	published := part(t, idToken(t, p), 0)
	p.SignWithClientSecret()

	requireStrings(t, discovery(t, p), "id_token_signing_alg_values_supported", "RS256", "HS256")

	token := idToken(t, p)
	requireOnlyAlg(t, part(t, token, 0), published, "HS256")

	// The signature is a good one: a client that takes HS256 would accept the token.
	cut := strings.LastIndex(token, ".")
	mac := hmac.New(sha256.New, []byte(fakeoidc.ClientSecret))
	mac.Write([]byte(token[:cut]))

	if want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil)); token[cut+1:] != want {
		t.Errorf("signature = %q, want the HMAC under the client secret %q", token[cut+1:], want)
	}

	requireClaims(t, claimsOf(t, token), wantClaims(p))
}

func TestOmitIDToken(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	p.OmitIDToken()

	got := exchange(t, p, correctTokenRequest(p, authorize(t, p)))
	response := got.json(t)

	if got.status != http.StatusOK || response["access_token"] == nil {
		t.Fatalf("token endpoint answered %d %s, want an access token", got.status, got.body)
	}

	if token, found := response["id_token"]; found {
		t.Errorf("id_token = %v, want none", token)
	}
}

func TestNameIssuerRenamesTheProviderWithoutMovingIt(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	server := p.Issuer()

	const named = "https://issuer.example.com"

	p.NameIssuer(named)

	if p.Issuer() != named {
		t.Errorf("Issuer() = %q, want %q", p.Issuer(), named)
	}

	document := get(t, p, server+string(fakeoidc.DiscoveryEndpoint)).json(t)
	if document["issuer"] != named || document["token_endpoint"] != server+"/token" {
		t.Errorf("discovery = %v, want issuer %q with the endpoints at %q", document, named, server)
	}

	code, _, err := p.Authorize(context.Background(),
		server+string(fakeoidc.AuthorizationEndpoint)+"?"+authorizationQuery().Encode())
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	request := correctTokenRequest(p, code)
	request.url = server + string(fakeoidc.TokenEndpoint)
	token, _ := exchange(t, p, request).json(t)["id_token"].(string)

	if iss := claimsOf(t, token)["iss"]; iss != named {
		t.Errorf("iss = %v, want %q", iss, named)
	}
}

func TestFailuresLastForTheNamedNumberOfRequests(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		arrange    func(p *fakeoidc.Provider)
		status     int
		retryAfter string
	}{
		"FailNext": {
			func(p *fakeoidc.Provider) { p.FailNext(fakeoidc.DiscoveryEndpoint, 2) },
			http.StatusServiceUnavailable, "",
		},
		"AnswerNext": {
			func(p *fakeoidc.Provider) { p.AnswerNext(fakeoidc.DiscoveryEndpoint, 2, http.StatusNotFound) },
			http.StatusNotFound, "",
		},
		"RateLimitNext": {
			func(p *fakeoidc.Provider) { p.RateLimitNext(fakeoidc.DiscoveryEndpoint, 2, "7") },
			http.StatusTooManyRequests, "7",
		},
		"RateLimitNext without Retry-After": {
			func(p *fakeoidc.Provider) { p.RateLimitNext(fakeoidc.DiscoveryEndpoint, 2, "") },
			http.StatusTooManyRequests, "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, _ := newProvider(t)
			tc.arrange(p)

			target := p.Issuer() + string(fakeoidc.DiscoveryEndpoint)

			for range 2 {
				got := get(t, p, target)
				if got.status != tc.status || got.header.Get("Retry-After") != tc.retryAfter {
					t.Errorf("status %d, Retry-After %q; want %d, %q",
						got.status, got.header.Get("Retry-After"), tc.status, tc.retryAfter)
				}
			}

			if got := get(t, p, p.Issuer()+string(fakeoidc.JWKSEndpoint)); got.status != http.StatusOK {
				t.Errorf("another endpoint answered %d, want 200", got.status)
			}

			if got := get(t, p, target); got.status != http.StatusOK {
				t.Errorf("the third request answered %d, want 200", got.status)
			}

			if n := p.Requests(fakeoidc.DiscoveryEndpoint); n != 3 {
				t.Errorf("Requests(discovery) = %d, want 3", n)
			}
		})
	}
}

// A failure stands for a provider that could not do the work, so the code it was sent is still good.
func TestAFailedTokenRequestDoesNotSpendTheCode(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	request := correctTokenRequest(p, authorize(t, p))
	p.FailNext(fakeoidc.TokenEndpoint, 1)

	if got := exchange(t, p, request); got.status != http.StatusServiceUnavailable {
		t.Fatalf("first exchange: %d, want 503", got.status)
	}

	if got := exchange(t, p, request); got.status != http.StatusOK {
		t.Errorf("second exchange: %d %s, want 200", got.status, got.body)
	}
}

func TestRequestsCountsEachEndpoint(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	idToken(t, p)

	for endpoint, want := range map[fakeoidc.Endpoint]int{
		fakeoidc.DiscoveryEndpoint:     0,
		fakeoidc.JWKSEndpoint:          0,
		fakeoidc.AuthorizationEndpoint: 1,
		fakeoidc.TokenEndpoint:         1,
	} {
		if got := p.Requests(endpoint); got != want {
			t.Errorf("Requests(%s) = %d, want %d", endpoint, got, want)
		}
	}
}

// The limit also covers the TLS handshake, which takes its time in a loaded run under the race detector.
const giveUpAfter = 3 * time.Second

func TestDelayOutlastsAClientThatGivesUp(t *testing.T) {
	t.Parallel()

	for _, endpoint := range []fakeoidc.Endpoint{fakeoidc.DiscoveryEndpoint, fakeoidc.TokenEndpoint} {
		t.Run(string(endpoint), func(t *testing.T) {
			t.Parallel()

			p, _ := newProvider(t)
			request := correctTokenRequest(p, authorize(t, p))
			p.Delay(endpoint, time.Hour)

			ctx, cancel := context.WithTimeout(context.Background(), giveUpAfter)
			defer cancel()

			req := request.build(ctx, t)

			if endpoint == fakeoidc.DiscoveryEndpoint {
				var err error

				req, err = http.NewRequestWithContext(ctx, http.MethodGet, p.Issuer()+string(endpoint), http.NoBody)
				if err != nil {
					t.Fatalf("building the request: %v", err)
				}
			}

			got, err := send(t, p, req)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("answered %d (%v), want no answer in time", got.status, err)
			}

			if n := p.Requests(endpoint); n != 1 {
				t.Errorf("Requests(%s) = %d, want 1", endpoint, n)
			}
		})
	}
}

// heldCleanups is a test whose end the test decides: it keeps the cleanups instead of leaving them to the runner.
type heldCleanups struct {
	testing.TB

	cleanups []func()
}

func (h *heldCleanups) Cleanup(f func()) { h.cleanups = append(h.cleanups, f) }

func (h *heldCleanups) end() {
	for _, f := range slices.Backward(h.cleanups) {
		f()
	}
}

// A client that lost its time limit must fail its test, not hang the run.
func TestTheEndOfTheTestReleasesADelayedRequest(t *testing.T) {
	t.Parallel()

	held := &heldCleanups{TB: t}
	p := fakeoidc.New(held, clock.NewFakeClock(startedAt()))
	p.Delay(fakeoidc.DiscoveryEndpoint, time.Hour)

	req, err := http.NewRequestWithContext(
		context.Background(), http.MethodGet, p.Issuer()+string(fakeoidc.DiscoveryEndpoint), http.NoBody,
	)
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}

	answered := make(chan error, 1)

	go func() {
		resp, doErr := p.Client().Do(req)
		if doErr == nil {
			doErr = resp.Body.Close()
		}

		answered <- doErr
	}()

	for p.Requests(fakeoidc.DiscoveryEndpoint) == 0 {
		time.Sleep(time.Millisecond)
	}

	ended := make(chan struct{})

	go func() {
		held.end()
		close(ended)
	}()

	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the provider did not stop: the delayed request holds it")
	}

	if err := <-answered; err == nil {
		t.Error("the delayed request was answered, want it dropped")
	}
}

func TestADelayedRequestIsAnsweredOnceTheDelayIsOver(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)
	p.Delay(fakeoidc.TokenEndpoint, 20*time.Millisecond)
	code := authorize(t, p)
	began := time.Now()

	if got := exchange(t, p, correctTokenRequest(p, code)); got.status != http.StatusOK {
		t.Fatalf("token endpoint answered %d %s, want 200", got.status, got.body)
	}

	if waited := time.Since(began); waited < 20*time.Millisecond {
		t.Errorf("answered after %v, want at least the delay", waited)
	}
}

func TestRedirectTokenRequests(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)

	const target = "https://elsewhere.example.com/token"

	p.RedirectTokenRequests(http.StatusTemporaryRedirect, target)

	got := exchange(t, p, correctTokenRequest(p, authorize(t, p)))
	if got.status != http.StatusTemporaryRedirect || got.header.Get("Location") != target {
		t.Errorf("answered %d to %q, want 307 to %q", got.status, got.header.Get("Location"), target)
	}
}
