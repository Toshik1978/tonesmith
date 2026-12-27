package oidc_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

// marker is text that only a provider sends. It must show up in no error and no log entry: 001/FR-031.
const marker = "made-up-provider-text"

// rewriting is a transport that changes what the provider answers to the requests for one path.
type rewriting struct {
	path   string
	change func(resp *http.Response, body string) string
	next   http.RoundTripper
}

func (r *rewriting) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.next.RoundTrip(req)
	if err != nil || req.URL.Path != r.path {
		return resp, err //nolint:wrapcheck // The test passes the answer on as it is.
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading the answer to rewrite: %w", err)
	}

	_ = resp.Body.Close()

	changed := r.change(resp, string(body))
	resp.Body = io.NopCloser(strings.NewReader(changed))
	resp.ContentLength = int64(len(changed))
	resp.Header.Del("Content-Length")

	return resp, nil
}

// answer replaces an answer by one with status, content type and body.
func answer(status int, contentType, body string) func(*http.Response, string) string {
	return func(resp *http.Response, _ string) string {
		resp.StatusCode, resp.Status = status, fmt.Sprintf("%d %s", status, marker)
		resp.Header.Set("Content-Type", contentType)

		return body
	}
}

// replace changes every occurrence of from in an answer to to.
func replace(from, to string) func(*http.Response, string) string {
	return func(_ *http.Response, body string) string { return strings.ReplaceAll(body, from, to) }
}

// A provider's answer is the provider's to write, and may say anything. What went wrong is reported as one of the
// causes of this package, which names the provider by its configured issuer and quotes nothing.
func TestNothingOfTheProvidersAnswerReachesAnErrorOrALog(t *testing.T) {
	t.Parallel()

	const (
		discovery = string(fakeoidc.DiscoveryEndpoint)
		keys      = string(fakeoidc.JWKSEndpoint)
		token     = string(fakeoidc.TokenEndpoint)
		jsonType  = "application/json"
		formType  = "application/x-www-form-urlencoded"
		refusal   = `{"error":"` + marker + `","error_description":"` + marker + `","error_uri":"` + marker + `"}`
		garbage   = `{"` + marker
	)

	claim := func(name string, value any) func(f *fixture) {
		return func(f *fixture) {
			f.fake.SetClaims(func(claims map[string]any) { claims[name] = value })
		}
	}

	tests := map[string]struct {
		path   string
		change func(*http.Response, string) string
		tamper func(f *fixture)
		want   error
	}{
		"discovery error status": {
			path: discovery, change: answer(http.StatusNotFound, jsonType, refusal), want: oidc.ErrProviderStatus,
		},
		"discovery server error": {
			path: discovery, change: answer(http.StatusBadGateway, jsonType, refusal), want: oidc.ErrProviderStatus,
		},
		"discovery that is no document": {
			path: discovery, change: answer(http.StatusOK, jsonType, garbage), want: oidc.ErrBadDiscovery,
		},
		"discovery of another content type": {
			path: discovery, change: answer(http.StatusOK, marker, marker), want: oidc.ErrBadDiscovery,
		},
		"discovery of another issuer": {
			path: discovery, change: replace(`"issuer":"`, `"issuer":"`+marker), want: oidc.ErrIssuerMismatch,
		},
		"discovery without a key set": {
			path: discovery, change: replace(`"jwks_uri"`, `"`+marker+`"`), want: oidc.ErrBadDiscovery,
		},
		"discovery without an authorization endpoint": {
			path: discovery, change: replace(`"authorization_endpoint"`, `"`+marker+`"`), want: oidc.ErrBadDiscovery,
		},
		"discovery without a token endpoint": {
			path: discovery, change: replace(`"token_endpoint"`, `"`+marker+`"`), want: oidc.ErrBadDiscovery,
		},
		"oversized discovery": {
			path: discovery, change: replace(`{`, `{"padding":"`+strings.Repeat("p", 2<<20)+`",`),
			want: oidc.ErrBadDiscovery,
		},
		"a token endpoint that cannot be reached": {
			path: discovery, change: naming("token_endpoint", "https://127.0.0.1:1/token-"+marker),
			want: oidc.ErrProviderUnreachable,
		},
		"an endpoint that is not HTTPS": {
			path: discovery, change: naming("token_endpoint", "http://"+marker), want: oidc.ErrUnsafeEndpoint,
		},
		"a key set that fails and is retried": {
			path: discovery, change: replace(`/jwks"`, `/`+marker+`"`), want: oidc.ErrProviderStatus,
		},
		"key set that is no key set": {
			path: keys, change: answer(http.StatusOK, jsonType, garbage), want: oidc.ErrBadKeySet,
		},
		"code refused": {
			path: token, change: answer(http.StatusBadRequest, jsonType, refusal), want: oidc.ErrCodeRejected,
		},
		"code refused in a form": {
			path: token, change: answer(http.StatusBadRequest, formType, "error="+marker+"&error_description="+marker),
			want: oidc.ErrCodeRejected,
		},
		"error in a successful answer": {
			path: token, change: answer(http.StatusOK, jsonType, refusal), want: oidc.ErrCodeRejected,
		},
		"client refused": {
			path: token, change: answer(http.StatusUnauthorized, jsonType, refusal), want: oidc.ErrClientRejected,
		},
		"token server error": {
			path: token, change: answer(http.StatusInternalServerError, marker, marker), want: oidc.ErrProviderStatus,
		},
		"token rate limit": {
			path: token, change: answer(http.StatusTooManyRequests, jsonType, refusal), want: oidc.ErrProviderStatus,
		},
		"token answer that is no document": {
			path: token, change: answer(http.StatusOK, jsonType, garbage), want: oidc.ErrBadTokenResponse,
		},
		"token answer without an access token": {
			path: token, change: answer(http.StatusOK, jsonType, `{"note":"`+marker+`"}`),
			want: oidc.ErrBadTokenResponse,
		},
		"ID token that is no token": {
			path: token, change: answer(http.StatusOK, jsonType, `{"access_token":"a","id_token":"`+marker+`"}`),
			want: oidc.ErrMalformedToken,
		},
		"issuer of the token":   {tamper: claim("iss", marker), want: oidc.ErrWrongIssuer},
		"audience of the token": {tamper: claim("aud", marker), want: oidc.ErrWrongAudience},
		"nonce of the token":    {tamper: claim("nonce", marker), want: oidc.ErrWrongNonce},
		"expiry of the token":   {tamper: claim("exp", marker), want: oidc.ErrMalformedToken},
		"claim of the token":    {tamper: claim("email", []string{marker}), want: oidc.ErrMalformedToken},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var options []fixtureOption
			if test.change != nil {
				options = append(options, withTransportAround(func(next http.RoundTripper) http.RoundTripper {
					// A request for the path that only the provider names is answered as unavailable.
					return &rewriting{
						path:   test.path,
						change: test.change,
						next:   &unavailable{path: "/" + marker, next: next},
					}
				}))
			}

			f := newFixture(t, options...)
			if test.tamper != nil {
				test.tamper(f)
			}

			err := signInThrough(t, f)
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}

			if strings.Contains(fmt.Sprintf("%+v", err), marker) {
				t.Errorf("the error quotes the provider: %v", err)
			}

			if f.logs.Contains(marker) {
				t.Errorf("a log entry quotes the provider:\n%s", f.logs.String())
			}

			if !strings.Contains(err.Error(), f.provider.Issuer) {
				t.Errorf("the error %q does not name the provider", err)
			}
		})
	}
}

// unavailable is a transport that answers the requests for one path itself, with 503.
type unavailable struct {
	path string
	next http.RoundTripper
}

func (u *unavailable) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path != u.path {
		return u.next.RoundTrip(req) //nolint:wrapcheck // The test passes the request on as it is.
	}

	return &http.Response{
		StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Retry-After": {marker}},
		Body: io.NopCloser(strings.NewReader(marker)), Request: req,
	}, nil
}

// signInThrough runs a whole sign-in and returns the error of the step that failed.
func signInThrough(t *testing.T, f *fixture) error {
	t.Helper()

	req, authURL, err := f.tryStart(t.Context(), t)
	if err != nil {
		return err
	}

	code, state, err := f.fake.Authorize(t.Context(), authURL)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	_, err = f.exchange(t, req, callback{code: code, state: state})

	return err
}
