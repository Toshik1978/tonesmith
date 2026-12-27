package oidc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/observability"
)

const (
	// DefaultRequestTimeout bounds each request to a provider when Config.RequestTimeout is zero.
	DefaultRequestTimeout = 10 * time.Second
	// DefaultDiscoveryTTL is how long a provider's discovery document is reused when Config.DiscoveryTTL is zero.
	DefaultDiscoveryTTL = time.Hour
	// DiscoveryFailureMemory is how long a failed discovery answers the sign-ins that follow. Anybody can start one,
	// so while a provider is down they must not each send it requests. It is short, because a provider that is back
	// is found again only after it.
	DiscoveryFailureMemory = 5 * time.Second
	// DefaultFetchAttempts is how often a discovery or key set fetch is tried when Config.FetchAttempts is zero.
	DefaultFetchAttempts = 3
	// DefaultRetryBaseDelay is the wait before the first retry when Config.RetryBaseDelay is zero; it doubles
	// with every further retry.
	DefaultRetryBaseDelay = 250 * time.Millisecond
	// DefaultRetryMaxDelay caps the wait between retries when Config.RetryMaxDelay is zero.
	DefaultRetryMaxDelay = 4 * time.Second

	// maxDocumentSize bounds an answer of a provider, so that a provider that sends without end costs its
	// own sign-ins and not the memory of the service.
	maxDocumentSize = 1 << 20

	// maxRedirects is how many redirects the fetch of a discovery document or a key set follows.
	maxRedirects = 3

	discoveryDocument = "discovery"
	keySetDocument    = "key set"
)

// Config is what [NewVerifier] needs.
type Config struct {
	// Logger receives a warning for a retried provider request, the same one at most once a minute
	// ([observability.LogLimiter]).
	Logger *slog.Logger
	// Clock times the discovery cache and the limit of the warnings, and is the time ID tokens are checked against.
	Clock clock.Clock
	// HTTPClient is the client whose transport reaches the providers; nil means a default client. Its Timeout is
	// ignored in favour of RequestTimeout, and its CheckRedirect is asked about the redirects of discovery and key sets
	// that the verifier would follow. The exchange of a code never follows one.
	HTTPClient *http.Client
	// RequestTimeout bounds each request to a provider, each attempt of a retried one on its own; zero means
	// DefaultRequestTimeout.
	RequestTimeout time.Duration
	// DiscoveryTTL is how long a discovery document is reused; zero means DefaultDiscoveryTTL.
	DiscoveryTTL time.Duration
	// FetchAttempts is how often a discovery or key set fetch is tried in all; zero means DefaultFetchAttempts.
	FetchAttempts int
	// RetryBaseDelay is the wait before the first retry, doubled for each further one; zero means
	// DefaultRetryBaseDelay.
	RetryBaseDelay time.Duration
	// RetryMaxDelay caps the wait between retries; zero means DefaultRetryMaxDelay.
	RetryMaxDelay time.Duration
}

// Verifier is the [IdentityVerifier] on coreos/go-oidc and x/oauth2. It is safe for concurrent use.
type Verifier struct {
	clock    clock.Clock
	logger   *slog.Logger
	warnings *observability.LogLimiter
	ttl      time.Duration
	// attempt makes one try of a discovery or key set fetch.
	attempt   *http.Client
	attempts  int
	baseDelay time.Duration
	maxDelay  time.Duration
	sleep     func(context.Context, time.Duration) error
	// exchangeClient redeems codes, exactly once each, and follows no redirect.
	exchangeClient *http.Client

	mu         sync.Mutex
	discovered map[string]*discovery // by issuer
	// failures are the discoveries that failed, which answer the sign-ins for DiscoveryFailureMemory.
	failures map[string]failedDiscovery // by issuer
}

// discovery is what a provider's discovery document says, with the key set it points to.
type discovery struct {
	endpoint  oauth2.Endpoint
	keys      *keySet
	algs      []string
	fetchedAt time.Time
}

// failedDiscovery is a discovery of a provider that failed.
type failedDiscovery struct {
	at    time.Time
	cause error
}

// NewVerifier returns a verifier; it contacts no provider until it is used.
func NewVerifier(cfg Config) (*Verifier, error) {
	switch {
	case cfg.Logger == nil:
		return nil, errors.New("creating the identity verifier: no logger")
	case cfg.Clock == nil:
		return nil, errors.New("creating the identity verifier: no clock")
	}

	base := cfg.HTTPClient
	if base == nil {
		base = &http.Client{}
	}

	timeout := orDefault(cfg.RequestTimeout, DefaultRequestTimeout)

	return &Verifier{
		clock:    cfg.Clock,
		logger:   cfg.Logger,
		warnings: observability.NewLogLimiter(cfg.Clock),
		ttl:      orDefault(cfg.DiscoveryTTL, DefaultDiscoveryTTL),
		attempt: &http.Client{
			Transport:     base.Transport,
			CheckRedirect: redirectsToHTTPS(base.CheckRedirect),
			Timeout:       timeout,
		},
		attempts:  orDefault(cfg.FetchAttempts, DefaultFetchAttempts),
		baseDelay: orDefault(cfg.RetryBaseDelay, DefaultRetryBaseDelay),
		maxDelay:  orDefault(cfg.RetryMaxDelay, DefaultRetryMaxDelay),
		sleep:     sleep,
		exchangeClient: &http.Client{
			Transport: wholeAnswers{next: base.Transport}, CheckRedirect: followNoRedirect, Timeout: timeout,
		},
		discovered: make(map[string]*discovery),
		failures:   make(map[string]failedDiscovery),
	}, nil
}

// followNoRedirect makes an HTTP client return a redirect as the answer. The exchange of a code carries the client
// secret, the code and the PKCE verifier, and the client of the standard library would pass them on: the body to any
// host on 307 and 308, and the Authorization header to the same host name on any port, over plain HTTP as well. They
// are for the token endpoint that the discovery of the issuer names, and for no other address.
func followNoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// redirectsToHTTPS makes a client follow a few redirects, to HTTPS only: a discovery document or a key set read over
// plain HTTP could be anybody's. A redirect that passes is put to next as well, unless that is nil.
func redirectsToHTTPS(next func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects || !plainHTTPS(req.URL.String()) {
			return ErrUnsafeEndpoint
		}

		if next == nil {
			return nil
		}

		return next(req, via)
	}
}

// discover returns the discovery of p, from the cache while it is younger than the TTL. A failure answers the sign-ins
// of the next DiscoveryFailureMemory too, unless p.AskAgain.
func (v *Verifier) discover(ctx context.Context, p Provider) (*discovery, error) {
	// Whoever is on the way to a plain HTTP issuer writes its discovery document.
	if !plainHTTPS(p.Issuer) {
		return nil, ErrUnsafeEndpoint
	}

	if ctx.Err() != nil {
		return nil, gaveUp(ctx)
	}

	v.mu.Lock()
	cached, err := v.remembered(p)
	v.mu.Unlock()

	if cached != nil || err != nil {
		return cached, err
	}

	found, err := v.fetchDiscovery(ctx, p.Issuer)

	// A sign-in that gave up says nothing of the provider, so nothing is remembered of it.
	if err != nil && ctx.Err() != nil {
		return nil, gaveUp(ctx)
	}

	now := v.clock.Now()

	v.mu.Lock()
	defer v.mu.Unlock()

	if err != nil {
		v.rememberFailure(p.Issuer, now, err)

		return nil, err
	}

	found.fetchedAt = now
	v.discovered[p.Issuer] = found

	delete(v.failures, p.Issuer)

	return found, nil
}

// remembered returns the cached discovery of p while it is younger than the TTL, or the cause of a failure that is
// still remembered, unless p.AskAgain; it returns neither when the provider is to be asked. The caller holds v.mu.
func (v *Verifier) remembered(p Provider) (*discovery, error) {
	now := v.clock.Now()

	if cached, ok := v.discovered[p.Issuer]; ok && now.Sub(cached.fetchedAt) < v.ttl {
		return cached, nil
	}

	if failed, ok := v.failures[p.Issuer]; ok && !p.AskAgain && now.Sub(failed.at) < DiscoveryFailureMemory {
		return nil, failed.cause
	}

	return nil, nil //nolint:nilnil // neither an answer nor a failure: the provider is to be asked
}

// rememberFailure keeps cause as the answer for issuer, and forgets the failures that are over. The caller holds v.mu.
func (v *Verifier) rememberFailure(issuer string, now time.Time, cause error) {
	for key, failed := range v.failures {
		if now.Sub(failed.at) >= DiscoveryFailureMemory {
			delete(v.failures, key)
		}
	}

	v.failures[issuer] = failedDiscovery{at: now, cause: cause}
}

// fetchDiscovery requests and reads the discovery document of issuer. Its error is a cause of this package.
func (v *Verifier) fetchDiscovery(ctx context.Context, issuer string) (*discovery, error) {
	provider, err := gooidc.NewProvider(gooidc.ClientContext(ctx, v.fetchClient(issuer, discoveryDocument)), issuer)
	if err != nil {
		if _, ok := errors.AsType[*gooidc.IssuerMismatchError](err); ok {
			return nil, ErrIssuerMismatch
		}

		return nil, fetchCause(err, ErrBadDiscovery)
	}

	var meta struct {
		JWKSURL     string   `json:"jwks_uri"`
		Algs        []string `json:"id_token_signing_alg_values_supported"`
		AuthMethods []string `json:"token_endpoint_auth_methods_supported"`
	}

	if err := provider.Claims(&meta); err != nil {
		return nil, ErrBadDiscovery
	}

	endpoint := provider.Endpoint()
	if meta.JWKSURL == "" || endpoint.AuthURL == "" || endpoint.TokenURL == "" {
		return nil, ErrBadDiscovery
	}

	for _, address := range []string{endpoint.AuthURL, endpoint.TokenURL, meta.JWKSURL} {
		if !plainHTTPS(address) {
			return nil, ErrUnsafeEndpoint
		}
	}

	endpoint.AuthStyle = authStyle(meta.AuthMethods)

	// The key set outlives this request, so its context only carries the client.
	keysContext := gooidc.ClientContext(context.Background(), v.fetchClient(issuer, keySetDocument))

	return &discovery{
		endpoint: endpoint,
		keys:     &keySet{remote: gooidc.NewRemoteKeySet(keysContext, meta.JWKSURL)},
		algs:     signingAlgs(meta.Algs),
	}, nil
}

// fetchCause is the cause of a failed fetch: that of the transport, or else unusable for an answer it delivered.
func fetchCause(err, unusable error) error {
	if cause, ok := errors.AsType[fetchError](err); ok {
		return cause.cause
	}

	// A redirect that the HTTP client gives up on never reaches the transport's judgement.
	if _, ok := errors.AsType[*url.Error](err); ok {
		return ErrProviderUnreachable
	}

	return unusable
}

// plainHTTPS reports whether address is an absolute HTTPS URL with a host and without credentials.
func plainHTTPS(address string) bool {
	parsed, err := url.Parse(address)

	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil
}

// authStyle picks how the client authenticates at the token endpoint. It is never auto-detected: detection retries
// a refused exchange with the other style, and a code must be redeemed only once. client_secret_basic is the
// default of OpenID Connect Discovery when the provider names no methods.
func authStyle(methods []string) oauth2.AuthStyle {
	if len(methods) > 0 && !slices.Contains(methods, "client_secret_basic") &&
		slices.Contains(methods, "client_secret_post") {
		return oauth2.AuthStyleInParams
	}

	return oauth2.AuthStyleInHeader
}

// signingAlgs keeps the asymmetric algorithms from those discovery advertises; with none of them left it is RS256,
// the one every provider must support. "none" and HMAC algorithms are never accepted.
func signingAlgs(advertised []string) []string {
	supported := []string{
		gooidc.RS256, gooidc.RS384, gooidc.RS512,
		gooidc.ES256, gooidc.ES384, gooidc.ES512,
		gooidc.PS256, gooidc.PS384, gooidc.PS512,
		gooidc.EdDSA,
	}

	var algs []string

	for _, alg := range advertised {
		if slices.Contains(supported, alg) {
			algs = append(algs, alg)
		}
	}

	if len(algs) == 0 {
		return []string{gooidc.RS256}
	}

	return algs
}

// keySet is go-oidc's remote key set, reporting why a signature was not verified through the [signatureCheck] in the
// context.
type keySet struct {
	remote *gooidc.RemoteKeySet
}

// signatureCheckKey is the context key of the [signatureCheck] of one verification.
type signatureCheckKey struct{}

// signatureCheck records why the signature of one token was not verified.
type signatureCheck struct {
	cause error
}

// VerifySignature verifies jwt's signature against the provider's keys, fetching them when needed.
func (k *keySet) VerifySignature(ctx context.Context, jwt string) ([]byte, error) {
	payload, err := k.remote.VerifySignature(ctx, jwt)
	if err == nil {
		return payload, nil
	}

	cause := signatureCause(err)

	if check, ok := ctx.Value(signatureCheckKey{}).(*signatureCheck); ok {
		check.cause = cause
	}

	return nil, cause
}

// signatureCause says why go-oidc did not verify a signature. It gives a wrong signature and an unreadable key set no
// type, so their messages are matched; a failure that is not known is no more than an invalid token.
func signatureCause(err error) error {
	switch message := err.Error(); {
	case strings.Contains(message, "failed to decode keys"):
		return ErrBadKeySet
	case strings.Contains(message, "failed to verify id token signature"):
		return fetchCause(err, ErrBadSignature)
	default:
		return fetchCause(err, ErrInvalidIDToken)
	}
}

// fetchClient is the client that fetches one document of a provider, retrying failures.
func (v *Verifier) fetchClient(issuer, document string) *http.Client {
	return &http.Client{Transport: &retryingTransport{verifier: v, issuer: issuer, document: document}}
}

// retryingTransport fetches a discovery document or a key set. Each attempt has the request timeout for itself;
// failed connections, timeouts, 429 and 5xx answers are retried with exponential backoff up to the configured number
// of tries. A provider's Retry-After is respected: the retry waits at least that long, and when it asks for more than
// the longest delay the fetch is not retried at all. Every answer other than 2xx ends as a [fetchError].
type retryingTransport struct {
	verifier *Verifier
	issuer   string // names the provider in the log
	document string
}

// fetchError is a failed fetch: its cause, and whether and when the provider may be asked again.
type fetchError struct {
	cause     error
	retryable bool
	// retryAfter is how long the answer's Retry-After header asks the client to wait; zero for no wish.
	retryAfter time.Duration
}

func (e fetchError) Error() string { return e.cause.Error() }

// RoundTrip fetches req, retrying as the transport's documentation says.
func (t *retryingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	v := t.verifier
	ctx := req.Context()

	for try := 1; ; try++ {
		resp, err := t.fetch(req)
		if err == nil {
			return resp, nil
		}

		if try >= v.attempts || !err.retryable || err.retryAfter > v.maxDelay || ctx.Err() != nil {
			return nil, *err
		}

		t.warnRetry(ctx, try, err.cause)

		delay := max(min(v.baseDelay<<(try-1), v.maxDelay), err.retryAfter)
		if waitErr := v.sleep(ctx, delay); waitErr != nil {
			return nil, *err
		}
	}
}

// warnRetry logs that the try-th fetch failed and is repeated. Whoever starts a sign-in causes the fetch, so the
// entries are limited, by the provider, the document and the number of the try.
func (t *retryingTransport) warnRetry(ctx context.Context, try int, cause error) {
	v := t.verifier
	if !v.warnings.Allow(t.issuer + " " + t.document + " " + strconv.Itoa(try)) {
		return
	}

	v.logger.WarnContext(ctx, "identity provider request failed, retrying",
		slog.String("issuer", t.issuer),
		slog.String("document", t.document),
		slog.Int("attempt", try),
		slog.String("error", cause.Error()),
	)
}

// fetch makes one attempt at req.
func (t *retryingTransport) fetch(req *http.Request) (*http.Response, *fetchError) {
	resp, err := t.verifier.attempt.Do(req.Clone(req.Context()))
	if err != nil {
		if errors.Is(err, ErrUnsafeEndpoint) {
			return nil, &fetchError{cause: ErrUnsafeEndpoint}
		}

		return nil, &fetchError{cause: ErrProviderUnreachable, retryable: true}
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_ = resp.Body.Close()

		return nil, &fetchError{
			cause: ErrProviderStatus,
			retryable: resp.StatusCode == http.StatusTooManyRequests ||
				resp.StatusCode >= http.StatusInternalServerError,
			retryAfter: retryAfter(resp.Header.Get("Retry-After"), t.verifier.clock.Now()),
		}
	}

	// go-oidc reads the body after the retries are over, so it is read here.
	if err := readBody(resp); err != nil {
		return nil, &fetchError{cause: ErrProviderUnreachable, retryable: true}
	}

	return resp, nil
}

// readBody reads the body of resp, up to maxDocumentSize, and puts it back for whoever reads the answer: an answer
// that breaks off or stalls fails here, where it is known to be one that did not arrive.
func readBody(resp *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentSize))
	_ = resp.Body.Close()

	if err != nil {
		return fmt.Errorf("reading the answer: %w", err)
	}

	resp.Body = io.NopCloser(bytes.NewReader(body))

	return nil
}

// wholeAnswers is the transport of the code exchange: x/oauth2 reports a body that fails to arrive like one that it
// cannot read, so the body is read here. It makes one request for one.
type wholeAnswers struct {
	next http.RoundTripper // nil for the default transport
}

func (t wholeAnswers) RoundTrip(req *http.Request) (*http.Response, error) {
	next := t.next
	if next == nil {
		next = http.DefaultTransport
	}

	resp, err := next.RoundTrip(req)
	if err != nil {
		return nil, fmt.Errorf("requesting: %w", err)
	}

	if err := readBody(resp); err != nil {
		return nil, err
	}

	return resp, nil
}

// retryAfter parses a Retry-After header, delta-seconds or an HTTP date judged against now (RFC 9110, section
// 10.2.3). A date already past, a malformed and a missing header mean no wish to wait.
func retryAfter(header string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseUint(header, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}

	date, err := http.ParseTime(header)
	if err != nil {
		return 0
	}

	return max(date.Sub(now), 0)
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting to retry: %w", ctx.Err())
	}
}

//nolint:ireturn // T is int or time.Duration, never an interface.
func orDefault[T int | time.Duration](value, fallback T) T {
	if value <= 0 {
		return fallback
	}

	return value
}
