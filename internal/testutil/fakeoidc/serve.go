package fakeoidc

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

// The most bytes a request to the control handler may have.
const maxControlRequest = 4096

// Served is a provider with a life of its own, for a program: the service under test is another process, which cannot
// be handed an HTTP client and has to be told a certificate to trust.
type Served struct {
	*Provider

	// Certificate is the certificate to trust, in PEM.
	Certificate []byte
}

// Serve starts a provider that lives until it is closed. It listens on loopback with a certificate made for this start
// alone, so that whoever trusts it trusts no other provider and nobody else holds its key.
//
// Nothing of it is registered with a leak audit: there is none outside a test.
func Serve(clk clock.Clock) (*Served, error) {
	key, err := sharedKey()
	if err != nil {
		return nil, fmt.Errorf("generating the signing key: %w", err)
	}

	served, certificate, err := newCertificate()
	if err != nil {
		return nil, err
	}

	p := newProvider(clk, key)
	server := httptest.NewUnstartedServer(p.routes())
	server.TLS = &tls.Config{Certificates: []tls.Certificate{served}, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	p.server, p.issuer = server, server.URL

	return &Served{Provider: p, Certificate: certificate}, nil
}

// Close stops the provider; a request that it delays gets no answer.
func (s *Served) Close() {
	close(s.ended)
	s.server.Close()
}

// newCertificate makes a self-signed certificate for the loopback address, and returns it for a server and in PEM for
// whoever is to trust it. Its validity is fixed, so that it does not depend on the clock of the provider, which a test
// may set to any time.
func newCertificate() (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("generating the certificate's key: %w", err)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("choosing the certificate's serial number: %w", err)
	}

	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "ToneSmith test provider"},
		NotBefore:             time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:              time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC),
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("making the certificate: %w", err)
	}

	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

// Control serves what a test in another process tells the provider: who signs in from now on (PUT /user, with subject,
// email and name), and which of its endpoints fails next (POST /fail, with the endpoint's path and times). It has no
// authentication, so it belongs on a loopback listener of its own, never on the provider's.
func (p *Provider) Control() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /user", p.controlUser)
	mux.HandleFunc("POST /fail", p.controlFailure)

	return mux
}

func (p *Provider) controlUser(w http.ResponseWriter, r *http.Request) {
	var user struct {
		Subject string `json:"subject"`
		Email   string `json:"email"`
		Name    string `json:"name"`
	}

	if !readControl(w, r, &user) {
		return
	}

	if user.Subject == "" {
		http.Error(w, "a user needs a subject", http.StatusBadRequest)

		return
	}

	p.SetUser(User{Subject: user.Subject, Email: user.Email, Name: user.Name})
	w.WriteHeader(http.StatusNoContent)
}

func (p *Provider) controlFailure(w http.ResponseWriter, r *http.Request) {
	var failing struct {
		Endpoint Endpoint `json:"endpoint"`
		Times    int      `json:"times"`
	}

	if !readControl(w, r, &failing) {
		return
	}

	switch failing.Endpoint {
	case DiscoveryEndpoint, JWKSEndpoint, AuthorizationEndpoint, TokenEndpoint:
	default:
		http.Error(w, "unknown endpoint", http.StatusBadRequest)

		return
	}

	if failing.Times < 1 {
		http.Error(w, "times must be at least 1", http.StatusBadRequest)

		return
	}

	p.FailNext(failing.Endpoint, failing.Times)
	w.WriteHeader(http.StatusNoContent)
}

// readControl reads the JSON body of a control request into into, and answers a body it cannot read with 400.
func readControl(w http.ResponseWriter, r *http.Request, into any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxControlRequest))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(into); err != nil {
		http.Error(w, "malformed request", http.StatusBadRequest)

		return false
	}

	return true
}
