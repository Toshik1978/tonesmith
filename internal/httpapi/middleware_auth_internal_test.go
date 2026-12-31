package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/export"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove who a request acts for and what it may do with that: 001/FR-011, 001/FR-015.

const (
	testAdminEmail = "admin@example.com"
	testUserEmail  = "bob@example.com"
	// testOperation is an operation of the API whose class the tests replace: the document has only public ones.
	testOperation = "GetVersion"
)

// sessionWorld is a database with an administrator and an ordinary user, and the services the session middleware
// uses on it.
type sessionWorld struct {
	pool     *pgxpool.Pool
	clock    *clock.FakeClock
	sessions *auth.Sessions
	users    *accounts.Users
	admin    uuid.UUID
	user     uuid.UUID
}

func newSessionWorld(t *testing.T) *sessionWorld {
	t.Helper()

	pool := testutil.MigratedPool(t)
	w := &sessionWorld{
		pool:  pool,
		clock: clock.NewFakeClock(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)),
		users: accounts.NewUsers(store.NewDB(pool), nil),
	}
	w.sessions = w.sessionsAt(w.clock)
	w.admin = w.createUser(t, testAdminEmail)
	w.user = w.createUser(t, testUserEmail)

	return w
}

// sessionsAt returns a session service of the world that asks now for the time.
func (w *sessionWorld) sessionsAt(now clock.Clock) *auth.Sessions {
	return auth.NewSessions(auth.SessionsConfig{
		DB: store.NewDB(w.pool), Clock: now, Random: clock.RealRandom{},
		IdleTimeout: 14 * 24 * time.Hour, AbsoluteTimeout: 30 * 24 * time.Hour,
	})
}

func (w *sessionWorld) createUser(t *testing.T, email string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()

	err := dbq.New(w.pool).CreateUser(context.Background(), dbq.CreateUserParams{
		ID: id, Email: email, DisplayName: "Test User", CreatedAt: w.clock.Now(),
	})
	if err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return id
}

func (w *sessionWorld) signIn(t *testing.T, userID uuid.UUID) (auth.Session, string) {
	t.Helper()

	session, token, err := w.sessions.Create(context.Background(), userID, auth.ClientInfo{
		IP: netip.MustParseAddr("192.0.2.7"),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	testutil.RegisterSecret(t, token)

	return session, token
}

func (w *sessionWorld) exec(t *testing.T, sql string, args ...any) {
	t.Helper()

	if _, err := w.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (w *sessionWorld) lastUse(t *testing.T, id uuid.UUID) (time.Time, netip.Addr) {
	t.Helper()

	var (
		at time.Time
		ip netip.Addr
	)

	err := w.pool.QueryRow(context.Background(), "SELECT last_used_at, ip FROM sessions WHERE id = $1", id).
		Scan(&at, &ip)
	if err != nil {
		t.Fatalf("reading the session: %v", err)
	}

	return at.UTC(), ip
}

// middleware returns the session middleware of the world, with the given administrators.
func (w *sessionWorld) middleware(admins ...string) sessionMiddleware {
	return sessionMiddleware{
		sessions: w.sessions,
		users:    w.users,
		admins:   accounts.NewAdmins(admins),
		cookie:   auth.NewSessionCookie(false),
	}
}

// call is one request to an operation, and served what the middleware made of it.
type call struct {
	method   string
	token    string
	expected string
}

type served struct {
	ran       bool
	principal principal
	signedIn  bool
	status    int
	code      string
	err       error
}

// run sends c through m to an operation of the given class. It changes the table of classes, so a test that uses it
// must not run in parallel.
func run(t *testing.T, m sessionMiddleware, class access, c call) served {
	t.Helper()

	classify(t, class)

	var got served

	next := func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, _ any) (any, error) {
		p, err := principalFrom(ctx)
		got.ran, got.principal, got.signedIn = true, p, err == nil

		return "served", nil
	}

	if c.method == "" {
		c.method = http.MethodGet
	}

	req := httptest.NewRequestWithContext(t.Context(), c.method, "/api/v1/test", http.NoBody)
	if c.token != "" {
		req.AddCookie(&http.Cookie{Name: auth.NewSessionCookie(false).Name(), Value: c.token})
	}

	if c.expected != "" {
		//nolint:canonicalheader // The contract's spelling, which the web app sends; header names ignore case.
		req.Header.Set("ToneSmith-Expected-User", c.expected)
	}

	rec := httptest.NewRecorder()
	_, got.err = m.middleware(next, testOperation)(req.Context(), rec, req, nil)

	if rec.Body.Len() > 0 {
		var body problemBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decoding %q: %v", rec.Body, err)
		}

		got.status, got.code = rec.Code, body.Code
	}

	return got
}

type problemBody struct {
	Code string `json:"code"`
}

// classify gives testOperation the class until the test ends.
func classify(t *testing.T, class access) {
	t.Helper()

	original := operationAccess[testOperation]
	t.Cleanup(func() { operationAccess[testOperation] = original })

	operationAccess[testOperation] = class
}

// wantRefused fails the test unless got is the problem with status and code, and the operation did not run.
func wantRefused(t *testing.T, got served, status int, code string) {
	t.Helper()

	if got.ran || got.err != nil || got.status != status || got.code != code {
		t.Errorf("served = %t, answer = %d %s, error = %v; want the operation not run and %d %s",
			got.ran, got.status, got.code, got.err, status, code)
	}
}

// wantServed fails the test unless the operation ran, for the user id, or for nobody when id is nil.
func wantServed(t *testing.T, got served, id uuid.UUID) {
	t.Helper()

	if !got.ran || got.err != nil || got.status != 0 {
		t.Errorf("served = %t, answer = %d %s, error = %v; want the operation run",
			got.ran, got.status, got.code, got.err)

		return
	}

	if got.signedIn != (id != uuid.Nil()) || got.principal.User.ID != id {
		t.Errorf("principal = %+v (signed in: %t), want user %v", got.principal.User, got.signedIn, id)
	}
}

func TestEachClassServesWhomItIsFor(t *testing.T) {
	w := newSessionWorld(t)
	m := w.middleware(testAdminEmail)
	adminSession, adminToken := w.signIn(t, w.admin)
	_, userToken := w.signIn(t, w.user)

	for _, token := range []string{"", "no-such-token"} {
		wantServed(t, run(t, m, accessPublic, call{token: token}), uuid.Nil())
		wantServed(t, run(t, m, accessAnyone, call{token: token}), uuid.Nil())
		wantRefused(t, run(t, m, accessUser, call{token: token}), http.StatusUnauthorized, "unauthenticated")
		wantRefused(t, run(t, m, accessAdmin, call{token: token}), http.StatusUnauthorized, "unauthenticated")
	}

	wantServed(t, run(t, m, accessPublic, call{token: userToken}), uuid.Nil())
	wantServed(t, run(t, m, accessAnyone, call{token: userToken}), w.user)
	wantServed(t, run(t, m, accessUser, call{token: userToken}), w.user)
	wantRefused(t, run(t, m, accessAdmin, call{token: userToken}), http.StatusForbidden, "forbidden")

	got := run(t, m, accessAdmin, call{token: adminToken})
	wantServed(t, got, w.admin)

	if !got.principal.IsAdmin || got.principal.Session.ID != adminSession.ID {
		t.Errorf("principal = %+v, want the administrator and their session", got.principal)
	}

	if got = run(t, m, accessUser, call{token: userToken}); got.principal.IsAdmin {
		t.Errorf("principal = %+v, want no administrator", got.principal)
	}
}

// The status of the account and the list of administrators count for the next request of a session that is open.
func TestStatusAndAdministratorRightsAreReadOnEveryRequest(t *testing.T) {
	w := newSessionWorld(t)
	_, token := w.signIn(t, w.admin)

	wantServed(t, run(t, w.middleware(testAdminEmail), accessAdmin, call{token: token}), w.admin)

	// The configuration names another administrator.
	m := w.middleware(testUserEmail)
	wantRefused(t, run(t, m, accessAdmin, call{token: token}), http.StatusForbidden, "forbidden")
	wantServed(t, run(t, m, accessUser, call{token: token}), w.admin)

	w.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", w.admin)
	wantRefused(t, run(t, m, accessUser, call{token: token}), http.StatusUnauthorized, "unauthenticated")
	wantServed(t, run(t, m, accessAnyone, call{token: token}), uuid.Nil())

	w.exec(t, "UPDATE users SET status = 'active' WHERE id = $1", w.admin)
	wantServed(t, run(t, m, accessUser, call{token: token}), w.admin)
}

func TestAChangeMeantForAnotherUserChangesNothing(t *testing.T) {
	w := newSessionWorld(t)
	m := w.middleware(testAdminEmail)
	session, token := w.signIn(t, w.user)

	// Late enough that a served request records the use.
	w.clock.Advance(time.Hour)
	usedAt, _ := w.lastUse(t, session.ID)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		for _, expected := range []string{w.admin.String(), "no user id"} {
			for _, class := range []access{accessUser, accessAnyone} {
				got := run(t, m, class, call{method: method, token: token, expected: expected})
				wantRefused(t, got, http.StatusConflict, "other_user_signed_in")
			}
		}
	}

	// Who may call the operation at all is answered first.
	got := run(t, m, accessAdmin, call{method: http.MethodPost, token: token, expected: w.admin.String()})
	wantRefused(t, got, http.StatusForbidden, "forbidden")

	if after, _ := w.lastUse(t, session.ID); !after.Equal(usedAt) {
		t.Errorf("last use after refused requests = %v, want %v kept", after, usedAt)
	}
}

func TestARequestMeantForTheSignedInUserOrForNobodyIsServed(t *testing.T) {
	w := newSessionWorld(t)
	m := w.middleware(testAdminEmail)
	_, token := w.signIn(t, w.user)

	for _, expected := range []string{w.user.String(), ""} {
		got := run(t, m, accessUser, call{method: http.MethodPost, token: token, expected: expected})
		wantServed(t, got, w.user)
	}

	// Reading changes nothing, and without a session there is no user to differ from.
	got := run(t, m, accessUser, call{method: http.MethodGet, token: token, expected: w.admin.String()})
	wantServed(t, got, w.user)

	got = run(t, m, accessAnyone, call{method: http.MethodPost, expected: w.admin.String()})
	wantServed(t, got, uuid.Nil())
}

// hookClock is a clock that runs hook before it tells the time for the call with the number at.
type hookClock struct {
	clock.Clock

	calls, at int
	hook      func()
}

func (c *hookClock) Now() time.Time {
	c.calls++
	if c.calls == c.at {
		c.hook()
	}

	return c.Clock.Now()
}

// A session may end between the check of its cookie and the record of its use; the request then has none.
func TestASessionThatEndsDuringTheRequestIsNoSession(t *testing.T) {
	w := newSessionWorld(t)

	cases := []struct {
		class access
		check func(t *testing.T, got served)
	}{
		{accessUser, func(t *testing.T, got served) {
			t.Helper()
			wantRefused(t, got, http.StatusUnauthorized, "unauthenticated")
		}},
		{accessAnyone, func(t *testing.T, got served) {
			t.Helper()
			wantServed(t, got, uuid.Nil())
		}},
	}

	for _, c := range cases {
		session, token := w.signIn(t, w.user)
		w.clock.Advance(time.Hour)

		m := w.middleware()
		// The first time asked for is that of the check, the second that of the use.
		m.sessions = w.sessionsAt(&hookClock{Clock: w.clock, at: 2, hook: func() {
			w.exec(t, "DELETE FROM sessions WHERE id = $1", session.ID)
		}})

		c.check(t, run(t, m, c.class, call{token: token}))
	}
}

// A database that fails says nothing about the session: the request fails, and is not served as anybody's.
func TestADatabaseFailureIsNotASignedOutRequest(t *testing.T) {
	cases := map[string]func(t *testing.T, w *sessionWorld){
		"checking the session": func(t *testing.T, w *sessionWorld) {
			t.Helper()
			w.pool.Close()
		},
		"loading the user": func(t *testing.T, w *sessionWorld) {
			t.Helper()
			w.exec(t, "ALTER TABLE users RENAME COLUMN display_name TO renamed")
		},
		"recording the use": func(t *testing.T, w *sessionWorld) {
			t.Helper()
			w.exec(t, "ALTER TABLE sessions ADD CONSTRAINT no_use CHECK (last_used_at = created_at) NOT VALID")
		},
	}

	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			w := newSessionWorld(t)
			_, token := w.signIn(t, w.user)
			w.clock.Advance(time.Hour)
			breakIt(t, w)

			for _, class := range []access{accessUser, accessAnyone} {
				got := run(t, w.middleware(), class, call{token: token})
				if got.ran || got.status != 0 || got.err == nil || errors.Is(got.err, auth.ErrNoSession) {
					t.Errorf("served = %t, answer = %d, error = %v; want the database's failure",
						got.ran, got.status, got.err)
				}
			}

			// A public operation does not look at the session.
			wantServed(t, run(t, w.middleware(), accessPublic, call{token: token}), uuid.Nil())
		})
	}
}

// handler returns the public handler on the world's services, behind a proxy in 10.0.0.0/8.
func (w *sessionWorld) handler(t *testing.T, dev bool) http.Handler {
	t.Helper()

	handler, err := NewHandler(Options{
		PublicURL:      "https://tonesmith.example.com",
		Dev:            dev,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		Logger:         slog.New(slog.DiscardHandler),
		Random:         clock.NewFakeRandom(),
		Metrics:        observability.NewMetrics(w.clock),
		Readiness:      readyAlways{},
		Build:          buildinfo.Info{Version: "1.2.3"},
		Sessions:       w.sessions,
		Users:          w.users,
		Admins:         accounts.NewAdmins([]string{testAdminEmail}),
		Clock:          w.clock,
		PasswordSignIn: &auth.PasswordSignIn{},
		Links:          accounts.NewLinks(accounts.LinksConfig{}),
		UserAdmin:      accounts.NewUserAdmin(accounts.UserAdminConfig{}),
		SecurityEvents: &securitylog.Reader{},
		SignInMetrics:  &observability.SignInMetrics{},

		Account:         &auth.Account{},
		AccountDeletion: &accounts.AccountDeletion{},
		Export:          &export.Builder{},
		Settings:        &settings.Service{},
		Authenticators:  &auth.Authenticators{},
		Passkeys:        &passkey.Passkeys{},
		Providers:       &oidc.Providers{},
		Flows:           &oidc.Flows{},
		Libraries:       &library.Libraries{},
		Search:          &library.Search{},
		Entries:         &library.Entries{},
		Placements:      &library.Placements{},
		Files:           &library.Files{},
		Covers:          &library.Covers{},
		Songs:           &songs.Songs{},
		Uploads:         &songs.Uploads{},
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	return handler
}

// The handler reads the session cookie of the instance's mode, records its use with the address that the trusted
// proxy names, and marks an answer that depends on the session as not to be stored.
func TestTheHandlerChecksTheSession(t *testing.T) {
	cases := []struct {
		name, cookie string
		dev          bool
	}{
		{"production", "__Host-tonesmith_session", false},
		{"development", "tonesmith_session", true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newSessionWorld(t)
			classify(t, accessAdmin)
			handler := w.handler(t, c.dev)
			session, token := w.signIn(t, w.admin)
			w.clock.Advance(time.Hour)

			get := func(token string) *httptest.ResponseRecorder {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
					"https://tonesmith.example.com/api/v1/version", http.NoBody)
				req.RemoteAddr = "10.0.0.1:4321"
				req.Header.Set("X-Forwarded-For", "198.51.100.9")

				if token != "" {
					req.AddCookie(&http.Cookie{Name: c.cookie, Value: token})
				}

				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				return rec
			}

			for token, status := range map[string]int{token: http.StatusOK, "": http.StatusUnauthorized} {
				rec := get(token)
				if rec.Code != status || rec.Header().Get("Cache-Control") != "no-store" {
					t.Errorf("answer = %d %s with Cache-Control %q, want %d and no-store",
						rec.Code, rec.Body, rec.Header().Get("Cache-Control"), status)
				}
			}

			usedAt, ip := w.lastUse(t, session.ID)
			if !usedAt.Equal(w.clock.Now()) || ip != netip.MustParseAddr("198.51.100.9") {
				t.Errorf("last use = %v from %v, want %v from 198.51.100.9", usedAt, ip, w.clock.Now())
			}
		})
	}
}

// Should an operation for administrators ever be classified as one for users, it still refuses them.
func TestAnAdministratorOperationRefusesAnyoneElseItself(t *testing.T) {
	t.Parallel()

	of := func(p principal) context.Context { return context.WithValue(t.Context(), principalKey{}, p) }

	for name, tt := range map[string]struct {
		got  func() (principal, error)
		want error
	}{
		"nobody":        {func() (principal, error) { return administratorFrom(t.Context()) }, errNoPrincipal},
		"a plain user":  {func() (principal, error) { return administratorFrom(of(principal{})) }, errNotAdministrator},
		"an admin user": {func() (principal, error) { return administratorFrom(of(principal{IsAdmin: true})) }, nil},
	} {
		if _, err := tt.got(); !errors.Is(err, tt.want) {
			t.Errorf("%s: administratorFrom = %v, want %v", name, err, tt.want)
		}
	}
}
