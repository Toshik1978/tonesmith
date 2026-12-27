package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// Every operation that checks or hashes a password passes this error on, so the one place that answers it covers them
// all. It is a state of the service that passes, not a failure to look into, so nothing is logged (001/FR-010).
func TestAPasswordThatGetsNoTurnIsAnswered503(t *testing.T) {
	t.Parallel()

	logs := testutil.NewLogCapture(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/sign-in", http.NoBody)

	operationErrorHandler(logs.Logger())(rec, req, fmt.Errorf("signing in: %w", auth.ErrBusy))

	var p gen.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("decoding %q: %v", rec.Body, err)
	}

	if rec.Code != http.StatusServiceUnavailable || string(p.Code) != codeBusy {
		t.Errorf("answer = %d %s, want 503 busy", rec.Code, rec.Body)
	}

	if got := rec.Header().Get("Retry-After"); got != "10" {
		t.Errorf("Retry-After = %q, want 10", got)
	}

	if got := logs.String(); got != "" {
		t.Errorf("logged %q, want nothing", got)
	}
}

// stillCounted is what signing in returns when an attempt that cause kept from being decided could not be taken back.
func stillCounted(cause error) error {
	return errors.Join(cause, fmt.Errorf("%w: the database is gone", auth.ErrAttemptStillCounted))
}

// An attempt that stayed counted is a failure of the service: the operator reads of it, whatever kept the attempt from
// being decided, also when the client is gone. The client of a busy service is told no more than before (001/FR-010).
func TestAnAttemptThatStayedCountedIsLogged(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		cause  error
		status int
		code   string
	}{
		"no turn":            {auth.ErrBusy, http.StatusServiceUnavailable, codeBusy},
		"the client is gone": {context.Canceled, http.StatusInternalServerError, codeInternalError},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			logs := testutil.NewLogCapture(t)
			rec := httptest.NewRecorder()
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/sign-in", http.NoBody)

			operationErrorHandler(logs.Logger())(rec, req, fmt.Errorf("signing in: %w", stillCounted(c.cause)))

			var p gen.Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatalf("decoding %q: %v", rec.Body, err)
			}

			if rec.Code != c.status || string(p.Code) != c.code {
				t.Errorf("answer = %d %s, want %d %s", rec.Code, rec.Body, c.status, c.code)
			}

			if got := logs.String(); !strings.Contains(got, `"level":"ERROR"`) ||
				!strings.Contains(got, "the database is gone") {
				t.Errorf("logged %q, want an error that names the database's", got)
			}
		})
	}
}

// A sign-in that was not decided is passed on, and counted as what kept it from being decided (001/FR-058).
func TestAnUndecidedSignInIsCounted(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		err     error
		outcome string
	}{
		"no turn":            {auth.ErrBusy, "busy"},
		"the client is gone": {context.Canceled, "error"},
		"another failure":    {errors.New("broken"), "error"},
		"still counted":      {stillCounted(auth.ErrBusy), "error"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			registry := prometheus.NewRegistry()

			metrics, err := observability.NewSignInMetrics(registry)
			if err != nil {
				t.Fatalf("NewSignInMetrics: %v", err)
			}

			api := &signInAPI{signIns: metrics}
			if _, err = api.signInRefusal(t.Context(), fmt.Errorf("signing in: %w", c.err)); !errors.Is(err, c.err) {
				t.Errorf("signInRefusal = %v, want %v passed on", err, c.err)
			}

			families, err := registry.Gather()
			if err != nil {
				t.Fatalf("Gather: %v", err)
			}

			counted := map[string]float64{}

			for _, metric := range families[0].GetMetric() {
				if value := metric.GetCounter().GetValue(); value > 0 {
					counted[metric.GetLabel()[1].GetValue()] = value
				}
			}

			if want := map[string]float64{c.outcome: 1}; !maps.Equal(counted, want) {
				t.Errorf("counted %v, want %v", counted, want)
			}
		})
	}
}

// A session that another request ended meanwhile is as signed out as the user asked, and the cookie goes too.
func TestSigningOutOfASessionThatJustEndedSucceeds(t *testing.T) {
	w := newSessionWorld(t)
	api := &signInAPI{sessions: w.sessions, cookie: auth.NewSessionCookie(false)}
	ctx := context.WithValue(t.Context(), principalKey{}, principal{Session: auth.Session{ID: uuid.NewV7()}})

	response, err := api.SignOut(ctx, gen.SignOutRequestObject{})
	if err != nil {
		t.Fatalf("SignOut: %v", err)
	}

	rec := httptest.NewRecorder()
	if err = response.VisitSignOutResponse(rec); err != nil {
		t.Fatalf("VisitSignOutResponse: %v", err)
	}

	if cookies := rec.Result().Cookies(); rec.Code != http.StatusNoContent || len(cookies) != 1 ||
		cookies[0].MaxAge >= 0 {
		t.Errorf("answer = %d with cookies %v, want 204 removing the cookie", rec.Code, cookies)
	}
}
