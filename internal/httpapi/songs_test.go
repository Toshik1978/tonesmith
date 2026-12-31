package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what the API tells a user of their songs, and that it tells nobody else and no log:
// 004/FR-001, 004/FR-008, 004/FR-009, 004/FR-010, 004/FR-011, 004/FR-012, 004/FR-013, 004/FR-026.

const (
	songsPath       = "/api/v1/songs"
	recentSongsPath = "/api/v1/songs/recent"
)

func getSongs(t *testing.T, c *testutil.Contract, query url.Values) map[string]any {
	t.Helper()

	return decodedSongs(t, c.Get(songsPath+"?"+query.Encode()))
}

func decodedSongs(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	wantStatus(t, resp, http.StatusOK)

	var body map[string]any
	decodeBody(t, resp, &body)

	return body
}

// storedSongFile stores a tab at a place of the layout in the library of owner.
func (a *administration) storedSongFile(t *testing.T, library uuid.UUID, artist, title string) {
	t.Helper()

	entry := a.storedEntry(t, library, "tab", artist, title, "")
	a.storedFile(t, library, &entry, "tab", "Songs/"+artist+"/"+title+".gp")
}

func (a *administration) songID(t *testing.T, title string) string {
	t.Helper()

	var id uuid.UUID
	if err := a.f.pool.QueryRow(t.Context(), `SELECT id FROM songs WHERE title = $1`, title).Scan(&id); err != nil {
		t.Fatalf("looking up a song: %v", err)
	}

	return id.String()
}

func TestAUserListsAndSearchesTheirSongs(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine := w.storedLibrary(t, &memberID)
	w.storedSongFile(t, mine, "Bob Sample", "Long Road")
	w.storedSongFile(t, mine, "Ann Example", "Old Tune")

	first := getSongs(t, member, url.Values{"limit": {"1"}})
	song := func(artist, title string) []any {
		return []any{map[string]any{
			"id": w.songID(t, title), "artist": artist, "title": title, "has": []any{"tab"},
		}}
	}
	oldTune, longRoad := song("Ann Example", "Old Tune"), song("Bob Sample", "Long Road")

	cursor, ok := first["next_cursor"].(string)
	if !ok || !reflect.DeepEqual(first["songs"], oldTune) {
		t.Fatalf("first page = %v, want %v and a cursor", first, oldTune)
	}

	for name, tc := range map[string]struct {
		query url.Values
		want  []any
	}{
		"the next page":     {url.Values{"limit": {"1"}, "cursor": {cursor}}, longRoad},
		"a title":           {url.Values{"q": {"road"}}, longRoad},
		"with a wrong word": {url.Values{"q": {"exampel"}}, oldTune},
		"nothing":           {url.Values{"q": {"xylophone"}}, []any{}},
	} {
		want := map[string]any{"songs": tc.want, "next_cursor": nil}
		if got := getSongs(t, member, tc.query); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}

	recent := func() map[string]any { return decodedSongs(t, member.Get(recentSongsPath)) }

	if got := recent(); !reflect.DeepEqual(got, map[string]any{"songs": []any{}}) {
		t.Errorf("recent songs before one was opened = %v, want none", got)
	}

	w.f.exec(t, `UPDATE songs SET opened_at = $1 WHERE title = 'Long Road'`, readAt())

	if got := recent(); !reflect.DeepEqual(got, map[string]any{"songs": longRoad}) {
		t.Errorf("recent songs = %v, want %v", got, longRoad)
	}
}

func TestAUserIsToldWhatIsWrongWithAQueryForSongs(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)

	for field, query := range map[string]url.Values{
		"cursor": {"cursor": {"garbage"}},
		"q":      {"q": {strings.Repeat("é", 201)}},
		"limit":  {"limit": {"201"}},
	} {
		resp := w.admin.DoInvalid(w.admin.NewRequest(http.MethodGet, songsPath+"?"+query.Encode(), nil))
		wantFields(t, wantProblem(t, resp, http.StatusBadRequest, "invalid_request"), field)
	}
}

// Another user, an administrator like any other, learns nothing: not by a list, not by the exact title and not by a
// word
// that is close to it.
func TestNobodyListsOrFindsTheSongsOfAnotherUser(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	w.storedSongFile(t, w.storedLibrary(t, &memberID), "Ann Example", "Old Tune")
	getSongs(t, member, url.Values{})
	w.f.exec(t, `UPDATE songs SET opened_at = $1`, readAt())

	for _, query := range []url.Values{{}, {"q": {"tune"}}, {"q": {"tuen"}}, {"q": {"example"}}} {
		want := map[string]any{"songs": []any{}, "next_cursor": nil}
		if got := getSongs(t, w.admin, query); !reflect.DeepEqual(got, want) {
			t.Errorf("%v: another user is told %v", query, got)
		}
	}

	if got := decodedSongs(t, w.admin.Get(recentSongsPath)); !reflect.DeepEqual(got, map[string]any{"songs": []any{}}) {
		t.Errorf("another user is told of recent songs: %v", got)
	}

	for _, path := range []string{songsPath, recentSongsPath} {
		wantProblem(t, browser(t, w.h).Get(path), http.StatusUnauthorized, "unauthenticated")
	}
}

// The tab is in a shared library, so that both users find it, and each has a song of it.
func TestAResultOfTheLibraryNamesTheSongsOfTheSignedInUserOnly(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	w.storedSongFile(t, w.storedLibrary(t, nil), "Ann Example", "Old Tune")
	getSongs(t, member, url.Values{})
	w.f.exec(t, `UPDATE songs SET title = 'My Tune' WHERE user_id = $1`, memberID)

	songsOf := func(c *testutil.Contract, query url.Values) any {
		page := entriesFound(t, c, query)
		if len(page.Results) != 1 {
			t.Fatalf("%v finds %+v, want one result", query, page.Results)
		}

		return page.Results[0]["songs"]
	}

	for _, query := range []url.Values{{}, {"q": {"tune"}}} {
		if got := songsOf(w.admin, query); !reflect.DeepEqual(got, []any{}) {
			t.Errorf("%v: another user is told of %v", query, got)
		}

		want := []any{map[string]any{"id": w.songID(t, "My Tune"), "title": "My Tune", "artist": "Ann Example"}}
		if got := songsOf(member, query); !reflect.DeepEqual(got, want) {
			t.Errorf("%v: songs = %v, want %v", query, got, want)
		}
	}
}

func TestTheNamesOfSongsAreNotRecorded(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.storedLibrary(t, &w.adminID)
	w.storedSongFile(t, mine, "Quizzaciously", "Zyzzyva")
	w.storedSongFile(t, mine, "Quizzaciously", "Zyzzyva too")

	query := url.Values{"q": {"quizzaciously"}, "limit": {"1"}}

	cursor, ok := getSongs(t, w.admin, query)["next_cursor"].(string)
	if !ok {
		t.Fatal("no cursor of the next page")
	}

	query.Set("cursor", cursor)
	getSongs(t, w.admin, query)
	decodedSongs(t, w.admin.Get(recentSongsPath))

	id := w.songID(t, "Zyzzyva")
	songPath := songsPath + "/" + id
	w.f.exec(t, `INSERT INTO song_links (id, song_id, created_at, url, kind, name)
		VALUES ($1, $2, $3, 'https://example.com/flibbertigibbet', 'tab', 'Flibbertigibbet')`, uuid.NewV7(), id, readAt())
	decodedSongs(t, w.admin.Get(songPath))

	// A failure of the database, which is logged.
	w.f.exec(t, "ALTER TABLE songs RENAME TO gone")
	wantStatus(t, w.admin.Get(songsPath+"?"+query.Encode()), http.StatusInternalServerError)
	wantStatus(t, w.admin.Get(recentSongsPath), http.StatusInternalServerError)
	wantStatus(t, w.admin.Get(songPath), http.StatusInternalServerError)

	if !w.h.logs.Contains("operation failed") {
		t.Error("the failure was not logged")
	}

	metrics, err := w.h.metrics.Registry().Gather()
	if err != nil {
		t.Fatalf("gathering the metrics: %v", err)
	}

	recorded := w.h.logs.String() + fmt.Sprint(metrics)
	for _, secret := range []string{"uizzaciously", "yzzyva", "libbertigibbet", cursor} {
		if strings.Contains(recorded, secret) {
			t.Errorf("%q is in the log or the metrics:\n%s", secret, w.h.logs.String())
		}
	}
}

func TestAUserOpensASong(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine := w.storedLibrary(t, &memberID)
	tab := w.storedEntry(t, mine, "tab", "Ann Example", "Old Tune", "")
	file := w.storedFile(t, mine, &tab, "tab", "Songs/Ann Example/Old Tune.gp")
	getSongs(t, member, url.Values{})

	id := w.songID(t, "Old Tune")
	w.f.exec(t, `UPDATE files SET tuning = 'Drop D'`)
	w.f.exec(t, `UPDATE song_entries SET note = 'the solo'`)
	w.f.exec(t, `UPDATE libraries SET state = 'unreachable', last_read_at = $1`, readAt())

	link := uuid.NewV7()
	w.f.exec(t, `INSERT INTO song_links (id, song_id, created_at, url, kind, name)
		VALUES ($1, $2, $3, 'https://example.com/a', 'track', 'Slow')`, link, id, readAt())

	want := map[string]any{
		"id": id, "title": "Old Tune", "artist": "Ann Example",
		"entries": []any{map[string]any{
			"entry_id": tab.String(), "kind": "tab", "title": "Old Tune", "person": "Ann Example", "guessed": false,
			"shared": false, "missing": false, "reason": nil, "file": nil,
			"single_file": map[string]any{"id": file.String(), "name": "Old Tune.gp", "opens_as": "download"},
			"file_name":   "Old Tune.gp", "tuning": "Drop D", "note": "the solo", "automatic": true,
		}},
		"links": []any{map[string]any{
			"id": link.String(), "url": "https://example.com/a", "kind": "track", "name": "Slow",
		}},
		"missing":               []any{"lesson"},
		"unreachable_libraries": []any{map[string]any{"name": "Guitar", "last_read_at": "2026-12-09T10:01:00Z"}},
	}
	if got := decodedSongs(t, member.Get(songsPath+"/"+id)); !reflect.DeepEqual(got, want) {
		t.Errorf("song = %v, want %v", got, want)
	}

	recent, ok := decodedSongs(t, member.Get(recentSongsPath))["songs"].([]any)
	if !ok || len(recent) != 1 {
		t.Errorf("recent songs = %v, want the one that was opened", recent)
	}
}

// Another user, an administrator like any other, gets the answer for a song that does not exist, word for word, and
// leaves no trace on the song.
func TestNobodyOpensTheSongOfAnotherUser(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	w.storedSongFile(t, w.storedLibrary(t, &memberID), "Ann Example", "Old Tune")
	getSongs(t, member, url.Values{})

	id := w.songID(t, "Old Tune")
	path := songsPath + "/" + id

	refused := wantProblem(t, w.admin.Get(path), http.StatusNotFound, "not_found")
	unknown := wantProblem(t, w.admin.Get(songsPath+"/"+uuid.NewV7().String()), http.StatusNotFound, "not_found")

	if refused.Detail != unknown.Detail || refused.Title != unknown.Title {
		t.Errorf("another user is told %+v, and of no song %+v", refused, unknown)
	}

	wantProblem(t, browser(t, w.h).Get(path), http.StatusUnauthorized, "unauthenticated")

	recent := decodedSongs(t, member.Get(recentSongsPath))
	if !reflect.DeepEqual(recent, map[string]any{"songs": []any{}}) {
		t.Errorf("the song was noted as opened: %v", recent)
	}

	w.f.exec(t, `UPDATE songs SET deleted = true`)
	wantProblem(t, member.Get(path), http.StatusNotFound, "not_found")
}
