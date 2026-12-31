package library_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// The tests in this file prove that files and folders that were renamed or moved keep their entries, corrections and
// joins, and so does a file that changed in its place (003/FR-008), and that decisions go with their folders
// (003/FR-016).

// shelved returns a fixture whose library was read with these files. Each has a size of its own, so that a reading
// sees every exchange of names, however fast the files were written.
func shelved(t *testing.T, files ...string) (*fixture, uuid.UUID) {
	t.Helper()

	f := newFixture(t, "Ada")
	for i, file := range files {
		f.write(t, file, strings.Repeat("x", i+1))
	}

	id := f.connect(t, f.path("Ada")).ID
	f.read(t, id, "ready")

	return f, id
}

// tidy moves files or folders, each from the first path to the second, through names that nobody has.
func (f *fixture) tidy(t *testing.T, fromTo ...string) {
	t.Helper()

	for i := 0; i < len(fromTo); i += 2 {
		f.move(t, fromTo[i], "_moving "+fromTo[i][strings.LastIndexByte(fromTo[i], '/')+1:]+strings.Repeat("'", i))
	}

	for i := 0; i < len(fromTo); i += 2 {
		mkdir(t, filepath.Dir(f.file(fromTo[i+1])))
		f.move(t, "_moving "+fromTo[i][strings.LastIndexByte(fromTo[i], '/')+1:]+strings.Repeat("'", i), fromTo[i+1])
	}
}

func (f *fixture) remove(t *testing.T, name string) {
	t.Helper()

	if err := os.Remove(f.file(name)); err != nil {
		t.Fatalf("removing a file: %v", err)
	}
}

// correct gives the entry with this title the title "My" and that.
func (f *fixture) correct(t *testing.T, titles ...string) {
	t.Helper()

	for _, title := range titles {
		_, err := library.NewEntries(store.NewDB(f.pool)).
			Change(t.Context(), f.owner, false, f.entryID(t, title), library.EntryChange{Title: new("My " + title)})
		if err != nil {
			t.Fatalf("correcting %q: %v", title, err)
		}
	}
}

// requireShelf requires these entries after a reading and after one more, each as "kind|person|title|correction|files",
// without those that are set aside.
func (f *fixture) requireShelf(t *testing.T, id uuid.UUID, want ...string) {
	t.Helper()

	slices.Sort(want)

	for _, when := range []string{"after a reading", "after another reading"} {
		f.read(t, id, "ready")

		got := f.rows(
			t,
			`SELECT concat_ws('|', kind, person, title, coalesce(own_title, ''), (SELECT string_agg(path, ', '
			ORDER BY path COLLATE "C") FROM files WHERE entry_id = entries.id)) FROM entries
			WHERE id NOT IN (SELECT id FROM entries_set_aside)`,
		)
		slices.Sort(got)
		requireNames(t, "entries "+when, got, want...)
	}
}

// ids returns the files, each with its ID and that of its entry, by the content that it had when it was stored.
func (f *fixture) ids(t *testing.T) []string {
	t.Helper()

	return f.rows(t, `SELECT concat_ws(' ', encode(identity, 'hex'), id, entry_id) FROM files`)
}

func TestARenamedFileKeepsItsRowAndItsEntry(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Songs/Ada/Blues.gp", "Tracks/a.mp3")
	f.correct(t, "Blues")
	f.exec(t, `UPDATE files SET tuning = 'of before'`)
	before := f.ids(t)

	f.tidy(t, "Songs/Ada/Blues.gp", "Songs/Bob/Slow Blues.gp", "Tracks/a.mp3", "Exercises/New/b.mp3")
	f.requireShelf(t, id, "tab|Bob|Slow Blues|My Blues|Songs/Bob/Slow Blues.gp", "track||b||Exercises/New/b.mp3")

	requireNames(t, "files and their entries", f.ids(t), before...)
	requireNames(t, "missing", f.missing(t))
	requireNames(t, "facts", f.rows(t, `SELECT DISTINCT tuning FROM files`), "of before")

	log := f.logged("library read")[1]
	for key, want := range map[string]any{"renamed": 2.0, "new": 0.0, "changed": 0.0, "missing": 0.0, "files": 2.0} {
		if log[key] != want {
			t.Errorf("log %s = %v, want %v", key, log[key], want)
		}
	}

	for _, name := range []string{"Ada", "Bob", "Blues", ".mp3"} {
		if f.capture.Contains(name) {
			t.Errorf("the log holds %q:\n%s", name, f.capture.String())
		}
	}
}

// What a file says about itself is not lost with its old name, and is read when nothing could read it under that one.
func TestARenamedFileIsNamedByWhatItSays(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.write(t, songFile, gp(t, "Said", "Said Artist"))
	f.write(t, "Songs/Ada/no ending", gp(t, "Said Late", ""))
	f.read(t, id, "ready")

	f.tidy(t, songFile, "Songs/Ada/x.gp", "Songs/Ada/no ending", "Songs/Ada/ending.gp")
	f.read(t, id, "ready")
	requireNames(
		t,
		"entries",
		f.named(t),
		"book|Grace Example|Chords|t",
		"tab|Ada|Said Late|t",
		"tab|Said Artist|Said|f",
	)
}

func TestARenamedBookKeepsAllThatBelongsToIt(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Scales/Scales.pdf", "Books/Scales/CD/1.mp3", "Disc/2.mp3", "Books/Plain/Plain.pdf",
		"Books/Said/Said.pdf", "Books/Alone.pdf")
	f.decide(t, id, "Disc", library.ChoiceEntry, f.entryID(t, "Scales"))
	f.exec(t, `UPDATE files SET title = 'From the file' WHERE path = 'Books/Said/Said.pdf'`)
	before := f.corrected(t, "Scales")
	files := f.ids(t)

	f.tidy(t, "Books/Scales", "Books/Ann Example - Big Scales", "Books/Plain", "Courses/Bob - Plainer",
		"Books/Said", "Books/Other", "Books/Alone.pdf", "Books/Not alone/Alone.pdf")
	f.requireShelf(t, id,
		"book|Ann Example|Big Scales|Mine|Books/Ann Example - Big Scales/CD/1.mp3, "+
			"Books/Ann Example - Big Scales/Scales.pdf, Disc/2.mp3",
		"course|Bob|Plainer||Courses/Bob - Plainer/Plain.pdf", "book||From the file||Books/Other/Said.pdf",
		"book||Not alone||Books/Not alone/Alone.pdf")

	requireNames(t, "files and their entries", f.ids(t), files...)

	after := f.shown(t, before.ID)
	if after.Title != "Mine" || after.Person != "Joe Sample" || after.Description != "Words" || !after.OwnPaper {
		t.Errorf("the renamed book = %+v, want its corrections and its paper copy", after)
	}
}

// One that is set aside gets the new name, too, and has it when it comes back.
func TestABookThatIsLeftOutIsRenamed(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Scales/Scales.pdf", "Tracks/1.mp3")
	f.correct(t, "Scales")
	f.decide(t, id, "Books/Scales", library.ChoiceLeftOut)
	f.tidy(t, "Books/Scales", "Books/Big Scales")

	f.requireShelf(t, id, "track||1||Tracks/1.mp3")
	requireNames(t, "decisions", f.decisions(t), "Books/Big Scales: left_out")

	f.undo(t, id, "Books/Big Scales")
	f.requireShelf(t, id, "track||1||Tracks/1.mp3", "book||Big Scales|My Scales|Books/Big Scales/Scales.pdf")
}

// A file that comes into the folder together with its new name is filed by the decision, too.
func TestADecisionFollowsItsFolder(t *testing.T) {
	t.Parallel()

	const book = "book||Scales||Books/Scales/Scales.pdf"

	for name, tc := range map[string]struct {
		decide    [][2]string
		move      []string
		entries   []string
		decisions []string
	}{
		"joined": {
			[][2]string{{"Old", library.ChoiceEntry}},
			[]string{"Old", "New"},
			[]string{"book||Scales||Books/Scales/Scales.pdf, New/CD/2.mp3, New/a.mp3, New/late.mp3"},
			[]string{"New: entry Scales"},
		},
		"a new book, named anew": {
			[][2]string{{"Old", library.ChoiceBook}},
			[]string{"Old", "Ann Example - New"},
			[]string{book, "book|Ann Example|New||Ann Example - New/CD/2.mp3, Ann Example - New/a.mp3, Ann Example - New/late.mp3"},
			[]string{"Ann Example - New: book New"},
		},
		"single": {
			[][2]string{{"Old", library.ChoiceSingle}},
			[]string{"Old", "New"},
			[]string{book, "track||2||New/CD/2.mp3", "track||a||New/a.mp3", "track||late||New/late.mp3"},
			[]string{"New: single"},
		},
		"songs by artist": {
			[][2]string{{"Old", library.ChoiceSongs}},
			[]string{"Old", "New"},
			[]string{book, "track|CD|2||New/CD/2.mp3", "track||a||New/a.mp3", "track||late||New/late.mp3"},
			[]string{"New: songs"},
		},
		"one song": {
			[][2]string{{"Old", library.ChoiceSong}},
			[]string{"Old", "New"},
			[]string{book, "track||New||New/CD/2.mp3", "track||New||New/a.mp3", "track||New||New/late.mp3"},
			[]string{"New: song"},
		},
		"left out": {
			[][2]string{{"Old", library.ChoiceLeftOut}},
			[]string{"Old", "Tracks/New"},
			[]string{book},
			[]string{"Tracks/New: left_out"},
		},
		"nested": {
			[][2]string{{"Old", library.ChoiceCourse}, {"Old/CD", library.ChoiceEntry}, {"Old/CD/2.mp3", library.ChoiceLeftOut}},
			[]string{"Old", "New"},
			[]string{book, "course||New||New/a.mp3, New/late.mp3"},
			[]string{"New: course New", "New/CD: entry Scales", "New/CD/2.mp3: left_out"},
		},
		"only the inner one": {
			[][2]string{{"Old", library.ChoiceBook}, {"Old/CD", library.ChoiceLeftOut}},
			[]string{"Old/CD", "Old/Disc"},
			[]string{book, "book||Old||Old/a.mp3"},
			[]string{"Old: book Old", "Old/Disc: left_out"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, "Books/Scales/Scales.pdf", "Old/a.mp3", "Old/CD/2.mp3", "Old/b.mp3")

			// A file that was gone long before does not hold the decision back.
			f.remove(t, "Old/b.mp3")
			f.read(t, id, "ready")

			for _, decision := range tc.decide {
				f.decide(t, id, decision[0], decision[1], f.entryID(t, "Scales"))
			}

			f.tidy(t, tc.move...)
			f.write(t, tc.move[1]+"/late.mp3", strings.Repeat("late", 10))
			f.requireShelf(t, id, tc.entries...)
			requireNames(t, "decisions", f.decisions(t), tc.decisions...)
			requireNames(t, "waiting", f.waiting(t))
		})
	}
}

func TestADecisionFollowsItsFile(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Tracks/a.mp3", "Tracks/b.mp3", "Tracks/c.mp3")
	f.decide(t, id, "Tracks/a.mp3", library.ChoiceLeftOut)
	f.decide(t, id, "Tracks/b.mp3", library.ChoiceBook)

	f.tidy(t, "Tracks/a.mp3", "Tracks/b.mp3", "Tracks/b.mp3", "Tracks/a.mp3")
	f.requireShelf(t, id, "book||a||Tracks/a.mp3", "track||c||Tracks/c.mp3")
	requireNames(t, "decisions after a swap", f.decisions(t), "Tracks/a.mp3: book a", "Tracks/b.mp3: left_out")

	// A decision about a file that is gone is not about the one that gets its name.
	f.remove(t, "Tracks/b.mp3")
	f.tidy(t, "Tracks/c.mp3", "Tracks/b.mp3")
	f.requireShelf(t, id, "book||a||Tracks/a.mp3", "track||b||Tracks/b.mp3")
	requireNames(t, "decisions after the file is gone", f.decisions(t), "Tracks/a.mp3: book a")
}

// It stays when its folder was not renamed: its files went two ways, into a folder with files of its own, to the top,
// or
// into one that has a decision.
func TestADecisionStaysWithoutARenamedFolder(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		move, entries, decisions []string
	}{
		"split in two": {
			[]string{"Old/1.mp3", "Tracks/One/1.mp3", "Old/2.mp3", "Tracks/Two/2.mp3"},
			[]string{"track||t||Tracks/Here/t.mp3", "book||Old||Tracks/One/1.mp3, Tracks/Two/2.mp3"},
			[]string{"Mine: left_out", "Old: book Old"},
		},
		"one stays": {
			[]string{"Old/1.mp3", "Tracks/New/1.mp3"},
			[]string{"track||t||Tracks/Here/t.mp3", "book||Old||Old/2.mp3, Tracks/New/1.mp3"},
			[]string{"Mine: left_out", "Old: book Old"},
		},
		"into a folder with others": {
			[]string{"Old/1.mp3", "Tracks/Here/1.mp3", "Old/2.mp3", "Tracks/Here/2.mp3"},
			[]string{"track||t||Tracks/Here/t.mp3", "book||Old||Tracks/Here/1.mp3, Tracks/Here/2.mp3"},
			[]string{"Mine: left_out", "Old: book Old"},
		},
		"to the top": {
			[]string{"Old/1.mp3", "1.mp3", "Old/2.mp3", "2.mp3"},
			[]string{"track||t||Tracks/Here/t.mp3", "book||Old||1.mp3, 2.mp3"},
			[]string{"Mine: left_out", "Old: book Old"},
		},
		"into a folder with a decision": {
			[]string{"Mine/m.mp3", "_gone.mp3", "Old/1.mp3", "Mine/1.mp3", "Old/2.mp3", "Mine/2.mp3"},
			[]string{"track||t||Tracks/Here/t.mp3"},
			[]string{"Mine: left_out", "Old: book Old"}, // The book is set aside.
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, "Old/1.mp3", "Old/2.mp3", "Tracks/Here/t.mp3", "Mine/m.mp3")
			f.decide(t, id, "Old", library.ChoiceBook)
			f.decide(t, id, "Mine", library.ChoiceLeftOut)
			f.tidy(t, tc.move...)
			f.requireShelf(t, id, tc.entries...)

			requireNames(t, "decisions", f.decisions(t), tc.decisions...)
		})
	}
}

// The first reading after the move can have missed the files, as while they are copied.
func TestWhatWasMissingIsFoundUnderAnotherName(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Scales/Scales.pdf", "Books/Scales/CD/1.mp3", "Old/2.mp3", "Tracks/a.mp3")
	f.decide(t, id, "Old", library.ChoiceLeftOut)
	f.correct(t, "Scales", "a")
	before := f.ids(t)

	f.move(t, "Books/Scales", "_book")
	f.move(t, "Old", "_old")
	f.move(t, "Tracks/a.mp3", "_a.mp3")
	f.write(t, "Tracks/b.mp3", strings.Repeat("b", 20)) // not an empty folder
	f.read(t, id, "ready")
	requireNames(t, "missing", f.missing(t),
		"Books/Scales/CD/1.mp3", "Books/Scales/Scales.pdf", "Old/2.mp3", "Tracks/a.mp3")

	f.remove(t, "Tracks/b.mp3")
	f.exec(t, `DELETE FROM files WHERE path = 'Tracks/b.mp3'`)
	f.move(t, "_book", "Books/New")
	f.move(t, "_old", "New")
	f.move(t, "_a.mp3", "Tracks/c.mp3")
	f.requireShelf(t, id, "book||New|My Scales|Books/New/CD/1.mp3, Books/New/Scales.pdf", "track||c|My a|Tracks/c.mp3")
	requireNames(t, "files and their entries", f.ids(t), before...)
	requireNames(t, "missing", f.missing(t))
	requireNames(t, "decisions", f.decisions(t), "New: left_out")
}

// 003/FR-012: the layout has a file in the folder of a book as part of it. It gives way to what a user wrote.
func TestATrackThatMovesIntoTheFolderOfABook(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Chords/Chords.pdf", "Tracks/plain.mp3", "Tracks/mine.mp3", "Books/Pack/1.mp3",
		"Books/Pack/2.mp3")
	f.correct(t, "mine")
	f.tidy(t, "Tracks/plain.mp3", "Books/Chords/CD/plain.mp3", "Tracks/mine.mp3", "Books/Chords/CD/mine.mp3",
		"Books/Pack", "Books/Chords/A pack")

	book := "book||Chords||Books/Chords/A pack/1.mp3, Books/Chords/A pack/2.mp3, "
	kept := "track||mine|My mine|Books/Chords/CD/mine.mp3"
	f.requireShelf(t, id, book+"Books/Chords/CD/plain.mp3, Books/Chords/Chords.pdf", kept)

	// Neither a later file of the book nor what the track says makes one of the other.
	f.write(t, "Books/Chords/A cover.jpg", strings.Repeat("late", 10))
	f.write(t, "Books/Chords/CD/mine.mp3", strings.Repeat("changed", 10))
	f.requireShelf(t, id, strings.Replace(book, "||Books", "||Books/Chords/A cover.jpg, Books", 1)+
		"Books/Chords/CD/plain.mp3, Books/Chords/Chords.pdf", kept)
}

// An entry with a paper copy or with a file elsewhere is not given up for the folder that one of its files moved to.
func TestAnEntryWithMoreThanTheMovedFileKeepsIt(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Chords/Chords.pdf", "Books/Two/1.mp3", "Books/Two/2.mp3", "Books/Paper/p.jpg")
	f.exec(t, `UPDATE entries SET paper = true WHERE title = 'Paper'`)
	f.tidy(t, "Books/Two/1.mp3", "Books/Chords/1.mp3", "Books/Paper/p.jpg", "Books/Chords/p.jpg")
	f.requireShelf(t, id, "book||Chords||Books/Chords/Chords.pdf", "book||Paper||Books/Chords/p.jpg",
		"book||Two||Books/Chords/1.mp3, Books/Two/2.mp3")
}

func TestAFileThatChangedInItsPlaceKeepsItsEntry(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Tracks/a.mp3", "Tracks/b.mp3")
	f.correct(t, "a")
	line := `SELECT concat_ws(' ', path, id, entry_id) FROM files`
	before := f.rows(t, line)

	f.write(t, "Tracks/a.mp3", mp3("Said", "Said Artist"))
	f.requireShelf(t, id, "track|Said Artist|Said|My a|Tracks/a.mp3", "track||b||Tracks/b.mp3")
	requireNames(t, "files and their entries", f.rows(t, line), before...)
}

func TestTwoFilesOfOneContentAreNotTakenForEachOther(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	f.write(t, "Tracks/a.mp3", "same")
	f.write(t, "Tracks/b.mp3", "same")
	id := f.connect(t, f.path("Ada")).ID
	f.read(t, id, "ready")

	f.tidy(t, "Tracks/a.mp3", "Tracks/c.mp3", "Tracks/b.mp3", "Tracks/d.mp3")
	f.requireShelf(t, id, "track||a||Tracks/a.mp3", "track||b||Tracks/b.mp3", "track||c||Tracks/c.mp3",
		"track||d||Tracks/d.mp3")
	requireNames(t, "missing", f.missing(t), "Tracks/a.mp3", "Tracks/b.mp3")
}

func TestNamesThatFilesTakeFromEachOther(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		remove        string
		move, entries []string
	}{
		"a swap": {
			"",
			[]string{"Tracks/01.mp3", "Tracks/02.mp3", "Tracks/02.mp3", "Tracks/01.mp3"},
			[]string{"track||02|My 01|Tracks/02.mp3", "track||01|My 02|Tracks/01.mp3", "track||03|My 03|Tracks/03.mp3"},
		},
		"a chain to a free name": {
			"",
			[]string{"Tracks/03.mp3", "Tracks/04.mp3", "Tracks/02.mp3", "Tracks/03.mp3", "Tracks/01.mp3", "Tracks/02.mp3"},
			[]string{"track||02|My 01|Tracks/02.mp3", "track||03|My 02|Tracks/03.mp3", "track||04|My 03|Tracks/04.mp3"},
		},
		// The first one is gone, and its name with it.
		"a chain to the name of a deleted file": {
			"Tracks/01.mp3",
			[]string{"Tracks/02.mp3", "Tracks/01.mp3", "Tracks/03.mp3", "Tracks/02.mp3"},
			[]string{"track||01|My 02|Tracks/01.mp3", "track||02|My 03|Tracks/02.mp3"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, "Tracks/01.mp3", "Tracks/02.mp3", "Tracks/03.mp3")
			f.correct(t, "01", "02", "03")
			before := f.ids(t)

			if tc.remove != "" {
				f.remove(t, tc.remove)
			}

			f.tidy(t, tc.move...)
			f.requireShelf(t, id, tc.entries...)
			requireNames(t, "missing", f.missing(t))

			for _, file := range f.ids(t) {
				if !slices.Contains(before, file) {
					t.Errorf("%s is not as before", file)
				}
			}
		})
	}
}

// A decision counts before the entry that a file had, which is kept for it and comes back.
func TestAFileThatMovesIntoADecidedFolderAndOutAgain(t *testing.T) {
	t.Parallel()

	const (
		book   = "book||Scales||Books/Scales/Scales.pdf"
		joined = "book||Scales||Books/Scales/Scales.pdf, Old/a.mp3, Old/b.mp3"
		made   = "book||Old||Old/a.mp3, Old/b.mp3"
	)

	for name, tc := range map[string]struct {
		choice  string
		inside  []string
		waiting string // what becomes of a file without an entry when it leaves the folder for one of the layout
	}{
		"left out": {library.ChoiceLeftOut, []string{book}, "track||b||Tracks/b.mp3"},
		"joined":   {library.ChoiceEntry, []string{joined}, ""},
		"new":      {library.ChoiceBook, []string{book, made}, ""},
		"single":   {library.ChoiceSingle, []string{book, "track||a|My a|Old/a.mp3", "track||b||Old/b.mp3"}, "track||b||Tracks/b.mp3"},
		"songs":    {library.ChoiceSongs, []string{book, "track||a|My a|Old/a.mp3", "track||b||Old/b.mp3"}, "track||b||Tracks/b.mp3"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, "Books/Scales/Scales.pdf", "Tracks/a.mp3", "Old/b.mp3")
			f.correct(t, "a")
			f.decide(t, id, "Old", tc.choice, f.entryID(t, "Scales"))
			before := f.entryID(t, "a")

			f.tidy(t, "Tracks/a.mp3", "Old/a.mp3")
			f.requireShelf(t, id, tc.inside...)

			// The first has an entry to go back to, the second one has none.
			f.write(t, "Old/c.txt", strings.Repeat("late", 10))
			f.tidy(t, "Old/a.mp3", "Tracks/new.mp3")
			f.read(t, id, "ready")

			if after := f.entryID(t, "new"); after != before {
				t.Errorf("the track has the entry %v, want %v", after, before)
			}

			requireNames(t, "corrections", f.rows(t, `SELECT own_title FROM entries WHERE own_title <> ''`), "My a")

			f.tidy(t, "Old/b.mp3", "Tracks/b.mp3")
			f.read(t, id, "ready")
			f.read(t, id, "ready")

			got := f.rows(t, `SELECT concat_ws('|', kind, person, title, coalesce(own_title, ''), 'Tracks/b.mp3')
				FROM entries WHERE id = (SELECT entry_id FROM files WHERE path = 'Tracks/b.mp3')`)

			want := tc.waiting
			switch tc.choice {
			case library.ChoiceEntry:
				want = "book||Scales||Tracks/b.mp3"
			case library.ChoiceBook:
				want = "book||Old||Tracks/b.mp3"
			}

			requireNames(t, "the file without an entry to go back to", got, want)
		})
	}
}

// The entry of a file that is left out has no file, and stays all the same while that file is gone or moves.
func TestAnEntryIsKeptWhileItsFileMoves(t *testing.T) {
	t.Parallel()

	for name, missed := range map[string]bool{"in one reading": false, "after a reading that missed it": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, "Tracks/a.mp3", "Tracks/b.mp3", "Exercises/c.mp3")
			f.correct(t, "a")
			before := f.entryID(t, "a")
			f.decide(t, id, "Tracks", library.ChoiceLeftOut)

			if missed {
				f.move(t, "Tracks/a.mp3", "_a.mp3")
				f.read(t, id, "ready")
				f.move(t, "_a.mp3", "Tracks/a.mp3")
			}

			f.tidy(t, "Tracks/a.mp3", "Exercises/a.mp3")
			f.requireShelf(t, id, "track||a|My a|Exercises/a.mp3", "track||c||Exercises/c.mp3")

			if after := f.entryID(t, "a"); after != before {
				t.Errorf("the track has the entry %v, want %v", after, before)
			}
		})
	}
}

// 003/FR-016: a decision that is offered with an entry moves nothing of another one.
func TestAFolderWithFilesOfAnotherEntryIsNotOffered(t *testing.T) {
	t.Parallel()

	f, id := shelved(
		t,
		"Books/Chords/Chords.pdf",
		"Books/Chords/CD/1.mp3",
		"Books/Chords/More/2.mp3",
		"Tracks/mine.mp3",
	)
	f.correct(t, "mine")
	f.tidy(t, "Tracks/mine.mp3", "Books/Chords/CD/mine.mp3")
	f.read(t, id, "ready")

	requireNames(t, "what can be sorted of the track", placesOf(f.shown(t, f.entryID(t, "mine"))),
		"Books/Chords/CD/mine.mp3|track|false")
	requireNames(t, "what can be sorted of the book", placesOf(f.shown(t, f.entryID(t, "Chords"))),
		"Books/Chords/Chords.pdf|document|false", "Books/Chords/CD/1.mp3|track|false", "Books/Chords/More||false")

	// What has a decision of its own is not moved by one about the folder around it.
	f.decide(t, id, "Books/Chords/CD/mine.mp3", library.ChoiceSingle)
	requireNames(t, "what can be sorted of the book then", placesOf(f.shown(t, f.entryID(t, "Chords"))),
		"Books/Chords||true", "Books/Chords/CD||false", "Books/Chords/More||false")
}

// A file that was gone before its joined folder was renamed does not bring back the entry of before.
func TestAMissingFileStaysWhereItWasJoined(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Scales/Scales.pdf", "Books/Extra/1.mp3", "Books/Extra/2.mp3")
	f.decide(t, id, "Books/Extra", library.ChoiceEntry, f.entryID(t, "Scales"))
	f.remove(t, "Books/Extra/1.mp3")
	f.read(t, id, "ready")

	f.tidy(t, "Books/Extra", "Books/More")
	f.requireShelf(t, id, "book||Scales||Books/Extra/1.mp3, Books/More/2.mp3, Books/Scales/Scales.pdf")
	requireNames(t, "missing", f.missing(t), "Books/Extra/1.mp3")
}

// What is new in the folder of a book belongs to it, and not to another book that has a file there.
func TestANewFileBelongsToTheBookOfItsFolder(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Chords/Chords.pdf", "Books/A/1.mp3", "Books/A/2.mp3")
	f.tidy(t, "Books/A/1.mp3", "Books/Chords/1.mp3")
	f.read(t, id, "ready")
	f.write(t, "Books/Chords/late.mp3", strings.Repeat("late", 10))
	f.requireShelf(t, id, "book||A||Books/A/2.mp3, Books/Chords/1.mp3",
		"book||Chords||Books/Chords/Chords.pdf, Books/Chords/late.mp3")
}

// A book whose folder is still there is not named after the one that some of its files moved to.
func TestABookOfWhichAPartMovesKeepsItsName(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/A/1.mp3", "Books/A/2.mp3", "Tracks/mine.mp3")
	f.correct(t, "mine")
	f.tidy(t, "Books/A/1.mp3", "Books/B/1.mp3", "Tracks/mine.mp3", "Books/C/mine.mp3")
	f.requireShelf(t, id, "book||A||Books/A/2.mp3, Books/B/1.mp3", "track||mine|My mine|Books/C/mine.mp3")

	// A track is no book that a later file could belong to.
	f.write(t, "Books/C/late.pdf", strings.Repeat("late", 10))
	f.requireShelf(t, id, "book||A||Books/A/2.mp3, Books/B/1.mp3", "book||C||Books/C/late.pdf",
		"track||mine|My mine|Books/C/mine.mp3")
}

// All of it happens between two readings, as when a folder is tidied within the hour.
func TestADecisionFollowsAFolderThatIsTidiedMeanwhile(t *testing.T) {
	t.Parallel()

	for choice, tc := range map[string]struct {
		entries  []string
		decision string
	}{
		library.ChoiceEntry: {
			[]string{"book||Scales|My Scales|Books/Extra/2.mp3, Books/More/CD/1.mp3, Books/More/late.mp3, Books/Scales/Scales.pdf"},
			"Books/More: entry My Scales",
		},
		library.ChoiceLeftOut: {
			[]string{"book||Scales|My Scales|Books/Scales/Scales.pdf"}, "Books/More: left_out",
		},
	} {
		t.Run(choice, func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, "Books/Scales/Scales.pdf", "Books/Extra/CD/1.mp3", "Books/Extra/2.mp3")
			f.correct(t, "Scales", "Extra")
			f.decide(t, id, "Books/Extra", choice, f.entryID(t, "Scales"))

			f.tidy(t, "Books/Extra", "Books/More")
			f.remove(t, "Books/More/2.mp3")
			f.write(t, "Books/More/late.mp3", strings.Repeat("late", 10))
			f.requireShelf(t, id, tc.entries...)

			requireNames(t, "decisions", f.decisions(t), tc.decision)
			requireNames(t, "missing", f.missing(t), "Books/Extra/2.mp3")
			requireNames(t, "waiting", f.waiting(t))

			// The correction of the folder's own book is still there for the time after the decision.
			f.undo(t, id, "Books/More")
			requireNames(t, "the book of the folder", f.rows(t, `SELECT title || '|' || own_title FROM entries
				WHERE id = (SELECT entry_id FROM files WHERE path = 'Books/More/CD/1.mp3')`), "More|My Extra")
		})
	}
}

// 003/FR-009: what comes back is filed by what is decided now, wherever its folder went meanwhile.
func TestAFileThatWasLeftOutComesBack(t *testing.T) {
	t.Parallel()

	for back, want := range map[string]struct{ entries, waiting []string }{
		"Books/Extra/late.mp3": {[]string{"book||Extra||Books/Extra/late.mp3"}, nil},
		"Tracks/late.mp3":      {[]string{"track||late||Tracks/late.mp3"}, nil},
		"Loose/late.mp3":       {nil, []string{"Loose"}},
	} {
		t.Run(back, func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, "Books/Extra/1.mp3", "Tracks/t.mp3")
			f.decide(t, id, "Books/Extra", library.ChoiceLeftOut)
			f.write(t, "Books/Extra/late.mp3", strings.Repeat("late", 10)) // It never had an entry.
			f.read(t, id, "ready")

			f.move(t, "Books/Extra/late.mp3", "_late")
			f.tidy(t, "Books/Extra", "Books/More")
			f.read(t, id, "ready")

			f.tidy(t, "_late", back)
			f.requireShelf(t, id, append(want.entries, "track||t||Tracks/t.mp3")...)
			requireNames(t, "waiting", f.waiting(t), append([]string{}, want.waiting...)...)
			requireNames(t, "left out", f.rows(t, `SELECT path FROM files WHERE left_out`), "Books/More/1.mp3")
		})
	}
}

// A decision can have come to the path of a missing file meanwhile.
func TestAFileComesBackIntoAFolderThatIsDecidedMeanwhile(t *testing.T) {
	t.Parallel()

	for choice, want := range map[string][]string{
		library.ChoiceLeftOut: {"book||Scales||Books/Scales/Scales.pdf"},
		library.ChoiceEntry:   {"book||Scales||Books/Scales/Scales.pdf, Tracks/New/1.mp3, Tracks/New/t.mp3"},
	} {
		t.Run(choice, func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, "Books/Scales/Scales.pdf", "Tracks/New/t.mp3", "Old/1.mp3")
			f.correct(t, "t")
			f.decide(t, id, "Old", choice, f.entryID(t, "Scales"))
			f.move(t, "Tracks/New", "_new")
			f.tidy(t, "Old", "Tracks/New")
			f.read(t, id, "ready")

			f.tidy(t, "_new/t.mp3", "Tracks/New/t.mp3")
			f.requireShelf(t, id, want...)

			f.undo(t, id, "Tracks/New")
			requireNames(t, "its correction", f.rows(t, `SELECT own_title FROM entries
				WHERE id = (SELECT entry_id FROM files WHERE path = 'Tracks/New/t.mp3')`), "My t")
		})
	}
}

// A move asks nobody, so it does not cost a correction. The file of the course remembers another entry, too: the book
// that the layout had.
func TestAMoveDoesNotEmptyACorrectedEntry(t *testing.T) {
	t.Parallel()

	for to, tc := range map[string]struct {
		change string
		shown  []string
	}{
		"Mine/1.mp3":   {`own_title = 'My own'`, nil},
		"Joined/1.mp3": {`own_title = 'My own'`, []string{"book||Scales||Books/Scales/Scales.pdf, Joined/1.mp3, Joined/j.mp3"}},
		"Each/1.mp3":   {`own_title = 'My own'`, []string{"track||1||Each/1.mp3"}},
		"Tracks/1.mp3": {`own_title = 'My own'`, []string{"course||Extra|My own|Tracks/1.mp3"}},
		"Loose/1.mp3":  {`paper = true`, []string{"course||Extra||Loose/1.mp3"}},
	} {
		t.Run(to, func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, "Books/Extra/1.mp3", "Mine/m.mp3", "Joined/j.mp3", "Each/e.mp3", "Tracks/t.mp3",
				"Books/Scales/Scales.pdf", "Loose/l.mp3")
			f.decide(t, id, "Mine", library.ChoiceLeftOut)
			f.decide(t, id, "Joined", library.ChoiceEntry, f.entryID(t, "Scales"))
			f.decide(t, id, "Each", library.ChoiceSingle)
			f.decide(t, id, "Books/Extra", library.ChoiceCourse)
			f.exec(t, `UPDATE entries SET `+tc.change+` WHERE kind = 'course'`)

			course := f.rows(t, `SELECT id::text FROM entries WHERE kind = 'course'`)

			f.tidy(t, "Books/Extra/1.mp3", to)

			want := append([]string{"track||t||Tracks/t.mp3", "track||e||Each/e.mp3"}, tc.shown...)
			if to != "Joined/1.mp3" {
				want = append(want, "book||Scales||Books/Scales/Scales.pdf, Joined/j.mp3")
			}

			f.requireShelf(t, id, want...)
			requireNames(
				t,
				"the entry that the file has or remembers",
				f.rows(t, `SELECT coalesce(former_entry_id, entry_id)
				FROM files WHERE path = '`+to+`'`),
				course...,
			)
			requireNames(
				t,
				"its decision",
				f.rows(t, `SELECT path FROM placements WHERE choice = 'new'`),
				"Books/Extra",
			)
		})
	}
}

func TestANewBookIsNotPartOfTheOneThatAFileCameFrom(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/A/A.pdf", "Books/A/1.mp3")
	f.tidy(t, "Books/A/1.mp3", "Books/B/1.mp3")
	f.write(t, "Books/B/B.pdf", strings.Repeat("late", 10))
	f.requireShelf(t, id, "book||A||Books/A/A.pdf, Books/B/1.mp3", "book||B||Books/B/B.pdf")
}

// An entry gets the names of the renamed folder only when it was made of it.
func TestAFolderNamesOnlyItsOwnBook(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Scales/Scales.pdf", "Books/Scales/1.mp3", "Tracks/mine.mp3")
	f.correct(t, "mine")
	f.tidy(t, "Books/Scales/1.mp3", "Books/B/1.mp3", "Tracks/mine.mp3", "Books/C/mine.mp3")
	f.read(t, id, "ready")

	f.tidy(t, "Books/B", "Courses/Ann - B", "Books/C", "Books/D")
	f.requireShelf(t, id, "book||Scales||Books/Scales/Scales.pdf, Courses/Ann - B/1.mp3",
		"track||mine|My mine|Books/D/mine.mp3")
}

// With another file in the corrected course, one that leaves it goes back to its book.
func TestAMovedFileLeavesACorrectedEntryThatHasOthers(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Extra/1.mp3", "Books/Extra/2.mp3", "Tracks/t.mp3")
	f.decide(t, id, "Books/Extra", library.ChoiceCourse)
	f.exec(t, `UPDATE entries SET own_title = 'My own' WHERE kind = 'course'`)
	f.tidy(t, "Books/Extra/1.mp3", "Loose/1.mp3")
	f.requireShelf(
		t,
		id,
		"book||Extra||Loose/1.mp3",
		"course||Extra|My own|Books/Extra/2.mp3",
		"track||t||Tracks/t.mp3",
	)
}

// Of two books in one folder a later file belongs to the one that has its name.
func TestAFolderWithTwoBooksIsTheOneThatHasItsName(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Chords/Chords.pdf", "Books/Pack/1.mp3")
	f.correct(t, "Pack")
	f.tidy(t, "Books/Pack", "Books/Chords/A pack")
	f.read(t, id, "ready")
	f.write(t, "Books/Chords/late.mp3", strings.Repeat("late", 10))
	f.requireShelf(t, id, "book||Pack|My Pack|Books/Chords/A pack/1.mp3",
		"book||Chords||Books/Chords/Chords.pdf, Books/Chords/late.mp3")
}

// A file that is missing in the old folder does not make that one the home of the book.
func TestATrackMovesIntoABookThatIsRenamedMeanwhile(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Books/Chords/Chords.pdf", "Books/Chords/old.txt", "Tracks/plain.mp3")
	f.remove(t, "Books/Chords/old.txt")
	f.tidy(t, "Books/Chords", "Books/More", "Tracks/plain.mp3", "Books/More/plain.mp3")
	f.requireShelf(t, id, "book||More||Books/Chords/old.txt, Books/More/Chords.pdf, Books/More/plain.mp3")
}

func TestAnEntryOfASingleFileKeepsWhatWasJoinedWhenItsFolderIsRenamed(t *testing.T) {
	t.Parallel()

	f, id := shelved(t, "Each/c.mp3", "Disc/1.mp3")
	f.decide(t, id, "Each", library.ChoiceSingle)
	f.exec(t, `UPDATE entries SET own_kind = 'book' WHERE title = 'c'`)
	f.decide(t, id, "Disc", library.ChoiceEntry, f.entryID(t, "c"))
	f.tidy(t, "Each", "More")
	f.requireShelf(t, id, "track||c||Disc/1.mp3, More/c.mp3")
}

// A book that needs no file is not deleted without one, so tracks that leave it become again what they were.
func TestTracksThatLeaveAPaperBookGetTheirEntriesBack(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		files, corrected []string
		change           string // of the book, which was added by hand
		want             []string
	}{
		"one":            {[]string{"Tracks/New/a.mp3"}, nil, `paper = true`, []string{"track||a||Tracks/a.mp3"}},
		"one, corrected": {[]string{"Tracks/New/a.mp3"}, []string{"a"}, `paper = true`, []string{"track||a|My a|Tracks/a.mp3"}},
		"two": {
			[]string{"Tracks/New/a.mp3", "Tracks/New/b.mp3"},
			nil, `paper = true`,
			[]string{"track||a||Tracks/a.mp3", "track||b||Tracks/b.mp3"},
		},
		"two, corrected": {
			[]string{"Tracks/New/a.mp3", "Tracks/New/b.mp3"},
			[]string{"a", "b"},
			`paper = true`,
			[]string{"track||a|My a|Tracks/a.mp3", "track||b|My b|Tracks/b.mp3"},
		},
		"of Calibre": {
			[]string{"Tracks/New/a.mp3"},
			[]string{"a"},
			`by_hand = false, paper = false, calibre_uuid = 'c', calibre_library_id = (SELECT id FROM libraries)`,
			[]string{"track||a|My a|Tracks/a.mp3"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, append([]string{"Tracks/t.mp3"}, tc.files...)...)
			f.correct(t, tc.corrected...)

			book, err := library.NewEntries(store.NewDB(f.pool)).
				AddPaperBook(t.Context(), f.owner, library.PaperBook{Title: "Scales"})
			if err != nil {
				t.Fatalf("AddPaperBook: %v", err)
			}

			f.exec(t, `UPDATE entries SET `+tc.change+` WHERE id = $1`, book.ID)
			f.decide(t, id, "Tracks/New", library.ChoiceEntry, book.ID)

			for _, file := range tc.files {
				f.tidy(t, file, strings.Replace(file, "/New", "", 1))
			}

			f.requireShelf(t, id, append(tc.want, "book||Scales|", "track||t||Tracks/t.mp3")...)
		})
	}
}
