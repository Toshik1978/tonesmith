package httpapi

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/observability"
)

// SignIn signs a user in with their email and password and sets the new session's cookie. An unknown email, a wrong
// password and a disabled account all get the same invalid_credentials problem, and an account or source that failed
// too often gets the throttled problem until its block ends. A request that breaks the contract, such as one without an
// email or with a password over 256 characters, is refused by the request validation before it gets here, so it never
// counts as an attempt. Every attempt that reaches the service is counted in auth_sign_in_total by outcome. The
// password and the session token are never logged.
//
// It does not look at a session the request may carry: a signed-in browser gets the new one in its place.
func (s *signInAPI) SignIn(ctx context.Context, request gen.SignInRequestObject) (gen.SignInResponseObject, error) {
	result, err := s.signIn.SignIn(ctx, auth.SignInInput{
		Email: string(request.Body.Email), Password: request.Body.Password, Client: clientFrom(ctx),
	})
	if err != nil {
		return s.signInRefusal(ctx, err)
	}

	s.signIns.Count(observability.SignInMethodPassword, observability.SignInSucceeded)

	return signedIn{cookie: s.cookie, token: result.Token, expiresAt: result.Session.AbsoluteExpiresAt}, nil
}

// signInRefusal counts a password sign-in that failed and turns its error into the problem the contract names for it,
// passing any other error on. An attempt that the client gave up is counted with the other failures to complete one.
func (s *signInAPI) signInRefusal(ctx context.Context, err error) (gen.SignInResponseObject, error) {
	if errors.Is(err, auth.ErrInvalidCredentials) {
		s.signIns.Count(observability.SignInMethodPassword, observability.SignInInvalidCredentials)

		return gen.SignIn401ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(newProblem(ctx,
				http.StatusUnauthorized, codeInvalidCredentials, "The email or password is not correct.")),
		}, nil
	}

	if throttled, ok := errors.AsType[*auth.ThrottledError](err); ok {
		s.signIns.Count(observability.SignInMethodPassword, observability.SignInThrottled)

		return newThrottledAnswer(ctx, s.clock, throttled, "Too many failed sign-ins. Try again later."), nil
	}

	outcome := observability.SignInFailed
	if errors.Is(err, auth.ErrBusy) && !errors.Is(err, auth.ErrAttemptStillCounted) {
		outcome = observability.SignInBusy
	}

	s.signIns.Count(observability.SignInMethodPassword, outcome)

	return nil, fmt.Errorf("signing in: %w", err)
}

// SignOut ends the session the request carries, recording the signed_out security event, and removes its cookie. A
// session that ended meanwhile is as signed out as was asked.
func (s *signInAPI) SignOut(ctx context.Context, _ gen.SignOutRequestObject) (gen.SignOutResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = s.sessions.SignOut(ctx, p.User.ID, p.Session.ID, clientFrom(ctx))
	if err != nil && !errors.Is(err, auth.ErrNoSession) {
		return nil, fmt.Errorf("signing out: %w", err)
	}

	return signedOut{cookie: s.cookie}, nil
}

// GetSignInOptions tells anyone what the sign-in page offers. Signing in with a password is the only way so far, and
// nothing turns it off.
func (*signInAPI) GetSignInOptions(
	context.Context,
	gen.GetSignInOptionsRequestObject,
) (gen.GetSignInOptionsResponseObject, error) {
	return gen.GetSignInOptions200JSONResponse{PasswordSignIn: true}, nil
}

// signedIn is the response of a sign-in or a completed link: no content, and the new session's cookie.
type signedIn struct {
	cookie    auth.SessionCookie
	token     string
	expiresAt time.Time
}

func (s signedIn) VisitSignInResponse(w http.ResponseWriter) error {
	s.cookie.Set(w, s.token, s.expiresAt)
	w.WriteHeader(http.StatusNoContent)

	return nil
}

func (s signedIn) VisitCompleteLinkResponse(w http.ResponseWriter) error {
	return s.VisitSignInResponse(w)
}

// signedOut is the response of a sign-out, here or everywhere, and of an account deletion, which signs out everywhere
// too: no content, and the session cookie removed.
type signedOut struct {
	cookie auth.SessionCookie
}

func (s signedOut) VisitSignOutResponse(w http.ResponseWriter) error {
	s.cookie.Clear(w)
	w.WriteHeader(http.StatusNoContent)

	return nil
}

func (s signedOut) VisitEndAllMySessionsResponse(w http.ResponseWriter) error {
	return s.VisitSignOutResponse(w)
}

func (s signedOut) VisitDeleteMyAccountResponse(w http.ResponseWriter) error {
	return s.VisitSignOutResponse(w)
}

// throttledAnswer is the throttled problem with Retry-After, the whole seconds until the block ends. It answers every
// operation that checks a password.
type throttledAnswer struct {
	wait    time.Duration
	problem gen.Problem
}

// newThrottledAnswer returns the answer to a password that throttled refused unchecked, with the given detail.
func newThrottledAnswer(
	ctx context.Context,
	now clock.Clock,
	throttled *auth.ThrottledError,
	detail string,
) throttledAnswer {
	return throttledAnswer{
		wait:    throttled.RetryAt.Sub(now.Now()),
		problem: newProblem(ctx, http.StatusTooManyRequests, codeThrottled, detail),
	}
}

func (t throttledAnswer) VisitSignInResponse(w http.ResponseWriter) error {
	return t.send(w)
}

func (t throttledAnswer) VisitChangePasswordResponse(w http.ResponseWriter) error {
	return t.send(w)
}

func (t throttledAnswer) VisitDeleteMyAccountResponse(w http.ResponseWriter) error {
	return t.send(w)
}

func (t throttledAnswer) send(w http.ResponseWriter) error {
	// Rounded up, so that who waits as told is not refused once more; at least a second.
	seconds := max(1, int(math.Ceil(t.wait.Seconds())))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	sendProblem(w, t.problem)

	return nil
}
