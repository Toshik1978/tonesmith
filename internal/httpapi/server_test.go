package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"go.uber.org/mock/gomock"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/export"
	"github.com/Toshik1978/tonesmith/internal/httpapi"
	"github.com/Toshik1978/tonesmith/internal/httpapi/httpapimock"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	publicURL    = "https://tonesmith.example.com"
	publicOrigin = "https://tonesmith.example.com"
	// publicHost is the host of publicURL, the one host the handler answers.
	publicHost  = "tonesmith.example.com"
	problemType = "application/problem+json"
)

// readinessFunc adapts a function to [httpapi.ReadinessChecker].
type readinessFunc func(ctx context.Context) error

func (f readinessFunc) Ready(ctx context.Context) error { return f(ctx) }

// alwaysReady is a readiness checker that never fails.
func alwaysReady() readinessFunc {
	return readinessFunc(func(context.Context) error { return nil })
}

// harness is the real public handler together with what a test inspects: its metrics and its log output.
type harness struct {
	t       testing.TB
	handler http.Handler
	metrics *observability.Metrics
	logs    *testutil.LogCapture
}

// newHarness builds the public handler from options a test may adjust before the handler is created.
func newHarness(t *testing.T, adjust func(opts *httpapi.Options)) harness {
	t.Helper()

	logs := testutil.NewLogCapture(t, observability.WithCorrelation)
	fakeClock := clock.NewFakeClock(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	metrics := observability.NewMetrics(fakeClock)

	signInMetrics, err := observability.NewSignInMetrics(metrics.Registry())
	if err != nil {
		t.Fatalf("NewSignInMetrics: %v", err)
	}

	opts := httpapi.Options{
		PublicURL: publicURL,
		Logger:    logs.Logger(),
		Random:    clock.NewFakeRandom(),
		Metrics:   metrics,
		Readiness: alwaysReady(),
		Build:     buildinfo.Info{Version: "1.2.3", Commit: "abc123", BuildTime: "2026-12-01T08:30:00Z"},
		Sessions:  auth.NewSessions(auth.SessionsConfig{}),
		Users:     accounts.NewUsers(nil, nil),

		Clock:          fakeClock,
		PasswordSignIn: &auth.PasswordSignIn{},
		Links:          accounts.NewLinks(accounts.LinksConfig{}),
		UserAdmin:      accounts.NewUserAdmin(accounts.UserAdminConfig{}),
		SecurityEvents: &securitylog.Reader{},
		SignInMetrics:  signInMetrics,
		Authenticators: &auth.Authenticators{},

		Account:         &auth.Account{},
		AccountDeletion: &accounts.AccountDeletion{},
		Export:          &export.Builder{},
		Settings:        &settings.Service{},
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
	}

	if adjust != nil {
		adjust(&opts)
	}

	handler, err := httpapi.NewHandler(opts)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	public, err := url.Parse(opts.PublicURL)
	if err != nil {
		t.Fatalf("parsing the public URL: %v", err)
	}

	return harness{t: t, handler: atPublicHost(handler, public.Host), metrics: metrics, logs: logs}
}

// atPublicHost serves next with the requests that httptest.NewRequest builds, whose Host is that function's default
// "example.com", sent to host instead, as a browser at the public URL sends them: the handler answers only the host of
// the public URL. A request that a test sends to another host keeps it.
func atPublicHost(next http.Handler, host string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "example.com" {
			r.Host = host
		}

		next.ServeHTTP(w, r)
	})
}

// serve sends req through the handler and returns the recorded response, which the leak audit checks too.
func (h harness) serve(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)

	resp := rec.Result()
	resp.Request = req
	testutil.RecordResponse(h.t, resp)

	return rec
}

// get sends a GET request for target.
func (h harness) get(t *testing.T, target string) *httptest.ResponseRecorder {
	t.Helper()

	return h.serve(httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody))
}

// sameOriginJSON builds a state-changing request that passes the CSRF rule: same-origin and JSON.
func sameOriginJSON(t *testing.T, method, target, body string) *http.Request {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "application/json")

	return req
}

// problem is a decoded application/problem+json body.
type problem struct {
	Type          string `json:"type"`
	Title         string `json:"title"`
	Status        int    `json:"status"`
	Detail        string `json:"detail"`
	Code          string `json:"code"`
	CorrelationID string `json:"correlation_id"`
	SongID        string `json:"song_id"`
	Errors        []struct {
		Field   string `json:"field"`
		Message string `json:"message"`
	} `json:"errors"`
}

// decodeProblem checks that rec is a problem response with the given status and code, carrying the correlation ID
// that the response header reports, and returns it.
func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) problem {
	t.Helper()

	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %q", rec.Code, status, rec.Body.String())
	}

	if got := rec.Header().Get("Content-Type"); got != problemType {
		t.Fatalf("Content-Type = %q, want %q", got, problemType)
	}

	var p problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("decoding the problem %q: %v", rec.Body.String(), err)
	}

	if p.Status != status || p.Code != code {
		t.Errorf("problem status/code = %d/%q, want %d/%q", p.Status, p.Code, status, code)
	}

	if p.Type == "" || p.Title == "" {
		t.Errorf("problem type/title = %q/%q, want both set", p.Type, p.Title)
	}

	if header := rec.Header().Get(observability.CorrelationHeader); p.CorrelationID == "" ||
		p.CorrelationID != header {
		t.Errorf("problem correlation_id = %q, want the response header %q", p.CorrelationID, header)
	}

	return p
}

func TestNewHandlerRejectsIncompleteOptions(t *testing.T) {
	t.Parallel()

	valid := httpapi.Options{
		PublicURL: publicURL,
		Logger:    testutil.NewLogCapture(t).Logger(),
		Random:    clock.NewFakeRandom(),
		Metrics:   observability.NewMetrics(clock.RealClock{}),
		Readiness: alwaysReady(),
		Sessions:  auth.NewSessions(auth.SessionsConfig{}),
		Users:     accounts.NewUsers(nil, nil),

		Clock:          clock.RealClock{},
		PasswordSignIn: &auth.PasswordSignIn{},
		Links:          accounts.NewLinks(accounts.LinksConfig{}),
		UserAdmin:      accounts.NewUserAdmin(accounts.UserAdminConfig{}),
		SecurityEvents: &securitylog.Reader{},
		SignInMetrics:  &observability.SignInMetrics{},
		Authenticators: &auth.Authenticators{},

		Account:         &auth.Account{},
		AccountDeletion: &accounts.AccountDeletion{},
		Export:          &export.Builder{},
		Settings:        &settings.Service{},
		Passkeys:        &passkey.Passkeys{},
		Providers:       &oidc.Providers{},
		Flows:           &oidc.Flows{},
	}

	tests := map[string]func(opts *httpapi.Options){
		"no logger":                      func(opts *httpapi.Options) { opts.Logger = nil },
		"no random source":               func(opts *httpapi.Options) { opts.Random = nil },
		"no metrics":                     func(opts *httpapi.Options) { opts.Metrics = nil },
		"no readiness checker":           func(opts *httpapi.Options) { opts.Readiness = nil },
		"no session service":             func(opts *httpapi.Options) { opts.Sessions = nil },
		"no user service":                func(opts *httpapi.Options) { opts.Users = nil },
		"no clock":                       func(opts *httpapi.Options) { opts.Clock = nil },
		"no sign-in service":             func(opts *httpapi.Options) { opts.PasswordSignIn = nil },
		"no link service":                func(opts *httpapi.Options) { opts.Links = nil },
		"no user administration service": func(opts *httpapi.Options) { opts.UserAdmin = nil },
		"no security event reader":       func(opts *httpapi.Options) { opts.SecurityEvents = nil },
		"no sign-in metrics":             func(opts *httpapi.Options) { opts.SignInMetrics = nil },
		"no account service":             func(opts *httpapi.Options) { opts.Account = nil },
		"no account deletion service":    func(opts *httpapi.Options) { opts.AccountDeletion = nil },
		"no export builder":              func(opts *httpapi.Options) { opts.Export = nil },
		"no settings service":            func(opts *httpapi.Options) { opts.Settings = nil },
		"no authenticator service":       func(opts *httpapi.Options) { opts.Authenticators = nil },
		"no passkey service":             func(opts *httpapi.Options) { opts.Passkeys = nil },
		"no identity provider service":   func(opts *httpapi.Options) { opts.Providers = nil },
		"no linked sign-in service":      func(opts *httpapi.Options) { opts.Flows = nil },
		"no library service":             func(opts *httpapi.Options) { opts.Libraries = nil },
		"empty public URL":               func(opts *httpapi.Options) { opts.PublicURL = "" },
		"relative public URL":            func(opts *httpapi.Options) { opts.PublicURL = "/tonesmith" },
		"non-HTTP public URL":            func(opts *httpapi.Options) { opts.PublicURL = "ftp://tonesmith.example.com" },
	}

	for name, breakIt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			opts := valid
			breakIt(&opts)

			if _, err := httpapi.NewHandler(opts); err == nil {
				t.Fatal("NewHandler accepted incomplete options")
			}
		})
	}
}

func TestLivenessReportsAlive(t *testing.T) {
	t.Parallel()

	rec := newHarness(t, nil).get(t, "/healthz/live")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestReadinessReportsReadyWhenTheDatabaseIsReachable(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	h := newHarness(t, func(opts *httpapi.Options) { opts.Readiness = httpapi.NewDatabaseReadiness(pool) })

	if rec := h.get(t, "/healthz/ready"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestDatabaseReadinessFailsWhenTheDatabaseIsUnreachable(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	pool.Close()

	if err := httpapi.NewDatabaseReadiness(pool).Ready(t.Context()); err == nil {
		t.Fatal("Ready reported a closed pool as ready")
	}
}

func TestReadinessReportsNotReadyAndLogsTheReason(t *testing.T) {
	t.Parallel()

	checker := httpapimock.NewMockReadinessChecker(gomock.NewController(t))
	checker.EXPECT().Ready(gomock.Any()).Return(errors.New("database unreachable"))

	h := newHarness(t, func(opts *httpapi.Options) { opts.Readiness = checker })

	rec := h.get(t, "/healthz/ready")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}

	requireNotReadyProblem(t, rec, "database unreachable")

	for _, entry := range h.logs.Entries() {
		if entry["msg"] == "not ready" {
			if entry["error"] != "database unreachable" {
				t.Errorf("logged error = %v, want the checker's error", entry["error"])
			}

			if entry["correlation_id"] != rec.Header().Get(observability.CorrelationHeader) {
				t.Errorf("logged correlation_id = %v, want the request's", entry["correlation_id"])
			}

			return
		}
	}

	t.Fatalf("no \"not ready\" log entry in %s", h.logs.String())
}

// requireNotReadyProblem fails t unless rec is the problem not_ready, which says nothing of reason, why the service is
// not ready: the probe is public.
func requireNotReadyProblem(t *testing.T, rec *httptest.ResponseRecorder, reason string) {
	t.Helper()

	if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", got)
	}

	var problem struct {
		Code   string  `json:"code"`
		Detail *string `json:"detail"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil {
		t.Fatalf("decoding the answer %q: %v", rec.Body.String(), err)
	}

	if problem.Code != "not_ready" {
		t.Errorf("code = %q, want not_ready", problem.Code)
	}

	if problem.Detail != nil && strings.Contains(*problem.Detail, reason) {
		t.Errorf("detail = %q, which gives the reason away", *problem.Detail)
	}
}

// logMessages returns the messages of the log entries whose message is one of msgs, in the order they were logged.
func logMessages(h harness, msgs ...string) []string {
	var got []string

	for _, entry := range h.logs.Entries() {
		if msg, _ := entry["msg"].(string); slices.Contains(msgs, msg) {
			got = append(got, msg)
		}
	}

	return got
}

func TestReadinessIsLoggedOnlyWhenItChanges(t *testing.T) {
	t.Parallel()

	var failing atomic.Bool

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.Readiness = readinessFunc(func(context.Context) error {
			if failing.Load() {
				return errors.New("database unreachable")
			}

			return nil
		})
	})

	// Each step sets whether the checker fails, probes once and expects the status.
	steps := []struct {
		fails  bool
		status int
	}{
		{false, http.StatusOK},
		{true, http.StatusServiceUnavailable},
		{true, http.StatusServiceUnavailable},
		{true, http.StatusServiceUnavailable},
		{false, http.StatusOK},
		{false, http.StatusOK},
		{true, http.StatusServiceUnavailable},
	}

	for i, step := range steps {
		failing.Store(step.fails)

		if rec := h.get(t, "/healthz/ready"); rec.Code != step.status {
			t.Fatalf("probe %d: status = %d, want %d", i+1, rec.Code, step.status)
		}
	}

	got := logMessages(h, "not ready", "ready again")
	want := []string{"not ready", "ready again", "not ready"}

	if !slices.Equal(got, want) {
		t.Errorf("readiness log entries = %q, want %q\nlogs: %s", got, want, h.logs.String())
	}

	for _, entry := range h.logs.Entries() {
		if entry["msg"] == "ready again" && entry["level"] != "INFO" {
			t.Errorf("\"ready again\" level = %v, want INFO", entry["level"])
		}
	}
}

// Concurrent probes must not depend on timing: the checker holds every probe inside the check until all of them have
// arrived, so all 32 fail at the same moment on any machine.
func TestConcurrentFailingProbesLogOnce(t *testing.T) {
	t.Parallel()

	const probes = 32

	var (
		arrived atomic.Int32
		allIn   = make(chan struct{})
	)

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.Readiness = readinessFunc(func(ctx context.Context) error {
			if arrived.Add(1) == probes {
				close(allIn)
			}

			select {
			case <-allIn:
			case <-ctx.Done():
				return errors.New("the probes were not all inside the check")
			}

			return errors.New("database unreachable")
		})
	})

	start := make(chan struct{})

	var wg sync.WaitGroup

	for range probes {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz/ready", http.NoBody)
		rec := httptest.NewRecorder()

		wg.Go(func() {
			<-start
			h.handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("status = %d, want 503", rec.Code)
			}
		})
	}

	close(start)
	wg.Wait()

	if got := logMessages(h, "not ready"); len(got) != 1 {
		t.Errorf("%d \"not ready\" entries for %d concurrent failing probes, want 1\nlogs: %s",
			len(got), probes, h.logs.String())
	}
}

// A client that hangs up at once must not be able to report an outage: the check does not end with its request, so a
// healthy database, whose checker fails only when its context has ended, still passes.
func TestAProbeItsCallerGaveUpIsNotAnOutage(t *testing.T) {
	t.Parallel()

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.Readiness = readinessFunc(func(ctx context.Context) error { return ctx.Err() })
	})

	gone, cancel := context.WithCancel(t.Context())
	cancel()

	req := httptest.NewRequestWithContext(gone, http.MethodGet, "/healthz/ready", http.NoBody)
	if rec := h.serve(req); rec.Code != http.StatusOK {
		t.Fatalf("status of the abandoned probe = %d, want 200", rec.Code)
	}

	if rec := h.get(t, "/healthz/ready"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	if got := logMessages(h, "not ready", "ready again"); len(got) != 0 {
		t.Errorf("an abandoned probe left the log entries %q\nlogs: %s", got, h.logs.String())
	}
}

// A prober that gives up before the check's own limit, as Kubernetes does after one second unless told otherwise, must
// not hide a database that hangs: the check runs on, into its limit, and the outage is logged. The limit is a constant
// of the package, so these tests wait for it; they assert no duration, only what the log holds afterwards.
func TestAHangingCheckIsLoggedWhenTheProberGivesUpFirst(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		// beforeRequest is whether the caller's context ends before the request, or from inside the running check.
		beforeRequest bool
	}{
		"the caller is gone before the request is served": {beforeRequest: true},
		"the caller hangs up while the check runs":        {beforeRequest: false},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			caller, hangUp := context.WithCancel(t.Context())
			t.Cleanup(hangUp)

			h := newHarness(t, func(opts *httpapi.Options) {
				opts.Readiness = readinessFunc(func(ctx context.Context) error {
					if !tt.beforeRequest {
						hangUp()
					}

					<-ctx.Done() // a database that never answers: only the check's own limit ends this

					return ctx.Err()
				})
			})

			if tt.beforeRequest {
				hangUp()
			}

			rec := h.serve(httptest.NewRequestWithContext(caller, http.MethodGet, "/healthz/ready", http.NoBody))
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("status = %d, want 503", rec.Code)
			}

			var reasons []any

			for _, entry := range h.logs.Entries() {
				if entry["msg"] == "not ready" {
					reasons = append(reasons, entry["error"])
				}
			}

			if len(reasons) != 1 || reasons[0] != context.DeadlineExceeded.Error() {
				t.Errorf("\"not ready\" entries carry the reasons %v, want exactly one, %q\nlogs: %s",
					reasons, context.DeadlineExceeded, h.logs.String())
			}
		})
	}
}

func TestReadinessCheckIsBoundedInTime(t *testing.T) {
	t.Parallel()

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.Readiness = readinessFunc(func(ctx context.Context) error {
			deadline, ok := ctx.Deadline()
			if !ok {
				return errors.New("readiness check has no deadline")
			}

			if time.Until(deadline) > 2*time.Second {
				return errors.New("readiness check deadline is later than two seconds")
			}

			return nil
		})
	})

	if rec := h.get(t, "/healthz/ready"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (the checker saw no deadline)", rec.Code)
	}
}

func TestVersionReportsTheBuild(t *testing.T) {
	t.Parallel()

	rec := newHarness(t, nil).get(t, "/api/v1/version")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding %q: %v", rec.Body.String(), err)
	}

	want := map[string]string{"version": "1.2.3", "commit": "abc123", "built_at": "2026-12-01T08:30:00Z"}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s = %q, want %q", key, got[key], value)
		}
	}
}

func TestVersionReportsTheZeroTimeForAnUnknownBuildTime(t *testing.T) {
	t.Parallel()

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.Build = buildinfo.Info{Version: "dev", Commit: "unknown", BuildTime: "unknown"}
	})

	var got map[string]string
	if err := json.Unmarshal(h.get(t, "/api/v1/version").Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding: %v", err)
	}

	if got["built_at"] != "0001-01-01T00:00:00Z" {
		t.Errorf("built_at = %q, want the zero time", got["built_at"])
	}
}

func TestIncomingCorrelationIDAppearsInProblems(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, unknownPath, http.NoBody)
	req.Header.Set(observability.CorrelationHeader, "trace-42")

	p := decodeProblem(t, newHarness(t, nil).serve(req), http.StatusNotFound, "not_found")
	if p.CorrelationID != "trace-42" {
		t.Errorf("correlation_id = %q, want the incoming trace-42", p.CorrelationID)
	}
}

func TestUnknownAPIPathsReturnNotFoundProblems(t *testing.T) {
	t.Parallel()

	decodeProblem(t, newHarness(t, nil).get(t, "/api/v1/no-such-thing"), http.StatusNotFound, "not_found")
}

func TestPanicsReturnAnInternalErrorProblemWithoutDetails(t *testing.T) {
	t.Parallel()

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.Readiness = readinessFunc(func(context.Context) error { panic("secret internal state") })
	})

	rec := h.get(t, "/healthz/ready")
	p := decodeProblem(t, rec, http.StatusInternalServerError, "internal_error")

	if strings.Contains(rec.Body.String(), "secret internal state") || p.Detail != "" {
		t.Errorf("the problem leaks the panic: %q", rec.Body.String())
	}

	for _, entry := range h.logs.Entries() {
		if entry["msg"] == "request panicked" {
			if entry["correlation_id"] != p.CorrelationID {
				t.Errorf("logged correlation_id = %v, want %q", entry["correlation_id"], p.CorrelationID)
			}

			if entry["panic"] != "secret internal state" {
				t.Errorf("logged panic = %v, want the panic value", entry["panic"])
			}

			return
		}
	}

	t.Fatalf("no \"request panicked\" log entry in %s", h.logs.String())
}

func TestAbortHandlerPanicsAreNotTurnedIntoProblems(t *testing.T) {
	t.Parallel()

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.Readiness = readinessFunc(func(context.Context) error { panic(http.ErrAbortHandler) })
	})

	defer func() {
		if recovered := recover(); recovered != http.ErrAbortHandler { //nolint:errorlint // the exact sentinel
			t.Errorf("recovered %v, want http.ErrAbortHandler to propagate to the server", recovered)
		}
	}()

	h.get(t, "/healthz/ready")
	t.Fatal("the abort panic was swallowed")
}

// requestCount returns the http_requests_total value for the exact labels, or 0 when the series is absent.
func requestCount(t *testing.T, g prometheus.Gatherer, route, method, status string) float64 {
	t.Helper()

	for _, metric := range requestSeries(t, g) {
		got := map[string]string{}
		for _, label := range metric.GetLabel() {
			got[label.GetName()] = label.GetValue()
		}

		if got["route"] == route && got["method"] == method && got["status"] == status {
			return metric.GetCounter().GetValue()
		}
	}

	return 0
}

// requestSeries returns every http_requests_total series.
func requestSeries(t *testing.T, g prometheus.Gatherer) []*dto.Metric {
	t.Helper()

	families, err := g.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}

	for _, family := range families {
		if family.GetName() == "http_requests_total" {
			return family.GetMetric()
		}
	}

	return nil
}

func TestPublicHandlerDoesNotServeMetrics(t *testing.T) {
	t.Parallel()

	rec := newHarness(t, nil).get(t, "/metrics")

	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /metrics status = %d, want 404", rec.Code)
	}

	if body, _ := io.ReadAll(rec.Body); strings.Contains(string(body), "http_requests_total") {
		t.Error("the public handler serves metrics")
	}
}

func TestMetricsAreLabelledByRoutePattern(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)

	h.get(t, "/api/v1/tabs/planted-title")
	h.get(t, "/api/v1/version")
	h.get(t, "/healthz/live")

	registry := h.metrics.Registry()

	for _, tc := range []struct{ route, method, status string }{
		{"/api/", "GET", "404"},
		{"/api/v1/version", "GET", "200"},
		{"/healthz/live", "GET", "200"},
	} {
		if got := requestCount(t, registry, tc.route, tc.method, tc.status); got != 1 {
			t.Errorf("http_requests_total{route=%q,method=%q,status=%q} = %v, want 1",
				tc.route, tc.method, tc.status, got)
		}
	}

	for _, metric := range requestSeries(t, registry) {
		for _, label := range metric.GetLabel() {
			if strings.Contains(label.GetValue(), "planted-title") {
				t.Errorf("label %s=%q carries a raw path", label.GetName(), label.GetValue())
			}
		}
	}
}

func TestRefusedAndPanickedRequestsAreCounted(t *testing.T) {
	t.Parallel()

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.Readiness = readinessFunc(func(context.Context) error { panic("boom") })
	})

	cross := httptest.NewRequestWithContext(t.Context(), http.MethodPost, unknownPath, http.NoBody)
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	h.serve(cross)
	h.get(t, "/healthz/ready")

	registry := h.metrics.Registry()

	if got := requestCount(t, registry, observability.UnmatchedRoute, "POST", "403"); got != 1 {
		t.Errorf("refused cross-site request counted %v times, want 1", got)
	}

	if got := requestCount(t, registry, "/healthz/ready", "GET", "500"); got != 1 {
		t.Errorf("panicked request counted %v times, want 1", got)
	}
}
