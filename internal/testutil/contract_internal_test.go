package testutil

import (
	"slices"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestOperationsSayWhetherTheyNeedASession(t *testing.T) {
	t.Parallel()

	doc, err := openapi3.NewLoader().LoadFromData([]byte(`
openapi: 3.0.3
info: { title: Sample, version: 1.0.0 }
security: [{ session: [] }]
paths:
  /b:
    get: { operationId: inherits, responses: { "200": { description: ok } } }
    post: { operationId: optsOut, security: [], responses: { "200": { description: ok } } }
  /a:
    get: { operationId: declares, security: [{ session: [] }], responses: { "200": { description: ok } } }
components:
  securitySchemes:
    session: { type: apiKey, in: cookie, name: session }
`))
	if err != nil {
		t.Fatalf("loading the document: %v", err)
	}

	got := operationsOf(doc)
	want := []ContractOperation{
		{ID: "declares", Method: "GET", Path: "/a", NeedsSession: true},
		{ID: "inherits", Method: "GET", Path: "/b", NeedsSession: true},
		{ID: "optsOut", Method: "POST", Path: "/b"},
	}

	if !slices.Equal(got, want) {
		t.Errorf("operations = %+v, want %+v", got, want)
	}
}
