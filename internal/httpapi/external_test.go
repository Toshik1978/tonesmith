package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"uuid"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/cfaccess"
	"github.com/Toshik1978/tonesmith/internal/httpapi"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeaccess"
)

// The tests in this file prove the login in front of the service: 001/FR-036, 001/FR-037, 001/FR-038, 001/FR-052.

const (
	listedEmail   = "member@example.com"
	unlistedEmail = "stranger@example.com"
)

// externalFixture is the public handler of an instance behind Cloudflare Access, whose administrator is adminEmail and
// whose other user is listedEmail.
type externalFixture struct {
	*accountsFixture

	access *fakeaccess.Access
	h      harness
	api    *testutil.Contract
}

func newExternalFixture(t *testing.T) *externalFixture {
	t.Helper()

	return newExternalFixtureFor(t, adminEmail, listedEmail)
}

// newExternalFixtureFor returns an externalFixture whose administrator is admin and whose other users are others.
func newExternalFixtureFor(t *testing.T, admin string, others ...string) *externalFixture {
	t.Helper()

	f := &externalFixture{accountsFixture: newAccountsFixture(t)}
	f.access = fakeaccess.New(t, f.clock)

	f.h = f.harnessWith(t, func(opts *httpapi.Options) {
		tokens, err := cfaccess.New(cfaccess.Config{
			Team: fakeaccess.Team, Audience: fakeaccess.Audience, Clock: f.clock, Logger: opts.Logger,
			Transport: f.access.Transport(),
		})
		if err != nil {
			t.Fatalf("cfaccess.New: %v", err)
		}

		db := store.NewDB(f.pool)
		opts.External = &httpapi.ExternalAuth{
			Tokens: tokens, Users: append([]string{admin}, others...),
			Accounts: accounts.NewExternalSignIn(accounts.ExternalSignInConfig{
				DB: db, Clock: f.clock, Method: "cloudflare_access",
			}),
		}
		opts.AccountDeletion = accounts.NewAccountDeletion(accounts.AccountDeletionConfig{
			DB: db, Admins: opts.Admins, Clock: f.clock, WithoutReconfirmation: true,
		})
		opts.Assets = fstest.MapFS{
			"index.html":    {Data: []byte("<!doctype html><title>the app</title>")},
			"assets/app.js": {Data: []byte("export {}")},
		}
	}, admin)
	f.api = browser(t, f.h)

	return f
}

// as sends a request to the API with the token of email.
func (f *externalFixture) as(t *testing.T, email, method, path, body string) *http.Response {
	t.Helper()

	request := f.api.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set(cfaccess.TokenHeader, f.access.Token(email))

	if body == "" {
		request.Body = http.NoBody
		request.ContentLength = 0
	} else {
		request.Header.Set("Content-Type", "application/json")
	}

	return f.api.Do(request)
}

type meAnswer struct {
	ID           uuid.UUID `json:"id"`
	Email        string    `json:"email"`
	IsAdmin      bool      `json:"is_admin"`
	ExternalAuth bool      `json:"external_auth"`
}

func (f *externalFixture) me(t *testing.T, email string) meAnswer {
	t.Helper()

	response := f.as(t, email, http.MethodGet, "/api/v1/me", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/me of %s: status %d, want 200", email, response.StatusCode)
	}

	var me meAnswer
	decodeBody(t, response, &me)

	return me
}

// page asks for path as a browser does for a page, with token unless it is empty.
func (f *externalFixture) page(path, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, publicURL+path, http.NoBody)
	request.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")

	if token != "" {
		request.Header.Set(cfaccess.TokenHeader, token)
	}

	recorder := httptest.NewRecorder()
	f.h.handler.ServeHTTP(recorder, request)

	return recorder
}

func TestExternalAuthSignsInWhomAccessLetIn(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)

	admin := f.me(t, strings.ToUpper(adminEmail))
	if !admin.IsAdmin || !admin.ExternalAuth {
		t.Errorf("the administrator = %+v, want an administrator with an external login", admin)
	}

	member := f.me(t, listedEmail)
	if member.IsAdmin || member.Email != listedEmail || member.ID == admin.ID {
		t.Errorf("the member = %+v, want another account, no administrator", member)
	}

	if again := f.me(t, listedEmail); again != member {
		t.Errorf("the second request is of %+v, want %+v", again, member)
	}

	cookies := f.api.Client().Jar.Cookies(f.api.CookieURL())
	if n := f.count(t, "SELECT count(*) FROM sessions"); n != 0 || len(cookies) != 0 {
		t.Errorf("%d sessions stored, want none and no cookie", n)
	}

	refused := f.as(t, listedEmail, http.MethodGet, "/api/v1/admin/users", "")
	wantProblem(t, refused, http.StatusForbidden, "forbidden")
}

func TestExternalAuthLetsNothingThroughWithoutAToken(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)

	for _, path := range []string{"/", "/jobs", "/assets/app.js", "/sign-in", "/healthz/other", "/healthz"} {
		got := f.page(path, "")
		if got.Code != http.StatusUnauthorized || strings.Contains(got.Body.String(), "the app") {
			t.Errorf("GET %s without a token: status %d and %q, want 401 and nothing of the app",
				path, got.Code, got.Body)
		}
	}

	for _, path := range []string{"/api/v1/me", "/api/v1/version", "/api/v1/auth/options", "/api/v1/nothing"} {
		request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, publicURL+path, http.NoBody)
		recorder := httptest.NewRecorder()
		f.h.handler.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusUnauthorized || recorder.Header().Get("Content-Type") != problemType ||
			!strings.Contains(recorder.Body.String(), `"external_sign_in_required"`) {
			t.Errorf("GET %s: status %d and %q, want the problem external_sign_in_required", path, recorder.Code,
				recorder.Body)
		}
	}

	if n := f.count(t, "SELECT count(*) FROM users"); n != 0 {
		t.Errorf("%d accounts, want none", n)
	}
}

func TestExternalAuthIgnoresEverythingButTheToken(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)
	f.signUpBuiltIn(t)

	user := f.userID(t, adminEmail)

	_, session, err := f.sessions.Create(t.Context(), user, auth.ClientInfo{})
	if err != nil {
		t.Fatalf("creating a session: %v", err)
	}

	testutil.RegisterSecret(t, session)

	request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, publicURL+"/api/v1/me", http.NoBody)
	request.Header.Set("Cf-Access-Authenticated-User-Email", adminEmail)
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: session})
	request.AddCookie(&http.Cookie{Name: "CF_Authorization", Value: f.access.Token(adminEmail)})

	recorder := httptest.NewRecorder()
	f.h.handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("a session, the email header and the cookie of Access: status %d, want 401", recorder.Code)
	}
}

// signUpBuiltIn creates the account of adminEmail with a session, on a handler with the built-in login.
func (f *externalFixture) signUpBuiltIn(t *testing.T) {
	t.Helper()

	f.signUp(t, browser(t, f.harness(t, adminEmail)))
}

func TestExternalAuthOpensTheAccountOfTheBuiltInLogin(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)
	f.signUpBuiltIn(t)

	if me := f.me(t, adminEmail); !me.IsAdmin {
		t.Errorf("me = %+v, want the administrator", me)
	}

	if n := f.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d accounts, want the one there was", n)
	}
}

func TestExternalAuthTellsWhoHasNoAccess(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)

	wantProblem(t, f.as(t, unlistedEmail, http.MethodGet, "/api/v1/me", ""), http.StatusForbidden, "no_access")

	got := f.page("/jobs", f.access.Token(unlistedEmail))
	if got.Code != http.StatusForbidden || !strings.HasPrefix(got.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(got.Body.String(), "no access") || got.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("the page of a stranger: status %d, headers %v, %q; want 403 and a page that says so",
			got.Code, got.Header(), got.Body)
	}

	if n := f.count(t, "SELECT count(*) FROM users"); n != 0 {
		t.Errorf("%d accounts after a stranger's visit, want none", n)
	}

	member := f.me(t, listedEmail)

	f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", member.ID)

	wantProblem(t, f.as(t, listedEmail, http.MethodGet, "/api/v1/me", ""), http.StatusForbidden, "no_access")

	if disabled := f.page("/", f.access.Token(listedEmail)); disabled.Code != http.StatusForbidden {
		t.Errorf("the page of a disabled account: status %d, want 403", disabled.Code)
	}

	if f.h.logs.Contains(unlistedEmail) || f.h.logs.Contains(listedEmail) {
		t.Error("the log holds an email address")
	}
}

// U+212A, the Kelvin sign, is a k to a function that lowers letters. It must not make another address of somebody the
// address of a user.
func TestExternalAuthDoesNotTakeALookalikeForAUser(t *testing.T) {
	t.Parallel()

	f := newExternalFixtureFor(t, "kim@example.com")

	response := f.as(t, "\u212aim@example.com", http.MethodGet, "/api/v1/me", "")
	wantProblem(t, response, http.StatusForbidden, "no_access")
}

func TestExternalAuthServesTheAppAndTheProbes(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)

	for _, path := range []string{"/jobs", "/assets/app.js"} {
		if got := f.page(path, f.access.Token(listedEmail)); got.Code != http.StatusOK {
			t.Errorf("GET %s with a token: status %d, want 200", path, got.Code)
		}
	}

	for _, path := range []string{"/healthz/live", "/healthz/ready"} {
		if got := f.page(path, ""); got.Code != http.StatusOK {
			t.Errorf("GET %s without a token: status %d, want 200", path, got.Code)
		}
	}

	f.me(t, listedEmail)

	recorder := httptest.NewRecorder()
	promhttp.HandlerFor(f.h.metrics.Registry(), promhttp.HandlerOpts{}).
		ServeHTTP(recorder, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody))

	if !strings.Contains(recorder.Body.String(), `route="/api/v1/me"`) {
		t.Error("the metrics do not name the route of a request that passed")
	}
}

func TestExternalAuthSaysThatItCannotCheckAnybody(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)
	f.access.AnswerKeysWith(http.StatusBadGateway)

	response := f.as(t, listedEmail, http.MethodGet, "/api/v1/me", "")
	wantProblem(t, response, http.StatusServiceUnavailable, "external_sign_in_unavailable")

	if got := response.Header.Get("Retry-After"); got == "" {
		t.Error("no Retry-After")
	}

	if got := f.page("/", f.access.Token(listedEmail)); got.Code != http.StatusServiceUnavailable {
		t.Errorf("the page: status %d, want 503", got.Code)
	}
}

func TestExternalAuthRefusesTheBuiltInLogin(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)
	f.signUpBuiltIn(t)
	id := f.me(t, adminEmail).ID.String()

	for _, request := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/auth/options", ""},
		{http.MethodPost, "/api/v1/auth/sign-in", `{"email":"admin@example.com","password":"` + goodPassword + `"}`},
		{http.MethodPost, "/api/v1/auth/sign-out", ""},
		{http.MethodGet, "/api/v1/me/sessions", ""},
		{http.MethodGet, "/api/v1/me/security", ""},
		{http.MethodPut, "/api/v1/me/password", `{"new_password":"` + newPassword + `"}`},
		{http.MethodPost, "/api/v1/admin/invites", `{"email":"guest@example.com"}`},
		{http.MethodPost, "/api/v1/admin/users/" + id + "/reset-link", ""},
		{http.MethodGet, "/api/v1/admin/identity-providers", ""},
	} {
		response := f.as(t, adminEmail, request.method, request.path, request.body)
		if p := wantProblem(t, response, http.StatusConflict, "external_sign_in"); p.Detail == "" {
			t.Errorf("%s %s: no detail", request.method, request.path)
		}
	}

	if n := f.count(t, "SELECT count(*) FROM one_time_links WHERE purpose <> 'setup'"); n != 0 {
		t.Errorf("%d links issued, want none", n)
	}
}

func TestExternalAuthDeletesAnAccountOnTheTypedConfirmation(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)
	f.me(t, adminEmail)
	member := f.me(t, listedEmail)

	response := f.as(t, listedEmail, http.MethodPost, deletePath, `{"confirm":"DELETE"}`)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("deleting the account: status %d, want 204", response.StatusCode)
	}

	if again := f.me(t, listedEmail); again.ID == member.ID {
		t.Error("the next visit opened the deleted account, want a new one")
	}

	last := f.as(t, adminEmail, http.MethodPost, deletePath, `{"confirm":"DELETE"}`)
	wantProblem(t, last, http.StatusConflict, "last_admin")
}

// A page of another account in the same browser must not write into the one that Access knows now.
func TestExternalAuthKeepsAChangeForTheUserItIsMeantFor(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)
	other := f.me(t, adminEmail)

	request := f.api.NewRequest(http.MethodPatch, "/api/v1/me", strings.NewReader(`{"display_name":"Mallory"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(cfaccess.TokenHeader, f.access.Token(listedEmail))
	request.Header.Set("Tonesmith-Expected-User", other.ID.String())
	wantProblem(t, f.api.Do(request), http.StatusConflict, "other_user_signed_in")
}

func TestExternalAuthRecordsTheSignInWithTheRequest(t *testing.T) {
	t.Parallel()

	f := newExternalFixture(t)
	response := f.as(t, listedEmail, http.MethodGet, "/api/v1/me", "")

	var me meAnswer
	decodeBody(t, response, &me)

	n := f.count(t, "SELECT count(*) FROM security_events WHERE kind = 'sign_in_succeeded' "+
		"AND actor_user_id = $1 AND target_user_id = $1 AND host(ip) = '127.0.0.1' AND correlation_id = $2",
		me.ID, response.Header.Get(observability.CorrelationHeader))
	if n != 1 {
		t.Errorf("%d sign-ins recorded with the address and the correlation ID of the request, want 1", n)
	}
}
