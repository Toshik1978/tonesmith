// Package httpapi is ToneSmith's public HTTP interface: the operations of api/openapi.yaml served through the
// generated strict server, and the middleware every request passes through.
package httpapi

import (
	"cmp"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/export"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/songs"
)

// apiPrefix is the path prefix of the JSON API. Paths under it that match no operation get a 404 problem.
const apiPrefix = "/api/"

// authPrefix is the path prefix of the browser's way to an identity provider and back.
const authPrefix = "/auth/"

// Options are the dependencies of the public handler.
type Options struct {
	// PublicURL is the external base URL of the instance. Its host is the only one the handler answers, the health
	// probes excepted, and its origin the only one trusted to change state.
	PublicURL string
	// Dev disables Strict-Transport-Security, so a development instance never pins its host to HTTPS, and reads the
	// session cookie that works without HTTPS.
	Dev bool
	// HSTS sends Strict-Transport-Security when the public URL is HTTPS and Dev is off (HSTS); false leaves the header
	// to the edge, which may send its own.
	HSTS bool
	// TrustedProxies are the networks of the reverse proxies whose X-Forwarded-For header names the client
	// (TRUSTED_PROXIES); empty means the client is the peer of the connection.
	TrustedProxies []netip.Prefix
	// Logger receives request-scoped entries; it should add correlation IDs (observability.WithCorrelation).
	Logger *slog.Logger
	// Random generates correlation IDs for requests that arrive without a valid one.
	Random clock.Random
	// Metrics counts and times every request.
	Metrics *observability.Metrics
	// Readiness decides what the readiness endpoint reports.
	Readiness ReadinessChecker
	// Build is reported by the version endpoint.
	Build buildinfo.Info
	// Sessions checks the session that a request carries, and records its use.
	Sessions *auth.Sessions
	// Users loads the account of the signed-in user.
	Users *accounts.Users
	// Admins are the configured administrators; the zero value means there are none.
	Admins accounts.Admins
	// External is the login in front of the service that replaces the built-in one; nil, the default, means that there
	// is none.
	External *ExternalAuth
	// Clock tells how long a throttled sign-in has to wait.
	Clock clock.Clock
	// PasswordSignIn signs users in with their email and password.
	PasswordSignIn *auth.PasswordSignIn
	// KnownBrowsers marks the browsers of signed-in users, whose failed sign-ins the throttle counts apart; nil marks
	// none.
	KnownBrowsers *auth.KnownBrowsers
	// Links issues, inspects, revokes and completes one-time links.
	Links *accounts.Links
	// UserAdmin carries out what administrators do to accounts.
	UserAdmin *accounts.UserAdmin
	// SecurityEvents lists the security events for administrators.
	SecurityEvents *securitylog.Reader
	// Account changes the password of the signed-in user, and lists and ends their sessions.
	Account *auth.Account
	// AccountDeletion deletes the account of the signed-in user.
	AccountDeletion *accounts.AccountDeletion
	// Authenticators sets up and removes the signed-in user's authenticator app and makes their recovery codes.
	Authenticators *auth.Authenticators
	// Passkeys keeps the passkeys of the users and signs them in with one.
	Passkeys *passkey.Passkeys
	// Providers lists the identity providers and lets administrators manage them.
	Providers *oidc.Providers
	// Flows runs sign-ins through identity providers and lists and unlinks the users' identities.
	Flows *oidc.Flows
	// Export builds the archive of the signed-in user's data.
	Export *export.Builder
	// Settings reads and changes the settings of the signed-in user and, for administrators, of the instance. It needs
	// the guard of the password sign-in switch ([oidc.PasswordSignInGuard]) to turn password sign-in off.
	Settings *settings.Service
	// Libraries carries out what administrators do to libraries.
	Libraries *library.Libraries
	// Search finds what the signed-in user may see in the libraries.
	Search *library.Search
	// Entries shows and changes what the signed-in user may see and change in the libraries.
	Entries *library.Entries
	// Placements lists what waits to be sorted in the libraries that the signed-in user decides about, and keeps their
	// decisions.
	Placements *library.Placements
	// Files opens the files that the signed-in user may see in the libraries.
	Files *library.Files
	// Covers finds and reads the covers of the books that the signed-in user may see.
	Covers *library.Covers
	// Songs finds the songs of the signed-in user.
	Songs *songs.Songs
	// maxFileBytes replaces [MaxFileBytes] in the tests, unless it is 0.
	maxFileBytes int64
	// SignInMetrics counts sign-in attempts by method and outcome (auth_sign_in_total).
	SignInMetrics *observability.SignInMetrics
	// Assets is the built web app, with index.html at its root. When set, it is served for every path that no
	// operation handles, except the server's own prefixes (/api, /auth, /healthz and /metrics) and the paths whose last
	// segment has a file extension, which get a 404 problem. When nil, no web app is served.
	Assets fs.FS
}

// server implements the operations of the API with one handler type per area, each holding only the services its own
// operations use. NewHandler passes the server to the generated strict server, so an operation that no area handles,
// or that two handle, fails the build.
type server struct {
	healthAPI
	signInAPI
	linkedSignInAPI
	accountAPI
	adminAPI
	libraryAPI
	songsAPI
}

// healthAPI tells the operator's probes and the web app about the process: whether it is alive and ready, and which
// build it runs. It holds state, so it is never copied after its first use: server embeds it by value and the server
// is passed around as a pointer.
type healthAPI struct {
	logger    *slog.Logger
	readiness ReadinessChecker
	version   gen.Version
	// notReady is whether the last completed readiness check failed. Its zero value is "ready", so the first failure
	// after the start is logged and the first success is not.
	notReady atomic.Bool
}

// signInAPI signs users in with a password, a passkey or a one-time link and signs them out, and tells the sign-in
// page what it can offer.
type signInAPI struct {
	clock    clock.Clock
	sessions *auth.Sessions
	signIn   *auth.PasswordSignIn
	links    *accounts.Links
	signIns  *observability.SignInMetrics
	cookie   auth.SessionCookie
	// passkeySignIns signs users in with their passkeys, and signInLog gets why one was refused.
	passkeySignIns *passkey.Passkeys
	signInLog      *slog.Logger
	// startedCookie binds a sign-in that waits for a code to the browser.
	startedCookie auth.SessionCookie
	// providers lists the identity providers that the sign-in page offers.
	providers *oidc.Providers
	// inviteCookie is set when an open invite is inspected.
	inviteCookie auth.SessionCookie
}

// linkedSignInAPI signs users in through identity providers, and lists and unlinks the identities of the signed-in
// user.
type linkedSignInAPI struct {
	linkedLog *slog.Logger
	// warnings limits the entries about a failing provider.
	warnings      *observability.LogLimiter
	flows         *oidc.Flows
	linkedSignIns *observability.SignInMetrics
	linkedSession auth.SessionCookie
	// flowCookie binds a sign-in at a provider to the browser that started it.
	flowCookie auth.SessionCookie
	// joinCookie names the invite that a start joins with, and is removed when the invite is completed.
	joinCookie auth.SessionCookie
	flowClock  clock.Clock
}

// accountAPI is what the signed-in user does with their own account and settings.
type accountAPI struct {
	now            clock.Clock
	users          *accounts.Users
	account        *auth.Account
	authenticators *auth.Authenticators
	passkeys       *passkey.Passkeys
	accountLog     *slog.Logger
	deletion       *accounts.AccountDeletion
	export         *export.Builder
	settings       *settings.Service
	ownSession     auth.SessionCookie
	// external is whether a login in front of the service replaces the built-in one.
	external bool
}

// adminAPI is what administrators do to users, invites, reset links, identity providers, the instance settings and
// libraries, and their reading of the security events. The session middleware lets only an administrator reach it.
type adminAPI struct {
	admins         accounts.Admins
	userAdmin      *accounts.UserAdmin
	adminLinks     *accounts.Links
	adminProviders *oidc.Providers
	adminSettings  *settings.Service
	events         *securitylog.Reader
	libraries      *library.Libraries
}

// libraryAPI is what the signed-in user does with what is in their libraries and the shared ones.
type libraryAPI struct {
	search     *library.Search
	entries    *library.Entries
	placements *library.Placements
	files      *library.Files
	covers     *library.Covers
	// namesOfSongs names the songs of a user beside the entries that these have.
	namesOfSongs *songs.Songs
}

// songsAPI is what the signed-in user does with their songs.
type songsAPI struct {
	songs *songs.Songs
	// filesLog gets why a file that is in its folder could not be added to its song.
	filesLog *slog.Logger
}

// NewHandler returns the handler for the public listener. From the outside in, a request passes through:
//
//  1. correlation: assigns the correlation ID that logs and problems carry;
//  2. security headers;
//  3. panic recovery: turns a panic into a logged 500 problem, or aborts a response that has started;
//  4. the client's address, honouring the trusted proxies, put into the request's context;
//  5. metrics, which must see the request the mux routes to label it by route pattern;
//  6. the host of the public URL, the CSRF rule and, after 7, the limit of the body, which never copy the request, so
//     the metrics still see its pattern;
//  7. the check of the token of the login in front of the service, when Options.External is set: without a valid one
//     only the health probes get further. It hands on a copy of the request and gives the metrics its pattern;
//  8. the mux with the generated operations, a 404 problem for unknown paths under /api and /auth and, when
//     Options.Assets is set, the web app for every other path, except one whose last segment has a file extension:
//     that gets a 404 problem. Each operation's request is checked against api/openapi.yaml before its body is bound,
//     and then it runs only for whom its access class allows.
//
// The handler serves no metrics: those live on the separate metrics listener.
func NewHandler(opts Options) (http.Handler, error) {
	publicURL, err := checkOptions(opts)
	if err != nil {
		return nil, err
	}

	validator, err := newRequestValidator(opts.Logger)
	if err != nil {
		return nil, fmt.Errorf("creating the HTTP handler: %w", err)
	}

	mux := http.NewServeMux()
	addFileLimit := cmp.Or(opts.maxFileBytes, MaxFileBytes)
	maxFile := func(r *http.Request) int64 { return maxFileOf(routeOf(mux, r), addFileLimit) }
	takesFile := func(r *http.Request) bool { return maxFile(r) > 0 }

	guard, err := guardRequests(publicURL, takesFile, opts.Logger)
	if err != nil {
		return nil, fmt.Errorf("creating the HTTP handler: %w", err)
	}

	cookie := auth.NewSessionCookie(opts.Dev)
	sessions := sessionMiddleware{
		sessions: opts.Sessions,
		users:    opts.Users,
		admins:   opts.Admins,
		cookie:   cookie,
		browsers: opts.KnownBrowsers, browserCookie: auth.NewBrowserCookie(opts.Dev), clock: opts.Clock,
		external: opts.External != nil,
	}
	startedCookie := auth.NewStartedSignInCookie(opts.Dev)
	implementation := newServer(opts, cookie, startedCookie)
	operations := gen.NewStrictHandlerWithOptions(
		implementation,
		operationMiddlewares(opts, sessions, startedCookie),
		gen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  requestErrorHandler,
			ResponseErrorHandlerFunc: operationErrorHandler(opts.Logger),
		},
	)
	gen.HandlerWithOptions(operations, gen.StdHTTPServerOptions{
		BaseRouter: mux,
		// The last one runs first.
		Middlewares:      []gen.MiddlewareFunc{validator.middleware, limitCredentialBodies},
		ErrorHandlerFunc: requestErrorHandler,
	})
	mux.HandleFunc(apiPrefix, notFound)

	if opts.Assets != nil {
		mux.Handle("/", newSPA(opts.Assets))
	}

	limited := limitBodies(maxFile)
	handler := guard(guardExternally(opts)(limited(mux)))
	handler = opts.Metrics.Middleware()(handler)
	handler = newClientIPResolver(opts.TrustedProxies, opts.Logger).middleware(handler)
	handler = recoverPanics(opts.Logger)(handler)
	handler = securityHeaders(opts.HSTS && publicURL.Scheme == schemeHTTPS && !opts.Dev)(handler)
	handler = observability.Correlation(opts.Random)(handler)

	return handler, nil
}

// routeOf returns the route to which mux will send r, for what has to know it before that.
func routeOf(mux *http.ServeMux, r *http.Request) string {
	_, pattern := mux.Handler(r)

	return pattern
}

// operationMiddlewares returns the middlewares of the operations: the recent sign-in, the session, then what hands the
// cookies and headers of a request to the operations that cannot see it. The last one runs first.
func operationMiddlewares(
	opts Options,
	sessions sessionMiddleware,
	startedCookie auth.SessionCookie,
) []gen.StrictMiddlewareFunc {
	middlewares := []gen.StrictMiddlewareFunc{}
	// Behind a login in front of the service there is no session whose age could count.
	if opts.External == nil {
		middlewares = append(middlewares, requireRecentSignIn(opts.Clock))
	}

	middlewares = append(middlewares,
		sessions.middleware, startedSignInToken(startedCookie), flowState(auth.NewFlowCookie(opts.Dev)),
		inviteToken(auth.NewInviteCookie(opts.Dev)), tellOwnPage, tellFileRequest, receiveFile,
	)

	if opts.External != nil {
		middlewares = append(middlewares, refuseBuiltInSignIn)
	}

	return middlewares
}

// newServer returns the operations' implementation, handing each area its services of opts. It sets cookie as the
// session cookie, and startedCookie as that of a sign-in that waits for a code.
func newServer(opts Options, cookie, startedCookie auth.SessionCookie) *server {
	return &server{
		logger: opts.Logger, readiness: opts.Readiness, version: versionOf(opts.Build),

		clock: opts.Clock, sessions: opts.Sessions, signIn: opts.PasswordSignIn, links: opts.Links,
		signIns: opts.SignInMetrics, cookie: cookie, startedCookie: startedCookie,
		passkeySignIns: opts.Passkeys, signInLog: opts.Logger,

		now: opts.Clock, users: opts.Users, account: opts.Account, deletion: opts.AccountDeletion,
		export: opts.Export, settings: opts.Settings, ownSession: cookie, authenticators: opts.Authenticators,
		passkeys: opts.Passkeys, accountLog: opts.Logger, external: opts.External != nil,

		admins: opts.Admins, userAdmin: opts.UserAdmin, adminLinks: opts.Links, adminProviders: opts.Providers,
		adminSettings: opts.Settings, events: opts.SecurityEvents, libraries: opts.Libraries,

		search: opts.Search, entries: opts.Entries, placements: opts.Placements, files: opts.Files,
		covers: opts.Covers, namesOfSongs: opts.Songs,

		songs: opts.Songs, filesLog: opts.Logger,

		providers: opts.Providers, inviteCookie: auth.NewInviteCookie(opts.Dev),

		linkedLog: opts.Logger, warnings: observability.NewLogLimiter(opts.Clock), flows: opts.Flows,
		linkedSignIns: opts.SignInMetrics, linkedSession: cookie, flowCookie: auth.NewFlowCookie(opts.Dev),
		joinCookie: auth.NewInviteCookie(opts.Dev), flowClock: opts.Clock,
	}
}

// checkOptions reports the first missing dependency or an unusable public URL, and returns the parsed URL.
func checkOptions(opts Options) (*url.URL, error) {
	if missing := missingDependency(opts); missing != "" {
		return nil, fmt.Errorf("creating the HTTP handler: no %s", missing)
	}

	publicURL, err := url.Parse(opts.PublicURL)
	if err != nil {
		return nil, fmt.Errorf("creating the HTTP handler: parsing the public URL: %w", err)
	}

	if _, ok := originOf(publicURL); !ok {
		return nil, fmt.Errorf("creating the HTTP handler: the public URL %q is not an absolute HTTP(S) URL",
			opts.PublicURL)
	}

	return publicURL, nil
}

// missingDependency names the first dependency that opts lacks, or returns "" when it has them all.
func missingDependency(opts Options) string {
	dependencies := []struct {
		name    string
		missing bool
	}{
		{"logger", opts.Logger == nil},
		{"random source", opts.Random == nil},
		{"metrics", opts.Metrics == nil},
		{"readiness checker", opts.Readiness == nil},
		{"session service", opts.Sessions == nil},
		{"user service", opts.Users == nil},
		{"clock", opts.Clock == nil},
		{"sign-in service", opts.PasswordSignIn == nil},
		{"link service", opts.Links == nil},
		{"user administration service", opts.UserAdmin == nil},
		{"security event reader", opts.SecurityEvents == nil},
		{"sign-in metrics", opts.SignInMetrics == nil},
		{"account service", opts.Account == nil},
		{"account deletion service", opts.AccountDeletion == nil},
		{"export builder", opts.Export == nil},
		{"settings service", opts.Settings == nil},
		{"authenticator service", opts.Authenticators == nil},
		{"passkey service", opts.Passkeys == nil},
		{"identity provider service", opts.Providers == nil},
		{"linked sign-in service", opts.Flows == nil},
		{"library service", opts.Libraries == nil},
		{"library search service", opts.Search == nil},
		{"library entry service", opts.Entries == nil},
		{"library placement service", opts.Placements == nil},
		{"library file service", opts.Files == nil},
		{"cover service", opts.Covers == nil},
		{"song service", opts.Songs == nil},
	}

	for _, dependency := range dependencies {
		if dependency.missing {
			return dependency.name
		}
	}

	return ""
}

// versionOf converts build info into the version response. A build time that is not RFC 3339, such as the
// "unknown" of a development build, is reported as the zero time, because the field is a required date-time.
func versionOf(build buildinfo.Info) gen.Version {
	builtAt, err := time.Parse(time.RFC3339, build.BuildTime)
	if err != nil {
		builtAt = time.Time{}
	}

	return gen.Version{Version: build.Version, Commit: build.Commit, BuiltAt: builtAt.UTC()}
}
