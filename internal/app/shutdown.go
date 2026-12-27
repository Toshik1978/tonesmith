package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/jobs"
	"github.com/Toshik1978/tonesmith/internal/observability"
)

// services are the parts of a running App that must be stopped. A part that was not started is nil.
type services struct {
	logger          *slog.Logger
	pool            *pgxpool.Pool
	shutdownTimeout time.Duration

	// jobs is the started job client.
	jobs *jobs.Client

	registry *observability.Metrics

	// public and metrics are the HTTP listeners. The metrics listener is nil when metrics are disabled.
	public  *httpServer
	metrics *httpServer
}

// httpServer is an [http.Server] serving a bound listener, and how serving ended.
type httpServer struct {
	name string // what logs and errors call it
	srv  *http.Server
	done chan struct{} // closed when Serve has returned
	err  error         // set before done is closed
}

// serve starts srv serving on l in the background.
func serve(name string, srv *http.Server, l net.Listener) *httpServer {
	s := &httpServer{name: name, srv: srv, done: make(chan struct{})}

	go func() {
		defer close(s.done)

		s.err = srv.Serve(l)
	}()

	return s
}

// finished returns a channel that is closed when s has stopped serving, or one that is never ready if s is nil.
func (s *httpServer) finished() <-chan struct{} {
	if s == nil {
		return nil
	}

	return s.done
}

// stop stops accepting connections and lets in-flight requests finish until ctx is done; connections still open then
// are closed. The error reports a listener that failed on its own and requests that were aborted.
func (s *httpServer) stop(ctx context.Context) error {
	err := s.srv.Shutdown(ctx)
	if err != nil {
		closeErr := s.srv.Close()
		err = fmt.Errorf("requests still running at the shutdown deadline were aborted: %w",
			errors.Join(err, closeErr))
	}

	<-s.done

	if !errors.Is(s.err, http.ErrServerClosed) {
		return errors.Join(fmt.Errorf("serving the %s listener: %w", s.name, s.err), err)
	}

	return err
}

// wait blocks until ctx is cancelled or a listener stops on its own, which is a failure that stop reports.
func (s *services) wait(ctx context.Context) {
	select {
	case <-ctx.Done():
		s.logger.InfoContext(ctx, "shutdown requested")
	case <-s.public.finished():
		s.logger.ErrorContext(ctx, "public listener failed", slog.Any("error", s.public.err))
	case <-s.metrics.finished():
		s.logger.ErrorContext(ctx, "metrics listener failed", slog.Any("error", s.metrics.err))
	}
}

// stop stops every started part within the shutdown timeout and closes the pool. The listeners and the background jobs
// stop at once and drain under the one timeout; jobs still running shortly before it ends are cancelled. The pool is
// closed after them. Whatever is still running at the deadline is abandoned, so stop never takes longer than the
// timeout. The error reports what failed or was forced.
func (s *services) stop(ctx context.Context) error {
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.shutdownTimeout)
	defer cancel()

	s.logger.InfoContext(ctx, "shutting down", slog.String("timeout", s.shutdownTimeout.String()))

	err := errors.Join(s.stopParts(stopCtx), closePool(stopCtx, s.pool))
	if err != nil {
		s.logger.ErrorContext(ctx, "stopped with errors", slog.Any("error", err))

		return err
	}

	s.logger.InfoContext(ctx, "stopped")

	return nil
}

// stopParts stops the listeners and the background jobs side by side.
func (s *services) stopParts(ctx context.Context) error {
	var (
		wg      sync.WaitGroup
		jobsErr error
	)

	if s.jobs != nil {
		wg.Go(func() { jobsErr = s.stopJobs(ctx) })
	}

	listenersErr := s.stopListeners(ctx)

	wg.Wait()

	return errors.Join(listenersErr, jobsErr)
}

// stopJobs stops the job client and logs that it stopped.
func (s *services) stopJobs(ctx context.Context) error {
	if err := s.jobs.Stop(ctx); err != nil {
		return fmt.Errorf("stopping the background jobs: %w", err)
	}

	s.logger.InfoContext(ctx, "background jobs stopped")

	return nil
}

// stopListeners stops the started listeners side by side, so that none outlives the requests of the other.
func (s *services) stopListeners(ctx context.Context) error {
	var (
		wg                    sync.WaitGroup
		publicErr, metricsErr error
	)

	if s.public != nil {
		wg.Go(func() { publicErr = s.stopListener(ctx, s.public) })
	}

	if s.metrics != nil {
		wg.Go(func() { metricsErr = s.stopListener(ctx, s.metrics) })
	}

	wg.Wait()

	return errors.Join(publicErr, metricsErr)
}

// stopListener stops l and logs that it stopped.
func (s *services) stopListener(ctx context.Context, l *httpServer) error {
	if err := l.stop(ctx); err != nil {
		return err
	}

	s.logger.InfoContext(ctx, l.name+" listener stopped")

	return nil
}

// closePool closes the pool, waiting for connections in use until ctx is done. The pool then keeps closing in the
// background; the process is about to exit. A deadline that others have used up is no failure of the pool: the error is
// returned only when a connection is still in use then.
func closePool(ctx context.Context, pool *pgxpool.Pool) error {
	done := make(chan struct{})

	go func() {
		defer close(done)

		pool.Close()
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		if pool.Stat().AcquiredConns() == 0 {
			return nil
		}

		return fmt.Errorf("the database pool did not stop by the shutdown deadline: %w", ctx.Err())
	}
}
