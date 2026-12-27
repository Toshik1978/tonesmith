package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/cfaccess"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/observability"
)

// ExternalAuth is a login in front of the service, Cloudflare Access, that replaces the built-in one. While it is set,
// the built-in login does not exist: every request but the health probes needs the token of Access.
type ExternalAuth struct {
	// Tokens checks the tokens.
	Tokens TokenVerifier
	// Users are the email addresses, in lower case, of everyone who may use the instance.
	Users []string
	// Accounts opens the account of a person who was let in.
	Accounts *accounts.ExternalSignIn
}

// TokenVerifier checks the token that a login in front of the service adds to a request.
type TokenVerifier interface {
	// Verify returns whose token it is. Its errors match [cfaccess.ErrInvalidToken] and [cfaccess.ErrUnavailable].
	Verify(ctx context.Context, token string) (cfaccess.Identity, error)
}

// builtInSignIn are the operations of the built-in login, by generated name. They are refused while another login
// replaces it; a test holds the table to the paths of the contract.
//
//nolint:gochecknoglobals // A read-only lookup table.
var builtInSignIn = map[string]bool{
	"ListSignInProviders": true,
	"GetSignInOptions":    true,
	"SignIn":              true,
	operationFinishSignIn: true,
	"StartPasskeySignIn":  true,
	"FinishPasskeySignIn": true,
	"InspectLink":         true,
	"CompleteLink":        true,
	"StartOidc":           true,
	operationOidcCallback: true,
	"SignOut":             true,

	"ChangePassword":       true,
	"RemovePassword":       true,
	"ListMySessions":       true,
	"EndAllMySessions":     true,
	"ListMyIdentities":     true,
	"UnlinkIdentity":       true,
	"GetMySecurity":        true,
	"StartAuthenticator":   true,
	"ConfirmAuthenticator": true,
	"RemoveAuthenticator":  true,
	"RenewRecoveryCodes":   true,
	"StartPasskey":         true,
	"AddPasskey":           true,
	"RenamePasskey":        true,
	"RemovePasskey":        true,

	"AdminIssueResetLink":      true,
	"AdminRevokeResetLink":     true,
	"AdminEndUserSessions":     true,
	"AdminRemoveAuthenticator": true,
	"AdminCreateInvite":        true,
	"AdminRevokeInvite":        true,
	"AdminListProviders":       true,
	"AdminCreateProvider":      true,
	"AdminPutProvider":         true,
	"AdminDeleteProvider":      true,
	"AdminGetPasswordSignIn":   true,
}

// refuseBuiltInSignIn is the [gen.StrictMiddlewareFunc] that refuses the operations of builtInSignIn with a 409
// problem, external_sign_in. It is for a handler with a login in front of the service, and has to run before every
// other one.
func refuseBuiltInSignIn(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	if !builtInSignIn[operationID] {
		return next
	}

	return func(ctx context.Context, w http.ResponseWriter, _ *http.Request, _ any) (any, error) {
		sendProblem(w, newProblem(ctx, http.StatusConflict, codeExternalSignIn,
			"People sign in to this instance through Cloudflare Access, so it has no login of its own."))

		return nil, nil // the problem has been written; there is no response left to send
	}
}

type externalUserKey struct{}

// externalUserFrom returns the user that [externalGuard] found for the request of ctx.
func externalUserFrom(ctx context.Context) (accounts.User, bool) {
	user, ok := ctx.Value(externalUserKey{}).(accounts.User)

	return user, ok
}

// externalGuard lets a request through only with a valid token of the login in front of the service, of a person who
// may use the instance, and tells the operations whose request it is.
type externalGuard struct {
	external ExternalAuth
	logger   *slog.Logger
	entries  *observability.LogLimiter
}

// guardExternally returns the middleware of the [externalGuard] of opts, which does nothing when opts has no login in
// front of the service.
func guardExternally(opts Options) func(http.Handler) http.Handler {
	if opts.External == nil {
		return func(next http.Handler) http.Handler { return next }
	}

	return externalGuard{
		external: *opts.External, logger: opts.Logger, entries: observability.NewLogLimiter(opts.Clock),
	}.middleware
}

// middleware stands in front of the pages, the files and the API alike, so that nothing of the service is seen without
// a token, and refuses with a problem or, for a page that a person opens, with a page. Nothing but the token counts:
// not the header with the plain email address, which anybody can send, and no session of the built-in login.
func (g externalGuard) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isProbe(r) {
			next.ServeHTTP(w, r)

			return
		}

		user, refused := g.identify(r)
		if refused != nil {
			refused.send(w, r)

			return
		}

		known := r.WithContext(context.WithValue(r.Context(), externalUserKey{}, user))
		// The mux writes the route into the request it gets; the metrics read it from the one they passed on.
		defer func() { r.Pattern = known.Pattern }()

		next.ServeHTTP(w, known)
	})
}

// isProbe reports whether r is a health probe, which an orchestrator sends past the login.
func isProbe(r *http.Request) bool {
	return r.URL.Path == healthPrefix+"live" || r.URL.Path == healthPrefix+"ready"
}

// identify returns the user of r, or why r is refused.
func (g externalGuard) identify(r *http.Request) (accounts.User, *externalRefusal) {
	ctx := r.Context()

	identity, err := g.external.Tokens.Verify(ctx, r.Header.Get(cfaccess.TokenHeader))

	switch {
	case errors.Is(err, cfaccess.ErrUnavailable):
		return accounts.User{}, refusedUnavailable()
	case err != nil:
		if g.entries.Allow(codeExternalRequired) {
			g.logger.WarnContext(ctx, "request without a valid token of Cloudflare Access refused",
				slog.String("reason", err.Error()))
		}

		return accounts.User{}, refusedWithoutToken()
	}

	email := lowerASCII(identity.Email)
	if !slices.Contains(g.external.Users, email) {
		if g.entries.Allow(codeNoAccess) {
			g.logger.WarnContext(ctx, "request of a person who is not in the list of users refused")
		}

		return accounts.User{}, refusedPerson()
	}

	user, err := g.external.Accounts.Open(ctx, accounts.ExternalVisit{
		Email: email, SignedInAt: identity.IssuedAt,
		Client: auth.ClientInfo{UserAgent: r.UserAgent(), IP: clientAddrFrom(ctx)},
	})

	switch {
	case errors.Is(err, accounts.ErrAccountDisabled):
		return accounts.User{}, refusedPerson()
	case err != nil:
		g.logger.ErrorContext(ctx, "opening the account of a request failed", slog.String("error", err.Error()))

		return accounts.User{}, refusedByFailure()
	}

	return user, nil
}

// lowerASCII lowers the letters A to Z only. Lowering every letter would turn some others into them, such as the
// Kelvin sign into k, and so make the address of one person that of another.
func lowerASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + ('a' - 'A')
		}

		return r
	}, s)
}

// externalRefusal is why a request does not get past the guard, for a program and for a person.
type externalRefusal struct {
	status     int
	code       string
	title      string
	detail     string
	retryAfter string
}

func refusedWithoutToken() *externalRefusal {
	return &externalRefusal{
		status: http.StatusUnauthorized, code: codeExternalRequired, title: "Sign in to continue",
		detail: "People sign in to this ToneSmith through Cloudflare Access. Reload the page to sign in again.",
	}
}

func refusedPerson() *externalRefusal {
	return &externalRefusal{
		status: http.StatusForbidden, code: codeNoAccess, title: "You have no access",
		detail: "You are signed in, but you have no access to this ToneSmith. Ask its administrator for it.",
	}
}

func refusedUnavailable() *externalRefusal {
	return &externalRefusal{
		status: http.StatusServiceUnavailable, code: codeExternalUnavailable, title: "Try again in a moment",
		detail:     "ToneSmith cannot check your sign-in right now, because Cloudflare Access does not answer.",
		retryAfter: "10",
	}
}

func refusedByFailure() *externalRefusal {
	return &externalRefusal{
		status: http.StatusInternalServerError, code: codeInternalError, title: "Something went wrong",
		detail: "Reload the page to try again.",
	}
}

// send answers r with a page when a person opens one, and with a problem otherwise. No cache may keep either: the next
// request may have a token.
func (e *externalRefusal) send(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	if e.retryAfter != "" {
		w.Header().Set("Retry-After", e.retryAfter)
	}

	if strings.HasPrefix(r.URL.Path, apiPrefix) || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		writeProblem(w, r, e.status, e.code, e.detail)

		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(e.status)
	// The texts are the constants above, so there is nothing to escape. The client has gone if this fails.
	//nolint:gosec // G705: no text of the request is in the page.
	_, _ = w.Write([]byte(`<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>` + e.title + ` - ToneSmith</title>
<h1>` + e.title + `</h1>
<p>` + e.detail + `</p>
</html>
`))
}
