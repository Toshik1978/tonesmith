package observability

import (
	"context"
	"encoding/hex"
	"log/slog"
	"net/http"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

const (
	// CorrelationHeader is the request and response header that carries the correlation ID.
	CorrelationHeader = "X-Request-ID"

	// CorrelationLogKey is the log attribute that carries the correlation ID.
	CorrelationLogKey = "correlation_id"

	// MaxCorrelationIDLength is the longest incoming correlation ID that is accepted.
	MaxCorrelationIDLength = 64

	// generatedIDBytes is the amount of randomness in a generated ID, which is 32 hex characters.
	generatedIDBytes = 16

	// fallbackID is used only if the random source fails, so a request is never rejected over its log label.
	fallbackID = "unavailable"
)

type correlationKey struct{}

// WithCorrelationID returns a context that carries id as its correlation ID. Background jobs use it to restore
// the ID of the request that enqueued them.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, correlationKey{}, id)
}

// CorrelationID returns the correlation ID stored in ctx, or an empty string when there is none.
func CorrelationID(ctx context.Context) string {
	if id, ok := ctx.Value(correlationKey{}).(string); ok {
		return id
	}

	return ""
}

// Correlation returns middleware that gives every request a correlation ID. A valid incoming [CorrelationHeader]
// is kept so a caller can trace a request across systems; a missing or invalid one is replaced by a fresh random
// ID, so attacker-controlled text never reaches logs or response headers. The ID is stored in the request context
// (see [CorrelationID]) and returned in the response header.
func Correlation(random clock.Random) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get(CorrelationHeader)
			if !validCorrelationID(id) {
				id = NewCorrelationID(random)
			}

			w.Header().Set(CorrelationHeader, id)
			next.ServeHTTP(w, r.WithContext(WithCorrelationID(r.Context(), id)))
		})
	}
}

// validCorrelationID reports whether id is 1 to [MaxCorrelationIDLength] characters from A-Z, a-z, 0-9, '.', '_'
// and '-', which covers UUIDs and common tracing IDs and is safe in headers and log lines.
func validCorrelationID(id string) bool {
	if id == "" || len(id) > MaxCorrelationIDLength {
		return false
	}

	for i := range len(id) {
		c := id[i]

		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}

	return true
}

// NewCorrelationID returns a new random correlation ID, for work that starts without one, such as a scheduled
// background job. It always returns a valid ID: if the random source fails, it returns a fixed placeholder.
func NewCorrelationID(random clock.Random) string {
	b, err := random.Bytes(generatedIDBytes)
	if err != nil {
		return fallbackID
	}

	return hex.EncodeToString(b)
}

// WithCorrelation is a [HandlerWrapper] that adds the correlation ID found in the context of each log call as a
// [CorrelationLogKey] attribute. Entries logged without a context, or with one that has no ID, are left as they
// are, so call sites must use the Context variants (InfoContext and so on) to be correlated. The attribute is
// added at the top level, so loggers should not use groups.
func WithCorrelation(next slog.Handler) slog.Handler {
	return correlationHandler{next: next}
}

type correlationHandler struct {
	next slog.Handler
}

func (h correlationHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h correlationHandler) Handle(ctx context.Context, record slog.Record) error {
	if id := CorrelationID(ctx); id != "" {
		record.AddAttrs(slog.String(CorrelationLogKey, id))
	}

	return h.next.Handle(ctx, record) //nolint:wrapcheck // a decorator passes the handler's error through unchanged
}

func (h correlationHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return correlationHandler{next: h.next.WithAttrs(attrs)}
}

func (h correlationHandler) WithGroup(name string) slog.Handler {
	return correlationHandler{next: h.next.WithGroup(name)}
}
