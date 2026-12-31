package library_test

import (
	"errors"
	"reflect"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that a decision can be undone without loss (003/FR-016): an entry that it empties is set
// aside with its corrections and comes back, and until then nobody sees it.

// corrected corrects the entry with this title and returns it as it is shown.
func (f *fixture) corrected(t *testing.T, title string) library.Entry {
	t.Helper()

	change := library.EntryChange{Title: new("Mine"), Person: new("Joe Sample"), Description: new("Words")}

	entry, err := library.NewEntries(store.NewDB(f.pool)).
		Change(t.Context(), f.owner, false, f.entryID(t, title), change)
	if err != nil {
		t.Fatalf("Change: %v", err)
	}

	f.exec(t, `UPDATE entries SET paper = true WHERE id = $1`, entry.ID)

	return f.shown(t, entry.ID)
}

func (f *fixture) shown(t *testing.T, id uuid.UUID) library.Entry {
	t.Helper()

	entry, err := library.NewEntries(store.NewDB(f.pool)).Entry(t.Context(), f.owner, id)
	if err != nil {
		t.Errorf("Entry: %v", err)
	}

	return entry
}

// requireBack requires that the entry is as before and the only one.
func (f *fixture) requireBack(t *testing.T, before library.Entry) {
	t.Helper()

	if after := f.shown(t, before.ID); !reflect.DeepEqual(after, before) {
		t.Errorf("undone: %+v, want %+v", after, before)
	}

	requireNames(t, "entries", f.rows(t, `SELECT id::text FROM entries`), before.ID.String())
}

// A disc that was joined to the book, from the same library or another one, is still joined.
func TestACorrectedBookComesBackWhenItIsNoLongerLeftOut(t *testing.T) {
	t.Parallel()

	const folder = "Books/Scales"

	for name, disc := range map[string]string{"alone": "", "with a disc": "Disc", "with a disc elsewhere": "../Bob/Disc"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, "Ada", "Bob")
			f.write(t, folder+"/Scales.pdf", "1")
			f.write(t, folder+"/CD/1.mp3", "2")

			if disc != "" {
				f.write(t, disc+"/2.mp3", "3")
			}

			first, second := f.connect(t, f.path("Ada")).ID, f.connect(t, f.path("Bob")).ID
			f.read(t, first, "ready")
			f.read(t, second, "ready")

			switch disc {
			case "Disc":
				f.decide(t, first, "Disc", library.ChoiceEntry, f.entryID(t, "Scales"))
			case "../Bob/Disc":
				f.decide(t, second, "Disc", library.ChoiceEntry, f.entryID(t, "Scales"))
			}

			before := f.corrected(t, "Scales")

			f.decide(t, first, folder, library.ChoiceLeftOut)
			f.read(t, first, "ready")
			f.read(t, second, "ready")
			f.undo(t, first, folder)
			f.requireBack(t, before)
			f.read(t, first, "ready")
			f.requireBack(t, before)
		})
	}
}

// Whatever was decided in between, a file goes back to the entry that it had without a decision.
func TestTheFirstEntryComesBackAfterSeveralDecisions(t *testing.T) {
	t.Parallel()

	type step struct{ path, choice string }

	for name, tc := range map[string]struct {
		file, title string
		steps       []step
	}{
		"a book, then a new one": {
			"Books/Scales/Scales.pdf", "Scales",
			[]step{{"Books/Scales", library.ChoiceLeftOut}, {"Books/Scales", library.ChoiceCourse}},
		},
		"a book, then single": {
			"Books/Scales/Scales.pdf", "Scales",
			[]step{{"Books/Scales", library.ChoiceLeftOut}, {"Books/Scales", library.ChoiceSingle}},
		},
		"a book, then the folder around it": {
			"Books/Scales/Scales.pdf", "Scales",
			[]step{{"Books/Scales", library.ChoiceBook}, {"Books", library.ChoiceLeftOut}},
		},
		"a song, then single": {
			"Songs/Ada/Blues/take 1.gp", "Blues",
			[]step{{"Songs", library.ChoiceLeftOut}, {"Songs", library.ChoiceSingle}},
		},
		"a song, then songs of another folder, then one song": {
			"Songs/Ada/Blues/take 1.gp", "Blues",
			[]step{{"Songs/Ada", library.ChoiceSongs}, {"Songs/Ada", library.ChoiceSong}},
		},
		"a book, then one song": {
			"Books/Scales/Scales.pdf", "Scales",
			[]step{{"Books/Scales", library.ChoiceLeftOut}, {"Books/Scales", library.ChoiceSong}},
		},
		"a song, single and then left out": {
			"Songs/Ada/Blues/take 1.gp", "Blues",
			[]step{{"Songs", library.ChoiceSingle}, {"Songs", library.ChoiceLeftOut}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := sorted(t, tc.file)
			before := f.corrected(t, tc.title)

			for _, step := range tc.steps {
				f.decide(t, id, step.path, step.choice)
				f.read(t, id, "ready")
			}

			f.undo(t, id, tc.steps[0].path)

			if last := tc.steps[len(tc.steps)-1].path; last != tc.steps[0].path {
				f.undo(t, id, last)
			}

			f.requireBack(t, before)
		})
	}
}

func TestAnEntryThatIsSetAsideIsInNoAnswer(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Books/Zebra/1.pdf", "Books/Zebru/2.pdf", "Old/3.mp3")
	aside := f.entryID(t, "Zebra")
	f.exec(t, `UPDATE files SET description = 'quizzical' WHERE entry_id = $1`, aside)
	f.exec(t, `UPDATE files SET description = 'quizzer' WHERE path = 'Books/Zebru/2.pdf'`)
	f.decide(t, id, "Books/Zebra", library.ChoiceLeftOut)
	f.read(t, id, "ready")

	requireNames(t, "kept entries", f.rows(t, `SELECT title FROM entries`), "Zebra", "Zebru")
	requireNames(t, "browsing", f.found(t, ""), "Zebru")
	requireNames(t, "found by a word of both titles", f.found(t, "zeb"), "Zebru: name")
	requireNames(t, "found by a word of both descriptions", f.found(t, "quizz"), "Zebru: description")

	// A word of its title and a typing error of it are both taken for the word of the other book.
	for _, text := range []string{"zebra", "zebraa"} {
		requireNames(t, "found for "+text, f.found(t, text), "Zebru: name")
	}

	entries := library.NewEntries(store.NewDB(f.pool))
	_, showErr := entries.Entry(t.Context(), f.owner, aside)
	_, changeErr := entries.Change(t.Context(), f.owner, false, aside, library.EntryChange{Title: new("Mine")})
	deleteErr := entries.Delete(t.Context(), f.owner, false, aside)

	for _, err := range []error{showErr, changeErr, deleteErr} {
		if !errors.Is(err, library.ErrEntryNotFound) {
			t.Errorf("%v, want ErrEntryNotFound", err)
		}
	}

	_, err := f.placements().Decide(t.Context(), f.owner, false, library.Decision{
		Library: id, Path: "Old", Choice: library.ChoiceEntry, Entry: aside,
	})
	if !errors.Is(err, library.ErrPlaceNotFound) {
		t.Errorf("joining to it: %v, want ErrPlaceNotFound", err)
	}
}

// A decision that still names it brings it back with the next file.
func TestAnEntryThatIsSetAsideIsShownAgainWithAFile(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Books/Scales/Scales.pdf", "Disc/CD/1.mp3")
	f.decide(t, id, "Disc", library.ChoiceEntry, f.entryID(t, "Scales"))
	f.decide(t, id, "Disc/CD", library.ChoiceLeftOut)
	f.decide(t, id, "Books/Scales", library.ChoiceLeftOut)
	requireNames(t, "browsing", f.found(t, ""))
	requireNames(t, "decisions", f.decisions(t), "Books/Scales: left_out", "Disc: entry Scales", "Disc/CD: left_out")

	f.write(t, "Disc/2.mp3", "new")
	f.read(t, id, "ready")
	requireNames(t, "browsing with a new file", f.found(t, ""), "Scales")
}

func TestAnEntryThatIsSetAsideGoesWithItsFiles(t *testing.T) {
	t.Parallel()

	const folder = "Books/Scales"

	for name, tc := range map[string]struct {
		choice string
		remove func(*testing.T, *fixture, uuid.UUID, uuid.UUID)
	}{
		"its library is disconnected": {library.ChoiceLeftOut, func(t *testing.T, f *fixture, id, _ uuid.UUID) {
			t.Helper()

			if err := f.libraries.Disconnect(t.Context(), f.admin, id, adminClient()); err != nil {
				t.Fatalf("Disconnect: %v", err)
			}
		}},
		"its missing files are deleted with a paper book": {library.ChoiceEntry, func(
			t *testing.T, f *fixture, id, paper uuid.UUID,
		) {
			t.Helper()
			f.move(t, folder, "_gone")
			f.read(t, id, "ready")

			if err := library.NewEntries(store.NewDB(f.pool)).Delete(t.Context(), f.owner, false, paper); err != nil {
				t.Fatalf("Delete: %v", err)
			}
		}},
		"its files are forgotten before a reading": {library.ChoiceLeftOut, func(
			t *testing.T, f *fixture, id, _ uuid.UUID,
		) {
			t.Helper()
			f.move(t, folder, "_gone")
			f.exec(t, `DELETE FROM files WHERE path LIKE 'Books/%'`)
			f.read(t, id, "ready")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := sorted(t, folder+"/Scales.pdf", "Tracks/1.mp3")
			f.corrected(t, "Scales")

			paper, err := library.NewEntries(store.NewDB(f.pool)).AddPaperBook(
				t.Context(), f.owner, library.PaperBook{Title: "Paper"},
			)
			if err != nil {
				t.Fatalf("AddPaperBook: %v", err)
			}

			f.decide(t, id, folder, tc.choice, paper.ID)
			requireNames(t, "set aside", f.rows(t, `SELECT title FROM entries WHERE title = 'Scales'`), "Scales")

			tc.remove(t, f, id, paper.ID)
			requireNames(t, "after its files", f.rows(t, `SELECT title FROM entries WHERE title = 'Scales'`))
		})
	}
}

// Without the paper book that they were joined to, files are without a decision again.
func TestAnEntryComesBackWhenThePaperBookOfItsFilesIsDeleted(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Books/Scales/Scales.pdf")
	before := f.corrected(t, "Scales")
	entries := library.NewEntries(store.NewDB(f.pool))

	paper, err := entries.AddPaperBook(t.Context(), f.owner, library.PaperBook{Title: "Paper"})
	if err != nil {
		t.Fatalf("AddPaperBook: %v", err)
	}

	f.decide(t, id, "Books/Scales", library.ChoiceEntry, paper.ID)

	if err := entries.Delete(t.Context(), f.owner, false, paper.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	f.requireBack(t, before)
}

// A decision that takes the last file of an entry waits for one that joins a file to it at the same moment.
func TestAnEntryIsNotDeletedWhileAnotherLibraryJoinsAFile(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	second := s.library(t, &s.owner)
	s.loose(t, s.mine, "track", "Old/1.mp3")
	disc := s.loose(t, second, "track", "Disc/2.mp3")
	book := s.decide(t, s.mine, "Old", library.ChoiceBook).Entry.ID

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()

	_, lockErr := tx.Exec(t.Context(), `SELECT 1 FROM entries WHERE id = $1 FOR UPDATE`, book)
	_, joinErr := tx.Exec(t.Context(), `UPDATE files SET entry_id = $1 WHERE id = $2`, book, disc)

	if err = errors.Join(lockErr, joinErr); err != nil {
		t.Fatalf("joining a file: %v", err)
	}

	undone := make(chan error, 1)

	go func() { undone <- s.placements().Undo(t.Context(), s.owner, false, s.mine, "Old", false) }()

	testutil.AwaitLockWaiters(t, s.pool, 1)

	if err = errors.Join(tx.Commit(t.Context()), <-undone); err != nil {
		t.Fatalf("Undo: %v", err)
	}

	requireNames(t, "entries", s.entries(t), "book||Old|Disc/2.mp3")
}
