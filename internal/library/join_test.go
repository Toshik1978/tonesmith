package library_test

import (
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that an e-book and what came with it, in two libraries of one user, are one book without
// a question, only when that is certain, and that it can be taken back (003/FR-016), for nobody else (003/FR-025).

const (
	evenFolder = "Books/Ann Example - Chords"
	evenBook   = evenFolder + "/a.epub"
	evenTrack  = evenFolder + "/CD/1.mp3"
	// evenJoined is what becomes of these two.
	evenJoined = "Ann Example|Chords|" + evenTrack + ", " + evenBook
)

// put writes files, each with its path as its content, into a folder of the root.
func (f *fixture) put(t *testing.T, folder string, files ...string) {
	t.Helper()

	for _, file := range files {
		f.write(t, "../"+folder+"/"+file, file)
	}
}

// connectRead connects a folder and reads it.
func (f *fixture) connectRead(t *testing.T, folder string) uuid.UUID {
	t.Helper()

	id := f.connect(t, f.path(folder)).ID
	<-f.enqueued
	f.readAny(t, id)

	return id
}

// companions returns a fixture with a library "Bob" of the administrator that has the track of a book.
func companions(t *testing.T, more ...string) (*fixture, uuid.UUID) {
	t.Helper()

	f := newFixture(t, "Ada", "Bob", "Cy")
	f.owner = f.admin
	f.put(t, "Bob", append(more, evenTrack)...)

	id := f.connectRead(t, "Bob")

	return f, id
}

// joinedPair is companions with the e-book in the library "Ada", so that the two were joined.
func joinedPair(t *testing.T) (f *fixture, book, tracks uuid.UUID) {
	t.Helper()

	f, tracks = companions(t)
	f.put(t, "Ada", evenBook)
	book = f.connectRead(t, "Ada")
	f.requireEntriesNow(t, "when joined", evenJoined)

	return f, book, tracks
}

// requireEntriesNow requires the entries that are not set aside, each as "person|title|files", in which a missing
// file ends with "?".
func (f *fixture) requireEntriesNow(t *testing.T, when string, want ...string) {
	t.Helper()

	got := f.rows(t, `SELECT concat_ws('|', person, coalesce(own_title, title),
		coalesce((SELECT string_agg(path || CASE WHEN missing_since IS NULL THEN '' ELSE '?' END, ', '
			ORDER BY path COLLATE "C") FROM files WHERE entry_id = entries.id), ''))
		FROM entries WHERE id NOT IN (SELECT id FROM entries_set_aside)`)
	slices.Sort(got)
	slices.Sort(want)
	requireNames(t, "entries "+when, got, want...)
}

// joins returns what is decided, each with a star when a reading did.
func (f *fixture) joins(t *testing.T) []string {
	t.Helper()

	return f.rows(t, `SELECT path || ' ' || choice || CASE WHEN automatic THEN '*' ELSE '' END FROM placements`)
}

func TestEqualBooksOfTwoLibrariesBecomeOne(t *testing.T) {
	t.Parallel()

	const automatic = evenFolder + " entry*"

	t.Run("an e-book, whichever is read last", func(t *testing.T) {
		t.Parallel()

		for _, isBookFirst := range []bool{true, false} {
			f := newFixture(t, "Ada", "Bob")
			f.put(t, "Ada", "Books/ANN EXAMPLE - Chörds!/a.epub")
			f.put(t, "Bob", evenTrack)

			order := []string{"Ada", "Bob"}
			if !isBookFirst {
				order = []string{"Bob", "Ada"}
			}

			first := f.connectRead(t, order[0])
			second := f.connectRead(t, order[1])

			f.requireEntriesNow(
				t,
				"after the readings",
				"ANN EXAMPLE|Chörds!|Books/ANN EXAMPLE - Chörds!/a.epub, "+evenTrack,
			)
			requireNames(t, "decisions", f.joins(t), automatic)

			before := f.versions(t)
			f.readAny(t, first)
			f.readAny(t, second)
			requireNames(t, "files and entries after a reading without a change", f.versions(t), before...)
		}
	})

	t.Run("a PDF, with a book that is one file", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t, "Ada", "Bob")
		f.put(t, "Ada", evenFolder+"/a.pdf", evenFolder+"/Extra/b.txt")
		f.put(t, "Bob", evenTrack)
		f.connectRead(t, "Bob")
		f.connectRead(t, "Ada")

		f.requireEntriesNow(t, "after the readings",
			"Ann Example|Chords|"+evenTrack+", "+evenFolder+"/Extra/b.txt, "+evenFolder+"/a.pdf")
	})

	t.Run("an e-book takes a PDF by itself", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t, "Ada", "Bob")
		f.put(t, "Ada", evenBook)
		f.put(t, "Bob", evenFolder+".pdf")
		f.connectRead(t, "Bob")
		f.connectRead(t, "Ada")

		f.requireEntriesNow(t, "after the readings", "Ann Example|Chords|"+evenFolder+".pdf, "+evenBook)
		requireNames(t, "decisions", f.joins(t), evenFolder+".pdf entry*")
	})

	t.Run("a book of Calibre, also without a format, takes the others", func(t *testing.T) {
		t.Parallel()

		book := scales()
		book.Formats = nil
		f, _ := calibreOf(t, book)
		f.put(t, "Bob", "Books/cy placeholder - SCALES/a.epub")
		id := f.connectRead(t, "Bob")

		f.requireEntriesNow(t, "after the readings", "Cy Placeholder|Scales|Books/cy placeholder - SCALES/a.epub")

		before := f.versions(t)
		f.readAny(t, id)
		requireNames(t, "files and entries after a reading without a change", f.versions(t), before...)
	})

	t.Run("the names that are shown count", func(t *testing.T) {
		t.Parallel()

		f, tracks := companions(t)
		f.put(t, "Ada", "Books/Ann Example - Other/a.epub")
		f.connectRead(t, "Ada")
		f.exec(t, `UPDATE entries SET own_title = 'Chords' WHERE title = 'Other'`)
		f.readAny(t, tracks)

		f.requireEntriesNow(t, "after the correction",
			"Ann Example|Chords|"+evenTrack+", Books/Ann Example - Other/a.epub")
	})

	t.Run("the best of several takes all others", func(t *testing.T) {
		t.Parallel()

		f, _ := calibreOf(t, scales())
		f.put(t, "Bob", "Books/Cy Placeholder - Scales/a.epub")
		mkdir(t, f.path("Cy"))
		f.put(t, "Cy", "Books/Cy Placeholder - Scales/1.mp3")
		f.connectRead(t, "Cy")
		f.connectRead(t, "Bob")

		f.requireEntriesNow(t, "after the readings", "Cy Placeholder|Scales|Books/Cy Placeholder - Scales/1.mp3, "+
			"Books/Cy Placeholder - Scales/a.epub, Scales/Scales.pdf")
	})
}

// Each of these alone keeps two books apart that would be one without it.
func TestWhatIsNotCertainIsNotJoined(t *testing.T) {
	t.Parallel()

	correct := func(set string) func(*testing.T, *fixture, uuid.UUID) {
		return func(t *testing.T, f *fixture, _ uuid.UUID) {
			t.Helper()
			f.exec(t, `UPDATE entries SET `+set)
		}
	}

	for name, tc := range map[string]struct {
		more   []string // further files in the library with the track
		book   []string // the files in the other library, else the e-book
		change func(t *testing.T, f *fixture, tracks uuid.UUID)
	}{
		"a correction":             {change: correct(`own_description = 'Mine'`)},
		"a corrected title, equal": {change: correct(`own_title = 'Chords'`)},
		"a paper copy":             {change: correct(`paper = true`)},
		"something joined to it": {
			more: []string{"Extra/b.mp3"},
			change: func(t *testing.T, f *fixture, tracks uuid.UUID) {
				t.Helper()
				f.decide(t, tracks, "Extra", library.ChoiceEntry, f.entryID(t, "Chords"))
			},
		},
		"something joined to it that is elsewhere now": {
			more: []string{"Extra/b.mp3"},
			change: func(t *testing.T, f *fixture, tracks uuid.UUID) {
				t.Helper()
				f.decide(t, tracks, "Extra", library.ChoiceEntry, f.entryID(t, "Chords"))
				f.decide(t, tracks, "Extra/b.mp3", library.ChoiceLeftOut)
			},
		},
		"a decision about its folder": {
			change: func(t *testing.T, f *fixture, tracks uuid.UUID) {
				t.Helper()
				f.decide(t, tracks, evenFolder, library.ChoiceBook)
			},
		},
		"a decision about a file in it": {
			more: []string{evenFolder + "/CD/2.mp3"},
			change: func(t *testing.T, f *fixture, tracks uuid.UUID) {
				t.Helper()
				f.decide(t, tracks, evenFolder+"/CD/2.mp3", library.ChoiceLeftOut)
			},
		},
		"a file of another entry in its folder": {
			more: []string{"Tracks/b.mp3"},
			change: func(t *testing.T, f *fixture, tracks uuid.UUID) {
				t.Helper()
				f.exec(t, `UPDATE entries SET own_title = 'Mine' WHERE kind = 'track'`)
				f.move(t, "../Bob/Tracks/b.mp3", "../Bob/"+evenFolder+"/b.mp3")
				f.readAny(t, tracks)
			},
		},
		"a file of it that is elsewhere": {
			more: []string{evenFolder + "/2.mp3"},
			change: func(t *testing.T, f *fixture, tracks uuid.UUID) {
				t.Helper()
				mkdir(t, f.path("Bob/Tracks"))
				f.move(t, "../Bob/"+evenFolder+"/2.mp3", "../Bob/Tracks/2.mp3")
				f.readAny(t, tracks)
			},
		},
		"facts that wait": {change: func(t *testing.T, f *fixture, _ uuid.UUID) {
			t.Helper()
			f.exec(t, `UPDATE files SET facts_state = 'waiting'`)
		}},
		"an equal one beside it": {more: []string{"Books/Ann Example - CHORDS/2.mp3"}},
		"nothing to read":        {book: []string{evenFolder + "/2.mp3"}},
		"two e-books":            {more: []string{evenFolder + "/b.epub"}},
		"a course":               {book: []string{"Courses/Ann Example - Chords/a.pdf"}},
		"another title":          {book: []string{"Books/Ann Example - Chords 2/a.epub"}},
		"another author":         {book: []string{"Books/Ann Sample - Chords/a.epub"}},
		"files that are all gone": {
			change: func(t *testing.T, f *fixture, tracks uuid.UUID) {
				t.Helper()
				f.put(t, "Bob", "Tracks/other.mp3") // An empty folder would not be reachable.

				if err := os.RemoveAll(f.path("Bob/Books")); err != nil {
					t.Fatal(err)
				}

				f.readAny(t, tracks)
			},
		},
		"another owner": {
			change: func(t *testing.T, f *fixture, _ uuid.UUID) { t.Helper(); f.owner = f.newUser(t) },
		},
		"shared, and the other private": {
			change: func(t *testing.T, f *fixture, tracks uuid.UUID) { t.Helper(); f.share(t, tracks) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, tracks := companions(t, tc.more...)
			if tc.change != nil {
				tc.change(t, f, tracks)
			}

			before := f.joins(t)

			if tc.book == nil {
				tc.book = []string{evenBook}
			}

			f.put(t, "Ada", tc.book...)
			f.connectRead(t, "Ada")

			requireNames(t, "decisions", f.joins(t), before...)
			requireNames(t, "entries with files of two libraries", f.rows(t, `SELECT entry_id::text FROM files
				WHERE entry_id IS NOT NULL GROUP BY entry_id HAVING count(DISTINCT library_id) > 1`))
		})
	}

	t.Run("a book without an author", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t, "Ada", "Bob")
		f.put(t, "Bob", "Books/Chords/1.mp3")
		f.put(t, "Ada", "Books/Chords/a.epub")
		f.connectRead(t, "Bob")
		f.connectRead(t, "Ada")
		requireNames(t, "decisions", f.joins(t))
	})

	t.Run("a book that was added by hand, with an e-book", func(t *testing.T) {
		t.Parallel()

		f, tracks := companions(t)

		paper, err := library.NewEntries(store.NewDB(f.pool)).AddPaperBook(
			t.Context(), f.owner, library.PaperBook{Title: "Chords", Person: "Ann Example"},
		)
		if err != nil {
			t.Fatal(err)
		}

		f.put(t, "Ada", "Extra/a.epub")
		f.decide(t, f.connectRead(t, "Ada"), "Extra", library.ChoiceEntry, paper.ID)
		f.readAny(t, tracks)
		requireNames(t, "decisions", f.joins(t), "Extra entry")
	})

	t.Run("a book of Calibre without a format, and nothing to read", func(t *testing.T) {
		t.Parallel()

		book := scales()
		book.Formats = nil
		f, _ := calibreOf(t, book)
		f.put(t, "Bob", "Books/Cy Placeholder - Scales/1.mp3")
		f.connectRead(t, "Bob")
		requireNames(t, "decisions", f.joins(t))
	})

	t.Run("a taker whose facts wait or whose files are gone", func(t *testing.T) {
		t.Parallel()

		for _, change := range []string{
			`UPDATE files SET facts_state = 'waiting' WHERE kind = 'ebook'`,
			`UPDATE files SET missing_since = now() WHERE kind = 'ebook'`,
		} {
			f := newFixture(t, "Ada", "Bob")
			f.put(t, "Ada", evenBook)
			f.put(t, "Bob", evenTrack)
			f.connectRead(t, "Ada")
			f.exec(t, change)
			f.connectRead(t, "Bob")
			requireNames(t, "decisions after "+change, f.joins(t))
		}
	})

	t.Run("equal books of one library", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t, "Ada")
		f.put(t, "Ada", evenBook, "Books/Ann Example - CHORDS/1.mp3")
		f.connectRead(t, "Ada")
		requireNames(t, "decisions", f.joins(t))
	})
}

// A joined folder and what is in it stay one with the book, whatever happens to their names.
func TestAnAutomaticJoinStaysWhenNamesChange(t *testing.T) {
	t.Parallel()

	f, book, tracks := joinedPair(t)

	f.move(t, "../Bob/"+evenFolder, "../Bob/Books/Nobody - Other")
	f.readAny(t, tracks)
	f.requireEntriesNow(
		t,
		"after the folder was renamed",
		"Ann Example|Chords|"+evenBook+", Books/Nobody - Other/CD/1.mp3",
	)
	requireNames(t, "decisions", f.joins(t), "Books/Nobody - Other entry*")

	f.exec(t, `UPDATE entries SET own_title = 'Mine' WHERE title = 'Chords'`)
	f.readAny(t, book)
	f.readAny(t, tracks)
	f.requireEntriesNow(t, "after a correction", "Ann Example|Mine|"+evenBook+", Books/Nobody - Other/CD/1.mp3")
}

func TestAnAutomaticJoinIsTakenBackForGood(t *testing.T) {
	t.Parallel()

	f, book, tracks := joinedPair(t)
	apart := []string{"Ann Example|Chords|" + evenBook, "Ann Example|Chords|" + evenTrack}

	f.undo(t, tracks, evenFolder)
	f.requireEntriesNow(t, "when separated", apart...)
	requireNames(t, "decisions", f.joins(t), evenFolder+" new")

	f.readAny(t, book)
	f.readAny(t, tracks)
	f.requireEntriesNow(t, "after the next readings", apart...)

	f.undo(t, tracks, evenFolder)
	f.requireEntriesNow(t, "when that is taken back", apart...)
	requireNames(t, "decisions", f.joins(t))

	f.readAny(t, tracks)
	f.requireEntriesNow(t, "after one more reading", evenJoined)
	requireNames(t, "entries that are left", f.rows(t, `SELECT title FROM entries`), "Chords", "Chords")

	// With a decision of its own for each file, no book could be made of the folder.
	f.decide(t, tracks, evenTrack, library.ChoiceSingle)
	f.undo(t, tracks, evenFolder)
	requireNames(t, "decisions", f.joins(t), evenTrack+" single")
}

// What the user decides about the same folder takes the place of what a reading did.
func TestAUserDecidesInPlaceOfAnAutomaticJoin(t *testing.T) {
	t.Parallel()

	f, _, tracks := joinedPair(t)

	placement := f.decide(t, tracks, evenFolder, library.ChoiceEntry, f.entryOfFile(t, evenBook))
	if placement.Automatic {
		t.Error("the decision of the user is marked as automatic")
	}

	f.undo(t, tracks, evenFolder)
	requireNames(t, "decisions", f.joins(t))
}

// entryOfFile returns the entry of the file at path.
func (f *fixture) entryOfFile(t *testing.T, path string) uuid.UUID {
	t.Helper()

	var id uuid.UUID
	if err := f.pool.QueryRow(t.Context(), `SELECT entry_id FROM files WHERE path = $1`, path).Scan(&id); err != nil {
		t.Fatalf("looking the entry of %q up: %v", path, err)
	}

	return id
}

// The page of the entry and the list of decisions say that nobody made the join.
func TestAnAutomaticJoinIsShownAsOne(t *testing.T) {
	t.Parallel()

	f, _, _ := joinedPair(t)

	shown, err := library.NewEntries(store.NewDB(f.pool)).Entry(t.Context(), f.owner, f.entryOfFile(t, evenBook))
	if err != nil {
		t.Fatal(err)
	}

	var places []library.EntryPlace
	for _, folder := range shown.Folders {
		places = append(places, folder.Places...)
	}

	want := []library.EntryPlace{
		{Path: evenFolder, Decision: evenFolder, Automatic: true},
		{Path: evenFolder + "/CD", Decision: evenFolder, Automatic: true},
		{Path: evenFolder, MakesEntry: true},
	}
	if !slices.Equal(places, want) {
		t.Errorf("places = %+v, want %+v", places, want)
	}

	page, err := f.placements().List(t.Context(), f.owner, false, "", 10)
	if err != nil || len(page.Placements) != 1 || !page.Placements[0].Automatic {
		t.Errorf("List() = %+v, %v, want one automatic decision", page, err)
	}
}

// An automatic join lasts while the book that took the other has something of its own, so that the two are one again
// when that comes back.
func TestABookThatTookAnotherGoesAndComesBack(t *testing.T) {
	t.Parallel()

	const (
		folder   = "Books/Cy Placeholder - Scales"
		track    = folder + "/CD/a.mp3"
		one      = "Cy Placeholder|Scales|" + track + ", Scales/Scales.pdf"
		apart    = "Cy Placeholder|Scales|" + track
		withBook = "Example, Ann, Bob Sample|Chords|Chords/Chords.epub, Chords/Chords.pdf"
	)

	readAll := func(t *testing.T, f *fixture) {
		t.Helper()

		for _, one := range f.list(t) {
			f.readAny(t, one.ID)
		}
	}

	untagged := scales()
	untagged.Tags = []string{"Kitchen"}

	for name, way := range map[string]struct {
		leave, back func(t *testing.T, f *fixture, calibre uuid.UUID)
		others      []string // the entries beside it meanwhile
	}{
		"its library is disconnected and connected again": {
			leave: func(t *testing.T, f *fixture, calibre uuid.UUID) {
				t.Helper()

				if err := f.libraries.Disconnect(t.Context(), f.admin, calibre, adminClient()); err != nil {
					t.Fatal(err)
				}
			},
			back: func(t *testing.T, f *fixture, _ uuid.UUID) {
				t.Helper()

				if _, err := f.tryConnectTagged(f.path("Ada"), guitar); err != nil {
					t.Fatal(err)
				}

				<-f.enqueued
			},
		},
		"its tag is taken and given again": {
			leave:  func(t *testing.T, f *fixture, _ uuid.UUID) { t.Helper(); f.calibre(t, chords(), untagged) },
			back:   func(t *testing.T, f *fixture, _ uuid.UUID) { t.Helper(); f.calibre(t, chords(), scales()) },
			others: []string{withBook},
		},
		"it is deleted in Calibre and added again": {
			leave:  func(t *testing.T, f *fixture, _ uuid.UUID) { t.Helper(); f.calibre(t, chords()) },
			back:   func(t *testing.T, f *fixture, _ uuid.UUID) { t.Helper(); f.calibre(t, chords(), scales()) },
			others: []string{withBook, "Cy Placeholder|Scales|Scales/Scales.pdf?"},
		},
		"its library is shared and private again": {
			leave: func(t *testing.T, f *fixture, calibre uuid.UUID) {
				t.Helper()
				f.share(t, calibre)
				<-f.enqueued
			},
			back: func(t *testing.T, f *fixture, calibre uuid.UUID) {
				t.Helper()

				if err := f.setAudience(calibre, f.admin, false); err != nil {
					t.Fatal(err)
				}

				<-f.enqueued
			},
			others: []string{withBook, "Cy Placeholder|Scales|Scales/Scales.pdf"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			setUp := func() (*fixture, uuid.UUID) {
				f, calibre := calibreOf(t, chords(), scales())
				f.put(t, "Bob", track)
				f.connectRead(t, "Bob")
				f.requireEntriesNow(t, "when joined", one, withBook)

				return f, calibre
			}

			f, calibre := setUp()
			way.leave(t, f, calibre)
			readAll(t, f)
			f.requireEntriesNow(t, "without it", append([]string{apart}, way.others...)...)
			requireNames(t, "decisions without it", f.joins(t))
			way.back(t, f, calibre)
			readAll(t, f)
			readAll(t, f)
			f.requireEntriesNow(t, "when it is back", one, withBook)

			for _, own := range []string{`own_description = 'Mine'`, `paper = true`} {
				f, calibre := setUp()
				f.exec(t, `UPDATE entries SET `+own+` WHERE calibre_uuid = 'u-scales'`)
				way.leave(t, f, calibre)
				readAll(t, f)
				requireNames(t, "decisions without a book with "+own, f.joins(t), folder+" entry*")
				requireNames(t, "entries that keep "+own,
					f.rows(t, `SELECT title FROM entries WHERE own_description = 'Mine' OR paper`), "Scales")
			}
		})
	}

	t.Run("its file moves to another library", func(t *testing.T) {
		t.Parallel()

		f, book, tracks := joinedPair(t)
		f.put(t, "Ada", "Tracks/other.mp3")
		f.move(t, "../Ada/"+evenBook, "../Ada/Tracks/_a.epub")
		f.readAny(t, book)

		f.requireEntriesNow(t, "without the file", "Ann Example|Chords|"+evenBook+"?", "Ann Example|Chords|"+evenTrack,
			"|other|Tracks/other.mp3")

		f.put(t, "Cy", evenBook)
		f.connectRead(t, "Cy")
		f.readAny(t, tracks)
		f.requireEntriesNow(t, "with the file elsewhere", "Ann Example|Chords|"+evenBook+"?", evenJoined,
			"|other|Tracks/other.mp3")
	})

	t.Run("a file of its own that is there keeps it", func(t *testing.T) {
		t.Parallel()

		f, book, _ := joinedPair(t)
		f.put(t, "Ada", evenFolder+"/list.txt")
		f.readAny(t, book)
		f.move(t, "../Ada/"+evenBook, "../Ada/_a.epub")
		f.readAny(t, book)
		requireNames(t, "decisions", f.joins(t), evenFolder+" entry*")
	})

	t.Run("a new book that is taken back", func(t *testing.T) {
		t.Parallel()

		f, tracks := companions(t)
		f.put(t, "Ada", "Old/Ann Example - Chords/a.epub")
		book := f.connectRead(t, "Ada")
		f.decide(t, book, "Old/Ann Example - Chords", library.ChoiceBook)
		f.readAny(t, tracks)
		f.requireEntriesNow(t, "when joined", "Ann Example|Chords|"+evenTrack+", Old/Ann Example - Chords/a.epub")

		f.undo(t, book, "Old/Ann Example - Chords")
		f.readAny(t, tracks)
		f.requireEntriesNow(t, "after that", "Ann Example|Chords|"+evenTrack)
		requireNames(t, "decisions", f.joins(t))
		requireNames(t, "entries that are left", f.rows(t, `SELECT title FROM entries`), "Chords")
	})
}

// Of three equal books the best takes both others, also when one of these had taken the other before.
func TestEqualBooksOfThreeLibrariesBecomeOneInAnyOrder(t *testing.T) {
	t.Parallel()

	const (
		pdf      = evenFolder + "/a.pdf"
		all      = "Ann Example|Chords|" + evenTrack + ", " + evenBook + ", " + pdf
		pdfTook  = "Ann Example|Chords|" + evenTrack + ", " + pdf
		bookOnly = "Ann Example|Chords|" + evenBook
	)

	// Nothing changes any more in two rounds of readings.
	requireSettled := func(t *testing.T, f *fixture) {
		t.Helper()

		before := f.versions(t)

		for range 2 {
			for _, one := range f.list(t) {
				f.readAny(t, one.ID)
			}
		}

		requireNames(t, "files and entries after two more rounds", f.versions(t), before...)
	}

	three := func(t *testing.T) *fixture {
		t.Helper()

		f := newFixture(t, "Ada", "Bob", "Cy")
		f.owner = f.admin
		f.put(t, "Ada", evenBook)
		f.put(t, "Bob", evenTrack, "Extra/b.mp3")
		f.put(t, "Cy", pdf)

		return f
	}

	for _, order := range [][]string{
		{"Ada", "Bob", "Cy"},
		{"Ada", "Cy", "Bob"},
		{"Bob", "Ada", "Cy"},
		{"Bob", "Cy", "Ada"},
		{"Cy", "Ada", "Bob"},
		{"Cy", "Bob", "Ada"},
	} {
		t.Run(strings.Join(order, ", "), func(t *testing.T) {
			t.Parallel()

			f := three(t)
			for _, folder := range order {
				f.connectRead(t, folder)
			}

			f.requireEntriesNow(t, "after the readings", all)
			requireNames(t, "decisions", f.joins(t), evenFolder+" entry*", evenFolder+" entry*")
			requireSettled(t, f)
		})
	}

	t.Run("a folder that was renamed goes along", func(t *testing.T) {
		t.Parallel()

		f := three(t)
		tracks := f.connectRead(t, "Bob")
		f.connectRead(t, "Cy")
		f.move(t, "../Bob/"+evenFolder, "../Bob/Books/Nobody - Other")
		f.readAny(t, tracks)
		f.connectRead(t, "Ada")

		f.requireEntriesNow(t, "after the readings",
			"Ann Example|Chords|"+evenBook+", "+pdf+", Books/Nobody - Other/CD/1.mp3")
		requireSettled(t, f)
	})

	for name, mark := range map[string]string{
		"a correction": `own_description = 'Mine'`,
		"a paper copy": `paper = true`,
	} {
		t.Run(name+" keeps what was joined", func(t *testing.T) {
			t.Parallel()

			f := three(t)
			f.connectRead(t, "Bob")
			f.connectRead(t, "Cy")
			f.exec(t, `UPDATE entries SET `+mark+` WHERE id = $1`, f.entryOfFile(t, pdf))
			f.connectRead(t, "Ada")

			f.requireEntriesNow(t, "after the readings", pdfTook, bookOnly)
			requireSettled(t, f)
		})
	}

	t.Run("what a user joined keeps it", func(t *testing.T) {
		t.Parallel()

		f := three(t)
		tracks := f.connectRead(t, "Bob")
		f.connectRead(t, "Cy")
		f.decide(t, tracks, "Extra", library.ChoiceEntry, f.entryOfFile(t, pdf))
		f.connectRead(t, "Ada")

		f.requireEntriesNow(t, "after the readings", pdfTook+", Extra/b.mp3", bookOnly)
		requireSettled(t, f)
	})

	t.Run("the best goes and comes back", func(t *testing.T) {
		t.Parallel()

		f := three(t)
		book := f.connectRead(t, "Ada")
		tracks := f.connectRead(t, "Bob")
		f.connectRead(t, "Cy")
		f.requireEntriesNow(t, "when joined", all)

		if err := f.libraries.Disconnect(t.Context(), f.admin, book, adminClient()); err != nil {
			t.Fatal(err)
		}

		f.readAny(t, tracks)
		f.requireEntriesNow(t, "without it", pdfTook)

		f.connectRead(t, "Ada")
		f.requireEntriesNow(t, "when it is back", all)
		requireSettled(t, f)
	})
}

// Two readings that end at the same moment make one join, and none of them fails.
func TestTwoReadingsJoinEqualBooksOnce(t *testing.T) {
	t.Parallel()

	for range 5 {
		f, book, tracks := joinedPair(t)
		f.undo(t, tracks, evenFolder)
		f.undo(t, tracks, evenFolder)

		var both sync.WaitGroup
		for _, id := range []uuid.UUID{book, tracks} {
			both.Go(func() { f.readAny(t, id) })
		}
		both.Wait()

		f.requireEntriesNow(t, "after both readings", evenJoined)
		requireNames(t, "decisions", f.joins(t), evenFolder+" entry*")
	}
}

// What others see and find of a join is what they see of the libraries.
func TestAnAutomaticJoinShowsNobodyMore(t *testing.T) {
	t.Parallel()

	f, book, tracks := joinedPair(t)
	other := *f
	other.owner = f.newUser(t)

	other.requireNothingFound(t, "Chords", "Ann", "1.mp3", "a.epub")

	// Two shared libraries join, too, and only their own files.
	f.share(t, book)
	f.readAny(t, tracks)
	f.requireEntriesNow(
		t,
		"when only the e-book is shared",
		"Ann Example|Chords|"+evenBook,
		"Ann Example|Chords|"+evenTrack,
	)

	if got := other.found(t, "Chords"); len(got) != 1 || strings.Contains(got[0], "mp3") {
		t.Errorf("another user finds %q, want the shared e-book alone", got)
	}

	other.requireNothingFound(t, "1.mp3")

	f.share(t, tracks)
	f.readAny(t, book)
	f.requireEntriesNow(t, "when both are shared", evenJoined)

	if got := other.found(t, "1.mp3"); len(got) != 1 {
		t.Errorf("another user finds %q for the track, want the shared book", got)
	}

	// Once the e-book is private again, others keep the tracks under a name of their own.
	if err := f.setAudience(book, f.admin, false); err != nil {
		t.Fatal(err)
	}

	other.requireNothingFound(t, "a.epub")
	f.readAny(t, tracks)
	f.requireEntriesNow(t, "when the e-book is private again",
		"Ann Example|Chords|"+evenBook, "Ann Example|Chords|"+evenTrack)
	other.requireNothingFound(t, "a.epub")
}

// The content of a file names a book before it is compared.
func TestBooksAreComparedByWhatTheirFilesSay(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada", "Bob")
	f.write(t, "Books/Somebody - Something/a.epub", testutil.EPUB(t, said("Said")))
	f.put(t, "Bob", "Books/Said Author - Said/1.mp3", "Books/Somebody - Something/2.mp3")
	f.connectRead(t, "Bob")
	f.connectRead(t, "Ada")

	requireNames(t, "decisions", f.joins(t), "Books/Said Author - Said entry*")
}
