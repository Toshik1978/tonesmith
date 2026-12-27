package cfaccess

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/observability"
)

const (
	// KeysFreshFor is how long the keys are used before the team is asked again. Access changes its key every six weeks
	// and keeps the old one valid for seven days.
	KeysFreshFor = time.Hour
	// KeysUsableFor is how long the keys are used when the team does not answer.
	KeysUsableFor = 24 * time.Hour
	// FetchPause is the least time between two requests for the keys. Whoever reaches the service can name a key that
	// does not exist, and must not make it send a request each time.
	FetchPause = 10 * time.Second

	fetchTimeout   = 5 * time.Second
	maxKeysBytes   = 1 << 20
	keysPath       = "/cdn-cgi/access/certs"
	fetchFailedKey = "fetch"
)

// keyLookupKey is the context key of the [keyLookup] of one check.
type keyLookupKey struct{}

// keyLookup records that no key could be looked up during one check.
type keyLookup struct{ err error }

// keySet is the keys of a team: a key set of go-oidc that keeps them and limits how often it asks for them.
type keySet struct {
	url      string
	client   *http.Client
	clock    clock.Clock
	logger   *slog.Logger
	warnings *observability.LogLimiter

	// mu is held during a fetch, so that the requests that need the keys at once wait for one answer.
	mu        sync.Mutex
	keys      jose.JSONWebKeySet
	fetchedAt time.Time // zero until the keys were fetched once
	triedAt   time.Time
}

func newKeySet(issuer string, cfg Config) *keySet {
	return &keySet{
		url: issuer + keysPath,
		client: &http.Client{
			Transport: cfg.Transport,
			Timeout:   fetchTimeout,
			// The keys decide who gets in, so they come from the address of the team and from no other.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		clock: cfg.Clock, logger: cfg.Logger, warnings: observability.NewLogLimiter(cfg.Clock),
	}
}

// VerifySignature returns the payload of token when a key of the team signed it.
func (s *keySet) VerifySignature(ctx context.Context, token string) ([]byte, error) {
	signed, err := jose.ParseSignedCompact(token, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		return nil, fmt.Errorf("parsing the token: %w", err)
	}

	if len(signed.Signatures) != 1 {
		return nil, errors.New("the token does not have exactly one signature")
	}

	keys, err := s.lookUp(ctx, signed.Signatures[0].Header.KeyID)
	if err != nil {
		if lookup, ok := ctx.Value(keyLookupKey{}).(*keyLookup); ok {
			lookup.err = err
		}

		return nil, err
	}

	for i := range keys {
		if payload, verifyErr := signed.Verify(keys[i]); verifyErr == nil {
			return payload, nil
		}
	}

	return nil, errors.New("no key of the team signed the token")
}

// lookUp returns the keys named id, none when the team has no such key, or [ErrUnavailable].
func (s *keySet) lookUp(ctx context.Context, id string) ([]jose.JSONWebKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock.Now()
	old := now.Sub(s.fetchedAt) >= KeysFreshFor

	if (old || len(s.keys.Key(id)) == 0) && now.Sub(s.triedAt) >= FetchPause {
		s.triedAt = now

		keys, err := s.fetch(ctx)

		switch {
		case err == nil:
			s.keys, s.fetchedAt = keys, now
		case s.warnings.Allow(fetchFailedKey):
			s.logger.WarnContext(
				ctx,
				"fetching the keys of Cloudflare Access failed",
				slog.String("error", err.Error()),
			)
		}
	}

	if now.Sub(s.fetchedAt) >= KeysUsableFor {
		return nil, ErrUnavailable
	}

	return s.keys.Key(id), nil
}

// fetch asks the team for its keys. It is not ended with the request that needs them, because others wait for them too.
func (s *keySet) fetch(ctx context.Context) (jose.JSONWebKeySet, error) {
	request, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, s.url, http.NoBody)
	if err != nil {
		return jose.JSONWebKeySet{}, fmt.Errorf("making the request: %w", err)
	}

	response, err := s.client.Do(request)
	if err != nil {
		return jose.JSONWebKeySet{}, fmt.Errorf("sending the request: %w", err)
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return jose.JSONWebKeySet{}, fmt.Errorf("the answer has the status %d", response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxKeysBytes))
	if err != nil {
		return jose.JSONWebKeySet{}, fmt.Errorf("reading the answer: %w", err)
	}

	var keys jose.JSONWebKeySet
	if err = json.Unmarshal(body, &keys); err != nil {
		return jose.JSONWebKeySet{}, fmt.Errorf("reading the keys: %w", err)
	}

	if len(keys.Keys) == 0 {
		return jose.JSONWebKeySet{}, errors.New("the answer holds no key")
	}

	return keys, nil
}
