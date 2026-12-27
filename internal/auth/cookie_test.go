package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/auth"
)

const cookieToken = "test-session-token"

func cookieExpiry() time.Time { return time.Date(2027, 1, 8, 10, 0, 0, 0, time.UTC) }

// setCookieHeader returns the single Set-Cookie header write produced.
func setCookieHeader(t *testing.T, write func(http.ResponseWriter)) string {
	t.Helper()

	recorder := httptest.NewRecorder()
	write(recorder)

	headers := recorder.Result().Header.Values("Set-Cookie")
	if len(headers) != 1 {
		t.Fatalf("Set-Cookie headers = %q, want exactly one", headers)
	}

	return headers[0]
}

func TestSessionCookieName(t *testing.T) {
	t.Parallel()

	if got := auth.NewSessionCookie(false).Name(); got != "__Host-tonesmith_session" {
		t.Errorf("production cookie name = %q, want __Host-tonesmith_session", got)
	}

	if got := auth.NewSessionCookie(true).Name(); got != "tonesmith_session" {
		t.Errorf("DEV cookie name = %q, want tonesmith_session", got)
	}
}

// The sign-in that waits for a code has a cookie of its own, which is never read as a session.
func TestStartedSignInCookie(t *testing.T) {
	t.Parallel()

	if got := auth.NewStartedSignInCookie(false).Name(); got != "__Host-tonesmith_sign_in" {
		t.Errorf("production cookie name = %q, want __Host-tonesmith_sign_in", got)
	}

	got := setCookieHeader(t, func(w http.ResponseWriter) {
		auth.NewStartedSignInCookie(true).Set(w, cookieToken, cookieExpiry())
	})
	want := "tonesmith_sign_in=" + cookieToken + "; Path=/; Expires=Fri, 08 Jan 2027 10:00:00 GMT; HttpOnly; SameSite=Lax"

	if got != want {
		t.Errorf("Set-Cookie = %q, want %q", got, want)
	}
}

// The cookies of a sign-in at an identity provider and of an opened invite have names of their own, and drop the
// prefix and Secure in DEV mode like the session cookie.
func TestTheCookiesOfSigningInAtAProvider(t *testing.T) {
	t.Parallel()

	for name, cookie := range map[string]func(dev bool) auth.SessionCookie{
		"tonesmith_oidc_flow": auth.NewFlowCookie, "tonesmith_oidc_invite": auth.NewInviteCookie,
	} {
		for dev, want := range map[bool]string{
			false: "__Host-" + name + "=" + cookieToken +
				"; Path=/; Expires=Fri, 08 Jan 2027 10:00:00 GMT; HttpOnly; Secure; SameSite=Lax",
			true: name + "=" + cookieToken + "; Path=/; Expires=Fri, 08 Jan 2027 10:00:00 GMT; HttpOnly; SameSite=Lax",
		} {
			got := setCookieHeader(t, func(w http.ResponseWriter) { cookie(dev).Set(w, cookieToken, cookieExpiry()) })
			if got != want {
				t.Errorf("%s (DEV %t):\n Set-Cookie = %q\n want         %q", name, dev, got, want)
			}
		}
	}
}

func TestSessionCookieSet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		dev  bool
		want string
	}{
		{
			"production: __Host- prefix and Secure", false,
			"__Host-tonesmith_session=" + cookieToken +
				"; Path=/; Expires=Fri, 08 Jan 2027 10:00:00 GMT; HttpOnly; Secure; SameSite=Lax",
		},
		{
			"DEV: plain name, not Secure",
			true,
			"tonesmith_session=" + cookieToken + "; Path=/; Expires=Fri, 08 Jan 2027 10:00:00 GMT; HttpOnly; SameSite=Lax",
		},
	}

	for _, tt := range tests {
		got := setCookieHeader(t, func(w http.ResponseWriter) {
			auth.NewSessionCookie(tt.dev).Set(w, cookieToken, cookieExpiry())
		})
		if got != tt.want {
			t.Errorf("%s:\n Set-Cookie = %q\n want         %q", tt.name, got, tt.want)
		}
	}
}

func TestSessionCookieClear(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		dev  bool
		want string
	}{
		{
			"production", false,
			"__Host-tonesmith_session=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax",
		},
		{
			"DEV", true,
			"tonesmith_session=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
		},
	}

	for _, tt := range tests {
		got := setCookieHeader(t, auth.NewSessionCookie(tt.dev).Clear)
		if got != tt.want {
			t.Errorf("%s:\n Set-Cookie = %q\n want         %q", tt.name, got, tt.want)
		}
	}
}

func TestSessionCookieTokenReadsOnlyItsOwnName(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/me", http.NoBody)
	request.AddCookie(&http.Cookie{Name: "tonesmith_session", Value: "dev-token"})
	request.AddCookie(&http.Cookie{Name: "__Host-tonesmith_session", Value: cookieToken})

	if got, ok := auth.NewSessionCookie(false).Token(request); !ok || got != cookieToken {
		t.Errorf("production Token = %q, %v; want %q, true", got, ok, cookieToken)
	}

	if got, ok := auth.NewSessionCookie(true).Token(request); !ok || got != "dev-token" {
		t.Errorf("DEV Token = %q, %v; want dev-token, true", got, ok)
	}

	empty := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/me", http.NoBody)
	if got, ok := auth.NewSessionCookie(false).Token(empty); ok || got != "" {
		t.Errorf("Token without a cookie = %q, %v; want \"\", false", got, ok)
	}
}
