// Package fakeaccess stands in for Cloudflare Access in tests: it signs the tokens that Access adds to the requests it
// lets through, and serves the public keys to check them with. [Access.Transport] answers in the process, so a test
// reaches no network and may use the real address of a team.
//
// Every token it signs is registered with the leak audit (see [testutil.RunWithLeakAudit]), so a service that logs or
// returns one fails the run. It must never be used outside tests.
package fakeaccess

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	// Team is the name of the team.
	Team = "example-team"
	// Audience is the ID of the application that the tokens are for.
	Audience = "0a1b2c3d4e5f"
	// TokenLifetime is how long a token is valid.
	TokenLifetime = time.Hour

	issuer  = "https://" + Team + ".cloudflareaccess.com"
	keysURL = issuer + "/cdn-cgi/access/certs"
	rsaBits = 2048
)

// Access is a team of Cloudflare Access with one application. It is safe for concurrent use.
type Access struct {
	tb    testing.TB
	clock clock.Clock

	mu      sync.Mutex
	key     *rsa.PrivateKey
	keyID   int
	status  int // what the address of the keys answers instead of them, if not 0
	fetches int
}

// New returns a team whose tokens are signed at the time of clk.
func New(tb testing.TB, clk clock.Clock) *Access {
	tb.Helper()

	key, err := sharedKey()
	if err != nil {
		tb.Fatalf("generating a signing key: %v", err)
	}

	return &Access{tb: tb, clock: clk, key: key, keyID: 1}
}

// Token returns the token of a request of email, whose session began now. The hooks change its claims first; a claim
// that is set to nil is left out.
func (a *Access) Token(email string, hooks ...func(claims map[string]any)) string {
	a.tb.Helper()

	a.mu.Lock()
	defer a.mu.Unlock()

	return a.sign(a.key, email, hooks)
}

// TokenOfUnknownKey returns a token like Token does, with the ID of the current key but signed with another one.
func (a *Access) TokenOfUnknownKey(email string) string {
	a.tb.Helper()

	other, err := rsa.GenerateKey(rand.Reader, rsaBits)
	if err != nil {
		a.tb.Fatalf("generating a signing key: %v", err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	return a.sign(other, email, nil)
}

// RotateKey makes the team sign with a new key from now on and publish only that one.
func (a *Access) RotateKey() {
	a.tb.Helper()

	key, err := rsa.GenerateKey(rand.Reader, rsaBits)
	if err != nil {
		a.tb.Fatalf("generating a signing key: %v", err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.key, a.keyID = key, a.keyID+1
}

// AnswerKeysWith makes the address of the keys answer with status instead of the keys; 0 brings the keys back.
func (a *Access) AnswerKeysWith(status int) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.status = status
}

// Fetches returns how often the keys were asked for.
func (a *Access) Fetches() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.fetches
}

// Transport returns the way to the team: it answers for the address of its keys, and fails for every other one.
func (a *Access) Transport() http.RoundTripper { return transport{access: a} }

func (a *Access) sign(key *rsa.PrivateKey, email string, hooks []func(claims map[string]any)) string {
	now := a.clock.Now()
	claims := map[string]any{
		"iss": issuer, "aud": []string{Audience}, "sub": "7335d417-61da-459d-899c-0a01c76a2f94", "type": "app",
		"email": email, "iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(TokenLifetime).Unix(),
		"identity_nonce": "6ei69kawdKzMIAPF", "country": "DE",
	}

	for _, hook := range hooks {
		hook(claims)
	}

	for name, value := range claims {
		if value == nil {
			delete(claims, name)
		}
	}

	token, err := signed(key, keyName(a.keyID), claims)
	if err != nil {
		a.tb.Fatalf("signing a token: %v", err)
	}

	testutil.RegisterSecret(a.tb, token)

	return token
}

func signed(key *rsa.PrivateKey, keyID string, claims map[string]any) (string, error) {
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

	signature, err := signer.Sign(payload)
	if err != nil {
		return "", fmt.Errorf("signing: %w", err)
	}

	token, err := signature.CompactSerialize()
	if err != nil {
		return "", fmt.Errorf("serializing: %w", err)
	}

	return token, nil
}

func keyName(id int) string { return fmt.Sprintf("key-%d", id) }

type transport struct{ access *Access }

// RoundTrip implements [http.RoundTripper].
func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	a := t.access

	a.mu.Lock()
	defer a.mu.Unlock()

	if r.Method != http.MethodGet || r.URL.String() != keysURL {
		return nil, errors.New("fakeaccess: no such address")
	}

	a.fetches++

	if a.status != 0 {
		return answer(r, a.status, ""), nil
	}

	keys, err := json.Marshal(map[string]any{
		"keys": []jose.JSONWebKey{
			{Key: &a.key.PublicKey, KeyID: keyName(a.keyID), Algorithm: string(jose.RS256), Use: "sig"},
		},
		"public_cert":  map[string]string{"kid": keyName(a.keyID), "cert": "-"},
		"public_certs": []any{},
	})
	if err != nil {
		return nil, fmt.Errorf("encoding the keys: %w", err)
	}

	return answer(r, http.StatusOK, string(keys)), nil
}

func answer(r *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Request: r,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

// sharedKey makes the first key of every team once per process, because making one takes a noticeable time.
//
//nolint:gochecknoglobals // One shared key per test binary is the point.
var sharedKey = sync.OnceValues(func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, rsaBits) })
