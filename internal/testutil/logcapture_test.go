package testutil_test

import (
	"testing"

	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestLogCaptureEntriesAndContains(t *testing.T) {
	t.Parallel()

	capture := testutil.NewLogCapture(t)
	capture.Logger().Info("first event", "user_id", "u-1")
	capture.Logger().Debug("second event", "count", 2)

	entries := capture.Entries()
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2: %s", len(entries), capture.String())
	}

	if entries[0]["msg"] != "first event" || entries[0]["user_id"] != "u-1" {
		t.Errorf("entries[0] = %v", entries[0])
	}

	if !capture.Contains("u-1") || !capture.Contains("second event") {
		t.Errorf("Contains missed present text: %s", capture.String())
	}

	if capture.Contains("absent-value") {
		t.Error("Contains found absent text")
	}
}

func TestLogCaptureUsesRedaction(t *testing.T) {
	t.Parallel()

	capture := testutil.NewLogCapture(t)
	capture.Logger().Info("event", "password", "hunter2")

	if capture.Contains("hunter2") {
		t.Errorf("captured output must be redacted like production: %s", capture.String())
	}

	if got := capture.Entries()[0]["password"]; got != observability.Redacted {
		t.Errorf("password = %v, want %q", got, observability.Redacted)
	}
}
