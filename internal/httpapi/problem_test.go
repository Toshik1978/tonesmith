package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestOperationErrorsBecomeInternalErrorProblemsWithoutDetails(t *testing.T) {
	t.Parallel()

	logs := testutil.NewLogCapture(t, observability.WithCorrelation)
	req := httptest.NewRequestWithContext(
		observability.WithCorrelationID(t.Context(), "req-1"), http.MethodGet, "/api/v1/version", http.NoBody,
	)
	rec := httptest.NewRecorder()

	operationErrorHandler(logs.Logger())(rec, req, errors.New("query failed: connection refused"))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}

	if strings.Contains(rec.Body.String(), "connection refused") {
		t.Errorf("the problem leaks the error: %s", rec.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding %q: %v", rec.Body.String(), err)
	}

	if body["code"] != "internal_error" || body["correlation_id"] != "req-1" {
		t.Errorf("problem = %v, want code internal_error and correlation_id req-1", body)
	}

	entries := logs.Entries()
	if len(entries) != 1 || entries[0]["msg"] != "operation failed" ||
		entries[0]["error"] != "query failed: connection refused" || entries[0]["correlation_id"] != "req-1" {
		t.Errorf("log entries = %v, want one \"operation failed\" entry with the error and correlation ID", entries)
	}
}
