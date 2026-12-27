package testutil

import (
	"reflect"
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
