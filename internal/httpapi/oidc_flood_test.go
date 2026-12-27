package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

// floodTraces is what a flood of requests leaves behind, besides the counts in auth_sign_in_total.
type floodTraces struct {
	events, marks, flows, throttles, logs int
}

// traces counts what is stored and logged now.
func (w *oidcWorld) traces(t *testing.T) floodTraces {
	t.Helper()

	return floodTraces{
		events:    w.count(t, "SELECT count(*) FROM security_events"),
		marks:     w.count(t, "SELECT count(*) FROM recorded_refusals"),
		flows:     w.count(t, "SELECT count(*) FROM oidc_flows"),
		throttles: w.count(t, "SELECT count(*) FROM auth_throttle"),
		logs:      len(w.h.logs.Entries()),
	}
}

// since returns what t has more than before.
func (t floodTraces) since(before floodTraces) floodTraces {
	return floodTraces{
		events:    t.events - before.events,
		marks:     t.marks - before.marks,
		flows:     t.flows - before.flows,
		throttles: t.throttles - before.throttles,
		logs:      t.logs - before.logs,
	}
}

// startedState starts a flow at corp in c with query and returns its state.
func startedState(t *testing.T, c *testutil.Contract, query string) string {
	t.Helper()

	resp := c.Get(corpPath + "/start?" + query)

	location, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || location.Query().Get("state") == "" {
		t.Fatalf("starting %s: %d to %q, want a redirect to the provider", query, resp.StatusCode,
			resp.Header.Get("Location"))
	}

	state := location.Query().Get("state")
	testutil.RegisterSecret(t, state)

	return state
}

// flood is one way in which a client without an account makes linked sign-ins fail.
type flood struct {
	name string
	// prepare readies the world and returns the i-th attempt, made in the browser c.
	prepare func(t *testing.T, w *oidcWorld, c *testutil.Contract) func(t *testing.T, i int)
	// outcome is what every attempt counts as in auth_sign_in_total; empty when an attempt is not counted, because it
	// is refused before anything was tried.
	outcome string
	// first is what the attempts of the first quarter of an hour leave behind, and next those of the following one. A
	// mark stays until the cleanup, and the next period renews it.
	first, next floodTraces
	// discoveries is how many requests for the provider's discovery the attempts of one period cause.
	discoveries int
}

// failedCallbacks returns an attempt that starts a sign-in with query and comes back with the parameters params gives
// for the i-th time, which the client makes up.
func failedCallbacks(
	c *testutil.Contract,
	query, code string,
	params func(i int) url.Values,
) func(t *testing.T, i int) {
	return func(t *testing.T, i int) {
		t.Helper()

		values := params(i)
		values.Set("state", startedState(t, c, query))

		requireRedirect(t, comeBack(c, corpSlug, values), "/sign-in?error="+code)
	}
}

func madeUpError(i int) url.Values { return url.Values{"error": {fmt.Sprintf("made_up_%d", i)}} }

func madeUpCode(i int) url.Values { return url.Values{"code": {fmt.Sprintf("made-up-code-%d", i)}} }

// floods are the paths of linked sign-in that anybody can repeat.
func floods() []flood {
	return []flood{
		{
			name: "start while the provider is down",
			prepare: func(t *testing.T, w *oidcWorld, c *testutil.Contract) func(t *testing.T, i int) {
				t.Helper()
				w.corp(t)
				w.fake.FailNext(fakeoidc.DiscoveryEndpoint, 1_000_000)

				return func(t *testing.T, _ int) {
					t.Helper()
					requireStartRefused(t, c.Get(corpPath+"/start?intent=signin"),
						"/sign-in?error=provider_unavailable")
				}
			},
			outcome: "provider_unavailable",
			// One failure, and the two retries before it.
			first: floodTraces{logs: 3}, next: floodTraces{logs: 3}, discoveries: 3,
		},
		{
			name: "start without a client secret",
			prepare: func(t *testing.T, w *oidcWorld, c *testutil.Contract) func(t *testing.T, i int) {
				t.Helper()

				write := w.corpWrite()
				delete(write, "client_secret")

				if resp := w.admin.JSON(http.MethodPost, providersPath, write); resp.StatusCode != http.StatusCreated {
					t.Fatalf("creating corp: status = %d, want 201: %s", resp.StatusCode, readBody(t, resp))
				}

				return func(t *testing.T, _ int) {
					t.Helper()
					requireStartRefused(t, c.Get(corpPath+"/start?intent=signin"),
						"/sign-in?error=provider_unavailable")
				}
			},
			outcome: "provider_unavailable", first: floodTraces{logs: 1}, next: floodTraces{logs: 1},
		},
		{
			name: "start and callback with an error",
			prepare: func(t *testing.T, w *oidcWorld, c *testutil.Contract) func(t *testing.T, i int) {
				t.Helper()
				w.corp(t)

				return failedCallbacks(c, "intent=signin", "provider_denied", madeUpError)
			},
			outcome: "refused", first: floodTraces{events: 1, marks: 1}, next: floodTraces{events: 1}, discoveries: 1,
		},
		{
			name: "start and callback with a made-up code",
			prepare: func(t *testing.T, w *oidcWorld, c *testutil.Contract) func(t *testing.T, i int) {
				t.Helper()
				w.corp(t)

				return failedCallbacks(c, "intent=signin", "not_verified", madeUpCode)
			},
			outcome: "invalid_credentials",
			first:   floodTraces{events: 1, marks: 1, logs: 1}, next: floodTraces{events: 1, logs: 1}, discoveries: 1,
		},
		{
			name: "start and callback of an invite with a made-up code",
			prepare: func(t *testing.T, w *oidcWorld, c *testutil.Contract) func(t *testing.T, i int) {
				t.Helper()
				w.corp(t)
				link := invite(t, w.admin, memberEmail)

				return failedCallbacks(c, openInvite(t, c, link), "not_verified", madeUpCode)
			},
			outcome: "invalid_credentials", first: floodTraces{logs: 1}, next: floodTraces{logs: 1}, discoveries: 1,
		},
		{
			name: "start at an unknown provider",
			prepare: func(_ *testing.T, _ *oidcWorld, c *testutil.Contract) func(t *testing.T, i int) {
				return func(t *testing.T, i int) {
					t.Helper()
					requireStartRefused(t, c.Get(fmt.Sprintf("/auth/oidc/made-up-%d/start?intent=signin", i)),
						"/sign-in?error=provider_not_found")
				}
			},
		},
		{
			name:    "callback of an unknown provider",
			prepare: forgedCallbacks(func(i int) string { return fmt.Sprintf("made-up-%d", i) }),
			outcome: "refused",
		},
		{
			name:    "callback with a made-up state",
			prepare: forgedCallbacks(func(int) string { return corpSlug }),
			outcome: "refused",
		},
	}
}

// forgedCallbacks prepares attempts that reach the callback of the provider slug names for the i-th time without a
// start: the client makes up the state and the cookie that must match it.
func forgedCallbacks(
	slug func(i int) string,
) func(t *testing.T, w *oidcWorld, c *testutil.Contract) func(t *testing.T, i int) {
	return func(t *testing.T, w *oidcWorld, c *testutil.Contract) func(t *testing.T, i int) {
		t.Helper()
		w.corp(t)

		return func(t *testing.T, i int) {
			t.Helper()

			state := uuid.NewV4().String()
			query := url.Values{"code": {"made-up-code"}, "state": {state}}

			req := c.NewRequest(http.MethodGet, "/auth/oidc/"+slug(i)+"/callback?"+query.Encode(), nil)
			req.AddCookie(&http.Cookie{Name: flowCookieName, Value: state})

			requireRedirect(t, c.Do(req), "/sign-in?error=flow_gone")
		}
	}
}

// Anybody can repeat these requests without an account. Each is counted, but neither the database nor the log may grow
// with their number, and a provider that is down must not be asked by each of them.
func TestRepeatedAnonymousFailuresGrowNeitherTheDatabaseNorTheLog(t *testing.T) {
	t.Parallel()

	const attempts = 40

	for _, flood := range floods() {
		t.Run(flood.name, func(t *testing.T) {
			t.Parallel()

			w := newOIDCWorld(t)
			attempt := flood.prepare(t, w, w.browser(t))
			before, asked := w.traces(t), w.fake.Requests(fakeoidc.DiscoveryEndpoint)

			for i := range attempts {
				attempt(t, i)
			}

			if got := w.traces(t).since(before); got != flood.first {
				t.Errorf("%d attempts left %+v, want %+v", attempts, got, flood.first)
			}

			if got := w.fake.Requests(fakeoidc.DiscoveryEndpoint) - asked; got != flood.discoveries {
				t.Errorf("%d attempts requested discovery %d times, want %d", attempts, got, flood.discoveries)
			}

			if flood.outcome != "" {
				if got := signInCountOf(t, w.h, "oidc", flood.outcome); got != attempts {
					t.Errorf("auth_sign_in_total{oidc,%s} = %v, want %d", flood.outcome, got, attempts)
				}
			}

			// The next period records and logs the failure again.
			w.clock.Advance(15 * time.Minute)

			before = w.traces(t)

			for i := range attempts {
				attempt(t, attempts+i)
			}

			if got := w.traces(t).since(before); got != flood.next {
				t.Errorf("%d attempts in the next period left %+v, want %+v", attempts, got, flood.next)
			}
		})
	}
}

// Whoever repeats starts at a provider that is down keeps its failure in memory; an administrator who tries it out,
// signed in, must still learn at once that it is back.
func TestAnAdministratorGetsAFreshAnswerFromAProviderThatWasDown(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	anonymous := w.browser(t)

	w.fake.FailNext(fakeoidc.DiscoveryEndpoint, 3)

	for range 2 {
		requireStartRefused(t, anonymous.Get(corpPath+"/start?intent=signin"), "/sign-in?error=provider_unavailable")
	}

	resp := w.admin.Get(corpPath + "/start?intent=link")
	if location := resp.Header.Get("Location"); !strings.HasPrefix(location, w.fake.Issuer()) {
		t.Errorf("redirected to %q, want the provider", location)
	}
}

// A slug that no provider can have, such as one with a byte that the database does not store, names no provider: it is
// answered like any unknown one, and whoever asks for it again and again fills no log.
func TestASlugThatCannotBeStoredNamesNoProvider(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	logged := len(w.h.logs.Entries())

	for _, slug := range []string{"%00", "%FF", "a%00b", "Corp", strings.Repeat("a", 41)} {
		start := w.h.get(t, "/auth/oidc/"+slug+"/start?intent=signin")
		if got := start.Header().Get("Location"); got != "/sign-in?error=provider_not_found" {
			t.Errorf("start at %q: %d to %q, want provider_not_found", slug, start.Code, got)
		}

		// The client makes up both the state and the cookie that carries it.
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
			"/auth/oidc/"+slug+"/callback?state=abc", http.NoBody)
		req.AddCookie(&http.Cookie{Name: flowCookieName, Value: "abc"})

		back := w.h.serve(req)
		if got := back.Header().Get("Location"); got != "/sign-in?error=flow_gone" {
			t.Errorf("callback at %q: %d to %q, want flow_gone", slug, back.Code, got)
		}
	}

	// The same bytes in the other parameters of a callback are refused as quietly.
	for _, query := range []string{"state=%00", "state=%FF", "state=abc&code=%00", "state=abc&error=%FF"} {
		back := w.h.get(t, corpPath+"/callback?"+query)
		if got := back.Header().Get("Location"); got != "/sign-in?error=flow_gone" {
			t.Errorf("callback with %s: %d to %q, want flow_gone", query, back.Code, got)
		}
	}

	if entries := w.h.logs.Entries()[logged:]; len(entries) != 0 {
		t.Errorf("logged %v, want nothing", entries)
	}
}

// failuresLogged returns the provider and error class of every failure of a provider that h logged, at any level but
// debug.
func failuresLogged(h harness) []string {
	var failures []string

	for _, entry := range h.logs.Entries() {
		if entry["msg"] == "identity provider failed" && entry["level"] != "DEBUG" {
			failures = append(failures, fmt.Sprintf("%v %v", entry["provider"], entry["error_class"]))
		}
	}

	return failures
}

// The limit on the log entries is one per provider and kind of failure: a provider that fails hides no other.
func TestEachProviderHasItsOwnAllowanceOfLogEntries(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	anonymous := w.browser(t)

	// Two providers without a client secret, which fail in the same way.
	for _, slug := range []string{corpSlug, "second"} {
		write := w.corpWrite()
		write["slug"] = slug
		delete(write, "client_secret")
		wantStatus(t, w.admin.JSON(http.MethodPost, providersPath, write), http.StatusCreated)

		for range 2 {
			requireStartRefused(t, anonymous.Get("/auth/oidc/"+slug+"/start?intent=signin"),
				"/sign-in?error=provider_unavailable")
		}
	}

	want := []string{"corp client_secret_missing", "second client_secret_missing"}
	if got := failuresLogged(w.h); !slices.Equal(got, want) {
		t.Errorf("logged %v, want %v", got, want)
	}
}

// A start that its client gives up while it waits for the provider says nothing about the provider: it is counted as
// not completed and leaves the allowance of log entries to the failure that somebody waits for.
func TestAStartThatItsClientGaveUpHidesNoFailure(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	w.fake.Delay(fakeoidc.DiscoveryEndpoint, 200*time.Millisecond)
	// Enough for the attempts of both starts.
	w.fake.FailNext(fakeoidc.DiscoveryEndpoint, 6)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go func() {
		for w.fake.Requests(fakeoidc.DiscoveryEndpoint) == 0 && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}

		cancel()
	}()

	w.h.serve(httptest.NewRequestWithContext(ctx, http.MethodGet, corpPath+"/start?intent=signin", http.NoBody))

	if got := failuresLogged(w.h); len(got) != 0 {
		t.Errorf("after the abandoned start, logged %v, want nothing", got)
	}

	if got := signInCountOf(t, w.h, "oidc", "error"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,error} = %v, want 1", got)
	}

	requireStartRefused(t, w.browser(t).Get(corpPath+"/start?intent=signin"), "/sign-in?error=provider_unavailable")

	if got, want := failuresLogged(w.h), []string{"corp provider_unavailable"}; !slices.Equal(got, want) {
		t.Errorf("logged %v, want %v", got, want)
	}

	if got := signInCountOf(t, w.h, "oidc", "provider_unavailable"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,provider_unavailable} = %v, want 1", got)
	}
}

// A callback that fails because of the service is an error in the log, and holds nothing of the callback.
func TestAnUnexpectedFailureOfACallbackIsLogged(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	browser := w.browser(t)
	code, state := w.authorize(t, browser, "intent=signin")
	w.exec(t, "ALTER TABLE external_identities RENAME TO moved_away")

	requireRedirect(t, callback(browser, code, state), "/sign-in?error=internal_error")

	var errorsLogged []string

	for _, entry := range w.h.logs.Entries() {
		if entry["level"] == "ERROR" {
			errorsLogged = append(errorsLogged, fmt.Sprint(entry["msg"]))
		}
	}

	if want := []string{"sign-in at a provider failed"}; !slices.Equal(errorsLogged, want) {
		t.Errorf("errors logged = %v, want %v", errorsLogged, want)
	}

	for _, value := range []string{code, state} {
		if w.h.logs.Contains(value) {
			t.Errorf("the logs hold the callback's %q", value)
		}
	}

	if got := signInCountOf(t, w.h, "oidc", "error"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,error} = %v, want 1", got)
	}
}

// A callback that its client gives up while the code is being exchanged is not completed: it counts as an error, not
// against the provider, which the callback goes on waiting for.
func TestACallbackThatItsClientGaveUpCountsAsAnError(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	code, state := w.authorize(t, w.browser(t), "intent=signin")
	w.fake.Delay(fakeoidc.TokenEndpoint, 200*time.Millisecond)
	// Enough for every attempt of the exchange.
	w.fake.FailNext(fakeoidc.TokenEndpoint, 3)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go func() {
		for w.fake.Requests(fakeoidc.TokenEndpoint) == 0 && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}

		cancel()
	}()

	target := corpPath + "/callback?" + url.Values{"code": {code}, "state": {state}}.Encode()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	req.AddCookie(&http.Cookie{Name: flowCookieName, Value: state})
	w.h.serve(req)

	if got := signInCountOf(t, w.h, "oidc", "error"); got != 1 {
		t.Errorf("auth_sign_in_total{oidc,error} = %v, want 1", got)
	}

	if got := signInCountOf(t, w.h, "oidc", "provider_unavailable"); got != 0 {
		t.Errorf("auth_sign_in_total{oidc,provider_unavailable} = %v, want 0", got)
	}
}

// A HEAD that is refused is told every method its path takes.
func TestARefusedHeadNamesTheMethodsOfItsPath(t *testing.T) {
	t.Parallel()

	h := newOIDCWorld(t).h

	for path, allow := range map[string]string{
		"/api/v1/version":        "GET",
		"/api/v1/me":             "GET, PATCH",
		"/api/v1/admin/settings": "GET, PUT",
		"/api/v1/admin/invites":  "",
	} {
		rec := h.serve(httptest.NewRequestWithContext(t.Context(), http.MethodHead, path, http.NoBody))

		// A path without a GET takes no HEAD either, and is not found.
		want := http.StatusMethodNotAllowed
		if allow == "" {
			want = http.StatusNotFound
		}

		if rec.Code != want || rec.Header().Get("Allow") != allow {
			t.Errorf("HEAD %s = %d, Allow %q; want %d, %q", path, rec.Code, rec.Header().Get("Allow"), want, allow)
		}
	}
}

// HEAD runs no operation, though the router takes it for GET: it starts and consumes nothing, and is no failure.
func TestHeadRunsNoOperation(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	browser := w.browser(t)
	code, state := w.authorize(t, browser, "intent=signin")
	before := w.traces(t)

	for _, target := range []string{
		"/api/v1/version",
		"/healthz/live",
		corpPath + "/start?intent=signin",
		corpPath + "/callback?" + url.Values{"code": {code}, "state": {state}}.Encode(),
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodHead, target, http.NoBody)
		req.AddCookie(&http.Cookie{Name: flowCookieName, Value: state})

		rec := w.h.serve(req)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
			t.Errorf("HEAD %s = %d, Allow %q, want 405 allowing GET", req.URL.Path, rec.Code, rec.Header().Get("Allow"))
		}

		if len(rec.Result().Cookies()) != 0 || rec.Header().Get("Location") != "" {
			t.Errorf("HEAD %s set a cookie or redirected: %v", req.URL.Path, rec.Header())
		}
	}

	if got := w.traces(t).since(before); got != (floodTraces{}) {
		t.Errorf("HEAD left %+v, want nothing", got)
	}

	// The sign-in is still there to be finished.
	requireRedirect(t, callback(browser, code, state), "/sign-in?error=sign_in_refused")
}
