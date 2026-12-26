package testutil

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"
)

// fetchTimeout bounds one request of Fetch.
const fetchTimeout = 10 * time.Second

// Fetch sends a request with method to url through [Send], so that the leak audit sees the response, and returns
// its status and body.
func Fetch(tb testing.TB, method, url string) (int, string) {
	tb.Helper()

	return FetchAt(tb, method, url, "")
}

// FetchAt is [Fetch] with host as the Host of the request, as a reverse proxy passes on the host that the client
// asked for to the listener at url. An empty host is the host of url.
func FetchAt(tb testing.TB, method, url, host string) (int, string) {
	tb.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, method, url, http.NoBody)
	if err != nil {
		tb.Fatalf("building %s %s: %v", method, url, err)
	}

	req.Host = host

	resp := Send(tb, req) //nolint:bodyclose // Send has read the body in full.

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		tb.Fatalf("reading the body of %s %s: %v", method, url, err)
	}

	return resp.StatusCode, string(body)
}
