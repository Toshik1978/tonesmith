package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestPanicsAfterTheResponseStartedAbortIt(t *testing.T) {
	t.Parallel()

	logs := testutil.NewLogCapture(t)
	handler := recoverPanics(logs.Logger())(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"partial":`))

		panic("half-way failure")
	}))

	rec := httptest.NewRecorder()

	defer func() {
		if recovered := recover(); recovered != http.ErrAbortHandler { //nolint:errorlint // the exact sentinel
			t.Errorf("recovered %v, want http.ErrAbortHandler so the server aborts the response", recovered)
		}

		if got := rec.Body.String(); got != `{"partial":` {
			t.Errorf("body = %q, want the partial response with no problem appended", got)
		}

		if !logs.Contains("request panicked") {
			t.Errorf("the panic was not logged: %s", logs.String())
		}
	}()

	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))
}

// failingVersion is a version response that fails half-way through sending its body, as a streamed response
// does when its source breaks.
type failingVersion struct{}

func (failingVersion) VisitGetVersionResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/zip")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("PK-partial"))

	return errors.New("source broke mid-stream")
}

// streamingServer answers GetVersion with failingVersion.
type streamingServer struct{ gen.StrictServerInterface }

func (streamingServer) GetVersion(context.Context, gen.GetVersionRequestObject) (gen.GetVersionResponseObject, error) {
	return failingVersion{}, nil
}

func TestOperationErrorsAfterTheResponseStartedAbortIt(t *testing.T) {
	t.Parallel()

	logs := testutil.NewLogCapture(t, observability.WithCorrelation)
	operations := gen.NewStrictHandlerWithOptions(streamingServer{}, nil, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  requestErrorHandler,
		ResponseErrorHandlerFunc: operationErrorHandler(logs.Logger()),
	})
	handler := observability.Correlation(clock.NewFakeRandom())(recoverPanics(logs.Logger())(
		gen.HandlerWithOptions(operations, gen.StdHTTPServerOptions{BaseRouter: http.NewServeMux()}),
	))

	rec := httptest.NewRecorder()

	defer func() {
		if recovered := recover(); recovered != http.ErrAbortHandler { //nolint:errorlint // the exact sentinel
			t.Errorf("recovered %v, want http.ErrAbortHandler so the server aborts the response", recovered)
		}

		if got := rec.Body.String(); got != "PK-partial" {
			t.Errorf("body = %q, want the partial response with no problem appended", got)
		}

		for _, entry := range logs.Entries() {
			if entry["msg"] == "operation failed" {
				if entry["error"] != "source broke mid-stream" || entry["correlation_id"] == nil {
					t.Errorf("log entry = %v, want the error and the correlation ID", entry)
				}

				return
			}
		}

		t.Errorf("the failure was not logged: %s", logs.String())
	}()

	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/version",
		http.NoBody))
}

func TestPanicProblemsDropHeadersTheHandlerSet(t *testing.T) {
	t.Parallel()

	handler := securityHeaders(false)(recoverPanics(testutil.NewLogCapture(t).Logger())(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Set-Cookie", "session=abc")
			w.Header().Set("Content-Length", "999")
			w.Header().Set("Content-Disposition", "attachment")

			panic("before the response started")
		}),
	))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}

	for _, name := range []string{"Set-Cookie", "Content-Length", "Content-Disposition"} {
		if got := rec.Header().Get(name); got != "" {
			t.Errorf("%s = %q on the problem, want it dropped", name, got)
		}
	}

	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("the problem lost the security headers")
	}
}

func TestSecurityHeadersLetAnOperationChooseItsOwnCacheControl(t *testing.T) {
	t.Parallel()

	handler := securityHeaders(false)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "private, max-age=60")
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/version", http.NoBody))

	if got := rec.Header().Get("Cache-Control"); got != "private, max-age=60" {
		t.Errorf("Cache-Control = %q, want the operation's own value", got)
	}
}

func TestPanicProblemsOfTheAPIAreNotCacheable(t *testing.T) {
	t.Parallel()

	handler := securityHeaders(false)(recoverPanics(testutil.NewLogCapture(t).Logger())(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Cache-Control", "public, max-age=60")

			panic("before the response started")
		}),
	))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/version", http.NoBody))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}

	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store on the problem", got)
	}
}
