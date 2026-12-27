package store_test

import (
	"context"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file pin the constraints of the linked sign-in tables (00003_accounts.sql) with plain SQL, so
// they hold whatever the query layer does.

const (
	providersSlugKey           = "identity_providers_slug_key"
	identitiesIssuerSubjectKey = "external_identities_issuer_subject_key"
	identitiesUserProviderKey  = "external_identities_user_id_provider_id_key"
	identitiesUserFKey         = "external_identities_user_id_fkey"
	identitiesProviderFKey     = "external_identities_provider_id_fkey"
	flowsIntentCheck           = "oidc_flows_intent_check"
	flowsSessionCheck          = "oidc_flows_session_check"
	flowsLinkCheck             = "oidc_flows_link_check"
	flowsNonceCheck            = "oidc_flows_nonce_check"
	flowsVerifierCheck         = "oidc_flows_pkce_verifier_check"
	flowsProviderFKey          = "oidc_flows_provider_id_fkey"
	flowsSessionFKey           = "oidc_flows_session_id_fkey"
	flowsLinkFKey              = "oidc_flows_link_id_fkey"
)

// pkceVerifier returns a PKCE code verifier of the shortest length RFC 7636 allows.
func pkceVerifier() string { return strings.Repeat("v", 43) }

// providerRow is an identity_providers row.
type providerRow struct {
	slug, displayName, issuer, clientID string
	scopes                              []string
}

// validProvider returns a provider row as the domain makes it.
func validProvider(slug string) providerRow {
	return providerRow{
		slug: slug, displayName: "Example ID", issuer: "https://id.example.com", clientID: "tonesmith",
		scopes: []string{"openid"},
	}
}

func insertProvider(pool *pgxpool.Pool, row providerRow) (uuid.UUID, error) {
	id := uuid.NewV7()

	_, err := pool.Exec(context.Background(), `
		INSERT INTO identity_providers (id, slug, display_name, issuer, client_id, scopes, enabled, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, true, $7, $7)`,
		id, row.slug, row.displayName, row.issuer, row.clientID, row.scopes, schemaNow())

	return id, err //nolint:wrapcheck // compared by constraint
}

func mustInsertProvider(t *testing.T, pool *pgxpool.Pool, slug string) uuid.UUID {
	t.Helper()

	id, err := insertProvider(pool, validProvider(slug))
	if err != nil {
		t.Fatalf("inserting provider %q: %v", slug, err)
	}

	return id
}

// identityRow is an external_identities row.
type identityRow struct {
	userID, providerID uuid.UUID
	issuer, subject    string
	emailHint          *string
}

func insertIdentity(pool *pgxpool.Pool, row identityRow) error {
	_, err := pool.Exec(context.Background(), `
		INSERT INTO external_identities (id, user_id, provider_id, issuer, subject, email_hint, linked_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		uuid.NewV7(), row.userID, row.providerID, row.issuer, row.subject, row.emailHint, schemaNow())

	return err //nolint:wrapcheck // compared by constraint
}

// flowRow is an oidc_flows row.
type flowRow struct {
	providerID        uuid.UUID
	intent            string
	sessionID, linkID *uuid.UUID
	nonce, verifier   string
}

// validFlow returns a flow row of the provider that every constraint accepts, for a sign-in.
func validFlow(providerID uuid.UUID) flowRow {
	return flowRow{providerID: providerID, intent: "signin", nonce: "nonce", verifier: pkceVerifier()}
}

func insertFlow(pool *pgxpool.Pool, row flowRow) (uuid.UUID, error) {
	id := uuid.NewV7()

	_, err := pool.Exec(context.Background(), `
		INSERT INTO oidc_flows (id, provider_id, intent, session_id, link_id, nonce, pkce_verifier, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		id, row.providerID, row.intent, row.sessionID, row.linkID, row.nonce, row.verifier,
		schemaNow().Add(10*time.Minute))

	return id, err //nolint:wrapcheck // compared by constraint
}

func mustInsertFlow(t *testing.T, pool *pgxpool.Pool, row flowRow) uuid.UUID {
	t.Helper()

	id, err := insertFlow(pool, row)
	if err != nil {
		t.Fatalf("inserting a %s flow: %v", row.intent, err)
	}

	return id
}

// idOf returns the id column of the single row the query selects.
func idOf(t *testing.T, pool *pgxpool.Pool, query string, args ...any) uuid.UUID {
	t.Helper()

	var id uuid.UUID

	err := pool.QueryRow(context.Background(), query, args...).Scan(&id)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return id
}

// inviteID stores an invite link for the address and returns its ID.
func inviteID(t *testing.T, pool *pgxpool.Pool, email string, hash []byte) uuid.UUID {
	t.Helper()

	if err := insertLink(t, pool, "invite", &email, nil, hash); err != nil {
		t.Fatal(err)
	}

	return idOf(t, pool, `SELECT id FROM one_time_links WHERE token_hash = $1`, hash)
}

func TestIdentityProvidersDefaultTheScopes(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	id := uuid.NewV7()

	_, err := pool.Exec(context.Background(), `
		INSERT INTO identity_providers (id, slug, display_name, issuer, client_id, enabled, created_at, updated_at)
		VALUES ($1, 'defaults', 'Example ID', 'https://id.example.com', 'tonesmith', false, $2, $2)`, id, schemaNow())
	if err != nil {
		t.Fatalf("inserting a provider without scopes: %v", err)
	}

	var scopes []string

	err = pool.QueryRow(context.Background(), `SELECT scopes FROM identity_providers WHERE id = $1`, id).Scan(&scopes)
	if err != nil {
		t.Fatalf("reading the scopes: %v", err)
	}

	if strings.Join(scopes, " ") != "openid email profile" {
		t.Errorf("default scopes = %q, want [openid email profile]", scopes)
	}
}

func TestIdentityProviderSlugIsUnique(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	mustInsertProvider(t, pool, "corp")

	_, err := insertProvider(pool, validProvider("corp"))
	requireViolation(t, err, uniqueViolation, providersSlugKey)
}

func TestExternalIdentitiesConstraints(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ada := insertUser(t, pool, "ada@example.com", schemaNow())
	grace := insertUser(t, pool, "grace@example.com", schemaNow())
	// lin has no identity: each invalid row of lin breaks one rule only.
	lin := insertUser(t, pool, "lin@example.com", schemaNow())
	corp := mustInsertProvider(t, pool, "corp")
	other := mustInsertProvider(t, pool, "other")
	unknown := uuid.NewV7()

	const issuer = "https://id.example.com"

	for name, row := range map[string]identityRow{
		"an identity with an email hint":     {ada, corp, issuer, "sub-1", new("ada@example.com")},
		"the same subject at another issuer": {grace, corp, "https://other.example.com", "sub-1", nil},
	} {
		if err := insertIdentity(pool, row); err != nil {
			t.Fatalf("%s was rejected: %v", name, err)
		}
	}

	tests := map[string]struct {
		row        identityRow
		code       string
		constraint string
	}{
		"the same issuer and subject again": {
			identityRow{lin, other, issuer, "sub-1", nil}, uniqueViolation, identitiesIssuerSubjectKey,
		},
		"a second identity of a provider": {
			identityRow{ada, corp, issuer, "sub-3", nil}, uniqueViolation, identitiesUserProviderKey,
		},
		"unknown user":     {identityRow{unknown, corp, issuer, "sub-6", nil}, foreignKeyError, identitiesUserFKey},
		"unknown provider": {identityRow{lin, unknown, issuer, "sub-7", nil}, foreignKeyError, identitiesProviderFKey},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			requireViolation(t, insertIdentity(pool, tc.row), tc.code, tc.constraint)
		})
	}
}

func TestExternalIdentitiesGoWithTheirUserOrProvider(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := context.Background()
	ada := insertUser(t, pool, "ada@example.com", schemaNow())
	grace := insertUser(t, pool, "grace@example.com", schemaNow())
	corp := mustInsertProvider(t, pool, "corp")
	other := mustInsertProvider(t, pool, "other")

	for _, row := range []identityRow{
		{ada, corp, "https://id.example.com", "ada", nil},
		{ada, other, "https://other.example.com", "ada", nil},
		{grace, corp, "https://id.example.com", "grace", nil},
	} {
		if err := insertIdentity(pool, row); err != nil {
			t.Fatalf("inserting an identity: %v", err)
		}
	}

	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, grace); err != nil {
		t.Fatalf("deleting a user: %v", err)
	}

	if n := count(t, pool, `SELECT count(*) FROM external_identities WHERE subject = 'grace'`); n != 0 {
		t.Errorf("identities left after their user was deleted = %d, want 0", n)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM identity_providers WHERE id = $1`, corp); err != nil {
		t.Fatalf("deleting a provider: %v", err)
	}

	if n := count(t, pool, `SELECT count(*) FROM external_identities WHERE provider_id = $1`, corp); n != 0 {
		t.Errorf("identities left after their provider was deleted = %d, want 0", n)
	}

	if n := count(t, pool, `SELECT count(*) FROM external_identities WHERE user_id = $1`, ada); n != 1 {
		t.Errorf("identities of the other provider = %d, want 1", n)
	}
}

func TestOidcFlowsRequireWhatTheirIntentNeeds(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ada := insertUser(t, pool, "ada@example.com", schemaNow())
	provider := mustInsertProvider(t, pool, "corp")
	session := storedSession(t, pool, ada, 1)
	invite := inviteID(t, pool, "new@example.com", tokenHash(2))
	unknown := uuid.NewV7()

	flow := func(change func(*flowRow)) flowRow {
		row := validFlow(provider)
		change(&row)

		return row
	}

	for name, row := range map[string]flowRow{
		"signin":                        validFlow(provider),
		"link with its session":         flow(func(r *flowRow) { r.intent, r.sessionID = "link", &session }),
		"invite with its link":          flow(func(r *flowRow) { r.intent, r.linkID = "invite", &invite }),
		"a 128-character PKCE verifier": flow(func(r *flowRow) { r.verifier = strings.Repeat("v", 128) }),
	} {
		if _, err := insertFlow(pool, row); err != nil {
			t.Errorf("a valid flow (%s) was rejected: %v", name, err)
		}
	}

	tests := map[string]struct {
		change     func(*flowRow)
		code       string
		constraint string
	}{
		"unknown intent":         {func(r *flowRow) { r.intent = "signup" }, checkViolation, flowsIntentCheck},
		"link without a session": {func(r *flowRow) { r.intent = "link" }, checkViolation, flowsSessionCheck},
		"signin with a session":  {func(r *flowRow) { r.sessionID = &session }, checkViolation, flowsSessionCheck},
		"invite with a session": {
			func(r *flowRow) { r.intent, r.sessionID, r.linkID = "invite", &session, &invite },
			checkViolation, flowsSessionCheck,
		},
		"invite without a link": {func(r *flowRow) { r.intent = "invite" }, checkViolation, flowsLinkCheck},
		"signin with a link":    {func(r *flowRow) { r.linkID = &invite }, checkViolation, flowsLinkCheck},
		"link with a link": {
			func(r *flowRow) { r.intent, r.sessionID, r.linkID = "link", &session, &invite },
			checkViolation, flowsLinkCheck,
		},
		"empty nonce": {func(r *flowRow) { r.nonce = "" }, checkViolation, flowsNonceCheck},
		"PKCE verifier below 43": {
			func(r *flowRow) { r.verifier = strings.Repeat("v", 42) }, checkViolation, flowsVerifierCheck,
		},
		"PKCE verifier beyond 128": {
			func(r *flowRow) { r.verifier = strings.Repeat("v", 129) }, checkViolation, flowsVerifierCheck,
		},
		"unknown provider": {func(r *flowRow) { r.providerID = unknown }, foreignKeyError, flowsProviderFKey},
		"unknown session": {
			func(r *flowRow) { r.intent, r.sessionID = "link", &unknown }, foreignKeyError, flowsSessionFKey,
		},
		"unknown link": {func(r *flowRow) { r.intent, r.linkID = "invite", &unknown }, foreignKeyError, flowsLinkFKey},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := insertFlow(pool, flow(tc.change))
			requireViolation(t, err, tc.code, tc.constraint)
		})
	}
}

func TestOidcFlowsEndWithTheirProviderSessionOrLink(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := context.Background()
	ada := insertUser(t, pool, "ada@example.com", schemaNow())
	corp := mustInsertProvider(t, pool, "corp")
	other := mustInsertProvider(t, pool, "other")
	session := storedSession(t, pool, ada, 1)
	invite := inviteID(t, pool, "new@example.com", tokenHash(2))

	linkRow, inviteRow := validFlow(corp), validFlow(corp)
	linkRow.intent, linkRow.sessionID = "link", &session
	inviteRow.intent, inviteRow.linkID = "invite", &invite

	linkFlow := mustInsertFlow(t, pool, linkRow)
	inviteFlow := mustInsertFlow(t, pool, inviteRow)
	corpFlow := mustInsertFlow(t, pool, validFlow(corp))
	otherFlow := mustInsertFlow(t, pool, validFlow(other))

	flowExists := func(id uuid.UUID) bool {
		return count(t, pool, `SELECT count(*) FROM oidc_flows WHERE id = $1`, id) == 1
	}

	for _, step := range []struct{ query, what string }{
		{`DELETE FROM sessions WHERE id = $1`, "the session"},
		{`DELETE FROM one_time_links WHERE id = $1`, "the invite"},
		{`DELETE FROM identity_providers WHERE id = $1`, "the provider"},
	} {
		target := map[string]uuid.UUID{"the session": session, "the invite": invite, "the provider": corp}[step.what]
		if _, err := pool.Exec(ctx, step.query, target); err != nil {
			t.Fatalf("deleting %s: %v", step.what, err)
		}
	}

	requireEqual(t, "the link flow kept after its session ended", flowExists(linkFlow), false)
	requireEqual(t, "the invite flow kept after its link was deleted", flowExists(inviteFlow), false)
	requireEqual(t, "the flow kept after its provider was deleted", flowExists(corpFlow), false)
	requireEqual(t, "the flow of another provider kept", flowExists(otherFlow), true)
}
