package songs_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that a user attaches entries of the Library to songs, with a note, and takes them off
// again (004/FR-005), that this stays whatever is read later (004/FR-006), and that nobody learns of an entry of
// another user that way (004/FR-001).

const maxEntries = 200

// drums is a file that has no place in the layout of songs.
const drums = "Tracks/Drums.mp3"

func (f *fixture) entry(t *testing.T, path string) uuid.UUID {
	t.Helper()

	var id uuid.UUID

	requireNoError(t, "looking up the entry of "+path,
		f.pool.QueryRow(t.Context(), `SELECT entry_id FROM files WHERE path = $1`, path).Scan(&id))

	return id
}

func (f *fixture) attach(t *testing.T, song, entry uuid.UUID, note *string) songs.Details {
	t.Helper()

	details, err := f.songs.Attach(t.Context(), f.user, song, entry, note)
	requireNoError(t, "Attach", err)

	return details
}

func (f *fixture) detach(t *testing.T, song, entry uuid.UUID) songs.Details {
	t.Helper()

	details, err := f.songs.Detach(t.Context(), f.user, song, entry)
	requireNoError(t, "Detach", err)

	return details
}

func TestAUserAttachesAnEntryWithANote(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, oldTune, drums)
	f.connect(t, "Shared", uuid.Nil(), "Tracks/Shared.mp3")
	f.follow(t, f.user)

	song, other, track := f.ids(t, f.user)["Old Tune"], f.made(t, f.user, "Zoe", "Other"), f.entry(t, drums)

	details := f.attach(t, song, track, new(" page 42\n"))
	requireName(t, details, "Old Tune", "Ann Example")
	requireTexts(t, "entries", entryLines(details), "tab|"+oldTune, "track|"+drums+"|by the user|page 42")

	// Without a note nothing changes; an empty one takes it away.
	details = f.attach(t, song, track, nil)
	requireTexts(t, "entries as before", entryLines(details), "tab|"+oldTune, "track|"+drums+"|by the user|page 42")
	details = f.attach(t, song, track, new(" "))
	requireTexts(t, "entries without the note", entryLines(details), "tab|"+oldTune, "track|"+drums+"|by the user")

	// What its place brought stays so, and can have a note.
	details = f.attach(t, song, f.entry(t, oldTune), new("the solo"))
	requireTexts(t, "entries with the other note", entryLines(details),
		"tab|"+oldTune+"|the solo", "track|"+drums+"|by the user")

	details = f.attach(t, other, track, nil)
	requireTexts(t, "entries of the other song", entryLines(details), "track|"+drums+"|by the user")
	details = f.attach(t, other, f.entry(t, "Tracks/Shared.mp3"), nil)
	requireTexts(t, "entries with a shared one", entryLines(details),
		"track|"+drums+"|by the user", "track|Tracks/Shared.mp3|by the user")

	if at := f.openedAt(t, song); at != nil {
		t.Errorf("the song is noted as opened at %v", at)
	}
}

func TestWhatTheUserAttachedStaysThroughReadings(t *testing.T) {
	t.Parallel()

	const moved, renamed = "Songs/Bob Sample/Drums.mp3", "Songs/Ann Example/New Tune"

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, longRoad, drums)
	f.follow(t, f.user)

	song := f.ids(t, f.user)["Old Tune"]
	f.attach(t, song, f.entry(t, drums), new("page 42"))
	f.attach(t, song, f.entry(t, longRoad), nil)

	// One attached file goes to a place of its own, and the folder of the song is renamed.
	requireNoError(t, "making a folder", os.MkdirAll(filepath.Join(f.root, "Ada", "Songs", "Bob Sample"), 0o750))
	f.move(t, drums, moved)
	f.move(t, "Songs/Ann Example/Old Tune", renamed)
	f.read(t, id)
	f.requireAttachments(
		t,
		"after a reading",
		"New Tune|shown|"+renamed+"/tab.gp|automatic|attached|",
		"New Tune|shown|"+moved+"|by the user|attached|page 42",
		"New Tune|shown|"+longRoad+"|by the user|attached|",
		"Long Road|shown|"+longRoad+"|automatic|attached|",
		"Drums|shown|"+moved+"|automatic|attached|",
	)
}

func TestAUserTakesAnEntryOffASong(t *testing.T) {
	t.Parallel()

	const renamed = "Songs/Ann Example/New Tune"

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, solo, longRoad, drums)
	f.follow(t, f.user)

	song := f.ids(t, f.user)["Old Tune"]
	tab, added, elsewhere, track := f.entry(t, oldTune), f.entry(t, solo), f.entry(t, longRoad), f.entry(t, drums)

	// The solo is as if it had been added in the app: attached by the user, in the folder of the song.
	f.exec(t, `UPDATE song_entries SET automatic = false WHERE entry_id = $1`, added)

	for _, entry := range []uuid.UUID{tab, elsewhere, track} {
		f.attach(t, song, entry, new("page 42"))
	}

	f.detach(t, song, tab)
	f.detach(t, song, elsewhere)
	f.detach(t, song, track)
	details := f.detach(t, song, added)
	requireName(t, details, "Old Tune", "Ann Example")
	requireTexts(t, "entries", entryLines(details))
	requireTexts(t, "missing kinds", details.Missing, "tab", "track", "lesson")

	// Only what the place would bring again is remembered.
	f.requireAttachments(t, "at once", "Old Tune|shown|"+oldTune+"|automatic|detached|",
		"Old Tune|shown|"+solo+"|by the user|detached|", "Long Road|shown|"+longRoad+"|automatic|attached|")

	_, err := f.songs.Detach(t.Context(), f.user, song, tab)
	if !errors.Is(err, songs.ErrEntryNotFound) {
		t.Errorf("Detach once more = %v, want ErrEntryNotFound", err)
	}

	f.move(t, "Songs/Ann Example/Old Tune", renamed)
	f.move(t, renamed+"/solo.gp", renamed+"/lead.gp")
	f.read(t, id)
	f.requireAttachments(
		t,
		"after the folder and a file were renamed",
		"New Tune|shown|"+renamed+"/tab.gp|automatic|detached|",
		"New Tune|shown|"+renamed+"/lead.gp|by the user|detached|",
		"Long Road|shown|"+longRoad+"|automatic|attached|",
	)

	// Attached again, it is the user's.
	details = f.attach(t, song, tab, nil)
	requireTexts(t, "entries with the one that came back", entryLines(details),
		"tab|"+renamed+"/tab.gp|by the user")
}

// A song can have entries by its name, too, while its place is another. They would come again as well.
func TestAnEntryThatTheNameBroughtStaysOff(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune)
	f.follow(t, f.user)

	song := f.ids(t, f.user)["Old Tune"]
	_, err := f.songs.Correct(t.Context(), f.user, song, songs.Correction{Title: new("Long Road")})
	requireNoError(t, "Correct", err)
	f.write(t, "Ada", longRoad)
	f.read(t, id)
	f.follow(t, f.user)

	f.detach(t, song, f.entry(t, longRoad))
	f.read(t, id)
	f.requireAttachments(t, "after a reading", "Long Road|shown|"+oldTune+"|automatic|attached|",
		"Long Road|shown|"+longRoad+"|automatic|detached|")
}

// A song with the files of its folder, and by its name those of another one, stays when the first are taken off, so
// that
// they do not come back as a song of their own.
func TestWhatWasTakenOffMakesNoNewSong(t *testing.T) {
	t.Parallel()

	const renamed = "Songs/Ann Example/New Tune"

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, longRoad)
	f.follow(t, f.user)

	ids := f.ids(t, f.user)
	song := ids["Old Tune"]

	f.deleteSong(t, ids["Long Road"])
	f.correct(t, song, new("Long Road"), nil)
	f.detach(t, song, f.entry(t, oldTune))
	f.requireAttachments(t, "at once", "Long Road|shown|"+oldTune+"|automatic|detached|",
		"Long Road|shown|"+longRoad+"|automatic|attached|")

	f.move(t, "Songs/Ann Example/Old Tune", renamed)
	f.read(t, id)
	f.requireAttachments(t, "after its folder was renamed", "Long Road|shown|"+renamed+"/tab.gp|automatic|detached|",
		"Long Road|shown|"+longRoad+"|automatic|attached|")
}

func TestASongHasAtMostTwoHundredEntriesOfItsUser(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.accepting(t, oldTune, solo, longRoad, drums)
	f.follow(t, f.user)

	song := f.ids(t, f.user)["Old Tune"]
	f.detach(t, song, f.entry(t, solo))
	f.exec(t, `WITH made AS (
			INSERT INTO entries (id, owner_id, kind, title, guessed)
			SELECT gen_random_uuid(), $1, 'book', 'Book', false FROM generate_series(1, $3::int) RETURNING id
		) INSERT INTO song_entries (song_id, entry_id) SELECT $2, id FROM made`, f.user, song, maxEntries-1)

	// Neither the one of its place nor the detached one count, so there is room for one.
	f.attach(t, song, f.entry(t, drums), nil)

	for what, path := range map[string]string{"another one": longRoad, "a detached one": solo} {
		_, err := f.songs.Attach(t.Context(), f.user, song, f.entry(t, path), nil)
		if !errors.Is(err, songs.ErrTooManyEntries) {
			t.Errorf("Attach of %s = %v, want ErrTooManyEntries", what, err)
		}
	}

	body := &during{strings.NewReader(content), func() { t.Error("the content was read") }, sync.Once{}}

	_, err := f.songs.AddFile(t.Context(), f.user, song, newFile(id, "new.gp", body))
	if !errors.Is(err, songs.ErrTooManyEntries) {
		t.Errorf("AddFile = %v, want ErrTooManyEntries", err)
	}

	f.attach(t, song, f.entry(t, drums), new("a note is no entry"))
	f.attach(t, song, f.entry(t, oldTune), new("nor is this"))
	f.detach(t, song, f.entry(t, drums))
	f.attach(t, song, f.entry(t, longRoad), nil)
}

func TestANoteThatCannotBeStoredIsRefused(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	song := f.made(t, f.user, "Zoe", "Tune")
	entry := f.attached(t, song, f.user, "book", "Book", "page 42")
	long := strings.Repeat("\u00e9", 200)

	for _, note := range []string{long + "e", "a\x00b", "a\nb"} {
		_, err := f.songs.Attach(t.Context(), f.user, song, entry, &note)
		requireInvalid(t, "a note", err, "note")
	}

	requireTexts(t, "entries", entryLines(f.attach(t, song, entry, nil)), "book|Book|by the user|page 42")
	f.attach(t, song, entry, new(" "+long+" "))
}

// An entry that the user may not see is as one that does not exist, and a song of another user likewise (004/SC-007).
func TestNobodyAttachesWhatIsNotTheirs(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	library := f.connect(t, "Ada", f.user, drums)
	mine, theirs := f.made(t, f.user, "Zoe", "Tune"), f.made(t, f.admin, "Zoe", "Hidden")
	book := f.attached(t, mine, f.user, "book", "Book", "")
	hidden := f.attached(t, theirs, f.admin, "book", "Hidden", "page 42")

	// Joined to a course, the entry of the file is set aside.
	aside := f.entry(t, drums)
	course := f.attached(t, theirs, f.user, "course", "Joined", "")
	f.exec(t, `UPDATE files SET former_entry_id = entry_id, entry_id = $1 WHERE library_id = $2`, course, library)

	for _, tc := range []struct {
		what        string
		song, entry uuid.UUID
		want        error
	}{
		{"an entry of another user", mine, hidden, songs.ErrEntryNotFound},
		{"an entry set aside", mine, aside, songs.ErrEntryNotFound},
		{"no entry", mine, uuid.NewV7(), songs.ErrEntryNotFound},
		{"a song of another user", theirs, book, songs.ErrSongNotFound},
		{"a song and an entry of another user", theirs, hidden, songs.ErrSongNotFound},
		{"no song", uuid.NewV7(), book, songs.ErrSongNotFound},
	} {
		if _, err := f.songs.Attach(t.Context(), f.user, tc.song, tc.entry, new("a")); !errors.Is(err, tc.want) {
			t.Errorf("Attach with %s = %v, want %v", tc.what, err, tc.want)
		}

		if _, err := f.songs.Detach(t.Context(), f.user, tc.song, tc.entry); !errors.Is(err, tc.want) {
			t.Errorf("Detach with %s = %v, want %v", tc.what, err, tc.want)
		}
	}

	requireTexts(t, "entries", entryLines(f.open(t, f.user, mine)), "book|Book|by the user")
	requireTexts(t, "entries of the other", entryLines(f.open(t, f.admin, theirs)), "book|Hidden|by the user|page 42")
}

// A reading that deletes the entry at this moment goes first, and the entry is not found then.
func TestAnEntryThatGoesMeanwhileIsNotFound(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	song := f.made(t, f.user, "Zoe", "Tune")
	f.connect(t, "Ada", f.user, drums)

	entry := f.entry(t, drums)

	tx, err := f.pool.Begin(t.Context())
	requireNoError(t, "Begin", err)
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })

	_, err = tx.Exec(t.Context(), `DELETE FROM entries WHERE id = $1`, entry)
	requireNoError(t, "deleting the entry", err)

	result := make(chan error, 1)
	go func() {
		_, err := f.songs.Attach(t.Context(), f.user, song, entry, nil)
		result <- err
	}()

	testutil.WaitForLockWait(t, f.pool)
	requireNoError(t, "Commit", tx.Commit(t.Context()))

	if err := <-result; !errors.Is(err, songs.ErrEntryNotFound) {
		t.Errorf("Attach = %v, want ErrEntryNotFound", err)
	}
}

// shownEntries returns the paths of the entries of a song.
func shownEntries(song songs.Details) []string {
	paths := make([]string, len(song.Entries))
	for i := range song.Entries {
		paths[i] = song.Entries[i].Single.Path
	}

	return slices.Sorted(slices.Values(paths))
}
