package oidc_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

// naming makes the discovery document name address for one of its endpoints.
func naming(member, address string) func(*http.Response, string) string {
	return func(_ *http.Response, body string) string {
		var document map[string]any
		if err := json.Unmarshal([]byte(body), &document); err != nil {
			return body
		}

		document[member] = address

		changed, err := json.Marshal(document)
		if err != nil {
			return body
		}

		return string(changed)
	}
}

// The client secret, the code and the PKCE verifier go to the addresses that discovery names, and the keys that prove
// an identity come from one. An address that is not absolute HTTPS, or that carries credentials, is refused before
// anything is sent to it.
func TestDiscoveryRefusesAnEndpointThatIsNotPlainHTTPS(t *testing.T) {
	t.Parallel()

	var received atomic.Int32

	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Add(1) }))
	t.Cleanup(plain.Close)

	addresses := map[string]func(issuer string) string{
		"plain HTTP":  func(string) string { return plain.URL + "/endpoint" },
		"relative":    func(string) string { return "/endpoint" },
		"no scheme":   func(issuer string) string { return strings.TrimPrefix(issuer, "https:") + "/endpoint" },
		"no host":     func(string) string { return "https:///endpoint" },
		"only a port": func(string) string { return "https://:443/endpoint" },
		"opaque":      func(string) string { return "https:endpoint" },
		"credentials": func(issuer string) string { return strings.Replace(issuer, "//", "//user@", 1) + "/endpoint" },
		"unparsable":  func(issuer string) string { return issuer + "/\x7f" },
	}

	for _, member := range []string{"authorization_endpoint", "token_endpoint", "jwks_uri"} {
		for name, address := range addresses {
			t.Run(member+", "+name, func(t *testing.T) {
				t.Parallel()

				rewrite := &rewriting{path: string(fakeoidc.DiscoveryEndpoint)}
				f := newFixture(t, withTransportAround(func(next http.RoundTripper) http.RoundTripper {
					rewrite.next = next

					return rewrite
				}))
				rewrite.change = naming(member, address(f.fake.Issuer()))

				req, authURL, err := f.tryStart(t.Context(), t)
				if !errors.Is(err, oidc.ErrUnsafeEndpoint) || !errors.Is(err, oidc.ErrProviderUnavailable) {
					t.Fatalf("AuthorizationURL error = %v, want ErrUnsafeEndpoint", err)
				}

				if authURL != "" {
					t.Errorf("AuthorizationURL = %q, want none", authURL)
				}

				_, err = f.exchange(t, req, callback{code: "made-up-code", state: req.State})
				if !errors.Is(err, oidc.ErrUnsafeEndpoint) {
					t.Fatalf("Exchange error = %v, want ErrUnsafeEndpoint", err)
				}

				for _, endpoint := range []fakeoidc.Endpoint{fakeoidc.TokenEndpoint, fakeoidc.JWKSEndpoint} {
					if n := f.fake.Requests(endpoint); n != 0 {
						t.Errorf("%s requested %d times, want 0", endpoint, n)
					}
				}

				if n := received.Load(); n != 0 {
					t.Errorf("the plain HTTP server received %d requests, want none", n)
				}
			})
		}
	}
}

// go-oidc's failures have no type, so one that is not known is not guessed at.
func TestAnUnknownFailureToVerifyIsOnlyAnInvalidToken(t *testing.T) {
	t.Parallel()

	err := oidc.SignatureCause(errors.New(marker))
	if !errors.Is(err, oidc.ErrInvalidIDToken) || errors.Is(err, oidc.ErrBadSignature) ||
		errors.Is(err, oidc.ErrBadKeySet) {
		t.Errorf("cause = %v, want no more than ErrInvalidIDToken", err)
	}
}

// redirecting is a transport that answers the requests for one path with a redirect, the first times times.
type redirecting struct {
	path, target  string
	status, times int
	sent          atomic.Int32
	next          http.RoundTripper
}

func (r *redirecting) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path != r.path || int(r.sent.Load()) >= r.times {
		return r.next.RoundTrip(req) //nolint:wrapcheck // The test passes the request on as it is.
	}

	r.sent.Add(1)

	return &http.Response{
		StatusCode: r.status, Header: http.Header{"Location": {r.target}}, Body: http.NoBody, Request: req,
	}, nil
}

// redirected is a fixture whose requests for path are redirected.
func redirected(t *testing.T, redirect *redirecting) *fixture {
	t.Helper()

	return newFixture(t, withTransportAround(func(next http.RoundTripper) http.RoundTripper {
		redirect.next = next

		return redirect
	}))
}

// A discovery document or a key set read over plain HTTP could be anybody's, so a redirect may lead to an HTTPS
// address only, and nothing is asked of another one.
func TestAFetchIsNotRedirectedAwayFromHTTPS(t *testing.T) {
	t.Parallel()

	var received atomic.Int32

	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Add(1) }))
	t.Cleanup(plain.Close)

	targets := map[string]string{
		"plain HTTP":  plain.URL + "/" + marker,
		"credentials": "https://user@issuer.example.com/" + marker,
		"no host":     "https://:443/" + marker,
	}
	statuses := []int{
		http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect,
	}

	for _, path := range []fakeoidc.Endpoint{fakeoidc.DiscoveryEndpoint, fakeoidc.JWKSEndpoint} {
		for name, target := range targets {
			for _, status := range statuses {
				t.Run(fmt.Sprintf("%s, %s, %d", path, name, status), func(t *testing.T) {
					t.Parallel()

					redirect := &redirecting{path: string(path), target: target, status: status, times: 100}
					f := redirected(t, redirect)

					err := signInThrough(t, f)
					if !errors.Is(err, oidc.ErrUnsafeEndpoint) {
						t.Fatalf("error = %v, want ErrUnsafeEndpoint", err)
					}

					if n := redirect.sent.Load(); n != 1 {
						t.Errorf("%d requests were redirected, want 1: a refused redirect is not retried", n)
					}

					if n := received.Load(); n != 0 {
						t.Errorf("the plain HTTP server received %d requests, want none", n)
					}

					if strings.Contains(err.Error(), marker) || f.logs.Contains(marker) {
						t.Errorf("the redirect's target is quoted: %v\n%s", err, f.logs.String())
					}
				})
			}
		}
	}
}

func TestAFetchFollowsAFewRedirectsOnly(t *testing.T) {
	t.Parallel()

	// The number of hops a fetch follows.
	const hops = 3

	for _, path := range []fakeoidc.Endpoint{fakeoidc.DiscoveryEndpoint, fakeoidc.JWKSEndpoint} {
		for times, want := range map[int]error{hops: nil, hops + 1: oidc.ErrUnsafeEndpoint} {
			t.Run(fmt.Sprintf("%s, %d", path, times), func(t *testing.T) {
				t.Parallel()

				// A relative address leads to the same server over HTTPS.
				redirect := &redirecting{
					path:   string(path),
					target: string(path),
					status: http.StatusFound,
					times:  times,
				}
				f := redirected(t, redirect)

				if err := signInThrough(t, f); !errors.Is(err, want) {
					t.Fatalf("error = %v, want %v", err, want)
				}

				if n := int(redirect.sent.Load()); n != times {
					t.Errorf("%d requests were redirected, want %d", n, times)
				}
			})
		}
	}
}
