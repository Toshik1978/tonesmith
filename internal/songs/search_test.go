package songs_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// The tests in this file prove how songs are found: all by artist and title and the last opened (004/FR-008), by the
// words of the Library (004/FR-009), with the kinds of what each has (004/FR-010), and that nobody finds or learns
// anything of another user's songs (004/FR-001, 004/SC-007).

// made stores a song that user made in the app, without a place.
func (f *fixture) made(t *testing.T, user uuid.UUID, artist, title string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO songs (id, created_at, user_id, title, artist, corrected) VALUES ($1, $2, $3, $4, $5, true)`,
		id, madeAt(), user, title, artist)

	return id
}

func (f *fixture) find(t *testing.T, user uuid.UUID, query songs.Query) songs.Page {
	t.Helper()

	if query.Size == 0 {
		query.Size = 50
	}

	page, err := f.songs.Find(t.Context(), user, query)
	requireNoError(t, fmt.Sprintf("Find(%q)", query.Text), err)

	return page
}

// lines describes songs as artist, title and the kinds of what they have.
func lines(found []songs.Song) []string {
	described := make([]string, len(found))
	for i, song := range found {
		described[i] = strings.TrimSuffix(song.Artist+"|"+song.Title+"|"+strings.Join(song.Has, " "), "|")
	}

	return described
}

func requireLines(t *testing.T, what string, got []songs.Song, want ...string) {
	t.Helper()

	if described := lines(got); !slices.Equal(described, want) {
		t.Errorf("%s = %q, want %q", what, described, want)
	}
}

func (f *fixture) requireFound(t *testing.T, user uuid.UUID, text string, want ...string) {
	t.Helper()
	requireLines(t, fmt.Sprintf("songs for %q", text), f.find(t, user, songs.Query{Text: text}).Songs, want...)
}

func TestSongsAreFoundByTheWordsOfTheLibrary(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, "Songs/Ann Example/Long Road/tab.gp", "Songs/Bob Sample/Longing.gp",
		"Tracks/Metronome.mp3")
	f.made(t, f.user, "Zoe Example", "Long")
	f.made(t, f.user, "", "It's a/B_side")

	const (
		road, longing = "Ann Example|Long Road|tab", "Bob Sample|Longing|tab"
		long, side    = "Zoe Example|Long", "|It's a/B_side"
	)

	for text, want := range map[string][]string{
		"":                 {road, longing, long, side},
		"  ":               {road, longing, long, side},
		"long":             {road, long, longing}, // whole words before beginnings
		"LON":              {road, longing, long},
		"example long":     {road, long},
		"exmaple":          {road, long}, //nolint:misspell // A typing error on purpose.
		"exmaple raod":     {road},       //nolint:misspell // A typing error on purpose.
		"sied":             {side},
		"it's":             {side},
		"metronome":        nil, // known to the Library, but no song has it
		"long nowhere12":   nil,
		"!?":               nil,
		"' | long & (a:*b": nil,
		"\x00\xff":         nil,
	} {
		f.requireFound(t, f.user, text, want...)
	}
}

// inPages finds songs in pages of size, of which there may be atMost.
func (f *fixture) inPages(t *testing.T, text string, size, atMost int) []string {
	t.Helper()

	var got []string

	query := songs.Query{Text: text, Size: size}

	for range atMost {
		page := f.find(t, f.user, query)
		got = append(got, lines(page.Songs)...)

		if query.Cursor = page.NextCursor; query.Cursor == "" {
			return got
		}
	}

	t.Errorf("%q in pages of %d: the last page leads to another", text, size)

	return got
}

func TestSongsAreReadPageByPage(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// A line break and a quote could be taken for a part of the cursor.
	for _, song := range [][2]string{
		{"Zoe", "Tune"},
		{"", "Tune 2"},
		{"ann", "Tune b"},
		{"Ann", "Tune A"},
		{"Ann\n\"B\" <&>", "Tune"},
		{"", "tune 1"},
		{"Éva", "Tuner"},
	} {
		f.made(t, f.user, song[0], song[1])
	}

	for _, text := range []string{"", "tune", "tun"} {
		all := lines(f.find(t, f.user, songs.Query{Text: text}).Songs)
		if len(all) != 7 {
			t.Fatalf("%d songs for %q, want 7: %q", len(all), text, all)
		}

		for size := 1; size <= len(all); size++ {
			if got := f.inPages(t, text, size, len(all)); !slices.Equal(got, all) {
				t.Errorf("%q in pages of %d = %q, want %q", text, size, got, all)
			}
		}
	}

	browsed := lines(f.find(t, f.user, songs.Query{}).Songs)
	if browsed[0] != "Ann|Tune A" || !slices.Equal(browsed[5:], []string{"|tune 1", "|Tune 2"}) {
		t.Errorf("songs = %q, want them by artist and title, those without an artist last", browsed)
	}
}

func TestACursorOfNobodyIsRefused(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := uuid.NewV7().String()

	for _, names := range []string{
		"", "Long Road", "null", `["one"]`, `["a","b","c"]`, `[1,2]`, `["a\u0000","b"]`, "[\"a\x00\",\"b\"]",
	} {
		cursor := base64.RawURLEncoding.EncodeToString([]byte("0.false." + id + "." + names))

		_, err := f.songs.Find(t.Context(), f.user, songs.Query{Cursor: cursor, Size: 1})
		if !errors.Is(err, library.ErrInvalidCursor) {
			t.Errorf("Find with a cursor of %q = %v, want ErrInvalidCursor", names, err)
		}
	}
}

// What a song has is what its user can reach: not what is missing, was taken off, is set aside in the Library or
// belongs
// to somebody else. A paper book is there without a file.
func TestASongSaysWhatItHas(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	other := f.newUser(t)
	id := f.connect(t, "Ada", f.user, oldTune, "Songs/Ann Example/Old Tune/drums.mp3",
		"Songs/Ann Example/Old Tune/sheet.pdf", "Songs/Ann Example/Old Tune/lesson.mp4")

	const all = "Ann Example|Old Tune|tab track video document"

	f.requireFound(t, f.user, "", all)

	song := f.ids(t, f.user)["Old Tune"]
	attach := func(owner uuid.UUID, kind string, byHand bool) uuid.UUID {
		entry := uuid.NewV7()
		f.exec(t, `INSERT INTO entries (id, owner_id, kind, title, guessed, by_hand, paper)
			VALUES ($1, $2, $3, 'Attached', false, $4, $4)`, entry, owner, kind, byHand)
		f.exec(t, `INSERT INTO song_entries (song_id, entry_id) VALUES ($1, $2)`, song, entry)

		return entry
	}

	book := attach(f.user, "book", true)
	attach(other, "course", false)
	f.requireFound(t, f.user, "", all+" book")

	f.link(t, song, "page")
	f.requireFound(t, f.user, "", all+" book link")

	f.exec(t, `UPDATE entries SET own_kind = 'course' WHERE id = $1`, book)
	f.requireFound(t, f.user, "", all+" course link")

	f.exec(t, `UPDATE files SET missing_since = $1 WHERE path LIKE '%.mp3'`, madeAt())
	f.exec(t, `UPDATE song_entries SET detached = true
		FROM files WHERE files.entry_id = song_entries.entry_id AND path LIKE '%.pdf'`)
	f.requireFound(t, f.user, "", "Ann Example|Old Tune|tab video course link")

	// Joined to another entry, the lesson leaves an entry that is set aside; the user had attached that one.
	joined := attach(f.user, "book", false)
	f.exec(t, `UPDATE song_entries SET automatic = false`)
	f.exec(t, `UPDATE files SET former_entry_id = entry_id, entry_id = $1 WHERE path LIKE '%.mp4'`, joined)
	f.requireFound(t, f.user, "", "Ann Example|Old Tune|tab book course link")

	// The songs are made to follow the files before they are read.
	requireNoError(t, "Disconnect", f.libraries.Disconnect(t.Context(), f.admin, id, client()))
	f.requireFound(t, f.user, "", "Ann Example|Old Tune|course link")
}

func (f *fixture) link(t *testing.T, song uuid.UUID, kind string) {
	t.Helper()
	f.exec(t, `INSERT INTO song_links (id, song_id, created_at, url, kind)
		VALUES ($1, $2, $3, 'https://example.com', $4)`, uuid.NewV7(), song, madeAt(), kind)
}

// A link counts as a thing of its kind (004/FR-013), and a kind is said once, whatever gives it.
func TestALinkCountsAsItsKind(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, oldTune)
	f.follow(t, f.user)

	for kind, want := range map[string]string{"tab": "tab", "track": "track", "lesson": "lesson", "page": "link"} {
		song := f.made(t, f.user, "Zoe", "Only "+kind)
		f.link(t, song, kind)
		f.requireFound(t, f.user, "only "+kind, "Zoe|Only "+kind+"|"+want)
		f.link(t, song, kind)
		f.requireFound(t, f.user, "only "+kind, "Zoe|Only "+kind+"|"+want)
	}

	song := f.ids(t, f.user)["Old Tune"]
	f.link(t, song, "tab")
	f.requireFound(t, f.user, "old", "Ann Example|Old Tune|tab")

	for _, kind := range []string{"page", "lesson", "track"} {
		f.link(t, song, kind)
	}

	f.requireFound(t, f.user, "old", "Ann Example|Old Tune|tab track lesson link")
	f.exec(t, `UPDATE songs SET opened_at = $2 WHERE id = $1`, song, madeAt())

	recent, err := f.songs.Recent(t.Context(), f.user)
	requireNoError(t, "Recent", err)
	requireLines(t, "recent songs", recent, "Ann Example|Old Tune|tab track lesson link")
}

func TestTheSongsOpenedLast(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	other := f.newUser(t)
	f.connect(t, "Ada", f.user, oldTune)

	recent := func(user uuid.UUID) []songs.Song {
		found, err := f.songs.Recent(t.Context(), user)
		requireNoError(t, "Recent", err)

		return found
	}

	// The songs are there already before anything else asked for them, but none was opened.
	requireLines(t, "recent songs before any was opened", recent(f.user))

	f.exec(t, `UPDATE songs SET opened_at = $1`, madeAt().Add(3*time.Minute+time.Second))

	for i := range 6 {
		id := f.made(t, f.user, "Zoe", fmt.Sprint("Tune ", i))
		f.exec(t, `UPDATE songs SET opened_at = $2 WHERE id = $1`, id, madeAt().Add(time.Duration(i)*time.Minute))
	}

	f.exec(t, `UPDATE songs SET deleted = true, place_title = title WHERE title = 'Tune 4'`)
	f.exec(t, `UPDATE songs SET opened_at = $1 WHERE id = $2`, madeAt().Add(time.Hour), f.made(t, other, "", "Hidden"))

	requireLines(t, "recent songs", recent(f.user),
		"Zoe|Tune 5", "Ann Example|Old Tune|tab", "Zoe|Tune 3", "Zoe|Tune 2", "Zoe|Tune 1")
	requireLines(t, "recent songs of the other user", recent(other), "|Hidden")

	// They are of the files that there are now.
	f.exec(t, `DELETE FROM libraries`)
	f.exec(t, `DELETE FROM entries`)
	requireLines(t, "recent songs without the library", recent(f.user),
		"Zoe|Tune 5", "Zoe|Tune 3", "Zoe|Tune 2", "Zoe|Tune 1", "Zoe|Tune 0")
}

// Titles of another user, and of a song that its user deleted, are found by nobody, and replace no word: neither here
// nor in the Library.
func TestNobodyFindsOrLearnsOfAnotherUsersSongs(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	other := f.newUser(t)
	f.made(t, f.user, "Example", "Mine")
	// Each is closer to a query below than "Example" is.
	f.made(t, other, "Exapmle", "Zanzibar")

	deleted := f.made(t, f.user, "Exmpale", "Quicksilver")
	f.exec(t, `UPDATE songs SET deleted = true, place_title = title WHERE id = $1`, deleted)

	for _, text := range []string{"zanzibar", "zanzibra", "quicksilver", "quicksilvre"} {
		f.requireFound(t, f.user, text)
	}

	f.requireFound(t, f.user, "", "Example|Mine")
	f.requireFound(t, f.user, "exapmle", "Example|Mine")
	f.requireFound(t, f.user, "exmpale", "Example|Mine")
	f.requireFound(t, f.admin, "")
	f.requireFound(t, f.admin, "zanzibar")
	f.requireFound(t, other, "zanzibra", "Exapmle|Zanzibar")
}

// The Library knows the words of the user's songs, so that both parts of the page take a word for the same: what is
// the word of a song here is not a typing error for that of the entry.
func TestTheLibraryKnowsTheWordsOfTheOwnSongsOnly(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	other := f.newUser(t)
	f.connect(t, "Shared", uuid.Nil(), "Tracks/Example.mp3")
	f.made(t, f.user, "", "Exmaple") //nolint:misspell // A typing error on purpose.

	search := library.NewSearch(store.NewDB(f.pool))

	for user, want := range map[uuid.UUID]int{f.user: 0, other: 1} {
		for _, text := range []string{"exmaple", "exmapel"} { //nolint:misspell // Typing errors on purpose.
			page, err := search.Find(t.Context(), user, library.SearchQuery{Text: text, Size: 5})
			requireNoError(t, "Find", err)

			if len(page.Results) != want {
				t.Errorf("%q: %d results, want %d", text, len(page.Results), want)
			}
		}
	}
}

// songsOf returns the songs of user that have the entry of a file, as "artist|title".
func (f *fixture) songsOf(t *testing.T, user uuid.UUID, path string) []string {
	t.Helper()

	var entry uuid.UUID
	requireNoError(t, "looking up an entry", f.pool.QueryRow(
		t.Context(), `SELECT entry_id FROM files WHERE path = $1`, path,
	).Scan(&entry))

	found, err := f.songs.OfEntries(t.Context(), user, []uuid.UUID{entry, uuid.NewV7()})
	requireNoError(t, "OfEntries", err)

	names := make([]string, len(found[entry]))
	for i, song := range found[entry] {
		names[i] = song.Artist + "|" + song.Title

		if id := f.ids(t, user)[song.Title]; id != song.ID {
			t.Errorf("the ID of %q = %v, want %v", song.Title, song.ID, id)
		}
	}

	if want := min(len(names), 1); len(found) != want {
		t.Errorf("%d entries have songs, want %d", len(found), want)
	}

	return names
}

// An entry of a shared library is in songs of several users. Each learns of their own only, and not of those that they
// deleted or took the entry off.
func TestAnEntryNamesTheSongsOfItsUserOnly(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	other := f.newUser(t)
	f.connect(t, "Shared", uuid.Nil(), oldTune)
	f.follow(t, f.user)

	requireTexts(t, "songs of a user who has none yet", f.songsOf(t, other, oldTune))
	f.follow(t, other)

	attach := func(song uuid.UUID) {
		f.exec(t, `INSERT INTO song_entries (song_id, entry_id) SELECT $1, entry_id FROM files`, song)
	}
	attach(f.made(t, f.user, "", "Without an artist"))
	attach(f.made(t, f.user, "ann example", "A Medley"))
	attach(f.made(t, other, "Secret", "Private"))

	requireTexts(t, "songs of the user", f.songsOf(t, f.user, oldTune),
		"ann example|A Medley", "Ann Example|Old Tune", "|Without an artist")
	requireTexts(t, "songs of the other user", f.songsOf(t, other, oldTune), "Ann Example|Old Tune", "Secret|Private")
	requireTexts(t, "songs of an administrator", f.songsOf(t, f.admin, oldTune))

	f.exec(t, `UPDATE song_entries SET detached = true FROM songs
		WHERE songs.id = song_id AND title = 'A Medley'`)
	f.exec(t, `UPDATE songs SET deleted = true WHERE title = 'Old Tune' AND user_id = $1`, f.user)
	requireTexts(t, "songs that still have it", f.songsOf(t, f.user, oldTune), "|Without an artist")
}
