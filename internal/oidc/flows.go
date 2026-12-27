package oidc

// This file holds the sign-ins at identity providers: signing in, linking an identity and joining by invite.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// Intent is what a flow is for.
type Intent string

// The intents of a flow.
const (
	// IntentSignIn signs in the user whose account the identity is linked to.
	IntentSignIn Intent = "signin"
	// IntentLink links the identity to the account of the signed-in user who starts it.
	IntentLink Intent = "link"
	// IntentInvite completes an invite: it creates the invited account with the identity linked.
	IntentInvite Intent = "invite"
)

// FlowLifetime is how long a flow can be finished after it starts.
const FlowLifetime = 10 * time.Minute

const (
	// finishTimeout bounds the work of a callback, which does not end when its client hangs up.
	finishTimeout = time.Minute
	// sourceLockClass is the first key of the advisory locks that serialise the starts of one source ("oidc" in ASCII).
	sourceLockClass int32 = 0x6f696463
	// failedSignInSubject starts the subject that failed sign-ins are recorded once for ([auth.RecordRefusalOnce]); the
	// provider's slug and the reason follow.
	failedSignInSubject = "oidc_sign_in"
	// maxSubjectLength is the longest subject OpenID Connect allows.
	maxSubjectLength = 255
	// maxEmailHintLength is the longest email that is kept to be shown with an identity.
	maxEmailHintLength = 254
	// identityKey and userProviderKey are the unique constraints by which an identity belongs to one account and a user
	// links one identity of a provider.
	identityKey     = "external_identities_issuer_subject_key"
	userProviderKey = "external_identities_user_id_provider_id_key"
	// The references of a flow to what it was started for.
	flowProviderKey = "oidc_flows_provider_id_fkey"
	flowLinkKey     = "oidc_flows_link_id_fkey"
	// detailProvider is the key under which security events name a provider by its slug.
	detailProvider = "provider"
)

// The reasons a sign-in failed, as its sign_in_failed event records them for administrators.
const (
	reasonProviderDenied      = "provider_denied"
	reasonProviderUnavailable = "provider_unavailable"
	// reasonProviderGone is for a provider that was disabled or deleted while its callback was being answered.
	reasonProviderGone     = "provider_gone"
	reasonNotVerified      = "not_verified"
	reasonUnlinkedIdentity = "unlinked_identity"
	reasonAccountDisabled  = "account_disabled"
)

var (
	// ErrUnknownIntent is returned for the start of a flow whose intent is none of the intents.
	ErrUnknownIntent = errors.New("oidc: unknown intent")
	// ErrSessionRequired is returned when a link is started without a session, or its callback reaches a browser that
	// is not signed in with the session that started it, or that session has ended.
	ErrSessionRequired = errors.New("oidc: linking requires the session that started it")
	// ErrSignedIn is returned when an invite is started or finished in a browser that is signed in: completing it would
	// replace the session of whoever is signed in there.
	ErrSignedIn = errors.New("oidc: an invite cannot be completed in a browser that is signed in")
	// ErrAlreadySignedIn is returned when a sign-in is started or comes back in a browser that is signed in. A sign-in
	// never replaces a session: any page can send a browser to the start of one, and the identity that browser has at
	// the provider may be somebody else's. Nothing has gone wrong for the user, who belongs on the home page.
	ErrAlreadySignedIn = errors.New("oidc: the browser is signed in already")
	// ErrTooManyFlows is returned for the start of a flow by a client whose source has as many in progress as one
	// source may have. A place is free again when one of them finishes or expires.
	ErrTooManyFlows = errors.New("oidc: too many sign-ins in progress for this client's address")
	// ErrFlowGone is returned for a callback whose state names no open flow of its provider in its browser: unknown,
	// finished, expired, ended with its session, of another provider or of another browser. The cases are deliberately
	// indistinguishable.
	ErrFlowGone = errors.New("oidc: no such sign-in in progress")
	// ErrProviderDenied is returned for a callback that carries an error of the provider instead of a code, such as
	// when the person declined.
	ErrProviderDenied = errors.New("oidc: the identity provider did not sign the person in")
	// ErrSignInRefused is returned for a sign-in whose identity is linked to no account, or to a disabled one. The
	// cases are deliberately indistinguishable; an account is never created or found by email.
	ErrSignInRefused = errors.New("oidc: no account signs in with this identity")
	// ErrIdentityLinkedElsewhere is returned for a link or an invite whose identity is linked to another account.
	ErrIdentityLinkedElsewhere = errors.New("oidc: the identity is linked to another account")
	// ErrProviderAlreadyLinked is returned for a link by a user who already has an identity of the provider, the same
	// one included.
	ErrProviderAlreadyLinked = errors.New("oidc: an identity of this provider is already linked")
	// ErrIdentityNotFound is returned for an identity that is not one of the user's.
	ErrIdentityNotFound = errors.New("oidc: no such linked identity")

	// The two causes of [ErrSignInRefused], which only the security events tell apart.
	errUnlinkedIdentity = fmt.Errorf("%w: it is not linked", ErrSignInRefused)
	errAccountDisabled  = fmt.Errorf("%w: the account is not active", ErrSignInRefused)
)

// FlowsConfig holds what a [Flows] service needs.
type FlowsConfig struct {
	// DB is the database the flows, identities, accounts and security events are stored in.
	DB *store.DB
	// Verifier talks to the identity providers.
	Verifier IdentityVerifier
	// Providers configures a sign-in at a provider.
	Providers *Providers
	// Settings tells whether password sign-in is on, which decides whether a password is another way to sign in.
	Settings *settings.Service
	// Sessions signs in the user of a flow.
	Sessions *auth.Sessions
	// Links completes the invites of invitees who join through a provider.
	Links *accounts.Links
	// Clock times the flows and the changes.
	Clock clock.Clock
	// Random makes the nonces and PKCE verifiers.
	Random clock.Random
}

// Flows signs people in through identity providers and manages the identities linked to their accounts. A flow starts
// with [Flows.Start], which sends the browser to the provider, and ends with [Flows.Finish] at the provider's callback.
// An identity is matched by issuer and subject only, never by email. No transaction is open while a provider is asked.
// It is safe for concurrent use.
type Flows struct {
	db        *store.DB
	verifier  IdentityVerifier
	providers *Providers
	settings  *settings.Service
	sessions  *auth.Sessions
	links     *accounts.Links
	clock     clock.Clock
	random    clock.Random
}

// StartInput is a browser's request to start a flow.
type StartInput struct {
	// ProviderSlug names the provider to sign in with.
	ProviderSlug string
	// Intent is what the flow is for.
	Intent Intent
	// Session is the browser's valid session as the request read it; nil when it is signed out. A link requires it, and
	// that its user signed in recently; a sign-in and an invite are refused with one.
	Session *auth.Session
	// InviteToken is the token of the open invite an invite flow completes, which proves that the browser holds the
	// invite link. Its ID would not: that reaches logs and lists.
	InviteToken string
	// Client is the browser; the flows in progress are limited per source of its address. A client whose address is
	// unknown is not limited.
	Client auth.ClientInfo
}

// CallbackInput is what the provider sends the browser back to the callback with.
type CallbackInput struct {
	// ProviderSlug names the provider whose callback was reached.
	ProviderSlug string
	// State names the flow. Like Code, it must never be logged or stored.
	State string
	// Code is the authorization code; empty when the provider sent an error.
	Code string
	// Error is the provider's error code; empty when it sent a code.
	Error string
	// Session is the browser's valid session; nil when it has none.
	Session *auth.Session
	// Bound tells that the browser is the one that started the flow: it kept the state that [Flows.Start] returned.
	Bound bool
	// Client is the browser; a new session and the security events record it.
	Client auth.ClientInfo
}

// Completion is the result of a finished flow.
type Completion struct {
	// Intent is what the flow was for.
	Intent Intent
	// UserID is the user signed in, whose identity was linked, or whose account was created.
	UserID uuid.UUID
	// IdentityID is the linked identity that the flow used or added.
	IdentityID uuid.UUID
	// Session is the new session of a sign-in or an invite; the zero value for a link, which keeps the session it came
	// from.
	Session auth.Session
	// Token names Session; it goes into the session cookie and must never be logged or stored. Empty for a link.
	Token string
}

// NewFlows returns a Flows service built from cfg.
func NewFlows(cfg FlowsConfig) *Flows {
	return &Flows{
		db: cfg.DB, verifier: cfg.Verifier, providers: cfg.Providers, settings: cfg.Settings, sessions: cfg.Sessions,
		links: cfg.Links, clock: cfg.Clock, random: cfg.Random,
	}
}

// Start begins a flow at the enabled provider that input names, and returns the address at the provider to send the
// browser to and the flow's state, which the browser keeps and which must never be logged. The flow is stored for
// [FlowLifetime] with its nonce and PKCE verifier, which never leave the server. A link flow belongs to input's session
// and ends with it; an invite flow belongs to the invite.
//
// What the intent asks of the browser is checked before the provider is looked up, so that those refusals tell nothing
// about the provider: [ErrUnknownIntent], [ErrAlreadySignedIn], [ErrSessionRequired], [auth.ErrReconfirmationRequired]
// for a link whose session signed in more than [auth.ReconfirmationWindow] ago, [ErrSignedIn] and
// [accounts.ErrLinkGone]. Then come [ErrProviderNotFound], errors matching [ErrProviderUnavailable], one of which is
// [ErrClientSecretMissing], and [ErrTooManyFlows]. No flow is stored with any error.
func (f *Flows) Start(ctx context.Context, input StartInput) (authURL, state string, err error) {
	flow := dbq.CreateOidcFlowParams{ID: uuid.NewV7(), Intent: string(input.Intent)}
	err = f.bind(ctx, &flow, input)
	if err != nil {
		return "", "", err
	}

	providerID, config, err := f.providers.Configuration(ctx, input.ProviderSlug)
	if err != nil {
		return "", "", err
	}

	// Somebody who is signed in gets a fresh answer from a provider that has just failed: that is how an administrator
	// tries one out, and it takes an account.
	config.AskAgain = input.Session != nil

	req, err := NewAuthRequest(f.random, flow.ID.String())
	if err != nil {
		return "", "", fmt.Errorf("starting a sign-in: %w", err)
	}

	authURL, err = f.verifier.AuthorizationURL(ctx, config, req)
	if err != nil {
		return "", "", fmt.Errorf("starting a sign-in at %s: %w", input.ProviderSlug, err)
	}

	flow.ProviderID, flow.Nonce, flow.PkceVerifier = providerID, req.Nonce, req.PKCEVerifier
	if err = f.storeFlow(ctx, flow, input); err != nil {
		return "", "", fmt.Errorf("starting a sign-in at %s: %w", input.ProviderSlug, err)
	}

	return authURL, req.State, nil
}

// Finish ends the flow that a callback's state names, at most once: the flow is consumed before the code is redeemed,
// and the code is redeemed only in the browser that started the flow, at its provider, with what its intent asks of
// the browser. It does not end with ctx: a client that hangs up must not keep a refusal off the record. Once the
// provider proves the identity, what [Flows.Start] checked is checked again in the transaction that stores the result,
// except how long ago a link's session signed in:
//
//   - a sign-in signs in the active user whose account the identity is linked to, without a code of their
//     authenticator, and records sign_in_succeeded. A failure of a sign-in whose flow was found is recorded as
//     sign_in_failed, once per provider, reason, source and quarter of an hour, as anybody can repeat it;
//   - a link adds the identity to the account of the session's user and records identity_linked;
//   - an invite creates the invited account with the identity linked and signs the user in, recording invite_used,
//     identity_linked and sign_in_succeeded.
//
// It returns [ErrAlreadySignedIn] for a sign-in that comes back to a browser with a session, whichever tab of it
// started the sign-in, [ErrProviderNotFound], [ErrFlowGone] (which leaves the flow of another browser open),
// [ErrSessionRequired], [ErrSignedIn], [ErrProviderDenied], an error matching
// [ErrProviderUnavailable], [ErrCodeRejected], [ErrInvalidIDToken] or [ErrStateMismatch], [ErrSignInRefused],
// [ErrIdentityLinkedElsewhere], [ErrProviderAlreadyLinked], [accounts.ErrLinkGone] and [accounts.ErrAccountExists].
// Nothing changes then but the consumed flow and what is recorded of a failed sign-in. Once the flow is found, the
// Completion returned with an error carries its Intent and nothing else.
func (f *Flows) Finish(ctx context.Context, input CallbackInput) (Completion, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()

	if ended, err := f.endSignIn(ctx, input); err != nil {
		return ended, err
	}

	if !input.Bound {
		return Completion{}, ErrFlowGone
	}

	provider, flow, err := f.take(ctx, input)
	if err != nil {
		return Completion{}, err
	}

	completion, target, err := f.conclude(ctx, provider.Slug, flow, input)
	if err == nil {
		return completion, nil
	}

	intent := Intent(flow.Intent)
	err = fmt.Errorf("finishing a sign-in at %s: %w", provider.Slug, err)

	if reason, ok := failureReason(err); ok && intent == IntentSignIn {
		if recordErr := f.recordFailure(ctx, provider.Slug, target, input.Client, reason); recordErr != nil {
			err = recordErr
		}
	}

	return Completion{Intent: intent}, err
}

// Unlink removes the identity id of session's user, at their request from client, ends their other sessions and records
// identity_unlinked, in one transaction. It returns [ErrIdentityNotFound] when id is not one of the user's identities,
// [auth.ErrLastSignInMethod] when they could not sign in without it, and [auth.ErrNoSession] or
// [auth.ErrReconfirmationRequired] without a recent sign-in.
func (f *Flows) Unlink(ctx context.Context, session auth.Session, id uuid.UUID, client auth.ClientInfo) error {
	userID := session.UserID

	err := f.db.InTx(ctx, func(tx store.Tx) error {
		// The user's lock is also what orders this against the removal of another way to sign in.
		if err := auth.LockRecentSession(ctx, tx, userID, session.ID, f.clock.Now()); err != nil {
			return err //nolint:wrapcheck // wrapped once, below
		}

		if err := auth.EndOtherSessions(ctx, tx, userID, session.ID); err != nil {
			return err //nolint:wrapcheck // wrapped once, below
		}

		queries := dbq.New(tx)

		slug, err := queries.DeleteExternalIdentity(ctx, dbq.DeleteExternalIdentityParams{ID: id, UserID: userID})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrIdentityNotFound
		}

		if err != nil {
			return fmt.Errorf("deleting the identity: %w", err)
		}

		passwordsCount, err := f.settings.BooleanIn(
			ctx, tx, settings.ScopeInstance, uuid.Nil(), settings.PasswordSignInKey,
		)
		if err != nil {
			return fmt.Errorf("reading whether password sign-in is on: %w", err)
		}

		can, err := auth.CanSignIn(ctx, queries, userID, passwordsCount)
		if err != nil {
			return err //nolint:wrapcheck // wrapped once, below
		}

		if !can {
			return auth.ErrLastSignInMethod // the deletion is rolled back
		}

		return f.record(ctx, tx, securitylog.IdentityUnlinked, userID, client, identityDetail(slug, id))
	})
	if err != nil {
		return fmt.Errorf("unlinking an identity: %w", err)
	}

	return nil
}

// bind sets on flow what its intent binds it to, or returns the error that refuses input.
func (f *Flows) bind(ctx context.Context, flow *dbq.CreateOidcFlowParams, input StartInput) error {
	switch input.Intent {
	case IntentSignIn:
		if input.Session != nil {
			return ErrAlreadySignedIn
		}
	case IntentLink:
		if input.Session == nil {
			return ErrSessionRequired
		}

		// A linked identity keeps signing in to the account, so a session that was left open is not enough.
		if err := auth.RequireRecentAuthentication(*input.Session, f.clock.Now()); err != nil {
			return fmt.Errorf("starting to link an identity: %w", err)
		}

		flow.SessionID = &input.Session.ID
	case IntentInvite:
		if input.Session != nil {
			return ErrSignedIn
		}

		invite, err := f.links.OpenInvite(ctx, input.InviteToken)
		if err != nil {
			return fmt.Errorf("starting to join: %w", err)
		}

		flow.LinkID = &invite.ID
	default:
		return ErrUnknownIntent
	}

	return nil
}

// storeFlow stores flow, which input starts now, or returns [ErrTooManyFlows]. It removes the expired flows first, so
// that the table does not keep them until the hourly cleanup.
func (f *Flows) storeFlow(ctx context.Context, flow dbq.CreateOidcFlowParams, input StartInput) error {
	now := f.clock.Now()

	// On its own, so that no other start waits for the rows it removes.
	if _, err := dbq.New(f.db).DeleteExpiredOidcFlows(ctx, now); err != nil {
		return fmt.Errorf("removing the expired flows: %w", err)
	}

	flow.ExpiresAt, flow.Now, flow.MaxOpen = now.Add(FlowLifetime), now, auth.MaxOpenPerSource

	return f.db.InTx(ctx, func(tx store.Tx) error { //nolint:wrapcheck // Start wraps it.
		if flow.SessionID != nil {
			// Asked again under the locks: the session may have ended since the request read it.
			err := auth.LockRecentSession(ctx, tx, input.Session.UserID, *flow.SessionID, now)
			if err != nil {
				return sessionError(err)
			}
		}

		// Before the count, which sees what the starts that held the lock stored.
		source, err := auth.LockSource(ctx, tx, sourceLockClass, input.Client.IP)
		if err != nil {
			return err //nolint:wrapcheck // Start wraps it.
		}

		flow.Source = source

		return createFlow(ctx, dbq.New(tx), flow)
	})
}

// createFlow stores flow with queries, or returns [ErrTooManyFlows] when its source has too many. What was looked up
// for the flow can be gone by now: it then returns [ErrProviderNotFound] or [accounts.ErrLinkGone].
func createFlow(ctx context.Context, queries *dbq.Queries, flow dbq.CreateOidcFlowParams) error {
	stored, err := queries.CreateOidcFlow(ctx, flow)

	switch {
	case store.IsForeignKeyViolation(err, flowProviderKey):
		return ErrProviderNotFound
	case store.IsForeignKeyViolation(err, flowLinkKey):
		return accounts.ErrLinkGone
	case err != nil:
		return fmt.Errorf("storing the flow: %w", err)
	case stored == 0:
		return ErrTooManyFlows
	default:
		return nil
	}
}

// endSignIn ends the sign-in in progress that input's state names, without finishing it, when the browser is signed in,
// and then returns [ErrAlreadySignedIn] with the Completion that goes with it. It asks for neither the flow's provider
// nor the browser that started it: a browser keeps the state of one flow only, so of two tabs that started a sign-in
// the one that comes back second can no longer show that it started its own.
func (f *Flows) endSignIn(ctx context.Context, input CallbackInput) (Completion, error) {
	id, ok := flowID(input.State)
	if !ok || input.Session == nil {
		return Completion{}, nil
	}

	ended, err := dbq.New(f.db).EndOidcSignIn(ctx, dbq.EndOidcSignInParams{ID: id, Now: f.clock.Now()})
	if err != nil {
		return Completion{}, fmt.Errorf("ending a sign-in: %w", err)
	}

	if ended == 0 {
		return Completion{}, nil
	}

	return Completion{Intent: IntentSignIn}, ErrAlreadySignedIn
}

// take consumes the open flow that input's state names, so that it can be finished only once, and returns it with its
// provider, which must be the enabled one of the callback.
func (f *Flows) take(ctx context.Context, input CallbackInput) (dbq.IdentityProvider, dbq.OidcFlow, error) {
	queries := dbq.New(f.db)

	provider, err := enabledProvider(ctx, queries, input.ProviderSlug)
	if err != nil {
		return dbq.IdentityProvider{}, dbq.OidcFlow{}, err
	}

	id, ok := flowID(input.State)
	if !ok {
		return dbq.IdentityProvider{}, dbq.OidcFlow{}, ErrFlowGone
	}

	flow, err := queries.ConsumeOidcFlow(ctx, dbq.ConsumeOidcFlowParams{ID: id, Now: f.clock.Now()})
	if errors.Is(err, sql.ErrNoRows) || (err == nil && flow.ProviderID != provider.ID) {
		return dbq.IdentityProvider{}, dbq.OidcFlow{}, ErrFlowGone
	}

	if err != nil {
		return dbq.IdentityProvider{}, dbq.OidcFlow{}, fmt.Errorf("taking the flow: %w", err)
	}

	return provider, flow, nil
}

// conclude does what the consumed flow is for. With the error of a sign-in it returns the account the identity is
// linked to, or [uuid.Nil].
func (f *Flows) conclude(
	ctx context.Context,
	slug string,
	flow dbq.OidcFlow,
	input CallbackInput,
) (Completion, uuid.UUID, error) {
	// Before anything goes to the provider.
	if err := browserRefusal(flow, input.Session); err != nil {
		return Completion{}, uuid.Nil(), err
	}

	identity, err := f.prove(ctx, slug, flow, input)
	if err != nil {
		return Completion{}, uuid.Nil(), err
	}

	return f.complete(ctx, flow, identity, input)
}

// prove has the provider slug prove the identity of input's callback for flow.
func (f *Flows) prove(ctx context.Context, slug string, flow dbq.OidcFlow, input CallbackInput) (Identity, error) {
	if input.Error != "" {
		return Identity{}, ErrProviderDenied
	}

	providerID, config, err := f.providers.Configuration(ctx, slug)
	if err != nil {
		return Identity{}, err
	}

	// The slug has passed to another provider meanwhile, which gets neither the code nor its secret used.
	if providerID != flow.ProviderID {
		return Identity{}, ErrProviderNotFound
	}

	config.AskAgain = input.Session != nil
	req := AuthRequest{State: flow.ID.String(), Nonce: flow.Nonce, PKCEVerifier: flow.PkceVerifier}

	identity, err := f.verifier.Exchange(ctx, config, req, input.Code, input.State)
	if err != nil {
		return Identity{}, fmt.Errorf("exchanging the code: %w", err)
	}

	switch {
	case identity.Subject == "":
		return Identity{}, ErrNoSubject
	case utf8.RuneCountInString(identity.Subject) > maxSubjectLength || strings.ContainsRune(identity.Subject, 0):
		return Identity{}, ErrMalformedToken
	}

	return identity, nil
}

// complete does what flow is for with identity, which the provider proved at input's callback. With the error of a
// sign-in it returns the account the identity is linked to, or [uuid.Nil].
func (f *Flows) complete(
	ctx context.Context,
	flow dbq.OidcFlow,
	identity Identity,
	input CallbackInput,
) (Completion, uuid.UUID, error) {
	switch Intent(flow.Intent) {
	case IntentSignIn:
		return f.signIn(ctx, flow.ProviderID, identity, input.Client)
	case IntentLink:
		completion, err := f.link(ctx, flow, identity, input.Session.UserID, input.Client)

		return completion, uuid.Nil(), err
	case IntentInvite:
		completion, err := f.join(ctx, flow, identity, input.Client)

		return completion, uuid.Nil(), err
	default:
		return Completion{}, uuid.Nil(), ErrFlowGone
	}
}

// signIn signs in the active user whose account identity is linked to.
func (f *Flows) signIn(
	ctx context.Context,
	providerID uuid.UUID,
	identity Identity,
	client auth.ClientInfo,
) (Completion, uuid.UUID, error) {
	found, err := dbq.New(f.db).GetExternalIdentityByIssuerSubject(ctx, dbq.GetExternalIdentityByIssuerSubjectParams{
		Issuer: identity.Issuer, Subject: identity.Subject,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Completion{}, uuid.Nil(), errUnlinkedIdentity
	}

	if err != nil {
		return Completion{}, uuid.Nil(), fmt.Errorf("looking up the identity: %w", err)
	}

	completion := Completion{Intent: IntentSignIn, UserID: found.UserID}

	err = f.db.InTx(ctx, func(tx store.Tx) error {
		return f.signInLinked(ctx, tx, providerID, identity, &completion, client)
	})
	if err != nil {
		return Completion{}, found.UserID, err //nolint:wrapcheck // Finish wraps it.
	}

	return completion, uuid.Nil(), nil
}

// signInLinked signs in, in tx, the user of completion with identity. Their row is locked first, as
// by every change of an account, its deletion and unlinking included; then what was found is read again.
func (f *Flows) signInLinked(
	ctx context.Context,
	tx store.Tx,
	providerID uuid.UUID,
	identity Identity,
	completion *Completion,
	client auth.ClientInfo,
) error {
	queries := dbq.New(tx)

	_, lockErr := queries.LockUser(ctx, completion.UserID)
	if errors.Is(lockErr, sql.ErrNoRows) {
		return errUnlinkedIdentity
	}

	if lockErr != nil {
		return fmt.Errorf("locking the user: %w", lockErr)
	}

	provider, err := lockProvider(ctx, queries, providerID)
	if err != nil {
		return err
	}

	linked, err := queries.GetExternalIdentityByIssuerSubject(ctx, dbq.GetExternalIdentityByIssuerSubjectParams{
		Issuer: identity.Issuer, Subject: identity.Subject,
	})
	if errors.Is(err, sql.ErrNoRows) || (err == nil && linked.UserID != completion.UserID) {
		return errUnlinkedIdentity
	}

	if err != nil {
		return fmt.Errorf("looking up the identity: %w", err)
	}

	completion.IdentityID = linked.ID

	return f.signInIn(ctx, tx, provider.Slug, completion, identity, client)
}

// link adds identity to the account of userID, whose session started flow.
func (f *Flows) link(
	ctx context.Context,
	flow dbq.OidcFlow,
	identity Identity,
	userID uuid.UUID,
	client auth.ClientInfo,
) (Completion, error) {
	completion := Completion{Intent: IntentLink, UserID: userID}

	err := f.db.InTx(ctx, func(tx store.Tx) error {
		// The sign-in was recent at the start of the flow, which is where that is asked: the way to the provider may
		// take longer than what was left of the time. The session itself must be there still.
		if err := auth.LockSession(ctx, tx, userID, *flow.SessionID, f.clock.Now()); err != nil {
			return sessionError(err)
		}

		provider, err := lockProvider(ctx, dbq.New(tx), flow.ProviderID)
		if err != nil {
			return err
		}

		completion.IdentityID, err = f.addIdentity(ctx, tx, provider, userID, identity, client)

		return err
	})

	return completion, err //nolint:wrapcheck // Finish wraps it.
}

// join completes the invite of flow: it creates the invited account, links identity to it and signs the user in, all
// in one transaction, so that a refused identity leaves the invite open.
func (f *Flows) join(
	ctx context.Context,
	flow dbq.OidcFlow,
	identity Identity,
	client auth.ClientInfo,
) (Completion, error) {
	completion := Completion{Intent: IntentInvite}

	err := f.db.InTx(ctx, func(tx store.Tx) error {
		userID, err := f.links.CreateInvitedAccountIn(ctx, tx, *flow.LinkID, identity.Name, client)
		if err != nil {
			return err //nolint:wrapcheck // Finish wraps it.
		}

		// The new user's row is this transaction's own, so it is locked before the provider as everywhere.
		provider, err := lockProvider(ctx, dbq.New(tx), flow.ProviderID)
		if err != nil {
			return err
		}

		completion.UserID = userID

		completion.IdentityID, err = f.addIdentity(ctx, tx, provider, userID, identity, client)
		if err != nil {
			return err
		}

		return f.signInIn(ctx, tx, provider.Slug, &completion, identity, client)
	})

	return completion, err //nolint:wrapcheck // Finish wraps it.
}

// addIdentity links identity at provider to userID in tx, which has locked the user's row, records identity_linked and
// returns the new identity's ID.
func (f *Flows) addIdentity(
	ctx context.Context,
	tx store.Tx,
	provider dbq.IdentityProvider,
	userID uuid.UUID,
	identity Identity,
	client auth.ClientInfo,
) (uuid.UUID, error) {
	queries := dbq.New(tx)

	linked, err := queries.ListExternalIdentitiesForUser(ctx, userID)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("listing the identities: %w", err)
	}

	// Asked first: the constraints would not tell the user's own identity from somebody else's.
	for i := range linked {
		own := &linked[i].ExternalIdentity
		if own.ProviderID == provider.ID || (own.Issuer == identity.Issuer && own.Subject == identity.Subject) {
			return uuid.Nil(), ErrProviderAlreadyLinked
		}
	}

	id := uuid.NewV7()

	err = queries.CreateExternalIdentity(ctx, dbq.CreateExternalIdentityParams{
		ID: id, UserID: userID, ProviderID: provider.ID, Issuer: identity.Issuer, Subject: identity.Subject,
		EmailHint: emailHint(identity.Email), LinkedAt: f.clock.Now(),
	})

	switch {
	case store.IsUniqueViolation(err, identityKey):
		return uuid.Nil(), ErrIdentityLinkedElsewhere
	case store.IsUniqueViolation(err, userProviderKey):
		return uuid.Nil(), ErrProviderAlreadyLinked
	case err != nil:
		return uuid.Nil(), fmt.Errorf("storing the identity: %w", err)
	}

	err = f.record(ctx, tx, securitylog.IdentityLinked, userID, client, identityDetail(provider.Slug, id))
	if err != nil {
		return uuid.Nil(), err
	}

	return id, nil
}

// signInIn signs in, in tx, which has locked their row, the user of completion with its identity at the provider slug,
// and adds the session to completion. The session is as old as the proof of identity: a provider may have let the user
// through from a session of its own, and that is no recent sign-in.
func (f *Flows) signInIn(
	ctx context.Context,
	tx store.Tx,
	slug string,
	completion *Completion,
	identity Identity,
	client auth.ClientInfo,
) error {
	err := dbq.New(tx).SetExternalIdentityLastUsed(ctx, dbq.SetExternalIdentityLastUsedParams{
		ID: completion.IdentityID, UserID: completion.UserID, LastUsedAt: f.clock.Now(),
	})
	if err != nil {
		return fmt.Errorf("recording the use of the identity: %w", err)
	}

	completion.Session, completion.Token, err = f.sessions.SignInIn(
		ctx, tx, completion.UserID, client, identity.AuthenticatedAt, signInDetail(slug),
	)
	if errors.Is(err, auth.ErrAccountNotActive) {
		return errAccountDisabled
	}

	if err != nil {
		return fmt.Errorf("creating the session: %w", err)
	}

	return nil
}

// recordFailure records sign_in_failed for a sign-in at the provider slug from client that failed for reason, about
// userID when the identity names an account. The event holds neither an email nor anything of the callback.
func (f *Flows) recordFailure(
	ctx context.Context,
	slug string,
	userID uuid.UUID,
	client auth.ClientInfo,
	reason string,
) error {
	detail := signInDetail(slug)
	detail["reason"] = reason
	// Only texts of the service: the slug is the stored provider's, not the one of the request.
	subject := failedSignInSubject + ":" + slug + ":" + reason

	return auth.RecordRefusalOnce( //nolint:wrapcheck // it says what failed
		ctx, f.db, f.clock.Now(), subject, client.IP, func(ctx context.Context, tx store.Tx) error {
			err := securitylog.NewRecorder(tx, f.clock).Record(ctx, securitylog.Event{
				Kind: securitylog.SignInFailed, TargetUserID: userID, IP: client.IP, Detail: detail,
			})
			if err != nil {
				return fmt.Errorf("recording the failed sign-in: %w", err)
			}

			return nil
		},
	)
}

// record records a security event of kind by and about userID in tx.
func (f *Flows) record(
	ctx context.Context,
	tx store.Tx,
	kind securitylog.Kind,
	userID uuid.UUID,
	client auth.ClientInfo,
	detail map[string]string,
) error {
	err := securitylog.NewRecorder(tx, f.clock).Record(ctx, securitylog.Event{
		Kind: kind, ActorUserID: userID, TargetUserID: userID, IP: client.IP, Detail: detail,
	})
	if err != nil {
		return fmt.Errorf("recording the %s event: %w", kind, err)
	}

	return nil
}

// lockProvider returns the enabled provider id and keeps it enabled until the transaction of queries ends, or returns
// [ErrProviderNotFound]. The caller has locked the user's row.
func lockProvider(ctx context.Context, queries *dbq.Queries, id uuid.UUID) (dbq.IdentityProvider, error) {
	provider, err := queries.LockIdentityProviderForSignIn(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return dbq.IdentityProvider{}, ErrProviderNotFound
	}

	if err != nil {
		return dbq.IdentityProvider{}, fmt.Errorf("locking the provider: %w", err)
	}

	return provider, nil
}

// browserRefusal returns the error that refuses a callback for flow in a browser with session, which is nil for one
// that is signed out: a link must come back to the session that started it, and an invite, which signs its invitee in,
// to a browser that is signed out. A sign-in in a signed-in browser has ended before ([Flows.endSignIn]).
func browserRefusal(flow dbq.OidcFlow, session *auth.Session) error {
	switch Intent(flow.Intent) {
	case IntentLink:
		if session == nil || flow.SessionID == nil || *flow.SessionID != session.ID {
			return ErrSessionRequired
		}
	case IntentInvite:
		if session != nil {
			return ErrSignedIn
		}
	case IntentSignIn:
	}

	return nil
}

// sessionError adds [ErrSessionRequired] to the error of a session that has ended.
func sessionError(err error) error {
	if errors.Is(err, auth.ErrNoSession) {
		return fmt.Errorf("%w: %w", ErrSessionRequired, err)
	}

	return err
}

// flowID returns the ID of the flow that state names, and false for a state that [Flows.Start] never issued, another
// spelling of an ID included.
func flowID(state string) (uuid.UUID, bool) {
	id, err := uuid.Parse(state)

	return id, err == nil && id.String() == state
}

// failureReason returns the reason that the sign_in_failed event of err gives, and false for an error that is no
// refusal of the sign-in, such as a failure of the database.
func failureReason(err error) (string, bool) {
	switch {
	case errors.Is(err, errUnlinkedIdentity):
		return reasonUnlinkedIdentity, true
	case errors.Is(err, errAccountDisabled):
		return reasonAccountDisabled, true
	case errors.Is(err, ErrProviderDenied):
		return reasonProviderDenied, true
	case errors.Is(err, ErrProviderNotFound):
		return reasonProviderGone, true
	case errors.Is(err, ErrProviderUnavailable):
		return reasonProviderUnavailable, true
	case errors.Is(err, ErrCodeRejected), errors.Is(err, ErrInvalidIDToken), errors.Is(err, ErrStateMismatch):
		return reasonNotVerified, true
	default:
		return "", false
	}
}

// signInDetail is the detail of the security events of a sign-in at the provider slug.
func signInDetail(slug string) map[string]string {
	return map[string]string{"method": "oidc", detailProvider: slug}
}

// identityDetail is the detail of the security events of linking and unlinking: never the subject or the email.
func identityDetail(slug string, id uuid.UUID) map[string]string {
	return map[string]string{detailProvider: slug, "identity_id": id.String()}
}

// emailHint returns the email a provider reports as it is shown with the identity: nil when there is none, and when it
// is too long to be one or holds characters that are not shown as they are.
func emailHint(email string) *string {
	email = strings.TrimSpace(email)
	unshown := func(r rune) bool { return !unicode.IsGraphic(r) }

	if email == "" || !utf8.ValidString(email) || utf8.RuneCountInString(email) > maxEmailHintLength ||
		strings.ContainsFunc(email, unshown) {
		return nil
	}

	return &email
}
