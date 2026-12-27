package testutil

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestOperationsSayWhetherTheyNeedASessionAndWhatTheyTake(t *testing.T) {
	t.Parallel()

	doc, err := openapi3.NewLoader().LoadFromFile("testdata/operations.yaml")
	if err != nil {
		t.Fatalf("loading the document: %v", err)
	}

	got := operationsOf(doc)
	want := []ContractOperation{
		{ID: "declares", Method: "GET", Path: "/a", NeedsSession: true},
		{ID: "inherits", Method: "GET", Path: "/b", NeedsSession: true, Parameters: []string{"ExpectedUser"}},
		{ID: "optsOut", Method: "POST", Path: "/b"},
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("operations = %+v, want %+v", got, want)
	}
}

// The audit learns what a response shows once from the name of its schema, so a schema that no operation answers with,
// after a renaming for instance, would silently end the search for its secrets.
func TestTheSchemasThatShowASecretAreAnswersOfTheDocument(t *testing.T) {
	t.Parallel()

	// The document that the other tests share: reading it a second time would write the formats of the library, which
	// nothing guards, while another test reads it for the first time.
	loadedSpec.once.Do(loadSpec)

	if loadedSpec.err != nil {
		t.Fatalf("loadSpec: %v", loadedSpec.err)
	}

	doc := loadedSpec.doc

	answered := map[string]bool{}

	for _, item := range doc.Paths.Map() {
		for _, operation := range item.Operations() {
			for status := range operation.Responses.Map() {
				if code, err := strconv.Atoi(status); err == nil {
					answered[returnedSchema(operation, code)] = true
				}
			}
		}
	}

	for _, schema := range []string{"IssuedLink", "AuthenticatorSetup", "RecoveryCodes"} {
		if !answered[schema] {
			t.Errorf("no operation of api/openapi.yaml answers with %s", schema)
		}
	}
}
