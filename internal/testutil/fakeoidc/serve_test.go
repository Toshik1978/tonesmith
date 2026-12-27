package fakeoidc_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

func serve(t *testing.T) (*fakeoidc.Provider, []byte) {
	t.Helper()

	served, err := fakeoidc.Serve(clock.NewFakeClock(startedAt()))
	if err != nil {
		t.Fatalf("Serve: %v", err)
	}

	t.Cleanup(served.Close)

	return served.Provider, served.Certificate
}

// discover asks the provider for its discovery document with a client that trusts the certificates in roots only; nil
// means those of the system.
func discover(t *testing.T, issuer string, roots *x509.CertPool) (int, error) {
	t.Helper()

	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
	}}

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		issuer+string(fakeoidc.DiscoveryEndpoint), http.NoBody)
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, err //nolint:wrapcheck // the test reads it as it is
	}
	defer resp.Body.Close()

	return resp.StatusCode, nil
}

func pool(t *testing.T, certificate []byte) *x509.CertPool {
	t.Helper()

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) {
		t.Fatal("no certificate in what Serve returned")
	}

	return roots
}

func TestAProviderServedOutsideATestIsTrustedByItsOwnCertificateOnly(t *testing.T) {
	t.Parallel()

	first, firstCertificate := serve(t)
	_, secondCertificate := serve(t)

	issuer, err := url.Parse(first.Issuer())
	if err != nil {
		t.Fatalf("parsing the issuer: %v", err)
	}

	if ip := net.ParseIP(issuer.Hostname()); issuer.Scheme != "https" || ip == nil || !ip.IsLoopback() {
		t.Errorf("issuer %q is not an HTTPS address on loopback", first.Issuer())
	}

	status, err := discover(t, first.Issuer(), pool(t, firstCertificate))
	if err != nil || status != http.StatusOK {
		t.Errorf("discovery with the certificate: status %d, error %v", status, err)
	}

	if _, err := discover(t, first.Issuer(), nil); err == nil {
		t.Error("a client that trusts the system's roots only accepted the certificate")
	}

	if bytes.Equal(firstCertificate, secondCertificate) {
		t.Error("two providers share a certificate, so trusting one trusts the other")
	}
}

// control sends one request to the control handler of p and returns the status of the answer.
func control(t *testing.T, p *fakeoidc.Provider, method, path, body string) int {
	t.Helper()

	recorder := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	p.Control().ServeHTTP(recorder, req)

	return recorder.Code
}

func TestTheControlHandlerChoosesWhoSignsIn(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)

	status := control(t, p, http.MethodPut, "/user",
		`{"subject":"grace-1","email":"grace@example.com","name":"Grace"}`)
	if status != http.StatusNoContent {
		t.Fatalf("status %d", status)
	}

	claims := claimsOf(t, idToken(t, p))
	if claims["sub"] != "grace-1" || claims["email"] != "grace@example.com" {
		t.Errorf("claims = %v", claims)
	}
}

func TestTheControlHandlerMakesAnEndpointFail(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)

	if status := control(t, p, http.MethodPost, "/fail", `{"endpoint":"/jwks","times":1}`); status !=
		http.StatusNoContent {
		t.Fatalf("status %d", status)
	}

	if got := get(t, p, p.Issuer()+string(fakeoidc.JWKSEndpoint)).status; got != http.StatusServiceUnavailable {
		t.Errorf("first request: status %d, want 503", got)
	}

	if got := get(t, p, p.Issuer()+string(fakeoidc.JWKSEndpoint)).status; got != http.StatusOK {
		t.Errorf("second request: status %d, want 200", got)
	}
}

func TestTheControlHandlerRefusesWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()

	p, _ := newProvider(t)

	for name, request := range map[string]struct{ method, path, body string }{
		"a user without a subject": {http.MethodPut, "/user", `{"email":"grace@example.com"}`},
		"an unknown field":         {http.MethodPut, "/user", `{"subject":"a","admin":true}`},
		"a malformed body":         {http.MethodPut, "/user", `{`},
		"an unknown endpoint":      {http.MethodPost, "/fail", `{"endpoint":"/nowhere","times":1}`},
		"no failure at all":        {http.MethodPost, "/fail", `{"endpoint":"/token","times":0}`},
	} {
		if status := control(t, p, request.method, request.path, request.body); status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, status)
		}
	}
}
