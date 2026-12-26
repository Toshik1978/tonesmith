package testutil

import (
	_ "embed"
	"net/http"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers/legacy"
)

// sampleDocument describes a made-up API, for the tests of what a contract does with request bodies and cookies.
//
//go:embed testdata/sample.yaml
var sampleDocument []byte

// NewSampleContract is [NewContract] with sampleDocument in place of api/openapi.yaml.
func NewSampleContract(tb testing.TB, handler http.Handler, opts ...ContractOption) *Contract {
	tb.Helper()

	doc, err := openapi3.NewLoader().LoadFromData(sampleDocument)
	if err != nil {
		tb.Fatalf("loading the sample document: %v", err)
	}

	router, err := legacy.NewRouter(doc)
	if err != nil {
		tb.Fatalf("routing the sample document: %v", err)
	}

	return newContract(tb, handler, router, opts...)
}
