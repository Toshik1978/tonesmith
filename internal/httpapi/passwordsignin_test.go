package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the answers while password sign-in is off: passwords are neither offered nor accepted,
// and nothing that needs one is issued (001/FR-034).

func TestSignInOptionsFollowThePasswordSignInSwitch(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	c := browser(t, f.harness(t, "admin@example.com"))

	for _, on := range []bool{false, true} {
		testutil.SetPasswordSignIn(t, f.pool, on)

		var got map[string]any

		resp := c.Get("/api/v1/auth/options")
		wantStatus(t, resp, http.StatusOK)
		decodeBody(t, resp, &got)

		if got["password_sign_in"] != any(on) {
			t.Errorf("options = %v, want password_sign_in %t", got, on)
		}
	}
}

func TestPasswordUsesAreRefusedWhilePasswordSignInIsOff(t *testing.T) { //nolint:tparallel // answered already
	t.Parallel()

	a := newAdministration(t)
	signedInMember, member := a.join(t, memberEmail)
	invite := shownLink(t, createInvite(a.admin, "newcomer@example.com"))
	reset := shownLink(t, issueResetLink(a.admin, member))
	visitor := browser(t, a.h)

	testutil.SetPasswordSignIn(t, a.f.pool, false)

	for name, resp := range map[string]*http.Response{
		"signing in":            signIn(visitor, memberEmail, goodPassword),
		"signing in as nobody":  signIn(visitor, "nobody@example.com", goodPassword),
		"changing the password": changePassword(signedInMember, goodPassword, "another long passphrase"),
		"completing a reset":    completeLink(visitor, reset.token(), memberName, "another long passphrase"),
		"joining with one":      completeLink(visitor, invite.token(), "Newcomer", "another long passphrase"),
		"issuing a reset link":  issueResetLink(a.admin, member),
		"signing in again":      signIn(visitor, memberEmail, goodPassword),
	} {
		t.Run(name, func(t *testing.T) {
			wantProblem(t, resp, http.StatusForbidden, "password_sign_in_off")
		})
	}

	// The sign-ins are counted as refused, not as failures.
	if got := signIns(t, a.h.metrics.Registry())["refused"]; got != 3 {
		t.Errorf("refused sign-ins = %v, want 3", got)
	}

	a.f.clock.Advance(10 * time.Minute)
	wantProblem(t, deleteAccount(signedInMember, goodPassword), http.StatusForbidden, "reconfirmation_required")
}

// A sign-in that waits for a code, started before password sign-in was turned off, is not finished.
func TestTheCodeStepIsRefusedWhilePasswordSignInIsOff(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail)
	f.signUp(t, browser(t, h))
	f.withAuthenticator(t, f.userID(t, adminEmail))

	c := browser(t, h)
	requireCodeStep(t, f, signIn(c, adminEmail, goodPassword))
	testutil.SetPasswordSignIn(t, f.pool, false)

	resp := finishWithCode(c, "123456")
	wantProblem(t, resp, http.StatusForbidden, "password_sign_in_off")

	if got := signInsBy(t, h.metrics.Registry(), "code")["refused"]; got != 1 {
		t.Errorf("refused codes = %v, want 1", got)
	}
}
