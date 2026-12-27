package fakeoidc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

// The leak audit sees only what it is told about, so every secret of a flow has to be collected for it.
func TestTheSecretsOfAFlowAreCollectedForTheLeakAudit(t *testing.T) {
	t.Parallel()

	const (
		redirectURI = "https://app.example.com/callback"
		verifier    = "a-made-up-pkce-verifier-of-forty-three-chars"
	)

	p := New(t, clock.RealClock{})
	authURL := p.Issuer() + string(AuthorizationEndpoint) + "?" + url.Values{
		"client_id": {ClientID}, "response_type": {"code"}, "redirect_uri": {redirectURI}, "scope": {"openid"},
		"code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"},
	}.Encode()

	code, _, err := p.Authorize(context.Background(), authURL)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		p.Issuer()+string(TokenEndpoint), strings.NewReader(url.Values{
			"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI},
			"code_verifier": {verifier},
		}.Encode()))
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(ClientID, ClientSecret)

	resp, err := p.Client().Do(req)
	if err != nil {
		t.Fatalf("token request: %v", err)
	}
	defer resp.Body.Close()

	var tokens struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
	}

	if err = json.NewDecoder(resp.Body).Decode(&tokens); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}

	collected := p.takeSecrets()
	for name, secret := range map[string]string{
		"code": code, "verifier": verifier, "access token": tokens.AccessToken, "ID token": tokens.IDToken,
	} {
		if secret == "" || !slices.Contains(collected, secret) {
			t.Errorf("the %s was not collected", name)
		}
	}
}

// A request that fails, is redirected or is given up is the one a client is likeliest to log, so what it carried has
// to be recorded before any of that happens.
func TestWhatARefusedTokenRequestCarriedIsRecorded(t *testing.T) {
	t.Parallel()

	const (
		verifier = "a-made-up-pkce-verifier-of-forty-three-chars"
		secret   = "a-made-up-client-secret"
	)

	for name, tc := range map[string]struct {
		arrange   func(p *Provider)
		grantType string
		status    int // 0: the client gives up before an answer
	}{
		"failed": {
			func(p *Provider) { p.FailNext(TokenEndpoint, 1) }, "authorization_code", http.StatusServiceUnavailable,
		},
		"rate limited": {
			func(p *Provider) { p.RateLimitNext(TokenEndpoint, 1, "") },
			"authorization_code", http.StatusTooManyRequests,
		},
		"redirected": {
			func(p *Provider) {
				p.RedirectTokenRequests(http.StatusTemporaryRedirect, "https://elsewhere.example.com/token")
			},
			"authorization_code", http.StatusTemporaryRedirect,
		},
		"given up":      {func(p *Provider) { p.Delay(TokenEndpoint, time.Hour) }, "authorization_code", 0},
		"wrong secret":  {func(*Provider) {}, "authorization_code", http.StatusUnauthorized},
		"another grant": {func(*Provider) {}, "client_credentials", http.StatusUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := New(t, clock.RealClock{})
			tc.arrange(p)

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()

			req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Issuer()+string(TokenEndpoint),
				strings.NewReader(url.Values{"grant_type": {tc.grantType}, "code_verifier": {verifier}}.Encode()))
			if err != nil {
				t.Fatalf("building the request: %v", err)
			}

			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.SetBasicAuth(ClientID, secret)

			client := *p.Client()
			client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

			status := 0

			resp, err := client.Do(req)
			if err == nil {
				status = resp.StatusCode
				_ = resp.Body.Close()
			}

			if status != tc.status {
				t.Fatalf("status %d (%v), want %d", status, err, tc.status)
			}

			if !slices.Contains(p.takeSecrets(), verifier) {
				t.Error("the verifier was not collected")
			}

			if got := p.PresentedSecrets(); !slices.Equal(got, []string{secret}) {
				t.Errorf("PresentedSecrets() = %q, want %q", got, secret)
			}
		})
	}
}
