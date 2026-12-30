package library_test

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that a book or a PDF has the names that its files say and else those of its place, told
// apart (003/FR-013, 003/FR-014), whatever made the entry, that corrections stay on top, and that its files are taken
// for what they are, untrusted (003/FR-024, 003/FR-027).

// said is a book that says all of this about itself.
func said(title string) testutil.Book {
	return testutil.Book{Title: title, Authors: []string{"Said Author"}, Description: "About " + title}
}

// readWith returns a fixture whose library was read with files that have these contents.
func readWith(t *testing.T, files map[string]string) (*fixture, uuid.UUID) {
	t.Helper()

	f := newFixture(t, "Ada")
	for file, content := range files {
		f.write(t, file, content)
	}

	id := f.connect(t, f.path("Ada")).ID
	f.read(t, id, "ready")

	return f, id
}

// requireNamed requires the entries that are not set aside, each with its kind, person, title, whether that is guessed,
// and its description.
func (f *fixture) requireNamed(t *testing.T, when string, want ...string) {
	t.Helper()

	requireNames(t, "entries "+when, f.rows(t, `SELECT concat_ws('|', kind, person, title, guessed, description)
		FROM entries WHERE id NOT IN (SELECT id FROM entries_set_aside)`), want...)
	requireNames(t, "entries without the library of their place "+when,
		f.rows(t, `SELECT title FROM entries WHERE place_library_id IS NULL AND NOT by_hand`))
}

func TestWhatNamesABook(t *testing.T) {
	t.Parallel()

	const (
		folder    = "Books/Ann Example - Chords/"
		byFolder  = "book|Ann Example|Chords|t|"
		bySaid    = "book|Said Author|Said|f|About Said"
		ofProgram = "Microsoft Word - chords.doc"
	)

	epub := func(book testutil.Book) string { return testutil.EPUB(t, book) }

	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"an EPUB in its folder": {map[string]string{"a.epub": epub(said("Said")), "CD/1.mp3": mp3("Track", "Band")}, bySaid},
		"an EPUB that says only a title": {
			map[string]string{"a.epub": epub(testutil.Book{Title: "Said"})}, "book|Ann Example|Said|t|",
		},
		"an EPUB without a title": {
			map[string]string{"a.epub": epub(testutil.Book{Authors: []string{"Nobody"}, Description: "Nothing"})}, byFolder,
		},
		"an EPUB without a title beside a PDF": {
			map[string]string{"a.epub": epub(testutil.Book{Authors: []string{"Nobody"}}), "a.pdf": testutil.PDF(said("Said"))},
			bySaid,
		},
		"an EPUB, an FB2 and a PDF": {
			map[string]string{
				"z/z.epub": epub(said("Said")), "a.fb2": testutil.FB2(said("Second")), "a.pdf": testutil.PDF(said("Third")),
			}, bySaid,
		},
		"two EPUBs": {map[string]string{"b.epub": epub(said("Second")), "a.epub": epub(said("Said"))}, bySaid},
		"a PDF":     {map[string]string{"a.pdf": testutil.PDF(said("Said"))}, bySaid},
		"a PDF and one that came with it": {
			map[string]string{"a.pdf": testutil.PDF(said("Said")), "Extra/b.pdf": testutil.PDF(said("Second"))}, bySaid,
		},
		"two PDFs": {
			map[string]string{"1.pdf": testutil.PDF(said("First")), "2.pdf": testutil.PDF(said("Second"))}, byFolder,
		},
		"a PDF titled by a program": {
			map[string]string{"a.pdf": testutil.PDF(testutil.Book{Title: ofProgram, Authors: []string{"admin"}})}, byFolder,
		},
		"only a track": {map[string]string{"1.mp3": mp3("Track", "Band")}, byFolder},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			files := make(map[string]string, len(tc.files))
			for file, content := range tc.files {
				files[folder+file] = content
			}

			f, id := readWith(t, files)
			f.requireNamed(t, "after a reading", tc.want)

			before := f.versions(t)
			f.read(t, id, "ready")
			requireNames(t, "files and entries after a reading without a change", f.versions(t), before...)
		})
	}
}

func TestABookOrPDFThatIsAnEntryByItselfIsNamedByWhatItSays(t *testing.T) {
	t.Parallel()

	noTitle := testutil.Book{Authors: []string{"Said Author"}, Description: "About it"}
	f, id := readWith(t, map[string]string{
		"Books/Ann Example - A.epub": testutil.EPUB(t, noTitle),
		"Books/Ann Example - B.pdf":  testutil.PDF(testutil.Book{Title: "Said B"}),
		"Books/Ann Example - C.pdf": testutil.PDF(testutil.Book{
			Title: "Microsoft Word - c.doc", Authors: []string{"admin"},
		}),
		"Tracks/Theory/D.pdf":           testutil.PDF(said("Said D")),
		"Exercises/E.pdf":               testutil.PDF(testutil.Book{}),
		"Songs/The Placeholders/F.pdf":  testutil.PDF(said("Said F")),
		"Songs/G.pdf":                   testutil.PDF(said("Said G")),
		"Courses/Bob Sample - H/h.pdf":  testutil.PDF(said("Said H")),
		"Courses/Bob Sample - H/h.epub": testutil.EPUB(t, said("Said H")),
	})

	f.requireNamed(t, "after a reading",
		"book|Ann Example|C|t|",
		"book|Ann Example|Said B|t|",
		"book|Said Author|A|t|About it",
		"course|Bob Sample|H|t|",
		"document|Said Author|Said D|f|About Said D",
		// The author of a PDF is not the artist of the song.
		"document|The Placeholders|F|t|About Said F",
		"document||E|t|",
		"document||G|t|About Said G")

	// One that the user takes out of the songs is a document like any other.
	f.decide(t, id, "Songs/The Placeholders", library.ChoiceSingle)
	requireNames(
		t,
		"the sheet after a decision",
		f.rows(
			t,
			`SELECT concat_ws('|', person, title, guessed) FROM entries WHERE title LIKE '%F'`,
		),
		"Said Author|Said F|f",
	)

	f.undo(t, id, "Songs/The Placeholders")
	requireNames(
		t,
		"the sheet after it was taken back",
		f.rows(
			t,
			`SELECT concat_ws('|', person, title, guessed) FROM entries WHERE title LIKE '%F'`,
		),
		"The Placeholders|F|t",
	)
}

// A book keeps the names that its files say, and gets those of its place, through all that makes, moves or leaves it.
func TestABookIsNamedByItsFilesWhateverMadeIt(t *testing.T) {
	t.Parallel()

	const (
		old    = "Old/Chords/"
		bySaid = "book|Said Author|Said|f|About Said"
	)

	f := newFixture(t, "Ada")
	f.owner = f.admin
	f.write(t, old+"a.epub", testutil.EPUB(t, said("Said")))
	f.write(t, old+"sheet.pdf", testutil.PDF(said("Sheet")))
	f.write(t, "Tracks/One.mp3", mp3("One", "Band"))

	const track, sheet = "track|Band|One|f|", "document|Said Author|Sheet|f|About Sheet"

	id := f.connect(t, f.path("Ada")).ID
	f.read(t, id, "ready")
	f.requireNamed(t, "that wait", track)

	f.decide(t, id, "Old/Chords", library.ChoiceBook)
	f.requireNamed(t, "after a decision", bySaid, track)

	f.decide(t, id, "Old/Chords", library.ChoiceCourse)
	f.requireNamed(t, "after a decision for a course", "course||Chords|t|", track)

	f.decide(t, id, "Old/Chords", library.ChoiceSingle)
	f.requireNamed(t, "when each stands for itself", sheet, track)

	f.decide(t, id, "Old/Chords", library.ChoiceBook)
	f.decide(t, id, "Tracks/One.mp3", library.ChoiceEntry, f.entryID(t, "Said"))
	f.requireNamed(t, "after a track was joined", bySaid)

	f.undo(t, id, "Tracks/One.mp3")
	f.undo(t, id, "Old/Chords")
	f.requireNamed(t, "after all was taken back", track)

	f.tidy(t, "Old/Chords", "Books/Ann Example - Chords")
	f.read(t, id, "ready")
	f.requireNamed(t, "after a move into Books", bySaid, track)

	f.share(t, id)
	f.requireNamed(t, "after sharing", bySaid, track)

	f.tidy(t, "Books/Ann Example - Chords", "Books/Ann Example - Big Chords")
	f.read(t, id, "ready")
	f.requireNamed(t, "after the folder was renamed", bySaid, track)

	// The names of the place follow the folder, also while they are not shown.
	f.remove(t, "Books/Ann Example - Big Chords/a.epub")
	f.remove(t, "Books/Ann Example - Big Chords/sheet.pdf")
	f.write(t, "Books/Ann Example - Big Chords/notes.txt", "notes")
	f.read(t, id, "ready")
	f.requireNamed(t, "after its files went", "book|Ann Example|Big Chords|t|", track)

	f.write(t, "Books/Ann Example - Big Chords/a.epub", testutil.EPUB(t, said("Said")))
	f.read(t, id, "ready")
	f.requireNamed(t, "after its e-book came back", bySaid, track)

	f.write(t, "Books/Ann Example - Big Chords/a.epub", testutil.EPUB(t, said("Said anew")))
	f.read(t, id, "ready")
	f.requireNamed(t, "after its e-book changed", "book|Said Author|Said anew|f|About Said anew", track)

	f.write(t, "Books/Ann Example - Big Chords/a.epub", "damaged")
	f.read(t, id, "ready")
	f.requireNamed(t, "after its e-book was damaged", "book|Ann Example|Big Chords|t|", track)
}

// An e-book that all files of the book are gone with still names it, as the entry stays and can come back.
func TestAMissingBookKeepsItsNames(t *testing.T) {
	t.Parallel()

	f, id := readWith(t, map[string]string{
		"Books/Chords/a.epub": testutil.EPUB(t, said("Said")), "Tracks/One.mp3": mp3("One", "Band"),
	})
	f.move(t, "Books", "_Books")
	f.read(t, id, "ready")

	f.requireNamed(t, "after the book went", "book|Said Author|Said|f|About Said", "track|Band|One|f|")
}

// A missing file does not stand in the way of the one that took its place.
func TestABookIsNamedByTheFilesThatAreThere(t *testing.T) {
	t.Parallel()

	f, id := readWith(t, map[string]string{"Books/Chords/1.pdf": testutil.PDF(said("First"))})
	f.remove(t, "Books/Chords/1.pdf")
	f.write(t, "Books/Chords/2.pdf", testutil.PDF(said("Second")))
	f.read(t, id, "ready")

	requireNames(t, "missing", f.missing(t), "Books/Chords/1.pdf")
	f.requireNamed(t, "after the file was replaced", "book|Said Author|Second|f|About Second")
}

// A book of another library loses the names that a joined e-book gave it with that one.
func TestABookLosesTheNamesOfAnEbookThatLeavesIt(t *testing.T) {
	t.Parallel()

	for name, leave := range map[string]func(t *testing.T, f *fixture, id uuid.UUID){
		"by taking a decision back": func(t *testing.T, f *fixture, id uuid.UUID) {
			t.Helper()
			f.undo(t, id, "Extra")
		},
		"with its library": func(t *testing.T, f *fixture, id uuid.UUID) {
			t.Helper()

			if err := f.libraries.Disconnect(t.Context(), f.admin, id, adminClient()); err != nil {
				t.Fatalf("Disconnect: %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, _ := readWith(t, map[string]string{"Books/Ann Example - Chords/1.mp3": "sound"})
			mkdir(t, f.path("Bob"))
			f.write(t, "../Bob/Extra/a.epub", testutil.EPUB(t, said("Said")))

			other := f.connect(t, f.path("Bob")).ID
			if err := f.readings.Read(t.Context(), other); err != nil {
				t.Fatalf("Read: %v", err)
			}

			f.decide(t, other, "Extra", library.ChoiceEntry, f.entryID(t, "Chords"))
			f.requireNamed(t, "after the e-book was joined", "book|Said Author|Said|f|About Said")

			leave(t, f, other)
			f.requireNamed(t, "after it left", "book|Ann Example|Chords|t|")
		})
	}
}

// Books are told apart by their folders, not by the names that their files give them.
func TestABookWithNamesOfItsOwnDoesNotTakeAnotherFolder(t *testing.T) {
	t.Parallel()

	f, id := readWith(t, map[string]string{
		"Books/Chords/a.epub": testutil.EPUB(
			t,
			said("Said"),
		),
		"Books/Chords/1.mp3": "one",
		"Books/Chords/2.mp3": "two!",
	})
	mkdir(t, f.file("Books/Scales"))
	f.move(t, "Books/Chords/2.mp3", "Books/Scales/2.mp3")
	f.write(t, "Books/Scales/new.pdf", testutil.PDF(said("New")))
	f.read(t, id, "ready")

	requireNames(t, "entries", f.entries(t),
		"book|Said Author|New|Books/Scales/new.pdf",
		"book|Said Author|Said|Books/Chords/1.mp3, Books/Chords/a.epub, Books/Scales/2.mp3")
}

func TestACorrectionStaysOnTopOfWhatABookSays(t *testing.T) {
	t.Parallel()

	const path = "Books/Ann Example - Chords/a.epub"

	f, id := readWith(t, map[string]string{path: testutil.EPUB(t, said("Said"))})
	entry := f.entryID(t, "Said")

	_, err := library.NewEntries(store.NewDB(f.pool)).Change(t.Context(), f.owner, false, entry, library.EntryChange{
		Title: new("Mine"), Description: new(""),
	})
	if err != nil {
		t.Fatalf("Change: %v", err)
	}

	f.write(t, path, testutil.EPUB(t, said("Said anew")))
	f.exec(t, `UPDATE files SET facts_version = 1`)
	f.read(t, id, "ready")

	got := f.shown(t, entry)
	if got.Title != "Mine" || got.Description != "" || got.Person != "Said Author" || got.Read.Title != "Said anew" ||
		!slices.Equal(got.Corrected, []string{"title", "description"}) {
		t.Errorf("entry = %+v, want the corrections on top of what the file says now", got)
	}
}

// What was filed when nothing could read e-books is named by the first reading with a reader that can.
func TestABookIsReadAgainByANewerReader(t *testing.T) {
	t.Parallel()

	f, id := readWith(t, map[string]string{"Books/Ann Example - Chords/a.epub": testutil.EPUB(t, said("Said"))})
	f.exec(t, `UPDATE files SET title = '', person = '', description = '', facts_version = $1`, facts.Version-1)
	f.exec(t, `UPDATE entries SET title = 'Chords', person = 'Ann Example', description = '', guessed = true`)

	f.read(t, id, "ready")
	f.requireNamed(t, "after a reading", "book|Said Author|Said|f|About Said")

	if log := f.logged("library read")[1]; log["facts_read"] != 1.0 {
		t.Errorf("log = %v, want the book read again", log)
	}
}

func TestADescriptionIsStoredWithoutMarkupAndFound(t *testing.T) {
	t.Parallel()

	f, _ := readWith(t, map[string]string{"Books/Chords/a.epub": testutil.EPUB(t, testutil.Book{
		Title: "Said", Description: `<p>Fast &amp; <b>quizzical</b></p><script>alert("bad")</script><p>End</p>`,
	})})

	f.requireNamed(t, "after a reading", "book||Said|f|Fast & quizzical\nEnd")
	requireNames(t, "found by the description", f.found(t, "quizzical"), "Said: description")
	requireNames(t, "found by the script", f.found(t, "alert"))
}

// crashing reads as the real readers do, but for EPUBs, which end with err.
type crashing struct {
	*facts.Readers

	err error
}

func (c *crashing) Read(ctx context.Context, name string, content io.ReaderAt, size int64) (facts.Facts, error) {
	if c.err != nil && strings.HasSuffix(name, ".epub") {
		return facts.Facts{}, c.err
	}

	return c.Readers.Read(ctx, name, content, size) //nolint:wrapcheck // stands in for it
}

// A book that cannot be read has the names of its place, and the reading goes on. Only a failure of the disk is tried
// again.
func TestABookThatCannotBeReadIsNamedByItsPlace(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		err       error
		state     string
		wantAgain string
		log       string
	}{
		"a crash": {
			&facts.CrashError{Format: "epub", Operation: "metadata"}, "unreadable", "book|Ann Example|Chords|t|",
			"reader of a book crashed",
		},
		"a damaged file": {facts.ErrUnreadable, "unreadable", "book|Ann Example|Chords|t|", ""},
		"a failing disk": {errors.New("Said by the disk"), "waiting", "book|Said Author|Said|f|About Said", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, "Ada")
			reader := &crashing{Readers: facts.NewReaders(), err: tc.err}
			f.readings = library.NewReadings(library.ReadingsConfig{
				DB: store.NewDB(
					f.pool,
				),
				Roots:  []string{f.root},
				Clock:  f.clock,
				Facts:  reader,
				Logger: f.capture.Logger(),
			})

			f.write(t, "Books/Ann Example - Chords/a.epub", testutil.EPUB(t, said("Said")))
			f.write(t, "Tracks/One.mp3", mp3("One", "Band"))

			id := f.connect(t, f.path("Ada")).ID
			f.read(t, id, "ready")

			f.requireNamed(t, "after a reading", "book|Ann Example|Chords|t|", "track|Band|One|f|")
			requireNames(t, "the state of the book",
				f.rows(t, `SELECT facts_state FROM files WHERE kind = 'ebook'`), tc.state)

			if tc.log != "" {
				entries := f.logged(tc.log)
				if len(entries) != 1 || entries[0]["format"] != "epub" || entries[0]["operation"] != "metadata" ||
					len(entries[0]) != 5 { // with the time, the level and the message
					t.Errorf("log entries about the crash = %v, want one with the format and the operation", entries)
				}
			}

			reader.err = nil
			f.read(t, id, "ready")
			f.requireNamed(t, "after another reading", tc.wantAgain, "track|Band|One|f|")

			for _, text := range []string{"Said", "Chords", "Ann", "a.epub"} {
				if f.capture.Contains(text) {
					t.Errorf("the log holds %q:\n%s", text, f.capture.String())
				}
			}
		})
	}
}

// joinedFromAnother returns a fixture with two libraries, shared or of the same user. The first was read with files
// that have these
// contents and make one entry, which is a book, by a correction if need be. The folder Extra of the second, with the
// files joined, was joined to it. It returns the libraries, too.
func joinedFromAnother(
	t *testing.T, isShared bool, files, joined map[string]string,
) (f *fixture, first, second uuid.UUID) {
	t.Helper()

	extra := make(map[string]string, len(joined))
	for file, content := range joined {
		extra["Extra/"+file] = content
	}

	f, ids := shelfOf(t, isShared, map[string]map[string]string{"Ada": files, "Bob": extra})
	f.asBook(t, f.rows(t, `SELECT title FROM entries`)[0], ids["Bob"])

	return f, ids["Ada"], ids["Bob"]
}

// readAny reads the library id, which need not be the first one.
func (f *fixture) readAny(t *testing.T, id uuid.UUID) {
	t.Helper()

	if err := f.readings.Read(t.Context(), id); err != nil {
		t.Fatalf("Read: %v", err)
	}
}

// requireJoined requires what is stored of the entry that the folder Extra was joined to, or a file that was in it,
// with
// the names of its place.
func (f *fixture) requireJoined(t *testing.T, when, want string) {
	t.Helper()

	requireNames(t, "the entry with joined files "+when, f.rows(t, `SELECT concat_ws('|', kind, person, title, guessed,
		description, place_person, place_title) FROM entries
		WHERE id IN (SELECT entry_id FROM files WHERE path LIKE 'Extra/%'
			OR path = 'Tracks/b.mp3')`), want)
}

// What a file or its folder gave to an entry goes with it when the library is no longer shared (003/FR-025).
func TestNoNameOfAPrivateFileStaysOnASharedEntry(t *testing.T) {
	t.Parallel()

	track := map[string]string{"a.mp3": "sound"}
	open := testutil.Book{Title: "Open", Authors: []string{"Grace Example"}, Description: "Shown"}
	document := map[string]string{"Tracks/Hidden.pdf": testutil.PDF(said("Secret"))}

	for name, tc := range map[string]struct {
		files, joined map[string]string
		leftOut       string // decided before the sharing ends; empty for nothing
		want          string
	}{
		"a document beside an e-book": {
			document,
			map[string]string{"a.mp3": "sound", "b.epub": testutil.EPUB(t, open)},
			"",
			"book|Grace Example|Open|f|Shown||Extra",
		},
		"a document beside a track":   {document, track, "", "book||Extra|t|||Extra"},
		"a document that left before": {document, track, "Tracks/Hidden.pdf", "book||Extra|t|||Extra"},
		"the folder of a book": {
			map[string]string{"Books/Hidden Author - Secret/1.mp3": "one"}, track, "", "book||Extra|t|||Extra",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, first, second := joinedFromAnother(t, true, tc.files, tc.joined)

			if tc.leftOut != "" {
				f.decideShared(t, first, tc.leftOut, library.ChoiceLeftOut)
			}

			f.unshare(t, first)
			f.requireJoined(t, "after the sharing ended", tc.want)

			f.owner = f.newUser(t)
			for _, word := range []string{"secret", "said", "about", "hidden", "tracks"} {
				requireNames(t, "found by another user with "+word, f.found(t, word))
			}

			f.readAny(t, second)
			f.requireJoined(t, "after another reading", tc.want)
		})
	}
}

// The user who sees the entry knew its place before, so it keeps that. It says nothing of a file that it has not.
func TestAnEntryOfAUserKeepsItsPlaceWithoutTheLibraryOfThat(t *testing.T) {
	t.Parallel()

	const (
		disconnected = "disconnected"
		shared       = "shared"
		given        = "given to another user"
	)

	type entry struct{ file, content, want string }

	document := entry{"Tracks/D.pdf", testutil.PDF(said("Said")), "document||D|t|||D"}
	book := entry{"Books/Ann Example - Chords/1.mp3", "one", "book|Ann Example|Chords|t||Ann Example|Chords"}

	for name, tc := range map[string]struct {
		entry

		becomes string
	}{
		"a document of a library that is disconnected": {document, disconnected},
		"a book of a library that is disconnected":     {book, disconnected},
		"a document of a library that is shared":       {document, shared},
		"a book of a library that is shared":           {book, shared},
		"a document of a library that is given away":   {document, given},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, first, second := joinedFromAnother(
				t, false,
				map[string]string{tc.file: tc.content}, map[string]string{"a.mp3": "sound"},
			)

			var err error

			switch tc.becomes {
			case disconnected:
				err = f.libraries.Disconnect(t.Context(), f.admin, first, adminClient())
			case shared:
				err = f.setAudience(first, uuid.Nil(), true)
			case given:
				err = f.setAudience(first, f.newUser(t), false)
			}

			if err != nil {
				t.Fatalf("its library is %s: %v", tc.becomes, err)
			}

			f.requireJoined(t, "after its library went", tc.want)
			f.readAny(t, second)
			f.requireJoined(t, "after another reading", tc.want)
		})
	}
}

func TestADocumentWithJoinedFilesIsNamedByWhatItSaysNow(t *testing.T) {
	t.Parallel()

	const path = "Tracks/D.pdf"

	f, first, _ := joinedFromAnother(
		t, true, map[string]string{path: testutil.PDF(said("Said"))}, map[string]string{"a.mp3": "sound"},
	)
	f.requireJoined(t, "with joined files", "document|Said Author|Said|f|About Said||D")

	f.write(t, path, testutil.PDF(said("Said anew")))
	f.readAny(t, first)
	f.requireJoined(t, "after its file changed", "document|Said Author|Said anew|f|About Said anew||D")
}

// A book with the ending of another format is read once it has its own.
func TestABookWithAWrongEndingIsReadOnceItIsRenamed(t *testing.T) {
	t.Parallel()

	const folder = "Books/Ann Example - Chords/"

	f, id := readWith(t, map[string]string{folder + "a.mobi": testutil.EPUB(t, said("Said"))})
	f.requireNamed(t, "with the wrong ending", "book|Ann Example|Chords|t|")

	f.move(t, folder+"a.mobi", folder+"a.epub")
	f.read(t, id, "ready")
	f.requireNamed(t, "with the right ending", "book|Said Author|Said|f|About Said")
}

// shelfOf returns a fixture with a library for each of these folders, shared or of the same user and all read, in the
// order of their names. Each folder has its files with their contents.
func shelfOf(
	t *testing.T, isShared bool, folders map[string]map[string]string,
) (f *fixture, ids map[string]uuid.UUID) {
	t.Helper()

	f = newFixture(t, "Ada")
	f.owner = f.admin
	ids = make(map[string]uuid.UUID)

	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		mkdir(t, f.path(folder))

		for file, content := range folders[folder] {
			f.write(t, "../"+folder+"/"+file, content)
		}

		ids[folder] = f.connect(t, f.path(folder)).ID
		f.readAny(t, ids[folder])

		if isShared {
			f.share(t, ids[folder])
		}
	}

	return f, ids
}

// decideShared decides as an administrator about a library that can be shared.
func (f *fixture) decideShared(t *testing.T, id uuid.UUID, path, choice string, entry ...uuid.UUID) {
	t.Helper()

	decision := library.Decision{Library: id, Path: path, Choice: choice}
	if len(entry) > 0 {
		decision.Entry = entry[0]
	}

	if _, err := f.placements().Decide(t.Context(), f.admin, true, decision); err != nil {
		t.Fatalf("Decide that %q is %s: %v", path, choice, err)
	}
}

func (f *fixture) undoShared(t *testing.T, id uuid.UUID, path string) {
	t.Helper()

	if err := f.placements().Undo(t.Context(), f.admin, true, id, path, false); err != nil {
		t.Fatalf("Undo of %q: %v", path, err)
	}
}

// unshare gives the shared library id to its administrator alone.
func (f *fixture) unshare(t *testing.T, id uuid.UUID) {
	t.Helper()

	if err := f.setAudience(id, f.admin, false); err != nil {
		t.Fatalf("Change: %v", err)
	}
}

// asBook corrects the kind of the entry with this title and joins the folder Extra of the library id to it.
func (f *fixture) asBook(t *testing.T, title string, id uuid.UUID) {
	t.Helper()

	entry := f.entryID(t, title)

	_, err := library.NewEntries(store.NewDB(f.pool)).Change(t.Context(), f.admin, true, entry, library.EntryChange{
		Kind: new("book"),
	})
	if err != nil {
		t.Fatalf("Change: %v", err)
	}

	f.decideShared(t, id, "Extra", library.ChoiceEntry, entry)
}

// Whatever happened to its files before: when the sharing of the library ends that an entry has its place from, others
// must not learn its names from there.
func TestASharedEntryLosesTheNamesOfFilesThatLeftIt(t *testing.T) {
	t.Parallel()

	const (
		folder = "Hidden Author - Secret"
		pdf    = "Tracks/Hidden.pdf"
	)

	track := map[string]string{"Extra/a.mp3": "sound"}
	tracks := map[string]string{"Extra/a.mp3": "sound", "Extra/b.mp3": "another"}
	secret := testutil.PDF(said("Secret"))

	for name, tc := range map[string]struct {
		folders map[string]map[string]string
		leave   func(t *testing.T, f *fixture, ids map[string]uuid.UUID)
		private string // the library whose sharing ends last; empty when that is done
		kept    string // before it ends
		want    string
	}{
		"a new book is taken back": {
			map[string]map[string]string{"Ada": {folder + "/1.mp3": "one"}, "Bob": track},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.decideShared(t, ids["Ada"], folder, library.ChoiceBook)
				f.asBook(t, "Secret", ids["Bob"])
				f.undoShared(t, ids["Ada"], folder)
			}, "Ada", "book|Hidden Author|Secret|t||Hidden Author|Secret", "book||Extra|t|||Extra",
		},
		"a new book is left out instead": {
			map[string]map[string]string{"Ada": {folder + "/1.mp3": "one"}, "Bob": track},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.decideShared(t, ids["Ada"], folder, library.ChoiceBook)
				f.asBook(t, "Secret", ids["Bob"])
				f.decideShared(t, ids["Ada"], folder, library.ChoiceLeftOut)
			}, "Ada", "book|Hidden Author|Secret|t||Hidden Author|Secret", "book||Extra|t|||Extra",
		},
		"a single file is taken back": {
			map[string]map[string]string{"Ada": {"Hidden/x.pdf": secret}, "Bob": track},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.decideShared(t, ids["Ada"], "Hidden", library.ChoiceSingle)
				f.asBook(t, "Secret", ids["Bob"])
				f.undoShared(t, ids["Ada"], "Hidden")
			}, "Ada", "document||x|t|||x", "book||Extra|t|||Extra",
		},
		"the folder that gave the place is taken back": {
			map[string]map[string]string{
				"Ada": {"Books/" + folder + "/1.mp3": "one"}, "Bob": {"Hidden/2.mp3": "two"}, "Cyd": track,
			},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.decideShared(t, ids["Bob"], "Hidden", library.ChoiceEntry, f.entryID(t, "Secret"))
				f.asBook(t, "Secret", ids["Cyd"])
				f.unshare(t, ids["Ada"])
				f.requireJoined(t, "after the first sharing ended", "book||Hidden|t|||Hidden")
				f.undoShared(t, ids["Bob"], "Hidden")
			}, "Bob", "book||Hidden|t|||Hidden", "book||Extra|t|||Extra",
		},
		"the entry that has the file now is deleted": {
			map[string]map[string]string{"Ada": {pdf: secret, "Tracks/One.mp3": "one"}, "Bob": track},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.asBook(t, "Secret", ids["Bob"])
				f.decideShared(t, ids["Ada"], pdf, library.ChoiceBook)
				f.requireJoined(t, "while the file can go back", "document||Hidden|t|||Hidden")
				f.remove(t, pdf)
				f.readAny(t, ids["Ada"])

				var gone uuid.UUID

				row := f.pool.QueryRow(t.Context(), `SELECT entry_id FROM files WHERE path = $1`, pdf)
				if err := row.Scan(&gone); err != nil {
					t.Fatalf("looking the entry up: %v", err)
				}

				err := library.NewEntries(store.NewDB(f.pool)).Delete(t.Context(), f.admin, true, gone)
				if err != nil {
					t.Fatalf("Delete: %v", err)
				}
			}, "Ada", "document||Hidden|t|||Hidden", "book||Extra|t|||Extra",
		},
		"another file takes the place of the file": {
			map[string]map[string]string{"Ada": {pdf: secret, "Tracks/Z.pdf": testutil.PDF(testutil.Book{})}, "Bob": track},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.asBook(t, "Secret", ids["Bob"])
				f.move(t, "Tracks/Z.pdf", pdf)
				f.readAny(t, ids["Ada"])
			}, "Ada", "document||Hidden|t|||Hidden", "book||Extra|t|||Extra",
		},
		"a joined file is moved, and the new book taken back": {
			map[string]map[string]string{"Ada": {folder + "/1.mp3": "one"}, "Bob": tracks},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.decideShared(t, ids["Ada"], folder, library.ChoiceBook)
				f.asBook(t, "Secret", ids["Bob"])
				f.moveOut(t, ids["Bob"])
				f.undoShared(t, ids["Ada"], folder)
			}, "Ada", "book|Hidden Author|Secret|t||Hidden Author|Secret", "book||Extra|t|||Extra",
		},
		"a joined file is moved": {
			map[string]map[string]string{"Ada": {"Books/" + folder + "/1.mp3": "one"}, "Bob": tracks},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.asBook(t, "Secret", ids["Bob"])
				f.moveOut(t, ids["Bob"])
			}, "Ada", "book|Hidden Author|Secret|t||Hidden Author|Secret", "book||Extra|t|||Extra",
		},
		"only a file that was moved is left": {
			map[string]map[string]string{"Ada": {"Books/" + folder + "/1.mp3": "one"}, "Bob": tracks},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.asBook(t, "Secret", ids["Bob"])
				f.moveOut(t, ids["Bob"])
				f.undoShared(t, ids["Bob"], "Extra")
			}, "Ada", "book|Hidden Author|Secret|t||Hidden Author|Secret", "book||b|t|||b",
		},
		"the folder of the book is moved": {
			map[string]map[string]string{"Ada": {"Books/Ann Example - Chords/1.mp3": "one"}, "Bob": track},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.asBook(t, "Chords", ids["Bob"])
				f.move(t, "Books/Ann Example - Chords", "Books/"+folder)
				f.readAny(t, ids["Ada"])
			}, "Ada", "book|Hidden Author|Secret|t||Hidden Author|Secret", "book||Extra|t|||Extra",
		},
		"the library is connected anew for one user": {
			map[string]map[string]string{"Ada": {pdf: secret}, "Bob": track},
			func(t *testing.T, f *fixture, ids map[string]uuid.UUID) {
				t.Helper()
				f.asBook(t, "Secret", ids["Bob"])

				if err := f.libraries.Disconnect(t.Context(), f.admin, ids["Ada"], adminClient()); err != nil {
					t.Fatalf("Disconnect: %v", err)
				}

				f.readAny(t, f.connect(t, f.path("Ada")).ID)
			}, "", "book||Extra|t|||Extra", "book||Extra|t|||Extra",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, ids := shelfOf(t, true, tc.folders)
			tc.leave(t, f, ids)
			f.requireJoined(t, "before the sharing ends", tc.kept)

			if tc.private != "" {
				f.unshare(t, ids[tc.private])
			}

			f.requireJoined(t, "after the sharing ended", tc.want)
			f.readAny(t, ids["Bob"])
			f.requireJoined(t, "after another reading", tc.want)

			f.owner = f.newUser(t)
			for _, word := range []string{"secret", "said", "about", "hidden"} {
				requireNames(t, "found by another user with "+word, f.found(t, word))
			}
		})
	}
}

// moveOut moves a file of the folder Extra, which was joined to an entry, to a place of the layout. No decision is
// about
// it there, but it stays in the entry.
func (f *fixture) moveOut(t *testing.T, id uuid.UUID) {
	t.Helper()

	mkdir(t, f.file("../Bob/Tracks"))
	f.move(t, "../Bob/Extra/b.mp3", "../Bob/Tracks/b.mp3")
	f.readAny(t, id)
}

// Only what others see is named anew: who has a library alone finds an entry by the names that it had.
func TestAnEntryOfAUserKeepsTheNamesOfFilesThatLeftIt(t *testing.T) {
	t.Parallel()

	const folder = "Ann Example - Chords"

	f, ids := shelfOf(t, false, map[string]map[string]string{
		"Ada": {folder + "/1.mp3": "one"}, "Bob": {"Extra/a.mp3": "sound"},
	})
	f.decideShared(t, ids["Ada"], folder, library.ChoiceBook)
	f.asBook(t, "Chords", ids["Bob"])
	f.undoShared(t, ids["Ada"], folder)

	f.requireJoined(t, "after its files left", "book|Ann Example|Chords|t||Ann Example|Chords")
}
