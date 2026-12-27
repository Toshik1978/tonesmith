package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/passkey"
)

// MaxCredentialBodyBytes is the largest body of a request that carries the answer of a device, far less than
// [MaxRequestBodyBytes]: such an answer is a few kilobytes, and anybody can send one to the sign-in.
const MaxCredentialBodyBytes = 64 << 10

// retryAfterTooManySignIns is how long a client with too many sign-ins in progress is told to wait. A place is free as
// soon as one of them finishes or expires, which cannot be told in advance.
const retryAfterTooManySignIns = time.Minute

// The log entries of a refused answer of a device.
const (
	passkeySignInRefused   = "passkey sign-in refused"
	passkeyAdditionRefused = "passkey addition refused"
)

// credentialOperations are the routes, as the mux names them, whose body carries the answer of a device.
//
//nolint:gochecknoglobals // A read-only lookup table.
var credentialOperations = map[string]bool{
	"POST /api/v1/auth/passkey/finish": true,
	"POST /api/v1/me/passkeys":         true,
}

// limitCredentialBodies is the [gen.MiddlewareFunc] that bounds the body of a request with a credential by
// [MaxCredentialBodyBytes]. A body over it gets a 413 problem, at once when Content-Length announces it and when it is
// read otherwise. It runs after the mux, which names the route, and before anything reads the body.
func limitCredentialBodies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if credentialOperations[r.Pattern] {
			if r.ContentLength > MaxCredentialBodyBytes {
				writeProblem(w, r, http.StatusRequestEntityTooLarge, codeRequestTooLarge, "")

				return
			}

			r.Body = http.MaxBytesReader(w, r.Body, MaxCredentialBodyBytes)
		}

		next.ServeHTTP(w, r)
	})
}

// logRefusedPasskey writes the entry message with why err refused the answer of a device, which the client is not told.
// The text of err is the service's own (see [passkey.ErrRefused]), so it holds nothing that the client chose.
func logRefusedPasskey(ctx context.Context, logger *slog.Logger, message string, err error) {
	logger.InfoContext(ctx, message, slog.String("error", err.Error()))
}

// StartPasskeySignIn starts a sign-in with any passkey of the service and returns what the browser asks the device for.
// It asks for no email address. An instance that cannot have passkeys gets a 409 passkeys_unavailable problem, and a
// client whose address has too many sign-ins in progress a 429 throttled problem.
//
// It does not look at the session the request may carry.
func (s *signInAPI) StartPasskeySignIn(
	ctx context.Context,
	_ gen.StartPasskeySignInRequestObject,
) (gen.StartPasskeySignInResponseObject, error) {
	started, err := s.passkeySignIns.StartSignIn(ctx, clientFrom(ctx))

	switch {
	case errors.Is(err, passkey.ErrUnavailable):
		return gen.StartPasskeySignIn409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: gen.ConflictApplicationProblemPlusJSONResponse(
				passkeysUnavailable(ctx),
			),
		}, nil
	case errors.Is(err, passkey.ErrTooManySignIns):
		s.signIns.Count(observability.SignInMethodPasskey, observability.SignInThrottled)

		return throttledAnswer{
			wait: retryAfterTooManySignIns,
			problem: newProblem(ctx, http.StatusTooManyRequests, codeThrottled,
				"Too many sign-ins are in progress. Try again later."),
		}, nil
	case err != nil:
		s.signIns.Count(observability.SignInMethodPasskey, observability.SignInFailed)

		return nil, fmt.Errorf("starting a sign-in with a passkey: %w", err)
	}

	options, err := optionsOf(started)
	if err != nil {
		return nil, err
	}

	return gen.StartPasskeySignIn200JSONResponse{CeremonyId: started.ID, Options: options}, nil
}

// FinishPasskeySignIn finishes the sign-in that the ceremony names with the answer of the device and sets the
// session's cookie, in place of one the browser may have, whose session ends. Every refused answer is the same 401
// passkey_refused
// problem, and why is in the log only. An instance that cannot have passkeys gets a 409 passkeys_unavailable problem.
func (s *signInAPI) FinishPasskeySignIn(
	ctx context.Context,
	request gen.FinishPasskeySignInRequestObject,
) (gen.FinishPasskeySignInResponseObject, error) {
	credential, err := json.Marshal(request.Body.Credential)
	if err != nil {
		return nil, fmt.Errorf("encoding the credential: %w", err)
	}

	result, err := s.passkeySignIns.FinishSignIn(ctx, passkey.SignInInput{
		CeremonyID: request.Body.CeremonyId, Credential: credential, Client: clientFrom(ctx),
	})

	switch {
	case errors.Is(err, passkey.ErrRefused):
		s.signIns.Count(observability.SignInMethodPasskey, observability.SignInInvalidCredentials)
		logRefusedPasskey(ctx, s.signInLog, passkeySignInRefused, err)

		return gen.FinishPasskeySignIn401ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				passkeyRefused(ctx, http.StatusUnauthorized),
			),
		}, nil
	case errors.Is(err, passkey.ErrUnavailable):
		return gen.FinishPasskeySignIn409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: gen.ConflictApplicationProblemPlusJSONResponse(
				passkeysUnavailable(ctx),
			),
		}, nil
	case err != nil:
		s.signIns.Count(observability.SignInMethodPasskey, observability.SignInFailed)

		return nil, fmt.Errorf("signing in with a passkey: %w", err)
	}

	s.signIns.Count(observability.SignInMethodPasskey, observability.SignInSucceeded)

	if endErr := s.endReplaced(ctx); endErr != nil {
		return nil, endErr
	}

	return signedIn{cookie: s.cookie, token: result.Token, expiresAt: result.Session.AbsoluteExpiresAt}, nil
}

// StartPasskey starts adding a passkey and returns what the browser asks the device for. It needs a sign-in within the
// last five minutes (403 reconfirmation_required); a user with the most passkeys allowed gets a 409 limit_reached
// problem, and an instance that cannot have passkeys a 409 passkeys_unavailable problem.
func (a *accountAPI) StartPasskey(
	ctx context.Context,
	_ gen.StartPasskeyRequestObject,
) (gen.StartPasskeyResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	started, err := a.passkeys.Start(ctx, p.User.ID, p.Session.ID)
	if err != nil {
		problem, ok := passkeyProblem(ctx, err)
		if !ok {
			return nil, fmt.Errorf("starting to add a passkey: %w", err)
		}

		return gen.StartPasskeydefaultApplicationProblemPlusJSONResponse{Body: problem, StatusCode: problem.Status}, nil
	}

	options, err := optionsOf(started)
	if err != nil {
		return nil, err
	}

	return gen.StartPasskey200JSONResponse{CeremonyId: started.ID, Options: options}, nil
}

// AddPasskey adds the passkey that the device made for the ceremony of this session, under the name given. An answer
// that does not hold is a 422 passkey_refused problem, whose cause is in the log only, and a passkey in use already a
// 409 passkey_exists problem. The refusals of [accountAPI.StartPasskey] can come here too.
func (a *accountAPI) AddPasskey(
	ctx context.Context,
	request gen.AddPasskeyRequestObject,
) (gen.AddPasskeyResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	credential, err := json.Marshal(request.Body.Credential)
	if err != nil {
		return nil, fmt.Errorf("encoding the credential: %w", err)
	}

	added, err := a.passkeys.Finish(ctx, passkey.FinishInput{
		UserID: p.User.ID, SessionID: p.Session.ID, CeremonyID: request.Body.CeremonyId, Credential: credential,
		Name: request.Body.Name, Client: clientFrom(ctx),
	})
	if err != nil {
		if errors.Is(err, passkey.ErrRefused) {
			logRefusedPasskey(ctx, a.accountLog, passkeyAdditionRefused, err)
		}

		problem, ok := passkeyProblem(ctx, err)
		if !ok {
			return nil, fmt.Errorf("adding a passkey: %w", err)
		}

		return gen.AddPasskeydefaultApplicationProblemPlusJSONResponse{Body: problem, StatusCode: problem.Status}, nil
	}

	return gen.AddPasskey201JSONResponse(passkeyOf(added)), nil
}

// RenamePasskey renames a passkey of the signed-in user. One that is not theirs is a 404 not_found problem, as is one
// that does not exist.
func (a *accountAPI) RenamePasskey(
	ctx context.Context,
	request gen.RenamePasskeyRequestObject,
) (gen.RenamePasskeyResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	renamed, err := a.passkeys.Rename(ctx, p.User.ID, request.Id, request.Body.Name)
	if err != nil {
		problem, ok := passkeyProblem(ctx, err)
		if !ok {
			return nil, fmt.Errorf("renaming a passkey: %w", err)
		}

		return gen.RenamePasskeydefaultApplicationProblemPlusJSONResponse{
			Body: problem, StatusCode: problem.Status,
		}, nil
	}

	return gen.RenamePasskey200JSONResponse(passkeyOf(renamed)), nil
}

// RemovePasskey removes a passkey of the signed-in user. It needs a sign-in within the last five minutes (403
// reconfirmation_required), and is a 409 last_sign_in_method problem when the user would have no way left to sign in.
// A passkey that is not theirs is a 404 not_found problem, as is one that does not exist.
func (a *accountAPI) RemovePasskey(
	ctx context.Context,
	request gen.RemovePasskeyRequestObject,
) (gen.RemovePasskeyResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	if err = a.passkeys.Remove(ctx, p.User.ID, p.Session.ID, request.Id, clientFrom(ctx)); err != nil {
		problem, ok := passkeyProblem(ctx, err)
		if !ok {
			return nil, fmt.Errorf("removing a passkey: %w", err)
		}

		return gen.RemovePasskeydefaultApplicationProblemPlusJSONResponse{
			Body: problem, StatusCode: problem.Status,
		}, nil
	}

	return gen.RemovePasskey204Response{}, nil
}

// passkeyProblem turns a refusal of the passkey service, or of the removal of the password, into the problem the
// contract names for it, and reports false for any other error. An [auth.ErrNoSession] is none of them: it is answered
// as a request without a session is.
func passkeyProblem(ctx context.Context, err error) (gen.Problem, bool) {
	switch {
	case errors.Is(err, passkey.ErrUnavailable):
		return passkeysUnavailable(ctx), true
	case errors.Is(err, passkey.ErrLimitReached):
		return newProblem(ctx, http.StatusConflict, codeLimitReached, "You have the most passkeys allowed."), true
	case errors.Is(err, passkey.ErrRefused):
		return passkeyRefused(ctx, http.StatusUnprocessableEntity), true
	case errors.Is(err, passkey.ErrExists):
		return newProblem(ctx, http.StatusConflict, codePasskeyExists, "This passkey is in use already."), true
	case errors.Is(err, passkey.ErrInvalidName):
		return invalidRequest(ctx, []fieldError{{
			Field: "name", Message: "Enter a name of 1 to 80 characters without control characters.",
		}}), true
	case errors.Is(err, passkey.ErrNotFound):
		return newProblem(ctx, http.StatusNotFound, codeNotFound, "No such passkey."), true
	case errors.Is(err, auth.ErrLastSignInMethod):
		return newProblem(ctx, http.StatusConflict, codeLastSignInMethod,
			"This is your last way to sign in. Add another one first."), true
	case errors.Is(err, auth.ErrReconfirmationRequired):
		return newProblem(ctx, http.StatusForbidden, codeReconfirmation,
			"Sign in again to change this; the last sign-in was too long ago."), true
	default:
		return gen.Problem{}, false
	}
}

// passkeysUnavailable is the problem of an instance whose host name cannot have passkeys.
func passkeysUnavailable(ctx context.Context) gen.Problem {
	return newProblem(ctx, http.StatusConflict, codePasskeysUnavailable,
		"Passkeys need the instance to have a domain name.")
}

// passkeyRefused is the one answer to every answer of a device that does not hold, whatever the cause.
func passkeyRefused(ctx context.Context, status int) gen.Problem {
	return newProblem(ctx, status, codePasskeyRefused, "The passkey was not accepted.")
}

// passkeyOf returns a passkey as the contract describes it.
func passkeyOf(p passkey.Passkey) gen.Passkey {
	return gen.Passkey{Id: p.ID, Name: p.Name, CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt}
}

// optionsOf returns the options of a ceremony as the object the contract describes.
func optionsOf(c passkey.Ceremony) (map[string]any, error) {
	var options map[string]any
	if err := json.Unmarshal(c.Options, &options); err != nil {
		return nil, fmt.Errorf("decoding the options of a ceremony: %w", err)
	}

	return options, nil
}
