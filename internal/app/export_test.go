package app

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/songs"
)

// WaitForListeners serves public on publicListener and, unless it is nil, metrics on metricsListener, waits as Run
// does until ctx is cancelled or a listener stops on its own, and then stops both within timeout, as stop does. It
// returns what stopping them reported.
func WaitForListeners(
	ctx context.Context,
	logger *slog.Logger,
	timeout time.Duration,
	public *http.Server,
	publicListener net.Listener,
	metrics *http.Server,
	metricsListener net.Listener,
) error {
	svc := &services{logger: logger, public: serve("public", public, publicListener)}
	if metrics != nil {
		svc.metrics = serve("metrics", metrics, metricsListener)
	}

	svc.wait(ctx)

	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	return svc.stopListeners(stopCtx)
}

// ClosePool closes pool as stop does, waiting until ctx is done.
func ClosePool(ctx context.Context, pool *pgxpool.Pool) error {
	return closePool(ctx, pool)
}

// StopUploads ends uploads as stop does, waiting until ctx is done.
func StopUploads(ctx context.Context, logger *slog.Logger, uploads *songs.Uploads) error {
	return (&services{logger: logger, uploads: uploads}).stopUploads(ctx)
}
