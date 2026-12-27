package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/httpapi"
)

// The handler resolves the client's address of every request and hands it on in the request's context, where an
// operation finds it. The readiness check is what sees that context here.
func TestRequestsCarryTheClientAddress(t *testing.T) {
	t.Parallel()

	var got netip.Addr

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
		opts.Readiness = readinessFunc(func(ctx context.Context) error {
			got, _ = httpapi.ClientAddr(ctx)

			return nil
		})
	})

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz/ready", http.NoBody)
	req.RemoteAddr = "10.0.0.1:4321"
	req.Header.Set("X-Forwarded-For", "198.51.100.9")
	h.handler.ServeHTTP(httptest.NewRecorder(), req)

	if want := netip.MustParseAddr("198.51.100.9"); got != want {
		t.Errorf("client address in the request context = %v, want %v", got, want)
	}
}
