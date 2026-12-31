package httpapi_test

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that a user corrects and deletes songs (004/FR-004) and attaches entries to them
// (004/FR-005) through the API, is told what is refused, and that nobody else can do it or learns anything
// (004/FR-001, 004/SC-007).

func entryPath(song string, entry fmt.Stringer) string {
	return songsPath + "/" + song + "/entries/" + entry.String()
}

func putEntry(c *testutil.Contract, song string, entry uuid.UUID, body map[string]any) *http.Response {
	return c.JSON(http.MethodPut, entryPath(song, entry), body)
}

func correctSong(c *testutil.Contract, song string, names map[string]any) *http.Response {
	return c.JSON(http.MethodPatch, songsPath+"/"+song, names)
}

func requireAnswer(t *testing.T, what string, got, want map[string]any) {
	t.Helper()

	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: song = %v, want %v", what, got, want)
	}
}

// Each operation answers with the whole song, so that the page needs no other request, and does not open it.
func TestAUserChangesASong(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine := w.storedLibrary(t, &memberID)
	w.storedSongFile(t, mine, "Ann Example", "Old Tune")
	book := w.storedEntry(t, mine, "book", "Bob Sample", "Riffs", "")
	getSongs(t, member, nil)

	id := w.songID(t, "Old Tune")

	corrected := songAnswered(t, correctSong(member, id, map[string]any{"title": " My Tune "}), http.StatusOK)
	if corrected["title"] != "My Tune" || corrected["artist"] != "Ann Example" || corrected["id"] != id {
		t.Errorf("corrected song = %v", corrected)
	}

	corrected["artist"] = ""
	requireAnswer(t, "without an artist",
		songAnswered(t, correctSong(member, id, map[string]any{"artist": ""}), http.StatusOK), corrected)

	attached := songAnswered(t, putEntry(member, id, book, map[string]any{"note": " page 42 "}), http.StatusOK)

	entries, ok := attached["entries"].([]any)
	if !ok || len(entries) != 2 {
		t.Fatalf("entries = %v, want two", attached["entries"])
	}

	entry := fmt.Sprint(entries[1])
	for _, want := range []string{"entry_id:" + book.String(), "note:page 42", "automatic:false"} {
		if !strings.Contains(entry, want) {
			t.Errorf("entry = %s, want %s in it", entry, want)
		}
	}

	requireAnswer(t, "attached again", songAnswered(t, putEntry(member, id, book, map[string]any{}), http.StatusOK),
		attached)
	requireAnswer(t, "taken off",
		songAnswered(t, member.JSON(http.MethodDelete, entryPath(id, book), nil), http.StatusOK), corrected)
	wantProblem(t, member.JSON(http.MethodDelete, entryPath(id, book), nil), http.StatusNotFound, "not_found")

	if got := decodedSongs(t, member.Get(recentSongsPath)); !reflect.DeepEqual(got, map[string]any{"songs": []any{}}) {
		t.Errorf("the song was noted as opened: %v", got)
	}
}

// What the user deleted comes back only when they make a song of this name, with its files and nothing else.
func TestADeletedSongComesBackWithoutWhatItsUserAdded(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine := w.storedLibrary(t, &memberID)
	w.storedSongFile(t, mine, "Ann Example", "Old Tune")
	book := w.storedEntry(t, mine, "book", "Bob Sample", "Riffs", "")
	getSongs(t, member, nil)

	id := w.songID(t, "Old Tune")
	before := decodedSongs(t, member.Get(songsPath+"/"+id))

	var tab uuid.UUID
	if err := w.f.pool.QueryRow(t.Context(), `SELECT entry_id FROM files`).Scan(&tab); err != nil {
		t.Fatalf("looking up the tab: %v", err)
	}

	songAnswered(t, putEntry(member, id, book, map[string]any{}), http.StatusOK)
	songAnswered(t, putEntry(member, id, tab, map[string]any{"note": "page 42"}), http.StatusOK)
	songAnswered(
		t,
		addLink(member, id, map[string]any{"url": "https://example.com", "kind": "tab"}),
		http.StatusCreated,
	)

	wantStatus(t, member.JSON(http.MethodDelete, songsPath+"/"+id, nil), http.StatusNoContent)
	wantProblem(t, member.Get(songsPath+"/"+id), http.StatusNotFound, "not_found")
	wantProblem(t, member.JSON(http.MethodDelete, songsPath+"/"+id, nil), http.StatusNotFound, "not_found")

	if got := getSongs(t, member, nil)["songs"]; !reflect.DeepEqual(got, []any{}) {
		t.Errorf("songs = %v, want none", got)
	}

	before["title"] = "OLD tune"
	requireAnswer(t, "made again", songAnswered(t,
		makeSong(member, map[string]any{"title": "OLD tune", "artist": "Ann Example"}), http.StatusCreated), before)
}

func TestAUserIsToldWhyASongIsNotChanged(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	book := w.storedEntry(t, mine, "book", "Bob Sample", "Riffs", "")
	id, other := newSong(t, w.admin, "Ann Example", "Old Tune"), newSong(t, w.admin, "Ann Example", "Long Road")

	taken := wantProblem(t, correctSong(w.admin, id, map[string]any{"title": "LONG road"}), http.StatusConflict,
		"song_exists")
	if taken.SongID != other {
		t.Errorf("song_id = %q, want %s", taken.SongID, other)
	}

	for _, tc := range []struct {
		method, path, field string
		body                map[string]any
	}{
		{http.MethodPatch, songsPath + "/" + id, "title", map[string]any{"title": " "}},
		{http.MethodPatch, songsPath + "/" + id, "artist", map[string]any{"artist": "a\x00b"}},
		{http.MethodPut, entryPath(id, book), "note", map[string]any{"note": "a\x1bb"}},
	} {
		p := wantProblem(t, w.admin.JSON(tc.method, tc.path, tc.body), http.StatusUnprocessableEntity, "invalid_song")
		wantFields(t, p, tc.field)
	}

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPatch, songsPath + "/" + id, `{}`},
		{http.MethodPatch, songsPath + "/" + id, `{"title": "` + strings.Repeat("a", 301) + `"}`},
		{http.MethodPut, entryPath(id, book), `{"note": "` + strings.Repeat("a", 201) + `"}`},
	} {
		req := w.admin.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		wantProblem(t, w.admin.DoInvalid(req), http.StatusBadRequest, "invalid_request")
	}

	w.f.exec(t, `WITH made AS (
			INSERT INTO entries (id, owner_id, kind, title, guessed)
			SELECT gen_random_uuid(), $1, 'book', 'Book', false FROM generate_series(1, 200) RETURNING id
		) INSERT INTO song_entries (song_id, entry_id) SELECT $2, id FROM made`, w.adminID, id)
	before := w.onDisk(t)

	wantProblem(t, putEntry(w.admin, id, book, map[string]any{}), http.StatusConflict, "too_many")
	wantProblem(t, addFile(w.admin, id, mine, "a.gp", fileContent), http.StatusConflict, "too_many")

	if after := w.onDisk(t); !reflect.DeepEqual(after, before) {
		t.Errorf("the folders have %q, want %q", after, before)
	}
}

// Another user, an administrator like any other, gets the answer for a song or an entry that does not exist, word for
// word.
func TestNobodyChangesTheSongOfAnotherUser(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	theirEntry := w.storedEntry(t, w.storedLibrary(t, &memberID), "book", "Bob Sample", "Riffs", "")
	ownEntry := w.storedEntry(t, w.storedLibrary(t, &w.adminID), "book", "Bob Sample", "Mine", "")
	theirs, own := newSong(t, member, "Ann Example", "Old Tune"), newSong(t, w.admin, "Ann Example", "Mine")
	before := songAnswered(t, putEntry(member, theirs, theirEntry, map[string]any{"note": "page 42"}), http.StatusOK)

	ofEntry := func(c *testutil.Contract, song string, entry uuid.UUID, status int, code string) []string {
		said := make([]string, 0, 4)

		for _, resp := range []*http.Response{
			putEntry(c, song, entry, map[string]any{"note": "mine"}),
			c.JSON(http.MethodDelete, entryPath(song, entry), nil),
		} {
			p := wantProblem(t, resp, status, code)
			said = append(said, p.Title+p.Detail)
		}

		return said
	}
	ofSong := func(c *testutil.Contract, song string, status int, code string) []string {
		said := ofEntry(c, song, ownEntry, status, code)

		for _, resp := range []*http.Response{
			correctSong(c, song, map[string]any{"title": "Mine"}),
			c.JSON(http.MethodDelete, songsPath+"/"+song, nil),
		} {
			p := wantProblem(t, resp, status, code)
			said = append(said, p.Title+p.Detail)
		}

		return said
	}

	got := ofSong(w.admin, theirs, http.StatusNotFound, "not_found")
	if want := ofSong(w.admin, uuid.NewV7().String(), http.StatusNotFound, "not_found"); !reflect.DeepEqual(got, want) {
		t.Errorf("of the song of another user they are told %q, and of none %q", got, want)
	}

	got = ofEntry(w.admin, own, theirEntry, http.StatusNotFound, "not_found")
	if want := ofEntry(w.admin, own, uuid.NewV7(), http.StatusNotFound, "not_found"); !reflect.DeepEqual(got, want) {
		t.Errorf("of the entry of another user they are told %q, and of none %q", got, want)
	}

	ofSong(browser(t, w.h), theirs, http.StatusUnauthorized, "unauthenticated")

	requireAnswer(t, "afterwards", decodedSongs(t, member.Get(songsPath+"/"+theirs)), before)
}
