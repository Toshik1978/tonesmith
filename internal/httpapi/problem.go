package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	oapitypes "github.com/oapi-codegen/runtime/types"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// problemContentType is the media type of every error response (RFC 9457).
const problemContentType = "application/problem+json"

// problemType is the RFC 9457 type of every problem. "about:blank" means the problem has no meaning beyond its
// HTTP status, so its title is the status text; clients tell problems apart by the stable code instead.
const problemType = "about:blank"

// operationFailed is the log message of an operation that failed for no fault of the client.
const operationFailed = "operation failed"

// Stable machine-readable problem codes. Clients branch on them, so a code never changes meaning once released.
const (
	codeInternalError        = "internal_error"
	codeNotFound             = "not_found"
	codeMethodNotAllowed     = "method_not_allowed"
	codeInvalidRequest       = "invalid_request"
	codeMisdirectedRequest   = "misdirected_request"
	codeCrossSiteRequest     = "cross_site_request"
	codeUnsupportedMediaType = "unsupported_media_type"
	codeRequestTooLarge      = "request_too_large"
	codeNotReady             = "not_ready"
	codeUnauthenticated      = "unauthenticated"
	codeForbidden            = "forbidden"
	codeOtherUserSignedIn    = "other_user_signed_in"
	codeInvalidCredentials   = "invalid_credentials" //nolint:gosec // A problem code, not a credential.
	codeThrottled            = "throttled"
	codeBusy                 = "busy"
	codeCalibreLibrary       = "calibre_library"
	codeCalibreUnreadable    = "calibre_unreadable"
	codeSignedIn             = "signed_in"
	codeLinkGone             = "link_gone"
	codeWeakPassword         = "weak_password"
	codeInvalidDisplayName   = "invalid_display_name"
	codeInvalidProvider      = "invalid_provider"
	codeSlugTaken            = "slug_taken"
	codeInvalidLibrary       = "invalid_library"
	codeInvalidFile          = "invalid_file"
	codeSongExists           = "song_exists"
	codeSongWithoutArtist    = "song_without_artist"
	codeInvalidEntry         = "invalid_entry"
	codeInvalidSong          = "invalid_song"
	codeInvalidLink          = "invalid_link"
	codeInvalidSearchSite    = "invalid_search_site"
	codeTooMany              = "too_many"
	codeUploadOffset         = "upload_offset"
	codeUploadFinished       = "upload_finished"
	codeEntryNotChangeable   = "entry_not_changeable"
	codeCorrectionsLost      = "corrections_lost"
	codeFileMissing          = "file_missing"
	codeFolderUnreadable     = "folder_unreadable"
	codeFolderTaken          = "folder_taken"
	codeSharingUnconfirmed   = "sharing_unconfirmed"
	codeLibraryOfOtherUser   = "library_of_other_user"
	codeLibraryNotEligible   = "library_not_eligible"
	codeLibraryNotWritable   = "library_not_writable"
	codeInvalidSetting       = "invalid_setting"
	codeReconfirmation       = "reconfirmation_required"
	codeEmailTaken           = "email_taken"
	codeLastAdmin            = "last_admin"
	codeOwnAccount           = "own_account"
	codeInvalidCode          = "invalid_code"
	codeSignInExpired        = "sign_in_expired"
	codeAuthenticatorExists  = "authenticator_exists"
	codePasswordRequired     = "password_required"
	codePasswordSignInOff    = "password_sign_in_off"
	codeNoEnabledProvider    = "no_enabled_provider"
	codeAdminIdentity        = "admin_identity_required"
	codeNoSetup              = "no_setup"
	codeLastSignInMethod     = "last_sign_in_method"
	codeLimitReached         = "limit_reached"
	codePasskeyExists        = "passkey_exists"
	codePasskeyRefused       = "passkey_refused"
	codePasskeysUnavailable  = "passkeys_unavailable"
	codeNoAccess             = "no_access"
	codeExternalSignIn       = "external_sign_in"
	codeExternalRequired     = "external_sign_in_required"
	codeExternalUnavailable  = "external_sign_in_unavailable"
)

// retryAfterBusy is the Retry-After, in seconds, of the answer to a password that got no turn. Passwords take turns of
// a
// fraction of a second, so a queue that was too long for one request has moved on by then.
const retryAfterBusy = "10"

// writeProblem sends an application/problem+json response with the given status, stable code and optional
// detail, carrying the request's correlation ID. The detail is shown to the client, so it must never contain
// secrets, personal data or internal error text.
func writeProblem(w http.ResponseWriter, r *http.Request, status int, code, detail string) {
	sendProblem(w, newProblem(r.Context(), status, code, detail))
}

// sendProblem sends problem as an application/problem+json response with its status.
func sendProblem(w http.ResponseWriter, problem gen.Problem) {
	encoded, err := json.Marshal(problem)
	if err != nil {
		// A Problem holds only strings, integers and IDs, so encoding cannot fail.
		panic("encoding a problem: " + err.Error())
	}

	w.Header().Set("Content-Type", problemContentType)
	w.WriteHeader(problem.Status)
	_, _ = w.Write(encoded) // the client has gone if this fails; there is no one left to tell
}

// newProblem returns the problem with the given status, stable code and optional detail, carrying the correlation
// ID of ctx, for an operation to return as its typed error response. The detail is shown to the client, so it must
// never contain secrets, personal data or internal error text.
func newProblem(ctx context.Context, status int, code, detail string) gen.Problem {
	problem := gen.Problem{
		Type:          problemType,
		Title:         http.StatusText(status),
		Status:        status,
		Code:          gen.ProblemCode(code),
		CorrelationId: observability.CorrelationID(ctx),
	}

	if detail != "" {
		problem.Detail = &detail
	}

	return problem
}

// conflict is the 409 answer of an operation, components/responses/Conflict of the contract.
func conflict(ctx context.Context, code, detail string) gen.ConflictApplicationProblemPlusJSONResponse {
	return gen.ConflictApplicationProblemPlusJSONResponse(newProblem(ctx, http.StatusConflict, code, detail))
}

// unauthenticated is the problem for a request that has no session.
func unauthenticated(ctx context.Context) gen.Problem {
	return newProblem(ctx, http.StatusUnauthorized, codeUnauthenticated, "Sign in to continue.")
}

// passwordSignInOff is the problem for what needs a password while password sign-in is off.
func passwordSignInOff(ctx context.Context) gen.Problem {
	return newProblem(ctx, http.StatusForbidden, codePasswordSignInOff, "Password sign-in is turned off.")
}

// operationErrorHandler handles an error that an operation returned, or that sending its response raised. The
// error is logged and answered with a 500 problem that reveals nothing about the failure. When the response has
// already started, as when a streamed body fails half-way, a problem can no longer be sent: the error is logged
// and the response aborted with [http.ErrAbortHandler], so the client sees an incomplete response instead of one
// that looks whole. A request that the client abandoned (see [clientAbandoned]) is answered in the same way, but its
// error is logged at debug level only.
//
// A user whose account was deleted while their request ran ([store.ErrUserGone]), or whose session ended then
// ([auth.ErrNoSession]), has no session any more, so the answer is the 401 that their next request would get. That is
// no failure and is not logged.
//
// A password that got no turn to be checked or hashed ([auth.ErrBusy]) is a 503 that asks to try again. It is not
// logged, as anybody can cause it, unless the attempt stayed counted ([auth.ErrAttemptStillCounted]): that is a
// failure of the service, which the operator has to hear of.
func operationErrorHandler(logger *slog.Logger) func(w http.ResponseWriter, r *http.Request, err error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		if responseStarted(r) {
			logRequestFailure(r.Context(), logger, err, operationFailed,
				slog.String("error", err.Error()), slog.Bool("response_started", true))

			panic(http.ErrAbortHandler)
		}

		if errors.Is(err, store.ErrUserGone) || errors.Is(err, auth.ErrNoSession) {
			sendProblem(w, unauthenticated(r.Context()))

			return
		}

		if errors.Is(err, auth.ErrBusy) {
			if errors.Is(err, auth.ErrAttemptStillCounted) {
				logger.ErrorContext(r.Context(), operationFailed, slog.String("error", err.Error()))
			}

			w.Header().Set("Retry-After", retryAfterBusy)
			writeProblem(w, r, http.StatusServiceUnavailable, codeBusy,
				"Too many passwords are being checked right now. Try again in a moment.")

			return
		}

		logRequestFailure(r.Context(), logger, err, operationFailed, slog.String("error", err.Error()))
		writeProblem(w, r, http.StatusInternalServerError, codeInternalError, "")
	}
}

// requestErrorHandler handles a request that the generated server could not bind: a malformed path or query
// parameter or an unreadable JSON body. A body cut off by the size limit becomes a 413 problem; anything else is
// the client's mistake and becomes a 400 problem. A path or query parameter of the wrong type is reported against the
// parameter.
func requestErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	if maxBytes := new(http.MaxBytesError); errors.As(err, &maxBytes) {
		writeProblem(w, r, http.StatusRequestEntityTooLarge, codeRequestTooLarge, "")

		return
	}

	// The document's pattern for an address is looser than the check made while the body is decoded. The email is the
	// only field of the API that has that format.
	if errors.Is(err, oapitypes.ErrValidationEmail) {
		sendProblem(w, invalidRequest(r.Context(), []fieldError{{Field: "email", Message: "Enter an email address."}}))

		return
	}

	if paramErr, ok := errors.AsType[*gen.InvalidParamFormatError](err); ok {
		sendProblem(w, invalidRequest(r.Context(), []fieldError{{Field: paramErr.ParamName, Message: messageNotValid}}))

		return
	}

	writeProblem(w, r, http.StatusBadRequest, codeInvalidRequest, "The request is malformed.")
}

// notFound answers API paths that no operation matches.
func notFound(w http.ResponseWriter, r *http.Request) {
	writeProblem(w, r, http.StatusNotFound, codeNotFound, "")
}
