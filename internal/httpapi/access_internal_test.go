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

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/export"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/songs"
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
// administrators and of one's own account have their class, and elsewhere the security requirement decides. An
// operation that needs no session is for anyone when it takes the expected user, as that is compared with the session,
// or is a browser's step to an identity provider and back, which depends on who is signed in there, and public, never
// looking at a session, when it is neither.
func classesAllowed(operation testutil.ContractOperation) []access {
	switch {
	case strings.HasPrefix(operation.Path, "/api/v1/admin/"):
		return []access{accessAdmin}
	case operation.Path == "/api/v1/me" || strings.HasPrefix(operation.Path, "/api/v1/me/"):
		return []access{accessUser}
	case operation.NeedsSession:
		return []access{accessUser}
	case takesExpectedUser(operation), strings.HasPrefix(operation.Path, authPrefix):
		return []access{accessAnyone}
	default:
		return []access{accessPublic}
	}
}

// takesExpectedUser reports whether operation declares the header that names the user a request is meant for.
func takesExpectedUser(operation testutil.ContractOperation) bool {
	return slices.Contains(operation.Parameters, "ExpectedUser")
}

// Whoever changes something for the signed-in user takes the header that says whom the change is meant for, so that a
// value that names nobody is refused like any other parameter.
func TestChangesForTheSignedInUserTakeTheExpectedUser(t *testing.T) {
	t.Parallel()

	for _, operation := range testutil.ContractOperations(t) {
		class := operationAccess[generatedName(operation.ID)]
		if class == accessPublic || operation.Method == http.MethodGet {
			continue
		}

		if !takesExpectedUser(operation) {
			t.Errorf("operation %s does not take ToneSmith-Expected-User", operation.ID)
		}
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

// The rule is tried on made-up operations as well, as the document does not have every kind of them.
func TestClassesThatTheContractAllows(t *testing.T) {
	t.Parallel()

	cases := []struct {
		path         string
		needsSession bool
		parameters   []string
		want         []access
	}{
		{"/api/v1/version", false, nil, []access{accessPublic}},
		{"/api/v1/links/complete", false, []string{"ExpectedUser"}, []access{accessAnyone}},
		{"/api/v1/auth/sign-out", true, []string{"ExpectedUser"}, []access{accessUser}},
		{"/api/v1/me", true, nil, []access{accessUser}},
		{"/api/v1/me/sessions", false, nil, []access{accessUser}},
		{"/api/v1/admin/users", true, nil, []access{accessAdmin}},
		{"/api/v1/admin/users", false, nil, []access{accessAdmin}},
		{"/api/v1/menu", false, nil, []access{accessPublic}},
		{"/auth/oidc/{provider}/callback", false, nil, []access{accessAnyone}},
	}

	for _, c := range cases {
		got := classesAllowed(testutil.ContractOperation{
			Path: c.path, NeedsSession: c.needsSession, Parameters: c.parameters,
		})
		if !slices.Equal(got, c.want) {
			t.Errorf("%s (session required: %t) allows %v, want %v", c.path, c.needsSession, got, c.want)
		}
	}
}

// An operation without a class is refused. The test changes the table that every handler reads, so it must not run in
// parallel.
func TestAnOperationWithoutAClassIsNotServed(t *testing.T) {
	const logged = "operation has no access classification: " + testOperation

	cases := []struct {
		name  string
		class access
		// absent removes the operation from the table instead of giving it a class.
		absent bool
	}{
		{name: "not listed", absent: true},
		{name: "unclassified", class: accessUnclassified},
		{name: "unknown class", class: accessAdmin + 1},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			classify(t, c.class)

			if c.absent {
				delete(operationAccess, testOperation)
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

			if !logs.Contains(logged) {
				t.Errorf("the log does not say %q: %s", logged, logs.String())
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
		Sessions:  auth.NewSessions(auth.SessionsConfig{}),
		Users:     accounts.NewUsers(nil, nil),

		Clock:          clock.NewFakeClock(time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)),
		PasswordSignIn: &auth.PasswordSignIn{},
		Links:          accounts.NewLinks(accounts.LinksConfig{}),
		UserAdmin:      accounts.NewUserAdmin(accounts.UserAdminConfig{}),
		SecurityEvents: &securitylog.Reader{},
		SignInMetrics:  &observability.SignInMetrics{},

		Account:         &auth.Account{},
		AccountDeletion: &accounts.AccountDeletion{},
		Export:          &export.Builder{},
		Settings:        &settings.Service{},
		Authenticators:  &auth.Authenticators{},
		Passkeys:        &passkey.Passkeys{},
		Providers:       &oidc.Providers{},
		Flows:           &oidc.Flows{},
		Libraries:       &library.Libraries{},
		Search:          &library.Search{},
		Entries:         &library.Entries{},
		Placements:      &library.Placements{},
		Files:           &library.Files{},
		Covers:          &library.Covers{},
		Songs:           &songs.Songs{},
		Uploads:         &songs.Uploads{},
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
