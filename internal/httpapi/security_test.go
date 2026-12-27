package httpapi_test

import (
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/authelia/otp/totp"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what users do with an authenticator app through the API, how it takes part in signing
// in, and how an administrator removes a lost one: 001/FR-017, 001/FR-018, 001/FR-019, 001/FR-020, 001/FR-021.

const (
	securityPath      = "/api/v1/me/security"
	authenticatorPath = "/api/v1/me/authenticator"
	confirmPath       = "/api/v1/me/authenticator/confirm"
	recoveryPath      = "/api/v1/me/authenticator/recovery-codes"
	codeStepPath      = "/api/v1/auth/sign-in/code"
	qrPrefix          = "data:image/png;base64,"
	// timeStep is the life of one code of an authenticator app.
	timeStep = 30 * time.Second
)

type authenticatorSetup struct {
	Key    string `json:"key"`
	QRCode string `json:"qr_code"` //nolint:tagliatelle // The name of the contract.
}

type recoveryCodes struct {
	Codes []string `json:"codes"`
}

type accountSecurity struct {
	Authenticator *struct {
		AddedAt           time.Time `json:"added_at"`
		RecoveryCodesLeft int       `json:"recovery_codes_left"`
	} `json:"authenticator"`
	Passkeys          []passkeyView `json:"passkeys"`
	PasskeysAvailable bool          `json:"passkeys_available"`
	PasswordRemovable bool          `json:"password_removable"`
}

type codeAccepted struct {
	RecoveryCodeUsed  bool `json:"recovery_code_used"`
	RecoveryCodesLeft int  `json:"recovery_codes_left"`
}

// decodeSecret checks the status of an answer that shows a secret once, and that no cache may keep it, and decodes it.
func decodeSecret(t *testing.T, resp *http.Response, status int, v any) {
	t.Helper()

	wantStatus(t, resp, status)

	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store: the answer holds a secret", got)
	}

	decodeBody(t, resp, v)
}

func startSetup(t *testing.T, c *testutil.Contract) authenticatorSetup {
	t.Helper()

	var setup authenticatorSetup
	decodeSecret(t, c.JSON(http.MethodPost, authenticatorPath, nil), http.StatusCreated, &setup)

	return setup
}

// appCode returns the code that the authenticator app with key shows now.
func (f *accountsFixture) appCode(t *testing.T, key string) string {
	t.Helper()

	code, err := totp.GenerateCode(key, f.clock.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	return code
}

func confirmCode(c *testutil.Contract, code string) *http.Response {
	return c.JSON(http.MethodPost, confirmPath, map[string]string{"code": code})
}

func finishWithCode(c *testutil.Contract, code string) *http.Response {
	return c.JSON(http.MethodPost, codeStepPath, map[string]string{"code": code})
}

// app is an authenticator app as a test holds it: the key and the recovery codes its setup showed.
type app struct {
	key   string
	codes []string
}

// setUpApp gives the user of c a confirmed authenticator app and moves the clock on, so that its next code is one the
// service has not accepted yet.
func (f *accountsFixture) setUpApp(t *testing.T, c *testutil.Contract) app {
	t.Helper()

	setup := startSetup(t, c)

	var codes recoveryCodes
	decodeSecret(t, confirmCode(c, f.appCode(t, setup.Key)), http.StatusOK, &codes)

	if len(codes.Codes) != 10 {
		t.Fatalf("recovery codes = %d, want ten", len(codes.Codes))
	}

	f.clock.Advance(timeStep)

	return app{key: setup.Key, codes: codes.Codes}
}

func securityOf(t *testing.T, c *testutil.Contract) accountSecurity {
	t.Helper()

	resp := c.Get(securityPath)
	wantStatus(t, resp, http.StatusOK)

	var got accountSecurity
	decodeBody(t, resp, &got)

	return got
}

// wantNoApp fails the test when the account of c says that it has an authenticator app.
func wantNoApp(t *testing.T, c *testutil.Contract) {
	t.Helper()

	if got := securityOf(t, c); got.Authenticator != nil {
		t.Errorf("security = %+v, want no authenticator", got.Authenticator)
	}

	if getMe(t, c).HasAuthenticator {
		t.Error("has_authenticator = true, want false")
	}
}

// startSignIn signs in with the password in a new browser, which it returns waiting for a code, with the cookie of the
// step.
func startSignIn(t *testing.T, a *administration, email, password string) (*testutil.Contract, *http.Cookie) {
	t.Helper()

	c := browser(t, a.h)

	return c, requireCodeStep(t, a.f, signIn(c, email, password))
}

// wantSignedInByCode checks that resp, the answer to a code, replaces the cookie of the step with a session cookie.
func wantSignedInByCode(t *testing.T, c *testutil.Contract, resp *http.Response, want codeAccepted) {
	t.Helper()

	wantStatus(t, resp, http.StatusOK)

	cookies := map[string]*http.Cookie{}
	for _, cookie := range resp.Cookies() {
		cookies[cookie.Name] = cookie
	}

	if len(cookies) != 2 || cookies[sessionCookieName] == nil || cookies[sessionCookieName].Value == "" {
		t.Fatalf("cookies = %+v, want a session cookie and the cookie of the step removed", resp.Cookies())
	}

	wantStepCookieRemoved(t, cookies[startedCookieName])

	var got codeAccepted
	decodeBody(t, resp, &got)

	if got != want {
		t.Errorf("answer = %+v, want %+v", got, want)
	}

	wantStatus(t, c.Get(mePath), http.StatusOK)
}

func wantStepCookieRemoved(t *testing.T, cookie *http.Cookie) {
	t.Helper()

	if cookie == nil || cookie.Value != "" || cookie.MaxAge >= 0 || !cookie.Secure || cookie.Path != "/" {
		t.Errorf("cookie of the step = %+v, want it removed", cookie)
	}
}

// wantSignInExpired checks the one answer to a code without a sign-in that waits for it, and returns it.
func wantSignInExpired(t *testing.T, resp *http.Response) problem {
	t.Helper()

	p := wantProblem(t, resp, http.StatusUnauthorized, "sign_in_expired")

	cookies := resp.Cookies()
	if len(cookies) != 1 || cookies[0].Name != startedCookieName {
		t.Fatalf("cookies = %+v, want just the cookie of the step removed", cookies)
	}

	wantStepCookieRemoved(t, cookies[0])

	return p
}

// codeSignIns returns the sign-ins with a code counted, by outcome, leaving out those that never happened.
func codeSignIns(t *testing.T, h harness) map[string]float64 {
	t.Helper()

	return signInsBy(t, h.metrics.Registry(), "code")
}

// wantListedWithApp checks what the list of users says of the administrator's authenticator app.
func wantListedWithApp(t *testing.T, a *administration, want bool) {
	t.Helper()

	if list, _ := a.list(t); list.Users[0]["has_authenticator"] != any(want) {
		t.Errorf("listed with has_authenticator %v, want %v", list.Users[0]["has_authenticator"], want)
	}
}

// A setup that waits for its first code is no authenticator app.
func TestAWaitingSetupIsNoAuthenticatorApp(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	wantNoApp(t, a.admin)

	resp := a.admin.Get(securityPath)
	wantStatus(t, resp, http.StatusOK)

	body, err := io.ReadAll(resp.Body)
	if err != nil || strings.TrimSpace(string(body)) !=
		`{"authenticator":null,"passkeys":[],"passkeys_available":true,"password_removable":false}` {
		t.Errorf("security = %s, %v; want the authenticator null and no passkey", body, err)
	}

	setup := startSetup(t, a.admin)
	if setup.Key == "" || !strings.HasPrefix(setup.QRCode, qrPrefix) || len(setup.QRCode) == len(qrPrefix) {
		t.Fatalf("setup = %+v, want a key and a PNG as a data: address", setup)
	}

	wantNoApp(t, a.admin)
	wantListedWithApp(t, a, false)
}

// The key and the recovery codes are in the answers to the start and the confirmation alone, and the confirmation ends
// the other sessions.
func TestConfirmingAnAuthenticator(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	other := signedIn(t, a.h, adminEmail, goodPassword)
	set := a.f.setUpApp(t, a.admin)

	got := securityOf(t, a.admin)
	if got.Authenticator == nil || !got.Authenticator.AddedAt.Equal(a.f.clock.Now().Add(-timeStep)) ||
		got.Authenticator.RecoveryCodesLeft != 10 {
		t.Errorf("security = %+v, want the authenticator added at the confirmation, with ten codes", got.Authenticator)
	}

	if !getMe(t, a.admin).HasAuthenticator {
		t.Error("has_authenticator = false, want true")
	}

	wantListedWithApp(t, a, true)
	wantProblem(t, other.Get(mePath), http.StatusUnauthorized, "unauthenticated")

	for _, secret := range append([]string{set.key}, set.codes...) {
		if a.h.logs.Contains(secret) {
			t.Error("the key or a recovery code is in the log")
		}
	}
}

func TestSigningInWithACodeOfTheAppOrARecoveryCode(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	set := a.f.setUpApp(t, a.admin)

	c, _ := startSignIn(t, a, adminEmail, goodPassword)

	// Five digits are never a code of the app, and no recovery code either.
	resp := finishWithCode(c, "12345")
	wantProblem(t, resp, http.StatusUnauthorized, "invalid_code")

	if len(resp.Cookies()) != 0 {
		t.Errorf("a wrong code set cookies %v", resp.Cookies())
	}

	wantProblem(t, c.Get(mePath), http.StatusUnauthorized, "unauthenticated")
	wantSignedInByCode(t, c, finishWithCode(c, a.f.appCode(t, set.key)), codeAccepted{RecoveryCodesLeft: 10})

	recovery, _ := startSignIn(t, a, adminEmail, goodPassword)
	wantSignedInByCode(t, recovery, finishWithCode(recovery, strings.ToLower(set.codes[0])),
		codeAccepted{RecoveryCodeUsed: true, RecoveryCodesLeft: 9})

	again, _ := startSignIn(t, a, adminEmail, goodPassword)
	wantProblem(t, finishWithCode(again, set.codes[0]), http.StatusUnauthorized, "invalid_code")

	if got := securityOf(t, c).Authenticator; got == nil || got.RecoveryCodesLeft != 9 {
		t.Errorf("security = %+v, want nine recovery codes left", got)
	}

	want := map[string]float64{"success": 2, "invalid_credentials": 2}
	if got := codeSignIns(t, a.h); !maps.Equal(got, want) {
		t.Errorf("sign-ins with a code counted = %v, want %v", got, want)
	}

	// A browser that is signed in gets the new session in place of its own.
	sessions := a.f.count(t, "SELECT count(*) FROM sessions")
	wantStatus(t, signIn(recovery, adminEmail, goodPassword), http.StatusOK)
	wantSignedInByCode(t, recovery, finishWithCode(recovery, set.codes[1]),
		codeAccepted{RecoveryCodeUsed: true, RecoveryCodesLeft: 8})

	if n := a.f.count(t, "SELECT count(*) FROM sessions"); n != sessions {
		t.Errorf("%d sessions after signing in again, want %d", n, sessions)
	}
}

// A code without a sign-in that waits for it has one answer, whatever the reason: no cookie, a made-up one, one whose
// time is over and one that was finished. The code itself is not looked at.
func TestACodeWithoutASignInThatWaitsIsRefused(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	set := a.f.setUpApp(t, a.admin)

	none := wantSignInExpired(t, finishWithCode(browser(t, a.h), set.codes[0]))

	made := browser(t, a.h)
	req := made.NewRequest(http.MethodPost, codeStepPath, strings.NewReader(`{"code":"123456"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: startedCookieName, Value: "a-made-up-token-of-a-started-sign-in"})
	forged := wantSignInExpired(t, made.Do(req))

	late, _ := startSignIn(t, a, adminEmail, goodPassword)
	a.f.clock.Advance(10 * time.Minute)
	expired := wantSignInExpired(t, finishWithCode(late, a.f.appCode(t, set.key)))

	done, cookie := startSignIn(t, a, adminEmail, goodPassword)
	wantSignedInByCode(t, done, finishWithCode(done, a.f.appCode(t, set.key)), codeAccepted{RecoveryCodesLeft: 10})

	replay := browser(t, a.h)
	req = replay.NewRequest(http.MethodPost, codeStepPath, strings.NewReader(`{"code":"`+set.codes[1]+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: startedCookieName, Value: cookie.Value})
	used := wantSignInExpired(t, replay.Do(req))

	for _, other := range []problem{forged, expired, used} {
		if other.Title != none.Title || other.Detail != none.Detail || other.Detail == "" {
			t.Errorf("problems differ or carry no detail: %+v and %+v", none, other)
		}
	}

	if got := codeSignIns(t, a.h); !maps.Equal(got, map[string]float64{"success": 1, "refused": 4}) {
		t.Errorf("sign-ins with a code counted = %v, want one success and four refused", got)
	}
}

func TestAThrottledCodeSaysWhenToTryAgain(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	set := a.f.setUpApp(t, a.admin)
	c, _ := startSignIn(t, a, adminEmail, goodPassword)

	// A recovery code of nobody is as wrong as any, and unlike six digits it can never be right by chance.
	for range 5 {
		wantProblem(t, finishWithCode(c, "AAAA-AAAA-AAAA-AAAA"), http.StatusUnauthorized, "invalid_code")
	}

	resp := finishWithCode(c, a.f.appCode(t, set.key))
	wantProblem(t, resp, http.StatusTooManyRequests, "throttled")

	if got := resp.Header.Get("Retry-After"); got != "60" {
		t.Errorf("Retry-After = %q, want 60", got)
	}

	// The sign-in goes on waiting.
	a.f.clock.Advance(time.Minute)
	wantSignedInByCode(t, c, finishWithCode(c, a.f.appCode(t, set.key)), codeAccepted{RecoveryCodesLeft: 10})

	want := map[string]float64{"invalid_credentials": 5, "throttled": 1, "success": 1}
	if got := codeSignIns(t, a.h); !maps.Equal(got, want) {
		t.Errorf("sign-ins with a code counted = %v, want %v", got, want)
	}
}

func TestACodeThatTheContractDoesNotAllowIsNoAttempt(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	c := browser(t, a.h)

	for _, body := range []string{`{}`, `{"code":""}`, `{"code":"` + strings.Repeat("1", 41) + `"}`} {
		req := c.NewRequest(http.MethodPost, codeStepPath, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		wantFields(t, wantProblem(t, c.DoInvalid(req), http.StatusBadRequest, "invalid_request"), "code")
	}

	if got := codeSignIns(t, a.h); len(got) != 0 {
		t.Errorf("sign-ins with a code counted = %v, want none", got)
	}
}

func TestAResetLinkOfAnAccountWithAnAppIsFinishedWithACode(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, memberID := a.join(t, memberEmail)
	set := a.f.setUpApp(t, member)
	link := shownLink(t, issueResetLink(a.admin, memberID))
	testutil.RegisterSecret(t, newPassword)

	holder := browser(t, a.h)
	requireCodeStep(t, a.f, completeLink(holder, link.token(), memberName, newPassword))
	wantSignedInByCode(t, holder, finishWithCode(holder, a.f.appCode(t, set.key)),
		codeAccepted{RecoveryCodesLeft: 10})

	if got := getMe(t, holder); got.Email != memberEmail {
		t.Errorf("signed in as %q, want %q", got.Email, memberEmail)
	}
}

func TestAnAdministratorRemovesALostApp(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, memberID := a.join(t, memberEmail)
	set := a.f.setUpApp(t, member)
	waiting, _ := startSignIn(t, a, memberEmail, goodPassword)

	wantStatus(t, removeUserAuthenticator(a.admin, memberID), http.StatusNoContent)

	wantSignInExpired(t, finishWithCode(waiting, a.f.appCode(t, set.key)))
	wantProblem(t, member.Get(mePath), http.StatusUnauthorized, "unauthenticated")
	a.wantEvent(t, "authenticator_removed")

	again := signedIn(t, a.h, memberEmail, goodPassword)
	wantNoApp(t, again)

	// Without one there is nothing to remove, and the sessions stay.
	wantStatus(t, removeUserAuthenticator(a.admin, memberID), http.StatusNoContent)
	wantStatus(t, again.Get(mePath), http.StatusOK)
}

// Their own app is removed in the settings, which ask for a recent sign-in.
func TestAnAdministratorCannotRemoveTheirOwnAppAsAnAdministrator(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	a.f.setUpApp(t, a.admin)

	p := wantProblem(t, removeUserAuthenticator(a.admin, a.adminID), http.StatusConflict, "own_account")
	if !strings.Contains(p.Detail, "settings") {
		t.Errorf("detail = %q, want it to say where the app is removed", p.Detail)
	}

	if !getMe(t, a.admin).HasAuthenticator {
		t.Error("the refused removal removed the app")
	}
}

func TestRenewingTheRecoveryCodesAndRemovingTheApp(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	set := a.f.setUpApp(t, a.admin)

	var again recoveryCodes
	decodeSecret(t, a.admin.JSON(http.MethodPost, recoveryPath, nil), http.StatusOK, &again)

	if len(again.Codes) != 10 || slices.Contains(again.Codes, set.codes[0]) {
		t.Errorf("new recovery codes = %d, want ten others", len(again.Codes))
	}

	c, _ := startSignIn(t, a, adminEmail, goodPassword)
	wantProblem(t, finishWithCode(c, set.codes[0]), http.StatusUnauthorized, "invalid_code")
	wantSignedInByCode(t, c, finishWithCode(c, again.Codes[0]),
		codeAccepted{RecoveryCodeUsed: true, RecoveryCodesLeft: 9})

	wantStatus(t, a.admin.JSON(http.MethodDelete, authenticatorPath, nil), http.StatusNoContent)
	wantNoApp(t, a.admin)
	wantStatus(t, a.admin.JSON(http.MethodDelete, authenticatorPath, nil), http.StatusNoContent)
	wantStatus(t, signIn(browser(t, a.h), adminEmail, goodPassword), http.StatusNoContent)
}

func TestTheAuthenticatorOperationsRefuse(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	wantProblem(t, confirmCode(a.admin, "123456"), http.StatusConflict, "no_setup")
	wantProblem(t, a.admin.JSON(http.MethodPost, recoveryPath, nil), http.StatusNotFound, "not_found")

	setup := startSetup(t, a.admin)
	wantProblem(t, confirmCode(a.admin, "12345"), http.StatusUnprocessableEntity, "invalid_code")

	var codes recoveryCodes
	decodeSecret(t, confirmCode(a.admin, a.f.appCode(t, setup.Key)), http.StatusOK, &codes)

	wantProblem(t, a.admin.JSON(http.MethodPost, authenticatorPath, nil), http.StatusConflict, "authenticator_exists")

	a.f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	for name, resp := range map[string]*http.Response{
		"start":   a.admin.JSON(http.MethodPost, authenticatorPath, nil),
		"confirm": confirmCode(a.admin, "123456"),
		"renew":   a.admin.JSON(http.MethodPost, recoveryPath, nil),
		"remove":  a.admin.JSON(http.MethodDelete, authenticatorPath, nil),
	} {
		t.Log(name)
		wantProblem(t, resp, http.StatusForbidden, "reconfirmation_required")
	}
}

func TestAnAuthenticatorNeedsAPassword(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	_, c := a.f.withoutPassword(t, a.h, "new@example.com")

	wantProblem(t, c.JSON(http.MethodPost, authenticatorPath, nil), http.StatusConflict, "password_required")
}

// A user neither sees nor changes the authenticator app of another, and an administrator's own operations are about
// their own account alone.
func TestAnAppBelongsToItsOwner(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, _ := a.join(t, memberEmail)
	a.f.setUpApp(t, member)

	wantNoApp(t, a.admin)
	wantProblem(t, a.admin.JSON(http.MethodPost, recoveryPath, nil), http.StatusNotFound, "not_found")
	wantStatus(t, a.admin.JSON(http.MethodDelete, authenticatorPath, nil), http.StatusNoContent)

	if got := securityOf(t, member).Authenticator; got == nil || got.RecoveryCodesLeft != 10 {
		t.Errorf("the member's security = %+v, want the authenticator unchanged", got)
	}
}
