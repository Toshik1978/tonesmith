package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/oidc"
)

// Where the browser's way to a provider and back ends: in the application, or on the sign-in page with the code of what
// went wrong. They are all the places it can end besides the provider itself: nothing of a request chooses one.
const (
	signedInLocation = "/"
	linkedLocation   = "/settings/identities"
	failedLocation   = "/sign-in?error="
)

// The codes a sign-in that failed sends to the sign-in page, in the error query parameter, besides those it shares with
// the problems. Like problem codes, they are stable: the web app tells the user what happened by them.
const (
	failureFlowGone        = "flow_gone"
	failureSessionRequired = "session_required"
	failureSignedIn        = "signed_in"
	failureProviderDenied  = "provider_denied"
	failureProviderDown    = "provider_unavailable"
	failureProviderUnknown = "provider_not_found"
	failureNotVerified     = "not_verified"
	failureSignInRefused   = "sign_in_refused"
	failureLinkedElsewhere = "identity_linked_elsewhere"
	failureAlreadyLinked   = "provider_already_linked"
)

// The operations that are handed what they cannot read from the request themselves.
const (
	operationStartOidc    = "StartOidc"
	operationOidcCallback = "OidcCallback"
)

// callbackFailure is how a failed callback is reported: the code the sign-in page gets, the outcome a sign-in or an
// invite counts as in auth_sign_in_total and, for a failure of the provider, the class it is logged as.
type callbackFailure struct {
	err     error
	code    string
	outcome observability.SignInOutcome
	// class is empty unless the provider failed.
	class string
}

// callbackFailures are the ways a callback fails, by the error of [oidc.Flows.Finish] that tells it. A start that
// fails at the provider is reported the same way, by the error of [oidc.Flows.Start]. An error that matches more than
// one entry gets the first: [oidc.ErrClientSecretMissing] and [oidc.ErrTokenEndpointRedirected] also match
// [oidc.ErrProviderUnavailable], so they stand before it.
func callbackFailures() []callbackFailure {
	const (
		noSecret    = "client_secret_missing"
		redirected  = "token_endpoint_redirected"
		down        = "provider_unavailable"
		refused     = observability.SignInRefused
		notVerified = observability.SignInInvalidCredentials
		unavailable = observability.SignInProviderUnavailable
	)

	return []callbackFailure{
		{err: oidc.ErrProviderNotFound, code: failureFlowGone, outcome: refused},
		{err: oidc.ErrFlowGone, code: failureFlowGone, outcome: refused},
		{err: oidc.ErrSessionRequired, code: failureSessionRequired, outcome: refused},
		{err: oidc.ErrSignedIn, code: failureSignedIn, outcome: refused},
		{err: oidc.ErrProviderDenied, code: failureProviderDenied, outcome: refused},
		{err: oidc.ErrClientSecretMissing, code: failureProviderDown, outcome: unavailable, class: noSecret},
		{err: oidc.ErrTokenEndpointRedirected, code: failureProviderDown, outcome: unavailable, class: redirected},
		{err: oidc.ErrProviderUnavailable, code: failureProviderDown, outcome: unavailable, class: down},
		{err: oidc.ErrCodeRejected, code: failureNotVerified, outcome: notVerified, class: "code_rejected"},
		{err: oidc.ErrInvalidIDToken, code: failureNotVerified, outcome: notVerified, class: "invalid_id_token"},
		{err: oidc.ErrStateMismatch, code: failureNotVerified, outcome: notVerified, class: "state_mismatch"},
		{err: oidc.ErrSignInRefused, code: failureSignInRefused, outcome: refused},
		{err: oidc.ErrIdentityLinkedElsewhere, code: failureLinkedElsewhere, outcome: refused},
		{err: oidc.ErrProviderAlreadyLinked, code: failureAlreadyLinked, outcome: refused},
		{err: accounts.ErrLinkGone, code: codeLinkGone, outcome: refused},
		{err: accounts.ErrAccountExists, code: codeEmailTaken, outcome: refused},
	}
}

// failureOf returns how the failed callback whose error is err is reported. An unexpected error, such as a failure
// of the database, is an internal_error.
func failureOf(err error) callbackFailure {
	for _, failure := range callbackFailures() {
		if errors.Is(err, failure.err) {
			return failure
		}
	}

	return callbackFailure{err: err, code: codeInternalError, outcome: observability.SignInFailed}
}

// ListSignInProviders lists the enabled identity providers for the sign-in and invite pages, to anyone. It reads
// the stored configuration only, so a provider that cannot be reached changes nothing here.
func (s *signInAPI) ListSignInProviders(
	ctx context.Context,
	_ gen.ListSignInProvidersRequestObject,
) (gen.ListSignInProvidersResponseObject, error) {
	list, err := s.signInProviders(ctx)
	if err != nil {
		return nil, err
	}

	return gen.ListSignInProviders200JSONResponse(list), nil
}

// signInProviders returns the enabled identity providers as the sign-in and invite pages show them.
func (s *signInAPI) signInProviders(ctx context.Context) ([]gen.PublicProvider, error) {
	enabled, err := s.providers.Enabled(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the sign-in providers: %w", err)
	}

	list := make([]gen.PublicProvider, len(enabled))
	for i, provider := range enabled {
		list[i] = gen.PublicProvider{Slug: provider.Slug, DisplayName: provider.DisplayName}
	}

	return list, nil
}

// StartOidc starts a sign-in at an enabled provider and sends the browser there: to sign in, to link an identity to
// the signed-in user's account, or to complete the open invite whose token the invite cookie holds. The address names
// no invite, for it reaches the logs of proxies and the history of the browser: whoever read an invite's ID there could
// otherwise join with it in their own browser. The response sets the flow cookie, which binds the sign-in to this
// browser: its callback is refused anywhere else, so that nobody can sign a victim's browser in to their own account
// (login CSRF).
//
// The browser navigated here, so what keeps the sign-in from starting sends it to the sign-in page with the code in the
// error query parameter, like a failed callback, and sets no cookie ([linkedSignInAPI.startRefusal]). A link that no
// page of this instance asked for, or that a page of another user asked for, is refused before anything is looked up,
// and
// so is an invite that no page of this instance asked for.
// A sign-in in a browser that is signed in goes to the home page instead, whatever the provider, with nothing stored,
// set or counted ([oidc.ErrAlreadySignedIn]).
func (s *linkedSignInAPI) StartOidc(
	ctx context.Context,
	request gen.StartOidcRequestObject,
) (gen.StartOidcResponseObject, error) {
	input := oidc.StartInput{
		ProviderSlug: request.Provider,
		Intent:       oidc.Intent(request.Params.Intent),
		Session:      sessionFrom(ctx),
		Client:       clientFrom(ctx),
	}

	if input.Intent == oidc.IntentLink && !startedOnOwnPage(ctx) {
		return refusedStart{location: failedLocation + foreignLinkCode(input.Session)}, nil
	}

	if input.Intent == oidc.IntentLink && !linkMeantFor(ctx, request.Params.ExpectedUser) {
		return refusedStart{location: failedLocation + codeOtherUserSignedIn}, nil
	}

	if input.Intent == oidc.IntentInvite {
		// As with a link, the identity at the provider may be somebody else's, who would then own the account.
		if !startedOnOwnPage(ctx) {
			return refusedStart{location: failedLocation + codeCrossSiteRequest}, nil
		}

		input.InviteToken = inviteTokenFrom(ctx)
	}

	authURL, state, err := s.flows.Start(ctx, input)
	if errors.Is(err, oidc.ErrAlreadySignedIn) {
		return refusedStart{location: signedInLocation}, nil
	}

	if err != nil {
		return s.startRefusal(ctx, input, err)
	}

	return startedFlow{
		cookie: s.flowCookie, state: state, expiresAt: s.flowClock.Now().Add(oidc.FlowLifetime), location: authURL,
	}, nil
}

// linkMeantFor reports whether a link may start for the signed-in user of ctx: the page that started it names that user
// in expected, or names nobody, as a link of a program does. A tab can stay open while another user signs in in the
// same browser, and the identity linked from it would become a way into that user's account. Without a session there
// is nobody to compare with, and the start answers as it does without expected.
func linkMeantFor(ctx context.Context, expected *string) bool {
	p, err := principalFrom(ctx)
	if err != nil || expected == nil {
		return true
	}

	return names(*expected, p.User.ID)
}

// foreignLinkCode is the code for a link that was not started on a page of this instance ([fromOwnPage]), in a browser
// with session. Another site can send a browser here, and the identity which that browser has at the provider may be
// somebody else's, who could sign in to the account from then on. So the link is refused before the provider is looked
// up: nothing is stored, the provider is not contacted, and the answer says nothing about it. A browser without a
// session has no account to protect and is told to sign in first, as everywhere.
func foreignLinkCode(session *auth.Session) string {
	if session == nil {
		return failureSessionRequired
	}

	return codeCrossSiteRequest
}

// startRefusal turns an error of [oidc.Flows.Start] for input into the redirect to the sign-in page, with the code
// of what went wrong, that the contract names for it, and passes any other error on. A provider that failed is
// logged, by the class of the failure, and counted as a failed sign-in unless input is a link; a start that its client
// gave up while it waited ([clientAbandoned]) counts as not completed, for it says nothing about the provider. Too many
// sign-ins in progress are counted as throttled in the same way, but neither logged nor recorded as a security event:
// that would give whoever floods this endpoint another place to fill. The other refusals are not counted, for nothing
// was attempted.
func (s *linkedSignInAPI) startRefusal(
	ctx context.Context,
	input oidc.StartInput,
	err error,
) (gen.StartOidcResponseObject, error) {
	var code string

	switch {
	case errors.Is(err, oidc.ErrProviderNotFound):
		code = failureProviderUnknown
	case errors.Is(err, oidc.ErrSessionRequired):
		code = failureSessionRequired
	case errors.Is(err, auth.ErrReconfirmationRequired):
		code = codeReconfirmation
	case errors.Is(err, oidc.ErrSignedIn):
		code = failureSignedIn
	case errors.Is(err, accounts.ErrLinkGone):
		code = codeLinkGone
	case errors.Is(err, oidc.ErrProviderUnavailable):
		failure := failureOf(err)
		s.logProviderFailure(ctx, input.ProviderSlug, failure.class, err)

		outcome := failure.outcome
		if clientAbandoned(ctx, err) {
			outcome = observability.SignInFailed
		}

		s.countLinkedSignIn(input.Intent, outcome)

		code = failure.code
	case errors.Is(err, oidc.ErrTooManyFlows):
		s.countLinkedSignIn(input.Intent, observability.SignInThrottled)

		code = codeThrottled
	default:
		return nil, fmt.Errorf("starting a sign-in at a provider: %w", err)
	}

	return refusedStart{location: failedLocation + code}, nil
}

// OidcCallback finishes the sign-in that the provider sends the browser back with. It refuses a callback that does not
// come back to the browser that started it, without redeeming the code: the state must match the flow cookie. A
// sign-in or an invite sets the new session's cookie and sends the browser into the application; a link sends it to the
// linked identities. Any failure sends it to the sign-in page with the code of what went wrong (callbackFailures). A
// sign-in that comes back to a browser that signed in meanwhile goes to the home page, also when another of its tabs
// has used up the flow cookie: the session stays, and nothing is counted ([oidc.ErrAlreadySignedIn]).
//
// The flow cookie is removed only when it holds the state of this callback: one of another flow stays, for that flow
// may still be in progress in another tab. Sign-ins and invites are counted in auth_sign_in_total, and so is a
// callback that matches no sign-in in progress, as refused, whatever it was for. Nothing of the callback is logged.
// A callback is finished even when its client hangs up; one that did and then found the provider unavailable counts
// as not completed, like every sign-in whose client has gone.
func (s *linkedSignInAPI) OidcCallback(
	ctx context.Context,
	request gen.OidcCallbackRequestObject,
) (gen.OidcCallbackResponseObject, error) {
	slug, state := request.Provider, request.Params.State
	bound := boundTo(ctx, state)
	finished := finishedFlow{
		flowCookie: s.flowCookie, bound: bound, sessionCookie: s.linkedSession, inviteCookie: s.joinCookie,
	}

	input := oidc.CallbackInput{
		ProviderSlug: slug, State: state, Session: sessionFrom(ctx), Bound: bound, Client: clientFrom(ctx),
	}
	if request.Params.Code != nil {
		input.Code = *request.Params.Code
	}

	if request.Params.Error != nil {
		input.Error = *request.Params.Error
	}

	completion, err := s.flows.Finish(ctx, input)
	if errors.Is(err, oidc.ErrAlreadySignedIn) {
		finished.location = signedInLocation

		return finished, nil
	}

	if err != nil {
		failure := failureOf(err)

		outcome := failure.outcome
		// The exchange goes on without the client, so its error never is the client's cancellation ([clientAbandoned]).
		if outcome == observability.SignInProviderUnavailable && errors.Is(ctx.Err(), context.Canceled) {
			outcome = observability.SignInFailed
		}

		s.countLinkedSignIn(completion.Intent, outcome)
		s.logCallbackFailure(ctx, slug, failure, err)

		finished.location = failedLocation + failure.code

		return finished, nil
	}

	s.countLinkedSignIn(completion.Intent, observability.SignInSucceeded)

	if completion.Intent == oidc.IntentLink {
		finished.location = linkedLocation
	} else {
		finished.location = signedInLocation
		finished.token, finished.expiresAt = completion.Token, completion.Session.AbsoluteExpiresAt
		finished.inviteUsed = completion.Intent == oidc.IntentInvite
	}

	return finished, nil
}

// logCallbackFailure logs the failure of the callback for the provider slug, whose error is err and which failureOf
// described as failure: by its class only for a provider, and an unexpected error in full. A refusal of the person or
// of the browser is not logged, as anybody can repeat it.
func (s *linkedSignInAPI) logCallbackFailure(ctx context.Context, slug string, failure callbackFailure, err error) {
	switch {
	case failure.class != "":
		s.logProviderFailure(ctx, slug, failure.class, err)
	case failure.code == codeInternalError:
		logRequestFailure(ctx, s.linkedLog, err, "sign-in at a provider failed", slog.String("error", err.Error()))
	}
}

// logProviderFailure logs that the provider slug failed, by the class of the failure only: the error's text may
// name the provider's endpoints, and nothing of the callback may be logged. Anybody can make a sign-in fail again and
// again, so the entries of one provider and class are limited ([observability.LogLimiter]); auth_sign_in_total counts
// each failure. Slug must name a configured provider, which every failure with a class is about.
//
// A sign-in that the client abandoned while it waited for the provider (err, see [clientAbandoned]) says nothing about
// the provider: it is logged at debug level, and does not use up the allowance of entries, which anybody could else
// use to hide a failure of the provider by cancelling requests first.
func (s *linkedSignInAPI) logProviderFailure(ctx context.Context, slug, class string, err error) {
	const message = "identity provider failed"

	attrs := []any{slog.String("provider", slug), slog.String("error_class", class)}

	if clientAbandoned(ctx, err) {
		s.linkedLog.DebugContext(ctx, message, attrs...)

		return
	}

	if s.warnings.Allow(slug + " " + class) {
		s.linkedLog.WarnContext(ctx, message, attrs...)
	}
}

// countLinkedSignIn counts a sign-in or an invite in auth_sign_in_total with outcome. A link signs nobody in and is
// not counted. A callback whose flow is unknown has no intent: it cannot be told from a sign-in, so it counts.
func (s *linkedSignInAPI) countLinkedSignIn(intent oidc.Intent, outcome observability.SignInOutcome) {
	if intent != oidc.IntentLink {
		s.linkedSignIns.Count(observability.SignInMethodOIDC, outcome)
	}
}

// ListMyIdentities lists the identities linked to the signed-in user's account, and nobody else's.
func (s *linkedSignInAPI) ListMyIdentities(
	ctx context.Context,
	_ gen.ListMyIdentitiesRequestObject,
) (gen.ListMyIdentitiesResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	identities, err := s.flows.Identities(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the linked identities: %w", err)
	}

	list := make(gen.ListMyIdentities200JSONResponse, len(identities))
	for i, identity := range identities {
		list[i] = gen.LinkedIdentity{
			Id:           identity.ID,
			ProviderSlug: identity.ProviderSlug,
			ProviderName: identity.ProviderName,
			EmailHint:    identity.EmailHint,
			LinkedAt:     identity.LinkedAt,
			LastUsedAt:   identity.LastUsedAt,
		}
	}

	return list, nil
}

// UnlinkIdentity unlinks one of the signed-in user's identities. Another user's identity, or an unknown one, is a 404
// not_found problem; the only way the user has left to sign in, where a password does not count while password sign-in
// is off, a 409 last_sign_in_method problem. It needs a sign-in within the last five minutes (403
// reconfirmation_required).
func (s *linkedSignInAPI) UnlinkIdentity(
	ctx context.Context,
	request gen.UnlinkIdentityRequestObject,
) (gen.UnlinkIdentityResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = s.flows.Unlink(ctx, p.Session, request.Id, clientFrom(ctx))
	if err == nil {
		return gen.UnlinkIdentity204Response{}, nil
	}

	var problem gen.Problem

	switch {
	case errors.Is(err, oidc.ErrIdentityNotFound):
		problem = newProblem(ctx, http.StatusNotFound, codeNotFound, "You have no linked identity with this ID.")
	case errors.Is(err, auth.ErrLastSignInMethod):
		problem = newProblem(ctx, http.StatusConflict, codeLastSignInMethod,
			"This is your last way to sign in. Add another one first.")
	case errors.Is(err, auth.ErrReconfirmationRequired):
		problem = newProblem(ctx, http.StatusForbidden, codeReconfirmation,
			"Sign in again to unlink an identity; the last sign-in was too long ago.")
	default:
		return nil, fmt.Errorf("unlinking an identity: %w", err)
	}

	return gen.UnlinkIdentitydefaultApplicationProblemPlusJSONResponse{Body: problem, StatusCode: problem.Status}, nil
}

// AdminListProviders lists every identity provider for administrators, the disabled ones included, with whether
// its client secret is set but never the secret, and the redirect URI to register at the provider.
func (a *adminAPI) AdminListProviders(
	ctx context.Context,
	_ gen.AdminListProvidersRequestObject,
) (gen.AdminListProvidersResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	views, err := a.adminProviders.List(ctx, admin.User.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the identity providers: %w", err)
	}

	list := make(gen.AdminListProviders200JSONResponse, len(views))
	for i := range views {
		list[i] = providerOf(&views[i])
	}

	return list, nil
}

// AdminCreateProvider adds an identity provider, storing its client secret encrypted, and records
// provider_changed. An invalid configuration gets a 422 invalid_provider problem naming the fields, and a slug
// another provider has a 409 slug_taken problem. The client secret is never returned or logged.
func (a *adminAPI) AdminCreateProvider(
	ctx context.Context,
	request gen.AdminCreateProviderRequestObject,
) (gen.AdminCreateProviderResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	body := request.Body

	view, err := a.adminProviders.Create(ctx, admin.User.ID, body.Issuer, providerInput(&gen.ProviderUpdate{
		Slug: body.Slug, DisplayName: body.DisplayName, ClientId: body.ClientId, ClientSecret: body.ClientSecret,
		Scopes: body.Scopes, Enabled: &body.Enabled,
	}), clientFrom(ctx))
	if err != nil {
		problem, ok := providerProblem(ctx, err)
		if !ok {
			return nil, fmt.Errorf("adding an identity provider: %w", err)
		}

		return gen.AdminCreateProviderdefaultApplicationProblemPlusJSONResponse{
			Body: problem, StatusCode: problem.Status,
		}, nil
	}

	return gen.AdminCreateProvider201JSONResponse(providerOf(&view)), nil
}

// AdminPutProvider replaces an identity provider's configuration but its issuer, which the request does not carry,
// keeping the stored client secret unless a new one is given, and records provider_changed. Besides the problems of
// AdminCreateProvider, an unknown ID gets a 404 problem, and disabling the provider a 409 password_sign_in_off problem
// while it is the last enabled provider and password sign-in is off, and a 409 last_sign_in_method problem while it is
// some user's only way to sign in. A request that names an issuer is refused by the request validator.
func (a *adminAPI) AdminPutProvider(
	ctx context.Context,
	request gen.AdminPutProviderRequestObject,
) (gen.AdminPutProviderResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	view, err := a.adminProviders.Update(ctx, admin.User.ID, request.Id, providerInput(request.Body), clientFrom(ctx))
	if err != nil {
		problem, ok := providerProblem(ctx, err)
		if !ok {
			return nil, fmt.Errorf("changing an identity provider: %w", err)
		}

		return gen.AdminPutProviderdefaultApplicationProblemPlusJSONResponse{
			Body: problem, StatusCode: problem.Status,
		}, nil
	}

	return gen.AdminPutProvider200JSONResponse(providerOf(&view)), nil
}

// AdminDeleteProvider removes an identity provider, the identities linked through it and its client secret, and
// records provider_changed. An unknown ID gets a 404 problem, the last enabled provider while password sign-in is off
// a 409 password_sign_in_off problem, and a provider that is some user's only way to sign in a 409
// last_sign_in_method problem: removing it would lock the user out.
func (a *adminAPI) AdminDeleteProvider(
	ctx context.Context,
	request gen.AdminDeleteProviderRequestObject,
) (gen.AdminDeleteProviderResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = a.adminProviders.Delete(ctx, admin.User.ID, request.Id, clientFrom(ctx))
	if err == nil {
		return gen.AdminDeleteProvider204Response{}, nil
	}

	problem, ok := providerProblem(ctx, err)
	if !ok {
		return nil, fmt.Errorf("removing an identity provider: %w", err)
	}

	return gen.AdminDeleteProviderdefaultApplicationProblemPlusJSONResponse{
		Body: problem, StatusCode: problem.Status,
	}, nil
}

// providerProblem returns the problem for an error of the provider administration that the administrator caused,
// and false for any other error. The messages never repeat the client secret.
func providerProblem(ctx context.Context, err error) (gen.Problem, bool) {
	if invalid, ok := errors.AsType[oidc.InvalidProviderError](err); ok {
		fields := make([]fieldError, 0, len(invalid))
		for _, name := range invalid.Fields() {
			fields = append(fields, fieldError{Field: name, Message: invalid[name]})
		}

		return fieldProblem(ctx, http.StatusUnprocessableEntity, codeInvalidProvider,
			"Some fields of the identity provider are not valid.", fields), true
	}

	switch {
	case errors.Is(err, oidc.ErrProviderNotFound):
		return newProblem(ctx, http.StatusNotFound, codeNotFound, "No identity provider has this ID."), true
	case errors.Is(err, oidc.ErrSlugTaken):
		return newProblem(ctx, http.StatusConflict, codeSlugTaken, "Another identity provider has this slug."), true
	case errors.Is(err, auth.ErrLastSignInMethod):
		return newProblem(ctx, http.StatusConflict, codeLastSignInMethod, "Some users have no way to sign in but "+
			"this provider. They must link another provider or add a passkey or a password first."), true
	case errors.Is(err, auth.ErrPasswordSignInOff):
		return newProblem(ctx, http.StatusConflict, codePasswordSignInOff, "This is the last enabled identity "+
			"provider and password sign-in is turned off. Turn password sign-in on first."), true
	default:
		return gen.Problem{}, false
	}
}

// providerInput returns the configuration an administrator sent, but the issuer, which only a new provider has.
func providerInput(body *gen.ProviderUpdate) oidc.ProviderInput {
	input := oidc.ProviderInput{
		Slug:         body.Slug,
		DisplayName:  body.DisplayName,
		ClientID:     body.ClientId,
		ClientSecret: body.ClientSecret,
		Enabled:      body.Enabled,
	}

	if body.Scopes != nil {
		input.Scopes = *body.Scopes
	}

	return input
}

// providerOf returns view as the Provider of the contract.
func providerOf(view *oidc.ProviderView) gen.Provider {
	return gen.Provider{
		Id:              view.ID,
		Slug:            view.Slug,
		DisplayName:     view.DisplayName,
		Issuer:          view.Issuer,
		ClientId:        view.ClientID,
		Scopes:          view.Scopes,
		Enabled:         view.Enabled,
		ClientSecretSet: view.ClientSecretSet,
		RedirectUri:     new(view.RedirectURI),
	}
}

// sessionFrom returns the session of the signed-in user of the request of ctx, or nil when it carries none.
func sessionFrom(ctx context.Context) *auth.Session {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil
	}

	return &p.Session
}

type flowStateKey struct{}

// flowState is the [gen.StrictMiddlewareFunc] that hands the state in cookie, the flow cookie, to the callback, which
// cannot see the request's cookies itself.
func flowState(cookie auth.SessionCookie) gen.StrictMiddlewareFunc {
	return handCookie(cookie, operationOidcCallback, flowStateKey{})
}

// boundTo reports whether the request of ctx carries state in its flow cookie: the browser that started the flow
// came back. The comparison takes the same time wherever the values differ.
func boundTo(ctx context.Context, state string) bool {
	bound, ok := ctx.Value(flowStateKey{}).(string)

	return ok && subtle.ConstantTimeCompare([]byte(bound), []byte(state)) == 1
}

type inviteTokenKey struct{}

// inviteToken is the [gen.StrictMiddlewareFunc] that hands the token in cookie, the invite cookie, to the start, which
// cannot see the request's cookies itself.
func inviteToken(cookie auth.SessionCookie) gen.StrictMiddlewareFunc {
	return handCookie(cookie, operationStartOidc, inviteTokenKey{})
}

// inviteTokenFrom returns the token the request of ctx carries in its invite cookie, or "" when it carries none.
func inviteTokenFrom(ctx context.Context) string {
	token, ok := ctx.Value(inviteTokenKey{}).(string)
	if !ok {
		return ""
	}

	return token
}

// handCookie is a [gen.StrictMiddlewareFunc] that puts the value of cookie, when the request carries one, into the
// context of operation under key.
func handCookie(cookie auth.SessionCookie, operation string, key any) gen.StrictMiddlewareFunc {
	return func(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
		if operationID != operation {
			return next
		}

		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			if value, ok := cookie.Token(r); ok {
				ctx = context.WithValue(ctx, key, value)
			}

			return next(ctx, w, r, request)
		}
	}
}

// startedFlow is the response of a started sign-in at a provider: the flow cookie set and a redirect to the provider.
type startedFlow struct {
	cookie    auth.SessionCookie
	state     string
	expiresAt time.Time
	location  string
}

func (s startedFlow) VisitStartOidcResponse(w http.ResponseWriter) error {
	s.cookie.Set(w, s.state, s.expiresAt)
	redirect(w, s.location)

	return nil
}

// refusedStart is the response of a sign-in that does not start: a redirect to the sign-in page, or to the home page
// for a browser that is signed in already, and no cookie.
type refusedStart struct {
	location string
}

func (r refusedStart) VisitStartOidcResponse(w http.ResponseWriter) error {
	redirect(w, r.location)

	return nil
}

// finishedFlow is the response of a callback: the flow cookie removed when the callback was bound to it, the new
// session's cookie set when the flow signed someone in, and a redirect into the application or to the sign-in page.
type finishedFlow struct {
	flowCookie auth.SessionCookie
	// bound says that the flow cookie holds the state of this callback ([boundTo]).
	bound         bool
	sessionCookie auth.SessionCookie
	token         string
	expiresAt     time.Time
	inviteCookie  auth.SessionCookie
	// inviteUsed says that the flow completed an invite, whose token the invite cookie need not keep.
	inviteUsed bool
	location   string
}

func (f finishedFlow) VisitOidcCallbackResponse(w http.ResponseWriter) error {
	if f.bound {
		f.flowCookie.Clear(w)
	}

	if f.inviteUsed {
		f.inviteCookie.Clear(w)
	}

	if f.token != "" {
		f.sessionCookie.Set(w, f.token, f.expiresAt)
	}

	redirect(w, f.location)

	return nil
}

// redirect sends the browser to location with a 302.
func redirect(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusFound)
}
