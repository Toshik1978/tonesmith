package observability_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// family returns the gathered metric family called name, failing the test when it is missing.
func family(t *testing.T, g prometheus.Gatherer, name string) *dto.MetricFamily {
	t.Helper()

	families, err := g.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}

	for _, f := range families {
		if f.GetName() == name {
			return f
		}
	}

	t.Fatalf("metric family %q not found", name)

	return nil
}

// labels flattens a metric's label pairs into a map.
func labels(m *dto.Metric) map[string]string {
	out := make(map[string]string, len(m.GetLabel()))
	for _, l := range m.GetLabel() {
		out[l.GetName()] = l.GetValue()
	}

	return out
}

// counterValue returns the http_requests_total value for the exact route, method and status, or 0 when absent.
func counterValue(t *testing.T, m *observability.Metrics, route, method, status string) float64 {
	t.Helper()

	for _, metric := range family(t, m.Registry(), "http_requests_total").GetMetric() {
		got := labels(metric)
		if got["route"] == route && got["method"] == method && got["status"] == status {
			return metric.GetCounter().GetValue()
		}
	}

	return 0
}

// routed wraps a mux with the metrics middleware, which must sit directly around the mux to see its route pattern.
func routed(m *observability.Metrics, register func(mux *http.ServeMux)) http.Handler {
	mux := http.NewServeMux()
	register(mux)

	return m.Middleware()(mux)
}

func do(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, target, http.NoBody))

	return rec
}

func TestMiddlewareLabelsByRoutePatternMethodAndStatus(t *testing.T) {
	t.Parallel()

	m := observability.NewMetrics(clock.RealClock{})
	h := routed(m, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api/items/{id}", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		})
		mux.HandleFunc("POST /api/items", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "created")
		})
	})

	do(t, h, http.MethodGet, "/api/items/42")
	do(t, h, http.MethodGet, "/api/items/43")
	do(t, h, http.MethodPost, "/api/items")

	if got := counterValue(t, m, "/api/items/{id}", "GET", "418"); got != 2 {
		t.Errorf("GET /api/items/{id} 418 count = %v, want 2 (raw paths must collapse into one series)", got)
	}

	if got := counterValue(t, m, "/api/items", "POST", "200"); got != 1 {
		t.Errorf("POST /api/items 200 count = %v, want 1 (a body without WriteHeader is a 200)", got)
	}

	for _, metric := range family(t, m.Registry(), "http_requests_total").GetMetric() {
		for name, value := range labels(metric) {
			if strings.Contains(value, "42") || strings.Contains(value, "43") {
				t.Errorf("label %s=%q leaks a path value", name, value)
			}
		}
	}
}

func TestMiddlewareLabelsUnmatchedRequestsWithFixedRoute(t *testing.T) {
	t.Parallel()

	m := observability.NewMetrics(clock.RealClock{})
	h := routed(m, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /known", func(http.ResponseWriter, *http.Request) {})
	})

	do(t, h, http.MethodGet, "/nope/1")
	do(t, h, http.MethodGet, "/nope/2")
	do(t, h, http.MethodPost, "/known")

	if got := counterValue(t, m, "unmatched", "GET", "404"); got != 2 {
		t.Errorf("unmatched GET 404 count = %v, want 2", got)
	}

	if got := counterValue(t, m, "unmatched", "POST", "405"); got != 1 {
		t.Errorf("unmatched POST 405 count = %v, want 1", got)
	}
}

func TestMiddlewareBoundsMethodLabel(t *testing.T) {
	t.Parallel()

	m := observability.NewMetrics(clock.RealClock{})
	h := routed(m, func(*http.ServeMux) {})

	do(t, h, "WEIRD-METHOD-1", "/x")
	do(t, h, "WEIRD-METHOD-2", "/x")

	if got := counterValue(t, m, "unmatched", "other", "404"); got != 2 {
		t.Errorf("method other count = %v, want 2", got)
	}
}

func TestMiddlewareStatusCapture(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		handle http.HandlerFunc
		want   string
	}{
		{"nothing written", func(http.ResponseWriter, *http.Request) {}, "200"},
		{"first WriteHeader wins", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			w.WriteHeader(http.StatusInternalServerError)
		}, "201"},
		{"informational header is not final", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.WriteHeader(http.StatusNoContent)
		}, "204"},
		{"flush commits 200", func(w http.ResponseWriter, _ *http.Request) {
			_ = http.NewResponseController(w).Flush()
		}, "200"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := observability.NewMetrics(clock.RealClock{})
			h := routed(m, func(mux *http.ServeMux) { mux.HandleFunc("/r", tt.handle) })

			do(t, h, http.MethodGet, "/r")

			if got := counterValue(t, m, "/r", "GET", tt.want); got != 1 {
				t.Errorf("status %s count = %v, want 1", tt.want, got)
			}
		})
	}
}

func TestMiddlewareRecordsPanicAsServerErrorAndRepanics(t *testing.T) {
	t.Parallel()

	m := observability.NewMetrics(clock.RealClock{})
	h := routed(m, func(mux *http.ServeMux) {
		mux.HandleFunc("/boom", func(http.ResponseWriter, *http.Request) { panic("boom") })
	})

	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed, want it propagated to the server")
			}
		}()

		do(t, h, http.MethodGet, "/boom")
	}()

	if got := counterValue(t, m, "/boom", "GET", "500"); got != 1 {
		t.Errorf("panicking request 500 count = %v, want 1", got)
	}
}

func TestMiddlewareObservesDuration(t *testing.T) {
	t.Parallel()

	fake := clock.NewFakeClock(time.Date(2026, time.December, 9, 12, 0, 0, 0, time.UTC))
	m := observability.NewMetrics(fake)
	h := routed(m, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /slow", func(http.ResponseWriter, *http.Request) { fake.Advance(250 * time.Millisecond) })
	})

	do(t, h, http.MethodGet, "/slow")

	metrics := family(t, m.Registry(), "http_request_duration_seconds").GetMetric()
	if len(metrics) != 1 {
		t.Fatalf("duration series = %d, want 1", len(metrics))
	}

	hist := metrics[0].GetHistogram()
	if hist.GetSampleCount() != 1 || hist.GetSampleSum() != 0.25 {
		t.Errorf("histogram count=%d sum=%v, want 1 and 0.25", hist.GetSampleCount(), hist.GetSampleSum())
	}

	got := labels(metrics[0])
	if len(got) != 2 || got["route"] != "/slow" || got["method"] != "GET" {
		t.Errorf("duration labels = %v, want only route=/slow and method=GET", got)
	}
}

func TestMiddlewareKeepsOptionalInterfacesReachable(t *testing.T) {
	t.Parallel()

	m := observability.NewMetrics(clock.RealClock{})
	h := routed(m, func(mux *http.ServeMux) {
		mux.HandleFunc("/stream", func(w http.ResponseWriter, _ *http.Request) {
			if f, ok := w.(http.Flusher); !ok {
				t.Error("wrapped writer does not implement http.Flusher")
			} else {
				f.Flush()
			}

			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("ResponseController.Flush: %v", err)
			}

			if _, ok := w.(interface{ Unwrap() http.ResponseWriter }); !ok {
				t.Error("wrapped writer has no Unwrap, so ResponseController cannot reach the real writer")
			}
		})
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/stream", http.NoBody))

	if !rec.Flushed {
		t.Error("Flush did not reach the underlying writer")
	}
}

func TestMiddlewareSeesPatternBehindOuterMiddleware(t *testing.T) {
	t.Parallel()

	m := observability.NewMetrics(clock.RealClock{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /a/{id}", func(http.ResponseWriter, *http.Request) {})

	// Correlation copies the request, so it has to sit outside the metrics middleware.
	h := observability.Correlation(clock.NewFakeRandom())(m.Middleware()(mux))
	do(t, h, http.MethodGet, "/a/1")

	if got := counterValue(t, m, "/a/{id}", "GET", "200"); got != 1 {
		t.Errorf("count behind Correlation = %v, want 1", got)
	}
}

func TestRegistryHasRuntimeCollectorsAndIsNotShared(t *testing.T) {
	t.Parallel()

	first := observability.NewMetrics(clock.RealClock{})
	second := observability.NewMetrics(clock.RealClock{}) // would panic on duplicate registration if state were global

	for _, name := range []string{"go_goroutines", "process_cpu_seconds_total"} {
		if family(t, first.Registry(), name) == nil {
			t.Errorf("registry lacks %s", name)
		}
	}

	if first.Registry() == second.Registry() {
		t.Error("two Metrics share one registry")
	}

	if first.Registry() == prometheus.DefaultRegisterer || first.Registry() == prometheus.DefaultGatherer {
		t.Error("Metrics uses the global default registry")
	}

	// Later packages register their own collectors on the exposed registry.
	extra := prometheus.NewCounter(prometheus.CounterOpts{Name: "later_total", Help: "x"})
	if err := first.Registry().Register(extra); err != nil {
		t.Errorf("registering an extra collector: %v", err)
	}
}

func TestPublicHandlerDoesNotServeMetrics(t *testing.T) {
	t.Parallel()

	m := observability.NewMetrics(clock.RealClock{})
	public := routed(m, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	})

	rec := do(t, public, http.MethodGet, "/metrics")

	if rec.Code != http.StatusNotFound {
		t.Errorf("public /metrics status = %d, want 404", rec.Code)
	}

	if strings.Contains(rec.Body.String(), "http_requests_total") {
		t.Error("public /metrics body exposes metrics")
	}
}

// startMetrics binds addr, serves the metrics on it as the app does, and closes the server when the test ends. It
// returns the address the listener is bound to.
func startMetrics(t *testing.T, addr string, m *observability.Metrics) string {
	t.Helper()

	logger := testutil.NewLogCapture(t).Logger()

	srv, listener, err := observability.NewMetricsServer(t.Context(), addr, m.Registry(), logger)
	if err != nil {
		t.Fatalf("NewMetricsServer(%q): %v", addr, err)
	}

	go func() { _ = srv.Serve(listener) }()

	t.Cleanup(func() { _ = srv.Close() })

	return listener.Addr().String()
}

func TestMetricsServerServesPrometheusTextOnItsOwnListener(t *testing.T) {
	t.Parallel()

	m := observability.NewMetrics(clock.RealClock{})
	public := routed(
		m,
		func(mux *http.ServeMux) { mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {}) },
	)
	do(t, public, http.MethodGet, "/healthz")

	addr := startMetrics(t, "127.0.0.1:0", m)

	status, body := testutil.Fetch(t, http.MethodGet, "http://"+addr+"/metrics")
	if status != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200", status)
	}

	for _, want := range []string{`http_requests_total{method="GET",route="/healthz",status="200"} 1`, "go_goroutines", "# TYPE http_request_duration_seconds histogram"} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output lacks %q", want)
		}
	}

	status, _ = testutil.Fetch(t, http.MethodGet, "http://"+addr+"/healthz")
	if status != http.StatusNotFound {
		t.Errorf("metrics listener served /healthz with %d, want 404: it must expose nothing but /metrics", status)
	}

	status, _ = testutil.Fetch(t, http.MethodPost, "http://"+addr+"/metrics")
	if status != http.StatusMethodNotAllowed {
		t.Errorf("POST /metrics status = %d, want 405", status)
	}
}

func TestMetricsServerIsNilWhenAddressEmpty(t *testing.T) {
	t.Parallel()

	m := observability.NewMetrics(clock.RealClock{})

	logger := testutil.NewLogCapture(t).Logger()

	srv, listener, err := observability.NewMetricsServer(t.Context(), "", m.Registry(), logger)
	if err != nil {
		t.Fatalf("NewMetricsServer with no address = %v, want nil", err)
	}

	if srv != nil || listener != nil {
		t.Errorf("NewMetricsServer with no address = (%v, %v), want neither a server nor a listener", srv, listener)
	}
}

func TestMetricsServerReportsBindFailure(t *testing.T) {
	t.Parallel()

	m := observability.NewMetrics(clock.RealClock{})
	taken := startMetrics(t, "127.0.0.1:0", m)

	logger := testutil.NewLogCapture(t).Logger()

	_, _, err := observability.NewMetricsServer(t.Context(), taken, m.Registry(), logger)
	if err == nil {
		t.Fatal("NewMetricsServer on a busy address returned no error")
	}

	if !strings.Contains(err.Error(), taken) {
		t.Errorf("error %q does not name the address", err)
	}
}
