package httpapi_test

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove how a user sorts through the API, that nobody sorts or learns about what is not theirs,
// and that names are not logged: 003/FR-015, 003/FR-016, 003/FR-025, 003/FR-027.

const (
	unsortedPath   = "/api/v1/library/unsorted"
	placementsPath = "/api/v1/library/placements"
	previewPath    = "/api/v1/library/song-preview"
	folderPath     = "/api/v1/library/folder"
)

func decide(c *testutil.Contract, library uuid.UUID, path, choice string, entry *uuid.UUID) *http.Response {
	body := map[string]any{"library_id": library, "path": path, "choice": choice}
	if entry != nil {
		body["entry_id"] = entry
	}

	return c.JSON(http.MethodPut, placementsPath, body)
}

func undo(c *testutil.Contract, library uuid.UUID, path string) *http.Response {
	query := url.Values{"library_id": {library.String()}, "path": {path}}

	return c.JSON(http.MethodDelete, placementsPath+"?"+query.Encode(), nil)
}

func previewSongs(c *testutil.Contract, library uuid.UUID, path, choice string) *http.Response {
	query := url.Values{"library_id": {library.String()}, "path": {path}, "choice": {choice}}

	return c.Get(previewPath + "?" + query.Encode())
}

func openFolder(c *testutil.Contract, library uuid.UUID, path string) *http.Response {
	query := url.Values{"library_id": {library.String()}, "path": {path}}

	return c.Get(folderPath + "?" + query.Encode())
}

func listed(t *testing.T, c *testutil.Contract, path string) map[string]any {
	t.Helper()

	resp := c.Get(path)
	wantStatus(t, resp, http.StatusOK)

	var page map[string]any
	decodeBody(t, resp, &page)

	return page
}

func wantListed(t *testing.T, c *testutil.Contract, path string, want map[string]any) {
	t.Helper()

	if got := listed(t, c, path); !reflect.DeepEqual(got, want) {
		t.Errorf("%s is %v, want %v", path, got, want)
	}
}

func TestAUserSortsWhatWaits(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine := w.storedLibrary(t, &memberID)
	w.storedFile(t, mine, nil, "track", "Old/CD/1.mp3")
	w.storedFile(t, mine, nil, "ebook", "Old/Old.epub")
	w.storedFile(t, mine, nil, "tab", "riff.gp")
	book := w.storedEntry(t, mine, "book", "", "Scales", "")

	waiting := func(path string, isFolder bool, counts map[string]any, names ...any) map[string]any {
		files := map[string]any{"tab": 0.0, "track": 0.0, "video": 0.0, "document": 0.0, "ebook": 0.0, "other": 0.0}
		maps.Copy(files, counts)

		return map[string]any{
			"library_id": mine.String(), "library": "Guitar", "shared": false, "path": path, "is_folder": isFolder,
			"files": files, "names": names,
		}
	}
	old := waiting("Old", true, map[string]any{"track": 1.0, "ebook": 1.0}, "Old.epub", "1.mp3")
	riff := waiting("riff.gp", false, map[string]any{"tab": 1.0}, "riff.gp")

	first := listed(t, member, unsortedPath+"?limit=1")
	if !reflect.DeepEqual(first["items"], []any{old}) || first["total"] != 2.0 {
		t.Errorf("the first page is %v, want one of 2 items, %v", first, old)
	}

	wantListed(t, member, unsortedPath+"?limit=1&cursor="+fmt.Sprint(first["next_cursor"]),
		map[string]any{"items": []any{riff}, "total": 2.0, "libraries": 1.0, "next_cursor": nil})

	placed := map[string]any{
		"library_id": mine.String(),
		"library":    "Guitar",
		"shared":     false,
		"path":       "Old",
		"is_folder":  true,
		"choice":     "entry",
		"automatic":  false,
		"entry":      map[string]any{"id": book.String(), "kind": "book", "title": "Scales"},
	}
	got := wantEntry(t, decide(member, mine, "Old", "entry", &book), http.StatusOK)
	if !reflect.DeepEqual(got, placed) {
		t.Errorf("decided %v, want %v", got, placed)
	}

	// As if a reading had joined it.
	w.f.exec(t, `UPDATE placements SET automatic = true`)

	placed["automatic"] = true

	entry := wantEntry(t, member.Get(entriesPath+"/"+book.String()), http.StatusOK)
	if places := fmt.Sprint(entry["folders"]); !strings.Contains(
		places, "decision:map[automatic:true path:Old]",
	) {
		t.Errorf("the entry has %s, want a join that a reading made", places)
	}

	wantEntry(t, decide(member, mine, "riff.gp", "left_out", nil), http.StatusOK)
	wantListed(
		t,
		member,
		unsortedPath,
		map[string]any{"items": []any{}, "total": 0.0, "libraries": 1.0, "next_cursor": nil},
	)
	wantListed(t, member, placementsPath, map[string]any{"next_cursor": nil, "placements": []any{
		placed,
		map[string]any{
			"library_id": mine.String(),
			"library":    "Guitar",
			"shared":     false,
			"path":       "riff.gp",
			"is_folder":  false,
			"choice":     "left_out",
			"automatic":  false,
			"entry":      nil,
		},
	}})

	w.f.exec(t, `UPDATE placements SET automatic = false`)
	wantStatus(t, undo(member, mine, "riff.gp"), http.StatusNoContent)
	wantStatus(t, undo(member, mine, "Old"), http.StatusNoContent)
	wantListed(
		t,
		member,
		unsortedPath,
		map[string]any{"items": []any{old, riff}, "total": 2.0, "libraries": 1.0, "next_cursor": nil},
	)

	made := wantEntry(t, decide(member, mine, "Old", "course", nil), http.StatusOK)
	if made["choice"] != "course" {
		t.Errorf("decided %v, want a course", made)
	}
}

// 004/FR-002: a folder becomes songs, and the user sees before which ones.
func TestAUserSeesWhichSongsAFolderMakes(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.storedLibrary(t, &w.adminID)
	w.storedFile(t, mine, nil, "tab", "Bands/The Placeholders/Blue Door.gp")
	w.storedFile(t, mine, nil, "tab", "Bands/Old Riff.gp")
	w.storedFile(t, mine, nil, "other", "Packs/sounds.zip")
	w.storedFile(t, mine, nil, "tab", "Tabs/Bands/Ann Example/Etude.gp")
	w.storedFile(t, mine, nil, "tab", "Tabs/Bands/Bob Sample/Waltz.gp")
	w.f.exec(t, `UPDATE files SET person = split_part(path, '/', 3) WHERE path LIKE 'Tabs/%'`)

	song := func(title, artist string) any { return map[string]any{"title": title, "artist": artist} }

	for _, tc := range []struct {
		path, choice string
		want         map[string]any
	}{
		{"Bands", "songs", map[string]any{
			"songs": 2.0, "artists": 1.0, "without_artist": 1.0,
			"examples": []any{song("Blue Door", "The Placeholders"), song("Old Riff", "")}, "artist_as_title": "",
		}},
		{"Bands", "song", map[string]any{
			"songs": 1.0, "artists": 0.0, "without_artist": 1.0, "examples": []any{song("Bands", "")},
			"artist_as_title": "",
		}},
		{"Packs", "songs", map[string]any{
			"songs": 0.0, "artists": 0.0, "without_artist": 0.0, "examples": []any{}, "artist_as_title": "",
		}},
		{"Tabs", "songs", map[string]any{
			"songs": 2.0, "artists": 2.0, "without_artist": 0.0,
			"examples":        []any{song("Ann Example", "Ann Example"), song("Bob Sample", "Bob Sample")},
			"artist_as_title": "Ann Example",
		}},
	} {
		got := wantEntry(t, previewSongs(w.admin, mine, tc.path, tc.choice), http.StatusOK)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s as %s makes %v, want %v", tc.path, tc.choice, got, tc.want)
		}
	}

	wantListed(t, w.admin, placementsPath, map[string]any{"placements": []any{}, "next_cursor": nil})

	for _, choice := range []string{"songs", "song"} {
		made := wantEntry(t, decide(w.admin, mine, "Bands", choice, nil), http.StatusOK)
		if made["choice"] != choice || made["entry"] != nil {
			t.Errorf("decided %v, want %s without an entry", made, choice)
		}

		wantProblem(t, decide(w.admin, mine, "Bands/Old Riff.gp", choice, nil), http.StatusNotFound, "not_found")
	}
}

// 003/FR-016: a user opens a folder, whatever its name is, and sorts what is in it.
func TestAUserOpensAFolder(t *testing.T) {
	t.Parallel()

	const folder = "Tabs #1 & 50% + <b>more?"

	w := newAdministration(t)
	mine := w.storedLibrary(t, &w.adminID)
	w.storedFile(t, mine, nil, "tab", folder+"/Bands/Ann Example/Waltz.gp")
	w.storedFile(t, mine, nil, "track", folder+"/Drills/1.mp3")
	w.storedFile(t, mine, nil, "tab", folder+"/riff.gp")
	wantEntry(t, decide(w.admin, mine, folder+"/Bands", "songs", nil), http.StatusOK)
	wantEntry(t, decide(w.admin, mine, folder+"/Drills/1.mp3", "left_out", nil), http.StatusOK)

	item := func(name string, isFolder bool, kind string, more map[string]any) map[string]any {
		files := map[string]any{"tab": 0.0, "track": 0.0, "video": 0.0, "document": 0.0, "ebook": 0.0, "other": 0.0}
		files[kind] = 1.0
		item := map[string]any{
			"path": folder + "/" + name, "is_folder": isFolder, "files": files, "in_parts": false, "decided": "",
			"made": []any{},
		}
		maps.Copy(item, more)

		return item
	}

	want := map[string]any{
		"library": "Guitar", "shared": false, "next_cursor": nil, "counts_as": "waiting",
		"in_parts": true, "decided": "", "made": []any{}, "items": []any{
			item("Bands", true, "tab", map[string]any{"counts_as": "songs", "decided": folder + "/Bands"}),
			// Nothing in it waits any more.
			item("Drills", true, "track", map[string]any{"in_parts": true}),
			item("riff.gp", false, "tab", map[string]any{"counts_as": "waiting"}),
		},
	}
	if got := wantEntry(t, openFolder(w.admin, mine, folder), http.StatusOK); !reflect.DeepEqual(got, want) {
		t.Errorf("the folder is %v, want %v", got, want)
	}

	query := url.Values{"library_id": {mine.String()}, "path": {folder}, "limit": {"2"}}
	page := listed(t, w.admin, folderPath+"?"+query.Encode())
	query.Set("cursor", fmt.Sprint(page["next_cursor"]))

	last := listed(t, w.admin, folderPath+"?"+query.Encode())
	if last["counts_as"] != "waiting" || fmt.Sprint(last["in_parts"]) != "true" {
		t.Errorf("the second page is %v, want the folder as on the first", last)
	}

	if rest, _ := last["items"].([]any); len(rest) != 1 || !strings.Contains(fmt.Sprint(rest), "riff.gp") {
		t.Errorf("the second page is %v, want the file", rest)
	}

	query.Set("cursor", "x")
	wantFields(t, wantProblem(t, w.admin.Get(folderPath+"?"+query.Encode()), http.StatusBadRequest, "invalid_request"),
		"cursor")
}

// A book that the user made of a folder and corrected to a course is what the Library shows.
func TestAFolderSaysTheKindOfItsEntry(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.storedLibrary(t, &w.adminID)
	w.storedFile(t, mine, nil, "document", "Old/Method/1.pdf")
	wantEntry(t, decide(w.admin, mine, "Old/Method", "book", nil), http.StatusOK)
	w.f.exec(t, "UPDATE entries SET own_kind = 'course'")

	got := wantEntry(t, openFolder(w.admin, mine, "Old/Method"), http.StatusOK)
	if got["counts_as"] != "course" || got["decided"] != "Old/Method" ||
		!reflect.DeepEqual(got["made"], []any{"course", "book"}) {
		t.Errorf("the folder is %v, want a course that was made as a book", got)
	}
}

func TestAUserIsToldWhatIsWrongWithADecision(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.storedLibrary(t, &w.adminID)
	w.storedFile(t, mine, nil, "track", "Old/1.mp3")
	book := w.storedEntry(t, mine, "book", "", "Scales", "")

	for name, resp := range map[string]*http.Response{
		"an entry to join is missing": decide(w.admin, mine, "Old", "entry", nil),
		"an entry with a new book":    decide(w.admin, mine, "Old", "book", &book),
	} {
		t.Log(name)
		wantFields(t, wantProblem(t, resp, http.StatusBadRequest, "invalid_request"), "entry_id")
	}

	for _, path := range []string{unsortedPath, placementsPath} {
		p := wantProblem(t, w.admin.Get(path+"?cursor=x"), http.StatusBadRequest, "invalid_request")
		wantFields(t, p, "cursor")
	}
}

// A decision that would delete an entry with corrections is refused until the request says that it is wanted.
func TestAUserIsAskedBeforeCorrectionsAreLost(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.storedLibrary(t, &w.adminID)
	w.storedFile(t, mine, nil, "video", "Old/CD/1.mp4")

	makeCourse := func() {
		made := wantEntry(t, decide(w.admin, mine, "Old", "course", nil), http.StatusOK)
		entry, _ := made["entry"].(map[string]any)
		wantStatus(t, w.admin.JSON(http.MethodPatch, "/api/v1/library/entries/"+fmt.Sprint(entry["id"]),
			map[string]any{"title": "Mine"}), http.StatusOK)
	}

	makeCourse()
	lost := wantProblem(t, decide(w.admin, mine, "Old/CD", "left_out", nil), http.StatusConflict, "corrections_lost")
	// In a shared library the corrections can be those of another administrator.
	if want := "This leaves an entry without files. It would be deleted with what was corrected in it."; lost.Detail != want {
		t.Errorf("the refusal says %q, want %q", lost.Detail, want)
	}

	wantStatus(t, w.admin.JSON(http.MethodPut, placementsPath, map[string]any{
		"library_id": mine, "path": "Old/CD", "choice": "left_out", "lose_corrections": true,
	}), http.StatusOK)
	wantStatus(t, undo(w.admin, mine, "Old/CD"), http.StatusNoContent)

	makeCourse()
	wantProblem(t, undo(w.admin, mine, "Old"), http.StatusConflict, "corrections_lost")

	query := url.Values{"library_id": {mine.String()}, "path": {"Old"}, "lose_corrections": {"true"}}
	wantStatus(t, w.admin.JSON(http.MethodDelete, placementsPath+"?"+query.Encode(), nil), http.StatusNoContent)
}

func TestNobodySortsTheBooksOfCalibre(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, _ := w.join(t, memberEmail)
	mine := w.storedLibrary(t, &w.adminID)
	w.f.exec(t, "UPDATE libraries SET kind = 'calibre' WHERE id = $1", mine)
	w.storedFile(t, mine, nil, "ebook", "Chords/chords.epub")

	for _, resp := range []*http.Response{
		decide(w.admin, mine, "Chords", "left_out", nil), undo(w.admin, mine, "Chords"),
		previewSongs(w.admin, mine, "Chords", "songs"), openFolder(w.admin, mine, "Chords"),
	} {
		wantProblem(t, resp, http.StatusConflict, "calibre_library")
	}

	wantProblem(t, decide(member, mine, "Chords", "left_out", nil), http.StatusNotFound, "not_found")
}

// What belongs to another user is as what does not exist, and a shared library is only for administrators to sort.
func TestNobodySortsWhatIsNotTheirs(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine, theirs, shared := w.storedLibrary(t, &memberID), w.storedLibrary(t, &w.adminID), w.storedLibrary(t, nil)

	for _, library := range []uuid.UUID{mine, theirs, shared} {
		w.storedFile(t, library, nil, "track", "Old/1.mp3")
		w.storedFile(t, library, nil, "track", "Left/1.mp3")
	}

	wantStatus(t, decide(w.admin, theirs, "Left", "single", nil), http.StatusOK)
	wantStatus(t, decide(w.admin, shared, "Left", "single", nil), http.StatusOK)

	adminsBook := w.storedEntry(t, theirs, "book", "", "Scales", "")
	unknown := uuid.NewV7()

	details := make([]string, 0, 12)

	for _, resp := range []*http.Response{
		decide(member, theirs, "Old", "single", nil), decide(member, unknown, "Old", "single", nil),
		decide(member, mine, "Older", "single", nil), decide(member, mine, "Old", "entry", &adminsBook),
		decide(member, mine, "Old", "entry", &unknown), undo(member, theirs, "Left"), undo(member, mine, "Left"),
		previewSongs(member, theirs, "Old", "songs"), previewSongs(member, mine, "Older", "songs"),
		openFolder(member, theirs, "Old"), openFolder(member, mine, "Older"), openFolder(member, mine, "Old/1.mp3"),
	} {
		details = append(details, wantProblem(t, resp, http.StatusNotFound, "not_found").Detail)
	}

	for _, detail := range details {
		if detail != details[0] {
			t.Errorf("the refusals differ: %q", details)

			break
		}
	}

	wantProblem(t, decide(member, shared, "Old", "single", nil), http.StatusForbidden, "forbidden")
	wantProblem(t, undo(member, shared, "Left"), http.StatusForbidden, "forbidden")
	wantProblem(t, previewSongs(member, shared, "Old", "songs"), http.StatusForbidden, "forbidden")
	wantProblem(t, openFolder(member, shared, "Old"), http.StatusForbidden, "forbidden")
	wantProblem(t, decide(w.admin, mine, "Old", "single", nil), http.StatusNotFound, "not_found")

	for name, tc := range map[string]struct {
		client        *testutil.Contract
		waits, placed []uuid.UUID
	}{
		"the member":        {member, []uuid.UUID{mine, mine}, nil},
		"the administrator": {w.admin, []uuid.UUID{theirs, shared}, []uuid.UUID{theirs, shared}},
	} {
		requireLibraries(t, name+" sorts", listed(t, tc.client, unsortedPath)["items"], tc.waits)
		requireLibraries(t, name+" decided", listed(t, tc.client, placementsPath)["placements"], tc.placed)
	}

	stranger := browser(t, w.h)
	for _, resp := range []*http.Response{
		stranger.Get(unsortedPath), stranger.Get(placementsPath), decide(stranger, mine, "Old", "single", nil),
		undo(stranger, theirs, "Left"), previewSongs(stranger, mine, "Old", "songs"),
		openFolder(stranger, mine, "Old"),
	} {
		wantProblem(t, resp, http.StatusUnauthorized, "unauthenticated")
	}
}

// requireLibraries requires that the items are of these libraries, in this order.
func requireLibraries(t *testing.T, what string, items any, want []uuid.UUID) {
	t.Helper()

	list, ok := items.([]any)
	if !ok || len(list) != len(want) {
		t.Errorf("%s %v, want %d items", what, items, len(want))

		return
	}

	for i, item := range list {
		if fields, _ := item.(map[string]any); fields["library_id"] != want[i].String() {
			t.Errorf("%s %v at %d, want library %v", what, item, i, want[i])
		}
	}
}

func TestTheNamesOfWhatIsSortedAreNotRecorded(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.storedLibrary(t, &w.adminID)
	w.storedFile(t, mine, nil, "tab", "Quizzaciously/quizzaciously.gp")
	wantStatus(t, decide(w.admin, mine, "Quizzaciously", "book", nil), http.StatusOK)
	wantStatus(t, undo(w.admin, mine, "Quizzaciously"), http.StatusNoContent)
	wantStatus(t, previewSongs(w.admin, mine, "Quizzaciously", "song"), http.StatusOK)
	wantStatus(t, openFolder(w.admin, mine, "Quizzaciously"), http.StatusOK)

	// Failures of the database, which are logged.
	w.f.exec(t, "ALTER TABLE placements RENAME TO gone")

	for _, resp := range []*http.Response{
		w.admin.Get(unsortedPath), decide(w.admin, mine, "Quizzaciously", "book", nil),
		undo(w.admin, mine, "Quizzaciously"), previewSongs(w.admin, mine, "Quizzaciously", "songs"),
		openFolder(w.admin, mine, "Quizzaciously"),
	} {
		wantStatus(t, resp, http.StatusInternalServerError)
	}

	if logs := w.h.logs.String(); !strings.Contains(logs, "operation failed") ||
		strings.Contains(logs, "uizzaciously") {
		t.Errorf("the log lacks the failure or has the name of a folder:\n%s", logs)
	}
}
