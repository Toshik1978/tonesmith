package httpapi_test

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what administrators do to users, invites and reset links through the API: 001/FR-004,
// 001/FR-039, 001/FR-040, 001/FR-041.

const (
	opsEmail    = "ops@example.com"
	memberEmail = "grace@example.com"
	memberName  = "Grace Hopper"
	usersPath   = "/api/v1/admin/users"
	invitesPath = "/api/v1/admin/invites"
	// peerAddr is the address that the requests of the tests come from.
	peerAddr = "127.0.0.1"
)

// issuedLink is a decoded IssuedLink.
type issuedLink struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (l issuedLink) token() string {
	_, token, _ := strings.Cut(l.URL, "#")

	return token
}

// userList is the decoded answer of listing the users. The entries are maps so that a test sees every member.
type userList struct {
	Users   []map[string]any `json:"users"`
	Invites []map[string]any `json:"invites"`
}

// administration is an instance whose first administrator is signed in in admin.
type administration struct {
	f       *accountsFixture
	h       harness
	admin   *testutil.Contract
	adminID uuid.UUID
}

func newAdministration(t *testing.T) *administration {
	t.Helper()

	f := newAccountsFixture(t)
	h := f.harness(t, adminEmail, opsEmail)
	admin := browser(t, h)
	f.signUp(t, admin)

	return &administration{f: f, h: h, admin: admin, adminID: f.userID(t, adminEmail)}
}

func (f *accountsFixture) userID(t *testing.T, email string) uuid.UUID {
	t.Helper()

	var id uuid.UUID
	if err := f.pool.QueryRow(t.Context(), "SELECT id FROM users WHERE email = $1", email).Scan(&id); err != nil {
		t.Fatalf("reading the user %s: %v", email, err)
	}

	return id
}

// shownLink reads the link of an answer that issued one. Its token may be in that answer and nowhere else.
func shownLink(t *testing.T, resp *http.Response) issuedLink {
	t.Helper()

	wantStatus(t, resp, http.StatusCreated)

	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store: the answer holds the link", got)
	}

	var link issuedLink
	decodeBody(t, resp, &link)

	if !strings.HasPrefix(link.URL, publicURL+"/link#") || len(link.token()) < 43 {
		t.Fatalf("url = %q, want the link page with the token in the fragment", link.URL)
	}

	testutil.AllowReturned(t, resp, link.token())

	return link
}

func createInvite(c *testutil.Contract, email string) *http.Response {
	return c.JSON(http.MethodPost, invitesPath, map[string]string{"email": email})
}

func revokeInvite(c *testutil.Contract, id string) *http.Response {
	return c.JSON(http.MethodDelete, invitesPath+"/"+id, nil)
}

// userPath is the path of the operation suffix on the account id.
func userPath(id uuid.UUID, suffix string) string {
	return usersPath + "/" + id.String() + suffix
}

func setStatus(c *testutil.Contract, id uuid.UUID, status string) *http.Response {
	return c.JSON(http.MethodPut, userPath(id, "/status"), map[string]string{"status": status})
}

func issueResetLink(c *testutil.Contract, id uuid.UUID) *http.Response {
	return c.JSON(http.MethodPost, userPath(id, "/reset-link"), nil)
}

func revokeResetLink(c *testutil.Contract, id uuid.UUID) *http.Response {
	return c.JSON(http.MethodDelete, userPath(id, "/reset-link"), nil)
}

func endSessions(c *testutil.Contract, id uuid.UUID) *http.Response {
	return c.JSON(http.MethodDelete, userPath(id, "/sessions"), nil)
}

func removeUserAuthenticator(c *testutil.Contract, id uuid.UUID) *http.Response {
	return c.JSON(http.MethodDelete, userPath(id, "/authenticator"), nil)
}

func deleteUser(c *testutil.Contract, id uuid.UUID) *http.Response {
	return c.JSON(http.MethodDelete, userPath(id, ""), nil)
}

// join invites email and completes the invite in a browser of its own, which it returns with the new user's ID.
func (a *administration) join(t *testing.T, email string) (*testutil.Contract, uuid.UUID) {
	t.Helper()

	link := shownLink(t, createInvite(a.admin, email))
	c := browser(t, a.h)
	wantStatus(t, completeLink(c, link.token(), memberName, goodPassword), http.StatusNoContent)

	return c, a.f.userID(t, email)
}

// list returns the users and invites, and the text of the answer.
func (a *administration) list(t *testing.T) (userList, string) {
	t.Helper()

	resp := a.admin.Get(usersPath)
	wantStatus(t, resp, http.StatusOK)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the list: %v", err)
	}

	var list userList
	if err = json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}

	return list, string(body)
}

// wantEvent checks that there is one event of kind, by the first administrator from the address of the request.
func (a *administration) wantEvent(t *testing.T, kind string) {
	t.Helper()

	all := a.f.count(t, "SELECT count(*) FROM security_events WHERE kind = $1", kind)
	theirs := a.f.count(t, "SELECT count(*) FROM security_events WHERE kind = $1 AND actor_user_id = $2 AND ip = $3",
		kind, a.adminID, peerAddr)

	if all != 1 || theirs != 1 {
		t.Errorf("%s events = %d, %d of them by the administrator from %s; want 1 and 1", kind, all, theirs, peerAddr)
	}
}

// wantNotStored checks that neither the events nor the links hold token.
func (a *administration) wantNotStored(t *testing.T, token string) {
	t.Helper()

	n := a.f.count(t, `SELECT (SELECT count(*) FROM security_events AS e WHERE strpos(e::text, $1) > 0)
		+ (SELECT count(*) FROM one_time_links AS l WHERE strpos(l::text, $1) > 0)`, token)
	if n != 0 || a.h.logs.Contains(token) {
		t.Errorf("the token is stored in %d rows or logged", n)
	}
}

func TestAnAdministratorInvitesAndRevokesTheInvite(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	// The address is stored in its one spelling.
	link := shownLink(t, createInvite(a.admin, "Grace@Example.com"))

	if want := startedAt().Add(7 * 24 * time.Hour); !link.ExpiresAt.Equal(want) {
		t.Errorf("expires_at = %v, want %v", link.ExpiresAt, want)
	}

	a.wantEvent(t, "invite_issued")

	list, body := a.list(t)
	want := map[string]any{
		"id": link.ID, "email": memberEmail, "created_at": "2026-12-09T10:00:00Z", "expires_at": "2026-12-16T10:00:00Z",
	}

	if len(list.Invites) != 1 || !maps.Equal(list.Invites[0], want) {
		t.Errorf("invites = %v, want just %v", list.Invites, want)
	}

	if strings.Contains(body, link.token()) || strings.Contains(body, "/link") {
		t.Errorf("the list shows the link again: %s", body)
	}

	wantStatus(t, revokeInvite(a.admin, link.ID), http.StatusNoContent)
	a.wantEvent(t, "invite_revoked")
	a.wantNotStored(t, link.token())
	wantProblem(t, inspectLink(browser(t, a.h), link.token()), http.StatusGone, "link_gone")

	if list, _ = a.list(t); len(list.Invites) != 0 {
		t.Errorf("invites = %v, want none", list.Invites)
	}

	wantProblem(t, revokeInvite(a.admin, link.ID), http.StatusNotFound, "not_found")
}

func TestInvitingAnAddressThatHasAnAccountIsRefused(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	wantProblem(t, createInvite(a.admin, strings.ToUpper(adminEmail)), http.StatusConflict, "email_taken")

	if n := a.f.count(t, "SELECT count(*) FROM one_time_links WHERE purpose = 'invite'"); n != 0 {
		t.Errorf("invites = %d, want none", n)
	}
}

func TestInvitingRefusesWhatIsNoAddress(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	for name, body := range map[string]string{
		"no address":        `{}`,
		"empty":             `{"email":""}`,
		"not a text":        `{"email":42}`,
		"null":              `{"email":null}`,
		"no at sign":        `{"email":"grace.example.com"}`,
		"a Kelvin sign":     `{"email":"\u212aim@example.com"}`,
		"an I with a dot":   `{"email":"kim@example.\u0130o"}`,
		"two at signs":      `{"email":"grace@hopper@example.com"}`,
		"white space":       `{"email":"grace hopper@example.com"}`,
		"surrounding space": `{"email":" grace@example.com "}`,
		"two dots":          `{"email":"grace..hopper@example.com"}`,
		"a name with it":    `{"email":"Grace <grace@example.com>"}`,
		"too long":          `{"email":"` + strings.Repeat("g", 243) + `@example.com"}`,
	} {
		req := a.admin.NewRequest(http.MethodPost, invitesPath, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		p := wantProblem(t, a.admin.DoInvalid(req), http.StatusBadRequest, "invalid_request")
		if len(p.Errors) != 1 || p.Errors[0].Field != "email" {
			t.Errorf("%s: errors = %+v, want one for the email field", name, p.Errors)
		}
	}

	if n := a.f.count(t, "SELECT count(*) FROM one_time_links WHERE purpose = 'invite'"); n != 0 {
		t.Errorf("invites = %d, want none", n)
	}
}

// The list is account data only: exactly these members, and nothing of what the user holds or owns.
func TestTheUserListShowsAccountDataOnly(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	a.f.clock.Advance(4 * time.Minute)
	member, memberID := a.join(t, memberEmail)
	link := shownLink(t, issueResetLink(a.admin, memberID))

	list, body := a.list(t)

	want := []map[string]any{
		{
			"id":                    a.adminID.String(),
			"email":                 adminEmail,
			"display_name":          adminName,
			"status":                "active",
			"is_admin":              true,
			"has_authenticator":     false,
			"sign_in_methods":       []any{"password"},
			"created_at":            "2026-12-09T10:00:00Z",
			"last_sign_in_at":       "2026-12-09T10:00:00Z",
			"reset_link_expires_at": nil,
		},
		{
			"id":                    memberID.String(),
			"email":                 memberEmail,
			"display_name":          memberName,
			"status":                "active",
			"is_admin":              false,
			"has_authenticator":     false,
			"sign_in_methods":       []any{"password"},
			"created_at":            "2026-12-09T10:04:00Z",
			"last_sign_in_at":       "2026-12-09T10:04:00Z",
			"reset_link_expires_at": "2026-12-10T10:04:00Z",
		},
	}

	if !reflect.DeepEqual(list.Users, want) {
		t.Errorf("users = %v, want %v", list.Users, want)
	}

	var hash string
	query := "SELECT hash FROM password_credentials WHERE user_id = $1"
	if err := a.f.pool.QueryRow(t.Context(), query, memberID).Scan(&hash); err != nil {
		t.Fatalf("reading the hash: %v", err)
	}

	for name, secret := range map[string]string{
		"a password hash": hash, "a session token": sessionToken(member), "the reset link": link.token(),
	} {
		if strings.Contains(body, secret) {
			t.Errorf("the list holds %s", name)
		}
	}
}

func TestAnAdministratorIssuesAndRevokesAResetLink(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	_, memberID := a.join(t, memberEmail)

	link := shownLink(t, issueResetLink(a.admin, memberID))

	if want := startedAt().Add(24 * time.Hour); !link.ExpiresAt.Equal(want) {
		t.Errorf("expires_at = %v, want %v", link.ExpiresAt, want)
	}

	a.wantEvent(t, "reset_link_issued")

	resp := inspectLink(browser(t, a.h), link.token())
	wantStatus(t, resp, http.StatusOK)

	var info linkInfo
	decodeBody(t, resp, &info)

	if info.ID != link.ID || info.Purpose != "reset" || info.Email != memberEmail {
		t.Errorf("link = %+v, want the reset link of %s", info, memberEmail)
	}

	wantStatus(t, revokeResetLink(a.admin, memberID), http.StatusNoContent)
	a.wantEvent(t, "reset_link_revoked")
	a.wantNotStored(t, link.token())
	wantProblem(t, inspectLink(browser(t, a.h), link.token()), http.StatusGone, "link_gone")

	// With none open it is done already, and nothing is recorded.
	wantStatus(t, revokeResetLink(a.admin, memberID), http.StatusNoContent)
	a.wantEvent(t, "reset_link_revoked")
}

func TestAnAdministratorDisablesEnablesAndDeletesAUser(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, memberID := a.join(t, memberEmail)

	wantStatus(t, endSessions(a.admin, memberID), http.StatusNoContent)
	a.wantEvent(t, "sessions_ended")
	wantProblem(t, member.Get("/api/v1/me"), http.StatusUnauthorized, "unauthenticated")
	wantStatus(t, signIn(member, memberEmail, goodPassword), http.StatusNoContent)

	wantStatus(t, setStatus(a.admin, memberID, "disabled"), http.StatusNoContent)
	a.wantEvent(t, "user_disabled")
	wantProblem(t, member.Get("/api/v1/me"), http.StatusUnauthorized, "unauthenticated")
	wantProblem(t, signIn(member, memberEmail, goodPassword), http.StatusUnauthorized, "invalid_credentials")

	if list, _ := a.list(t); len(list.Users) != 2 || list.Users[1]["status"] != "disabled" {
		t.Errorf("users = %v, want the member disabled", list.Users)
	}

	wantStatus(t, setStatus(a.admin, memberID, "active"), http.StatusNoContent)
	a.wantEvent(t, "user_enabled")
	wantStatus(t, signIn(member, memberEmail, goodPassword), http.StatusNoContent)

	wantStatus(t, deleteUser(a.admin, memberID), http.StatusNoContent)
	a.wantEvent(t, "user_deleted")
	wantProblem(t, member.Get("/api/v1/me"), http.StatusUnauthorized, "unauthenticated")

	if list, _ := a.list(t); len(list.Users) != 1 {
		t.Errorf("users = %v, want the administrator only", list.Users)
	}
}

// adminOperation is one of the operations for administrators, sent through c for a user or an invite.
type adminOperation struct {
	changes bool
	send    func(c *testutil.Contract, userID uuid.UUID, inviteID string) *http.Request
}

// adminOperations are all of them.
func adminOperations() map[string]adminOperation {
	request := func(method, path, body string) func(*testutil.Contract) *http.Request {
		return func(c *testutil.Contract) *http.Request {
			req := c.NewRequest(method, path, strings.NewReader(body))
			if body != "" {
				req.Header.Set("Content-Type", "application/json")
			}

			return req
		}
	}
	onUser := func(method, suffix, body string) adminOperation {
		return adminOperation{changes: true, send: func(c *testutil.Contract, id uuid.UUID, _ string) *http.Request {
			return request(method, userPath(id, suffix), body)(c)
		}}
	}

	return map[string]adminOperation{
		"adminListUsers": {send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodGet, usersPath, "")(c)
		}},
		"adminDeleteUser":      onUser(http.MethodDelete, "", ""),
		"adminSetUserStatus":   onUser(http.MethodPut, "/status", `{"status":"disabled"}`),
		"adminIssueResetLink":  onUser(http.MethodPost, "/reset-link", ""),
		"adminRevokeResetLink": onUser(http.MethodDelete, "/reset-link", ""),
		"adminEndUserSessions": onUser(http.MethodDelete, "/sessions", ""),
		"adminCreateInvite": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodPost, invitesPath, `{"email":"eve@example.com"}`)(c)
		}},
		"adminRemoveAuthenticator": onUser(http.MethodDelete, "/authenticator", ""),
		"adminListProviders": {send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodGet, providersPath, "")(c)
		}},
		"adminCreateProvider": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodPost, providersPath, `{"slug":"eve","display_name":"Eve",`+
				`"issuer":"https://eve.example.com","client_id":"eve","enabled":true}`)(c)
		}},
		"adminPutProvider": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodPut, providersPath+"/"+unknownID,
				`{"slug":"eve","display_name":"Eve","client_id":"eve","enabled":true}`)(c)
		}},
		"adminDeleteProvider": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodDelete, providersPath+"/"+unknownID, "")(c)
		}},
		"adminListSettings": {send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodGet, adminSettingsPath, "")(c)
		}},
		"adminPutSettings": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodPut, adminSettingsPath, `{"changes":[{"key":"site.title","value":"Eve"}]}`)(c)
		}},
		"adminPutSetting": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodPut, adminSettingsPath+"/site.title", `{"value":"Eve"}`)(c)
		}},
		"adminDeleteSetting": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodDelete, adminSettingsPath+"/site.title", "")(c)
		}},
		"adminGetPasswordSignIn": {send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodGet, passwordSignInPath, "")(c)
		}},
		"adminListSecurityEvents": {send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodGet, securityEventsPath, "")(c)
		}},
		"adminListLibraryFolders": {send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodGet, foldersPath, "")(c)
		}},
		"adminListLibraries": {send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodGet, librariesPath, "")(c)
		}},
		"adminCreateLibrary": {changes: true, send: func(c *testutil.Contract, id uuid.UUID, _ string) *http.Request {
			return request(http.MethodPost, librariesPath,
				`{"owner_id":"`+id.String()+`","name":"Eve","path":"/srv/eve"}`)(c)
		}},
		"adminUpdateLibrary": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodPatch, librariesPath+"/"+unknownID, `{"name":"Eve"}`)(c)
		}},
		"adminDeleteLibrary": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodDelete, librariesPath+"/"+unknownID, "")(c)
		}},
		"adminReadLibrary": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, _ string) *http.Request {
			return request(http.MethodPost, librariesPath+"/"+unknownID+"/read", "")(c)
		}},
		"adminRevokeInvite": {changes: true, send: func(c *testutil.Contract, _ uuid.UUID, id string) *http.Request {
			return request(http.MethodDelete, invitesPath+"/"+id, "")(c)
		}},
	}
}

// state sums up everything that an operation for administrators could change.
func (a *administration) state(t *testing.T) string {
	t.Helper()

	var state string

	err := a.f.pool.QueryRow(t.Context(), `SELECT concat_ws(' ',
		(SELECT string_agg(concat_ws('/', email, status), ',' ORDER BY email) FROM users),
		(SELECT string_agg(concat_ws('/', id, used_at, revoked_at), ',' ORDER BY id) FROM one_time_links),
		(SELECT string_agg(id::text, ',' ORDER BY id) FROM sessions),
		(SELECT string_agg(user_id::text, ',' ORDER BY user_id) FROM authenticators),
		(SELECT string_agg(slug, ',' ORDER BY slug) FROM identity_providers),
		(SELECT string_agg(name, ',' ORDER BY name) FROM libraries),
		(SELECT string_agg(concat_ws('/', key, value), ',' ORDER BY key) FROM settings),
		(SELECT count(*) FROM security_events))`).Scan(&state)
	if err != nil {
		t.Fatalf("reading the state: %v", err)
	}

	return state
}

// Nobody but an administrator reaches an operation, not even for their own account, and an administrator's browser
// does nothing for a page that was loaded for another user.
func TestAdminOperationsAreForAdministratorsOnly(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, memberID := a.join(t, memberEmail)
	invite := shownLink(t, createInvite(a.admin, "pending@example.com"))
	a.f.withAuthenticator(t, memberID)
	shownLink(t, issueResetLink(a.admin, memberID))
	visitor := browser(t, a.h)
	before := a.state(t)

	for name, operation := range adminOperations() {
		for _, target := range []uuid.UUID{a.adminID, memberID} {
			p := wantProblem(t, member.Do(operation.send(member, target, invite.ID)), http.StatusForbidden, "forbidden")
			if p.Detail == "" {
				t.Errorf("%s: the refusal does not explain itself", name)
			}

			wantProblem(t, visitor.Do(operation.send(visitor, target, invite.ID)),
				http.StatusUnauthorized, "unauthenticated")
		}

		if operation.changes {
			req := operation.send(a.admin, memberID, invite.ID)
			//nolint:canonicalheader // The contract's spelling; header names ignore case.
			req.Header.Set("ToneSmith-Expected-User", memberID.String())
			wantProblem(t, a.admin.Do(req), http.StatusConflict, "other_user_signed_in")
		}
	}

	if after := a.state(t); after != before {
		t.Errorf("a refused operation changed something:\n%s\nwant\n%s", after, before)
	}
}

func TestAdminOperationsReportAnIDThatNamesNothing(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	_, memberID := a.join(t, memberEmail)
	invite := shownLink(t, createInvite(a.admin, "pending@example.com"))
	reset := shownLink(t, issueResetLink(a.admin, memberID))
	before := a.state(t)

	// An ID of another kind names nothing either.
	for _, id := range []uuid.UUID{uuid.NewV7(), uuid.MustParse(invite.ID)} {
		for name, resp := range map[string]*http.Response{
			"adminDeleteUser":          deleteUser(a.admin, id),
			"adminSetUserStatus":       setStatus(a.admin, id, "disabled"),
			"adminIssueResetLink":      issueResetLink(a.admin, id),
			"adminRevokeResetLink":     revokeResetLink(a.admin, id),
			"adminEndUserSessions":     endSessions(a.admin, id),
			"adminRemoveAuthenticator": removeUserAuthenticator(a.admin, id),
		} {
			if p := wantProblem(t, resp, http.StatusNotFound, "not_found"); p.Detail == "" {
				t.Errorf("%s: the problem has no detail", name)
			}
		}
	}

	for _, id := range []string{uuid.NewV7().String(), reset.ID, memberID.String()} {
		if p := wantProblem(t, revokeInvite(a.admin, id), http.StatusNotFound, "not_found"); p.Detail == "" {
			t.Error("adminRevokeInvite: the problem has no detail")
		}
	}

	if after := a.state(t); after != before {
		t.Errorf("a refused operation changed something:\n%s\nwant\n%s", after, before)
	}
}

func TestAdministratorsCannotDoToThemselvesWhatSkipsAConfirmation(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	// With another active administrator the refusal is not the one for the last.
	a.join(t, opsEmail)
	before := a.state(t)

	for name, resp := range map[string]*http.Response{
		"disabling": setStatus(a.admin, a.adminID, "disabled"),
		"enabling":  setStatus(a.admin, a.adminID, "active"),
		"deleting":  deleteUser(a.admin, a.adminID),
		"resetting": issueResetLink(a.admin, a.adminID),
	} {
		if p := wantProblem(t, resp, http.StatusConflict, "own_account"); p.Detail == "" {
			t.Errorf("%s: the refusal does not explain itself", name)
		}
	}

	if after := a.state(t); after != before {
		t.Errorf("a refused operation changed something:\n%s\nwant\n%s", after, before)
	}

	// Ending one's own sessions stays possible.
	wantStatus(t, endSessions(a.admin, a.adminID), http.StatusNoContent)
	wantProblem(t, a.admin.Get("/api/v1/me"), http.StatusUnauthorized, "unauthenticated")
}

// An administrator who acts on another is not the last one, except when their own account is disabled while their
// request is on its way. A trigger does that between the check of the session and the change.
func TestTheLastActiveAdministratorIsKept(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	_, opsID := a.join(t, opsEmail)
	a.f.exec(t, `CREATE FUNCTION disable_actor() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN UPDATE users SET status = 'disabled' WHERE id = NEW.user_id; RETURN NEW; END $$`)
	a.f.exec(t, "CREATE TRIGGER disable_actor AFTER UPDATE ON sessions FOR EACH ROW EXECUTE FUNCTION disable_actor()")

	for name, send := range map[string]func() *http.Response{
		"disabling": func() *http.Response { return setStatus(a.admin, opsID, "disabled") },
		"deleting":  func() *http.Response { return deleteUser(a.admin, opsID) },
	} {
		// The use of the session is recorded, and the trigger fires, once a minute at most.
		a.f.exec(t, "UPDATE users SET status = 'active'")
		a.f.clock.Advance(time.Hour)

		if p := wantProblem(t, send(), http.StatusConflict, "last_admin"); p.Detail == "" {
			t.Errorf("%s: the refusal does not explain itself", name)
		}
	}

	if n := a.f.count(t, "SELECT count(*) FROM users WHERE id = $1 AND status = 'active'", opsID); n != 1 {
		t.Error("the last active administrator is gone")
	}
}

// The list says how each user can sign in, by the rule that keeps their last way in, and names no passkey.
func TestTheUserListSaysHowEachUserCanSignIn(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, _ := a.join(t, memberEmail)
	addPasskey(t, member, newDevice(), "Name Of A Passkey")

	methods := func() []any {
		t.Helper()

		list, body := a.list(t)
		if strings.Contains(body, "Name Of A Passkey") {
			t.Errorf("the list names a passkey: %s", body)
		}

		got := make([]any, len(list.Users))
		for i, user := range list.Users {
			got[i] = user["sign_in_methods"]
		}

		return got
	}

	want := []any{[]any{"password"}, []any{"password", "passkey"}}
	if got := methods(); !reflect.DeepEqual(got, want) {
		t.Errorf("sign_in_methods = %v, want %v", got, want)
	}

	a.f.setPasswordSignIn(t, false)

	want = []any{[]any{}, []any{"passkey"}}
	if got := methods(); !reflect.DeepEqual(got, want) {
		t.Errorf("sign_in_methods while password sign-in is off = %v, want %v", got, want)
	}
}

// A linked identity is a way to sign in while its provider is enabled, and the list names neither the provider nor the
// identity.
func TestTheUserListNamesAProviderAsAWayToSignIn(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	a.f.exec(t, `INSERT INTO identity_providers
		(id, slug, display_name, issuer, client_id, scopes, enabled, created_at, updated_at)
		VALUES ($1, 'corp', 'Name Of A Provider', 'https://login.example.com', 'tonesmith', '{openid}', true,
			$2, $2)`, uuid.NewV7(), a.f.clock.Now())
	a.f.exec(t, `INSERT INTO external_identities (id, user_id, provider_id, issuer, subject, linked_at)
		SELECT $1, $2, id, issuer, 'subject-of-ada', $3 FROM identity_providers`,
		uuid.NewV7(), a.adminID, a.f.clock.Now())

	wantMethods := func(want ...any) {
		t.Helper()

		list, body := a.list(t)
		if got := list.Users[0]["sign_in_methods"]; !reflect.DeepEqual(got, want) {
			t.Errorf("sign_in_methods = %v, want %v", got, want)
		}

		for _, hidden := range []string{"Name Of A Provider", "subject-of-ada", "corp"} {
			if strings.Contains(body, hidden) {
				t.Errorf("the list holds %q: %s", hidden, body)
			}
		}
	}

	wantMethods("password", "provider")

	a.f.exec(t, "UPDATE identity_providers SET enabled = false")
	wantMethods("password")
}

// What could give a lasting way in asks an administrator for a recent sign-in, as their own changes of that kind do: a
// session alone may be a stolen one. What takes access away does not, so that they can react at once.
func TestAnAdministratorGivesAccessOnlyAfterARecentSignIn(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	_, memberID := a.join(t, memberEmail)
	a.f.withAuthenticator(t, memberID)
	a.f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	before := a.state(t)
	provider := `{"slug":"eve","display_name":"Eve","client_id":"eve","enabled":true`
	password := adminSettingsPath + "/auth.password_sign_in"

	for name, resp := range map[string]*http.Response{
		"issuing a reset link":     issueResetLink(a.admin, memberID),
		"removing an app":          removeUserAuthenticator(a.admin, memberID),
		"inviting":                 createInvite(a.admin, "eve@example.com"),
		"enabling an account":      setStatus(a.admin, memberID, "active"),
		"adding a provider":        a.admin.JSON(http.MethodPost, providersPath, json.RawMessage(provider+`,"issuer":"https://eve.example.com"}`)),
		"changing a provider":      a.admin.JSON(http.MethodPut, providersPath+"/"+unknownID, json.RawMessage(provider+"}")),
		"password sign-in":         a.admin.JSON(http.MethodPut, password, json.RawMessage(`{"value":true}`)),
		"password sign-in default": a.admin.JSON(http.MethodDelete, password, nil),
		"password sign-in among settings": a.admin.JSON(http.MethodPut, adminSettingsPath,
			json.RawMessage(`{"changes":[{"key":"site.title","value":"x"},{"key":"auth.password_sign_in","value":true}]}`)),
	} {
		if p := wantProblem(t, resp, http.StatusForbidden, "reconfirmation_required"); p.Detail == "" {
			t.Errorf("%s: the refusal does not explain itself", name)
		}
	}

	if after := a.state(t); after != before {
		t.Errorf("a refused operation changed something:\n%s\nwant\n%s", after, before)
	}

	wantStatus(t, a.admin.JSON(http.MethodPut, adminSettingsPath+"/site.title", json.RawMessage(`{"value":"x"}`)),
		http.StatusOK)
	wantStatus(t, endSessions(a.admin, memberID), http.StatusNoContent)
	wantStatus(t, setStatus(a.admin, memberID, "disabled"), http.StatusNoContent)
}
