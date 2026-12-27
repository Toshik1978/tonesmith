// Package cfaccess checks the tokens of Cloudflare Access.
//
// Access stands in front of an application and adds a signed token to every request it lets through. [Verifier] checks
// that a token is one of the configured team, for the configured application, and still valid, and tells whose it is.
// It fetches the public keys of the team, keeps them, and asks again when they are old or a token names a new one.
package cfaccess

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

// TokenHeader is the header in which Access sends its token. The header with the plain email address that it sends as
// well proves nothing, because anybody who reaches the service past Access can write it.
const TokenHeader = "Cf-Access-Jwt-Assertion" //nolint:gosec // The name of a header, not a credential.

// organizationToken is the type of the token of a session with the whole team, which is for no application.
const organizationToken = "org"

var (
	// ErrInvalidToken is returned for a token that does not prove who sent the request: it is missing or malformed, not
	// signed by the team, expired, for another application, or of a service rather than a person.
	ErrInvalidToken = errors.New("cfaccess: invalid token")
	// ErrUnavailable is returned while the keys of the team cannot be fetched and none are kept, so that no token can
	// be checked.
	ErrUnavailable = errors.New("cfaccess: the keys of the team are not available")
)

// Identity is who a valid token is of.
type Identity struct {
	// Email is the person's address, as Access spells it.
	Email string
	// IssuedAt is when Access made the token, in UTC. Access keeps a token for a while, so a new time means that the
	// person was let in again.
	IssuedAt time.Time
}

// Config is what [New] needs.
type Config struct {
	// Team is the name of the team, one label of a host name: the service sends requests to a host named after it.
	Team string
	// Audience is the ID (AUD tag) of the application in Access.
	Audience string
	// Clock is the time tokens are checked against, and times the keys.
	Clock clock.Clock
	// Logger receives a warning when the keys cannot be fetched.
	Logger *slog.Logger
	// Transport reaches Cloudflare; nil means the default one.
	Transport http.RoundTripper
}

// Verifier checks tokens. It is safe for concurrent use.
type Verifier struct {
	tokens *gooidc.IDTokenVerifier
}

// New returns a Verifier. It sends no request until the first token is checked.
func New(cfg Config) (*Verifier, error) {
	switch {
	case cfg.Team == "" || cfg.Audience == "":
		return nil, errors.New("creating the verifier of Cloudflare Access: no team or no audience")
	case cfg.Clock == nil || cfg.Logger == nil:
		return nil, errors.New("creating the verifier of Cloudflare Access: no clock or no logger")
	}

	issuer := "https://" + cfg.Team + ".cloudflareaccess.com"

	return &Verifier{tokens: gooidc.NewVerifier(issuer, newKeySet(issuer, cfg), &gooidc.Config{
		ClientID:             cfg.Audience,
		SupportedSigningAlgs: []string{gooidc.RS256},
		Now:                  cfg.Clock.Now,
	})}, nil
}

// Verify checks token and returns whose it is. The error matches [ErrInvalidToken] or [ErrUnavailable], and holds
// nothing of the token, so that it can be logged.
func (v *Verifier) Verify(ctx context.Context, token string) (Identity, error) {
	if token == "" {
		return Identity{}, fmt.Errorf("%w: there is none", ErrInvalidToken)
	}

	// The library turns the errors of the key set into text, so the key set reports here that it has no keys.
	lookup := &keyLookup{}

	verified, err := v.tokens.Verify(context.WithValue(ctx, keyLookupKey{}, lookup), token)
	if lookup.err != nil {
		return Identity{}, lookup.err
	}

	// The texts of the library quote the claims that do not fit, so they are not passed on.
	if _, expired := errors.AsType[*gooidc.TokenExpiredError](err); expired {
		return Identity{}, fmt.Errorf("%w: it has expired", ErrInvalidToken)
	}

	if err != nil {
		return Identity{}, fmt.Errorf("%w: it is not signed by the team, not for the configured application, "+
			"or not valid yet", ErrInvalidToken)
	}

	var claims struct {
		Email    string `json:"email"`
		Type     string `json:"type"`
		IssuedAt int64  `json:"iat"`
	}

	if err = verified.Claims(&claims); err != nil {
		return Identity{}, fmt.Errorf("%w: its claims are not of the expected types", ErrInvalidToken)
	}

	switch {
	case claims.Type == organizationToken:
		return Identity{}, fmt.Errorf("%w: it is of the team, not of the application", ErrInvalidToken)
	case claims.Email == "":
		return Identity{}, fmt.Errorf("%w: it names no person", ErrInvalidToken)
	case claims.IssuedAt <= 0:
		return Identity{}, fmt.Errorf("%w: it has no time of issue", ErrInvalidToken)
	}

	return Identity{Email: claims.Email, IssuedAt: time.Unix(claims.IssuedAt, 0).UTC()}, nil
}
