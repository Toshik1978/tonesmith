package httpapi_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the list of security events that administrators read: 001/FR-042, 001/FR-044.

const securityEventsPath = "/api/v1/admin/security-events"

// listedEvent is a decoded SecurityEvent.
type listedEvent struct {
	ID            string         `json:"id"`
	OccurredAt    time.Time      `json:"occurred_at"`
	Kind          string         `json:"kind"`
	Actor         *string        `json:"actor"`
	ActorID       *uuid.UUID     `json:"actor_id"`
	Target        *string        `json:"target"`
	TargetID      *uuid.UUID     `json:"target_id"`
	IP            *string        `json:"ip"`
	CorrelationID string         `json:"correlation_id"`
	Detail        map[string]any `json:"detail"`
}

// eventPage is the decoded response of adminListSecurityEvents.
type eventPage struct {
	Events     []listedEvent `json:"events"`
	NextCursor *string       `json:"next_cursor"`
}

// listEvents fetches the security events through c, whose session must be an administrator's; query is the raw
// query string.
func listEvents(t *testing.T, c *testutil.Contract, query string) eventPage {
	t.Helper()

	resp := c.Get(securityEventsPath + query)
	wantStatus(t, resp, http.StatusOK)

	var page eventPage
	decodeBody(t, resp, &page)

	return page
}

// record stores an event at the fixture's current time.
func (f *accountsFixture) record(t *testing.T, event securitylog.Event) {
	t.Helper()

	if err := securitylog.NewRecorder(f.pool, f.clock).Record(t.Context(), event); err != nil {
		t.Fatalf("Record(%s): %v", event.Kind, err)
	}
}

// requireEvent checks the kind, actor, target, address and detail of a listed event; nil means the field is null.
// The IDs of the parties are not compared.
func requireEvent(t *testing.T, got, want listedEvent) {
	t.Helper()

	got.ID, got.OccurredAt, got.CorrelationID = "", time.Time{}, ""
	got.ActorID, got.TargetID = nil, nil
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s event = %+v, want %+v", want.Kind, got, want)
	}
}

func TestAdminListSecurityEventsListsNewestFirstWithEmailsInsteadOfIDs(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	_, memberID := a.join(t, memberEmail)

	a.f.clock.Advance(time.Hour)
	a.f.record(t, securitylog.Event{
		Kind: securitylog.InstanceSettingChanged, ActorUserID: a.adminID,
		Detail: map[string]string{"key": "site.title"},
	})
	a.f.clock.Advance(time.Minute)
	a.f.record(t, securitylog.Event{
		Kind: securitylog.UserDisabled, ActorUserID: a.adminID, TargetUserID: memberID,
		IP: netip.MustParseAddr("192.0.2.7"),
	})

	body := readBody(t, a.admin.Get(securityEventsPath))
	checkEventListKeys(t, body)

	var page eventPage
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}

	if page.NextCursor != nil {
		t.Errorf("next_cursor = %q, want null: everything fits", *page.NextCursor)
	}

	if len(page.Events) < 2 {
		t.Fatalf("events = %+v, want at least the two recorded", page.Events)
	}

	if want := startedAt().Add(time.Hour + time.Minute); !page.Events[0].OccurredAt.Equal(want) {
		t.Errorf("newest event at %v, want %v", page.Events[0].OccurredAt, want)
	}

	requireEvent(t, page.Events[0], listedEvent{
		Kind: "user_disabled", Actor: new(adminEmail), Target: new(memberEmail), IP: new("192.0.2.7"),
		Detail: map[string]any{},
	})
	requireEvent(t, page.Events[1], listedEvent{
		Kind: "instance_setting_changed", Actor: new(adminEmail), Detail: map[string]any{"key": "site.title"},
	})

	if !slices.IsSortedFunc(page.Events, func(a, b listedEvent) int { return b.OccurredAt.Compare(a.OccurredAt) }) {
		t.Errorf("events are not newest first: %+v", page.Events)
	}
}

// checkEventListKeys checks that the list body and every event in it carry exactly the keys of the contract.
func checkEventListKeys(t *testing.T, body string) {
	t.Helper()

	var list struct {
		Events []map[string]any `json:"events"`
	}

	var whole map[string]any
	if err := json.Unmarshal([]byte(body), &whole); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}

	if got := slices.Sorted(maps.Keys(whole)); !slices.Equal(got, []string{"events", "next_cursor"}) {
		t.Errorf("the list has the members %v", got)
	}

	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list.Events) == 0 {
		t.Fatalf("list = %s, %v; want events", body, err)
	}

	want := []string{
		"actor", "actor_id", "correlation_id", "detail", "id", "ip", "kind", "occurred_at", "target", "target_id",
	}
	for _, event := range list.Events {
		if got := slices.Sorted(maps.Keys(event)); !slices.Equal(got, want) {
			t.Errorf("an event has the members %v, want %v", got, want)
		}
	}
}

func TestAdminListSecurityEventsPagesThroughEventsOfTheSameInstant(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	// Eleven events at one instant, so only their IDs order them, plus the ones sign-up recorded before.
	a.f.clock.Advance(time.Hour)

	for range 11 {
		a.f.record(t, securitylog.Event{Kind: securitylog.SignedOut})
	}

	want := a.f.eventIDsNewestFirst(t)

	var got []string

	query, pages := "?limit=4", 0

	for {
		page := listEvents(t, a.admin, query)
		pages++

		for _, event := range page.Events {
			got = append(got, event.ID)
		}

		if page.NextCursor == nil {
			break
		}

		if len(page.Events) != 4 {
			t.Fatalf("page %d holds %d events but has a next cursor, want a full page", pages, len(page.Events))
		}

		if _, err := uuid.Parse(*page.NextCursor); err == nil || *page.NextCursor == "" {
			t.Errorf("next_cursor = %q, want an opaque value", *page.NextCursor)
		}

		query = "?limit=4&cursor=" + url.QueryEscape(*page.NextCursor)
	}

	if !slices.Equal(got, want) {
		t.Errorf("paged IDs = %v, want %v: none missing, none repeated", got, want)
	}

	if wantPages := (len(want) + 3) / 4; pages != wantPages {
		t.Errorf("pages = %d, want %d", pages, wantPages)
	}
}

// eventIDsNewestFirst returns the IDs of every stored security event, newest first.
func (f *accountsFixture) eventIDsNewestFirst(t *testing.T) []string {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), `SELECT id::text FROM security_events ORDER BY occurred_at DESC, id DESC`)
	if err != nil {
		t.Fatalf("reading event IDs: %v", err)
	}
	defer rows.Close()

	var ids []string

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scanning an event ID: %v", err)
		}

		ids = append(ids, id)
	}

	if err := rows.Err(); err != nil {
		t.Fatalf("reading event IDs: %v", err)
	}

	return ids
}

func TestAdminListSecurityEventsDefaultsToFiftyEvents(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	for range 55 {
		a.f.record(t, securitylog.Event{Kind: securitylog.SignedOut})
	}

	page := listEvents(t, a.admin, "")
	if len(page.Events) != 50 || page.NextCursor == nil {
		t.Errorf("default page = %d events, next cursor %v; want 50 events and a next cursor", len(page.Events),
			page.NextCursor)
	}

	all := a.f.count(t, "SELECT count(*) FROM security_events")
	if page = listEvents(t, a.admin, "?limit=200"); len(page.Events) != all {
		t.Errorf("limit=200 page = %d events, want all %d", len(page.Events), all)
	}
}

func TestAdminListSecurityEventsRefusesAMalformedCursor(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	for _, cursor := range []string{"garbage", "!!!", "MTIzNA"} {
		p := wantProblem(t, a.admin.Get(securityEventsPath+"?cursor="+url.QueryEscape(cursor)),
			http.StatusBadRequest, "invalid_request")
		wantFields(t, p, "cursor")
	}
}

func TestAdminListSecurityEventsNamesADeletedActorOrTargetByID(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	_, memberID := a.join(t, memberEmail)

	a.f.clock.Advance(time.Hour)
	a.f.record(t, securitylog.Event{Kind: securitylog.UserDisabled, ActorUserID: memberID, TargetUserID: memberID})
	a.f.record(t, securitylog.Event{Kind: securitylog.UserEnabled, ActorUserID: a.adminID, TargetUserID: memberID})

	wantStatus(t, deleteUser(a.admin, memberID), http.StatusNoContent)

	byKind := map[string]listedEvent{}
	for _, event := range listEvents(t, a.admin, "?limit=200").Events {
		byKind[event.Kind] = event
	}

	// The address of the deleted user is gone and their ID stays; the administrator stays as they are.
	for kind, ids := range map[string][2]uuid.UUID{
		"user_deleted": {a.adminID, memberID}, "user_disabled": {memberID, memberID}, "invite_used": {memberID, memberID},
	} {
		event := byKind[kind]
		if event.ActorID == nil || event.TargetID == nil || [2]uuid.UUID{*event.ActorID, *event.TargetID} != ids {
			t.Errorf("%s names %v and %v, want %v", kind, event.ActorID, event.TargetID, ids)
		}
	}

	requireEvent(t, byKind["user_deleted"], listedEvent{
		Kind: "user_deleted", Actor: new(adminEmail), IP: new(peerAddr), Detail: map[string]any{},
	})
	requireEvent(t, byKind["user_disabled"], listedEvent{Kind: "user_disabled", Detail: map[string]any{}})
	requireEvent(t, byKind["user_enabled"], listedEvent{
		Kind: "user_enabled", Actor: new(adminEmail), Detail: map[string]any{},
	})

	if joined := byKind["invite_used"]; joined.Actor != nil {
		t.Errorf("invite_used actor = %q, want none: the new user is deleted", *joined.Actor)
	}
}

func TestAdminListSecurityEventsNeverShowsSecrets(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	admin := browser(t, f.harness(t, adminEmail))
	setup := f.issue(t, adminEmail)
	signedUp := completeLink(admin, setup, adminName, goodPassword)
	wantStatus(t, signedUp, http.StatusNoContent)
	link := invite(t, admin, memberEmail)

	resp := admin.Get(securityEventsPath + "?limit=200")
	wantStatus(t, resp, http.StatusOK)
	body := readBody(t, resp)

	cookies := signedUp.Cookies()
	if len(cookies) == 0 {
		t.Fatal("signing up set no session cookie")
	}

	for name, secret := range map[string]string{
		"password": goodPassword, "administrator's session token": cookies[0].Value,
		"setup link token": setup, "invite token": link.token(),
	} {
		if strings.Contains(body, secret) {
			t.Errorf("the security events hold the %s", name)
		}
	}
}

// kindsNotRecorded are the kinds that the schema has and nothing records yet: no administrator can allow files to be
// added to a library. A kind leaves this list when something records it.
func kindsNotRecorded() []securitylog.Kind {
	return []securitylog.Kind{securitylog.LibraryAddingAllowed, securitylog.LibraryAddingEnded}
}

// Every kind of event there is, made as a person or the operator makes it, is in the list with its time, who did it and
// from where. The setup link is the operator's, issued by the service that the command line calls.
func TestEveryKindOfSecurityEventIsListed(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t) // setup_link_issued, and the administrator's account
	w.setUpAndUseAccount(t)
	w.administerAccounts(t)

	// Who did something is shown as long as they have an account, so this is checked before accounts are deleted.
	for _, event := range listEvents(t, w.admin, "?limit=200").Events {
		// Nobody is signed in when the operator prints a link or a sign-in fails.
		anonymous := event.Kind == string(securitylog.SetupLinkIssued) || event.Kind == string(securitylog.SignInFailed)
		if anonymous != (event.Actor == nil) {
			t.Errorf("%s: actor = %v, want one: %t", event.Kind, event.Actor, !anonymous)
		}
	}

	w.deleteAccounts(t)

	var got []securitylog.Kind

	for _, event := range listEvents(t, w.admin, "?limit=200").Events {
		kind := securitylog.Kind(event.Kind)
		got = append(got, kind)

		if event.OccurredAt.IsZero() {
			t.Errorf("%s has no time", kind)
		}

		byOperator := kind == securitylog.SetupLinkIssued
		if byOperator != (event.IP == nil) || (!byOperator && *event.IP != peerAddr) {
			t.Errorf("%s: address = %v", kind, event.IP)
		}
	}

	slices.Sort(got)

	want := slices.DeleteFunc(securitylog.Kinds(), func(kind securitylog.Kind) bool {
		return slices.Contains(kindsNotRecorded(), kind)
	})
	slices.Sort(want)

	if got = slices.Compact(got); !slices.Equal(got, want) {
		t.Errorf("listed kinds = %v, want %v", got, want)
	}
}

// setUpAndUseAccount does what a user can do about their own account, as one who is invited.
func (w *oidcWorld) setUpAndUseAccount(t *testing.T) {
	t.Helper()

	w.corp(t)                        // provider_changed
	user := w.member(t, memberEmail) // invite_issued, invite_used

	wantProblem(t, signIn(w.browser(t), memberEmail, wrongPassword), http.StatusUnauthorized, "invalid_credentials")
	other := w.browser(t)
	wantStatus(t, signIn(other, memberEmail, goodPassword), http.StatusNoContent) // sign_in_succeeded
	wantStatus(t, signOut(other), http.StatusNoContent)

	wantStatus(t, rename(user, "Grace B. Hopper"), http.StatusOK)
	wantStatus(t, changePassword(user, goodPassword, newPassword), http.StatusNoContent)
	wantStatus(t, user.JSON(http.MethodPost, exportPath, nil), http.StatusOK)

	requireRedirect(t, w.run(t, user, "intent=link"), "/settings/identities")
	linked := identitiesOf(t, user)
	wantStatus(t, user.JSON(http.MethodDelete, "/api/v1/me/identities/"+linked[0].ID, nil), http.StatusNoContent)

	app := w.setUpApp(t, user) // authenticator_added
	var codes recoveryCodes
	decodeSecret(t, user.JSON(http.MethodPost, recoveryPath, nil), http.StatusOK, &codes)
	if len(codes.Codes) == 0 || len(app.codes) == 0 {
		t.Fatal("no recovery codes")
	}

	recovery := w.browser(t)
	wantStatus(t, signIn(recovery, memberEmail, newPassword), http.StatusOK)
	wantStatus(t, finishWithCode(recovery, codes.Codes[0]), http.StatusOK) // recovery_code_used

	removed := addPasskey(t, user, newDevice(), "Spare")
	wantStatus(t, removePasskey(user, removed.ID), http.StatusNoContent)
	addPasskey(t, user, newDevice(), "Laptop")
	wantStatus(t, removePassword(user), http.StatusNoContent)
}

// administerAccounts does what an administrator does to accounts, to the one of the user who was invited before.
func (w *oidcWorld) administerAccounts(t *testing.T) {
	t.Helper()

	id := w.userID(t, memberEmail)

	wantStatus(t, removeUserAuthenticator(w.admin, id), http.StatusNoContent)
	wantStatus(t, endSessions(w.admin, id), http.StatusNoContent)
	shownLink(t, issueResetLink(w.admin, id))
	wantStatus(t, revokeResetLink(w.admin, id), http.StatusNoContent)
	wantStatus(t, setStatus(w.admin, id, "disabled"), http.StatusNoContent)
	wantStatus(t, setStatus(w.admin, id, "active"), http.StatusNoContent)
	wantStatus(t, revokeInvite(w.admin, invite(t, w.admin, "pending@example.com").ID), http.StatusNoContent)
	wantStatus(t, putInstance(w.admin, settings.PasswordSignInKey, true), http.StatusOK)

	wantStatus(t, connectShared(w.admin, w.libraryRoot, confirmed()), http.StatusCreated)
	library := (<-w.enqueued).String()
	wantStatus(t, setAudience(w.admin, library, id, nil), http.StatusNoContent)
	wantStatus(t, disconnectLibrary(w.admin, library), http.StatusNoContent)
}

// deleteAccounts lets a second user delete their account, and the administrator that of the first.
func (w *oidcWorld) deleteAccounts(t *testing.T) {
	t.Helper()

	id := w.userID(t, memberEmail)
	leaving := w.member(t, "leaving@example.com")
	wantStatus(t, deleteAccount(leaving, goodPassword), http.StatusNoContent)
	wantStatus(t, deleteUser(w.admin, id), http.StatusNoContent)
}
