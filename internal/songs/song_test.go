package songs_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/songs"
)

// The tests in this file prove what the page of a song is told: everything that the song has, in order (004/FR-011),
// what it does not have (004/FR-012), its links (004/FR-013), and nothing of what belongs to others (004/FR-001).

func (f *fixture) open(t *testing.T, user, id uuid.UUID) songs.Details {
	t.Helper()

	song, err := f.songs.Open(t.Context(), user, id)
	requireNoError(t, "Open", err)

	return song
}

// attached attaches a new entry of owner, without a file, to a song, as its user does.
func (f *fixture) attached(t *testing.T, song, owner uuid.UUID, kind, title, note string) uuid.UUID {
	t.Helper()

	entry := uuid.NewV7()
	f.exec(t, `INSERT INTO entries (id, owner_id, kind, title, guessed) VALUES ($1, $2, $3, $4, false)`,
		entry, owner, kind, title)
	f.exec(t, `INSERT INTO song_entries (song_id, entry_id, note) VALUES ($1, $2, $3)`, song, entry, note)

	return entry
}

// entryLines describes entries by kind, the path of their file or else the title, and what else is said of them.
func entryLines(song songs.Details) []string {
	described := make([]string, len(song.Entries))

	for i := range song.Entries {
		entry := &song.Entries[i]

		name := entry.Title
		if entry.Single != nil {
			name = entry.Single.Path
		}

		described[i] = entry.Kind + "|" + name
		if entry.Missing {
			described[i] += "|missing"
		}

		if !entry.Automatic {
			described[i] += "|by the user"
		}

		for _, text := range []string{entry.Tuning, entry.Note} {
			if text != "" {
				described[i] += "|" + text
			}
		}
	}

	return described
}

func requireTexts(t *testing.T, what string, got []string, want ...string) {
	t.Helper()

	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func TestASongShowsEverythingItHas(t *testing.T) {
	t.Parallel()

	const in = "Songs/Ann Example/Old Tune/"

	f := newFixture(t)
	f.connect(t, "Ada", f.user, in+"take 10.gp", in+"Take 2.gp", in+"more/take 3.gp", in+"drums.mp3", in+"live.mp4",
		in+"a sheet.pdf")
	f.exec(t, `UPDATE files SET tuning = 'Drop D' WHERE path LIKE '%Take 2.gp'`)
	f.exec(t, `UPDATE files SET missing_since = $1 WHERE path LIKE '%take 3.gp'`, madeAt())
	f.follow(t, f.user)

	id := f.ids(t, f.user)["Old Tune"]
	f.attached(t, id, f.user, "course", "A course", "")
	f.attached(t, id, f.user, "book", "Book 10", "page 42")
	f.attached(t, id, f.user, "book", "book 9", "")

	song := f.open(t, f.user, id)
	if song.ID != id || song.Title != "Old Tune" || song.Artist != "Ann Example" {
		t.Errorf("song = %v %q %q", song.ID, song.Title, song.Artist)
	}

	requireTexts(t, "entries", entryLines(song),
		"tab|"+in+"Take 2.gp|Drop D", "tab|Old Tune|missing", "tab|"+in+"take 10.gp",
		"track|"+in+"drums.mp3", "video|"+in+"live.mp4", "document|"+in+"a sheet.pdf",
		"book|book 9|by the user", "book|Book 10|by the user|page 42", "course|A course|by the user")
	requireTexts(t, "missing kinds", song.Missing)
}

func TestTheLinksOfASongAreInOrder(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.made(t, f.user, "Zoe", "Tune")

	for i, link := range [][2]string{
		{"page", "b"},
		{"lesson", ""},
		{"track", "c"},
		{"tab", "z"},
		{"page", "a"},
		{"tab", "y"},
	} {
		f.exec(
			t,
			`INSERT INTO song_links (id, song_id, created_at, url, kind, name) VALUES ($1, $2, $3, $4, $5, $6)`,
			uuid.NewV7(),
			id,
			madeAt().Add(time.Duration(i)*time.Minute),
			"https://example.com/"+link[1],
			link[0],
			link[1],
		)
	}

	song := f.open(t, f.user, id)

	links := make([]string, len(song.Links))
	for i, link := range song.Links {
		links[i] = link.Kind + "|" + link.Name + "|" + link.URL
	}

	requireTexts(t, "links", links, "tab|z|https://example.com/z", "tab|y|https://example.com/y",
		"track|c|https://example.com/c", "lesson||https://example.com/", "page|b|https://example.com/b",
		"page|a|https://example.com/a")
}

func TestASongSaysWhatItDoesNotHave(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for _, tc := range []struct{ entries, links, want string }{
		{"", "", "tab track lesson"},
		{"tab", "", "track lesson"},
		{"track", "", "tab lesson"},
		{"video", "", "tab track"},
		{"book", "", "tab track"},
		{"course", "", "tab track"},
		{"document", "", "tab track lesson"},
		{"", "tab", "track lesson"},
		{"", "track", "tab lesson"},
		{"", "lesson", "tab track"},
		{"", "page", "tab track lesson"},
		{"tab video", "track", ""},
	} {
		name := fmt.Sprintf("entries %q, links %q", tc.entries, tc.links)
		id := f.made(t, f.user, "Zoe", name)

		for kind := range strings.FieldsSeq(tc.entries) {
			f.attached(t, id, f.user, kind, "Attached", "")
		}

		for kind := range strings.FieldsSeq(tc.links) {
			f.link(t, id, kind)
		}

		requireTexts(t, name, f.open(t, f.user, id).Missing, strings.Fields(tc.want)...)
	}

	// A file that is not there any more is shown, but does not count.
	f.connect(t, "Ada", f.user, oldTune)
	f.exec(t, `UPDATE files SET missing_since = $1`, madeAt())
	f.follow(t, f.user)

	song := f.open(t, f.user, f.ids(t, f.user)["Old Tune"])
	requireTexts(t, "entries", entryLines(song), "tab|Old Tune|missing")
	requireTexts(t, "without its tab", song.Missing, "tab", "track", "lesson")
}

// What was taken off, is set aside in the Library or is out of sight is neither shown nor counted.
func TestASongShowsOnlyWhatItsUserMaySee(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	other := f.newUser(t)
	f.connect(t, "Ada", f.user, oldTune, "Songs/Ann Example/Old Tune/live.mp4")
	shared := f.connect(t, "Shared", uuid.Nil(), "Songs/Ann Example/Old Tune/drums.mp3")
	f.follow(t, f.user)

	id := f.ids(t, f.user)["Old Tune"]
	f.attached(t, id, other, "course", "Hidden", "")

	open := func() songs.Details { return f.open(t, f.user, id) }

	const tab, track = "tab|" + oldTune, "track|Songs/Ann Example/Old Tune/drums.mp3"

	requireTexts(t, "entries", entryLines(open()), tab, track, "video|Songs/Ann Example/Old Tune/live.mp4")

	// Joined to a course, the video leaves an entry that is set aside; the user had attached that one.
	joined := f.attached(t, f.made(t, f.user, "", "Elsewhere"), f.user, "course", "Joined", "")
	f.exec(t, `UPDATE song_entries SET automatic = false`)
	f.exec(t, `UPDATE files SET former_entry_id = entry_id, entry_id = $1 WHERE path LIKE '%.mp4'`, joined)

	const course = "course|Joined|by the user"

	requireTexts(t, "entries with the course in place of the one set aside", entryLines(open()),
		tab+"|by the user", track+"|by the user", course)

	f.exec(t, `UPDATE song_entries SET detached = true FROM files
		WHERE files.entry_id = song_entries.entry_id AND path LIKE '%.gp'`)
	requireTexts(t, "entries without the one taken off", entryLines(open()), track+"|by the user", course)
	requireTexts(t, "missing kinds", open().Missing, "tab")

	// The songs follow the files before one is read.
	requireNoError(t, "Disconnect", f.libraries.Disconnect(t.Context(), f.admin, shared, client()))
	requireTexts(t, "entries without the shared library", entryLines(open()), course)
}

func TestASongNamesTheLibrariesOutOfReach(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	mine := f.connect(t, "Ada", f.user, oldTune)
	f.connect(t, "More", f.user, longRoad)
	f.follow(t, f.user)

	id := f.ids(t, f.user)["Old Tune"]
	if got := f.open(t, f.user, id).Unreachable; len(got) != 0 {
		t.Errorf("libraries out of reach = %v, want none", got)
	}

	f.exec(t, `UPDATE libraries SET state = 'unreachable'`)

	if got := f.open(t, f.user, id).Unreachable; len(got) != 1 || got[0].ID != mine {
		t.Errorf("libraries out of reach = %v, want only the one with a file of the song", got)
	}
}

func (f *fixture) openedAt(t *testing.T, id uuid.UUID) *time.Time {
	t.Helper()

	var at *time.Time
	requireNoError(t, "reading when the song was opened",
		f.pool.QueryRow(t.Context(), `SELECT opened_at FROM songs WHERE id = $1`, id).Scan(&at))

	return at
}

// Opening is noted at once, also while something else changes the songs of the user.
func TestOpeningASongIsNoted(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id, untouched := f.made(t, f.user, "Zoe", "Tune"), f.made(t, f.user, "Zoe", "Other")
	f.lockSongs(t, f.user)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	_, err := f.songs.Open(ctx, f.user, id)
	requireNoError(t, "Open", err)

	if at := f.openedAt(t, id); at == nil || !at.Equal(madeAt()) {
		t.Errorf("opened at %v, want %v", at, madeAt())
	}

	if at := f.openedAt(t, untouched); at != nil {
		t.Errorf("a song that was not opened has the time %v", at)
	}

	recent, err := f.songs.Recent(t.Context(), f.user)
	requireNoError(t, "Recent", err)
	requireLines(t, "recent songs", recent, "Zoe|Tune")
}

// A song of another user, a deleted one and none at all are the same, and are not noted as opened (004/SC-007).
func TestASongThatIsNotTheirsIsNotFound(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, oldTune)
	f.follow(t, f.user)

	// The files of the deleted song are still there, so that it stays as deleted.
	theirs, deleted := f.made(t, f.newUser(t), "Zoe", "Hidden"), f.ids(t, f.user)["Old Tune"]
	f.exec(t, `UPDATE songs SET deleted = true WHERE id = $1`, deleted)

	for name, id := range map[string]uuid.UUID{"another user's": theirs, "a deleted": deleted, "no": uuid.NewV7()} {
		for _, user := range []uuid.UUID{f.user, f.admin} {
			song, err := f.songs.Open(t.Context(), user, id)
			if !errors.Is(err, songs.ErrSongNotFound) || song.Title != "" {
				t.Errorf("Open of %s song = %+v, %v, want ErrSongNotFound", name, song, err)
			}
		}
	}

	for name, id := range map[string]uuid.UUID{"another user's": theirs, "a deleted": deleted} {
		if at := f.openedAt(t, id); at != nil {
			t.Errorf("%s song was noted as opened at %v", name, at)
		}
	}
}
