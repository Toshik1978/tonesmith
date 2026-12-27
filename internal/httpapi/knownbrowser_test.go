package httpapi_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// failSignIns gets the password of the administrator wrong five times in c, which blocks what c is counted by.
func failSignIns(t *testing.T, c *testutil.Contract) {
	t.Helper()

	for range 5 {
		wantProblem(t, signIn(c, adminEmail, wrongPassword), http.StatusUnauthorized, "invalid_credentials")
	}

	wantProblem(t, signIn(c, adminEmail, goodPassword), http.StatusTooManyRequests, "throttled")
}

// Whoever knows an address can block its password sign-in everywhere but in the browsers its owner used before, and
// such a browser gets no more guesses than anybody else.
func TestABlockedAccountStillSignsInFromAKnownBrowser(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	f.browsers = auth.NewKnownBrowsers(newKeyring(t))
	h := f.harness(t, adminEmail)

	own := browser(t, h)
	f.signUp(t, own)

	marked := getMeCookies(t, own)
	i := slices.IndexFunc(marked, func(c *http.Cookie) bool { return c.Name == "__Host-tonesmith_browser" })

	if i < 0 || !marked[i].HttpOnly || !marked[i].Secure ||
		!marked[i].Expires.Equal(startedAt().Add(365*24*time.Hour)) {
		t.Fatalf("cookies = %+v, want the mark of a known browser for a year", marked)
	}

	if again := getMeCookies(t, own); len(again) != 0 {
		t.Errorf("a marked browser got the cookies %+v, want none", again)
	}

	wantStatus(t, signOut(own), http.StatusNoContent)
	failSignIns(t, browser(t, h))
	wantStatus(t, signIn(own, adminEmail, goodPassword), http.StatusNoContent)
	wantProblem(t, signIn(browser(t, h), adminEmail, goodPassword), http.StatusTooManyRequests, "throttled")

	wantStatus(t, signOut(own), http.StatusNoContent)
	failSignIns(t, own)
}

func getMeCookies(t *testing.T, c *testutil.Contract) []*http.Cookie {
	t.Helper()

	resp := c.Get("/api/v1/me")
	wantStatus(t, resp, http.StatusOK)

	return resp.Cookies()
}
