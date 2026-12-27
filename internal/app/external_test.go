package app_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/app"
	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/cfaccess"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/testutil"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeaccess"
)

// The settings alone turn Cloudflare Access into the login, and taking them away brings the built-in one back
// (001/FR-038).
func TestRunTakesTheLoginOfCloudflareAccessFromTheSettings(t *testing.T) {
	t.Parallel()

	databaseURL := testutil.ScratchDatabase(t)
	cfg := testConfig(databaseURL)
	cfg.ExternalAuth = config.ExternalAuthCloudflareAccess
	cfg.ExternalAuthTeam = fakeaccess.Team
	cfg.ExternalAuthAudience = fakeaccess.Audience
	cfg.ExternalAuthUsers = []string{"admin@example.com", "member@example.com"}

	access := fakeaccess.New(t, clock.RealClock{})
	r := startWithAccess(t, cfg, access.Transport())
	r.waitListening(t)

	base := "http://" + r.app.Addr()

	if status, body := send(t, http.MethodGet, base+"/api/v1/auth/options", "", ""); status != http.StatusUnauthorized {
		t.Errorf("a request without a token: status %d (%s), want 401", status, body)
	}

	status, body := send(t, http.MethodGet, base+"/api/v1/me", access.Token("member@example.com"), "")

	var me struct {
		Email        string `json:"email"`
		ExternalAuth bool   `json:"external_auth"`
	}

	if err := json.Unmarshal([]byte(body), &me); err != nil || status != http.StatusOK ||
		me.Email != "member@example.com" || !me.ExternalAuth {
		t.Errorf("GET /api/v1/me: status %d, %s (%v); want the member with an external login", status, body, err)
	}

	status, body = send(t, http.MethodPost, base+"/api/v1/me/delete", access.Token("member@example.com"),
		`{"confirm":"DELETE"}`)
	if status != http.StatusNoContent {
		t.Errorf("deleting the account without a password: status %d (%s), want 204", status, body)
	}

	if _, err := r.stop(t); err != nil {
		t.Fatalf("stopping: %v", err)
	}

	again := start(t, testConfig(databaseURL))
	again.waitListening(t)

	if status, body = send(t, http.MethodGet, "http://"+again.app.Addr()+"/api/v1/auth/options", "", ""); status !=
		http.StatusOK {
		t.Errorf("the built-in login without the settings: status %d (%s), want 200", status, body)
	}
}

// startWithAccess is [start] for an App that gets the keys of Access from transport.
func startWithAccess(t *testing.T, cfg config.Config, transport http.RoundTripper) *running {
	t.Helper()

	logs := testutil.NewLogCapture(t, observability.WithCorrelation)

	testutil.RegisterSecret(t, cfg.DatabaseURL.Reveal())
	testutil.RegisterEncryptionKeys(t, cfg.EncryptionKeys...)

	a, err := app.New(cfg, app.Deps{
		Logger:          logs.Logger(),
		Clock:           clock.RealClock{},
		Random:          clock.RealRandom{},
		Build:           buildinfo.Info{Version: "1"},
		AccessTransport: transport,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return runInBackground(t, a, logs)
}

// send sends a request to the public host, with token when there is one, and returns the status and the body.
func send(t *testing.T, method, url, token, body string) (int, string) {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("making the request: %v", err)
	}

	request.Host = publicHost
	request.Header.Set("Content-Type", "application/json")

	if token != "" {
		request.Header.Set(cfaccess.TokenHeader, token)
	}

	response := testutil.Send(t, request)

	defer func() { _ = response.Body.Close() }()

	answer, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("reading the answer: %v", err)
	}

	return response.StatusCode, string(answer)
}
