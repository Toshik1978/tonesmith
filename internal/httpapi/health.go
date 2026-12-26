package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// readinessTimeout bounds one readiness check, so a hung database answers the probe with "not ready" instead of
// leaving it waiting.
const readinessTimeout = 2 * time.Second

// ReadinessChecker reports whether the service can serve requests.
type ReadinessChecker interface {
	// Ready returns nil when the service is ready and an error saying why it is not otherwise.
	Ready(ctx context.Context) error
}

// DatabaseReadiness is the production [ReadinessChecker]: the service is ready when the database answers a query.
// The schema is current by then, because the service migrates before it starts listening.
type DatabaseReadiness struct {
	queries *dbq.Queries
}

// NewDatabaseReadiness returns a checker that queries db, normally the connection pool.
func NewDatabaseReadiness(db dbq.DBTX) *DatabaseReadiness {
	return &DatabaseReadiness{queries: dbq.New(db)}
}

// Ready runs the cheapest query there is and reports whether it succeeded.
func (d *DatabaseReadiness) Ready(ctx context.Context) error {
	if _, err := d.queries.Ping(ctx); err != nil {
		return fmt.Errorf("pinging the database: %w", err)
	}

	return nil
}

// GetLiveness reports that the process is up. It checks nothing else, so a failing database never gets a
// healthy process restarted.
func (*healthAPI) GetLiveness(context.Context, gen.GetLivenessRequestObject) (gen.GetLivenessResponseObject, error) {
	return gen.GetLiveness200Response{}, nil
}

// GetReadiness reports whether the service is ready to serve requests: when it is not, with a not_ready problem. The
// reason it is not is logged, not returned, because the endpoint is public.
//
// Probes arrive every few seconds from every instance's health checks, so an outage would log once per probe. The
// service logs only when readiness changes: "not ready" when it is lost and "ready again" when it returns. The state
// is swapped in one step, so of several concurrent probes exactly one sees the change, and no lock is held during
// the check.
//
// The check does not end with its request. A prober gives up after its own timeout, one second by default in
// Kubernetes, which is shorter than the check's two: a check that ended with the request would never report a
// database that hangs. Detached, it runs into its own limit and the outage is logged. Nor can a client report an
// outage by hanging up at once, because the hang-up no longer fails a healthy check. The cost is a check that may
// outlive its request by up to [readinessTimeout].
func (s *healthAPI) GetReadiness(
	ctx context.Context,
	_ gen.GetReadinessRequestObject,
) (gen.GetReadinessResponseObject, error) {
	// WithoutCancel keeps the values of the request, such as the correlation ID, for the log entries.
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readinessTimeout)
	defer cancel()

	if err := s.readiness.Ready(checkCtx); err != nil {
		if !s.notReady.Swap(true) {
			s.logger.WarnContext(ctx, "not ready", slog.String("error", err.Error()))
		}

		return gen.GetReadiness503ApplicationProblemPlusJSONResponse{
			NotReadyApplicationProblemPlusJSONResponse: gen.NotReadyApplicationProblemPlusJSONResponse(
				newProblem(ctx, http.StatusServiceUnavailable, codeNotReady, ""),
			),
		}, nil
	}

	if s.notReady.Swap(false) {
		s.logger.InfoContext(ctx, "ready again")
	}

	return gen.GetReadiness200Response{}, nil
}

// GetVersion reports the build of the running binary.
func (s *healthAPI) GetVersion(context.Context, gen.GetVersionRequestObject) (gen.GetVersionResponseObject, error) {
	return gen.GetVersion200JSONResponse(s.version), nil
}
