package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
)

// expectedUserHeader names the user that a change is meant for: the web app sends the id of the user its page was
// loaded for, so that nothing is done for another user who has signed in in the same browser since. It is
// ToneSmith-Expected-User; header names are case-insensitive, and this is
// the canonical form that Go uses.
const expectedUserHeader = "Tonesmith-Expected-User"

// errNoPrincipal is returned to an operation that asks for the signed-in user of a request that has none, which for an
// operation for users means that operationAccess does not classify it as one. It becomes a 500 problem.
var errNoPrincipal = errors.New("operation needs a signed-in user but is not marked as one")

// errNotAdministrator is returned to an operation for administrators that another user reached, which means that
// operationAccess does not classify it as one. It becomes a 500 problem.
var errNotAdministrator = errors.New("operation needs an administrator but is not marked as one")

// principal is the signed-in user a request acts for.
type principal struct {
	// User is the user's account.
	User accounts.User
	// Session is the session the request carries.
	Session auth.Session
	// IsAdmin tells whether the user is an administrator, evaluated for this request from the configured list.
	IsAdmin bool
}

type principalKey struct{}

// principalFrom returns the signed-in user that the session middleware found for the request of ctx.
func principalFrom(ctx context.Context) (principal, error) {
	p, ok := ctx.Value(principalKey{}).(principal)
	if !ok {
		return principal{}, errNoPrincipal
	}

	return p, nil
}

// administratorFrom returns the signed-in administrator of the request of ctx. The session middleware refuses everyone
// else before such an operation runs; asking again keeps an operation that is classified wrongly from serving them.
func administratorFrom(ctx context.Context) (principal, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return principal{}, err
	}

	if !p.IsAdmin {
		return principal{}, errNotAdministrator
	}

	return p, nil
}

type clientKey struct{}

// clientFrom returns what the request of ctx tells about its client, for an operation that records it: the operations
// of the generated server do not see the request. The address is the one the handler resolved behind the trusted
// proxies.
func clientFrom(ctx context.Context) auth.ClientInfo {
	client, ok := ctx.Value(clientKey{}).(auth.ClientInfo)
	if !ok {
		return auth.ClientInfo{}
	}

	return client
}

// sessionMiddleware resolves who a request acts for and enforces the class of the operation (access.go). It runs
// inside the generated strict server, so it knows the operation.
//
// Every operation gets the client of its request into the context, for [clientFrom].
//
// A public operation runs without a look at the session. For any other, the session cookie is validated, the user
// loaded and their administrator rights evaluated, all afresh for each request, and the result is put into the context
// for [principalFrom]. Without a valid session an operation for users gets a 401 problem, and one for anyone runs
// without a principal. An administrator's operation gets a 403 problem for another user. A request that changes
// something and names in [expectedUserHeader] another user than the signed-in one gets a 409 problem. Only a request
// that passes all of this records the use of its session and runs. A failure to find out
// is an error, a 500 problem, never a request that is nobody's.
//
// While a login in front of the service replaces the built-in one, there are no sessions: the user is the one that
// [externalGuard] found, and [refuseBuiltInSignIn] keeps the operations of the built-in login from getting here.
//
// The session token is never logged.
type sessionMiddleware struct {
	sessions *auth.Sessions
	users    *accounts.Users
	admins   accounts.Admins
	cookie   auth.SessionCookie
	// browsers marks the browsers of signed-in users in browserCookie; nil marks none.
	browsers      *auth.KnownBrowsers
	browserCookie auth.SessionCookie
	clock         clock.Clock
	// external is whether a login in front of the service replaces the built-in one.
	external bool
}

// middleware is the [gen.StrictMiddlewareFunc] of the session middleware.
func (m sessionMiddleware) middleware(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		required := operationAccess[operationID]
		ctx = context.WithValue(ctx, clientKey{},
			auth.ClientInfo{UserAgent: r.UserAgent(), IP: clientAddrFrom(ctx), BrowserMark: m.browserMark(r)})

		switch required {
		case accessPublic:
			return next(ctx, w, r, request)
		case accessAnyone, accessUser, accessAdmin:
			p, refused, err := m.admit(ctx, r, required)

			switch {
			case errors.Is(err, auth.ErrNoSession) && required == accessAnyone:
				return next(ctx, w, r, request)
			case errors.Is(err, auth.ErrNoSession):
				refused = new(unauthenticated(ctx))
			case err != nil:
				return nil, err
			}

			if refused != nil {
				sendProblem(w, *refused)

				return nil, nil // the problem has been written; there is no response left to send
			}

			if err := m.markBrowser(w, r, p); err != nil {
				return nil, err
			}

			return next(context.WithValue(ctx, principalKey{}, p), w, r, request)
		case accessUnclassified:
		}

		// What is no class at all is refused like a missing one.
		return nil, fmt.Errorf("%w: %s", errUnclassifiedOperation, operationID)
	}
}

// browserMark returns the mark of a known browser that r carries, or "" when it carries none.
func (m sessionMiddleware) browserMark(r *http.Request) string {
	mark, _ := m.browserCookie.Token(r)

	return mark
}

// markBrowser gives the browser of r, in which p is signed in, the mark of a known browser of p, unless it has one.
func (m sessionMiddleware) markBrowser(w http.ResponseWriter, r *http.Request, p principal) error {
	if m.external || m.browsers == nil || m.browsers.Knows(m.browserMark(r), p.User.ID) {
		return nil
	}

	mark, err := m.browsers.Mark(p.User.ID, p.Session.ID)
	if err != nil {
		return fmt.Errorf("marking the browser as known: %w", err)
	}

	m.browserCookie.Set(w, mark, m.clock.Now().Add(auth.BrowserCookieLifetime))

	return nil
}

// admit returns who r acts for at an operation that requires access, or the problem that refuses the request. It
// returns [auth.ErrNoSession] when r has no valid session, also one that ended while the request was looked at. The
// use of the session is recorded only when the request is not refused.
func (m sessionMiddleware) admit(ctx context.Context, r *http.Request, required access) (
	principal, *gen.Problem, error,
) {
	p, err := m.identify(ctx, r)
	if err != nil {
		return principal{}, nil, err
	}

	if refused := refusalOf(ctx, r, required, p); refused != nil {
		return principal{}, refused, nil
	}

	if m.external {
		return p, nil, nil
	}

	p.Session, err = m.sessions.Touch(ctx, p.Session, clientFrom(ctx))
	if err != nil {
		return principal{}, nil, fmt.Errorf("recording the session use: %w", err)
	}

	return p, nil, nil
}

// identify returns the principal of the session that r carries, or [auth.ErrNoSession] when it carries no valid
// session or the session's user no longer exists. It only reads. Behind a login in front of the service it returns the
// user that [externalGuard] found, without a session.
func (m sessionMiddleware) identify(ctx context.Context, r *http.Request) (principal, error) {
	if m.external {
		user, ok := externalUserFrom(ctx)
		if !ok {
			return principal{}, auth.ErrNoSession
		}

		return principal{User: user, IsAdmin: m.admins.IsAdmin(user.Email)}, nil
	}

	token, ok := m.cookie.Token(r)
	if !ok {
		return principal{}, auth.ErrNoSession
	}

	session, err := m.sessions.Validate(ctx, token)
	if err != nil {
		return principal{}, fmt.Errorf("validating the session: %w", err)
	}

	user, err := m.users.Get(ctx, session.UserID)
	if errors.Is(err, accounts.ErrUserNotFound) {
		return principal{}, auth.ErrNoSession
	}

	if err != nil {
		return principal{}, fmt.Errorf("loading the signed-in user: %w", err)
	}

	return principal{User: user, Session: session, IsAdmin: m.admins.IsAdmin(user.Email)}, nil
}

// refusalOf returns the problem with which a request of p to an operation that requires access is refused, or nil: an
// administrator's operation is for administrators only, and a request that changes something must be meant for
// p.
func refusalOf(ctx context.Context, r *http.Request, required access, p principal) *gen.Problem {
	if required == accessAdmin && !p.IsAdmin {
		return new(newProblem(ctx, http.StatusForbidden, codeForbidden, "Only administrators can do this."))
	}

	if !safeMethod(r.Method) && !meantFor(r, p.User.ID) {
		return new(newProblem(ctx, http.StatusConflict, codeOtherUserSignedIn,
			"Another account is signed in in this browser now. Nothing was done."))
	}

	return nil
}

// meantFor reports whether r may act for the signed-in user id: it names that user in
// [expectedUserHeader], or names no user at all, as a script does. A value that is no user id names nobody who could
// be signed in.
func meantFor(r *http.Request, id uuid.UUID) bool {
	expected := r.Header.Get(expectedUserHeader)

	return expected == "" || names(expected, id)
}

// names reports whether expected, a value that names a user, names the user id.
func names(expected string, id uuid.UUID) bool {
	named, err := uuid.Parse(expected)

	return err == nil && named == id
}
