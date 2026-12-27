package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// generatedName returns the name the generated server gives the operation whose operationId in api/openapi.yaml
// is id: the same name, starting with an upper-case letter.
func generatedName(id string) string {
	first, size := utf8.DecodeRuneInString(id)

	return string(unicode.ToUpper(first)) + id[size:]
}

// The other tests compare the classification with the document under the names the middleware sees.
func TestGeneratedNamesFollowTheContract(t *testing.T) {
	t.Parallel()

	operations := testutil.ContractOperations(t)
	server := reflect.TypeFor[gen.StrictServerInterface]()

	for _, operation := range operations {
		if _, ok := server.MethodByName(generatedName(operation.ID)); !ok {
			t.Errorf("the generated server has no %s for operation %s", generatedName(operation.ID), operation.ID)
		}
	}

	if server.NumMethod() != len(operations) {
		t.Errorf("the generated server has %d operations, api/openapi.yaml %d", server.NumMethod(), len(operations))
	}
}

// No operation of the API goes without a decision about who may call it, and no entry outlives its operation
// (001/FR-057).
func TestEveryContractOperationIsClassified(t *testing.T) {
	t.Parallel()

	inContract := map[string]bool{}

	for _, operation := range testutil.ContractOperations(t) {
		name := generatedName(operation.ID)
		inContract[name] = true

		if operationAccess[name] == accessUnclassified {
			t.Errorf("operation %s (%s %s) of api/openapi.yaml is not classified in operationAccess",
				operation.ID, operation.Method, operation.Path)
		}
	}

	for name := range operationAccess {
		if !inContract[name] {
			t.Errorf("operationAccess classifies %s, which is no operation of api/openapi.yaml", name)
		}
	}
}

// classesAllowed returns the classes that what the document says of operation leaves open: the paths of
// administrators and of one's own account have their class, and elsewhere the security requirement decides.
func classesAllowed(operation testutil.ContractOperation) []access {
	switch {
	case strings.HasPrefix(operation.Path, "/api/v1/admin/"):
		return []access{accessAdmin}
	case operation.Path == "/api/v1/me" || strings.HasPrefix(operation.Path, "/api/v1/me/"):
		return []access{accessUser}
	case operation.NeedsSession:
		return []access{accessUser}
	default:
		return []access{accessPublic, accessAnyone}
	}
}

func TestClassificationAgreesWithTheContract(t *testing.T) {
	t.Parallel()

	for _, operation := range testutil.ContractOperations(t) {
		got, ok := operationAccess[generatedName(operation.ID)]
		if !ok {
			continue // reported by TestEveryContractOperationIsClassified
		}

		if want := classesAllowed(operation); !slices.Contains(want, got) {
			t.Errorf("operation %s (%s %s, session required: %t) has class %d, want one of %v",
				operation.ID, operation.Method, operation.Path, operation.NeedsSession, got, want)
		}
	}
}

// The document has only public operations so far, so the rule is tried on made-up ones as well.
func TestClassesThatTheContractAllows(t *testing.T) {
	t.Parallel()

	cases := []struct {
		path         string
		needsSession bool
		want         []access
	}{
		{"/api/v1/version", false, []access{accessPublic, accessAnyone}},
		{"/api/v1/auth/sign-out", true, []access{accessUser}},
		{"/api/v1/me", true, []access{accessUser}},
		{"/api/v1/me/sessions", false, []access{accessUser}},
		{"/api/v1/admin/users", true, []access{accessAdmin}},
		{"/api/v1/admin/users", false, []access{accessAdmin}},
		{"/api/v1/menu", false, []access{accessPublic, accessAnyone}},
	}

	for _, c := range cases {
		got := classesAllowed(testutil.ContractOperation{Path: c.path, NeedsSession: c.needsSession})
		if !slices.Equal(got, c.want) {
			t.Errorf("%s (session required: %t) allows %v, want %v", c.path, c.needsSession, got, c.want)
		}
	}
}

// Only a public operation is served: one without a class is refused, and so is one whose class needs the session,
// which nothing checks yet. The test changes the table that every handler reads, so it must not run in parallel.
func TestOnlyPublicOperationsAreServed(t *testing.T) {
	const (
		operation    = "GetVersion"
		unclassified = "operation has no access classification: " + operation
		noSession    = "operation needs a session and sessions are not checked yet: " + operation
	)

	original := operationAccess[operation]
	t.Cleanup(func() { operationAccess[operation] = original })

	cases := []struct {
		name  string
		class access
		// absent removes the operation from the table instead of giving it a class.
		absent bool
		logged string
	}{
		{name: "not listed", absent: true, logged: unclassified},
		{name: "unclassified", class: accessUnclassified, logged: unclassified},
		{name: "anyone", class: accessAnyone, logged: noSession},
		{name: "user", class: accessUser, logged: noSession},
		{name: "administrator", class: accessAdmin, logged: noSession},
		{name: "unknown class", class: accessAdmin + 1, logged: unclassified},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			operationAccess[operation] = c.class
			if c.absent {
				delete(operationAccess, operation)
			}

			logs := testutil.NewLogCapture(t, observability.WithCorrelation)
			rec := getVersionWith(t, logs.Logger())

			var problem gen.Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil {
				t.Fatalf("decoding %q: %v", rec.Body, err)
			}

			if rec.Code != http.StatusInternalServerError || string(problem.Code) != codeInternalError ||
				problem.Detail != nil {
				t.Errorf("answer = %d %s, want a 500 internal_error problem without a detail", rec.Code, rec.Body)
			}

			if !logs.Contains(c.logged) {
				t.Errorf("the log does not say %q: %s", c.logged, logs.String())
			}
		})
	}
}

// getVersionWith asks a handler built by NewHandler for the version and returns its answer.
func getVersionWith(t *testing.T, logger *slog.Logger) *httptest.ResponseRecorder {
	t.Helper()

	handler, err := NewHandler(Options{
		PublicURL: "https://tonesmith.example.com",
		Logger:    logger,
		Random:    clock.NewFakeRandom(),
		Metrics:   observability.NewMetrics(clock.NewFakeClock(time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC))),
		Readiness: readyAlways{},
		Build:     buildinfo.Info{Version: "1.2.3"},
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"https://tonesmith.example.com/api/v1/version", http.NoBody)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

// readyAlways is a readiness checker that never fails.
type readyAlways struct{}

func (readyAlways) Ready(context.Context) error { return nil }
