package observability_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// fakeRandomID is what the middleware generates from the first read of a fresh clock.FakeRandom.
const fakeRandomID = "000102030405060708090a0b0c0d0e0f"

// serve runs one request through the Correlation middleware and returns the response plus the ID the handler saw.
func serve(t *testing.T, random clock.Random, header string, set bool) (*httptest.ResponseRecorder, string) {
	t.Helper()

	var seen string

	handler := observability.Correlation(random)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = observability.CorrelationID(r.Context())
	}))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
	if set {
		req.Header.Set(observability.CorrelationHeader, header)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec, seen
}

func TestCorrelationAcceptsValidIncomingID(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"abc123", "7f3e2c1a-9b8d-4e6f-a5c4-0123456789ab", "req_1.2-3", strings.Repeat("a", observability.MaxCorrelationIDLength)} {
		rec, seen := serve(t, clock.NewFakeRandom(), id, true)

		if seen != id {
			t.Errorf("context ID = %q, want %q", seen, id)
		}

		if got := rec.Header().Get(observability.CorrelationHeader); got != id {
			t.Errorf("response header = %q, want %q", got, id)
		}
	}
}

func TestCorrelationGeneratesWhenMissing(t *testing.T) {
	t.Parallel()

	rec, seen := serve(t, clock.NewFakeRandom(), "", false)

	if seen != fakeRandomID {
		t.Errorf("context ID = %q, want %q", seen, fakeRandomID)
	}

	if got := rec.Header().Get(observability.CorrelationHeader); got != fakeRandomID {
		t.Errorf("response header = %q, want %q", got, fakeRandomID)
	}
}

func TestCorrelationReplacesInvalidIncomingID(t *testing.T) {
	t.Parallel()

	invalid := map[string]string{
		"empty":         "",
		"too long":      strings.Repeat("a", observability.MaxCorrelationIDLength+1),
		"space":         "abc def",
		"markup":        "<script>alert(1)</script>",
		"quote":         `abc"def`,
		"newline":       "abc\ndef",
		"non ascii":     "idé",
		"percent":       "abc%0d%0adef",
		"leading space": " abc",
	}

	for name, id := range invalid {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rec, seen := serve(t, clock.NewFakeRandom(), id, true)

			if seen != fakeRandomID {
				t.Errorf("context ID = %q, want a generated %q", seen, fakeRandomID)
			}

			if got := rec.Header().Get(observability.CorrelationHeader); got != fakeRandomID {
				t.Errorf("response header = %q, want a generated %q", got, fakeRandomID)
			}
		})
	}
}

func TestCorrelationGeneratesDistinctIDs(t *testing.T) {
	t.Parallel()

	random := clock.NewFakeRandom()
	_, first := serve(t, random, "", false)
	_, second := serve(t, random, "", false)

	if first == second {
		t.Errorf("two requests got the same ID %q", first)
	}
}

func TestCorrelationSurvivesRandomFailure(t *testing.T) {
	t.Parallel()

	rec, seen := serve(t, testutil.FailingRandom{}, "", false)

	if seen == "" || rec.Header().Get(observability.CorrelationHeader) != seen {
		t.Errorf(
			"context ID %q and header %q must be the same non-empty fallback",
			seen,
			rec.Header().Get(observability.CorrelationHeader),
		)
	}
}

func TestCorrelationIDRoundTrip(t *testing.T) {
	t.Parallel()

	if got := observability.CorrelationID(context.Background()); got != "" {
		t.Errorf("CorrelationID of a bare context = %q, want empty", got)
	}

	ctx := observability.WithCorrelationID(context.Background(), "task-42")
	if got := observability.CorrelationID(ctx); got != "task-42" {
		t.Errorf("CorrelationID = %q, want task-42", got)
	}
}

func TestWithCorrelationAddsIDToEveryEntry(t *testing.T) {
	t.Parallel()

	capture := testutil.NewLogCapture(t, observability.WithCorrelation)
	logger := capture.Logger().With("component", "test")

	ctx := observability.WithCorrelationID(context.Background(), "abc123")
	logger.InfoContext(ctx, "first")
	logger.ErrorContext(ctx, "second", "key", "value")
	logger.InfoContext(context.Background(), "no id")
	logger.Info("no context")

	entries := capture.Entries()
	if len(entries) != 4 {
		t.Fatalf("got %d entries, want 4", len(entries))
	}

	for _, entry := range entries[:2] {
		if entry["correlation_id"] != "abc123" {
			t.Errorf("entry %v: correlation_id = %v, want abc123", entry["msg"], entry["correlation_id"])
		}

		if entry["component"] != "test" {
			t.Errorf("entry %v lost its With attribute", entry["msg"])
		}
	}

	for _, entry := range entries[2:] {
		if _, ok := entry["correlation_id"]; ok {
			t.Errorf("entry %v has a correlation_id without one in the context", entry["msg"])
		}
	}
}

func TestMiddlewareIDAppearsInHandlerLogs(t *testing.T) {
	t.Parallel()

	capture := testutil.NewLogCapture(t, observability.WithCorrelation)

	handler := observability.Correlation(
		clock.NewFakeRandom(),
	)(
		http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			capture.Logger().InfoContext(r.Context(), "handled")
		}),
	)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
	req.Header.Set(observability.CorrelationHeader, "client-id-1")
	handler.ServeHTTP(httptest.NewRecorder(), req)

	entries := capture.Entries()
	if len(entries) != 1 || entries[0]["correlation_id"] != "client-id-1" {
		t.Errorf("entries = %v, want one entry with correlation_id client-id-1", entries)
	}
}

func TestInvalidIncomingIDNeverReachesLogsOrHeaders(t *testing.T) {
	t.Parallel()

	const attack = "evil<script>"

	capture := testutil.NewLogCapture(t, observability.WithCorrelation)

	handler := observability.Correlation(
		clock.NewFakeRandom(),
	)(
		http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			capture.Logger().InfoContext(r.Context(), "handled")
		}),
	)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
	req.Header.Set(observability.CorrelationHeader, attack)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if capture.Contains(attack) || strings.Contains(rec.Header().Get(observability.CorrelationHeader), attack) {
		t.Error("invalid incoming ID was echoed into logs or response headers")
	}
}

func TestNewCorrelationIDIsValidEvenWhenRandomFails(t *testing.T) {
	t.Parallel()

	if got := observability.NewCorrelationID(clock.NewFakeRandom()); got != fakeRandomID {
		t.Errorf("NewCorrelationID = %q, want %q", got, fakeRandomID)
	}

	if got := observability.NewCorrelationID(testutil.FailingRandom{}); got == "" {
		t.Error("NewCorrelationID with a failing random source returned an empty ID")
	}
}
