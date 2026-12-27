package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const startedCookieName = "__Host-tonesmith_sign_in"

// withAuthenticator gives the user a confirmed authenticator. Its key is not needed: these tests give no code.
func (f *accountsFixture) withAuthenticator(t *testing.T, userID uuid.UUID) {
	t.Helper()

	f.exec(t, "INSERT INTO authenticators (user_id, created_at, confirmed_at) VALUES ($1, $2, $2)",
		userID, f.clock.Now())
}

// requireCodeStep fails unless resp says that a code is needed and sets nothing but the cookie of the started sign-in,
// which it returns.
func requireCodeStep(t *testing.T, f *accountsFixture, resp *http.Response) *http.Cookie {
	t.Helper()

	wantStatus(t, resp, http.StatusOK)

	var answer struct {
		Next string `json:"next"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil || answer.Next != "code" {
		t.Errorf("answer = %+v, %v; want next code", answer, err)
	}

	cookies := resp.Cookies()
	if len(cookies) != 1 || cookies[0].Name != startedCookieName || cookies[0].Value == "" {
		t.Fatalf("cookies = %+v, want just %s", cookies, startedCookieName)
	}

	cookie := cookies[0]
	testutil.RegisterSecret(t, cookie.Value)

	requireStepCookieShape(t, cookie, f.clock.Now().Add(10*time.Minute))

	return cookie
}

// requireStepCookieShape checks the attributes of the cookie of a started sign-in.
func requireStepCookieShape(t *testing.T, cookie *http.Cookie, expires time.Time) {
	t.Helper()

	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" ||
		!cookie.Expires.Equal(expires.Truncate(time.Second)) {
		t.Errorf("cookie = %+v, want an HttpOnly, Secure, SameSite=Lax cookie until %v", cookie, expires)
	}
}

// The password alone gives no session, and the cookie of the step opens nothing, also sent as the session cookie.
func TestSigningInWithAnAuthenticatorAsksForACode(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	f.signUp(t, browser(t, h))
	f.withAuthenticator(t, f.userID(t, adminEmail))
	f.exec(t, "DELETE FROM sessions")

	c := browser(t, h)
	cookie := requireCodeStep(t, f, signIn(c, adminEmail, goodPassword))

	wantProblem(t, c.Get("/api/v1/me"), http.StatusUnauthorized, "unauthenticated")

	req := c.NewRequest(http.MethodGet, "/api/v1/me", http.NoBody)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookie.Value})
	wantProblem(t, c.Do(req), http.StatusUnauthorized, "unauthenticated")

	if n := f.count(t, "SELECT count(*) FROM sessions"); n != 0 {
		t.Errorf("the password alone created %d sessions", n)
	}

	wantSignIns(t, h, map[string]float64{"code_required": 1})
}

func TestAResetLinkOfAnAccountWithAnAuthenticatorAsksForACode(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	_, memberID := a.join(t, memberEmail)
	a.f.withAuthenticator(t, memberID)
	link := shownLink(t, issueResetLink(a.admin, memberID))

	holder := browser(t, a.h)
	requireCodeStep(t, a.f, completeLink(holder, link.token(), memberName, newPassword))
	wantProblem(t, holder.Get("/api/v1/me"), http.StatusUnauthorized, "unauthenticated")

	if n := a.f.count(t, "SELECT count(*) FROM sessions WHERE user_id = $1", memberID); n != 0 {
		t.Errorf("the reset left %d sessions", n)
	}
}
