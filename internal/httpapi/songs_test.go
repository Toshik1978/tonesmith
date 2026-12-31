package httpapi_test

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what the API tells a user of their songs, and that it tells nobody else and no log:
// 004/FR-001, 004/FR-008, 004/FR-009, 004/FR-010, 004/FR-011, 004/FR-012, 004/FR-013, 004/FR-026. And that
// they make songs and keep links, and nobody else does: 004/FR-004, 004/FR-014, 004/FR-016, 004/SC-007.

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
		want := map[string]any{"songs": tc.want, "next_cursor": nil, "add_to": []any{}}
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
		want := map[string]any{"songs": []any{}, "next_cursor": nil, "add_to": []any{}}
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

// The song is that of a place, which nobody asked for the songs since it was read. The entry is shared, so that the
// other user sees it, too, and has a song of their own.
func TestAnEntryNamesTheSongsOfTheSignedInUserOnly(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	w.storedSongFile(t, w.storedLibrary(t, nil), "Ann Example", "Old Tune")

	page := entriesFound(t, member, url.Values{})
	entry := fmt.Sprint(page.Results[0]["entry_id"])
	songsOf := func(resp *http.Response) any { return decodedSongs(t, resp)["songs"] }
	named := func(user uuid.UUID, title string) []any {
		var song uuid.UUID

		row := w.f.pool.QueryRow(t.Context(), `SELECT id FROM songs WHERE user_id = $1`, user)
		if err := row.Scan(&song); err != nil {
			t.Fatalf("looking up a song: %v", err)
		}

		return []any{map[string]any{"id": song.String(), "title": title, "artist": "Ann Example"}}
	}

	got := songsOf(member.Get(entriesPath + "/" + entry))
	if want := named(memberID, "Old Tune"); !reflect.DeepEqual(got, want) {
		t.Errorf("songs = %v, want %v", got, want)
	}

	w.f.exec(t, `UPDATE songs SET title = 'My Tune', corrected = true WHERE user_id = $1`, memberID)

	want := named(memberID, "My Tune")
	if got = songsOf(member.Get(entriesPath + "/" + entry)); !reflect.DeepEqual(got, want) {
		t.Errorf("songs after a correction = %v, want %v", got, want)
	}

	got = songsOf(w.admin.Get(entriesPath + "/" + entry))
	if want = named(w.adminID, "Old Tune"); !reflect.DeepEqual(got, want) {
		t.Errorf("songs of the other user = %v, want %v", got, want)
	}

	// The answer to a change takes the place of the entry on its page.
	got = songsOf(w.admin.JSON(http.MethodPatch, entriesPath+"/"+entry, map[string]any{"title": "Older Tune"}))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("songs after a change of the entry = %v, want %v", got, want)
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

	secret := map[string]any{"url": "https://example.com/flibbertigibbet", "kind": "tab", "name": "Flibbertigibbet"}
	refused := map[string]any{"url": "ftp://example.com/flibbertigibbet", "kind": "tab", "name": "Flibbertigibbet"}
	name := map[string]any{"title": "Zyzzyva new", "artist": "Quizzaciously"}

	songAnswered(t, makeSong(w.admin, name), http.StatusCreated)
	songAnswered(t, addLink(w.admin, id, secret), http.StatusCreated)
	wantStatus(t, addLink(w.admin, id, refused), http.StatusUnprocessableEntity)

	var link, tab uuid.UUID

	err := w.f.pool.QueryRow(t.Context(), `SELECT song_links.id, song_entries.entry_id
		FROM song_links JOIN song_entries USING (song_id) LIMIT 1`).Scan(&link, &tab)
	if err != nil {
		t.Fatalf("looking up a link and an entry: %v", err)
	}

	linkPath := linksPath(id) + "/" + link.String()
	note := map[string]any{"note": "Flibbertigibbet"}

	wantStatus(t, w.admin.JSON(http.MethodPatch, linkPath, map[string]any{"url": refused["url"]}),
		http.StatusUnprocessableEntity)
	wantStatus(t, correctSong(w.admin, id, name), http.StatusConflict)
	wantStatus(t, correctSong(w.admin, id, map[string]any{"title": "Zyzzyva\x00"}), http.StatusUnprocessableEntity)
	songAnswered(t, correctSong(w.admin, id, map[string]any{"title": "Zyzzyva old"}), http.StatusOK)
	songAnswered(t, putEntry(w.admin, id, tab, note), http.StatusOK)
	wantStatus(t, putEntry(w.admin, id, tab, map[string]any{"note": "Flibbertigibbet\x00"}),
		http.StatusUnprocessableEntity)

	// Each change fails in the database, too, which names what it refuses.
	w.f.exec(t, `ALTER TABLE songs ADD CONSTRAINT none CHECK (title = '') NOT VALID`)
	w.f.exec(t, `ALTER TABLE song_links ADD CONSTRAINT none CHECK (url = '') NOT VALID`)
	w.f.exec(t, `ALTER TABLE song_entries ADD CONSTRAINT none CHECK (note = 'none') NOT VALID`)

	for _, resp := range []*http.Response{
		correctSong(w.admin, id, map[string]any{"title": "Zyzzyva"}),
		w.admin.JSON(http.MethodDelete, songPath, nil),
		putEntry(w.admin, id, tab, note),
		w.admin.JSON(http.MethodDelete, entryPath(id, tab), nil),
		w.admin.JSON(http.MethodPatch, linkPath, map[string]any{"name": "Flibbertigibbet"}),
	} {
		wantStatus(t, resp, http.StatusInternalServerError)
	}

	for _, table := range []string{"songs", "song_links", "song_entries"} {
		w.f.exec(t, `ALTER TABLE `+table+` DROP CONSTRAINT none`)
	}

	songAnswered(t, w.admin.JSON(http.MethodDelete, linkPath, nil), http.StatusOK)
	songAnswered(t, w.admin.JSON(http.MethodDelete, entryPath(id, tab), nil), http.StatusOK)

	// A failure of the database, which is logged.
	w.f.exec(t, "ALTER TABLE song_links RENAME COLUMN url TO gone")
	wantStatus(t, addLink(w.admin, id, secret), http.StatusInternalServerError)
	w.f.exec(t, "ALTER TABLE songs RENAME TO gone")
	wantStatus(t, makeSong(w.admin, name), http.StatusInternalServerError)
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
		"add_to":                []any{},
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

func makeSong(c *testutil.Contract, song map[string]any) *http.Response {
	return c.JSON(http.MethodPost, songsPath, song)
}

func linksPath(song string) string { return songsPath + "/" + song + "/links" }

func addLink(c *testutil.Contract, song string, link map[string]any) *http.Response {
	return c.JSON(http.MethodPost, linksPath(song), link)
}

func songAnswered(t *testing.T, resp *http.Response, status int) map[string]any {
	t.Helper()
	wantStatus(t, resp, status)

	var song map[string]any
	decodeBody(t, resp, &song)

	return song
}

func TestAUserMakesASong(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, _ := w.join(t, memberEmail)

	made := songAnswered(t, makeSong(member, map[string]any{"title": " Old Tune ", "artist": "Ann Example"}),
		http.StatusCreated)
	want := map[string]any{
		"id":                    w.songID(t, "Old Tune"),
		"title":                 "Old Tune",
		"artist":                "Ann Example",
		"entries":               []any{},
		"links":                 []any{},
		"missing":               []any{"tab", "track", "lesson"},
		"add_to":                []any{},
		"unreachable_libraries": []any{},
	}

	if !reflect.DeepEqual(made, want) {
		t.Errorf("new song = %v, want %v", made, want)
	}

	again := songAnswered(t, makeSong(member, map[string]any{"title": "old tune", "artist": "ANN example"}),
		http.StatusOK)
	if !reflect.DeepEqual(again, want) {
		t.Errorf("the same name again = %v, want %v", again, want)
	}

	// The title is enough. The same name is another song for another user.
	noArtist := songAnswered(t, makeSong(member, map[string]any{"title": "Old Tune"}), http.StatusCreated)
	if noArtist["artist"] != "" || noArtist["id"] == want["id"] {
		t.Errorf("song without an artist = %v", noArtist)
	}

	theirs := songAnswered(t, makeSong(w.admin, map[string]any{"title": "Old Tune", "artist": "Ann Example"}),
		http.StatusCreated)
	if theirs["id"] == want["id"] {
		t.Error("two users have one song")
	}
}

// Each operation on a link answers with the song, so that the page needs no other request.
func TestAUserKeepsLinksWithASong(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, _ := w.join(t, memberEmail)
	song := songAnswered(t, makeSong(member, map[string]any{"title": "Old Tune"}), http.StatusCreated)
	id := fmt.Sprint(song["id"])

	answered := songAnswered(t, addLink(member, id, map[string]any{"url": " https://example.com/a ", "kind": "tab"}),
		http.StatusCreated)

	links, ok := answered["links"].([]any)
	if !ok || len(links) != 1 {
		t.Fatalf("links = %v, want one", answered["links"])
	}

	link, ok := links[0].(map[string]any)
	if !ok {
		t.Fatalf("link = %v", links[0])
	}

	path := linksPath(id) + "/" + fmt.Sprint(link["id"])
	requireSong := func(what string, got map[string]any, links, missing []any) {
		t.Helper()

		song["links"], song["missing"] = links, missing
		if !reflect.DeepEqual(got, song) {
			t.Errorf("%s: song = %v, want %v", what, got, song)
		}
	}
	want := map[string]any{"id": link["id"], "url": "https://example.com/a", "kind": "tab", "name": ""}
	requireSong("added", answered, []any{want}, []any{"track", "lesson"})

	want["kind"], want["name"] = "lesson", "Slow"
	requireSong("changed", songAnswered(t,
		member.JSON(http.MethodPatch, path, map[string]any{"kind": "lesson", "name": " Slow "}), http.StatusOK),
		[]any{want}, []any{"tab", "track"})
	requireSong("deleted", songAnswered(t, member.JSON(http.MethodDelete, path, nil), http.StatusOK),
		[]any{}, []any{"tab", "track", "lesson"})
	wantProblem(t, member.JSON(http.MethodDelete, path, nil), http.StatusNotFound, "not_found")

	w.f.exec(t, `INSERT INTO song_links (id, song_id, created_at, url, kind)
		SELECT gen_random_uuid(), $1, now(), 'https://example.com', 'tab' FROM generate_series(1, 100)`, id)
	wantProblem(t, addLink(member, id, map[string]any{"url": "https://example.com", "kind": "tab"}),
		http.StatusConflict, "too_many")
}

// ToneSmith asks neither a search site nor the site of a link anything (004/FR-016): a server here that both name, and
// that would answer, is never connected to.
func TestNoSiteIsContacted(t *testing.T) {
	t.Parallel()

	var connections atomic.Int32

	site := httptest.NewUnstartedServer(http.NotFoundHandler())
	site.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	site.Start()
	t.Cleanup(site.Close)

	w := newAdministration(t)
	id := fmt.Sprint(songAnswered(t, makeSong(w.admin, map[string]any{"title": "Old Tune"}), http.StatusCreated)["id"])
	link := map[string]any{"url": site.URL + "/tab", "kind": "tab"}

	links, ok := songAnswered(t, addLink(w.admin, id, link), http.StatusCreated)["links"].([]any)
	if !ok || len(links) != 1 {
		t.Fatalf("links = %v, want one", links)
	}

	added, ok := links[0].(map[string]any)
	if !ok {
		t.Fatalf("link = %v", links[0])
	}

	link["url"] = site.URL + "/lesson"
	songAnswered(t, w.admin.JSON(http.MethodPatch, linksPath(id)+"/"+fmt.Sprint(added["id"]), link), http.StatusOK)
	songAnswered(t, w.admin.Get(songsPath+"/"+id), http.StatusOK)
	sites := []any{map[string]any{"name": "Tab Shelf", "url": site.URL + "/?q={query}"}}
	wantStatus(t, putSites(w.admin, sites), http.StatusOK)
	wantStatus(t, w.admin.Get(searchSitesPath), http.StatusOK)

	if count := connections.Load(); count != 0 {
		t.Errorf("%d connections to the site, want none", count)
	}
}

func TestAUserIsToldWhatIsWrongWithASongOrALink(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	id := fmt.Sprint(songAnswered(t, makeSong(w.admin, map[string]any{"title": "Old Tune"}), http.StatusCreated)["id"])
	songAnswered(t, addLink(w.admin, id, map[string]any{"url": "https://example.com", "kind": "tab"}),
		http.StatusCreated)

	var link uuid.UUID
	if err := w.f.pool.QueryRow(t.Context(), `SELECT id FROM song_links`).Scan(&link); err != nil {
		t.Fatalf("looking up a link: %v", err)
	}

	linkPath := linksPath(id) + "/" + link.String()

	for _, tc := range []struct {
		method, path, code, field string
		body                      map[string]any
	}{
		{http.MethodPost, songsPath, "invalid_song", "title", map[string]any{"title": "  "}},
		{http.MethodPost, songsPath, "invalid_song", "artist", map[string]any{"title": "Tune", "artist": "a\x00b"}},
		{http.MethodPost, linksPath(id), "invalid_link", "url", map[string]any{"url": "javascript:a", "kind": "tab"}},
		{http.MethodPatch, linkPath, "invalid_link", "url", map[string]any{"url": "https://ann@example.com"}},
		{http.MethodPatch, linkPath, "invalid_link", "name", map[string]any{"name": "a\x1bb"}},
	} {
		p := wantProblem(t, w.admin.JSON(tc.method, tc.path, tc.body), http.StatusUnprocessableEntity, tc.code)
		wantFields(t, p, tc.field)
	}

	long := strings.Repeat("\u00e9", 1981) // with the beginning of the address 2001 characters

	for _, tc := range []struct{ method, path, field, body string }{
		{http.MethodPost, songsPath, "title", `{"title": "` + long[:602] + `"}`},
		{http.MethodPost, songsPath, "artist", `{"title": "Tune", "artist": "` + long[:602] + `"}`},
		{http.MethodPost, linksPath(id), "url", `{"kind": "tab", "url": "https://example.com/` + long + `"}`},
		{http.MethodPatch, linkPath, "url", `{"url": "https://example.com/` + long + `"}`},
		{http.MethodPatch, linkPath, "name", `{"name": "` + long[:402] + `"}`},
		{http.MethodPatch, linkPath, "kind", `{"kind": "video"}`},
	} {
		req := w.admin.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		wantFields(t, wantProblem(t, w.admin.DoInvalid(req), http.StatusBadRequest, "invalid_request"), tc.field)
	}
}

// Another user, an administrator like any other, gets the answer for a song that does not exist, word for word.
func TestNobodyChangesTheLinksOfAnotherUser(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, _ := w.join(t, memberEmail)
	id := fmt.Sprint(songAnswered(t, makeSong(member, map[string]any{"title": "Old Tune"}), http.StatusCreated)["id"])
	link := map[string]any{"url": "https://example.com/a", "kind": "tab"}
	songAnswered(t, addLink(member, id, link), http.StatusCreated)

	var linkID uuid.UUID
	if err := w.f.pool.QueryRow(t.Context(), `SELECT id FROM song_links`).Scan(&linkID); err != nil {
		t.Fatalf("looking up a link: %v", err)
	}

	own := fmt.Sprint(songAnswered(t, makeSong(w.admin, map[string]any{"title": "Mine"}), http.StatusCreated)["id"])
	before := decodedSongs(t, member.Get(songsPath+"/"+id))
	details := func(client *testutil.Contract, status int, code, song string, linkID uuid.UUID) []string {
		path := linksPath(song) + "/" + linkID.String()

		var said []string

		for _, resp := range []*http.Response{
			client.JSON(http.MethodPatch, path, map[string]any{"name": "Mine"}),
			client.JSON(http.MethodDelete, path, nil),
			addLink(client, song, link),
		} {
			if song == own && resp.StatusCode == http.StatusCreated {
				continue
			}

			p := wantProblem(t, resp, status, code)
			said = append(said, p.Title+p.Detail)
		}

		return said
	}

	for _, tc := range []struct {
		what         string
		theirs, none []string
	}{
		{
			"a song",
			details(w.admin, http.StatusNotFound, "not_found", id, linkID),
			details(w.admin, http.StatusNotFound, "not_found", uuid.NewV7().String(), linkID),
		},
		{
			"a link",
			details(w.admin, http.StatusNotFound, "not_found", own, linkID),
			details(w.admin, http.StatusNotFound, "not_found", own, uuid.NewV7()),
		},
	} {
		if !reflect.DeepEqual(tc.theirs, tc.none) {
			t.Errorf("of %s of another user they are told %q, and of none %q", tc.what, tc.theirs, tc.none)
		}
	}

	stranger := browser(t, w.h)
	details(stranger, http.StatusUnauthorized, "unauthenticated", id, linkID)
	wantProblem(t, makeSong(stranger, map[string]any{"title": "Tune"}), http.StatusUnauthorized, "unauthenticated")

	if after := decodedSongs(t, member.Get(songsPath+"/"+id)); !reflect.DeepEqual(after, before) {
		t.Errorf("the song is %v, want it as before: %v", after, before)
	}
}
