package oidc_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// errHungCallWithoutTimeout is what a [hungCallProbe] answers a call that lacks the configured timeout.
var errHungCallWithoutTimeout = errors.New("the hung call does not carry the configured timeout")

// hungCallProbe is for the tests about the request timeout. It wraps the HTTP transport of the verifier so that the
// timeout applies to the one call that hangs and to nothing else: every other request is passed on without the
// deadline and the cancellation the client's timeout gave it, so a loaded machine cannot make a healthy request time
// out, which would change what the test sees. The hung call is checked instead of being timed: it must carry a
// deadline no further away than the configured timeout, which no slowness of the machine can break, and it is
// counted here, as a request that timed out in the TLS handshake never reaches the fake provider.
type hungCallProbe struct {
	// path is the URL path of the call that hangs.
	path string
	// timeout is the request timeout the verifier is configured with.
	timeout time.Duration

	mu       sync.Mutex
	requests int
	problems []string
}

// around returns next with the probe in front of it.
func (p *hungCallProbe) around(next http.RoundTripper) http.RoundTripper {
	return probeTransport{probe: p, next: next}
}

// calls is how many requests to the hung path were made.
func (p *hungCallProbe) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.requests
}

// problem is what is wrong with the hung calls, or empty.
func (p *hungCallProbe) problem() string {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.problems) == 0 {
		return ""
	}

	return p.problems[0]
}

func (p *hungCallProbe) record(problem string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.problems = append(p.problems, problem)
}

type probeTransport struct {
	probe *hungCallProbe
	next  http.RoundTripper
}

func (t probeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path != t.probe.path {
		healthy := req.Clone(context.WithoutCancel(req.Context()))
		// The client's timeout also closes this channel, for transports older than request contexts.
		healthy.Cancel = nil //nolint:staticcheck // SA1019: the timeout is stripped in both of its forms.

		return t.next.RoundTrip(healthy) //nolint:wrapcheck // a transport passes the error on
	}

	t.probe.mu.Lock()
	t.probe.requests++
	t.probe.mu.Unlock()

	deadline, ok := req.Context().Deadline()

	switch {
	case !ok:
		t.probe.record("the call has no deadline")
	case time.Until(deadline) > t.probe.timeout:
		t.probe.record(fmt.Sprintf("the call's deadline is %v away, beyond the configured timeout of %v",
			time.Until(deadline).Round(time.Millisecond), t.probe.timeout))
	default:
		return t.next.RoundTrip(req) //nolint:wrapcheck // a transport passes the error on
	}

	return nil, errHungCallWithoutTimeout
}
