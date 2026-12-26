// Package testutil holds helpers shared by ToneSmith's tests.
package testutil

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/observability"
)

// LogCapture collects everything a logger writes so a test can inspect it. Its logger is built by the production
// factory, so output is redacted exactly as in production, and the leak audit of the package (see
// [RunWithLeakAudit]) checks all of it for registered secrets. It is safe for concurrent use.
type LogCapture struct {
	tb     testing.TB
	output *OutputCapture
	logger *slog.Logger
}

// NewLogCapture returns a capture whose logger records every level. Handler wrappers, for example one adding
// correlation IDs, are applied as in [observability.NewLogger].
func NewLogCapture(tb testing.TB, wrappers ...observability.HandlerWrapper) *LogCapture {
	tb.Helper()

	output := NewOutputCapture(tb, "log")

	return &LogCapture{
		tb: tb, output: output, logger: observability.NewLogger(output, slog.LevelDebug, wrappers...),
	}
}

// Logger returns the logger to inject into the code under test.
func (c *LogCapture) Logger() *slog.Logger { return c.logger }

// String returns the raw output captured so far.
func (c *LogCapture) String() string { return c.output.String() }

// Contains reports whether text appears anywhere in the captured output, keys and values alike.
func (c *LogCapture) Contains(text string) bool {
	return strings.Contains(c.String(), text)
}

// Entries decodes the captured output into one map per log entry, failing the test if a line is not JSON.
func (c *LogCapture) Entries() []map[string]any {
	c.tb.Helper()

	entries := make([]map[string]any, 0)

	for line := range strings.SplitSeq(c.String(), "\n") {
		if line == "" {
			continue
		}

		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			c.tb.Fatalf("captured log line is not JSON: %q: %v", line, err)
		}

		entries = append(entries, entry)
	}

	return entries
}
