package httpapi_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what signed-in users do with their own account: 001/FR-012, 001/FR-013, 001/FR-015,
// 001/FR-051, 001/FR-052.

const (
	mePath       = "/api/v1/me"
	passwordPath = "/api/v1/me/password"
	sessionsPath = "/api/v1/me/sessions"
	exportPath   = "/api/v1/me/export"
	deletePath   = "/api/v1/me/delete"
	// newPassword is what the tests change a password to; it protects nothing.
	newPassword = "a brand new passphrase for the account"
)

// mySession is a decoded Session.
type mySession struct {
	ID         string    `json:"id"`
	Current    bool      `json:"current"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	Device     string    `json:"device"`
	IP         *string   `json:"ip"`
}

// changePassword sends a password change through c; current is left out of the request when empty.
func changePassword(c *testutil.Contract, current, next string) *http.Response {
	body := map[string]string{"new_password": next}
	if current != "" {
		body["current_password"] = current
	}

	return c.JSON(http.MethodPut, passwordPath, body)
}

func rename(c *testutil.Contract, name string) *http.Response {
	return c.JSON(http.MethodPatch, mePath, map[string]string{"display_name": name})
}

func deleteAccount(c *testutil.Contract, password string) *http.Response {
	body := map[string]string{"confirm": "DELETE"}
	if password != "" {
		body["password"] = password
	}

	return c.JSON(http.MethodPost, deletePath, body)
}

// signedIn returns a new browser signed in as email with password.
func signedIn(t *testing.T, h harness, email, password string) *testutil.Contract {
	t.Helper()

	c := browser(t, h)
	wantStatus(t, signIn(c, email, password), http.StatusNoContent)

	return c
}

// rawRequest sends body, which may break the contract, through c.
func rawRequest(c *testutil.Contract, method, path, body string) *http.Response {
	req := c.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	return c.DoInvalid(req)
}

// wantFields checks that p names just the given fields.
func wantFields(t *testing.T, p problem, fields ...string) {
	t.Helper()

	got := make([]string, 0, len(p.Errors))
	for _, fieldErr := range p.Errors {
		got = append(got, fieldErr.Field)
	}

	slices.Sort(got)

	if !slices.Equal(got, fields) {
		t.Errorf("errors for %v, want %v", got, fields)
	}
}

// withoutPassword adds an account that has no password and returns its ID and a browser signed in to it.
func (f *accountsFixture) withoutPassword(t *testing.T, h harness, email string) (uuid.UUID, *testutil.Contract) {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, "INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, $2, 'Grace', 'active', $3)",
		id, email, f.clock.Now())

	_, token, err := f.sessions.Create(t.Context(), id, auth.ClientInfo{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	testutil.RegisterSecret(t, token)

	c := browser(t, h)
	c.Client().Jar.SetCookies(c.CookieURL(),
		[]*http.Cookie{{Name: sessionCookieName, Value: token, Path: "/", Secure: true}})

	return id, c
}

func TestUpdateMeChangesTheDisplayName(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, _ := a.join(t, "grace@example.com")

	// Unicode white space around the name is trimmed too.
	resp := rename(member, "\u00a0Grace B. Hopper\u3000")
	wantStatus(t, resp, http.StatusOK)

	var got me
	decodeBody(t, resp, &got)

	if got.DisplayName != "Grace B. Hopper" || got.Email != "grace@example.com" || got.IsAdmin || !got.HasPassword {
		t.Errorf("me = %+v, want the member renamed Grace B. Hopper", got)
	}

	recorded := a.f.count(t, `SELECT count(*) FROM security_events WHERE kind = 'display_name_changed'
		AND actor_user_id = target_user_id AND ip = $1 AND correlation_id = $2 AND detail = '{}'`,
		peerAddr, resp.Header.Get("X-Request-ID"))
	if recorded != 1 {
		t.Errorf("display_name_changed events of the request = %d, want 1", recorded)
	}

	if again := getMe(t, member); again != got {
		t.Errorf("GET /me = %+v, want %+v", again, got)
	}

	if admin := getMe(t, a.admin); admin.DisplayName != adminName {
		t.Errorf("the administrator's name = %q, want it unchanged", admin.DisplayName)
	}

	// Without a name nothing changes.
	wantStatus(t, member.JSON(http.MethodPatch, mePath, map[string]string{}), http.StatusOK)

	if after := getMe(t, member); after.DisplayName != "Grace B. Hopper" {
		t.Errorf("display name = %q, want it unchanged", after.DisplayName)
	}
}

func TestUpdateMeRefusesAnInvalidDisplayName(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	// Within the contract's bounds, but empty once trimmed, or holding a control character.
	for _, name := range []string{"  ", "Grace\u0007Hopper"} {
		wantProblem(t, rename(a.admin, name), http.StatusUnprocessableEntity, "invalid_display_name")
	}

	for _, body := range []string{
		`{"display_name":""}`,
		`{"display_name":"` + strings.Repeat("g", 81) + `"}`,
		`{"display_name":42}`,
		`{"display_name":null}`,
	} {
		p := wantProblem(t, rawRequest(a.admin, http.MethodPatch, mePath, body),
			http.StatusBadRequest, "invalid_request")
		wantFields(t, p, "display_name")
	}

	if got := getMe(t, a.admin); got.DisplayName != adminName {
		t.Errorf("display name = %q after refused changes, want %q", got.DisplayName, adminName)
	}
}

func TestChangePasswordChangesItAndEndsTheOtherSessions(t *testing.T) {
	t.Parallel()

	testutil.RegisterSecret(t, newPassword)

	a := newAdministration(t)
	other := signedIn(t, a.h, adminEmail, goodPassword)
	member, _ := a.join(t, "grace@example.com")

	resp := changePassword(a.admin, goodPassword, newPassword)
	wantStatus(t, resp, http.StatusNoContent)

	if cookies := resp.Cookies(); len(cookies) != 0 {
		t.Errorf("cookies = %+v, want the current session's cookie left alone", cookies)
	}

	a.wantEvent(t, "password_changed")
	wantStatus(t, a.admin.Get(mePath), http.StatusOK)
	wantProblem(t, other.Get(mePath), http.StatusUnauthorized, "unauthenticated")
	wantStatus(t, member.Get(mePath), http.StatusOK)
	wantProblem(t, signIn(browser(t, a.h), adminEmail, goodPassword), http.StatusUnauthorized, "invalid_credentials")
	signedIn(t, a.h, adminEmail, newPassword)
	signedIn(t, a.h, "grace@example.com", goodPassword)

	if a.h.logs.Contains(newPassword) || a.h.logs.Contains(goodPassword) {
		t.Error("the log holds a password")
	}
}

func TestChangePasswordRefusals(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		current, next string
		status        int
		code          string
		fields        []string
	}{
		"no current password": {
			"",
			newPassword,
			http.StatusBadRequest,
			"invalid_request",
			[]string{"current_password"},
		},
		"wrong current password": {wrongPassword, newPassword, http.StatusForbidden, "invalid_credentials", nil},
		"common new password":    {goodPassword, "unbelievable", http.StatusUnprocessableEntity, "weak_password", nil},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			testutil.RegisterSecret(t, newPassword, "unbelievable")

			a := newAdministration(t)
			other := signedIn(t, a.h, adminEmail, goodPassword)

			p := wantProblem(t, changePassword(a.admin, tt.current, tt.next), tt.status, tt.code)
			wantFields(t, p, tt.fields...)

			wantStatus(t, other.Get(mePath), http.StatusOK)
			signedIn(t, a.h, adminEmail, goodPassword)
		})
	}
}

func TestChangePasswordRefusesANewPasswordTheContractDoesNotAllow(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	for body, field := range map[string]string{
		`{"current_password":"` + goodPassword + `"}`:                            "new_password",
		`{"current_password":"` + goodPassword + `","new_password":"too short"}`: "new_password",
		`{"current_password":42,"new_password":"a brand new passphrase for it"}`: "current_password",
	} {
		p := wantProblem(t, rawRequest(a.admin, http.MethodPut, passwordPath, body),
			http.StatusBadRequest, "invalid_request")
		wantFields(t, p, field)
	}
}

// A wrong password given here counts like one given at the sign-in.
func TestChangePasswordAndDeletionAreThrottledLikeSignIn(t *testing.T) {
	t.Parallel()

	testutil.RegisterSecret(t, newPassword)

	a := newAdministration(t)
	member, _ := a.join(t, "grace@example.com")

	for range 5 {
		wantProblem(t, changePassword(member, wrongPassword, newPassword), http.StatusForbidden, "invalid_credentials")
	}

	for name, resp := range map[string]*http.Response{
		"changePassword":  changePassword(member, goodPassword, newPassword),
		"deleteMyAccount": deleteAccount(member, goodPassword),
		"signIn":          signIn(browser(t, a.h), "grace@example.com", goodPassword),
	} {
		wantProblem(t, resp, http.StatusTooManyRequests, "throttled")

		if got := resp.Header.Get("Retry-After"); got != "60" {
			t.Errorf("%s: Retry-After = %q, want 60", name, got)
		}
	}

	a.f.clock.Advance(time.Minute)
	wantStatus(t, changePassword(member, goodPassword, newPassword), http.StatusNoContent)
}

func TestAFirstPasswordNeedsARecentSignIn(t *testing.T) {
	t.Parallel()

	testutil.RegisterSecret(t, newPassword)

	a := newAdministration(t)
	_, old := a.f.withoutPassword(t, a.h, "old@example.com")

	a.f.clock.Advance(auth.ReconfirmationWindow + time.Second)
	wantProblem(t, changePassword(old, "", newPassword), http.StatusForbidden, "reconfirmation_required")

	if getMe(t, old).HasPassword {
		t.Fatal("a refused first password was stored")
	}

	_, recent := a.f.withoutPassword(t, a.h, "new@example.com")
	wantStatus(t, changePassword(recent, "", newPassword), http.StatusNoContent)

	if !getMe(t, recent).HasPassword {
		t.Error("has_password = false after setting a password")
	}
}

func TestMeSaysWhetherTheUserCouldSignInAgain(t *testing.T) {
	t.Parallel()

	testutil.RegisterSecret(t, newPassword)

	a := newAdministration(t)
	member, _ := a.join(t, "grace@example.com")
	_, without := a.f.withoutPassword(t, a.h, "new@example.com")

	wantCanSignInAgain := func(c *testutil.Contract, want bool) {
		t.Helper()

		// The contract check of the client refuses an answer without the member, so false is never a missing one.
		if got := getMe(t, c).CanSignInAgain; got != want {
			t.Errorf("can_sign_in_again = %v, want %t", got, want)
		}
	}

	wantCanSignInAgain(member, true)
	wantCanSignInAgain(without, false)

	wantStatus(t, changePassword(without, "", newPassword), http.StatusNoContent)
	wantCanSignInAgain(without, true)
}

// listSessions returns the sessions c lists, each with exactly the members of the contract.
func listSessions(t *testing.T, c *testutil.Contract) ([]mySession, string) {
	t.Helper()

	resp := c.Get(sessionsPath)
	wantStatus(t, resp, http.StatusOK)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the list: %v", err)
	}

	var raw []map[string]any
	if err = json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}

	want := []string{"created_at", "current", "device", "id", "ip", "last_used_at"}
	for _, entry := range raw {
		if got := slices.Sorted(maps.Keys(entry)); !slices.Equal(got, want) {
			t.Errorf("a session has the members %v, want %v", got, want)
		}
	}

	var list []mySession
	if err = json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}

	return list, string(body)
}

// wantUsed checks that session was created and last used at used, by the test client from the loopback address.
func wantUsed(t *testing.T, session mySession, used time.Time) {
	t.Helper()

	if !session.CreatedAt.Equal(used) || !session.LastUsedAt.Equal(used) ||
		session.Device != "Go-http-client/1.1" || session.IP == nil || *session.IP != "127.0.0.1" {
		t.Errorf("session = %+v, want created and used at %v from 127.0.0.1", session, used)
	}
}

func TestListMySessionsShowsOnesOwnAndMarksTheCurrentOne(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, _ := a.join(t, "grace@example.com")
	a.f.clock.Advance(time.Hour)

	other := signedIn(t, a.h, adminEmail, goodPassword)
	list, body := listSessions(t, other)

	if len(list) != 2 || !list[0].Current || list[1].Current {
		t.Fatalf("sessions = %+v, want the current one, then the first one", list)
	}

	wantUsed(t, list[0], startedAt().Add(time.Hour))
	wantUsed(t, list[1], startedAt())

	for _, token := range []string{sessionToken(a.admin), sessionToken(other), sessionToken(member)} {
		if strings.Contains(body, token) {
			t.Error("the list holds a session token")
		}
	}

	theirs, _ := listSessions(t, member)
	if len(theirs) != 1 || !theirs[0].Current || theirs[0].ID == list[0].ID || theirs[0].ID == list[1].ID {
		t.Errorf("the member's sessions = %+v, want their own one alone", theirs)
	}
}

func TestEndAllMySessionsSignsOutEverywhereAndNobodyElse(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, memberID := a.join(t, "grace@example.com")
	other := signedIn(t, a.h, "grace@example.com", goodPassword)

	resp := member.JSON(http.MethodDelete, sessionsPath, nil)
	wantStatus(t, resp, http.StatusNoContent)
	wantCookieRemoved(t, member, resp)

	wantProblem(t, other.Get(mePath), http.StatusUnauthorized, "unauthenticated")
	wantStatus(t, a.admin.Get(mePath), http.StatusOK)

	left := a.f.count(t, "SELECT count(*) FROM sessions WHERE user_id = $1", memberID)
	recorded := a.f.count(t,
		"SELECT count(*) FROM security_events WHERE kind = 'sessions_ended' AND actor_user_id = $1", memberID)

	if left != 0 || recorded != 1 {
		t.Errorf("the member has %d sessions left and %d sessions_ended events, want 0 and 1", left, recorded)
	}
}

// wantDownload checks that resp sends a ZIP archive as an attachment named for the day, which no cache may keep.
func wantDownload(t *testing.T, resp *http.Response) {
	t.Helper()

	wantStatus(t, resp, http.StatusOK)

	if got := resp.Header.Get("Content-Type"); got != "application/zip" {
		t.Errorf("Content-Type = %q, want application/zip", got)
	}

	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store: the answer holds the user's data", got)
	}

	disposition, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != "tonesmith-export-20261209.zip" {
		t.Errorf("Content-Disposition = %q (%v), want an attachment named for the day",
			resp.Header.Get("Content-Disposition"), err)
	}
}

// exportFiles returns the files of the archive that c downloads, checking how it is sent.
func exportFiles(t *testing.T, c *testutil.Contract) map[string]string {
	t.Helper()

	resp := c.JSON(http.MethodPost, exportPath, nil)
	wantDownload(t, resp)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the archive: %v", err)
	}

	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("opening the archive: %v", err)
	}

	files := map[string]string{}

	for _, file := range archive.File {
		r, err := file.Open()
		if err != nil {
			t.Fatalf("opening %s: %v", file.Name, err)
		}

		content, err := io.ReadAll(r)
		_ = r.Close()

		if err != nil {
			t.Fatalf("reading %s: %v", file.Name, err)
		}

		files[file.Name] = string(content)
	}

	return files
}

func TestExportMyDataDownloadsTheUsersOwnArchive(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, memberID := a.join(t, "grace@example.com")
	wantStatus(t, putSetting(a.admin, "ui.name", "Countess"), http.StatusOK)
	wantStatus(t, putSetting(member, "ui.token", settingSecret), http.StatusOK)

	files := exportFiles(t, member)

	want := []string{
		"account.json",
		"identities.json",
		"library.json",
		"manifest.json",
		"passkeys.json",
		"security-events.json",
		"sessions.json",
		"settings.json",
		"songs.json",
	}
	if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, want) {
		t.Errorf("the archive holds %v, want %v", got, want)
	}

	if !strings.Contains(files["account.json"], memberID.String()) ||
		!strings.Contains(files["settings.json"], `"ui.token"`) {
		t.Errorf("the archive lacks the member's account or setting: %v", files)
	}

	for what, text := range map[string]string{
		"secret value": settingSecret, "session token": sessionToken(member), "administrator's address": adminEmail,
		"administrator's ID": a.adminID.String(), "administrator's setting": "Countess",
	} {
		for name, content := range files {
			if strings.Contains(content, text) {
				t.Errorf("%s holds the %s", name, what)
			}
		}
	}

	n := a.f.count(t,
		"SELECT count(*) FROM security_events WHERE kind = 'data_exported' AND actor_user_id = $1", memberID)
	if n != 1 {
		t.Errorf("data_exported events of the member = %d, want 1", n)
	}
}

// A page left open while another user signed in must not save that user's archive as its own: it is refused before
// anything is read or recorded.
func TestExportMyDataForAPageLoadedForAnotherUserBuildsNothing(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, memberID := a.join(t, "grace@example.com")

	download := func(expected string) *http.Response {
		req := member.NewRequest(http.MethodPost, exportPath, http.NoBody)
		//nolint:canonicalheader // The contract's spelling; header names ignore case.
		req.Header.Set("ToneSmith-Expected-User", expected)

		return member.Do(req)
	}
	exported := func() int {
		return a.f.count(t, "SELECT count(*) FROM security_events WHERE kind = 'data_exported'")
	}

	wantProblem(t, download(a.adminID.String()), http.StatusConflict, "other_user_signed_in")

	if n := exported(); n != 0 {
		t.Errorf("data_exported events after the refusal = %d, want 0", n)
	}

	wantStatus(t, download(memberID.String()), http.StatusOK)

	if n := exported(); n != 1 {
		t.Errorf("data_exported events = %d, want 1", n)
	}
}

func TestDeleteMyAccountRemovesItAndSignsOut(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, memberID := a.join(t, "grace@example.com")
	other := signedIn(t, a.h, "grace@example.com", goodPassword)

	resp := deleteAccount(member, goodPassword)
	wantStatus(t, resp, http.StatusNoContent)
	wantCookieRemoved(t, member, resp)

	wantProblem(t, other.Get(mePath), http.StatusUnauthorized, "unauthenticated")
	wantStatus(t, a.admin.Get(mePath), http.StatusOK)

	if n := a.f.count(t, "SELECT count(*) FROM users WHERE id = $1", memberID); n != 0 {
		t.Error("the account is still stored")
	}
}

func TestDeleteMyAccountRefusals(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, memberID := a.join(t, "grace@example.com")

	wantFields(t, wantProblem(t, deleteAccount(member, ""), http.StatusBadRequest, "invalid_request"), "password")
	wantProblem(t, deleteAccount(member, wrongPassword), http.StatusForbidden, "invalid_credentials")

	for body, field := range map[string]string{
		`{"password":"` + goodPassword + `"}`:                    "confirm",
		`{"confirm":"delete","password":"` + goodPassword + `"}`: "confirm",
		`{"confirm":"DELETE","password":42}`:                     "password",
	} {
		p := wantProblem(t, rawRequest(member, http.MethodPost, deletePath, body),
			http.StatusBadRequest, "invalid_request")
		wantFields(t, p, field)
	}

	wantStatus(t, member.Get(mePath), http.StatusOK)

	if n := a.f.count(t, "SELECT count(*) FROM users WHERE id = $1", memberID); n != 1 {
		t.Error("a refused deletion removed the account")
	}

	// The administrator is the only active one.
	wantProblem(t, deleteAccount(a.admin, goodPassword), http.StatusConflict, "last_admin")
	wantStatus(t, a.admin.Get(mePath), http.StatusOK)
}

func TestDeleteMyAccountWithoutAPasswordNeedsARecentSignIn(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	_, old := a.f.withoutPassword(t, a.h, "old@example.com")

	a.f.clock.Advance(auth.ReconfirmationWindow + time.Second)
	wantProblem(t, deleteAccount(old, ""), http.StatusForbidden, "reconfirmation_required")

	_, recent := a.f.withoutPassword(t, a.h, "new@example.com")
	resp := deleteAccount(recent, "")
	wantStatus(t, resp, http.StatusNoContent)
	wantCookieRemoved(t, recent, resp)
}

// unknownID names no passkey and no ceremony.
const unknownID = "019ea4f2-0000-7000-8000-000000000000"

// ownOperations are the operations of one's own account and settings, each with a request it would accept.
func ownOperations() map[string]struct {
	method, path, body string
} {
	return map[string]struct{ method, path, body string }{
		"updateMe": {http.MethodPatch, mePath, `{"display_name":"Grace"}`},
		"changePassword": {
			http.MethodPut, passwordPath,
			`{"current_password":"` + goodPassword + `","new_password":"` + newPassword + `"}`,
		},
		"listMySessions":       {http.MethodGet, sessionsPath, ""},
		"endAllMySessions":     {http.MethodDelete, sessionsPath, ""},
		"listMySettings":       {http.MethodGet, settingsPath, ""},
		"putMySetting":         {http.MethodPut, settingsPath + "/ui.name", `{"value":"Grace"}`},
		"deleteMySetting":      {http.MethodDelete, settingsPath + "/ui.name", ""},
		"exportMyData":         {http.MethodPost, exportPath, ""},
		"getMySecurity":        {http.MethodGet, securityPath, ""},
		"startAuthenticator":   {http.MethodPost, authenticatorPath, ""},
		"confirmAuthenticator": {http.MethodPost, confirmPath, `{"code":"123456"}`},
		"removeAuthenticator":  {http.MethodDelete, authenticatorPath, ""},
		"renewRecoveryCodes":   {http.MethodPost, recoveryPath, ""},
		"deleteMyAccount":      {http.MethodPost, deletePath, `{"confirm":"DELETE","password":"` + goodPassword + `"}`},
		"removePassword":       {http.MethodDelete, passwordPath, ""},
		"startPasskey":         {http.MethodPost, passkeyStartPath, ""},
		"addPasskey": {
			http.MethodPost, passkeysPath,
			`{"ceremony_id":"` + unknownID + `","credential":{},"name":"Laptop"}`,
		},
		"renamePasskey":    {http.MethodPatch, passkeysPath + "/" + unknownID, `{"name":"Laptop"}`},
		"removePasskey":    {http.MethodDelete, passkeysPath + "/" + unknownID, ""},
		"listMyIdentities": {http.MethodGet, "/api/v1/me/identities", ""},
		"unlinkIdentity":   {http.MethodDelete, "/api/v1/me/identities/" + unknownID, ""},
	}
}

func TestTheOperationsOfOnesOwnAccountNeedASession(t *testing.T) {
	t.Parallel()

	testutil.RegisterSecret(t, newPassword)

	a := newAdministration(t)

	for name, op := range ownOperations() {
		req := browser(t, a.h).NewRequest(op.method, op.path, strings.NewReader(op.body))
		req.Header.Set("Content-Type", "application/json")

		resp := browser(t, a.h).Do(req)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, resp.StatusCode)
		}
	}
}

// A page that was loaded for one user changes nothing of another who has signed in since.
func TestNothingIsChangedForAPageLoadedForAnotherUser(t *testing.T) {
	t.Parallel()

	testutil.RegisterSecret(t, newPassword)

	a := newAdministration(t)
	member, _ := a.join(t, "grace@example.com")
	wantStatus(t, putSetting(member, "ui.name", "Kept"), http.StatusOK)

	state := func() [4]int {
		return [4]int{
			a.f.count(t, "SELECT count(*) FROM users"),
			a.f.count(t, "SELECT count(*) FROM sessions"),
			a.f.count(t, "SELECT count(*) FROM settings WHERE value = '\"Kept\"'"),
			a.f.count(t, "SELECT count(*) FROM security_events"),
		}
	}
	before := state()

	for name, op := range ownOperations() {
		if op.method == http.MethodGet {
			continue
		}

		req := member.NewRequest(op.method, op.path, strings.NewReader(op.body))
		req.Header.Set("Content-Type", "application/json")
		//nolint:canonicalheader // The contract's spelling; header names ignore case.
		req.Header.Set("ToneSmith-Expected-User", a.adminID.String())

		t.Log(name)
		wantProblem(t, member.Do(req), http.StatusConflict, "other_user_signed_in")
	}

	if after := state(); after != before {
		t.Errorf("state = %v, want %v", after, before)
	}

	if got := getMe(t, member); got.DisplayName == "Grace" {
		t.Error("the name was changed")
	}

	signedIn(t, a.h, "grace@example.com", goodPassword)
}

// A database that fails is a failure of the service, never an empty answer or a refusal.
func TestADatabaseFailureIsNotTakenForAnAnswer(t *testing.T) {
	t.Parallel()

	testutil.RegisterSecret(t, newPassword)

	for name, table := range map[string]string{
		"changePassword":   "password_credentials",
		"endAllMySessions": "security_events",
		"listMySettings":   "settings",
		"putMySetting":     "settings",
		"deleteMySetting":  "settings",
		"exportMyData":     "security_events",
		"deleteMyAccount":  "security_events",
		"updateMe":         "password_credentials",
		"removePassword":   "password_credentials",
		"startPasskey":     "passkeys",
		"renamePasskey":    "passkeys",
		"removePasskey":    "passkeys",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a := newAdministration(t)
			member, _ := a.join(t, "grace@example.com")
			a.f.exec(t, "ALTER TABLE "+table+" RENAME TO hidden_"+table)

			op := ownOperations()[name]
			req := member.NewRequest(op.method, op.path, strings.NewReader(op.body))
			req.Header.Set("Content-Type", "application/json")

			wantProblem(t, member.Do(req), http.StatusInternalServerError, "internal_error")
		})
	}
}
