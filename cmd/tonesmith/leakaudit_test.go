package main

import (
	"os"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// TestMain fails the run when a secret a test registered turns up in a captured log, a captured output stream or a
// recorded response.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithLeakAudit(m))
}
