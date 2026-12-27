// Package oidc is ToneSmith's sign-in through OpenID Connect providers.
//
// The domain talks to identity providers only through [IdentityVerifier]: it builds the authorization URL of a
// sign-in and exchanges the code the provider sends back for a verified [Identity]. [Verifier] is the adapter on
// coreos/go-oidc and x/oauth2: the authorization code flow with PKCE (S256), state and nonce checks, discovery
// cached for a TTL and a failed one remembered for a few seconds, a timeout on every call, and bounded retries with
// exponential backoff for discovery and key set fetches, but never for the single-use token exchange. No go-oidc or
// oauth2 type leaves the files of the adapter.
//
// A provider writes what it answers, and a browser what it brings back, so neither is quoted. Every failure is one of
// the causes declared here, and its message names at most the configured issuer. The errors of the libraries are
// judged and dropped, never wrapped: they quote answers, claims and addresses.
package oidc

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

const (
	scopeOpenID = "openid"

	// clockLeeway is how far the clock of a provider may be ahead when a token says when it was made and from when it
	// is valid.
	clockLeeway = 5 * time.Minute
	// maxSignInAge is how old a sign-in at the provider may be before it has the user sign in there again. It is not
	// zero, because some providers take that for no limit, and others would ask again when the user comes back from
	// signing in.
	maxSignInAge = time.Minute

	// Google names its issuer without the scheme in some ID tokens.
	googleIssuer         = "https://accounts.google.com"
	googleIssuerNoScheme = "accounts.google.com"
)

// The four classes of failure: what became of the sign-in. Every error of [IdentityVerifier.Exchange] about the
// provider or the callback matches one of them.
var (
	// ErrProviderUnavailable means that the provider did not give what a sign-in needs.
	ErrProviderUnavailable = errors.New("oidc: identity provider unavailable")
	// ErrStateMismatch is returned when the state a callback carries is not the state of the sign-in it claims to
	// finish. The code is not redeemed.
	ErrStateMismatch = errors.New("oidc: state mismatch")
	// ErrCodeRejected means that the callback carries no code or the provider refuses to redeem it.
	ErrCodeRejected = errors.New("oidc: authorization code rejected")
	// ErrInvalidIDToken means that the provider's answer proves no identity.
	ErrInvalidIDToken = errors.New("oidc: invalid ID token")
)

// The causes within the classes, for the operator: each also matches its class.
var (
	// ErrProviderUnreachable is a request that got no answer: no connection, or none in time.
	ErrProviderUnreachable = fmt.Errorf("%w: no answer in time", ErrProviderUnavailable)
	// ErrProviderStatus is an answer with an error status.
	ErrProviderStatus = fmt.Errorf("%w: it answered with an error status", ErrProviderUnavailable)
	// ErrTokenEndpointRedirected is returned when the provider answers the exchange of a code with a redirect. It is
	// not followed: it could take the client secret and the code to another host, or to plain HTTP.
	ErrTokenEndpointRedirected = fmt.Errorf("%w: the token endpoint redirects", ErrProviderUnavailable)
	// ErrBadDiscovery is a discovery document that cannot be read or lacks an endpoint or the key set.
	ErrBadDiscovery = fmt.Errorf("%w: unusable discovery document", ErrProviderUnavailable)
	// ErrIssuerMismatch is a discovery document of another issuer than the configured one.
	ErrIssuerMismatch = fmt.Errorf("%w: discovery names another issuer", ErrProviderUnavailable)
	// ErrUnsafeEndpoint is an address that discovery names, or that a fetch is redirected to, which is not absolute
	// HTTPS with a host or which carries credentials; so is a fetch that is redirected too often.
	ErrUnsafeEndpoint = fmt.Errorf("%w: an address that is not plain HTTPS", ErrProviderUnavailable)
	// ErrBadKeySet is a key set that cannot be read.
	ErrBadKeySet = fmt.Errorf("%w: unusable key set", ErrProviderUnavailable)
	// ErrBadTokenResponse is a successful answer of the token endpoint that cannot be read.
	ErrBadTokenResponse = fmt.Errorf("%w: unusable token response", ErrProviderUnavailable)

	// ErrClientRejected is the token endpoint refusing the client ID or secret.
	ErrClientRejected = fmt.Errorf("%w: client credentials refused", ErrCodeRejected)

	// ErrNoIDToken is a token response without an ID token.
	ErrNoIDToken = fmt.Errorf("%w: none in the response", ErrInvalidIDToken)
	// ErrMalformedToken is a token, or a claim in it, that cannot be read, or that lacks the time it was made at.
	ErrMalformedToken = fmt.Errorf("%w: malformed", ErrInvalidIDToken)
	// ErrUnsupportedAlgorithm is a token signed with an algorithm that is not accepted: "none", one with a shared
	// key, or one that discovery does not advertise.
	ErrUnsupportedAlgorithm = fmt.Errorf("%w: signing algorithm not accepted", ErrInvalidIDToken)
	// ErrBadSignature is a signature that no key of the provider verifies.
	ErrBadSignature = fmt.Errorf("%w: bad signature", ErrInvalidIDToken)
	// ErrWrongIssuer is a token of another issuer.
	ErrWrongIssuer = fmt.Errorf("%w: wrong issuer", ErrInvalidIDToken)
	// ErrWrongAudience is a token that is not meant for this client, by its audience or its authorized party.
	ErrWrongAudience = fmt.Errorf("%w: wrong audience", ErrInvalidIDToken)
	// ErrTokenExpired is a token past its expiry, or without one.
	ErrTokenExpired = fmt.Errorf("%w: expired", ErrInvalidIDToken)
	// ErrTokenNotYetValid is a token from before its time: made, or valid, only later.
	ErrTokenNotYetValid = fmt.Errorf("%w: not yet valid", ErrInvalidIDToken)
	// ErrWrongNonce is a token that was not made for this sign-in.
	ErrWrongNonce = fmt.Errorf("%w: wrong nonce", ErrInvalidIDToken)
	// ErrNoSubject is a token that does not say who signed in.
	ErrNoSubject = fmt.Errorf("%w: no subject", ErrInvalidIDToken)
)

// redacted stands for a secret wherever one of this package's types is printed, logged or marshalled.
const redacted = "[redacted]"

// Provider is the configuration of one identity provider as the verifier needs it.
type Provider struct {
	// Issuer is the provider's issuer URL; discovery must report exactly this issuer.
	Issuer string
	// ClientID is ToneSmith's client ID at the provider, and the audience its ID tokens must carry.
	ClientID string
	// ClientSecret authenticates ClientID at the token endpoint.
	ClientSecret string
	// Scopes are requested at sign-in; openid is added when missing.
	Scopes []string
	// RedirectURL is where the provider sends the browser back to.
	RedirectURL string
	// AskAgain requests discovery even when it failed a moment ago.
	AskAgain bool
}

// String shows the issuer and the client ID, and hides the secret.
func (p Provider) String() string {
	return "oidc.Provider{Issuer:" + p.Issuer + " ClientID:" + p.ClientID + " ClientSecret:" + redacted + "}"
}

// GoString is [Provider.String].
func (p Provider) GoString() string { return p.String() }

// MarshalText is [Provider.String].
func (p Provider) MarshalText() ([]byte, error) { return []byte(p.String()), nil }

// LogValue is [Provider.String].
func (p Provider) LogValue() slog.Value { return slog.StringValue(p.String()) }

// AuthRequest is the secret material of one sign-in, to be kept on the server between the authorization URL and the
// callback.
type AuthRequest struct {
	// State identifies the sign-in; the provider echoes it back in the callback.
	State string
	// Nonce binds the ID token to this sign-in.
	Nonce string
	// PKCEVerifier is the PKCE code verifier; only its S256 challenge goes into the authorization URL.
	PKCEVerifier string
}

// Identity is a verified external identity. Issuer and Subject identify it; Email and Name are empty when the
// provider does not send them, and are for display only, never for matching.
type Identity struct {
	Issuer  string
	Subject string
	Email   string
	Name    string
	// AuthenticatedAt is when the user proved to the provider who they are, or now when it does not say.
	AuthenticatedAt time.Time
}

// NewAuthRequest makes the secrets of a new sign-in that is identified by state: a nonce and a PKCE verifier, each
// 32 bytes from random encoded as base64url.
func NewAuthRequest(random clock.Random, state string) (AuthRequest, error) {
	if state == "" {
		return AuthRequest{}, errors.New("oidc: empty state")
	}

	nonce, err := clock.NewToken(random)
	if err != nil {
		return AuthRequest{}, fmt.Errorf("making the nonce: %w", err)
	}

	verifier, err := clock.NewToken(random)
	if err != nil {
		return AuthRequest{}, fmt.Errorf("making the PKCE verifier: %w", err)
	}

	return AuthRequest{State: state, Nonce: nonce, PKCEVerifier: verifier}, nil
}

// String returns a placeholder: all of the request is secret.
func (AuthRequest) String() string { return redacted }

// GoString returns a placeholder instead of the request.
func (AuthRequest) GoString() string { return redacted }

// MarshalText returns a placeholder instead of the request.
func (AuthRequest) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// LogValue returns a placeholder instead of the request.
func (AuthRequest) LogValue() slog.Value { return slog.StringValue(redacted) }

// IdentityVerifier is the domain's port to OpenID Connect providers.
type IdentityVerifier interface {
	// AuthorizationURL returns the URL that starts sign-in at the provider for req.
	AuthorizationURL(ctx context.Context, p Provider, req AuthRequest) (string, error)
	// Exchange finishes the sign-in req started with the code and state the provider sent to the redirect URL:
	// it checks the state against req, redeems the code with req's PKCE verifier, and returns the identity the ID
	// token proves once its signature, issuer, audience, expiry and req's nonce check out.
	Exchange(ctx context.Context, p Provider, req AuthRequest, code, state string) (Identity, error)
}

// AuthorizationURL returns the provider's authorization URL for an authorization code request with req's state,
// nonce and the S256 challenge of its PKCE verifier. It asks for a fresh sign-in at the provider, see [maxSignInAge].
func (v *Verifier) AuthorizationURL(ctx context.Context, p Provider, req AuthRequest) (string, error) {
	if err := req.validate(); err != nil {
		return "", err
	}

	d, err := v.discover(ctx, p)
	if err != nil {
		return "", providerError(p, err)
	}

	return oauthConfig(p, d).AuthCodeURL(
		req.State,
		oauth2.S256ChallengeOption(req.PKCEVerifier),
		gooidc.Nonce(req.Nonce),
		oauth2.SetAuthURLParam("max_age", strconv.Itoa(int(maxSignInAge.Seconds()))),
	), nil
}

// Exchange finishes a sign-in; see [IdentityVerifier.Exchange]. The code is redeemed with a single request: a
// code is single use, so a failed exchange is never retried.
func (v *Verifier) Exchange(ctx context.Context, p Provider, req AuthRequest, code, state string) (Identity, error) {
	if err := req.validate(); err != nil {
		return Identity{}, err
	}

	if subtle.ConstantTimeCompare([]byte(state), []byte(req.State)) != 1 {
		return Identity{}, providerError(p, ErrStateMismatch)
	}

	if code == "" {
		return Identity{}, providerError(p, ErrCodeRejected)
	}

	identity, err := v.exchange(ctx, p, req, code)
	if err != nil {
		return Identity{}, providerError(p, err)
	}

	return identity, nil
}

func (v *Verifier) exchange(ctx context.Context, p Provider, req AuthRequest, code string) (Identity, error) {
	d, err := v.discover(ctx, p)
	if err != nil {
		return Identity{}, err
	}

	rawIDToken, err := v.redeem(ctx, p, d, req, code)
	if err != nil {
		return Identity{}, err
	}

	return v.verifyIDToken(ctx, p, d, rawIDToken, req.Nonce)
}

// redeem exchanges code at the token endpoint and returns the raw ID token of the answer.
func (v *Verifier) redeem(ctx context.Context, p Provider, d *discovery, req AuthRequest, code string) (string, error) {
	token, err := oauthConfig(p, d).Exchange(
		context.WithValue(ctx, oauth2.HTTPClient, v.exchangeClient),
		code,
		oauth2.VerifierOption(req.PKCEVerifier),
	)
	if err != nil {
		if ctx.Err() != nil {
			return "", gaveUp(ctx)
		}

		return "", exchangeCause(err)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return "", ErrNoIDToken
	}

	return rawIDToken, nil
}

// exchangeCause says why a code exchange failed, from the status of the answer alone.
func exchangeCause(err error) error {
	if retrieveErr, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		switch status := retrieveErr.Response.StatusCode; {
		case status >= http.StatusInternalServerError, status == http.StatusTooManyRequests:
			return ErrProviderStatus
		case status == http.StatusUnauthorized:
			return ErrClientRejected
		case status >= http.StatusMultipleChoices && status < http.StatusBadRequest:
			return ErrTokenEndpointRedirected
		default:
			return ErrCodeRejected
		}
	}

	// The HTTP client reports a request that got no answer as a url.Error.
	if _, ok := errors.AsType[*url.Error](err); ok {
		return ErrProviderUnreachable
	}

	return ErrBadTokenResponse
}

// verifyIDToken checks the signature of an ID token, and then what it claims. go-oidc checks the signature and reads
// the claims; the claims are judged here, so that each failure has its own cause. The identity has the issuer of p, as
// it is configured: one identity must not have two issuers.
func (v *Verifier) verifyIDToken(
	ctx context.Context,
	p Provider,
	d *discovery,
	rawIDToken, nonce string,
) (Identity, error) {
	if err := checkForm(rawIDToken, d.algs); err != nil {
		return Identity{}, err
	}

	signed := &signatureCheck{}
	tokenVerifier := gooidc.NewVerifier(p.Issuer, d.keys, &gooidc.Config{
		SupportedSigningAlgs: d.algs,
		SkipIssuerCheck:      true,
		SkipClientIDCheck:    true,
		SkipExpiryCheck:      true,
	})

	// go-oidc flattens the key set's errors into text, so the key set reports its cause through the context.
	idToken, err := tokenVerifier.Verify(context.WithValue(ctx, signatureCheckKey{}, signed), rawIDToken)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return Identity{}, gaveUp(ctx)
		case signed.cause != nil:
			return Identity{}, signed.cause
		default:
			return Identity{}, ErrMalformedToken
		}
	}

	return v.identity(p, idToken, nonce)
}

// identity judges the claims of a token whose signature is verified, and returns who it proves.
func (v *Verifier) identity(p Provider, idToken *gooidc.IDToken, nonce string) (Identity, error) {
	var claims struct {
		Email     string   `json:"email"`
		Name      string   `json:"name"`
		IssuedAt  *float64 `json:"iat"`
		NotBefore *float64 `json:"nbf"`
		// AuthTime is when the user signed in at the provider; nil when the token does not say.
		AuthTime *float64 `json:"auth_time"`
		// AuthorizedParty is the client the token was issued to; nil when the token does not say.
		AuthorizedParty *string `json:"azp"`
	}

	if err := idToken.Claims(&claims); err != nil {
		return Identity{}, ErrMalformedToken
	}

	switch {
	case !sameIssuer(p.Issuer, idToken.Issuer):
		return Identity{}, ErrWrongIssuer
	case !meantFor(p.ClientID, idToken.Audience, claims.AuthorizedParty):
		return Identity{}, ErrWrongAudience
	case subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1:
		return Identity{}, ErrWrongNonce
	case idToken.Subject == "":
		return Identity{}, ErrNoSubject
	}

	if err := checkTimes(v.clock.Now(), idToken.Expiry, claims.IssuedAt, claims.NotBefore); err != nil {
		return Identity{}, err
	}

	return Identity{
		Issuer: p.Issuer, Subject: idToken.Subject, Email: claims.Email, Name: claims.Name,
		AuthenticatedAt: authenticatedAt(v.clock.Now(), claims.AuthTime),
	}, nil
}

// authenticatedAt returns the time that authTime names, in seconds since 1970, or now when it names none or a later
// one. The numbers are compared before the conversion, which a time too far off would overflow.
func authenticatedAt(now time.Time, authTime *float64) time.Time {
	if authTime == nil || *authTime >= float64(now.Unix()) {
		return now
	}

	return time.Unix(int64(max(*authTime, 0)), 0)
}

// checkTimes judges the times a token names: its expiry, and when it was issued and becomes valid, both in seconds
// since 1970. They are compared as numbers: a time too far off for an integer must not wrap round into the past.
func checkTimes(now, expiry time.Time, issuedAt, notBefore *float64) error {
	latest := float64(now.Add(clockLeeway).Unix())

	switch {
	case expiry.Before(now):
		return ErrTokenExpired
	case issuedAt == nil:
		return ErrMalformedToken
	case *issuedAt > latest || notBefore != nil && *notBefore > latest:
		return ErrTokenNotYetValid
	default:
		return nil
	}
}

// checkForm refuses a token that is no signed token, or is signed with an algorithm outside algs, before any key is
// looked up.
func checkForm(rawIDToken string, algs []string) error {
	accepted := make([]jose.SignatureAlgorithm, len(algs))
	for i, alg := range algs {
		accepted[i] = jose.SignatureAlgorithm(alg)
	}

	_, err := jose.ParseSignedCompact(rawIDToken, accepted)

	switch _, unexpected := errors.AsType[*jose.ErrUnexpectedSignatureAlgorithm](err); {
	case unexpected:
		return ErrUnsupportedAlgorithm
	case err != nil:
		return ErrMalformedToken
	default:
		return nil
	}
}

// meantFor reports whether a token is meant for clientID: it names it as an audience, and as the authorized party when
// it has one. A token with other audiences besides must have one.
func meantFor(clientID string, audience []string, authorizedParty *string) bool {
	if !slices.Contains(audience, clientID) {
		return false
	}

	if authorizedParty == nil {
		return len(audience) == 1
	}

	return *authorizedParty == clientID
}

func sameIssuer(configured, claimed string) bool {
	return claimed == configured || (configured == googleIssuer && claimed == googleIssuerNoScheme)
}

func (req AuthRequest) validate() error {
	if req.State == "" || req.Nonce == "" || req.PKCEVerifier == "" {
		return errors.New("oidc: incomplete auth request")
	}

	return nil
}

// providerError names the provider of a failure by its configured issuer. cause is one of this package's, or what
// ended the caller's context.
func providerError(p Provider, cause error) error {
	return fmt.Errorf("provider %s: %w", p.Issuer, cause)
}

// gaveUp is the failure of a request that ended because the caller did.
func gaveUp(ctx context.Context) error {
	return fmt.Errorf("%w: %w", ErrProviderUnreachable, ctx.Err())
}

// oauthConfig is the OAuth 2.0 client configuration of p at its discovered endpoints.
func oauthConfig(p Provider, d *discovery) *oauth2.Config {
	scopes := p.Scopes
	if !slices.Contains(scopes, scopeOpenID) {
		scopes = append([]string{scopeOpenID}, scopes...)
	}

	return &oauth2.Config{
		ClientID:     p.ClientID,
		ClientSecret: p.ClientSecret,
		Endpoint:     d.endpoint,
		RedirectURL:  p.RedirectURL,
		Scopes:       scopes,
	}
}
