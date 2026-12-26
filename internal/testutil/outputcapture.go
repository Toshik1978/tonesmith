package testutil

import (
	"bytes"
	"sync"
	"testing"
)

// OutputCapture collects what a command or a logger writes to one stream, such as the stdout or stderr of a CLI
// command, so a test can inspect it, while the leak audit of the package (see [RunWithLeakAudit]) checks all of it
// for registered secrets. It is an [io.Writer] that is safe for concurrent use, so a command may write to it while
// the test reads it.
type OutputCapture struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	audit  *leakAudit
	output *auditedOutput
}

// NewOutputCapture returns an empty capture of stream ("stdout", "stderr", ...), which names it in leak reports.
func NewOutputCapture(tb testing.TB, stream string) *OutputCapture {
	tb.Helper()

	if err := sharedAudit.requireRunning(); err != nil {
		tb.Fatalf("testutil: %v", err)
	}

	return newOutputCapture(sharedAudit, tb.Name(), stream)
}

// newOutputCapture returns an empty capture of stream, written in test, recorded with audit. The audit reads it
// only after the last test, so it sees everything however late it was written.
func newOutputCapture(audit *leakAudit, test, stream string) *OutputCapture {
	c := &OutputCapture{audit: audit}
	c.output = audit.recordOutput("the "+stream+" captured by "+test, c.String)

	return c
}

// Write appends p to the capture.
func (c *OutputCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.buf.Write(p) //nolint:wrapcheck // bytes.Buffer never fails
}

// String returns everything captured so far.
func (c *OutputCapture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.buf.String()
}

// AllowReturned registers values that the command under test writes to this stream by design, such as a one-time
// link that an operator command prints on stdout. They are allowed in this capture and nowhere else; each must already
// have been written to it.
func (c *OutputCapture) AllowReturned(tb testing.TB, values ...string) {
	tb.Helper()

	if err := c.returns(tb.Name(), values); err != nil {
		tb.Fatalf("testutil: %v", err)
	}
}

// returns registers values, by registeredBy, as legitimately written to this capture.
func (c *OutputCapture) returns(registeredBy string, values []string) error {
	return c.audit.registerReturnedIn(registeredBy, c.output, capturedOutput, values)
}
