package testutil_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// recordingTB stands in for the test a contract belongs to, so a self-test can observe the failures the contract
// reports instead of failing itself.
type recordingTB struct {
	testing.TB

	mu     sync.Mutex
	failed []string
}

func (r *recordingTB) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.failed = append(r.failed, fmt.Sprintf(format, args...))
}

func (r *recordingTB) failures() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]string(nil), r.failed...)
}

// wantFailure checks that exactly one failure was reported and that it contains every fragment.
func wantFailure(t *testing.T, rec *recordingTB, fragments ...string) {
	t.Helper()

	failures := rec.failures()
	if len(failures) != 1 {
		t.Fatalf("got %d contract failures, want 1: %q", len(failures), failures)
	}

	for _, fragment := range fragments {
		if !strings.Contains(failures[0], fragment) {
			t.Errorf("failure does not mention %q: %s", fragment, failures[0])
		}
	}
}

// wantNoFailure checks that the contract reported nothing.
func wantNoFailure(t *testing.T, rec *recordingTB) {
	t.Helper()

	if failures := rec.failures(); len(failures) != 0 {
		t.Fatalf("unexpected contract failures: %q", failures)
	}
}

// respondWith is a handler that answers every request with the given status, content type and body.
func respondWith(status int, contentType, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}

		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
}

const validVersion = `{"version":"1.2.3","commit":"abc123","built_at":"2026-12-01T08:30:00Z"}`

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the response body: %v", err)
	}

	return string(body)
}

func TestContractAcceptsAConformingResponse(t *testing.T) {
	t.Parallel()

	rec := &recordingTB{TB: t}
	c := testutil.NewContract(rec, respondWith(http.StatusOK, "application/json", validVersion))

	resp := c.Get("/api/v1/version")

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}

	if got := readBody(t, resp); got != validVersion {
		t.Errorf("body = %q, want the handler's body, still readable after validation", got)
	}

	wantNoFailure(t, rec)
}

func TestContractWithAnOriginSendsTheHostOfThatOrigin(t *testing.T) {
	t.Parallel()

	var (
		mu    sync.Mutex
		hosts []string
	)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts = append(hosts, r.Host)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, validVersion)
	})

	rec := &recordingTB{TB: t}
	c := testutil.NewContract(rec, handler, testutil.WithOrigin("https://tonesmith.example.com"))

	c.Get("/api/v1/version")

	elsewhere := c.NewRequest(http.MethodGet, "/api/v1/version", nil)
	elsewhere.Host = "evil.example.net"
	c.Do(elsewhere)

	// A request that a test sends past the contract, through its client.
	direct, err := c.Client().Do(c.NewRequest(http.MethodGet, "/api/v1/version", nil))
	if err != nil {
		t.Fatalf("sending through the client: %v", err)
	}

	_ = direct.Body.Close()

	mu.Lock()
	defer mu.Unlock()

	want := []string{"tonesmith.example.com", "evil.example.net", "tonesmith.example.com"}
	if fmt.Sprint(hosts) != fmt.Sprint(want) {
		t.Errorf("hosts = %q, want %q: the host of the origin unless the request names another", hosts, want)
	}

	wantNoFailure(t, rec)
}

func TestContractCatchesAFieldOfTheWrongType(t *testing.T) {
	t.Parallel()

	rec := &recordingTB{TB: t}
	c := testutil.NewContract(rec, respondWith(http.StatusOK, "application/json",
		`{"version":123,"commit":"abc123","built_at":"2026-12-01T08:30:00Z"}`))

	c.Get("/api/v1/version")

	wantFailure(t, rec, "getVersion", "response")
}

func TestContractCatchesARequestBodyThatViolatesTheSpec(t *testing.T) {
	t.Parallel()

	rec := &recordingTB{TB: t}
	c := testutil.NewSampleContract(rec, respondWith(http.StatusNoContent, "", ""))

	c.JSON(http.MethodPost, "/api/v1/sample", map[string]string{"name": "Ada"})

	wantFailure(t, rec, "postSample", "request")
}

// The handler dates its cookies with its fake clock, which the wall clock has passed or will pass one day.
func TestContractKeepsACookieWhoseExpiryTheWallClockHasPassed(t *testing.T) {
	t.Parallel()

	cookie := http.Cookie{Name: "made_up", Value: "kept", Path: "/", Secure: true, HttpOnly: true}
	c := testutil.NewContract(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := cookie
		if r.URL.Query().Has("clear") {
			answer.MaxAge = -1
		} else {
			answer.Expires = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		}

		http.SetCookie(w, &answer)
	}))

	for _, step := range []struct {
		path string
		want int
	}{{path: "/", want: 1}, {path: "/?clear", want: 0}} {
		resp, err := c.Client().Do(c.NewRequest(http.MethodGet, step.path, nil))
		if err != nil {
			t.Fatalf("GET %s: %v", step.path, err)
		}

		_ = resp.Body.Close()

		if got := len(c.Client().Jar.Cookies(c.CookieURL())); got != step.want {
			t.Errorf("after GET %s the jar holds %d cookies, want %d", step.path, got, step.want)
		}
	}
}
