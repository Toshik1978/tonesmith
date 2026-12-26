package observability

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

const (
	// UnmatchedRoute is the route label of a request that no registered pattern matched, such as a 404 or a 405.
	// Using one fixed value keeps the label's cardinality bounded however many paths clients probe.
	UnmatchedRoute = "unmatched"

	// otherMethod is the method label of a request whose method is not a standard HTTP method.
	otherMethod = "other"

	// labelMethod is the name of the label that holds an HTTP method or a sign-in method.
	labelMethod = "method"

	// metricsPath is the only path the metrics listener serves.
	metricsPath = "/metrics"

	metricsReadHeaderTimeout = 5 * time.Second
)

// Metrics owns the Prometheus registry and the HTTP request collectors. The registry is private to the instance:
// nothing is registered with the global default registry, so tests and parallel instances never collide.
type Metrics struct {
	clock    clock.Clock
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

// NewMetrics returns a Metrics whose registry already holds the Go runtime and process collectors and the HTTP
// request metrics. Request durations are measured with c.
func NewMetrics(c clock.Clock) *Metrics {
	m := &Metrics{
		clock:    c,
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "HTTP requests served, by route pattern, method and response status.",
		}, []string{"route", labelMethod, "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request duration in seconds, by route pattern and method.",
			Buckets: prometheus.DefBuckets,
		}, []string{"route", labelMethod}),
	}

	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.requests,
		m.duration,
	)

	return m
}

// Registry returns the registry that the metrics listener serves. Packages that add their own metrics, such as
// background jobs and sign-in outcomes, register their collectors on it. Labels must never carry personal data.
func (m *Metrics) Registry() *prometheus.Registry {
	return m.registry
}

// Middleware returns middleware that counts every request and observes its duration, labelled by route pattern,
// method and response status. The route is the [http.Request.Pattern] set by [http.ServeMux], so
// "GET /api/items/{id}" is labelled "/api/items/{id}" and never carries a raw path; requests that match no
// pattern use [UnmatchedRoute].
//
// The pattern is set on the request the mux receives, so the middleware must wrap the mux directly. Middleware
// that copies the request, such as [Correlation], must sit outside it.
func (m *Metrics) Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := m.clock.Now()
			rec := &statusRecorder{ResponseWriter: w}
			finished := false

			defer func() {
				status := rec.status

				switch {
				case status != 0:
				case finished:
					status = http.StatusOK
				default:
					// The handler panicked before sending a header; the server will abort the response.
					status = http.StatusInternalServerError
				}

				route, method := routeLabel(r.Pattern), methodLabel(r.Method)

				m.requests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
				m.duration.WithLabelValues(route, method).Observe(m.clock.Now().Sub(start).Seconds())
			}()

			next.ServeHTTP(rec, r)

			finished = true
		})
	}
}

// routeLabel turns a mux pattern into the route label: the method prefix is dropped because the method is its
// own label, and an empty pattern becomes [UnmatchedRoute].
func routeLabel(pattern string) string {
	if pattern == "" {
		return UnmatchedRoute
	}

	if i := strings.IndexAny(pattern, " \t"); i >= 0 {
		return strings.TrimLeft(pattern[i:], " \t")
	}

	return pattern
}

// methodLabel returns method when it is a standard HTTP method and "other" otherwise, because clients can send any
// token and each one would otherwise create a new series.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
		http.MethodConnect, http.MethodOptions, http.MethodTrace:
		return method
	default:
		return otherMethod
	}
}

// statusRecorder remembers the final status code a handler sends. It exposes Flush and Unwrap so streaming
// handlers and [http.ResponseController] keep reaching the real writer's optional interfaces.
type statusRecorder struct {
	http.ResponseWriter

	status int // zero until a final status is sent
}

func (s *statusRecorder) WriteHeader(code int) {
	// Informational headers (1xx other than 101) are followed by the final one, which is the one to record.
	if s.status == 0 && (code < http.StatusContinue || code >= http.StatusOK || code == http.StatusSwitchingProtocols) {
		s.status = code
	}

	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}

	return s.ResponseWriter.Write(b) //nolint:wrapcheck // a decorator passes the writer's error through unchanged
}

// Flush implements [http.Flusher]. It does nothing if the underlying writer cannot flush.
func (s *statusRecorder) Flush() {
	_ = s.FlushError()
}

// FlushError lets [http.ResponseController.Flush] report whether the underlying writer could flush.
func (s *statusRecorder) FlushError() error {
	if s.status == 0 {
		s.status = http.StatusOK
	}

	return http.NewResponseController(s.ResponseWriter).Flush() //nolint:wrapcheck // passes the writer's error through
}

// Unwrap returns the underlying writer for [http.ResponseController].
func (s *statusRecorder) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}

// NewMetricsServer binds addr and returns the internal server that serves g in the Prometheus text format at
// /metrics, with the listener it is to serve. It is a separate [http.Server] from the public one and serves only
// GET /metrics, so metrics never appear on the public port. Binding happens here, so an unusable address is
// reported at startup; serving and stopping are the caller's, as for any [http.Server]. An empty addr disables the
// listener: both results are nil. Errors of the server are logged to logger.
func NewMetricsServer(
	ctx context.Context,
	addr string,
	g prometheus.Gatherer,
	logger *slog.Logger,
) (*http.Server, net.Listener, error) {
	if addr == "" {
		return nil, nil, nil
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("listen for metrics on %s: %w", addr, err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET "+metricsPath, promhttp.HandlerFor(g, promhttp.HandlerOpts{
		ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}))

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: metricsReadHeaderTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	return srv, listener, nil
}
