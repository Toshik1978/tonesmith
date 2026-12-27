package oidc

// This file holds the administration of identity providers.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/names"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// maxDisplayName is the most characters the name of a provider may have; it is on a button of the sign-in page.
	maxDisplayName = 60
	// slugConstraint is the unique constraint of the providers' slugs.
	slugConstraint = "identity_providers_slug_key"

	actionCreated = "created"
	actionUpdated = "updated"
	actionDeleted = "deleted"
)

var (
	// ErrInvalidProvider is matched by every [InvalidProviderError].
	ErrInvalidProvider = errors.New("oidc: invalid identity provider")
	// ErrSlugTaken is returned for a slug that another provider has.
	ErrSlugTaken = errors.New("oidc: another identity provider has this slug")
	// ErrProviderNotFound is returned for an ID that names no provider, and for a slug that names no enabled one.
	ErrProviderNotFound = errors.New("oidc: no such identity provider")
	// ErrClientSecretMissing is returned for a provider without a client secret that can be used: none is stored, or
	// the stored one cannot be decrypted with the configured keys. It also matches [ErrProviderUnavailable], so that
	// whoever does not tell the two apart treats it as an outage.
	ErrClientSecretMissing = fmt.Errorf("%w: no usable client secret", ErrProviderUnavailable)
)

// slugPattern is the form of a slug, which is part of the redirect URI and of the name of the client secret setting.
var slugPattern = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

// InvalidProviderError is returned for a configuration with invalid fields. It maps the name of each invalid field in
// the API, such as "issuer", to a sentence that says what is wrong and never repeats the value, which may be the client
// secret. It matches [ErrInvalidProvider].
type InvalidProviderError map[string]string

func (e InvalidProviderError) Error() string {
	return ErrInvalidProvider.Error() + ": " + strings.Join(e.Fields(), ", ")
}

// Is reports whether target is [ErrInvalidProvider].
func (InvalidProviderError) Is(target error) bool { return target == ErrInvalidProvider }

// Fields returns the names of the invalid fields in order.
func (e InvalidProviderError) Fields() []string { return slices.Sorted(maps.Keys(e)) }

// ProviderInput is what an administrator sets of a provider, when adding it and when changing it: everything but the
// issuer.
type ProviderInput struct {
	// Slug names the provider in its redirect URI.
	Slug string
	// DisplayName is shown on the sign-in page.
	DisplayName string
	// ClientID is ToneSmith's client at the provider.
	ClientID string
	// ClientSecret replaces the stored client secret; nil keeps the stored one, or leaves a new provider without one.
	ClientSecret *string
	// Scopes are requested at sign-in and include openid; nil means openid, email and profile.
	Scopes []string
	// Enabled offers the provider for sign-in; nil keeps whether it is, and leaves a new provider disabled.
	Enabled *bool
}

// enabledOr returns whether the input enables the provider, or stored when it does not say.
func (i ProviderInput) enabledOr(stored bool) bool {
	if i.Enabled == nil {
		return stored
	}

	return *i.Enabled
}

// ProviderView is a provider as administrators see it: of the client secret only whether one is stored.
type ProviderView struct {
	ID              uuid.UUID
	Slug            string
	DisplayName     string
	Issuer          string
	ClientID        string
	Scopes          []string
	Enabled         bool
	ClientSecretSet bool
	// RedirectURI is the callback to register at the provider.
	RedirectURI string
}

// PublicProvider is an enabled provider as somebody who is not signed in sees it.
type PublicProvider struct {
	Slug        string
	DisplayName string
}

// ProvidersConfig holds what a [Providers] service needs.
type ProvidersConfig struct {
	// DB is the database; each change and its security events are stored in one transaction on it.
	DB *store.DB
	// Settings stores the client secrets, and tells whether password sign-in is on.
	Settings *settings.Service
	// PublicURL is the external base URL of the instance, without a trailing slash.
	PublicURL string
	// Clock times the changes.
	Clock clock.Clock
}

// Providers manages the identity providers. The client secret of a provider is the encrypted instance secret
// oidc.<slug>.client_secret, which nothing else writes; every change is recorded as a provider_changed security event.
//
// A provider cannot be disabled or deleted while some active user could not sign in without it, by the definition of
// [auth.CanSignIn], nor, while password sign-in is off, while it is the last enabled one. Such a change locks the rows
// of the users linked through the provider first and then the providers, so it runs one after another with whatever
// else takes a way to sign in from one of those users. It also ends the sessions of those users, whichever way they
// signed in, but not those of the administrator who makes it.
//
// The methods that are given an actor trust their caller to have checked that it is an administrator. It is safe for
// concurrent use.
type Providers struct {
	db        *store.DB
	settings  *settings.Service
	publicURL string
	clock     clock.Clock
}

// NewProviders returns a Providers service built from cfg.
func NewProviders(cfg ProvidersConfig) *Providers {
	return &Providers{db: cfg.DB, settings: cfg.Settings, publicURL: cfg.PublicURL, clock: cfg.Clock}
}

// Enabled returns the enabled providers by name. It does not contact them.
func (p *Providers) Enabled(ctx context.Context) ([]PublicProvider, error) {
	rows, err := dbq.New(p.db).ListEnabledIdentityProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the enabled identity providers: %w", err)
	}

	list := make([]PublicProvider, len(rows))
	for i, row := range rows {
		list[i] = PublicProvider{Slug: row.Slug, DisplayName: row.DisplayName}
	}

	return list, nil
}

// List returns every provider, disabled ones included, oldest first, for the administrator actor.
func (p *Providers) List(ctx context.Context, actor uuid.UUID) ([]ProviderView, error) {
	var list []ProviderView

	// One snapshot, so that a rename cannot part a provider from its client secret between the reads.
	err := p.db.InSnapshot(ctx, func(tx store.Tx) error {
		rows, err := dbq.New(tx).ListIdentityProviders(ctx)
		if err != nil {
			return fmt.Errorf("reading the providers: %w", err)
		}

		list = make([]ProviderView, len(rows))
		for i := range rows {
			if list[i], err = p.view(ctx, tx, administrator(actor, auth.ClientInfo{}), &rows[i]); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("listing the identity providers: %w", err)
	}

	return list, nil
}

// enabledProvider returns the enabled provider slug, or [ErrProviderNotFound]. The slug comes from the address of a
// request that anybody can send: one that no provider can have is not looked up, as the database refuses some of them,
// such as one with a NUL byte, with an error.
func enabledProvider(ctx context.Context, queries *dbq.Queries, slug string) (dbq.IdentityProvider, error) {
	if !slugPattern.MatchString(slug) {
		return dbq.IdentityProvider{}, ErrProviderNotFound
	}

	provider, err := queries.GetIdentityProviderBySlug(ctx, slug)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !provider.Enabled) {
		return dbq.IdentityProvider{}, ErrProviderNotFound
	}

	if err != nil {
		return dbq.IdentityProvider{}, fmt.Errorf("looking up the identity provider: %w", err)
	}

	return provider, nil
}

// Configuration returns the ID of the enabled provider slug and what the [IdentityVerifier] needs of it, the client
// secret included, which must go nowhere else. It returns [ErrProviderNotFound] and [ErrClientSecretMissing].
func (p *Providers) Configuration(ctx context.Context, slug string) (uuid.UUID, Provider, error) {
	var (
		id     uuid.UUID
		config Provider
	)

	err := p.db.InSnapshot(ctx, func(tx store.Tx) error {
		row, err := enabledProvider(ctx, dbq.New(tx), slug)
		if err != nil {
			return err
		}

		secret, found, err := p.settings.SecretIn(
			ctx,
			tx,
			settings.ScopeInstance,
			uuid.Nil(),
			clientSecretKey(row.Slug),
		)

		switch {
		case errors.Is(err, secrets.ErrUnknownKey), errors.Is(err, secrets.ErrDecrypt):
			return fmt.Errorf("%w: %w", ErrClientSecretMissing, err)
		case err != nil:
			return fmt.Errorf("reading the client secret of %s: %w", row.Slug, err)
		case !found:
			return fmt.Errorf("%w: %s has none", ErrClientSecretMissing, row.Slug)
		}

		id = row.ID
		config = Provider{
			Issuer: row.Issuer, ClientID: row.ClientID, ClientSecret: secret, Scopes: row.Scopes,
			RedirectURL: p.redirectURI(row.Slug),
		}

		return nil
	})
	if err != nil {
		return uuid.Nil(), Provider{}, fmt.Errorf("configuring a sign-in: %w", err)
	}

	return id, config, nil
}

// Create adds the provider at issuer that input configures, on behalf of the administrator actor, who acts from client.
// The issuer is the HTTPS URL that the discovery document of the provider names; it is set here once, because a
// provider at another issuer has other users and keys. Create returns an [InvalidProviderError] naming every invalid
// field, and [ErrSlugTaken]; nothing is stored then.
func (p *Providers) Create(
	ctx context.Context,
	actor uuid.UUID,
	issuer string,
	input ProviderInput,
	client auth.ClientInfo,
) (ProviderView, error) {
	input, invalid := validate(input)
	if !validIssuer(issuer) {
		invalid["issuer"] = "Use the HTTPS issuer URL of the provider, without credentials, a query or a fragment."
	}

	if len(invalid) > 0 {
		return ProviderView{}, invalid
	}

	id, by := uuid.NewV7(), administrator(actor, client)

	var view ProviderView

	err := p.db.InTx(ctx, func(tx store.Tx) error {
		row, err := dbq.New(tx).CreateIdentityProvider(ctx, dbq.CreateIdentityProviderParams{
			ID: id, Slug: input.Slug, DisplayName: input.DisplayName, Issuer: issuer, ClientID: input.ClientID,
			Scopes: input.Scopes, Enabled: input.enabledOr(false), CreatedAt: p.clock.Now(),
		})
		if err != nil {
			return storeError(err)
		}

		if input.ClientSecret != nil {
			err = p.putClientSecret(ctx, tx, by, row.Slug, *input.ClientSecret)
			if err != nil {
				return err
			}
		}

		err = p.record(ctx, tx, by, actionCreated, row.Slug, "")
		if err != nil {
			return err
		}

		view, err = p.view(ctx, tx, by, &row)

		return err
	})
	if err != nil {
		return ProviderView{}, fmt.Errorf("adding an identity provider: %w", err)
	}

	return view, nil
}

// Update replaces the configuration of the provider id with input on behalf of the administrator actor, who acts from
// client; the issuer stays. A new slug takes the client secret along, and linked identities stay linked. It returns an
// [InvalidProviderError], [ErrProviderNotFound] and [ErrSlugTaken], and for disabling an enabled provider
// [auth.ErrPasswordSignInOff] and [auth.ErrLastSignInMethod], as [Providers] describes. Nothing changes then.
func (p *Providers) Update(
	ctx context.Context,
	actor, id uuid.UUID,
	input ProviderInput,
	client auth.ClientInfo,
) (ProviderView, error) {
	input, invalid := validate(input)
	if len(invalid) > 0 {
		return ProviderView{}, invalid
	}

	var view ProviderView

	err := p.db.InTx(ctx, func(tx store.Tx) error {
		var err error

		view, err = p.update(ctx, tx, administrator(actor, client), id, input)

		return err
	})
	if err != nil {
		return ProviderView{}, fmt.Errorf("changing an identity provider: %w", err)
	}

	return view, nil
}

// Delete removes the provider id on behalf of the administrator actor, who acts from client, with its client secret,
// the identities linked through it and its sign-ins in progress. It returns [ErrProviderNotFound], and
// [auth.ErrPasswordSignInOff] and [auth.ErrLastSignInMethod] as [Providers] describes; nothing changes then. A disabled
// provider is refused too while an active user linked through it has no way to sign in: its identities are what
// enabling it again would give back.
func (p *Providers) Delete(ctx context.Context, actor, id uuid.UUID, client auth.ClientInfo) error {
	by := administrator(actor, client)

	err := p.db.InTx(ctx, func(tx store.Tx) error {
		before, err := lockForChange(ctx, tx, id, by.UserID, true)
		if err != nil {
			return err
		}

		if err = dbq.New(tx).DeleteIdentityProvider(ctx, id); err != nil {
			return fmt.Errorf("deleting the provider: %w", err)
		}

		err = p.requireSignInLeft(ctx, tx, before)
		if err != nil {
			return err
		}

		err = p.settings.DeleteIn(ctx, tx, by, settings.ScopeInstance, clientSecretKey(before.provider.Slug))
		if err != nil {
			return fmt.Errorf("removing the client secret: %w", err)
		}

		return p.record(ctx, tx, by, actionDeleted, before.provider.Slug, "")
	})
	if err != nil {
		return fmt.Errorf("removing an identity provider: %w", err)
	}

	return nil
}

// update is [Providers.Update] in tx, by the administrator by, of an input that is valid.
func (p *Providers) update(
	ctx context.Context,
	tx store.Tx,
	by settings.Actor,
	id uuid.UUID,
	input ProviderInput,
) (ProviderView, error) {
	before, err := lockForChange(ctx, tx, id, by.UserID, !input.enabledOr(true))
	if err != nil {
		return ProviderView{}, err
	}

	row, err := dbq.New(tx).UpdateIdentityProvider(ctx, dbq.UpdateIdentityProviderParams{
		ID: id, Slug: input.Slug, DisplayName: input.DisplayName, ClientID: input.ClientID, Scopes: input.Scopes,
		Enabled: input.enabledOr(before.provider.Enabled), UpdatedAt: p.clock.Now(),
	})
	if err != nil {
		return ProviderView{}, storeError(err)
	}

	if before.provider.Enabled && !row.Enabled {
		err = p.requireSignInLeft(ctx, tx, before)
		if err != nil {
			return ProviderView{}, err
		}
	}

	previous := ""
	if before.provider.Slug != row.Slug {
		previous = before.provider.Slug
	}

	err = p.storeClientSecret(ctx, tx, by, row.Slug, previous, input.ClientSecret)
	if err != nil {
		return ProviderView{}, err
	}

	err = p.record(ctx, tx, by, actionUpdated, row.Slug, previous)
	if err != nil {
		return ProviderView{}, err
	}

	return p.view(ctx, tx, by, &row)
}

// locked is a provider that is about to change, with what a change that stops it signing people in is judged by.
type locked struct {
	provider dbq.IdentityProvider
	// linked are the users with an identity linked through it, and anotherEnabled whether another provider signs
	// people in. Both are filled only for a change that may take the provider away.
	linked         []dbq.LockUsersLinkedThroughRow
	anotherEnabled bool
}

// endSessionsThrough ends in tx the sessions of the users linked through provider, but not those of actor. A disabled
// one has signed nobody in since theirs ended.
func endSessionsThrough(ctx context.Context, tx store.Tx, provider *dbq.IdentityProvider, actor uuid.UUID) error {
	if !provider.Enabled {
		return nil
	}

	err := dbq.New(tx).DeleteSessionsLinkedThrough(ctx, dbq.DeleteSessionsLinkedThroughParams{
		ProviderID: provider.ID, KeptUserID: actor,
	})
	if err != nil {
		return fmt.Errorf("ending the sessions of the linked users: %w", err)
	}

	return nil
}

// lockForChange locks the provider id in tx, or returns [ErrProviderNotFound]. With withdrawal, for a change after
// which it may sign nobody in, the rows of its linked users are locked before it, as every change of a user's ways to
// sign in locks the user first, and the other enabled providers with it, and the sessions of those users but actor
// end when it could sign them in until now.
func lockForChange(ctx context.Context, tx store.Tx, id, actor uuid.UUID, withdrawal bool) (locked, error) {
	queries := dbq.New(tx)

	if !withdrawal {
		provider, err := queries.LockIdentityProvider(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return locked{}, ErrProviderNotFound
		}

		if err != nil {
			return locked{}, fmt.Errorf("locking the provider: %w", err)
		}

		return locked{provider: provider}, nil
	}

	if _, err := queries.LockUsersLinkedThrough(ctx, id); err != nil {
		return locked{}, fmt.Errorf("locking the linked users: %w", err)
	}

	providers, err := queries.LockEnabledIdentityProvidersAnd(ctx, id)
	if err != nil {
		return locked{}, fmt.Errorf("locking the providers: %w", err)
	}

	at := slices.IndexFunc(providers, func(provider dbq.IdentityProvider) bool { return provider.ID == id })
	if at < 0 {
		return locked{}, ErrProviderNotFound
	}

	// Asked again: an identity may have been linked before the provider was locked, and none can be from now on.
	linked, err := queries.LockUsersLinkedThrough(ctx, id)
	if err != nil {
		return locked{}, fmt.Errorf("locking the linked users: %w", err)
	}

	if endErr := endSessionsThrough(ctx, tx, &providers[at], actor); endErr != nil {
		return locked{}, endErr
	}

	return locked{
		provider: providers[at], linked: linked,
		anotherEnabled: slices.ContainsFunc(providers, func(other dbq.IdentityProvider) bool {
			return other.ID != id && other.Enabled
		}),
	}, nil
}

// requireSignInLeft judges a change that tx has made and that stops the provider of before signing people in: it
// returns [auth.ErrPasswordSignInOff] or [auth.ErrLastSignInMethod] when the change must be rolled back.
func (p *Providers) requireSignInLeft(ctx context.Context, tx store.Tx, before locked) error {
	// Read under the locks of the providers and the users, not before the transaction.
	passwordsCount, err := p.settings.BooleanIn(
		ctx, tx, settings.ScopeInstance, uuid.Nil(), settings.PasswordSignInKey,
	)
	if err != nil {
		return fmt.Errorf("reading whether password sign-in is on: %w", err)
	}

	if before.provider.Enabled && !passwordsCount && !before.anotherEnabled {
		return auth.ErrPasswordSignInOff
	}

	queries := dbq.New(tx)

	for _, user := range before.linked {
		// A disabled account signs in by no way, so it has none to lose.
		if !user.Active {
			continue
		}

		can, err := auth.CanSignIn(ctx, queries, user.ID, passwordsCount)
		if err != nil {
			return err //nolint:wrapcheck // wrapped by the caller
		}

		if !can {
			return auth.ErrLastSignInMethod
		}
	}

	return nil
}

// storeClientSecret stores given, when it is not nil, as the client secret of the provider slug. A non-empty previous
// is the slug the provider had before: its secret moves, encrypted anew, because it is bound to the name of its
// setting. One that cannot be decrypted cannot move, which is an [InvalidProviderError] that asks for a new one.
func (p *Providers) storeClientSecret(
	ctx context.Context,
	tx store.Tx,
	by settings.Actor,
	slug, previous string,
	given *string,
) error {
	if previous != "" && given == nil {
		secret, found, err := p.settings.SecretIn(
			ctx,
			tx,
			settings.ScopeInstance,
			uuid.Nil(),
			clientSecretKey(previous),
		)

		switch {
		case errors.Is(err, secrets.ErrUnknownKey), errors.Is(err, secrets.ErrDecrypt):
			return InvalidProviderError{
				"client_secret": "The stored client secret cannot be read with the configured keys. Give a new one.",
			}
		case err != nil:
			return fmt.Errorf("reading the client secret: %w", err)
		}

		if found {
			given = &secret
		}
	}

	if given != nil {
		if err := p.putClientSecret(ctx, tx, by, slug, *given); err != nil {
			return err
		}
	}

	if previous == "" {
		return nil
	}

	if err := p.settings.DeleteIn(ctx, tx, by, settings.ScopeInstance, clientSecretKey(previous)); err != nil {
		return fmt.Errorf("removing the client secret of the previous slug: %w", err)
	}

	return nil
}

func (p *Providers) putClientSecret(ctx context.Context, tx store.Tx, by settings.Actor, slug, secret string) error {
	raw, err := json.Marshal(secret)
	if err != nil {
		return fmt.Errorf("encoding the client secret: %w", err)
	}

	if _, err = p.settings.PutIn(ctx, tx, by, settings.ScopeInstance, clientSecretKey(slug), raw); err != nil {
		return fmt.Errorf("storing the client secret: %w", err)
	}

	return nil
}

// record records in tx that by did action to the provider slug, whose slug was previous before, when it is not empty.
func (p *Providers) record(
	ctx context.Context,
	tx store.Tx,
	by settings.Actor,
	action, slug, previous string,
) error {
	detail := map[string]string{detailProvider: slug, "action": action}
	if previous != "" {
		detail["previous_slug"] = previous
	}

	err := securitylog.NewRecorder(tx, p.clock).Record(ctx, securitylog.Event{
		Kind: securitylog.ProviderChanged, ActorUserID: by.UserID, IP: by.IP, Detail: detail,
	})
	if err != nil {
		return fmt.Errorf("recording the change: %w", err)
	}

	return nil
}

// view returns row as the administrator by sees it in tx.
func (p *Providers) view(
	ctx context.Context,
	tx store.Tx,
	by settings.Actor,
	row *dbq.IdentityProvider,
) (ProviderView, error) {
	secret, err := p.settings.GetIn(ctx, tx, by, settings.ScopeInstance, clientSecretKey(row.Slug))
	if err != nil {
		return ProviderView{}, fmt.Errorf("looking up the client secret of %s: %w", row.Slug, err)
	}

	return ProviderView{
		ID: row.ID, Slug: row.Slug, DisplayName: row.DisplayName, Issuer: row.Issuer, ClientID: row.ClientID,
		Scopes: row.Scopes, Enabled: row.Enabled, ClientSecretSet: secret.Set, RedirectURI: p.redirectURI(row.Slug),
	}, nil
}

// redirectURI is where the provider slug sends the browser back to.
func (p *Providers) redirectURI(slug string) string {
	return p.publicURL + "/auth/oidc/" + slug + "/callback"
}

// clientSecretKey is the setting that holds the client secret of the provider slug.
func clientSecretKey(slug string) string { return "oidc." + slug + ".client_secret" }

// administrator is the administrator actor, acting from client, as the settings service takes it.
func administrator(actor uuid.UUID, client auth.ClientInfo) settings.Actor {
	return settings.Actor{UserID: actor, Admin: true, IP: client.IP}
}

// storeError is [ErrSlugTaken] for a failure to store a provider under a slug that another one has.
func storeError(err error) error {
	if store.IsUniqueViolation(err, slugConstraint) {
		return ErrSlugTaken
	}

	return fmt.Errorf("storing the provider: %w", err)
}

// validate returns input as it is stored, with the name trimmed and the default scopes, and every invalid field of it.
func validate(input ProviderInput) (ProviderInput, InvalidProviderError) {
	if input.Scopes == nil {
		input.Scopes = []string{scopeOpenID, "email", "profile"}
	}

	name, nameErr := names.Normalize(input.DisplayName)
	input.DisplayName = name

	checks := []struct {
		valid          bool
		field, message string
	}{
		{slugPattern.MatchString(input.Slug), "slug", "Use 1 to 40 lower-case letters, digits and hyphens."},
		{
			nameErr == nil && utf8.RuneCountInString(name) <= maxDisplayName, "display_name",
			fmt.Sprintf("Use 1 to %d characters, without control characters.", maxDisplayName),
		},
		{
			input.ClientID != "" && utf8.ValidString(input.ClientID) &&
				!strings.ContainsFunc(input.ClientID, unicode.IsControl),
			"client_id", clientIDMessage(input.ClientID),
		},
		{
			input.ClientSecret == nil || validClientSecret(*input.ClientSecret),
			"client_secret",
			fmt.Sprintf("Enter a client secret of at most %d characters, or leave it out.", settings.DefaultMaxLength),
		},
		{
			slices.Contains(input.Scopes, scopeOpenID) && !slices.ContainsFunc(input.Scopes, invalidScope), "scopes",
			"Include openid; each scope is one word without spaces, quotes or backslashes.",
		},
	}

	invalid := InvalidProviderError{}

	for _, check := range checks {
		if !check.valid {
			invalid[check.field] = check.message
		}
	}

	return input, invalid
}

// validClientSecret reports whether secret can be stored as a client secret.
func validClientSecret(secret string) bool {
	return secret != "" && utf8.ValidString(secret) && utf8.RuneCountInString(secret) <= settings.DefaultMaxLength
}

// clientIDMessage says what is wrong with clientID, which is not valid.
func clientIDMessage(clientID string) string {
	if strings.ContainsFunc(clientID, unicode.IsControl) {
		return "The client ID must not have control characters."
	}

	return "Enter the client ID."
}

// validIssuer reports whether issuer is an HTTPS URL with a host and without credentials, a query or a fragment, as
// OpenID Connect requires of an issuer. The errors of a sign-in quote it, so it must hold nothing secret.
func validIssuer(issuer string) bool {
	if !utf8.ValidString(issuer) || strings.ContainsAny(issuer, "?#") || strings.ContainsFunc(issuer, unicode.IsSpace) {
		return false
	}

	return plainHTTPS(issuer)
}

// invalidScope reports whether scope is no scope token (RFC 6749, section 3.3): one or more printable ASCII characters
// other than space, double quote and backslash.
func invalidScope(scope string) bool {
	return scope == "" || strings.ContainsFunc(scope, func(r rune) bool {
		return r <= ' ' || r > '~' || r == '"' || r == '\\'
	})
}
