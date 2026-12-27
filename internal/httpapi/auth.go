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

// SignIn signs a user in with their email and password and sets the new session's cookie. An account with an
// authenticator app gets no session: the answer says that a code is needed, and its cookie names the sign-in that waits
// for one. An unknown email, a wrong password and a disabled account all get the same invalid_credentials problem, and
// an account or source that failed too often gets the throttled problem until its block ends. A request that breaks the
// contract, such as one without an email or with a password over 256 characters, is refused by the request validation
// before it gets here, so it never counts as an attempt. Every attempt that reaches the service is counted in
// auth_sign_in_total by outcome. The password and the tokens are never logged.
//
// A signed-in browser gets the new session in place of the one it has, which ends ([signInAPI.endReplaced]).
func (s *signInAPI) SignIn(ctx context.Context, request gen.SignInRequestObject) (gen.SignInResponseObject, error) {
	result, err := s.signIn.SignIn(ctx, auth.SignInInput{
		Email: string(request.Body.Email), Password: request.Body.Password, Client: clientFrom(ctx),
	})
	if err != nil {
		return s.signInRefusal(ctx, err)
	}

	if result.Started != nil {
		s.signIns.Count(observability.SignInMethodPassword, observability.SignInCodeRequired)

		return codeNeeded{cookie: s.startedCookie, started: *result.Started}, nil
	}

	s.signIns.Count(observability.SignInMethodPassword, observability.SignInSucceeded)

	if endErr := s.endReplaced(ctx); endErr != nil {
		return nil, endErr
	}

	return signedIn{cookie: s.cookie, token: result.Token, expiresAt: result.Session.AbsoluteExpiresAt}, nil
}

// FinishSignInWithCode finishes the sign-in that the cookie of the started sign-in names, with a code of the
// authenticator app or a recovery code: it sets the session cookie and removes the other one. A wrong code is a 401
// invalid_code problem, after which the sign-in goes on waiting, as it does while the account or the source is
// throttled. Without a sign-in that waits, whatever the reason, the answer is a 401 sign_in_expired problem, which
// removes the cookie. Every attempt is counted in auth_sign_in_total with the method code, one without a waiting
// sign-in as refused. The code and the tokens are never logged.
func (s *signInAPI) FinishSignInWithCode(
	ctx context.Context,
	request gen.FinishSignInWithCodeRequestObject,
) (gen.FinishSignInWithCodeResponseObject, error) {
	result, err := s.signIn.FinishWithCode(ctx, auth.CodeSignInInput{
		Token: startedTokenFrom(ctx), Code: request.Body.Code, Client: clientFrom(ctx),
	})
	if err != nil {
		return s.codeRefusal(ctx, err)
	}

	s.signIns.Count(observability.SignInMethodCode, observability.SignInSucceeded)

	if endErr := s.endReplaced(ctx); endErr != nil {
		return nil, endErr
	}

	return codeAccepted{
		cookie: s.cookie, startedCookie: s.startedCookie, token: result.Token,
		expiresAt: result.Session.AbsoluteExpiresAt,
		answer: gen.FinishSignInWithCode200JSONResponse{
			RecoveryCodeUsed: result.RecoveryCodeUsed, RecoveryCodesLeft: result.RecoveryCodesLeft,
		},
	}, nil
}

// codeRefusal counts a sign-in with a code that failed and turns its error into the problem the contract names for it,
// passing any other error on.
func (s *signInAPI) codeRefusal(ctx context.Context, err error) (gen.FinishSignInWithCodeResponseObject, error) {
	if errors.Is(err, auth.ErrWrongCode) {
		s.signIns.Count(observability.SignInMethodCode, observability.SignInInvalidCredentials)

		return gen.FinishSignInWithCode401ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				newProblem(ctx, http.StatusUnauthorized, codeInvalidCode, wrongCodeDetail),
			),
		}, nil
	}

	if errors.Is(err, auth.ErrSignInExpired) {
		s.signIns.Count(observability.SignInMethodCode, observability.SignInRefused)

		return expiredStep{
			cookie: s.startedCookie,
			problem: newProblem(ctx, http.StatusUnauthorized, codeSignInExpired,
				"The sign-in is over. Enter the password again."),
		}, nil
	}

	if errors.Is(err, auth.ErrPasswordSignInOff) {
		s.signIns.Count(observability.SignInMethodCode, observability.SignInRefused)

		return gen.FinishSignInWithCode403ApplicationProblemPlusJSONResponse(passwordSignInOff(ctx)), nil
	}

	if throttled, ok := errors.AsType[*auth.ThrottledError](err); ok {
		s.signIns.Count(observability.SignInMethodCode, observability.SignInThrottled)

		return newThrottledAnswer(ctx, s.clock, throttled, "Too many failed sign-ins. Try again later."), nil
	}

	s.signIns.Count(observability.SignInMethodCode, observability.SignInFailed)

	return nil, fmt.Errorf("signing in with a code: %w", err)
}

// operationFinishSignIn is the generated name of the second step of a password sign-in.
const operationFinishSignIn = "FinishSignInWithCode"

// startedTokenKey is the context key of the token in the cookie of a started sign-in.
type startedTokenKey struct{}

// startedTokenFrom returns the token that the request of ctx carries in the cookie of a started sign-in, or "" when it
// carries none.
func startedTokenFrom(ctx context.Context) string {
	token, ok := ctx.Value(startedTokenKey{}).(string)
	if !ok {
		return ""
	}

	return token
}

// startedSignInToken is the [gen.StrictMiddlewareFunc] that hands the token in cookie, that of a started sign-in, to
// the second step, whose operation does not see the request.
func startedSignInToken(cookie auth.SessionCookie) gen.StrictMiddlewareFunc {
	return func(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
		if operationID != operationFinishSignIn {
			return next
		}

		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			if token, ok := cookie.Token(r); ok {
				ctx = context.WithValue(ctx, startedTokenKey{}, token)
			}

			return next(ctx, w, r, request)
		}
	}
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

	if errors.Is(err, auth.ErrPasswordSignInOff) {
		s.signIns.Count(observability.SignInMethodPassword, observability.SignInRefused)

		return gen.SignIn403ApplicationProblemPlusJSONResponse(passwordSignInOff(ctx)), nil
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

// GetSignInOptions tells anyone what the sign-in page offers: signing in with a password unless the instance has
// password sign-in off, with a passkey when the instance can have passkeys, and with the enabled identity providers.
func (s *signInAPI) GetSignInOptions(
	ctx context.Context,
	_ gen.GetSignInOptionsRequestObject,
) (gen.GetSignInOptionsResponseObject, error) {
	password, err := s.signIn.Offered(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading the sign-in options: %w", err)
	}

	providers, err := s.signInProviders(ctx)
	if err != nil {
		return nil, err
	}

	return gen.GetSignInOptions200JSONResponse{
		PasswordSignIn: password, Passkeys: s.passkeySignIns.Available(), Providers: providers,
	}, nil
}

// endReplaced ends the session that the request of ctx carries, if any. The browser forgets it for the new one, so no
// sign-out would end it any more, and a copy of its cookie would go on.
func (s *signInAPI) endReplaced(ctx context.Context) error {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil //nolint:nilerr // Nobody is signed in, so there is nothing to end.
	}

	err = s.sessions.Delete(ctx, p.User.ID, p.Session.ID)
	if err != nil && !errors.Is(err, auth.ErrNoSession) {
		return fmt.Errorf("ending the replaced session: %w", err)
	}

	return nil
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

func (s signedIn) VisitFinishPasskeySignInResponse(w http.ResponseWriter) error {
	return s.VisitSignInResponse(w)
}

func (s signedIn) VisitCompleteLinkResponse(w http.ResponseWriter) error {
	return s.VisitSignInResponse(w)
}

// codeNeeded is the response of a password that needs a code too: the cookie of the started sign-in, and no session.
type codeNeeded struct {
	cookie  auth.SessionCookie
	started auth.StartedSignIn
}

func (c codeNeeded) VisitSignInResponse(w http.ResponseWriter) error {
	c.cookie.Set(w, c.started.Token, c.started.ExpiresAt)

	return gen.SignIn200JSONResponse{Next: gen.Code}.VisitSignInResponse(w) //nolint:wrapcheck // the writer's
}

func (c codeNeeded) VisitCompleteLinkResponse(w http.ResponseWriter) error {
	c.cookie.Set(w, c.started.Token, c.started.ExpiresAt)

	answer := gen.CompleteLink200JSONResponse{Next: gen.Code}

	return answer.VisitCompleteLinkResponse(w) //nolint:wrapcheck // the writer's
}

// codeAccepted is the response of a finished second step: the session cookie, and the cookie of the step removed.
type codeAccepted struct {
	cookie, startedCookie auth.SessionCookie
	token                 string
	expiresAt             time.Time
	answer                gen.FinishSignInWithCode200JSONResponse
}

func (c codeAccepted) VisitFinishSignInWithCodeResponse(w http.ResponseWriter) error {
	c.cookie.Set(w, c.token, c.expiresAt)
	c.startedCookie.Clear(w)

	return c.answer.VisitFinishSignInWithCodeResponse(w) //nolint:wrapcheck // the writer's
}

// expiredStep is the answer to a code without a sign-in that waits for it: the problem, and the cookie removed.
type expiredStep struct {
	cookie  auth.SessionCookie
	problem gen.Problem
}

func (e expiredStep) VisitFinishSignInWithCodeResponse(w http.ResponseWriter) error {
	e.cookie.Clear(w)
	sendProblem(w, e.problem)

	return nil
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
// operation that checks a password or a code, and the start of a sign-in with a passkey.
type throttledAnswer struct {
	wait    time.Duration
	problem gen.Problem
}

// newThrottledAnswer returns the answer to a password or a code that throttled refused unchecked, with the given
// detail.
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

func (t throttledAnswer) VisitStartPasskeySignInResponse(w http.ResponseWriter) error {
	return t.send(w)
}

func (t throttledAnswer) VisitFinishSignInWithCodeResponse(w http.ResponseWriter) error {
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
