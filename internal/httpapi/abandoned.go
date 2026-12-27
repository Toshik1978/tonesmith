package httpapi

import (
	"context"
	"errors"
	"log/slog"

	"github.com/Toshik1978/tonesmith/internal/auth"
)

// clientAbandoned reports whether err, which ended the request of ctx, is the client's own doing: the client closed
// the connection, which cancelled the request, and err is that cancellation. Nobody is at fault then and there is
// nothing to repair, so the failure is no error of the service. Anybody can cause one, again and again, by closing the
// connection after sending a request, which is why it must not fill the log with errors.
//
// An attempt to sign in that stayed counted ([auth.ErrAttemptStillCounted]) is a failure of the service, also when the
// client's leaving is what kept it from being decided.
//
// Both halves are needed. An error that is no cancellation is a real failure, also while the client is gone, and a
// cancellation the request's context did not make, or its deadline, is ours. The cancellation of the server's base
// context during shutdown ends requests in the same way and is no failure either.
//
// A commit that the cancellation interrupts is abandoned too, though the server may complete it after the connection is
// gone. An entry would not help the operator, who cannot do anything about it. Were it an error, a client could fill
// the
// log by hanging up at the moment of the commit.
func clientAbandoned(ctx context.Context, err error) bool {
	return err != nil &&
		ctx.Err() == context.Canceled &&
		errors.Is(err, context.Canceled) &&
		!errors.Is(err, auth.ErrAttemptStillCounted)
}

// logRequestFailure logs that the request of ctx failed with err, as msg with attrs: an error, or only a debug entry
// when the client abandoned the request.
func logRequestFailure(ctx context.Context, logger *slog.Logger, err error, msg string, attrs ...slog.Attr) {
	level := slog.LevelError
	if clientAbandoned(ctx, err) {
		level = slog.LevelDebug
	}

	logger.LogAttrs(ctx, level, msg, attrs...)
}
