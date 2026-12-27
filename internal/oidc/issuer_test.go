package oidc_test

import (
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/oidc"
)

// A discovery and an issuer are refused before anything is sent: whoever is on the way to a plain HTTP issuer writes
// the discovery document.
func TestAnIssuerThatIsNotPlainHTTPSIsRefused(t *testing.T) {
	t.Parallel()

	var received atomic.Int32

	count := func(next http.RoundTripper) http.RoundTripper {
		return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			received.Add(1)

			return next.RoundTrip(req)
		})
	}

	for name, issuer := range map[string]string{
		"plain HTTP":  "http://127.0.0.1:1",
		"relative":    "issuer.example.com",
		"no host":     "https:///issuer",
		"credentials": "https://user@issuer.example.com",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, withTransportAround(count))
			f.provider.Issuer = issuer

			req, _, err := f.tryStart(t.Context(), t)
			if !errors.Is(err, oidc.ErrUnsafeEndpoint) {
				t.Fatalf("AuthorizationURL error = %v, want ErrUnsafeEndpoint", err)
			}

			_, err = f.exchange(t, req, callback{code: "made-up-code", state: req.State})
			if !errors.Is(err, oidc.ErrUnsafeEndpoint) {
				t.Fatalf("Exchange error = %v, want ErrUnsafeEndpoint", err)
			}

			if n := received.Load(); n != 0 {
				t.Errorf("%d requests were sent, want none", n)
			}
		})
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
