package httpapi_test

import (
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what administrators do to libraries through the API, and that nobody else does:
// 003/FR-001, 003/FR-002, 003/FR-005, 003/FR-006, 003/FR-025, 003/FR-027.

const (
	foldersPath   = "/api/v1/admin/library-folders"
	librariesPath = "/api/v1/admin/libraries"
)

// newLibraryWorld returns an instance whose library root holds the given folders.
func newLibraryWorld(t *testing.T, folders ...string) *administration {
	t.Helper()

	w := newAdministration(t)
	for _, folder := range folders {
		if err := os.MkdirAll(w.path(folder), 0o750); err != nil {
			t.Fatalf("making a folder: %v", err)
		}
	}

	return w
}

func (a *administration) path(folder string) string { return filepath.Join(a.f.libraryRoot, folder) }

func connectLibrary(c *testutil.Contract, owner uuid.UUID, name, path string) *http.Response {
	return c.JSON(http.MethodPost, librariesPath,
		map[string]string{"owner_id": owner.String(), "name": name, "path": path})
}

func renameLibrary(c *testutil.Contract, id, name string) *http.Response {
	return c.JSON(http.MethodPatch, librariesPath+"/"+id, map[string]string{"name": name})
}

// connectShared and setAudience take what the request says about the right to share as it is; owner is nil for
// everyone.
func connectShared(c *testutil.Contract, path string, more map[string]any) *http.Response {
	body := map[string]any{"owner_id": nil, "name": "Open tabs", "path": path}
	maps.Copy(body, more)

	return c.JSON(http.MethodPost, librariesPath, body)
}

func setAudience(c *testutil.Contract, id string, owner any, more map[string]any) *http.Response {
	body := map[string]any{"owner_id": owner}
	maps.Copy(body, more)

	return c.JSON(http.MethodPatch, librariesPath+"/"+id, body)
}

func allowAdding(c *testutil.Contract, id string, allowed bool) *http.Response {
	return c.JSON(http.MethodPatch, librariesPath+"/"+id, map[string]bool{"accepts_files": allowed})
}

func disconnectLibrary(c *testutil.Contract, id string) *http.Response {
	return c.JSON(http.MethodDelete, librariesPath+"/"+id, nil)
}

func readLibrary(c *testutil.Contract, id string) *http.Response {
	return c.JSON(http.MethodPost, librariesPath+"/"+id+"/read", nil)
}

func foldersIn(c *testutil.Contract, parent string) *http.Response {
	return c.Get(foldersPath + "?" + url.Values{"parent": {parent}}.Encode())
}

// connect connects a folder for owner and returns the id of the library.
func (a *administration) connect(t *testing.T, owner uuid.UUID, name, folder string) string {
	t.Helper()

	resp := connectLibrary(a.admin, owner, name, a.path(folder))
	wantStatus(t, resp, http.StatusCreated)

	var created map[string]any
	decodeBody(t, resp, &created)

	id, _ := created["id"].(string)
	if len(a.f.enqueued) != 1 || (<-a.f.enqueued).String() != id {
		t.Error("the first reading of the library was not asked for, once")
	}

	return id
}

// listLibraries returns the list; the entries are maps so that a test sees every member.
func listLibraries(t *testing.T, c *testutil.Contract) []map[string]any {
	t.Helper()

	resp := c.Get(librariesPath)
	wantStatus(t, resp, http.StatusOK)

	var list []map[string]any
	decodeBody(t, resp, &list)

	return list
}

// wantFieldRefused checks that resp refuses field and says why.
func wantFieldRefused(t *testing.T, resp *http.Response, field string) {
	t.Helper()

	p := wantProblem(t, resp, http.StatusUnprocessableEntity, "invalid_library")
	if len(p.Errors) != 1 || p.Errors[0].Field != field || p.Errors[0].Message == "" {
		t.Errorf("errors = %+v, want one that explains %s", p.Errors, field)
	}
}

func TestAdminChoosesAFolderLevelByLevelAndConnectsItForAUser(t *testing.T) {
	t.Parallel()

	w := newLibraryWorld(t, "Grace/Books", "Hidden/_drafts")
	_, memberID := w.join(t, memberEmail)

	if err := os.WriteFile(w.path("Grace/song.gp"), nil, 0o600); err != nil {
		t.Fatalf("writing a file: %v", err)
	}

	for _, level := range []struct {
		resp *http.Response
		want []map[string]any
	}{
		{w.admin.Get(foldersPath), []map[string]any{
			{"name": w.f.libraryRoot, "path": w.f.libraryRoot, "calibre": false},
		}},
		{foldersIn(w.admin, w.f.libraryRoot), []map[string]any{
			{"name": "Grace", "path": w.path("Grace"), "calibre": false},
			{"name": "Hidden", "path": w.path("Hidden"), "calibre": false},
		}},
		{foldersIn(w.admin, w.path("Grace")), []map[string]any{
			{"name": "Books", "path": w.path("Grace/Books"), "calibre": false},
		}},
		{foldersIn(w.admin, w.path("Hidden")), []map[string]any{}},
	} {
		wantStatus(t, level.resp, http.StatusOK)

		var got []map[string]any
		decodeBody(t, level.resp, &got)

		if !reflect.DeepEqual(got, level.want) {
			t.Errorf("folders = %v, want %v", got, level.want)
		}
	}

	id := w.connect(t, memberID, "  Guitar ", "Grace")
	want := []map[string]any{{
		"id": id, "owner_id": memberID.String(), "name": "Guitar", "path": w.path("Grace"), "tag": nil, "state": "new",
		"last_read_at": nil, "files": 0.0, "unreadable_files": 0.0, "shared_by": nil, "shared_at": nil,
		"accepts_files": false,
	}}

	if got := listLibraries(t, w.admin); !reflect.DeepEqual(got, want) {
		t.Errorf("libraries = %v, want %v", got, want)
	}

	if w.h.logs.Contains(w.f.libraryRoot) || w.h.logs.Contains("Guitar") {
		t.Errorf("the log tells what was connected:\n%s", w.h.logs.String())
	}
}

func TestAdminSeesTheStateAndCountsOfALibraryButNoNameOfAFile(t *testing.T) {
	t.Parallel()

	w := newLibraryWorld(t, "Grace")
	_, memberID := w.join(t, memberEmail)
	id := w.connect(t, memberID, "Guitar", "Grace")

	w.f.exec(
		t,
		"UPDATE libraries SET state = 'unreachable', skipped_files = 2, last_read_at = $1",
		startedAt().Add(time.Minute),
	)
	w.f.exec(t, `INSERT INTO files (id, library_id, path, size, modified_at, identity, kind, facts_state)
		SELECT gen_random_uuid(), $1::uuid, 'secret ' || state, 1, now(), decode(repeat('00', 32), 'hex'), 'tab', state
		FROM unnest(ARRAY['read', 'unreadable', 'waiting']) AS state`, id)

	resp := w.admin.Get(librariesPath)
	wantStatus(t, resp, http.StatusOK)

	body := readBody(t, resp)
	for _, want := range []string{
		`"state":"unreachable"`, `"last_read_at":"2026-12-09T10:01:00Z"`, `"files":3`, `"unreadable_files":3`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the list lacks %s: %s", want, body)
		}
	}

	if strings.Contains(body, "secret") {
		t.Errorf("the list names a file: %s", body)
	}
}

func TestAdminIsToldWhyAFolderCannotBeConnected(t *testing.T) {
	t.Parallel()

	w := newLibraryWorld(t, "Ada/Books", "Grace")
	w.connect(t, w.adminID, "Books", "Ada/Books")

	outside := filepath.Dir(w.f.libraryRoot)
	wantProblem(t, foldersIn(w.admin, outside), http.StatusNotFound, "not_found")
	wantFieldRefused(t, connectLibrary(w.admin, w.adminID, "Guitar", outside), "path")
	wantFieldRefused(t, connectLibrary(w.admin, w.adminID, " ", w.path("Grace")), "name")
	wantFieldRefused(t, connectLibrary(w.admin, uuid.NewV7(), "Guitar", w.path("Grace")), "owner_id")

	taken := wantProblem(t, connectLibrary(w.admin, w.adminID, "Guitar", w.path("Ada")),
		http.StatusConflict, "folder_taken")
	if taken.Detail == "" {
		t.Error("the refusal of a taken folder does not explain itself")
	}

	if list := listLibraries(t, w.admin); len(list) != 1 || len(w.f.enqueued) != 0 {
		t.Errorf("libraries = %v, want only the one from before, and no other reading", list)
	}
}

func TestAdminIsToldThatTheServiceMayNotReadAFolder(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root may list every folder")
	}

	w := newLibraryWorld(t, "Ada")
	if err := os.Chmod(w.path("Ada"), 0); err != nil {
		t.Fatalf("taking the rights away: %v", err)
	}

	for name, resp := range map[string]*http.Response{
		"looking into it": foldersIn(w.admin, w.path("Ada")),
		"connecting it":   connectLibrary(w.admin, w.adminID, "Guitar", w.path("Ada")),
	} {
		p := wantProblem(t, resp, http.StatusUnprocessableEntity, "folder_unreadable")
		if !strings.Contains(p.Detail, "no right to read") || strings.Contains(p.Detail, w.f.libraryRoot) {
			t.Errorf("%s: detail = %q, want the missing right and no path", name, p.Detail)
		}
	}
}

func TestAdminRenamesReadsAndDisconnectsALibrary(t *testing.T) {
	t.Parallel()

	w := newLibraryWorld(t, "Ada")
	id := w.connect(t, w.adminID, "Guitar", "Ada")

	wantStatus(t, renameLibrary(w.admin, id, "Lessons"), http.StatusNoContent)
	wantFieldRefused(t, renameLibrary(w.admin, id, " "), "name")

	if got := listLibraries(t, w.admin)[0]["name"]; got != "Lessons" {
		t.Errorf("name = %v, want Lessons", got)
	}

	wantStatus(t, readLibrary(w.admin, id), http.StatusNoContent)

	if len(w.f.enqueued) != 1 || (<-w.f.enqueued).String() != id {
		t.Error("the reading was not asked for, once")
	}

	wantStatus(t, disconnectLibrary(w.admin, id), http.StatusNoContent)

	if list := listLibraries(t, w.admin); len(list) != 0 {
		t.Errorf("libraries = %v, want none", list)
	}

	if _, err := os.Stat(w.path("Ada")); err != nil {
		t.Errorf("the folder is gone: %v", err)
	}

	for name, resp := range map[string]*http.Response{
		"renaming":      renameLibrary(w.admin, id, "Lessons"),
		"reading":       readLibrary(w.admin, id),
		"disconnecting": disconnectLibrary(w.admin, id),
	} {
		if p := wantProblem(t, resp, http.StatusNotFound, "not_found"); p.Detail == "" {
			t.Errorf("%s a library that is gone: the problem has no detail", name)
		}
	}
}

func confirmed() map[string]any { return map[string]any{"confirm_right_to_share": true} }

// newSharingWorld returns an instance with a library of the administrator that holds one song, and a second folder
// "Open".
func newSharingWorld(t *testing.T) (*administration, string) {
	t.Helper()

	w := newLibraryWorld(t, "Ada", "Open")
	id := w.connect(t, w.adminID, "Guitar", "Ada")
	w.f.exec(t, `INSERT INTO files (id, library_id, path, size, modified_at, identity, kind, facts_state)
		VALUES (gen_random_uuid(), $1::uuid, 'Songs/Ada/Blues.gp', 1, now(), decode(repeat('00', 32), 'hex'), 'tab',
			'read')`, id)

	return w, id
}

// 003/FR-026: nothing is shared until the administrator confirms the right to.
func TestSharingALibraryNeedsAConfirmation(t *testing.T) {
	t.Parallel()

	w, id := newSharingWorld(t)
	before := listLibraries(t, w.admin)

	for name, said := range map[string]map[string]any{
		"nothing": {}, "no": {"confirm_right_to_share": false},
	} {
		for what, resp := range map[string]*http.Response{
			"connecting": connectShared(w.admin, w.path("Open"), said), "sharing": setAudience(w.admin, id, nil, said),
		} {
			if p := wantProblem(t, resp, http.StatusBadRequest, "sharing_unconfirmed"); p.Detail == "" {
				t.Errorf("%s with %s said: the refusal does not explain itself", what, name)
			}
		}
	}

	wantFieldRefused(t, setAudience(w.admin, id, unknownID, nil), "owner_id")

	if after := listLibraries(t, w.admin); !reflect.DeepEqual(after, before) {
		t.Errorf("libraries = %v, want %v", after, before)
	}
}

func TestAdminSharesALibraryAndStopsSharingIt(t *testing.T) {
	t.Parallel()

	w, id := newSharingWorld(t)
	member, _ := w.join(t, memberEmail)
	found := func() string {
		resp := member.Get("/api/v1/library/entries?q=blues")
		wantStatus(t, resp, http.StatusOK)

		return readBody(t, resp)
	}

	wantStatus(t, setAudience(w.admin, id, nil, confirmed()), http.StatusNoContent)
	wantStatus(t, connectShared(w.admin, w.path("Open"), confirmed()), http.StatusCreated)

	for _, one := range listLibraries(t, w.admin) {
		if one["owner_id"] != nil || one["shared_by"] != w.adminID.String() || one["shared_at"] == nil {
			t.Errorf("library = %v, want it shared by the administrator", one)
		}
	}

	if body := found(); !strings.Contains(body, `"title":"Blues"`) || !strings.Contains(body, `"shared":true`) {
		t.Errorf("another user finds %s, want the shared song", body)
	}

	wantStatus(t, setAudience(w.admin, id, w.adminID.String(), nil), http.StatusNoContent)

	if body := found(); strings.Contains(body, "Blues") {
		t.Errorf("no longer shared, but another user finds %s", body)
	}

	if w.h.logs.Contains(w.f.libraryRoot) || w.h.logs.Contains("Blues") {
		t.Errorf("the log tells what was shared:\n%s", w.h.logs.String())
	}
}

func TestAdminDoesNotShowTheLibraryOfAnotherUser(t *testing.T) {
	t.Parallel()

	w, id := newSharingWorld(t)
	_, memberID := w.join(t, memberEmail)
	wantStatus(t, setAudience(w.admin, id, memberID.String(), nil), http.StatusNoContent)

	for _, owner := range []any{nil, w.adminID.String()} {
		p := wantProblem(t, setAudience(w.admin, id, owner, confirmed()), http.StatusForbidden, "library_of_other_user")
		if p.Detail == "" {
			t.Error("the refusal does not explain itself")
		}
	}

	if got := listLibraries(t, w.admin)[0]["owner_id"]; got != memberID.String() {
		t.Errorf("owner = %v, want the member", got)
	}
}

// 004/FR-017: adding is off until an administrator allows it, also for the folder of another user. Why it cannot be is
// told, without the path.
func TestAdminAllowsFilesToBeAdded(t *testing.T) {
	t.Parallel()

	w := newLibraryWorld(t, "Grace")
	_, memberID := w.join(t, memberEmail)
	id := w.connect(t, memberID, "Guitar", "Grace")
	requireAccepts := func(want any) {
		t.Helper()

		if got := listLibraries(t, w.admin)[0]["accepts_files"]; got != want {
			t.Errorf("accepts_files = %v, want %v", got, want)
		}
	}

	wantStatus(t, allowAdding(w.admin, id, true), http.StatusNoContent)
	requireAccepts(true)

	if err := os.Rename(w.path("Grace"), w.path("Away")); err != nil {
		t.Fatalf("moving the folder: %v", err)
	}

	wantStatus(t, allowAdding(w.admin, id, false), http.StatusNoContent)
	requireAccepts(false)

	p := wantProblem(t, allowAdding(w.admin, id, true), http.StatusConflict, "library_not_writable")
	if !strings.Contains(p.Detail, "right to write") || strings.Contains(p.Detail, w.f.libraryRoot) {
		t.Errorf("detail = %q, want what to do and no path", p.Detail)
	}

	requireAccepts(false)
	wantProblem(t, allowAdding(w.admin, unknownID, true), http.StatusNotFound, "not_found")

	if w.h.logs.Contains(w.f.libraryRoot) || w.h.logs.Contains("Guitar") {
		t.Errorf("the log tells of which library it was:\n%s", w.h.logs.String())
	}
}

func TestNoFilesAreAddedToASharedLibrary(t *testing.T) {
	t.Parallel()

	w, id := newSharingWorld(t)
	wantStatus(t, allowAdding(w.admin, id, true), http.StatusNoContent)
	wantStatus(t, setAudience(w.admin, id, nil, confirmed()), http.StatusNoContent)

	p := wantProblem(t, allowAdding(w.admin, id, true), http.StatusConflict, "library_not_eligible")
	if p.Detail == "" {
		t.Error("the refusal does not explain itself")
	}

	if one := listLibraries(t, w.admin)[0]; !reflect.DeepEqual(one["accepts_files"], false) {
		t.Errorf("library = %v, want one that accepts no files", one)
	}
}

// Whoever is no administrator is refused alike for what is there and what is not, for their own library too, and the
// refusal names nothing of it.
func TestLibrariesAreAdministeredByAdministratorsOnly(t *testing.T) {
	t.Parallel()

	w := newLibraryWorld(t, "Grace")
	member, memberID := w.join(t, memberEmail)
	id := w.connect(t, memberID, "Guitar", "Grace")
	before := listLibraries(t, w.admin)

	for name, resp := range map[string]*http.Response{
		"listing the roots":            member.Get(foldersPath),
		"listing a folder":             foldersIn(member, w.f.libraryRoot),
		"listing a folder not there":   foldersIn(member, w.path("nothing")),
		"listing tags":                 tagsOf(member, w.path("Grace")),
		"listing tags of nothing":      tagsOf(member, w.path("nothing")),
		"changing the tag":             retag(member, id, "Tab"),
		"listing the libraries":        member.Get(librariesPath),
		"connecting":                   connectLibrary(member, memberID, "Mine", w.path("Grace")),
		"renaming":                     renameLibrary(member, id, "Mine"),
		"renaming one not there":       renameLibrary(member, unknownID, "Mine"),
		"connecting for everyone":      connectShared(member, w.path("Grace"), confirmed()),
		"sharing":                      setAudience(member, id, nil, confirmed()),
		"sharing one not there":        setAudience(member, unknownID, nil, confirmed()),
		"allowing files to be added":   allowAdding(member, id, true),
		"allowing it for one unknown":  allowAdding(member, unknownID, true),
		"disconnecting":                disconnectLibrary(member, id),
		"disconnecting one not there":  disconnectLibrary(member, unknownID),
		"reading":                      readLibrary(member, id),
		"reading a library, not there": readLibrary(member, unknownID),
	} {
		wantStatus(t, resp, http.StatusForbidden)

		if body := readBody(t, resp); !strings.Contains(body, `"code":"forbidden"`) ||
			strings.Contains(body, w.f.libraryRoot) || strings.Contains(body, "Guitar") {
			t.Errorf("%s: the refusal is %s, want forbidden and nothing about the library", name, body)
		}
	}

	if after := listLibraries(t, w.admin); !reflect.DeepEqual(after, before) || len(w.f.enqueued) != 0 {
		t.Errorf("a refused operation changed something: %v, want %v", after, before)
	}
}
