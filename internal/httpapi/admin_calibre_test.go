package httpapi_test

import (
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove how administrators connect a library of Calibre through the API (003/FR-004), and that
// neither its folder nor a tag is recorded or told to anyone else (003/FR-025, 003/FR-027).

const tagsPath = "/api/v1/admin/library-tags"

func tagsOf(c *testutil.Contract, path string) *http.Response {
	return c.Get(tagsPath + "?" + url.Values{"path": {path}}.Encode())
}

func retag(c *testutil.Contract, id, tag string) *http.Response {
	return c.JSON(http.MethodPatch, librariesPath+"/"+id, map[string]string{"tag": tag})
}

func connectTagged(w *administration, folder, tag string) *http.Response {
	return w.admin.JSON(http.MethodPost, librariesPath, map[string]string{
		"owner_id": w.adminID.String(), "name": "Books", "path": w.path(folder), "tag": tag,
	})
}

func TestAdminConnectsACalibreLibraryByATag(t *testing.T) {
	t.Parallel()

	w := newLibraryWorld(t, "Ada", "Plain")
	testutil.CalibreDatabase(t, w.path("Ada"),
		testutil.CalibreBook{UUID: "one", Title: "Chords", Tags: []string{"Guitar", "Theory"}},
		testutil.CalibreBook{UUID: "two", Title: "Scales", Tags: []string{"Guitar"}})

	var folders []map[string]any
	decodeBody(t, foldersIn(w.admin, w.f.libraryRoot), &folders)

	marked := []map[string]any{
		{"name": "Ada", "path": w.path("Ada"), "calibre": true},
		{"name": "Plain", "path": w.path("Plain"), "calibre": false},
	}
	if !reflect.DeepEqual(folders, marked) {
		t.Errorf("folders = %v, want %v", folders, marked)
	}

	resp := tagsOf(w.admin, w.path("Ada"))
	wantStatus(t, resp, http.StatusOK)

	var tags []map[string]any
	decodeBody(t, resp, &tags)

	want := []map[string]any{{"name": "Guitar", "books": 2.0}, {"name": "Theory", "books": 1.0}}
	if !reflect.DeepEqual(tags, want) {
		t.Errorf("tags = %v, want %v", tags, want)
	}

	wantFieldRefused(t, connectLibrary(w.admin, w.adminID, "Books", w.path("Ada")), "tag")
	wantFieldRefused(t, connectTagged(w, "Ada", "guitar"), "tag")
	wantFieldRefused(t, connectTagged(w, "Plain", "Guitar"), "tag")

	resp = connectTagged(w, "Ada", "Guitar")
	wantStatus(t, resp, http.StatusCreated)

	var created map[string]any
	decodeBody(t, resp, &created)

	id, _ := created["id"].(string)
	<-w.f.enqueued

	wantFieldRefused(t, retag(w.admin, id, "Piano"), "tag")
	wantStatus(t, retag(w.admin, id, "Theory"), http.StatusNoContent)

	if len(w.f.enqueued) != 1 {
		t.Errorf("%d readings were asked for, want one with the new tag", len(w.f.enqueued))
	}

	if list := listLibraries(t, w.admin); created["tag"] != "Guitar" || list[0]["tag"] != "Theory" {
		t.Errorf("the tag is %v and then %v, want Guitar and Theory", created["tag"], list[0]["tag"])
	}
}

func TestAdminSeesThatNoBookHasTheTagAnyMore(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	w.storedLibrary(t, &w.adminID)
	w.f.exec(t, "UPDATE libraries SET kind = 'calibre', tag = 'Guitar', state = 'no_tagged_books'")

	if list := listLibraries(t, w.admin); list[0]["state"] != "no_tagged_books" {
		t.Errorf("libraries = %v, want the state no_tagged_books", list)
	}
}

// The path and the tag come with the request, and the tags from a file.
func TestTheFolderAndTheTagsOfCalibreAreNotRecorded(t *testing.T) {
	t.Parallel()

	w := newLibraryWorld(t, "Quizzaciously", "Damaged-quizzaciously", "Locked-quizzaciously")
	member, _ := w.join(t, memberEmail)

	testutil.CalibreDatabase(t, w.path("Quizzaciously"),
		testutil.CalibreBook{UUID: "one", Title: "Quizzaciously", Tags: []string{"Quizzaciously"}})

	if err := os.WriteFile(w.path("Damaged-quizzaciously/metadata.db"), []byte("quizzaciously"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(w.path("Locked-quizzaciously"), 0); err != nil {
		t.Fatal(err)
	}

	requireSilent := func(name string, resp *http.Response, status int) {
		t.Helper()
		wantStatus(t, resp, status)

		body := strings.ToLower(readBody(t, resp))
		if status != http.StatusOK && strings.Contains(body, "uizzaciously") {
			t.Errorf("%s: the answer is %s, want no name in it", name, body)
		}
	}

	requireSilent("the tags", tagsOf(w.admin, w.path("Quizzaciously")), http.StatusOK)
	requireSilent("no path", w.admin.DoInvalid(w.admin.NewRequest(
		http.MethodGet, tagsPath+"?folder=quizzaciously", nil,
	)), http.StatusBadRequest)
	requireSilent("a path that is too long", w.admin.DoInvalid(w.admin.NewRequest(
		http.MethodGet, tagsPath+"?path="+strings.Repeat("quizzaciously", 400), nil,
	)), http.StatusBadRequest)
	requireSilent("no such folder", tagsOf(w.admin, w.path("quizzaciously")), http.StatusNotFound)
	requireSilent("another user", tagsOf(member, w.path("Quizzaciously")), http.StatusForbidden)
	requireSilent("a damaged one", tagsOf(w.admin, w.path("Damaged-quizzaciously")), http.StatusUnprocessableEntity)
	requireSilent("a wrong tag", connectTagged(w, "Quizzaciously", "quizzaciously"), http.StatusUnprocessableEntity)

	if os.Geteuid() != 0 {
		requireSilent("no right", tagsOf(w.admin, w.path("Locked-quizzaciously")), http.StatusUnprocessableEntity)
	}

	// A failure of the database, which is logged.
	w.f.exec(t, "ALTER TABLE libraries RENAME TO gone")
	requireSilent("a failure", tagsOf(w.admin, w.path("Quizzaciously")), http.StatusInternalServerError)

	if logs := w.h.logs.String(); !strings.Contains(logs, "operation failed") ||
		strings.Contains(strings.ToLower(logs), "uizzaciously") {
		t.Errorf("the log lacks the failure or has the name of a folder or tag:\n%s", logs)
	}
}
