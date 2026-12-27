package httpapi

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// emittedCodes returns the problem codes the package can send, each with the name of its constant: the values of its
// constants named code..., read from its source files, tests left out.
func emittedCodes(t *testing.T) map[string]string {
	t.Helper()

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("listing the package: %v", err)
	}

	files := token.NewFileSet()
	codes := map[string]string{}

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}

		file, err := parser.ParseFile(files, name, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}

		for _, decl := range file.Decls {
			collectCodes(t, decl, codes)
		}
	}

	return codes
}

// collectCodes adds to codes, by value, the name of every constant of decl that is named code... and has a string
// value.
func collectCodes(t *testing.T, decl ast.Decl, codes map[string]string) {
	t.Helper()

	general, ok := decl.(*ast.GenDecl)
	if !ok || general.Tok != token.CONST {
		return
	}

	for _, spec := range general.Specs {
		value, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}

		for i, name := range value.Names {
			if code, ok := stringValue(t, value, i); ok && strings.HasPrefix(name.Name, "code") {
				codes[code] = name.Name
			}
		}
	}
}

// stringValue returns the i-th value of spec if it is a string literal.
func stringValue(t *testing.T, spec *ast.ValueSpec, i int) (string, bool) {
	t.Helper()

	if i >= len(spec.Values) {
		return "", false
	}

	literal, ok := spec.Values[i].(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return "", false
	}

	value, err := strconv.Unquote(literal.Value)
	if err != nil {
		t.Fatalf("reading the value of %s: %v", spec.Names[i].Name, err)
	}

	return value, true
}

// listedCodes returns the codes that the enum of Problem.code in the contract lists.
func listedCodes(t *testing.T) map[string]bool {
	t.Helper()

	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("loading the contract: %v", err)
	}

	problem := spec.Components.Schemas["Problem"]
	if problem == nil || problem.Value.Properties["code"] == nil {
		t.Fatal("the contract has no Problem.code")
	}

	listed := map[string]bool{}

	for _, value := range problem.Value.Properties["code"].Value.Enum {
		code, ok := value.(string)
		if !ok {
			t.Fatalf("Problem.code lists %v, which is no string", value)
		}

		listed[code] = true
	}

	return listed
}

// Every problem code the service sends is listed in the enum of Problem.code in api/openapi.yaml, and the enum lists
// no code that the service never sends: a client can switch over the codes of the contract and miss none.
func TestTheContractListsEveryProblemCode(t *testing.T) {
	t.Parallel()

	listed := listedCodes(t)
	emitted := emittedCodes(t)
	if len(emitted) == 0 {
		t.Fatal("found no constant named code... in the package")
	}

	for _, code := range slices.Sorted(maps.Keys(emitted)) {
		if !listed[code] {
			t.Errorf("%s (%s) is sent but not listed in the enum of Problem.code", code, emitted[code])
		}
	}

	for _, code := range slices.Sorted(maps.Keys(listed)) {
		if _, ok := emitted[code]; !ok {
			t.Errorf("Problem.code lists %s, which the service never sends", code)
		}
	}
}

// A session that ended while its request ran is answered like the request after it would be.
func TestASessionThatEndedDuringItsRequestIsUnauthenticated(t *testing.T) {
	t.Parallel()

	logs := testutil.NewLogCapture(t, observability.WithCorrelation)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/me/sessions", http.NoBody)
	rec := httptest.NewRecorder()

	operationErrorHandler(logs.Logger())(rec, req, fmt.Errorf("ending all sessions: %w", auth.ErrNoSession))

	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"code":"unauthenticated"`) {
		t.Errorf("answer = %d %s, want a 401 unauthenticated problem", rec.Code, rec.Body)
	}

	if len(logs.Entries()) != 0 {
		t.Errorf("logged %v, want nothing: that is no failure", logs.Entries())
	}
}

// An account that is deleted while its request is on its way has no session any more: the answer is the one that its
// next request would get, and nothing has failed.
func TestAUserDeletedDuringTheirRequestIsUnauthenticated(t *testing.T) {
	t.Parallel()

	logs := testutil.NewLogCapture(t, observability.WithCorrelation)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/admin/invites", http.NoBody)
	rec := httptest.NewRecorder()

	operationErrorHandler(logs.Logger())(rec, req, fmt.Errorf("issuing an invite: %w", store.ErrUserGone))

	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"code":"unauthenticated"`) {
		t.Errorf("answer = %d %s, want a 401 unauthenticated problem", rec.Code, rec.Body)
	}

	if entries := logs.Entries(); len(entries) != 0 {
		t.Errorf("log entries = %v, want none", entries)
	}
}
