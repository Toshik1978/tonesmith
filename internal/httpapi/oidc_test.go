package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/httpapi"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

// The tests in this file prove the operations of identity providers and linked identities: 001/FR-026, 001/FR-027,
// 001/FR-028, 001/FR-029, 001/FR-030, 001/FR-031, 001/FR-032.

const (
	// flowCookieName is the cookie that binds a sign-in at a provider to the browser that started it.
	flowCookieName = "__Host-tonesmith_oidc_flow"
	// inviteCookieName is the cookie that holds the token of the invite a browser opened, to join through a provider.
	inviteCookieName = "__Host-tonesmith_oidc_invite"
	corpSlug         = "corp"
	corpPath         = "/auth/oidc/corp"
	providersPath    = "/api/v1/admin/identity-providers"
	// providerTimeout limits a request to the fake provider. It is far beyond what a healthy one needs, also on a
	// loaded machine, so that it fails no test by itself.
	providerTimeout = 10 * time.Second
)

// provider is a decoded Provider.
type provider struct {
	ID              string   `json:"id"`
	Slug            string   `json:"slug"`
	DisplayName     string   `json:"display_name"`
	Issuer          string   `json:"issuer"`
	ClientID        string   `json:"client_id"`
	Scopes          []string `json:"scopes"`
	Enabled         bool     `json:"enabled"`
	ClientSecretSet bool     `json:"client_secret_set"`
	RedirectURI     string   `json:"redirect_uri"`
}

// linkedIdentity is a decoded LinkedIdentity.
type linkedIdentity struct {
	ID           string     `json:"id"`
	ProviderSlug string     `json:"provider_slug"`
	ProviderName string     `json:"provider_name"`
	EmailHint    *string    `json:"email_hint"`
	LinkedAt     time.Time  `json:"linked_at"`
	LastUsedAt   *time.Time `json:"last_used_at"`
}

// withOIDC returns an option that serves sign-in through fake, with the default settings registry, whose client
// secrets are stored in the fixture's database.
func (f *accountsFixture) withOIDC(t *testing.T, fake *fakeoidc.Provider) func(opts *httpapi.Options) {
	t.Helper()

	key := sha256.Sum256([]byte("k1"))
	keys := []config.EncryptionKey{{ID: "k1", Key: key[:]}}
	testutil.RegisterEncryptionKeys(t, keys...)

	keyring, err := secrets.NewKeyring(keys, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	return func(opts *httpapi.Options) {
		// The verifier logs where the handler does, as in the application.
		verifier, err := oidc.NewVerifier(oidc.Config{
			Logger: opts.Logger, Clock: f.clock, HTTPClient: fake.Client(),
			RequestTimeout: providerTimeout, RetryBaseDelay: time.Millisecond, RetryMaxDelay: time.Millisecond,
		})
		if err != nil {
			t.Fatalf("NewVerifier: %v", err)
		}

		// The guard of turning password sign-in off, as the application wires it.
		opts.Settings = settings.NewService(settings.Config{
			DB: store.NewDB(f.pool), Registry: settings.Default(), Keyring: keyring, Clock: f.clock,
			Guards: []settings.Guard{oidc.PasswordSignInGuard()},
		})
		opts.Providers = oidc.NewProviders(oidc.ProvidersConfig{
			DB: store.NewDB(f.pool), Settings: opts.Settings, PublicURL: publicURL, Clock: f.clock,
		})
		opts.Flows = oidc.NewFlows(oidc.FlowsConfig{
			DB: store.NewDB(f.pool), Verifier: verifier, Providers: opts.Providers, Settings: opts.Settings,
			Sessions: opts.Sessions, Links: opts.Links, Clock: f.clock, Random: clock.RealRandom{},
		})
	}
}

// oidcWorld is a database with a signed-in administrator, on a handler that serves linked sign-in through a fake
// provider, which is configured as corp once corp is called.
type oidcWorld struct {
	*accountsFixture

	h     harness
	fake  *fakeoidc.Provider
	admin *testutil.Contract
}

func newOIDCWorld(t *testing.T) *oidcWorld {
	t.Helper()

	f := newAccountsFixture(t)
	fake := fakeoidc.New(t, f.clock)
	h := f.harnessWith(t, f.withOIDC(t, fake), adminEmail)
	w := &oidcWorld{accountsFixture: f, h: h, fake: fake, admin: browser(t, h)}
	f.signUp(t, w.admin)

	return w
}

// corpWrite is the configuration of corp, the fake provider, as the administrator sends it.
func (w *oidcWorld) corpWrite() map[string]any {
	return map[string]any{
		"slug": corpSlug, "display_name": "Corp ID", "issuer": w.fake.Issuer(), "client_id": fakeoidc.ClientID,
		"client_secret": fakeoidc.ClientSecret, "enabled": true,
	}
}

// corpUpdate is the configuration of corp as the administrator sends it to change corp: without the issuer, which is
// set when a provider is added.
func (w *oidcWorld) corpUpdate() map[string]any {
	update := w.corpWrite()
	delete(update, "issuer")

	return update
}

// corp configures the fake provider as corp through the administrator and returns it.
func (w *oidcWorld) corp(t *testing.T) provider {
	t.Helper()

	resp := w.admin.JSON(http.MethodPost, providersPath, w.corpWrite())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("creating corp: status = %d, want 201: %s", resp.StatusCode, readBody(t, resp))
	}

	var created provider
	decodeBody(t, resp, &created)

	return created
}

// browser returns a new signed-out browser on the world's handler.
func (w *oidcWorld) browser(t *testing.T) *testutil.Contract {
	t.Helper()

	return browser(t, w.h)
}

// member invites email, completes the invite with a password in a new browser and returns the signed-in browser.
func (w *oidcWorld) member(t *testing.T, email string) *testutil.Contract {
	t.Helper()

	c := w.browser(t)
	resp := completeLink(c, invite(t, w.admin, email).token(), memberName, goodPassword)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("joining as %s: status = %d, want 204", email, resp.StatusCode)
	}

	return c
}

// runAt starts a flow at the provider slug in c with query and brings it back to the callback.
func (w *oidcWorld) runAt(t *testing.T, c *testutil.Contract, slug, query string) *http.Response {
	t.Helper()

	resp := c.Get("/auth/oidc/" + slug + "/start?" + query)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("starting %s at %s: status = %d, want 302: %s", query, slug, resp.StatusCode, readBody(t, resp))
	}

	code, state, err := w.fake.Authorize(context.Background(), resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	return comeBack(c, slug, url.Values{"code": {code}, "state": {state}})
}

// authorize starts a flow at corp in c with query and plays the browser at the provider, returning the code and
// state the provider sends back.
func (w *oidcWorld) authorize(t *testing.T, c *testutil.Contract, query string) (code, state string) {
	t.Helper()

	resp := c.Get(corpPath + "/start?" + query)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("starting %s: status = %d, want 302: %s", query, resp.StatusCode, readBody(t, resp))
	}

	code, state, err := w.fake.Authorize(context.Background(), resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	return code, state
}

// callback brings the browser c back to corp's callback with code and state.
func callback(c *testutil.Contract, code, state string) *http.Response {
	return comeBack(c, corpSlug, url.Values{"code": {code}, "state": {state}})
}

// comeBack sends c to the callback of the provider slug as the browser does when the provider, another site, sends it
// back.
func comeBack(c *testutil.Contract, slug string, query url.Values) *http.Response {
	req := c.NewRequest(http.MethodGet, "/auth/oidc/"+slug+"/callback?"+query.Encode(), nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")

	return c.Do(req)
}

// invite has the administrator signed in to admin invite email, and returns the link.
func invite(t *testing.T, admin *testutil.Contract, email string) issuedLink {
	t.Helper()

	return shownLink(t, createInvite(admin, email))
}

// run starts a flow at corp in c with query and brings it back to the callback.
func (w *oidcWorld) run(t *testing.T, c *testutil.Contract, query string) *http.Response {
	t.Helper()

	code, state := w.authorize(t, c, query)

	return callback(c, code, state)
}

// openInvite opens the invite link in c as the invite page does, inspecting its token, which gives c the invite
// cookie, and returns the query of the start that joins through a provider.
func openInvite(t *testing.T, c *testutil.Contract, link issuedLink) string {
	t.Helper()

	resp := c.JSON(http.MethodPost, "/api/v1/links/inspect", map[string]string{"token": link.token()})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("inspecting the invite: status = %d, want 200: %s", resp.StatusCode, readBody(t, resp))
	}

	return "intent=invite"
}

// readBody returns the body of resp, which stays readable.
func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the response: %v", err)
	}

	resp.Body = io.NopCloser(bytes.NewReader(body))

	return string(body)
}

// requireRedirect checks that resp sends the browser to location.
func requireRedirect(t *testing.T, resp *http.Response, location string) {
	t.Helper()

	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != location {
		t.Fatalf("response = %d to %q, want 302 to %q", resp.StatusCode, resp.Header.Get("Location"), location)
	}
}

// requireStartRefused checks that resp sends the browser to location, the sign-in page with the code of what went
// wrong, and sets no cookie: a refused start binds nothing to the browser.
func requireStartRefused(t *testing.T, resp *http.Response, location string) {
	t.Helper()

	requireRedirect(t, resp, location)

	if cookies := resp.Cookies(); len(cookies) != 0 {
		t.Errorf("the refused start set cookies %v, want none", cookies)
	}
}

// identitiesOf lists the linked identities of the user signed in to c.
func identitiesOf(t *testing.T, c *testutil.Contract) []linkedIdentity {
	t.Helper()

	resp := c.Get("/api/v1/me/identities")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("listing the identities: status = %d, want 200", resp.StatusCode)
	}

	var list []linkedIdentity
	decodeBody(t, resp, &list)

	return list
}

// signInCountOf returns the auth_sign_in_total value of method and outcome in h.
func signInCountOf(t *testing.T, h harness, method, outcome string) float64 {
	t.Helper()

	return signInsBy(t, h.metrics.Registry(), method)[outcome]
}

func TestAdministratorsManageIdentityProviders(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)

	created := w.corp(t)
	want := provider{
		ID: created.ID, Slug: corpSlug, DisplayName: "Corp ID", Issuer: w.fake.Issuer(), ClientID: fakeoidc.ClientID,
		Scopes: []string{"openid", "email", "profile"}, Enabled: true, ClientSecretSet: true,
		RedirectURI: publicURL + "/auth/oidc/corp/callback",
	}
	if !reflect.DeepEqual(created, want) {
		t.Errorf("created = %+v, want %+v", created, want)
	}

	resp := w.admin.Get(providersPath)
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK || strings.Contains(body, fakeoidc.ClientSecret) {
		t.Fatalf("listing: status = %d, body %s; want 200 without the client secret", resp.StatusCode, body)
	}

	var list []provider
	decodeBody(t, resp, &list)

	if !reflect.DeepEqual(list, []provider{want}) {
		t.Errorf("list = %+v, want %+v", list, []provider{want})
	}

	update := w.corpUpdate()
	update["display_name"] = "Corp Login"
	delete(update, "client_secret")

	resp = w.admin.JSON(http.MethodPut, providersPath+"/"+created.ID, update)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("updating: status = %d, want 200", resp.StatusCode)
	}

	var updated provider
	decodeBody(t, resp, &updated)

	if updated.DisplayName != "Corp Login" || !updated.ClientSecretSet {
		t.Errorf("updated = %+v, want renamed with the client secret kept", updated)
	}

	wantStatus(t, w.admin.JSON(http.MethodDelete, providersPath+"/"+created.ID, nil), http.StatusNoContent)

	if n := w.count(t, "SELECT count(*) FROM identity_providers"); n != 0 {
		t.Errorf("%d providers left, want none", n)
	}

	if n := w.count(t, "SELECT count(*) FROM security_events WHERE kind = 'provider_changed'"); n != 3 {
		t.Errorf("%d provider_changed events, want 3", n)
	}
}

func TestOnlyAdministratorsManageIdentityProviders(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	created := w.corp(t)
	member := w.member(t, memberEmail)
	anonymous := w.browser(t)

	for _, c := range []struct {
		name   string
		client *testutil.Contract
		status int
		code   string
	}{
		{"a member", member, http.StatusForbidden, "forbidden"},
		{"a signed-out browser", anonymous, http.StatusUnauthorized, "unauthenticated"},
	} {
		wantProblem(t, c.client.Get(providersPath), c.status, c.code)
		wantProblem(t, c.client.JSON(http.MethodPost, providersPath, w.corpWrite()), c.status, c.code)
		wantProblem(t, c.client.JSON(http.MethodPut, providersPath+"/"+created.ID, w.corpUpdate()), c.status,
			c.code)
		wantProblem(t, c.client.JSON(http.MethodDelete, providersPath+"/"+created.ID, nil), c.status, c.code)
	}

	if n := w.count(t, "SELECT count(*) FROM identity_providers"); n != 1 {
		t.Errorf("%d providers, want corp only", n)
	}
}

func TestAdminProviderChangesAreRefusedWithTheContractsProblems(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	created := w.corp(t)

	insecure := w.corpWrite()
	insecure["slug"] = "acme"
	insecure["issuer"] = "http://login.example.com"
	insecure["scopes"] = []string{"email"}

	p := wantProblem(t, w.admin.JSON(http.MethodPost, providersPath, insecure), http.StatusUnprocessableEntity,
		"invalid_provider")
	wantFields(t, p, "issuer", "scopes")

	wantProblem(t, w.admin.JSON(http.MethodPost, providersPath, w.corpWrite()), http.StatusConflict, "slug_taken")

	req := w.admin.NewRequest(http.MethodPost, providersPath, strings.NewReader(`{"slug":"Not A Slug",`+
		`"display_name":"x","issuer":"https://a.example.com","client_id":"x","enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	wantProblem(t, w.admin.DoInvalid(req), http.StatusBadRequest, "invalid_request")

	unknown := providersPath + "/" + uuid.NewV7().String()
	wantProblem(t, w.admin.JSON(http.MethodPut, unknown, w.corpUpdate()), http.StatusNotFound, "not_found")
	wantProblem(t, w.admin.JSON(http.MethodDelete, unknown, nil), http.StatusNotFound, "not_found")

	invalid := w.corpUpdate()
	invalid["client_secret"] = ""
	p = wantProblem(t, w.admin.JSON(http.MethodPut, providersPath+"/"+created.ID, invalid),
		http.StatusUnprocessableEntity, "invalid_provider")
	wantFields(t, p, "client_secret")
}

// The issuer of a provider is set when it is added. An update does not carry it and keeps it; one that names an issuer
// is a request the contract does not allow, and changes nothing.
func TestAnUpdateKeepsTheIssuerOfTheProvider(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	created := w.corp(t)
	path := providersPath + "/" + created.ID

	update := w.corpUpdate()
	update["display_name"] = "Corp Login"
	delete(update, "client_secret")

	resp := w.admin.JSON(http.MethodPut, path, update)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("updating: status = %d, want 200: %s", resp.StatusCode, readBody(t, resp))
	}

	var updated provider
	decodeBody(t, resp, &updated)

	want := created
	want.DisplayName = "Corp Login"

	if !reflect.DeepEqual(updated, want) {
		t.Errorf("updated = %+v, want %+v: renamed, at the same issuer, with the client secret kept", updated, want)
	}

	req := w.admin.NewRequest(http.MethodPut, path, strings.NewReader(`{"slug":"`+corpSlug+`",`+
		`"display_name":"Corp Login","issuer":"https://new.example.com","client_id":"`+fakeoidc.ClientID+`",`+
		`"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	wantProblem(t, w.admin.DoInvalid(req), http.StatusBadRequest, "invalid_request")

	var list []provider
	decodeBody(t, w.admin.Get(providersPath), &list)

	if !reflect.DeepEqual(list, []provider{want}) {
		t.Errorf("after the refusal the providers are %+v, want %+v", list, []provider{want})
	}
}

func TestAProviderThatIsSomeonesOnlySignInMethodIsNotRemoved(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	created := w.corp(t)

	// grace joins with her corp identity instead of a password, so corp is her only way in.
	grace := w.browser(t)
	requireRedirect(t, w.run(t, grace, openInvite(t, grace, invite(t, w.admin, memberEmail))), "/")

	refused := wantProblem(t, w.admin.JSON(http.MethodDelete, providersPath+"/"+created.ID, nil),
		http.StatusConflict, "last_sign_in_method")
	if !strings.Contains(refused.Detail, "passkey") {
		t.Errorf("detail = %q, want it to name a passkey", refused.Detail)
	}

	disabled := w.corpUpdate()
	disabled["enabled"] = false
	wantProblem(t, w.admin.JSON(http.MethodPut, providersPath+"/"+created.ID, disabled), http.StatusConflict,
		"last_sign_in_method")

	if n := w.count(t, "SELECT count(*) FROM external_identities"); n != 1 {
		t.Errorf("%d identities, want grace's kept", n)
	}
}

func TestListSignInProvidersShowsTheEnabledProvidersToEveryone(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	off := w.corpWrite()
	off["slug"], off["display_name"], off["enabled"] = "off", "Off ID", false

	if resp := w.admin.JSON(http.MethodPost, providersPath, off); resp.StatusCode != http.StatusCreated {
		t.Fatalf("creating off: status = %d, want 201", resp.StatusCode)
	}

	resp := w.browser(t).Get("/api/v1/auth/providers")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var list []map[string]string
	decodeBody(t, resp, &list)

	if want := []map[string]string{{"slug": corpSlug, "display_name": "Corp ID"}}; !reflect.DeepEqual(list, want) {
		t.Errorf("providers = %v, want %v", list, want)
	}
}

func TestAUserLinksAnIdentityAndSignsInWithIt(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	grace := w.member(t, memberEmail)

	requireRedirect(t, w.run(t, grace, "intent=link"), "/settings/identities")

	listed := identitiesOf(t, grace)
	if len(listed) != 1 || listed[0].ProviderSlug != corpSlug || listed[0].ProviderName != "Corp ID" ||
		listed[0].EmailHint == nil || *listed[0].EmailHint != "user@example.com" {
		t.Fatalf("identities = %+v, want the corp identity", listed)
	}

	if others := identitiesOf(t, w.admin); len(others) != 0 {
		t.Errorf("the administrator sees identities %+v, want none of grace's", others)
	}

	// A new browser signs grace in through corp.
	browser := w.browser(t)
	requireRedirect(t, w.run(t, browser, "intent=signin"), "/")

	resp := browser.Get("/api/v1/me")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /me after signing in: status = %d, want 200", resp.StatusCode)
	}

	var signedIn me
	decodeBody(t, resp, &signedIn)

	if signedIn.Email != memberEmail {
		t.Errorf("signed in as %s, want %s", signedIn.Email, memberEmail)
	}

	if got := signInCountOf(t, w.h, "oidc", "success"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,success} = %v, want 1", got)
	}
}

func TestAnInviteeJoinsWithAnIdentityInsteadOfAPassword(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	link := invite(t, w.admin, memberEmail)
	browser := w.browser(t)

	code, state := w.authorize(t, browser, openInvite(t, browser, link))
	finished := callback(browser, code, state)
	requireRedirect(t, finished, "/")
	// The invite is used up, so the browser need not keep its token.
	requireInviteCookieCleared(t, finished)

	resp := browser.Get("/api/v1/me")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /me after joining: status = %d, want 200", resp.StatusCode)
	}

	var joined me
	decodeBody(t, resp, &joined)

	if joined.Email != memberEmail || joined.HasPassword {
		t.Errorf("joined as %+v, want %s without a password", joined, memberEmail)
	}

	if listed := identitiesOf(t, browser); len(listed) != 1 {
		t.Errorf("identities = %+v, want the one joined with", listed)
	}

	// The invite is used up.
	gone := w.browser(t).
		JSON(http.MethodPost, "/api/v1/links/inspect", map[string]string{"token": link.token()})
	wantProblem(t, gone, http.StatusGone, "link_gone")
}

// Inspecting an open invite gives the browser the invite cookie, which holds the invite's token for ten
// minutes, kept from scripts, sent over HTTPS only and on top-level navigations from other sites. An invite
// that is not open does not set it (nor does any other link: TestInspectLinkDescribesAnOpenSetupLink).
func TestInspectingAnOpenInviteSetsTheInviteCookie(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	link := invite(t, w.admin, memberEmail)
	token := link.token()

	resp := w.browser(t).JSON(http.MethodPost, "/api/v1/links/inspect", map[string]string{"token": token})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("inspecting the invite: status = %d, want 200", resp.StatusCode)
	}

	requireInviteCookie(t, resp, token, w.clock.Now().Add(10*time.Minute))

	revoked := invite(t, w.admin, "revoked@example.com")
	wantStatus(t, w.admin.JSON(http.MethodDelete, "/api/v1/admin/invites/"+revoked.ID, nil), http.StatusNoContent)

	gone := w.browser(t).JSON(http.MethodPost, "/api/v1/links/inspect",
		map[string]string{"token": revoked.token()})
	if gone.StatusCode != http.StatusGone || len(gone.Cookies()) != 0 {
		t.Errorf("inspecting a revoked invite: %d with cookies %+v, want 410 and none", gone.StatusCode, gone.Cookies())
	}
}

// The address of a start reaches the logs of proxies and the history of the browser, so it names no invite: an
// invite is joined through a provider only in a browser that has opened the invite link, whose inspection gave it the
// invite cookie. Whoever read the invite's ID somewhere cannot join with it in another browser.
func TestAnInviteIsJoinedThroughAProviderOnlyInTheBrowserThatOpenedItsLink(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	link := invite(t, w.admin, memberEmail)

	// The invitee opens the link.
	invitee := w.browser(t)
	query := openInvite(t, invitee, link)

	// Another browser that knows the invite's ID, and even sends it as the start did before, starts nothing.
	other := w.browser(t)
	requireStartRefused(t, other.Get(corpPath+"/start?intent=invite&flow_link="+link.ID), "/sign-in?error=link_gone")
	requireStartRefused(t, other.Get(corpPath+"/start?intent=invite"), "/sign-in?error=link_gone")

	if resp := other.Get("/api/v1/me"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /me in the other browser: status = %d, want 401", resp.StatusCode)
	}

	if n := w.count(t, "SELECT count(*) FROM oidc_flows"); n != 0 {
		t.Errorf("%d flows stored, want none", n)
	}

	// The invitee joins.
	requireRedirect(t, w.run(t, invitee, query), "/")

	var joined me
	decodeBody(t, invitee.Get("/api/v1/me"), &joined)

	if joined.Email != memberEmail {
		t.Errorf("joined as %s, want %s", joined.Email, memberEmail)
	}
}

func TestStartOidcSendsTheBrowserBackToTheSignInPageWhenItCannotStart(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	created := w.corp(t)
	anonymous := w.browser(t)

	requireStartRefused(t, anonymous.Get("/auth/oidc/unknown/start?intent=signin"),
		"/sign-in?error=provider_not_found")
	requireStartRefused(t, anonymous.Get(corpPath+"/start?intent=link"), "/sign-in?error=session_required")

	// A browser without the invite cookie has no invite to join.
	requireStartRefused(t, anonymous.Get(corpPath+"/start?intent=invite"), "/sign-in?error=link_gone")

	// Nor has one whose invite is no longer open, which comes before the provider, whether or not there is one.
	revoked := w.browser(t)
	link := invite(t, w.admin, "revoked@example.com")
	query := openInvite(t, revoked, link)
	wantStatus(t, w.admin.JSON(http.MethodDelete, "/api/v1/admin/invites/"+link.ID, nil), http.StatusNoContent)
	requireStartRefused(t, revoked.Get(corpPath+"/start?"+query), "/sign-in?error=link_gone")
	requireStartRefused(t, revoked.Get("/auth/oidc/unknown/start?"+query), "/sign-in?error=link_gone")

	// A provider an administrator has disabled is as unknown as one that never existed.
	disabled := w.corpUpdate()
	disabled["enabled"] = false

	if resp := w.admin.JSON(http.MethodPut, providersPath+"/"+created.ID, disabled); resp.StatusCode != http.StatusOK {
		t.Fatalf("disabling corp: status = %d, want 200: %s", resp.StatusCode, readBody(t, resp))
	}

	requireStartRefused(t, anonymous.Get(corpPath+"/start?intent=signin"), "/sign-in?error=provider_not_found")

	if n := w.count(t, "SELECT count(*) FROM oidc_flows"); n != 0 {
		t.Errorf("%d flows stored, want none", n)
	}
}

// An invite signs its invitee in, so it is not started in a browser that is signed in: that session would be
// replaced by the new account's. The browser goes back like any refused start, with no flow stored.
func TestStartingAnInviteInABrowserThatIsSignedInIsRefused(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	link := invite(t, w.admin, memberEmail)

	requireStartRefused(t, w.admin.Get(corpPath+"/start?"+openInvite(t, w.admin, link)), "/sign-in?error=signed_in")

	if n := w.count(t, "SELECT count(*) FROM oidc_flows"); n != 0 {
		t.Errorf("%d flows stored, want none", n)
	}
}

// startFrom starts a flow at the provider slug in c with query, with site as the values of Sec-Fetch-Site: what a
// browser says about the page that sent it here. Without a value the request has no such header.
func startFrom(c *testutil.Contract, slug, query string, site ...string) *http.Response {
	req := c.NewRequest(http.MethodGet, "/auth/oidc/"+slug+"/start?"+query, nil)
	req.Header["Sec-Fetch-Site"] = site

	return c.Do(req)
}

// Another site must not have an invite that this browser opened joined with the identity that the browser has at the
// provider.
func TestJoiningStartsOnlyFromAPageOfThisInstance(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	browser := w.browser(t)
	query := openInvite(t, browser, invite(t, w.admin, memberEmail))

	requireStartRefused(t, startFrom(browser, corpSlug, query, "cross-site"), "/sign-in?error=cross_site_request")
	requireStartRefused(t, startFrom(browser, corpSlug, query), "/sign-in?error=cross_site_request")

	if n := w.count(t, "SELECT count(*) FROM oidc_flows"); n != 0 {
		t.Errorf("%d flows stored, want none", n)
	}

	requireRedirect(t, w.run(t, browser, query), "/")
}

// A page of another site can send a signed-in browser to the start of a link. The identity that browser has at the
// provider may be somebody else's, who could then sign in to the account.
func TestLinkingStartsOnlyFromAPageOfThisInstance(t *testing.T) {
	t.Parallel()

	const refused = "/sign-in?error=cross_site_request"

	tests := map[string][]string{
		"a page of another site":        {"cross-site"},
		"a page of a sibling subdomain": {"same-site"},
		"a link in another program":     {"none"},
		"an unknown value":              {"elsewhere"},
		"an empty value":                {""},
		"no header":                     nil,
	}

	for name, site := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := newOIDCWorld(t)
			w.corp(t)

			requireStartRefused(t, startFrom(w.admin, corpSlug, "intent=link", site...), refused)
			// The answer does not tell which providers there are.
			requireStartRefused(t, startFrom(w.admin, "unknown", "intent=link", site...), refused)
			// Whoever is signed out is told to sign in first, wherever they come from, and nothing about the provider.
			requireStartRefused(t, startFrom(w.browser(t), "unknown", "intent=link", site...),
				"/sign-in?error=session_required")

			if n := w.count(t, "SELECT count(*) FROM oidc_flows"); n != 0 {
				t.Errorf("%d flows stored, want none", n)
			}

			if n := w.fake.Requests(fakeoidc.DiscoveryEndpoint); n != 0 {
				t.Errorf("the provider was contacted %d times, want never", n)
			}

			if got := signInCountOf(t, w.h, "oidc", "refused"); got != 0 {
				t.Errorf("auth_sign_in_total{oidc,refused} = %v, want 0: a link signs nobody in", got)
			}

			// The same browser links when the user asks for it on the page.
			resp := startFrom(w.admin, corpSlug, "intent=link", "same-origin")
			if resp.StatusCode != http.StatusFound {
				t.Fatalf("starting on the page: status = %d, want 302", resp.StatusCode)
			}

			code, state, err := w.fake.Authorize(context.Background(), resp.Header.Get("Location"))
			if err != nil {
				t.Fatalf("Authorize: %v", err)
			}

			requireRedirect(t, callback(w.admin, code, state), "/settings/identities")

			if listed := identitiesOf(t, w.admin); len(listed) != 1 {
				t.Errorf("identities = %+v, want the linked one", listed)
			}
		})
	}
}

// Whoever finds a session that was left open must not be able to link an identity of their own, which would keep
// signing in to the account. Signing in again is the way on.
func TestLinkingNeedsARecentSignIn(t *testing.T) {
	t.Parallel()

	const refused = "/sign-in?error=reconfirmation_required"

	w := newOIDCWorld(t)
	w.corp(t)

	w.clock.Advance(auth.ReconfirmationWindow + time.Second)

	// The session is used first, so that the requests compared have no use of it to record.
	requireSignedInAs(t, w.admin, adminEmail)

	before := w.signInFootprint(t)

	requireStartRefused(t, startFrom(w.admin, corpSlug, "intent=link", "same-origin"), refused)
	// The answer does not tell which providers there are.
	requireStartRefused(t, startFrom(w.admin, "unknown", "intent=link", "same-origin"), refused)
	// Where the request comes from is looked at first.
	requireStartRefused(t, startFrom(w.admin, corpSlug, "intent=link", "cross-site"),
		"/sign-in?error=cross_site_request")

	if after := w.signInFootprint(t); after != before {
		t.Errorf("after the refused starts: %+v, want nothing to change from %+v", after, before)
	}

	signInAfresh(t, w.admin)
	requireRedirect(t, w.run(t, w.admin, "intent=link"), "/settings/identities")

	if listed := identitiesOf(t, w.admin); len(listed) != 1 {
		t.Errorf("identities = %+v, want the linked one", listed)
	}
}

// A user without a password signs in again through the provider they have, also while password sign-in is off.
func TestAUserWithoutAPasswordLinksAfterSigningInAgainThroughTheProvider(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	w.setPasswordSignIn(t, false)

	second := w.corpWrite()
	second["slug"], second["display_name"] = "second", "Second ID"

	if resp := w.admin.JSON(http.MethodPost, providersPath, second); resp.StatusCode != http.StatusCreated {
		t.Fatalf("creating second: status = %d, want 201: %s", resp.StatusCode, readBody(t, resp))
	}

	grace := w.browser(t)

	w.fake.SetUser(fakeoidc.User{Subject: "grace-at-corp"})
	requireRedirect(t, w.run(t, grace, openInvite(t, grace, invite(t, w.admin, memberEmail))), "/")

	w.clock.Advance(auth.ReconfirmationWindow + time.Second)
	requireStartRefused(t, startFrom(grace, "second", "intent=link", "same-origin"),
		"/sign-in?error=reconfirmation_required")

	// A provider that lets her through from a session of its own proves nothing new.
	w.fake.SetClaims(func(claims map[string]any) {
		claims["auth_time"] = w.clock.Now().Add(-auth.ReconfirmationWindow - time.Second).Unix()
	})
	wantSignedOut(t, grace)
	requireRedirect(t, w.run(t, grace, "intent=signin"), "/")
	requireStartRefused(t, startFrom(grace, "second", "intent=link", "same-origin"),
		"/sign-in?error=reconfirmation_required")

	w.fake.SetClaims(nil)
	wantSignedOut(t, grace)
	requireRedirect(t, w.run(t, grace, "intent=signin"), "/")

	w.fake.SetUser(fakeoidc.User{Subject: "grace-at-second"})
	requireRedirect(t, w.runAt(t, grace, "second", "intent=link"), "/settings/identities")

	if listed := identitiesOf(t, grace); len(listed) != 2 {
		t.Errorf("identities = %+v, want both", listed)
	}
}

// Signing in is offered by links anywhere, such as in a portal or a message.
func TestSigningInStartsFromAnotherSite(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	resp := startFrom(w.browser(t), corpSlug, "intent=signin", "cross-site")
	if location := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound ||
		!strings.HasPrefix(location, w.fake.Issuer()) {
		t.Errorf("starting a sign-in: %d to %q, want 302 to the provider", resp.StatusCode, location)
	}

	if n := w.count(t, "SELECT count(*) FROM oidc_flows"); n != 1 {
		t.Errorf("%d flows stored, want one", n)
	}
}

// signInFootprint is what a sign-in through corp leaves behind when it gets anywhere: what is asked of the provider,
// the flows, sessions and events that are stored, and the attempts that are counted.
type signInFootprint struct {
	discoveries, redeemed, flows, sessions, events int
	counted                                        float64
}

func (w *oidcWorld) signInFootprint(t *testing.T) signInFootprint {
	t.Helper()

	footprint := signInFootprint{
		discoveries: w.fake.Requests(fakeoidc.DiscoveryEndpoint),
		redeemed:    w.fake.Requests(fakeoidc.TokenEndpoint),
		flows: w.count(
			t,
			"SELECT count(*) FROM oidc_flows",
		),
		sessions: w.count(t, "SELECT count(*) FROM sessions"),
		events:   w.count(t, "SELECT count(*) FROM security_events"),
	}

	for _, outcome := range []string{
		"success", "invalid_credentials", "refused", "throttled", "provider_unavailable", "error",
	} {
		footprint.counted += signInCountOf(t, w.h, "oidc", outcome)
	}

	return footprint
}

// requireSignedInAs checks that c is signed in as email.
func requireSignedInAs(t *testing.T, c *testutil.Contract, email string) {
	t.Helper()

	resp := c.Get("/api/v1/me")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /me: status = %d, want 200", resp.StatusCode)
	}

	var signedIn me
	decodeBody(t, resp, &signedIn)

	if signedIn.Email != email {
		t.Errorf("signed in as %s, want %s", signedIn.Email, email)
	}
}

// Any page can send a browser to the start of a sign-in, and the identity which that browser has at the provider may be
// somebody else's. A browser that is signed in goes to the home page instead, as the user it was.
func TestASignInDoesNotStartInABrowserThatIsSignedIn(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	grace := w.member(t, memberEmail)
	requireRedirect(t, w.run(t, grace, "intent=link"), "/settings/identities")

	token, before := sessionToken(w.admin), w.signInFootprint(t)

	for _, site := range []string{"cross-site", "same-origin", "none"} {
		requireStartRefused(t, startFrom(w.admin, corpSlug, "intent=signin", site), "/")
		// The answer does not tell which providers there are.
		requireStartRefused(t, startFrom(w.admin, "unknown", "intent=signin", site), "/")
	}

	if after := w.signInFootprint(t); after != before {
		t.Errorf("after the starts: %+v, want nothing to change from %+v", after, before)
	}

	if sessionToken(w.admin) != token {
		t.Error("the session was replaced")
	}

	requireSignedInAs(t, w.admin, adminEmail)
}

// A browser can sign in while it is at the provider, in another tab. The sign-in that comes back then ends on the home
// page and leaves the session alone, whoever the provider says it is.
func TestASignInThatComesBackToASignedInBrowserKeepsItsSession(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		signInMeanwhile func(t *testing.T, w *oidcWorld, browser *testutil.Contract)
		// requireFlowCookie checks what the callback does to the flow cookie.
		requireFlowCookie func(t *testing.T, resp *http.Response)
	}{
		"signed in with the password": {
			signInMeanwhile: func(t *testing.T, _ *oidcWorld, browser *testutil.Contract) {
				t.Helper()

				wantStatus(t, signIn(browser, adminEmail, goodPassword), http.StatusNoContent)
			},
			requireFlowCookie: requireFlowCookieCleared,
		},
		// The second tab took over the flow cookie, and its callback removed it.
		"signed in through the provider": {
			signInMeanwhile: func(t *testing.T, w *oidcWorld, browser *testutil.Contract) {
				t.Helper()

				requireRedirect(t, w.run(t, w.admin, "intent=link"), "/settings/identities")
				requireRedirect(t, w.run(t, browser, "intent=signin"), "/")
			},
			requireFlowCookie: requireFlowCookieKept,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := newOIDCWorld(t)
			w.corp(t)

			// The first tab comes back with the identity of somebody else.
			w.fake.SetUser(fakeoidc.User{Subject: "grace-at-corp", Email: memberEmail})
			grace := w.member(t, memberEmail)
			requireRedirect(t, w.run(t, grace, "intent=link"), "/settings/identities")

			browser := w.browser(t)
			code, state := w.authorize(t, browser, "intent=signin")

			w.fake.SetUser(fakeoidc.User{Subject: "admin-at-corp", Email: adminEmail})
			tt.signInMeanwhile(t, w, browser)

			token, want := sessionToken(browser), w.signInFootprint(t)
			want.flows--

			resp := callback(browser, code, state)
			requireRedirect(t, resp, "/")
			tt.requireFlowCookie(t, resp)

			if after := w.signInFootprint(t); after != want {
				t.Errorf("after the callback: %+v, want only the flow gone: %+v", after, want)
			}

			if sessionToken(browser) != token {
				t.Error("the session was replaced")
			}

			requireSignedInAs(t, browser, adminEmail)
		})
	}
}

// The flow cookie belongs to the flow that the browser started last. A callback with the state of another one leaves it
// alone, so that what a second tab has in progress at the provider can still finish.
func TestACallbackLeavesTheFlowOfAnotherTabInProgress(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		state    func(started string) string
		location string
	}{
		"a sign-in that was started before": {
			state: func(started string) string { return started }, location: "/",
		},
		"a state nobody issued": {
			state: func(string) string { return uuid.NewV4().String() }, location: "/sign-in?error=flow_gone",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := newOIDCWorld(t)
			w.corp(t)

			// One tab is at the provider to sign in; in another the user signs in with the password and starts a link.
			browser := w.browser(t)
			signInCode, signInState := w.authorize(t, browser, "intent=signin")
			wantStatus(t, signIn(browser, adminEmail, goodPassword), http.StatusNoContent)
			linkCode, linkState := w.authorize(t, browser, "intent=link")

			resp := callback(browser, signInCode, tt.state(signInState))
			requireRedirect(t, resp, tt.location)
			requireFlowCookieKept(t, resp)

			resp = callback(browser, linkCode, linkState)
			requireRedirect(t, resp, "/settings/identities")
			requireFlowCookieCleared(t, resp)

			if listed := identitiesOf(t, browser); len(listed) != 1 {
				t.Errorf("identities = %+v, want the linked one", listed)
			}
		})
	}
}

// A session that has expired or ended is no session: whoever has only that signs in as anybody else does.
func TestASignInReplacesASessionThatIsOver(t *testing.T) {
	t.Parallel()

	tests := map[string]func(t *testing.T, w *oidcWorld, browser *testutil.Contract){
		"expired": func(_ *testing.T, w *oidcWorld, _ *testutil.Contract) {
			w.clock.Advance(14 * 24 * time.Hour)
		},
		"ended elsewhere": func(t *testing.T, w *oidcWorld, _ *testutil.Contract) {
			t.Helper()

			if _, err := w.pool.Exec(context.Background(), `DELETE FROM sessions`); err != nil {
				t.Fatalf("ending the sessions: %v", err)
			}
		},
		"signed out": func(t *testing.T, _ *oidcWorld, browser *testutil.Contract) {
			t.Helper()

			wantSignedOut(t, browser)
		},
	}

	for name, end := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := newOIDCWorld(t)
			w.corp(t)
			grace := w.member(t, memberEmail)
			requireRedirect(t, w.run(t, grace, "intent=link"), "/settings/identities")

			end(t, w, grace)

			if resp := grace.Get("/api/v1/me"); resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("GET /me without a session: status = %d, want 401", resp.StatusCode)
			}

			requireRedirect(t, w.run(t, grace, "intent=signin"), "/")
			requireSignedInAs(t, grace, memberEmail)
		})
	}
}

// A browser can sign in while its invitee is at the provider, in another tab for instance. The invite then comes back
// to a browser that is signed in, which is refused like a start there: the session stays and the invite stays open.
func TestAnInviteThatComesBackToASignedInBrowserIsRefused(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	link := invite(t, w.admin, memberEmail)

	browser := w.browser(t)
	code, state := w.authorize(t, browser, openInvite(t, browser, link))

	if resp := signIn(browser, adminEmail, goodPassword); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("signing in meanwhile: status = %d, want 204", resp.StatusCode)
	}

	resp := callback(browser, code, state)
	requireRedirect(t, resp, "/sign-in?error=signed_in")
	requireFlowCookieCleared(t, resp)

	var signedIn me
	decodeBody(t, browser.Get("/api/v1/me"), &signedIn)

	if signedIn.Email != adminEmail {
		t.Errorf("signed in as %s, want %s to stay", signedIn.Email, adminEmail)
	}

	if got := signInCountOf(t, w.h, "oidc", "refused"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,refused} = %v, want 1", got)
	}

	// The invite is still open: in a browser that is signed out, it creates the account.
	signedOut := w.browser(t)
	requireRedirect(t, w.run(t, signedOut, openInvite(t, signedOut, link)), "/")
}

// Only a valid session refuses an invite that comes back: one that ended, or whose user was disabled, is no one signed
// in, so the invitee joins.
func TestAnInviteThatComesBackToABrowserWithoutAValidSessionCompletes(t *testing.T) {
	t.Parallel()

	tests := map[string]func(t *testing.T, w *oidcWorld, browser *testutil.Contract, userID string){
		"the session ended": func(t *testing.T, _ *oidcWorld, browser *testutil.Contract, _ string) {
			t.Helper()

			wantSignedOut(t, browser)
		},
		"the user was disabled": func(t *testing.T, w *oidcWorld, _ *testutil.Contract, userID string) {
			t.Helper()

			id, err := uuid.Parse(userID)
			if err != nil {
				t.Fatalf("user ID %q: %v", userID, err)
			}

			wantStatus(t, setStatus(w.admin, id, "disabled"), http.StatusNoContent)
		},
	}

	for name, endIt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := newOIDCWorld(t)
			w.corp(t)
			link := invite(t, w.admin, memberEmail)

			// A browser starts the invite signed out, signs in as someone else meanwhile, and loses that session.
			browser := w.browser(t)
			code, state := w.authorize(t, browser, openInvite(t, browser, link))

			other := invite(t, w.admin, "grace.other@example.com")
			resp := completeLink(browser, other.token(), memberName, goodPassword)
			if resp.StatusCode != http.StatusNoContent {
				t.Fatalf("joining meanwhile: status = %d, want 204", resp.StatusCode)
			}

			var meanwhile me
			decodeBody(t, browser.Get("/api/v1/me"), &meanwhile)
			endIt(t, w, browser, meanwhile.ID)

			requireRedirect(t, callback(browser, code, state), "/")

			var joined me
			decodeBody(t, browser.Get("/api/v1/me"), &joined)

			if joined.Email != memberEmail {
				t.Errorf("signed in as %s, want %s", joined.Email, memberEmail)
			}
		})
	}
}

func TestALinkedSignInIsBoundToTheBrowserThatStartedIt(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	mallory := w.member(t, memberEmail)
	requireRedirect(t, w.run(t, mallory, "intent=link"), "/settings/identities")

	// Mallory starts a sign-in with her own identity and sends its callback to a victim's browser.
	attacker := w.browser(t)

	resp := attacker.Get(corpPath + "/start?intent=signin")
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("starting: status = %d, want 302", resp.StatusCode)
	}

	code, state, err := w.fake.Authorize(context.Background(), resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	requireFlowCookie(t, resp, state, w.clock.Now().Add(oidc.FlowLifetime))

	victim := w.browser(t)
	requireRedirect(t, callback(victim, code, state), "/sign-in?error=flow_gone")

	// A victim with a sign-in of its own in progress is not fooled either.
	w.authorize(t, victim, "intent=signin")
	requireRedirect(t, callback(victim, code, state), "/sign-in?error=flow_gone")

	if sessionToken(victim) != "" {
		t.Fatal("the victim's browser was signed in")
	}

	// The refused callbacks did not use up the flow: its own browser can still finish it, and the cookie goes.
	resp = callback(attacker, code, state)
	requireRedirect(t, resp, "/")
	requireFlowCookieCleared(t, resp)
}

// requireFlowCookie checks that resp sets the flow cookie to state, kept from scripts, sent over HTTPS only and on
// top-level navigations from the provider, until the flow expires at expires.
func requireFlowCookie(t *testing.T, resp *http.Response, state string, expires time.Time) {
	t.Helper()

	for _, cookie := range resp.Cookies() {
		if cookie.Name != flowCookieName {
			continue
		}

		if cookie.Value != state || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode ||
			cookie.Path != "/" || !cookie.Expires.Equal(expires) {
			t.Errorf("flow cookie = %+v, want the state, HttpOnly, Secure, SameSite=Lax, Path=/, expiring at %v",
				cookie, expires)
		}

		return
	}

	t.Fatal("the start sets no flow cookie")
}

// requireInviteCookie checks that resp sets just the invite cookie, to token, kept from scripts, sent over HTTPS only
// and on top-level navigations from other sites, until expires.
func requireInviteCookie(t *testing.T, resp *http.Response, token string, expires time.Time) {
	t.Helper()

	cookies := resp.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %+v, want just the invite cookie", cookies)
	}

	cookie := cookies[0]
	if cookie.Name != inviteCookieName || cookie.Value != token || !cookie.HttpOnly || !cookie.Secure ||
		cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || !cookie.Expires.Equal(expires) {
		t.Errorf("invite cookie = %+v, want the token, HttpOnly, Secure, SameSite=Lax, Path=/, expiring at %v",
			cookie, expires)
	}
}

// requireInviteCookieCleared checks that resp removes the invite cookie.
func requireInviteCookieCleared(t *testing.T, resp *http.Response) {
	t.Helper()

	for _, cookie := range resp.Cookies() {
		if cookie.Name == inviteCookieName && cookie.MaxAge < 0 && cookie.Value == "" {
			return
		}
	}

	t.Error("the callback does not clear the invite cookie")
}

// requireFlowCookieCleared checks that resp removes the flow cookie.
func requireFlowCookieCleared(t *testing.T, resp *http.Response) {
	t.Helper()

	for _, cookie := range resp.Cookies() {
		if cookie.Name == flowCookieName && cookie.MaxAge < 0 && cookie.Value == "" {
			return
		}
	}

	t.Error("the callback does not clear the flow cookie")
}

// requireFlowCookieKept checks that resp leaves the flow cookie of the browser as it is.
func requireFlowCookieKept(t *testing.T, resp *http.Response) {
	t.Helper()

	for _, cookie := range resp.Cookies() {
		if cookie.Name == flowCookieName {
			t.Errorf("the callback sets the flow cookie to %+v, want it left alone", cookie)
		}
	}
}

func TestFailedCallbacksRedirectToTheSignInPageWithACode(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	browser := w.browser(t)

	// No account has the fake provider's identity.
	resp := w.run(t, browser, "intent=signin")
	requireRedirect(t, resp, "/sign-in?error=sign_in_refused")
	requireFlowCookieCleared(t, resp)

	_, state := w.authorize(t, browser, "intent=signin")
	resp = comeBack(browser, corpSlug, url.Values{"error": {"access_denied"}, "state": {state}})
	requireRedirect(t, resp, "/sign-in?error=provider_denied")

	_, state = w.authorize(t, browser, "intent=signin")
	requireRedirect(t, callback(browser, "forged-code", state), "/sign-in?error=not_verified")

	if sessionToken(browser) != "" {
		t.Error("a failed callback signed the browser in")
	}

	for outcome, want := range map[string]float64{"refused": 2, "invalid_credentials": 1, "success": 0} {
		if got := signInCountOf(t, w.h, "oidc", outcome); got != want {
			t.Errorf("auth_sign_in_total{oidc,%s} = %v, want %v", outcome, got, want)
		}
	}
}

// Disabling one provider is allowed while the user can sign in through the other, so the other
// must not then be unlinkable as though the disabled one still signed the user in.
func TestAUserCannotUnlinkTheLastIdentityThatSignsThemIn(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	second := w.corpWrite()
	second["slug"], second["display_name"] = "second", "Second ID"

	created := w.admin.JSON(http.MethodPost, providersPath, second)
	if created.StatusCode != http.StatusCreated {
		t.Fatalf("creating second: status = %d, want 201: %s", created.StatusCode, readBody(t, created))
	}

	var secondProvider provider
	decodeBody(t, created, &secondProvider)

	// grace joins with her corp identity instead of a password, then links one at second.
	grace := w.browser(t)
	requireRedirect(t, w.run(t, grace, openInvite(t, grace, invite(t, w.admin, memberEmail))), "/")

	w.fake.SetUser(fakeoidc.User{Subject: "grace-at-second"})
	requireRedirect(t, w.runAt(t, grace, "second", "intent=link"), "/settings/identities")

	disabled := w.corpUpdate()
	disabled["slug"], disabled["display_name"], disabled["enabled"] = "second", "Second ID", false

	resp := w.admin.JSON(http.MethodPut, providersPath+"/"+secondProvider.ID, disabled)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disabling second: status = %d, want 200 while corp signs grace in: %s", resp.StatusCode,
			readBody(t, resp))
	}

	// The change ended her sessions.
	w.fake.SetUser(fakeoidc.User{Subject: "fake-subject"})
	requireRedirect(t, w.run(t, grace, "intent=signin"), "/")

	var corpsID string

	for _, identity := range identitiesOf(t, grace) {
		if identity.ProviderSlug == corpSlug {
			corpsID = identity.ID
		}
	}

	wantProblem(t, grace.JSON(http.MethodDelete, "/api/v1/me/identities/"+corpsID, nil),
		http.StatusConflict, "last_sign_in_method")

	if listed := identitiesOf(t, grace); len(listed) != 2 {
		t.Errorf("grace's identities = %+v, want both kept", listed)
	}
}

func TestUnlinkIdentityRefusesWithTheContractsProblems(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	// grace joins with her identity only; the administrator links one besides the password.
	link := invite(t, w.admin, memberEmail)
	grace := w.browser(t)
	requireRedirect(t, w.run(t, grace, openInvite(t, grace, link)), "/")

	w.fake.SetUser(fakeoidc.User{Subject: "admin-subject"})
	requireRedirect(t, w.run(t, w.admin, "intent=link"), "/settings/identities")

	gracesID := identitiesOf(t, grace)[0].ID
	adminsID := identitiesOf(t, w.admin)[0].ID

	wantProblem(t, grace.JSON(http.MethodDelete, "/api/v1/me/identities/"+gracesID, nil), http.StatusConflict,
		"last_sign_in_method")
	wantProblem(t, w.admin.JSON(http.MethodDelete, "/api/v1/me/identities/"+gracesID, nil), http.StatusNotFound,
		"not_found")
	wantProblem(t, w.browser(t).JSON(http.MethodDelete, "/api/v1/me/identities/"+adminsID, nil),
		http.StatusUnauthorized, "unauthenticated")

	// The administrator signed in long ago, so the unlink must be confirmed by signing in again.
	w.clock.Advance(auth.ReconfirmationWindow + time.Second)
	wantProblem(t, w.admin.JSON(http.MethodDelete, "/api/v1/me/identities/"+adminsID, nil), http.StatusForbidden,
		"reconfirmation_required")

	signInAfresh(t, w.admin)
	wantStatus(t, w.admin.JSON(http.MethodDelete, "/api/v1/me/identities/"+adminsID, nil), http.StatusNoContent)

	if listed := identitiesOf(t, w.admin); len(listed) != 0 {
		t.Errorf("identities after unlinking = %+v, want none", listed)
	}

	if listed := identitiesOf(t, grace); len(listed) != 1 {
		t.Errorf("grace's identities = %+v, want hers kept", listed)
	}
}

// A provider that cannot be reached degrades only linked sign-in through it.
func TestAFailingProviderLeavesPasswordSignInWorking(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	w.fake.FailNext(fakeoidc.DiscoveryEndpoint, 1000)

	browser := w.browser(t)
	requireStartRefused(t, browser.Get(corpPath+"/start?intent=signin"), "/sign-in?error=provider_unavailable")

	if resp := browser.Get("/api/v1/auth/providers"); resp.StatusCode != http.StatusOK {
		t.Errorf("listing the providers: status = %d, want 200", resp.StatusCode)
	}

	if resp := signIn(browser, adminEmail, goodPassword); resp.StatusCode != http.StatusNoContent {
		t.Errorf("password sign-in: status = %d, want 204", resp.StatusCode)
	}

	requireProviderFailureLogged(t, w.h, "provider_unavailable")

	if got := signInCountOf(t, w.h, "oidc", "provider_unavailable"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,provider_unavailable} = %v, want 1", got)
	}

	// A link signs nobody in, so a link that fails to start is not a failed sign-in.
	requireStartRefused(t, w.admin.Get(corpPath+"/start?intent=link"), "/sign-in?error=provider_unavailable")

	if got := signInCountOf(t, w.h, "oidc", "provider_unavailable"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,provider_unavailable} after a link = %v, want 1", got)
	}
}

// Whoever fills the limit of linked sign-ins in progress for an address stops only further ones from there, and leaves
// nothing behind but a count: a log entry or a security event per refusal would be another place to fill.
func TestTooManyLinkedSignInsInProgressLeavePasswordSignInWorking(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	browser := w.browser(t)
	w.authorize(t, browser, "intent=signin")

	_, err := w.pool.Exec(context.Background(), `
		INSERT INTO oidc_flows (id, provider_id, intent, nonce, pkce_verifier, expires_at, source)
		SELECT gen_random_uuid(), provider_id, intent, nonce, pkce_verifier, expires_at, source
		FROM oidc_flows, generate_series(1, 99)`)
	if err != nil {
		t.Fatalf("filling the limit: %v", err)
	}

	events, logged := w.count(t, "SELECT count(*) FROM security_events"), len(w.h.logs.Entries())

	requireStartRefused(t, browser.Get(corpPath+"/start?intent=signin"), "/sign-in?error=throttled")

	if got := signInCountOf(t, w.h, "oidc", "throttled"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,throttled} = %v, want 1", got)
	}

	// A link signs nobody in, so it is refused alike but not counted.
	requireStartRefused(t, w.admin.Get(corpPath+"/start?intent=link"), "/sign-in?error=throttled")

	if got := signInCountOf(t, w.h, "oidc", "throttled"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,throttled} after a link = %v, want 1", got)
	}

	if n := w.count(t, "SELECT count(*) FROM oidc_flows"); n != 100 {
		t.Errorf("%d flows stored, want the 100 from before", n)
	}

	if n := w.count(t, "SELECT count(*) FROM security_events"); n != events {
		t.Errorf("%d security events after the refusals, want %d as before", n, events)
	}

	if entries := w.h.logs.Entries(); len(entries) != logged {
		t.Errorf("the refusals logged %v, want nothing", entries[logged:])
	}

	if n := w.count(t, "SELECT count(*) FROM auth_throttle"); n != 0 {
		t.Errorf("%d rows in the password throttle, want none", n)
	}

	if resp := signIn(browser, adminEmail, goodPassword); resp.StatusCode != http.StatusNoContent {
		t.Errorf("password sign-in: status = %d, want 204", resp.StatusCode)
	}
}

func TestAProviderWithoutAClientSecretIsLoggedAsSuch(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)

	write := w.corpWrite()
	delete(write, "client_secret")

	if resp := w.admin.JSON(http.MethodPost, providersPath, write); resp.StatusCode != http.StatusCreated {
		t.Fatalf("creating corp: status = %d, want 201: %s", resp.StatusCode, readBody(t, resp))
	}

	requireStartRefused(
		t, w.browser(t).Get(corpPath+"/start?intent=signin"), "/sign-in?error=provider_unavailable",
	)

	requireProviderFailureLogged(t, w.h, "client_secret_missing")

	if got := signInCountOf(t, w.h, "oidc", "provider_unavailable"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,provider_unavailable} = %v, want 1", got)
	}
}

// A callback that matches no sign-in in progress cannot tell what it was for, so it is counted as refused.
func TestCallbacksThatMatchNoSignInAreCountedAsRefused(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	first := w.browser(t)
	code, state := w.authorize(t, first, "intent=signin")

	// The callback reaches another browser than the one that started the sign-in.
	requireRedirect(t, callback(w.browser(t), code, state), "/sign-in?error=flow_gone")

	if got := signInCountOf(t, w.h, "oidc", "refused"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,refused} after another browser = %v, want 1", got)
	}

	// The right browser comes back, but the flow is gone.
	if _, err := w.pool.Exec(context.Background(), `DELETE FROM oidc_flows`); err != nil {
		t.Fatalf("deleting the flows: %v", err)
	}

	requireRedirect(t, callback(first, code, state), "/sign-in?error=flow_gone")

	if got := signInCountOf(t, w.h, "oidc", "refused"); got != 2 {
		t.Errorf("auth_sign_in_total{oidc,refused} after an unknown flow = %v, want 2", got)
	}
}

func TestAProviderFailingAtTheCallbackIsLoggedWithoutTheCallback(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	grace := w.member(t, memberEmail)
	requireRedirect(t, w.run(t, grace, "intent=link"), "/settings/identities")

	browser := w.browser(t)
	code, state := w.authorize(t, browser, "intent=signin")
	w.fake.FailNext(fakeoidc.TokenEndpoint, 1)

	requireRedirect(t, callback(browser, code, state), "/sign-in?error=provider_unavailable")

	requireProviderFailureLogged(t, w.h, "provider_unavailable")

	for _, value := range []string{code, state} {
		if w.h.logs.Contains(value) {
			t.Errorf("the logs hold the callback's %q", value)
		}
	}

	if got := signInCountOf(t, w.h, "oidc", "provider_unavailable"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,provider_unavailable} = %v, want 1", got)
	}
}

// An operator can tell a token endpoint that redirects, which is not followed, from a provider that is down.
func TestATokenEndpointThatRedirectsIsLoggedAsSuch(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	browser := w.browser(t)
	code, state := w.authorize(t, browser, "intent=signin")
	w.fake.RedirectTokenRequests(http.StatusTemporaryRedirect, w.fake.Issuer()+"/elsewhere?hint=made-up-query")

	requireRedirect(t, callback(browser, code, state), "/sign-in?error=provider_unavailable")
	requireProviderFailureLogged(t, w.h, "token_endpoint_redirected")

	for _, value := range []string{code, state, fakeoidc.ClientSecret, "made-up-query"} {
		if w.h.logs.Contains(value) {
			t.Errorf("the logs hold %q", value)
		}
	}

	if got := signInCountOf(t, w.h, "oidc", "provider_unavailable"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,provider_unavailable} = %v, want 1", got)
	}
}

// requireProviderFailureLogged checks that h logged a failure of corp as class, with the slug and the class only.
func requireProviderFailureLogged(t *testing.T, h harness, class string) {
	t.Helper()

	for _, entry := range h.logs.Entries() {
		if entry["msg"] != "identity provider failed" {
			continue
		}

		if entry["provider"] != corpSlug || entry["error_class"] != class {
			t.Errorf("logged %v, want provider %s and error class %s", entry, corpSlug, class)
		}

		if _, ok := entry["error"]; ok {
			t.Errorf("logged the error text: %v", entry)
		}

		return
	}

	t.Errorf("no provider failure logged: %s", h.logs.String())
}

// A tab of one user can stay open while another signs in in the same browser. A link started from that tab names the
// user the page was loaded for (expected_user), and is refused for anybody else before the provider is looked up: the
// identity would become a way into the other user's account. The user's own id, and no id at all, link as before.
func TestALinkForAnotherUserThanTheSignedInOneLinksNothing(t *testing.T) {
	t.Parallel()

	const refused = "/sign-in?error=other_user_signed_in"

	w := newOIDCWorld(t)
	w.corp(t)

	for _, expected := range []string{"5a1f0c52-0b0e-4c6f-9d44-2f3f6a9c7a77", "nobody"} {
		requireStartRefused(t, startFrom(w.admin, corpSlug, "intent=link&expected_user="+expected, "same-origin"),
			refused)
		// The answer does not tell which providers there are.
		requireStartRefused(t, startFrom(w.admin, "unknown", "intent=link&expected_user="+expected, "same-origin"),
			refused)
	}

	if n := w.count(t, "SELECT count(*) FROM oidc_flows"); n != 0 {
		t.Errorf("%d flows stored, want none", n)
	}

	if n := w.fake.Requests(fakeoidc.DiscoveryEndpoint); n != 0 {
		t.Errorf("the provider was contacted %d times, want never", n)
	}

	if listed := identitiesOf(t, w.admin); len(listed) != 0 {
		t.Errorf("identities = %+v, want none", listed)
	}

	requireRedirect(t, w.run(t, w.admin, "intent=link&expected_user="+userIDOf(t, w.admin)), "/settings/identities")

	if listed := identitiesOf(t, w.admin); len(listed) != 1 {
		t.Errorf("identities = %+v, want the linked one", listed)
	}
}

// wantSignedOut signs c out.
func wantSignedOut(t *testing.T, c *testutil.Contract) {
	t.Helper()

	wantStatus(t, signOut(c), http.StatusNoContent)
}

// signInAfresh signs the administrator's browser c out and in again, which makes its sign-in a recent one.
func signInAfresh(t *testing.T, c *testutil.Contract) {
	t.Helper()

	wantSignedOut(t, c)
	wantStatus(t, signIn(c, adminEmail, goodPassword), http.StatusNoContent)
}

// userIDOf returns the id of the user signed in to c.
func userIDOf(t *testing.T, c *testutil.Contract) string {
	t.Helper()

	var me struct {
		ID string `json:"id"`
	}

	decodeBody(t, c.Get("/api/v1/me"), &me)

	return me.ID
}

// The answers of the browser's way to a provider and back depend on the browser, and their addresses hold the state and
// the code of a sign-in: no cache keeps them, and no page learns them from a referrer.
func TestTheRedirectsOfASignInAtAProviderAreNotCached(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	browser := w.browser(t)

	started := browser.Get(corpPath + "/start?intent=signin")
	location := started.Header.Get("Location")

	code, state, err := w.fake.Authorize(context.Background(), location)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	for name, resp := range map[string]*http.Response{
		"the start":    started,
		"the callback": callback(browser, code, state),
		"a refusal":    browser.Get("/auth/oidc/unknown/start?intent=signin"),
		"no operation": browser.DoInvalid(browser.NewRequest(http.MethodGet, corpPath+"/start", nil)),
	} {
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", name, got)
		}

		if got := resp.Header.Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s: Referrer-Policy = %q, want no-referrer", name, got)
		}
	}
}

// Nothing in the address of a start or a callback chooses where the browser goes: it goes to the authorization endpoint
// of the configured provider, or to a fixed path of the instance.
func TestNoParameterChoosesWhereTheBrowserIsSent(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	for _, target := range []string{
		"//evil.example.com", "/\\evil.example.com", "%2F%2Fevil.example.com", "https://evil.example.com",
		"/\r\nSet-Cookie: x=y", "/\tevil",
	} {
		browser := w.browser(t)
		extra := "&" + url.Values{
			"return_to": {target}, "redirect_uri": {target}, "next": {target},
		}.Encode()

		resp := browser.Get(corpPath + "/start?intent=signin" + extra)
		location := resp.Header.Get("Location")

		if !strings.HasPrefix(location, w.fake.Issuer()+"/") || strings.Contains(location, "evil") {
			t.Errorf("start with %q: redirected to %q, want the provider with its own parameters", target, location)
		}

		code, state, err := w.fake.Authorize(context.Background(), location)
		if err != nil {
			t.Fatalf("Authorize: %v", err)
		}

		query := url.Values{"code": {code}, "state": {state}, "return_to": {target}, "iss": {target}}
		requireRedirect(t, comeBack(browser, corpSlug, query), "/sign-in?error=sign_in_refused")
	}

	// A slug is a name to look up, never a part of an address. The document describes no path like these, so the
	// answers are read without it.
	for _, slug := range []string{"%5Cevil.example.com", "%0D%0Aevil"} {
		rec := w.h.get(t, "/auth/oidc/"+slug+"/start?intent=signin")
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/sign-in?error=provider_not_found" {
			t.Errorf("slug %q: %d to %q, want 302 to provider_not_found", slug, rec.Code, rec.Header().Get("Location"))
		}
	}

	// An encoded slash makes a path of no operation, which anybody can ask for and nothing logs.
	logged := len(w.h.logs.Entries())
	decodeProblem(t, w.h.get(t, "/auth/oidc/%2F%2Fevil.example.com/start?intent=signin"),
		http.StatusNotFound, "not_found")

	if entries := w.h.logs.Entries()[logged:]; len(entries) != 0 {
		t.Errorf("logged %v, want nothing", entries)
	}
}

// Only the browser that holds the state of this very callback in its flow cookie finishes it: not one without the
// cookie, not one with another value, and not one whose cookie a later start has taken over.
func TestACallbackNeedsTheFlowCookieOfItsOwnState(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	for name, cookie := range map[string]func(state string) string{
		"no cookie":      func(string) string { return "" },
		"another value":  func(string) string { return uuid.NewV4().String() },
		"a longer value": func(state string) string { return state + "a" },
		// Not a part of the state: the leak audit takes what a cookie held for a secret wherever it shows up.
		"another ending": func(state string) string {
			if strings.HasSuffix(state, "-") {
				return state[:len(state)-1] + "_"
			}

			return state[:len(state)-1] + "-"
		},
	} {
		browser := w.browser(t)
		code, state := w.authorize(t, w.browser(t), "intent=signin")

		req := browser.NewRequest(http.MethodGet,
			corpPath+"/callback?"+url.Values{"code": {code}, "state": {state}}.Encode(), nil)
		if value := cookie(state); value != "" {
			req.AddCookie(&http.Cookie{Name: flowCookieName, Value: value})
		}

		resp := browser.Do(req)
		if location := resp.Header.Get("Location"); location != "/sign-in?error=flow_gone" {
			t.Errorf("%s: redirected to %q, want flow_gone", name, location)
		}

		requireFlowCookieKept(t, resp)
	}

	// The cookie of an earlier start, after a later one replaced it in the browser.
	browser := w.browser(t)
	oldCode, oldState := w.authorize(t, browser, "intent=signin")
	_, newState := w.authorize(t, browser, "intent=signin")

	resp := callback(browser, oldCode, oldState)
	requireRedirect(t, resp, "/sign-in?error=flow_gone")
	requireFlowCookieKept(t, resp)

	if n := w.fake.Requests(fakeoidc.TokenEndpoint); n != 0 {
		t.Errorf("%d codes redeemed, want none", n)
	}

	if oldState == newState {
		t.Error("two starts got one state")
	}
}

// A link comes back from another site. A browser that did not send its session with that navigation links nothing.
func TestALinkThatComesBackWithoutItsSessionLinksNothing(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	code, state := w.authorize(t, w.admin, "intent=link")

	// Only the flow cookie comes along.
	browser := w.browser(t)
	req := browser.NewRequest(http.MethodGet,
		corpPath+"/callback?"+url.Values{"code": {code}, "state": {state}}.Encode(), nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(&http.Cookie{Name: flowCookieName, Value: state})

	requireRedirect(t, browser.Do(req), "/sign-in?error=session_required")

	if n := w.count(t, "SELECT count(*) FROM external_identities"); n != 0 {
		t.Errorf("%d identities, want none", n)
	}
}

// What the provider and the browser say at a callback, and a slug that names no provider, reach no log entry.
func TestAFailedCallbackLogsNothingOfTheProviderOrTheBrowser(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	browser := w.browser(t)
	_, state := w.authorize(t, browser, "intent=signin")

	const (
		providerError = "made-up-error-4c1d"
		description   = "made-up-description-9a77"
		slug          = "made-up-slug-5e02"
	)

	logged := len(w.h.logs.Entries())

	requireRedirect(t, comeBack(browser, corpSlug, url.Values{
		"state": {state}, "error": {providerError}, "error_description": {description},
	}), "/sign-in?error=provider_denied")
	requireStartRefused(t, browser.Get("/auth/oidc/"+slug+"/start?intent=signin"),
		"/sign-in?error=provider_not_found")
	requireRedirect(t, comeBack(browser, slug, url.Values{"state": {state}, "code": {"made-up-code"}}),
		"/sign-in?error=flow_gone")

	for _, value := range []string{providerError, description, slug, state} {
		if w.h.logs.Contains(value) {
			t.Errorf("the logs hold %q", value)
		}
	}

	if entries := w.h.logs.Entries()[logged:]; len(entries) != 0 {
		t.Errorf("logged %v, want nothing", entries)
	}
}

// The sign-in page learns which providers to offer together with its other choices.
func TestSignInOptionsNameTheEnabledProviders(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	var options struct {
		Providers []map[string]string `json:"providers"`
	}
	decodeBody(t, w.browser(t).Get(optionsPath), &options)

	if want := []map[string]string{{"slug": corpSlug, "display_name": "Corp ID"}}; !reflect.DeepEqual(
		options.Providers, want,
	) {
		t.Errorf("providers = %v, want %v", options.Providers, want)
	}
}

// A client secret that the configured keys cannot read cannot move to a new slug: the administrator is asked for it.
func TestRenamingAProviderWithAnUnreadableClientSecretAsksForANewOne(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	created := w.corp(t)
	w.exec(t, `UPDATE settings SET ciphertext = decode(repeat('00', 48), 'hex') WHERE key = 'oidc.corp.client_secret'`)

	update := w.corpUpdate()
	update["slug"] = "renamed"
	delete(update, "client_secret")

	p := wantProblem(t, w.admin.JSON(http.MethodPut, providersPath+"/"+created.ID, update),
		http.StatusUnprocessableEntity, "invalid_provider")
	wantFields(t, p, "client_secret")

	update["client_secret"] = fakeoidc.ClientSecret
	wantStatus(t, w.admin.JSON(http.MethodPut, providersPath+"/"+created.ID, update), http.StatusOK)
}
