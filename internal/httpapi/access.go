package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
)

// access is who may call an operation.
type access int

const (
	// accessUnclassified is the zero value of access. It is refused rather than served, so that an operation whose
	// class was never set is not public by accident.
	accessUnclassified access = iota
	// accessPublic operations are served to anyone, without looking at a session.
	accessPublic
	// accessAnyone operations are served to anyone, and act for the signed-in user when the request has a session.
	accessAnyone
	// accessUser operations act for a signed-in user, on that user's own data only.
	accessUser
	// accessAdmin operations act for a signed-in administrator.
	accessAdmin
)

var (
	// errUnclassifiedOperation is returned for an operation that operationAccess does not classify.
	errUnclassifiedOperation = errors.New("operation has no access classification")
	// errNoSessionCheck is returned for an operation whose class depends on the session. Nothing checks sessions yet,
	// so serving it could give one person's data or powers to anybody.
	errNoSessionCheck = errors.New("operation needs a session and sessions are not checked yet")
)

// operationAccess classifies every operation of api/openapi.yaml by its generated name. An operation added to the
// document must be added here before it is served at all; a test holds this table to the document both ways.
//
//nolint:gochecknoglobals // A lookup table that only tests change.
var operationAccess = map[string]access{
	"GetLiveness":  accessPublic,
	"GetReadiness": accessPublic,
	"GetVersion":   accessPublic,
}

// checkAccess is the [gen.StrictMiddlewareFunc] that enforces operationAccess: a public operation runs, and any other
// is not served and becomes a 500 problem.
func checkAccess(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		switch operationAccess[operationID] {
		case accessPublic:
			return next(ctx, w, r, request)
		case accessAnyone, accessUser, accessAdmin:
			return nil, fmt.Errorf("%w: %s", errNoSessionCheck, operationID)
		case accessUnclassified:
		}

		// What is no class at all is refused like a missing one.
		return nil, fmt.Errorf("%w: %s", errUnclassifiedOperation, operationID)
	}
}
