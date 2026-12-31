package songs_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/songs"
)

// The tests in this file prove that a book that a user attached stays with its song and its note when a reading, or the
// user in To sort, joins it to another one, and when that is taken back (004/FR-006), and that the search and the page
// of an entry tell the same.

const (
	pdf  = "Books/Ann Example - Theory.pdf"
	epub = "Books/Ann Example - Theory.epub"
)

// joinedFixture is a fixture with a song to which a PDF was attached with a note, before a reading joined that to an
// equal e-book in another library.
type joinedFixture struct {
	*fixture

	song, ofPDF, ofEpub uuid.UUID
	withEpub            uuid.UUID // the other library
}

func newJoinedFixture(t *testing.T) *joinedFixture {
	t.Helper()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, oldTune, pdf)
	f.follow(t, f.user)

	song, ofPDF := f.ids(t, f.user)["Old Tune"], f.entry(t, pdf)
	f.attach(t, song, ofPDF, new("page 42"))

	withEpub := f.connect(t, "Bea", f.user, epub, drums)

	ofEpub := f.entry(t, epub)
	if f.entry(t, pdf) != ofEpub || ofEpub == ofPDF {
		t.Fatal("the reading did not join the equal books")
	}

	return &joinedFixture{fixture: f, song: song, ofPDF: ofPDF, ofEpub: ofEpub, withEpub: withEpub}
}

// takeBack has a reading take the join back, as the e-book went.
func (f *joinedFixture) takeBack(t *testing.T) {
	t.Helper()

	path := filepath.Join(f.root, "Bea", epub)
	requireNoError(t, "moving the e-book away", os.Rename(path, filepath.Join(f.root, "away.epub")))
	f.read(t, f.withEpub)

	if f.entry(t, pdf) != f.ofPDF {
		t.Fatal("the reading did not take the join back")
	}
}

// requireBooks requires these books of the song, each with its note.
func requireBooks(t *testing.T, when string, song songs.Details, want map[uuid.UUID]string) {
	t.Helper()

	got := map[uuid.UUID]string{}

	for i := range song.Entries {
		entry := &song.Entries[i]
		if entry.Kind != "book" {
			continue
		}

		if _, isTwice := got[entry.EntryID]; isTwice || entry.Automatic {
			t.Errorf("%s: %+v, want each once and by the user", when, entry)
		}

		got[entry.EntryID] = entry.Note
	}

	if len(got) != len(want) {
		t.Errorf("%s: books = %v, want %v", when, got, want)
	}

	for id, note := range want {
		if there, ok := got[id]; !ok || there != note {
			t.Errorf("%s: books = %v, want %v", when, got, want)
		}
	}
}

func TestAnAttachedBookIsShownAtTheOneThatTookIt(t *testing.T) {
	t.Parallel()

	f := newJoinedFixture(t)
	requireBooks(t, "joined", f.open(t, f.user, f.song), map[uuid.UUID]string{f.ofEpub: "page 42"})
	f.requireFound(t, f.user, "", "Ann Example|Old Tune|tab book")
	requireTexts(t, "songs of the book", f.songsOf(t, f.user, epub), "Ann Example|Old Tune")

	f.takeBack(t)
	requireBooks(t, "taken back", f.open(t, f.user, f.song), map[uuid.UUID]string{f.ofPDF: "page 42"})
	requireTexts(t, "songs of the PDF", f.songsOf(t, f.user, pdf), "Ann Example|Old Tune")
}

func TestBothBooksOfAJoinAreShownOnce(t *testing.T) {
	t.Parallel()

	f := newJoinedFixture(t)

	// As if the user had attached the e-book before the two were joined.
	f.exec(t, `INSERT INTO song_entries (song_id, entry_id, note) VALUES ($1, $2, 'page 7')`, f.song, f.ofEpub)
	requireBooks(t, "with a note at each", f.open(t, f.user, f.song), map[uuid.UUID]string{f.ofEpub: "page 7"})
	requireTexts(t, "songs of the book", f.songsOf(t, f.user, epub), "Ann Example|Old Tune")

	f.exec(t, `UPDATE song_entries SET note = '' WHERE entry_id = $1`, f.ofEpub)
	requireBooks(t, "with one note", f.open(t, f.user, f.song), map[uuid.UUID]string{f.ofEpub: "page 42"})

	// What the user says of the one that they see counts for both.
	details := f.attach(t, f.song, f.ofEpub, new("page 8"))
	requireBooks(t, "with another note", details, map[uuid.UUID]string{f.ofEpub: "page 8"})
	details = f.attach(t, f.song, f.ofEpub, new(""))
	requireBooks(t, "without a note", details, map[uuid.UUID]string{f.ofEpub: ""})
	f.attach(t, f.song, f.ofEpub, new("page 9"))

	f.takeBack(t)
	requireBooks(
		t,
		"taken back",
		f.open(t, f.user, f.song),
		map[uuid.UUID]string{f.ofPDF: "page 9", f.ofEpub: "page 9"},
	)
}

func TestAJoinedBookThatIsTakenOffStaysOff(t *testing.T) {
	t.Parallel()

	for what, tc := range map[string]struct{ attachesAgain bool }{
		"detached": {}, "detached and attached again": {attachesAgain: true},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newJoinedFixture(t)
			requireBooks(t, "detached", f.detach(t, f.song, f.ofEpub), nil)
			f.requireFound(t, f.user, "", "Ann Example|Old Tune|tab")
			requireTexts(t, "songs of the book", f.songsOf(t, f.user, epub))

			want := map[uuid.UUID]string(nil)

			if tc.attachesAgain {
				details := f.attach(t, f.song, f.ofEpub, new("page 42"))
				requireBooks(t, "attached again", details, map[uuid.UUID]string{f.ofEpub: "page 42"})

				want = map[uuid.UUID]string{f.ofPDF: "page 42", f.ofEpub: "page 42"}
			}

			f.takeBack(t)
			requireBooks(t, "taken back", f.open(t, f.user, f.song), want)
		})
	}
}

// The entry that took the files counts, whoever could see the one that was attached.
func TestAJoinTellsNothingOfAnEntryOutOfSight(t *testing.T) {
	t.Parallel()

	f := newJoinedFixture(t)
	f.exec(t, `UPDATE entries SET owner_id = $1 WHERE id = $2`, f.newUser(t), f.ofEpub)
	requireBooks(t, "out of sight", f.open(t, f.user, f.song), nil)
	f.requireFound(t, f.user, "", "Ann Example|Old Tune|tab")
}

// Files that went to several entries tell of none that it is the book.
func TestABookThatWasTakenApartIsNotShown(t *testing.T) {
	t.Parallel()

	const folder = "Books/Ann Example - Theory"

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, folder+"/one.pdf", folder+"/two.pdf")
	f.follow(t, f.user)

	song, book := f.ids(t, f.user)["Old Tune"], f.entry(t, folder+"/one.pdf")
	f.attach(t, song, book, new("page 42"))

	_, err := f.placements.Decide(t.Context(), f.user, false, library.Decision{
		Library: id, Path: folder, Choice: library.ChoiceSingle,
	})
	requireNoError(t, "Decide", err)
	requireTexts(t, "entries", entryLines(f.open(t, f.user, song)), "tab|"+oldTune)

	requireNoError(t, "Undo", f.placements.Undo(t.Context(), f.user, false, id, folder, false))
	requireBooks(t, "undone", f.open(t, f.user, song), map[uuid.UUID]string{book: "page 42"})
}

func TestBothBooksOfAJoinCountOnce(t *testing.T) {
	t.Parallel()

	f := newJoinedFixture(t)
	f.exec(t, `INSERT INTO song_entries (song_id, entry_id) VALUES ($1, $2)`, f.song, f.ofEpub)
	f.exec(t, `WITH made AS (
			INSERT INTO entries (id, owner_id, kind, title, guessed)
			SELECT gen_random_uuid(), $1, 'book', 'Book', false FROM generate_series(1, $3::int) RETURNING id
		) INSERT INTO song_entries (song_id, entry_id) SELECT $2, id FROM made`, f.user, f.song, maxEntries-2)

	last := f.attached(t, f.made(t, f.user, "", "Elsewhere"), f.user, "book", "Last", "")
	f.attach(t, f.song, last, nil)

	one := f.attached(t, f.made(t, f.user, "", "Another"), f.user, "book", "One more", "")
	if _, err := f.songs.Attach(t.Context(), f.user, f.song, one, nil); !errors.Is(err, songs.ErrTooManyEntries) {
		t.Errorf("Attach of one more = %v, want ErrTooManyEntries", err)
	}
}
