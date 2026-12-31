package httpapi

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// A list over its maxItems is refused with a message that names the limit, as a string over its maxLength
// already is, and never repeats the entries.
func TestAListOverItsLimitIsRefusedWithTheLimit(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		schema *openapi3.Schema
		value  []any
		want   string
	}{
		"ten entries": {
			openapi3.NewArraySchema().WithItems(openapi3.NewStringSchema()).WithMaxItems(10),
			[]any{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"},
			"Use at most 10 items.",
		},
		"one entry": {
			openapi3.NewArraySchema().WithItems(openapi3.NewStringSchema()).WithMaxItems(1),
			[]any{"secret-1", "secret-2"},
			"Use at most 1 item.",
		},
		"no entry": {
			openapi3.NewArraySchema().WithItems(openapi3.NewStringSchema()).WithMaxItems(0),
			[]any{"secret-1"},
			"Use at most 0 items.",
		},
		"a string": {
			openapi3.NewStringSchema().WithMaxLength(3),
			nil,
			"Use at most 3 characters.",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var value any = tc.value
			if tc.value == nil {
				value = "four"
			}

			err := tc.schema.VisitJSON(value)

			schemaErr, ok := errors.AsType[*openapi3.SchemaError](err)
			if !ok {
				t.Fatalf("validation error = %v, want a schema error", err)
			}

			if got := schemaMessage(schemaErr); got != tc.want {
				t.Errorf("message = %q, want %q", got, tc.want)
			}
		})
	}
}

// Where one character or one entry is the least, an empty value is a missing one, and is refused
// as such.
func TestAnEmptyValueWhereOneIsNeededIsRefusedAsRequired(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		schema *openapi3.Schema
		value  any
		want   string
	}{
		"an empty text": {openapi3.NewStringSchema().WithMinLength(1), "", "This field is required."},
		"an empty list": {
			openapi3.NewArraySchema().WithItems(openapi3.NewStringSchema()).WithMinItems(1),
			[]any{},
			"This field is required.",
		},
		"a text that is too short": {
			openapi3.NewStringSchema().WithMinLength(12), "secret", "Use at least 12 characters.",
		},
		"no password at all": {openapi3.NewStringSchema().WithMinLength(12), "", "Use at least 12 characters."},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			schemaErr, ok := errors.AsType[*openapi3.SchemaError](tc.schema.VisitJSON(tc.value))
			if !ok {
				t.Fatal("the value was not refused with a schema error")
			}

			if got := schemaMessage(schemaErr); got != tc.want {
				t.Errorf("message = %q, want %q", got, tc.want)
			}
		})
	}
}

// sampleDocument describes a made-up operation with a path parameter, a query parameter and a body, for the tests of
// the rules that every operation is held to.
//
//go:embed testdata/sample.yaml
var sampleDocument []byte

// sampleValidator returns a validator for sampleDocument.
func sampleValidator(t *testing.T) *requestValidator {
	t.Helper()

	doc, err := openapi3.NewLoader().LoadFromData(sampleDocument)
	if err != nil {
		t.Fatalf("loading the sample document: %v", err)
	}

	sample, err := newContract(doc)
	if err != nil {
		t.Fatalf("newContract: %v", err)
	}

	return &requestValidator{
		router: sample.router, options: sample.options, logger: testutil.NewLogCapture(t).Logger(),
	}
}

// sampleRequest returns a POST of the JSON body to target.
func sampleRequest(t *testing.T, target, body string) *http.Request {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	return req
}

// A request that breaks the document is refused with a problem that names the fields at fault and never repeats a
// value, and the operation is not reached.
func TestARequestThatBreaksTheDocumentIsRefusedWithItsFields(t *testing.T) {
	t.Parallel()

	limited := limitBodies(func(*http.Request) int64 { return 0 })
	validator := limited(sampleValidator(t).middleware(http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) { t.Error("the operation was reached") },
	)))

	streamed := sampleRequest(t, "/players", "")
	streamed.Body = io.NopCloser(strings.NewReader(`{"name":"` + strings.Repeat("a", MaxRequestBodyBytes) + `"}`))
	streamed.ContentLength = -1 // unknown length, as with chunked transfer encoding

	tests := map[string]struct {
		req    *http.Request
		status int
		field  string
	}{
		"a missing field":         {sampleRequest(t, "/players", `{}`), http.StatusBadRequest, "name"},
		"a value that is long":    {sampleRequest(t, "/players", `{"name":"planted-value-0123456789"}`), 400, "name"},
		"a query out of range":    {sampleRequest(t, "/players?limit=201", `{"name":"Ada"}`), 400, "limit"},
		"a query of a wrong type": {sampleRequest(t, "/players?limit=many", `{"name":"Ada"}`), 400, "limit"},
		"malformed JSON":          {sampleRequest(t, "/players", `{"name":`), http.StatusBadRequest, ""},
		"a streamed long body":    {streamed, http.StatusRequestEntityTooLarge, ""},
	}

	for name, tc := range tests {
		rec := httptest.NewRecorder()
		validator.ServeHTTP(rec, tc.req)

		var problem gen.Problem
		if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil {
			t.Fatalf("%s: decoding %q: %v", name, rec.Body.String(), err)
		}

		var field string
		if problem.Errors != nil && len(*problem.Errors) == 1 {
			field = (*problem.Errors)[0].Field
		}

		if rec.Code != tc.status || field != tc.field || strings.Contains(rec.Body.String(), "planted-value") {
			t.Errorf("%s: answer = %d %s, want %d for the field %q", name, rec.Code, rec.Body, tc.status, tc.field)
		}
	}
}

// A body can break the document in as many places as it has bytes, and anybody can send one. Only the first is
// reported,
// so that such a body costs no more than a valid one.
func TestABodyFullOfErrorsGetsAShortAnswer(t *testing.T) {
	t.Parallel()

	body := `{"name":"Ada","guitars":[1` + strings.Repeat(",1", 1000) + `]}`
	rec := httptest.NewRecorder()
	sampleValidator(t).middleware(http.NotFoundHandler()).ServeHTTP(rec, sampleRequest(t, "/players", body))

	if rec.Code != http.StatusBadRequest || rec.Body.Len() > 1000 {
		t.Errorf("answer = %d with %d bytes, want 400 with one field", rec.Code, rec.Body.Len())
	}
}

// A member that the schema of a request body does not declare is refused by the validator, in any spelling and at any
// depth: the schemas say `additionalProperties: false`, and the validator in use honours it.
func TestAMemberThatTheSchemaDoesNotDeclareIsRefused(t *testing.T) {
	t.Parallel()

	validator := sampleValidator(t)

	tests := map[string]struct {
		body    string
		refused bool
	}{
		"the declared members only":        {`{"name":"Ada","guitars":[{"model":"Example"}]}`, false},
		"an unknown member":                {`{"name":"Ada","admin":true}`, true},
		"a member in another case":         {`{"name":"Ada","Name":"Grace"}`, true},
		"an unknown member of a list item": {`{"name":"Ada","guitars":[{"model":"Example","Model":"x"}]}`, true},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			req := sampleRequest(t, "/players", tc.body)

			reached := false
			rec := httptest.NewRecorder()

			validator.middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached = true

				w.WriteHeader(http.StatusOK)
			})).ServeHTTP(rec, req)

			if tc.refused {
				if rec.Code != http.StatusBadRequest || reached {
					t.Errorf(
						"status = %d, reached = %v, want 400 and the operation not reached:\n%s",
						rec.Code,
						reached,
						rec.Body,
					)
				}

				if !strings.Contains(rec.Body.String(), "invalid_request") {
					t.Errorf("body = %s, want the code invalid_request", rec.Body)
				}

				return
			}

			if rec.Code != http.StatusOK || !reached {
				t.Errorf("status = %d, reached = %v, want the operation reached:\n%s", rec.Code, reached, rec.Body)
			}
		})
	}
}

// Every object of a JSON request body, however deep, says `additionalProperties: false`, so that no request can carry
// a member that the document does not name. A schema shared with a response says it too: a response has only the
// members it names.
func TestEveryObjectOfARequestBodyRefusesUnknownMembers(t *testing.T) {
	t.Parallel()

	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("GetSpec: %v", err)
	}

	var open []string

	for path, item := range doc.Paths.Map() {
		for method, operation := range item.Operations() {
			if operation.RequestBody == nil || operation.RequestBody.Value == nil {
				continue
			}

			schema := operation.RequestBody.Value.Content.Get("application/json")
			if schema == nil {
				continue
			}

			open = appendOpenObjects(open, method+" "+path, schema.Schema, map[*openapi3.Schema]bool{})
		}
	}

	// The answer of a device goes to the passkey library as it is: no member of it is bound to a field, and no schema
	// could keep up with what a browser may put into it.
	open = slices.DeleteFunc(open, func(place string) bool {
		return place == "POST /api/v1/auth/passkey/finish.credential" || place == "POST /api/v1/me/passkeys.credential"
	})

	slices.Sort(open)

	if len(open) > 0 {
		t.Errorf("objects of request bodies that accept members they do not name:\n%s", strings.Join(open, "\n"))
	}
}

// appendOpenObjects appends to out the place of each object under ref that does not refuse unknown members.
func appendOpenObjects(out []string, place string, ref *openapi3.SchemaRef, seen map[*openapi3.Schema]bool) []string {
	if ref == nil || ref.Value == nil || seen[ref.Value] {
		return out
	}

	seen[ref.Value] = true

	schema := ref.Value
	if schema.Type.Is("object") && (schema.AdditionalProperties.Has == nil || *schema.AdditionalProperties.Has) {
		out = append(out, place)
	}

	for name, property := range schema.Properties {
		out = appendOpenObjects(out, place+"."+name, property, seen)
	}

	for _, part := range schema.AllOf {
		out = appendOpenObjects(out, place+" (allOf)", part, seen)
	}

	return appendOpenObjects(out, place+"[]", schema.Items, seen)
}

// Reading the API document costs more than most tests do, so a process reads it once, whatever number of handlers it
// builds.
func TestTheHandlersOfAProcessShareTheAPIDocument(t *testing.T) {
	t.Parallel()

	first, err := newRequestValidator(testutil.NewLogCapture(t).Logger())
	if err != nil {
		t.Fatalf("newRequestValidator: %v", err)
	}

	second, err := newRequestValidator(testutil.NewLogCapture(t).Logger())
	if err != nil {
		t.Fatalf("newRequestValidator: %v", err)
	}

	if first.router != second.router || first.options != second.options {
		t.Error("the second handler read the API document again")
	}

	if first.logger == second.logger {
		t.Error("the handlers share a logger, want each to log to its own")
	}
}
