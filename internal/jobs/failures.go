package jobs

import (
	"context"
	"log/slog"
	"strings"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Toshik1978/tonesmith/internal/observability"
)

// failureLogger writes the one entry about a job that returned an error or panicked, without its arguments. River
// has no correlation ID in the context of its own entries, so they could not be tied to the request that enqueued
// the job. The handler leaves River's handling of the failure (retry, discard) as it is.
type failureLogger struct {
	logger *slog.Logger
}

// HandleError logs a job that returned an error.
func (h failureLogger) HandleError(ctx context.Context, job *rivertype.JobRow, err error) *river.ErrorHandlerResult {
	h.logger.ErrorContext(restoreCorrelationID(ctx, job), "background job failed",
		slog.Int64("job_id", job.ID),
		slog.String("job_kind", job.Kind),
		slog.Int("attempt", job.Attempt),
		slog.Int("max_attempts", job.MaxAttempts),
		slog.String("error", err.Error()),
	)

	return nil
}

// HandlePanic logs a job that panicked.
func (h failureLogger) HandlePanic(
	ctx context.Context, job *rivertype.JobRow, panicValue any, trace string,
) *river.ErrorHandlerResult {
	h.logger.ErrorContext(restoreCorrelationID(ctx, job), "background job panicked",
		slog.Int64("job_id", job.ID),
		slog.String("job_kind", job.Kind),
		slog.Int("attempt", job.Attempt),
		slog.Int("max_attempts", job.MaxAttempts),
		slog.Any("panic", panicValue),
		slog.String("trace", trace),
	)

	return nil
}

// restoreCorrelationID returns ctx carrying the correlation ID stored in the job's metadata, if any.
func restoreCorrelationID(ctx context.Context, job *rivertype.JobRow) context.Context {
	if id := storedCorrelationID(job); id != "" {
		return observability.WithCorrelationID(ctx, id)
	}

	return ctx
}

// riverLogger returns the logger River gets. River reports each failed attempt itself, which would log the failure
// twice, so it may write warnings and errors only, and not those that failureLogger also covers.
func riverLogger(logger *slog.Logger) *slog.Logger {
	return slog.New(riverHandler{logger.Handler()})
}

type riverHandler struct {
	slog.Handler
}

// Enabled drops everything below a warning: River tells of every failed attempt at the info level.
func (h riverHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn && h.Handler.Enabled(ctx, level)
}

// Handle drops River's errors about one attempt that the error handler is called for as well.
func (h riverHandler) Handle(ctx context.Context, record slog.Record) error {
	if strings.HasSuffix(record.Message, ": panic recovery; possible bug with Worker") ||
		strings.HasSuffix(record.Message, ": Unhandled job kind") {
		return nil
	}

	return h.Handler.Handle(ctx, record) //nolint:wrapcheck // a decorator passes the handler's error through unchanged
}

// WithAttrs keeps the filter on the derived handler.
func (h riverHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return riverHandler{h.Handler.WithAttrs(attrs)}
}

// WithGroup keeps the filter on the derived handler.
func (h riverHandler) WithGroup(name string) slog.Handler {
	return riverHandler{h.Handler.WithGroup(name)}
}
