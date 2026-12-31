package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/export"
	"github.com/Toshik1978/tonesmith/internal/httpapi"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the operations of signing in and out, one-time links and the signed-in user:
// 001/FR-001, 001/FR-005, 001/FR-008, 001/FR-009, 001/FR-011, 001/FR-015, 001/FR-016, 001/FR-057, 001/FR-058.

const (
	adminEmail        = "admin@example.com"
	adminName         = "Ada Lovelace"
	goodPassword      = "correct horse battery staple"
	wrongPassword     = "not the right password"
	sessionCookieName = "__Host-tonesmith_session"
	absoluteTimeout   = 30 * 24 * time.Hour
)

// startedAt is the fake clock time at which the account tests begin.
func startedAt() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

// accountsFixture is a fresh database with the account services on it, sharing one fake clock.
type accountsFixture struct {
	pool     *pgxpool.Pool
	clock    *clock.FakeClock
	hasher   *auth.Hasher
	policy   *auth.PasswordPolicy
	sessions *auth.Sessions
	// browsers marks the browsers of signed-in users; nil marks none.
	browsers *auth.KnownBrowsers
	// libraryRoot is the folder below which libraries can be connected, and enqueued takes the libraries of which a
	// reading was asked for: nothing reads them.
	libraryRoot string
	enqueued    chan uuid.UUID
}

func newAccountsFixture(t *testing.T) *accountsFixture {
	t.Helper()

	policy, err := auth.NewPasswordPolicy()
	if err != nil {
		t.Fatalf("NewPasswordPolicy: %v", err)
	}

	testutil.RegisterSecret(t, goodPassword, wrongPassword)

	libraryRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolving the folder of the test: %v", err)
	}

	pool := testutil.MigratedPool(t)
	fakeClock := clock.NewFakeClock(startedAt())

	return &accountsFixture{
		pool:  pool,
		clock: fakeClock,
		// Cheap parameters keep argon2id fast; they do not change what the operations do.
		hasher: auth.NewHasher(clock.RealRandom{},
			auth.HashParams{Memory: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}, 4),
		policy: policy,
		sessions: auth.NewSessions(auth.SessionsConfig{
			DB: store.NewDB(pool), Clock: fakeClock, Random: clock.RealRandom{},
			IdleTimeout: 14 * 24 * time.Hour, AbsoluteTimeout: absoluteTimeout,
		}),
		libraryRoot: libraryRoot,
		enqueued:    make(chan uuid.UUID, 10),
	}
}

// links returns a link service on the fixture whose administrators are admins.
func (f *accountsFixture) links(admins ...string) *accounts.Links {
	return accounts.NewLinks(accounts.LinksConfig{
		DB: store.NewDB(f.pool), Admins: accounts.NewAdmins(admins), Hasher: f.hasher, Policy: f.policy,
		Sessions: f.sessions, PublicURL: publicURL, Clock: f.clock, Random: clock.RealRandom{},
		InviteTTL: 7 * 24 * time.Hour,
		ResetTTL:  24 * time.Hour,
	})
}

// harness returns the public handler on the fixture's services, with admins as the administrators. Its settings are the
// made-up ones of [userSettings].
func (f *accountsFixture) harness(t *testing.T, admins ...string) harness {
	t.Helper()

	return f.harnessWith(t, nil, admins...)
}

// harnessWith is [accountsFixture.harness] with options that adjust, unless it is nil, may change.
func (f *accountsFixture) harnessWith(t *testing.T, adjust func(*httpapi.Options), admins ...string) harness {
	t.Helper()

	throttle := auth.NewThrottle(store.NewDB(f.pool), f.clock, f.browsers)

	settingsService := f.settingsService(t)
	authenticators := auth.NewAuthenticators(auth.AuthenticatorsConfig{
		DB: store.NewDB(f.pool), Settings: settingsService, Clock: f.clock, Random: clock.RealRandom{},
	})

	signIn, err := auth.NewPasswordSignIn(t.Context(), auth.PasswordSignInConfig{
		DB: store.NewDB(f.pool), Hasher: f.hasher, Throttle: throttle,
		Sessions: f.sessions, Clock: f.clock, Authenticators: authenticators,
	})
	if err != nil {
		t.Fatalf("NewPasswordSignIn: %v", err)
	}

	account := auth.NewAccount(auth.AccountConfig{
		DB: store.NewDB(f.pool), Hasher: f.hasher, Policy: f.policy, Throttle: throttle, Clock: f.clock,
	})

	return newHarness(t, func(opts *httpapi.Options) {
		opts.Clock = f.clock
		opts.Sessions = f.sessions
		opts.Users = accounts.NewUsers(store.NewDB(f.pool), f.clock)
		opts.Admins = accounts.NewAdmins(admins)
		opts.PasswordSignIn = signIn
		opts.KnownBrowsers = f.browsers
		opts.Links = f.links(admins...)
		opts.UserAdmin = accounts.NewUserAdmin(accounts.UserAdminConfig{
			DB: store.NewDB(f.pool), Admins: opts.Admins, Authenticators: authenticators, Settings: settingsService,
			Clock: f.clock,
		})
		opts.SecurityEvents = securitylog.NewReader(f.pool)
		opts.Authenticators = authenticators
		opts.Account = account
		opts.AccountDeletion = accounts.NewAccountDeletion(accounts.AccountDeletionConfig{
			DB: store.NewDB(f.pool), Admins: opts.Admins, Account: account, Clock: f.clock,
		})
		opts.Settings = settingsService
		opts.Passkeys = f.passkeys(t, publicURL)
		opts.Providers = oidc.NewProviders(oidc.ProvidersConfig{
			DB: store.NewDB(f.pool), Settings: settingsService, PublicURL: publicURL, Clock: f.clock,
		})
		opts.Flows = oidc.NewFlows(oidc.FlowsConfig{
			DB: store.NewDB(f.pool), Providers: opts.Providers, Settings: settingsService, Sessions: f.sessions,
			Links: opts.Links, Clock: f.clock, Random: clock.RealRandom{},
		})

		opts.Search = library.NewSearch(store.NewDB(f.pool))
		opts.Entries = library.NewEntries(store.NewDB(f.pool))
		opts.Placements = library.NewPlacements(store.NewDB(f.pool))
		opts.Files = library.NewFiles(store.NewDB(f.pool), []string{f.libraryRoot})
		opts.Covers = library.NewCovers(
			store.NewDB(f.pool), []string{f.libraryRoot}, facts.NewReaders(), opts.Logger,
		)
		opts.Songs = songs.NewSongs(store.NewDB(f.pool), f.clock, library.NewAdditions(library.ReadingsConfig{
			DB: store.NewDB(f.pool), Roots: []string{f.libraryRoot}, Clock: f.clock, Facts: facts.NewReaders(),
			Logger: opts.Logger,
		}))
		opts.Uploads = songs.NewUploads(opts.Songs.AddFile, opts.Logger)
		t.Cleanup(opts.Uploads.Close)

		opts.Export = export.NewBuilder(export.Config{
			DB: store.NewDB(f.pool), Settings: settingsService, Songs: opts.Songs, Clock: f.clock,
		})
		opts.Libraries = library.NewLibraries(library.Config{
			DB: store.NewDB(f.pool), Roots: []string{f.libraryRoot}, Clock: f.clock,
			EnqueueReading: func(_ context.Context, _ store.Tx, id uuid.UUID) error {
				f.enqueued <- id

				return nil
			},
		})

		if adjust != nil {
			adjust(opts)
		}
	})
}

// passkeys returns a passkey service on the fixture for an instance at url.
func (f *accountsFixture) passkeys(t *testing.T, url string) *passkey.Passkeys {
	t.Helper()

	passkeys, err := passkey.New(passkey.Config{
		DB: store.NewDB(f.pool), Sessions: f.sessions, Settings: f.settingsService(t), PublicURL: url,
		Clock: f.clock, Random: clock.RealRandom{},
	})
	if err != nil {
		t.Fatalf("passkey.New: %v", err)
	}

	return passkeys
}

// issue issues a setup link for email and returns its token.
func (f *accountsFixture) issue(t *testing.T, email string) string {
	t.Helper()

	_, url, err := f.links(email).IssueSetupLink(context.Background(), email)
	if err != nil {
		t.Fatalf("IssueSetupLink: %v", err)
	}

	_, token, _ := strings.Cut(url, "#")
	testutil.RegisterSecret(t, token)

	return token
}

// signUp completes a setup link for adminEmail through c, which keeps the session cookie.
func (f *accountsFixture) signUp(t *testing.T, c *testutil.Contract) {
	t.Helper()

	wantStatus(t, completeLink(c, f.issue(t, adminEmail), adminName, goodPassword), http.StatusNoContent)
}

func (f *accountsFixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()

	var n int
	if err := f.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return n
}

func (f *accountsFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()

	if _, err := f.pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// browser returns a signed-out browser with a page of the instance open.
func browser(t *testing.T, h harness) *testutil.Contract {
	t.Helper()

	return testutil.NewContract(t, h.handler, testutil.WithOrigin(publicOrigin))
}

func inspectLink(c *testutil.Contract, token string) *http.Response {
	return c.JSON(http.MethodPost, "/api/v1/links/inspect", map[string]string{"token": token})
}

func completeLink(c *testutil.Contract, token, name, password string) *http.Response {
	return c.JSON(http.MethodPost, "/api/v1/links/complete",
		map[string]string{"token": token, "display_name": name, "password": password})
}

func signIn(c *testutil.Contract, email, password string) *http.Response {
	return c.JSON(http.MethodPost, "/api/v1/auth/sign-in", map[string]string{"email": email, "password": password})
}

func signOut(c *testutil.Contract) *http.Response {
	return c.JSON(http.MethodPost, "/api/v1/auth/sign-out", nil)
}

func wantStatus(t *testing.T, resp *http.Response, status int) {
	t.Helper()

	if resp.StatusCode != status {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s %s: status = %d %s, want %d",
			resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, body, status)
	}
}

// wantProblem checks that resp is the problem with status and code, and returns it.
func wantProblem(t *testing.T, resp *http.Response, status int, code string) problem {
	t.Helper()

	wantStatus(t, resp, status)

	var p problem
	decodeBody(t, resp, &p)

	if p.Code != code {
		t.Errorf("problem code = %q, want %q", p.Code, code)
	}

	return p
}

// decodeBody decodes the body of resp into v, a pointer.
func decodeBody(t *testing.T, resp *http.Response, v any) {
	t.Helper()

	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decoding the body: %v", err)
	}
}

// getMe returns the signed-in user as c sees them.
func getMe(t *testing.T, c *testutil.Contract) me {
	t.Helper()

	resp := c.Get("/api/v1/me")
	wantStatus(t, resp, http.StatusOK)

	var got me
	decodeBody(t, resp, &got)

	return got
}

// wantAdministrator checks that c is signed in as the administrator who set up the instance.
func wantAdministrator(t *testing.T, c *testutil.Contract) {
	t.Helper()

	got := getMe(t, c)
	if _, err := uuid.Parse(got.ID); err != nil || got.Email != adminEmail || got.DisplayName != adminName ||
		!got.IsAdmin || !got.CreatedAt.Equal(startedAt()) {
		t.Errorf("me = %+v, want the administrator %s", got, adminName)
	}
}

// wantCookieRemoved checks that resp removes the session cookie and that c holds none any more.
func wantCookieRemoved(t *testing.T, c *testutil.Contract, resp *http.Response) {
	t.Helper()

	if cookies := resp.Cookies(); len(cookies) != 1 || cookies[0].Name != sessionCookieName ||
		cookies[0].Value != "" || cookies[0].MaxAge >= 0 || !cookies[0].Secure || cookies[0].Path != "/" {
		t.Errorf("cookies = %+v, want the session cookie removed", cookies)
	}

	if sessionToken(c) != "" {
		t.Error("the browser still holds a session cookie")
	}
}

// wantOpenSetupLink checks that c is told of the open setup link of the administrator that token names.
func wantOpenSetupLink(t *testing.T, c *testutil.Contract, token string) {
	t.Helper()

	resp := inspectLink(c, token)
	wantStatus(t, resp, http.StatusOK)

	var link linkInfo
	decodeBody(t, resp, &link)

	if _, err := uuid.Parse(link.ID); err != nil || link.Purpose != "setup" || link.Email != adminEmail ||
		!link.ExpiresAt.Equal(startedAt().Add(24*time.Hour)) {
		t.Errorf("link = %+v, want the setup link of %s, open for 24 hours", link, adminEmail)
	}

	if len(resp.Cookies()) != 0 {
		t.Errorf("inspecting set cookies %v", resp.Cookies())
	}
}

// sessionToken returns the session token that the cookie jar of c holds, or "".
func sessionToken(c *testutil.Contract) string {
	for _, cookie := range c.Client().Jar.Cookies(c.CookieURL()) {
		if cookie.Name == sessionCookieName {
			return cookie.Value
		}
	}

	return ""
}

// wantSessionCookie checks that resp sets just the session cookie, expiring with the session.
func wantSessionCookie(t *testing.T, resp *http.Response, expires time.Time) {
	t.Helper()

	cookies := resp.Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookieName || cookies[0].Value == "" || !cookies[0].HttpOnly ||
		!cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != "/" ||
		!cookies[0].Expires.Equal(expires) {
		t.Errorf("cookies = %+v, want just an HttpOnly, Secure, SameSite=Lax %s cookie for / expiring %v",
			cookies, sessionCookieName, expires)
	}
}

// signIns returns the password sign-ins counted, by outcome, leaving out those that never happened.
func signIns(t *testing.T, g prometheus.Gatherer) map[string]float64 {
	t.Helper()

	return signInsBy(t, g, "password")
}

// signInsBy returns the sign-ins by method counted, by outcome, leaving out those that never happened.
func signInsBy(t *testing.T, g prometheus.Gatherer, method string) map[string]float64 {
	t.Helper()

	families, err := g.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}

	counted := map[string]float64{}

	for _, family := range families {
		if family.GetName() != "auth_sign_in_total" {
			continue
		}

		for _, metric := range family.GetMetric() {
			labels := map[string]string{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}

			if value := metric.GetCounter().GetValue(); value > 0 && labels["method"] == method {
				counted[labels["outcome"]] = value
			}
		}
	}

	return counted
}

func wantSignIns(t *testing.T, h harness, want map[string]float64) {
	t.Helper()

	got := signIns(t, h.metrics.Registry())
	if len(got) != len(want) {
		t.Errorf("sign-ins counted = %v, want %v", got, want)

		return
	}

	for outcome, value := range want {
		if got[outcome] != value {
			t.Errorf("sign-ins counted = %v, want %v", got, want)
		}
	}
}

// linkInfo and me are decoded answers of the contract.
type linkInfo struct {
	ID        string    `json:"id"`
	Purpose   string    `json:"purpose"`
	Email     string    `json:"email"`
	ExpiresAt time.Time `json:"expires_at"`
}

type me struct {
	ID               string    `json:"id"`
	Email            string    `json:"email"`
	DisplayName      string    `json:"display_name"`
	IsAdmin          bool      `json:"is_admin"`
	HasPassword      bool      `json:"has_password"`
	HasAuthenticator bool      `json:"has_authenticator"`
	HasPasskey       bool      `json:"has_passkey"`
	CanSignInAgain   bool      `json:"can_sign_in_again"`
	CreatedAt        time.Time `json:"created_at"`
}

func TestTheFirstAdministratorSetsUpSignsOutAndSignsIn(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	c := browser(t, h)
	linkToken := f.issue(t, adminEmail)

	wantOpenSetupLink(t, c, linkToken)

	resp := completeLink(c, linkToken, "  "+adminName+"  ", goodPassword)
	wantStatus(t, resp, http.StatusNoContent)
	wantSessionCookie(t, resp, startedAt().Add(absoluteTimeout))

	first := sessionToken(c)
	wantAdministrator(t, c)

	resp = signOut(c)
	wantStatus(t, resp, http.StatusNoContent)

	wantCookieRemoved(t, c, resp)

	if n := f.count(t, "SELECT count(*) FROM security_events WHERE kind = 'signed_out'"); n != 1 {
		t.Errorf("signed_out events = %d, want 1", n)
	}

	// The session is over on the server, not only forgotten by the browser.
	stale := c.NewRequest(http.MethodGet, "/api/v1/me", http.NoBody)
	stale.AddCookie(&http.Cookie{Name: sessionCookieName, Value: first})
	wantProblem(t, c.Do(stale), http.StatusUnauthorized, "unauthenticated")

	resp = signIn(c, "  Admin@Example.com", goodPassword)
	wantStatus(t, resp, http.StatusNoContent)
	wantSessionCookie(t, resp, startedAt().Add(absoluteTimeout))
	wantAdministrator(t, c)
	wantSignIns(t, h, map[string]float64{"success": 1})

	for _, secret := range []string{goodPassword, linkToken, first, sessionToken(c)} {
		if h.logs.Contains(secret) {
			t.Errorf("the log holds a secret:\n%s", h.logs.String())
		}
	}
}

// Letters outside ASCII are part of an address like any other, before and after the @.
func TestAnAddressWithLettersOutsideASCIISetsUpAndSignsIn(t *testing.T) {
	t.Parallel()

	for name, address := range map[string]string{"local part": "jörg@example.com", "domain": "a@bücher.example"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newAccountsFixture(t)
			h := f.harness(t, address)

			token := f.issue(t, address)

			c := browser(t, h)
			wantStatus(t, completeLink(c, token, adminName, goodPassword), http.StatusNoContent)
			wantStatus(t, signOut(c), http.StatusNoContent)
			wantStatus(t, signIn(c, address, goodPassword), http.StatusNoContent)

			if got := getMe(t, c); got.Email != address {
				t.Errorf("email = %q, want %q", got.Email, address)
			}
		})
	}
}

func TestSignInRefusesAnUnknownEmailAndAWrongPasswordAlike(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	f.signUp(t, browser(t, h))
	c := browser(t, h)

	unknown := wantProblem(t, signIn(c, "nobody@example.com", goodPassword),
		http.StatusUnauthorized, "invalid_credentials")
	wrong := wantProblem(t, signIn(c, adminEmail, wrongPassword), http.StatusUnauthorized, "invalid_credentials")

	if unknown.Title != wrong.Title || unknown.Detail != wrong.Detail || unknown.Detail == "" {
		t.Errorf("problems differ or carry no detail: %+v and %+v", unknown, wrong)
	}

	if sessionToken(c) != "" {
		t.Error("a refused sign-in left a session cookie")
	}

	wantSignIns(t, h, map[string]float64{"invalid_credentials": 2})
}

func TestAThrottledSignInSaysWhenToTryAgain(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	f.signUp(t, browser(t, h))
	c := browser(t, h)

	for range 5 {
		wantProblem(t, signIn(c, adminEmail, wrongPassword), http.StatusUnauthorized, "invalid_credentials")
	}

	// The fifth failure blocks for a minute; the right password is not checked meanwhile.
	for _, step := range []struct {
		advance    time.Duration
		retryAfter string
	}{
		{0, "60"},
		{30*time.Second + 500*time.Millisecond, "30"},
	} {
		f.clock.Advance(step.advance)

		resp := signIn(c, adminEmail, goodPassword)
		wantProblem(t, resp, http.StatusTooManyRequests, "throttled")

		if got := resp.Header.Get("Retry-After"); got != step.retryAfter {
			t.Errorf("Retry-After = %q, want %q", got, step.retryAfter)
		}
	}

	wantSignIns(t, h, map[string]float64{"invalid_credentials": 5, "throttled": 2})
}

func TestASignInThatTheServiceCannotCompleteIsCountedAsAnError(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	f.exec(t, "ALTER TABLE security_events RENAME TO hidden_events")

	wantProblem(t, signIn(browser(t, h), adminEmail, wrongPassword), http.StatusInternalServerError, "internal_error")
	wantSignIns(t, h, map[string]float64{"error": 1})
}

func TestSignInRefusesInputTheContractDoesNotAllow(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	c := browser(t, h)

	for body, fields := range map[string][]string{
		`{}`: {"email"},
		`{"email":"admin.example.com","password":"` + goodPassword + `"}`: {"email"},
		// The document's pattern lets this through; the decoding of the body does not.
		`{"email":"a..b@example.com","password":"` + goodPassword + `"}`:               {"email"},
		`{"email":"` + adminEmail + `","password":"` + strings.Repeat("x", 257) + `"}`: {"password"},
	} {
		req := c.NewRequest(http.MethodPost, "/api/v1/auth/sign-in", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		p := wantProblem(t, c.DoInvalid(req), http.StatusBadRequest, "invalid_request")

		got := make([]string, 0, len(p.Errors))
		for _, fieldErr := range p.Errors {
			got = append(got, fieldErr.Field)
		}

		slices.Sort(got)

		if !slices.Equal(got, fields) {
			t.Errorf("%s: errors for %v, want %v", body, got, fields)
		}
	}

	// None of them is an attempt.
	wantSignIns(t, h, map[string]float64{})

	if n := f.count(t, "SELECT count(*) FROM auth_throttle"); n != 0 {
		t.Errorf("throttle rows = %d, want none", n)
	}
}

// Signing in is public, so a browser that is signed in gets the new session in place of the one it had, which ends: a
// copy of its cookie would otherwise outlive the sign-out.
func TestSigningInWhileSignedInStartsANewSession(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	c := browser(t, h)
	f.signUp(t, c)
	before := sessionToken(c)

	wantStatus(t, signIn(c, adminEmail, goodPassword), http.StatusNoContent)

	if after := sessionToken(c); after == "" || after == before {
		t.Error("the browser holds no new session")
	}

	if n := f.count(t, "SELECT count(*) FROM sessions"); n != 1 {
		t.Errorf("%d sessions, want the new one only", n)
	}

	wantStatus(t, c.Get("/api/v1/me"), http.StatusOK)
}

func TestSignOutNeedsASession(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	resp := signOut(browser(t, f.harness(t, adminEmail)))

	wantProblem(t, resp, http.StatusUnauthorized, "unauthenticated")

	if len(resp.Cookies()) != 0 {
		t.Errorf("a refused sign-out set cookies %v", resp.Cookies())
	}
}

func TestSignOutIsForTheUserThePageWasLoadedFor(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	c := browser(t, h)
	f.signUp(t, c)
	id := getMe(t, c).ID

	signOutFor := func(expected string, check bool) *http.Response {
		req := c.NewRequest(http.MethodPost, "/api/v1/auth/sign-out", nil)
		//nolint:canonicalheader // The contract's spelling; header names ignore case.
		req.Header.Set("ToneSmith-Expected-User", expected)

		if !check {
			return c.DoInvalid(req)
		}

		return c.Do(req)
	}

	wantProblem(t, signOutFor(uuid.NewV7().String(), true), http.StatusConflict, "other_user_signed_in")

	p := wantProblem(t, signOutFor("no user id", false), http.StatusBadRequest, "invalid_request")
	if len(p.Errors) != 1 || p.Errors[0].Field != "ToneSmith-Expected-User" {
		t.Errorf("errors = %+v, want one for ToneSmith-Expected-User", p.Errors)
	}

	wantStatus(t, c.Get("/api/v1/me"), http.StatusOK)
	wantStatus(t, signOutFor(id, true), http.StatusNoContent)
}

// A valid session cookie makes no request from another site, or for another host, acceptable.
func TestASessionDoesNotCarryARequestFromElsewhere(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	c := browser(t, h)
	f.signUp(t, c)

	for header, value := range map[string]string{
		"Sec-Fetch-Site": "cross-site", "Origin": "https://attacker.example.com",
	} {
		req := c.NewRequest(http.MethodPost, "/api/v1/auth/sign-out", nil)
		req.Header.Set(header, value)
		wantProblem(t, c.Do(req), http.StatusForbidden, "cross_site_request")
	}

	// The jar sends its cookies for the host it is asked for, so this request names the cookie itself.
	for method, path := range map[string]string{
		http.MethodGet: "/api/v1/me", http.MethodPost: "/api/v1/auth/sign-out",
	} {
		req := c.NewRequest(method, path, nil)
		req.Host = "attacker.example.com"
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sessionToken(c)})
		wantProblem(t, c.Do(req), http.StatusMisdirectedRequest, "misdirected_request")
	}

	wantStatus(t, c.Get("/api/v1/me"), http.StatusOK)
}

func TestCompleteLinkIsRefusedInABrowserThatIsSignedIn(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail, "ops@example.com")
	c := browser(t, h)
	f.signUp(t, c)
	before := sessionToken(c)
	token := f.issue(t, "ops@example.com")

	resp := completeLink(c, token, "Grace Hopper", goodPassword)
	wantProblem(t, resp, http.StatusConflict, "signed_in")

	if len(resp.Cookies()) != 0 || sessionToken(c) != before {
		t.Error("a refused completion changed the session cookie")
	}

	wantStatus(t, completeLink(browser(t, h), token, "Grace Hopper", goodPassword), http.StatusNoContent)
}

// issuing returns admin with a new session to issue links from, or the operator for [uuid.Nil].
func (f *accountsFixture) issuing(t *testing.T, admin uuid.UUID) accounts.Issuer {
	t.Helper()

	if admin == uuid.Nil() {
		return accounts.Issuer{}
	}

	session, token, err := f.sessions.Create(context.Background(), admin, auth.ClientInfo{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	testutil.RegisterSecret(t, token)

	return accounts.Issuer{UserID: admin, SessionID: session.ID}
}

// An invite is completed through the same two operations as a setup link.
func TestAnInviteIsInspectedAndCompletedAsALink(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	admin := uuid.NewV7()
	f.exec(t, "INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, $2, 'Ada', 'active', $3)",
		admin, adminEmail, startedAt())

	_, url, err := f.links(adminEmail).
		IssueInvite(t.Context(), f.issuing(t, admin), "newcomer@example.com", auth.ClientInfo{})
	if err != nil {
		t.Fatalf("IssueInvite: %v", err)
	}

	_, token, _ := strings.Cut(url, "#")
	testutil.RegisterSecret(t, token)

	c := browser(t, h)
	resp := inspectLink(c, token)
	wantStatus(t, resp, http.StatusOK)

	var info gen.LinkInfo
	if err = json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatalf("decoding: %v", err)
	}

	if info.Purpose != gen.LinkInfoPurposeInvite || info.Email != "newcomer@example.com" {
		t.Errorf("link = %+v, want the invite for newcomer@example.com", info)
	}

	wantStatus(t, completeLink(c, token, "Grace Hopper", goodPassword), http.StatusNoContent)

	if sessionToken(c) == "" {
		t.Error("completing the invite did not sign the user in")
	}
}

// A reset link is completed without a name: the account has one.
func TestAResetLinkIsInspectedAndCompletedAsALink(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	f.signUp(t, browser(t, h))

	var user uuid.UUID
	if err := f.pool.QueryRow(t.Context(), "SELECT id FROM users").Scan(&user); err != nil {
		t.Fatalf("reading the user: %v", err)
	}

	_, url, err := f.links(adminEmail).IssueResetLink(t.Context(), accounts.Issuer{}, user, auth.ClientInfo{})
	if err != nil {
		t.Fatalf("IssueResetLink: %v", err)
	}

	_, token, _ := strings.Cut(url, "#")
	testutil.RegisterSecret(t, token)

	c := browser(t, h)
	resp := inspectLink(c, token)
	wantStatus(t, resp, http.StatusOK)

	var info gen.LinkInfo
	if err = json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatalf("decoding: %v", err)
	}

	if info.Purpose != gen.LinkInfoPurposeReset || info.Email != adminEmail {
		t.Errorf("link = %+v, want the reset link for %s", info, adminEmail)
	}

	const newPassword = "a brand new passphrase for the account"

	testutil.RegisterSecret(t, newPassword)
	wantStatus(t, c.JSON(http.MethodPost, "/api/v1/links/complete",
		map[string]any{"token": token, "password": newPassword}),
		http.StatusNoContent)

	if sessionToken(c) == "" {
		t.Error("completing the reset link did not sign the user in")
	}

	wantStatus(t, signIn(browser(t, h), adminEmail, newPassword), http.StatusNoContent)
}

func TestLinksThatAreNotOpenAreGone(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	used := f.issue(t, adminEmail)
	wantStatus(t, completeLink(browser(t, h), used, adminName, goodPassword), http.StatusNoContent)
	f.exec(t, "DELETE FROM users")
	expired := f.issue(t, adminEmail)
	f.clock.Advance(24 * time.Hour)
	removed := f.issue(t, "ops@example.com") // the handler does not name this address an administrator

	for name, token := range map[string]string{
		"unknown": strings.Repeat("A", 43), "used": used, "expired": expired, "no administrator": removed,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c := browser(t, h)

			wantProblem(t, inspectLink(c, token), http.StatusGone, "link_gone")

			resp := completeLink(c, token, adminName, goodPassword)
			wantProblem(t, resp, http.StatusGone, "link_gone")

			if len(resp.Cookies()) != 0 {
				t.Errorf("a refused completion set cookies %v", resp.Cookies())
			}
		})
	}
}

func TestCompleteLinkRefusesAnUnacceptableNameOrPassword(t *testing.T) {
	t.Parallel()

	const common = "unbelievable"

	f := newAccountsFixture(t)
	testutil.RegisterSecret(t, common)
	h := f.harness(t, adminEmail)
	c := browser(t, h)
	token := f.issue(t, adminEmail)

	p := wantProblem(t, completeLink(c, token, adminName, common), http.StatusUnprocessableEntity, "weak_password")
	if p.Detail != "The password is too common; choose another." {
		t.Errorf("detail = %q", p.Detail)
	}

	wantProblem(t, completeLink(c, token, "   ", goodPassword),
		http.StatusUnprocessableEntity, "invalid_display_name")
	wantProblem(t, c.JSON(http.MethodPost, "/api/v1/links/complete",
		map[string]string{"token": token, "password": goodPassword}),
		http.StatusUnprocessableEntity, "invalid_display_name")

	// None of them used the link up.
	wantStatus(t, inspectLink(c, token), http.StatusOK)
}

// The address may gain an account after its link was issued; the link is still open, but makes no second one.
func TestCompleteLinkForAnAddressThatHasGainedAnAccount(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	c := browser(t, f.harness(t, adminEmail))
	token := f.issue(t, adminEmail)
	f.exec(t, "INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, $2, 'Ada', 'active', $3)",
		uuid.NewV7(), adminEmail, startedAt())

	wantStatus(t, inspectLink(c, token), http.StatusOK)

	resp := completeLink(c, token, adminName, goodPassword)
	wantProblem(t, resp, http.StatusConflict, "email_taken")

	if len(resp.Cookies()) != 0 {
		t.Errorf("a refused completion set cookies %v", resp.Cookies())
	}
}

func TestGetMeReadsTheAdministratorRightsForTheRequest(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	c := browser(t, f.harness(t, adminEmail))
	f.signUp(t, c)

	// The configuration has since named another administrator.
	other := browser(t, f.harness(t, "ops@example.com"))
	req := other.NewRequest(http.MethodGet, "/api/v1/me", http.NoBody)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sessionToken(c)})

	resp := other.Do(req)
	wantStatus(t, resp, http.StatusOK)

	var got me
	decodeBody(t, resp, &got)

	if got.IsAdmin {
		t.Errorf("me = %+v, want no administrator", got)
	}

	wantProblem(t, other.Get("/api/v1/me"), http.StatusUnauthorized, "unauthenticated")
}

func TestSignInOptionsSayThatPasswordSignInIsOn(t *testing.T) {
	t.Parallel()

	h := newAccountsFixture(t).harnessWith(t, func(opts *httpapi.Options) { opts.Passkeys = &passkey.Passkeys{} })
	resp := browser(t, h).Get("/api/v1/auth/options")
	wantStatus(t, resp, http.StatusOK)

	var got map[string]any
	decodeBody(t, resp, &got)

	want := map[string]any{"password_sign_in": true, "passkeys": false, "providers": []any{}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("options = %v, want %v: without a passkey service, no passkeys, and no provider configured", got, want)
	}
}
