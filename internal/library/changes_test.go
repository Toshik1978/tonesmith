package library_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// The tests in this file prove that a user adds, changes and deletes paper books of their own (003/FR-030), that the
// search follows (003/FR-018), and that nobody changes what is not theirs (003/FR-025).

func (s *shelf) addBook(t *testing.T, book library.PaperBook) library.Entry {
	t.Helper()

	entry, err := library.NewEntries(store.NewDB(s.pool)).AddPaperBook(t.Context(), s.owner, book)
	if err != nil {
		t.Fatalf("AddPaperBook: %v", err)
	}

	return entry
}

func (s *shelf) change(t *testing.T, id uuid.UUID, change library.EntryChange) library.Entry {
	t.Helper()

	entry, err := library.NewEntries(store.NewDB(s.pool)).Change(t.Context(), s.owner, false, id, change)
	if err != nil {
		t.Fatalf("Change: %v", err)
	}

	return entry
}

func TestAPaperBookIsAddedByHand(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.exec(t, `DELETE FROM libraries`)

	book := library.PaperBook{
		Title: "  Kitchen Table Chords ", Person: " Jane Example\t", Description: "\n  First line\r\n\tSecond line\n",
	}
	added := s.addBook(t, book)
	want := library.Entry{
		ID: added.ID, Kind: "book", Title: "Kitchen Table Chords", Person: "Jane Example",
		Description: "First line\n\tSecond line", ByHand: true, Paper: true, OwnPaper: true,
		Read: library.EntryTexts{
			Kind: "book", Title: "Kitchen Table Chords", Person: "Jane Example",
			Description: "First line\n\tSecond line",
		},
	}

	if !reflect.DeepEqual(added, want) || !reflect.DeepEqual(s.show(t, added.ID), want) {
		t.Errorf("added %+v, shown %+v, want %+v", added, s.show(t, added.ID), want)
	}

	if again := s.addBook(t, book); again.ID == added.ID {
		t.Error("a second book of the same name is the first one")
	}

	s.requireFound(t, "", "Kitchen Table Chords", "Kitchen Table Chords")
	requireNames(t, "what another user browses", lines(s.find(t, s.other, library.SearchQuery{})))
}

// The search finds the book by each of its texts, and after a change by the new ones only.
func TestAPaperBookIsFoundByWhatItsUserWrote(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	added := s.addBook(t, library.PaperBook{Title: "Scales", Person: "Jane", Description: "Fingerings"})
	s.requireFound(t, "scales", "Scales: name")
	s.requireFound(t, "jane", "Scales: name")
	s.requireFound(t, "fingerings", "Scales: description")

	changed := s.change(t, added.ID, library.EntryChange{
		Title: new(" Rhythm "), Person: new("Tom"), Description: new("Metronome"),
	})
	if changed.Title != "Rhythm" || changed.Person != "Tom" || changed.Description != "Metronome" {
		t.Errorf("changed to %+v", changed)
	}

	s.requireFound(t, "rhythm", "Rhythm: name")
	s.requireFound(t, "tom", "Rhythm: name")
	s.requireFound(t, "metronome", "Rhythm: description")

	for _, old := range []string{"scales", "jane", "fingerings"} {
		s.requireFound(t, old)
	}
}

func TestWhatAChangeDoesNotNameStays(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	want := s.addBook(t, library.PaperBook{Title: "Scales", Person: "Jane", Description: "Fingerings"})

	for _, tc := range []struct {
		name   string
		change library.EntryChange
		want   func(*library.Entry)
	}{
		{"nothing", library.EntryChange{}, func(*library.Entry) {}},
		{"the title", library.EntryChange{Title: new("Chords")}, func(e *library.Entry) { e.Title, e.Read.Title = "Chords", "Chords" }},
		{"no person", library.EntryChange{Person: new(" ")}, func(e *library.Entry) { e.Person, e.Read.Person = "", "" }},
		{"no description", library.EntryChange{Description: new("")}, func(e *library.Entry) {
			e.Description, e.Read.Description = "", ""
		}},
	} {
		tc.want(&want)

		if got := s.change(t, want.ID, tc.change); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", tc.name, got, want)
		}
	}
}

func TestAUserSaysThatTheyOwnAPaperCopyOfABook(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	id := s.entry(t, s.mine, "tab", "", "Scales", "", "Books/Scales/Scales.pdf")
	s.exec(t, `UPDATE entries SET own_kind = 'book' WHERE id = $1`, id)

	for _, owns := range []bool{true, false} {
		if got := s.change(t, id, library.EntryChange{OwnPaper: &owns}); got.OwnPaper != owns || got.Paper != owns {
			t.Errorf("a paper copy %t: shown as %+v", owns, got)
		}
	}
}

func TestATextThatCannotBeStoredIsRefusedByItsField(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	entries := library.NewEntries(store.NewDB(s.pool))
	added := s.addBook(t, library.PaperBook{Title: "Scales"})

	for _, tc := range []struct {
		name string
		book library.PaperBook
		want []string
	}{
		{"no title", library.PaperBook{Title: " \n"}, []string{"title"}},
		{"long", library.PaperBook{
			Title: strings.Repeat("é", 301), Person: strings.Repeat("é", 301), Description: strings.Repeat("é", 5001),
		}, []string{"description", "person", "title"}},
		{"control characters", library.PaperBook{
			Title: "a\nb", Person: "a\tb", Description: "a\x00b",
		}, []string{"description", "person", "title"}},
		{"not UTF-8", library.PaperBook{Title: "a\xff"}, []string{"title"}},
	} {
		_, addErr := entries.AddPaperBook(t.Context(), s.owner, tc.book)
		_, changeErr := entries.Change(t.Context(), s.owner, false, added.ID, library.EntryChange{
			Title: &tc.book.Title, Person: &tc.book.Person, Description: &tc.book.Description,
		})

		for _, err := range []error{addErr, changeErr} {
			invalid, _ := errors.AsType[library.InvalidEntryError](err)
			if !errors.Is(err, library.ErrInvalidEntry) || !slices.Equal(invalid.Fields(), tc.want) {
				t.Errorf("%s: %v, want a refusal of %v", tc.name, err, tc.want)
			}
		}
	}

	s.requireFound(t, "", "Scales")

	longest := library.PaperBook{
		Title: strings.Repeat("é", 300), Person: strings.Repeat("é", 300), Description: strings.Repeat("é", 5000),
	}
	if got := s.addBook(t, longest); got.Title != longest.Title || got.Person != longest.Person ||
		got.Description != longest.Description {
		t.Error("the longest texts are not stored as they are")
	}
}

// 003/FR-016: a correction is shown and found at once, stays when the files are read again, and can be taken back by
// itself.
func TestWhatWasReadIsCorrected(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.write(t, songFile, gp(t, "Said", "Said Artist"))
	f.read(t, id, "ready")

	song := f.entryID(t, "Said")
	entries := library.NewEntries(store.NewDB(f.pool))
	change := func(change library.EntryChange) library.Entry {
		got, err := entries.Change(t.Context(), f.owner, false, song, change)
		if err != nil {
			t.Fatalf("Change: %v", err)
		}

		got.Folders = nil

		return got
	}

	read := library.EntryTexts{Kind: "tab", Title: "Said", Person: "Said Artist"}
	want := library.Entry{
		ID: song, Kind: "document", Title: "Mine", Read: read, Description: "Words",
		Corrected: []string{"kind", "title", "person", "description"},
	}

	change(library.EntryChange{Kind: new("document"), Title: new(" Mine "), Person: new("")})

	if got := change(library.EntryChange{Description: new("Words")}); !reflect.DeepEqual(got, want) {
		t.Errorf("corrected: %+v, want %+v", got, want)
	}

	requireNames(t, "found by the correction", f.found(t, "mine"), "Mine: name")

	f.write(t, songFile, gp(t, "Said later", ""))
	f.read(t, id, "ready")

	want.Read.Title, want.Read.Person, want.Guessed = "Said later", "The Placeholders", false
	if got := change(library.EntryChange{}); !reflect.DeepEqual(got, want) {
		t.Errorf("read again: %+v, want %+v", got, want)
	}

	want.Kind, want.Title, want.Corrected = "tab", "Said later", []string{"person", "description"}
	want.Guessed = true // The folder names the person that was read.

	if got := change(library.EntryChange{TakeBack: []string{"kind", "title"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("taken back: %+v, want %+v", got, want)
	}

	requireNames(t, "found by the correction that is gone", f.found(t, "mine"))
}

// What holds more than one file is a book or a course, a single file may be anything, and only a book can be owned on
// paper. A book that was added by hand has nothing to correct.
func TestWhatAnEntryCannotBeIsRefused(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	entries := library.NewEntries(store.NewDB(s.pool))
	byHand := s.addBook(t, library.PaperBook{Title: "By hand"}).ID

	for _, from := range []uuid.UUID{s.mine, s.shared} {
		book := s.entry(t, from, "book", "Jane", "Scales", "", "Books/Scales/Scales.pdf", "Books/Scales/1.mp3")
		tab := s.entry(t, from, "tab", "", "Blues", "", "Songs/Blues.gp")
		grown := s.entry(t, from, "tab", "", "Grown", "", "Songs/Grown.gp", "Old/1.mp3")
		s.exec(t, `UPDATE entries SET own_kind = 'book' WHERE id = $1`, grown)

		for _, tc := range []struct {
			name   string
			id     uuid.UUID
			change library.EntryChange
			fine   bool
		}{
			{"a book with two files as a track", book, library.EntryChange{Kind: new("track")}, false},
			{"the same with a title", book, library.EntryChange{Kind: new("track"), Title: new("Mine")}, false},
			{"a book with two files as a course", book, library.EntryChange{Kind: new("course")}, true},
			{"a course on paper", book, library.EntryChange{OwnPaper: new(true)}, false},
			{"a book again, on paper", book, library.EntryChange{Kind: new("book"), OwnPaper: new(true)}, true},
			{"a tab on paper", tab, library.EntryChange{OwnPaper: new(true)}, false},
			{"a tab as a book", tab, library.EntryChange{Kind: new("book")}, true},
			{"a book of one file as a video", tab, library.EntryChange{Kind: new("video")}, true},
			{"two files as the tab that was read", grown, library.EntryChange{TakeBack: []string{"kind"}}, false},
			{"by hand, a kind", byHand, library.EntryChange{Kind: new("course")}, false},
			{"by hand, what was read", byHand, library.EntryChange{TakeBack: []string{"title"}}, false},
		} {
			before := s.show(t, tc.id)

			// The user is an administrator, so that they may change the shared ones, too.
			_, err := entries.Change(t.Context(), s.owner, true, tc.id, tc.change)
			if tc.fine && err != nil || !tc.fine && !errors.Is(err, library.ErrEntryNotChangeable) {
				t.Errorf("%s: %v, want it done: %t", tc.name, err, tc.fine)
			}

			if after := s.show(t, tc.id); reflect.DeepEqual(after, before) == tc.fine {
				t.Errorf("%s: the entry is now %+v", tc.name, after)
			}
		}
	}
}

// An entry goes only when none of its files is there, and with them, so that they come back as new ones.
func TestAnEntryWhoseFilesAreGoneIsDeleted(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.read(t, id, "ready")
	f.decide(t, id, "Old stuff", library.ChoiceEntry, f.entryID(t, "Chords"))

	entries := library.NewEntries(store.NewDB(f.pool))
	book := f.entryID(t, "Chords")

	f.move(t, "Books", "_Books")
	f.read(t, id, "ready")

	if err := entries.Delete(t.Context(), f.owner, false, book); !errors.Is(err, library.ErrEntryNotChangeable) {
		t.Errorf("with a file that is there: %v, want ErrEntryNotChangeable", err)
	}

	f.move(t, "Old stuff", "_Old stuff")
	f.read(t, id, "ready")

	if err := entries.Delete(t.Context(), f.owner, false, book); err != nil {
		t.Errorf("Delete: %v", err)
	}

	requireNames(t, "files", f.rows(t, `SELECT path FROM files`), songFile)
	requireNames(t, "decisions", f.decisions(t))
	requireNames(t, "waiting", f.waiting(t))

	f.move(t, "_Books", "Books")
	f.read(t, id, "ready")

	if len(f.entries(t)) != 2 || f.entryID(t, "Chords") == book {
		t.Errorf("entries after the files came back: %q, want a new book beside the song", f.entries(t))
	}
}

// The files that were joined to a book added by hand are filed anew without it, in each of their libraries.
func TestTheFilesOfADeletedPaperBookAreFiledAnew(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	second := s.library(t, &s.owner)
	book := s.addBook(t, library.PaperBook{Title: "By hand"}).ID
	s.loose(t, s.mine, "track", "Old/1.mp3")
	s.loose(t, second, "track", "Tracks/2.mp3")
	gone := s.loose(t, second, "track", "Tracks/3.mp3")

	s.decide(t, s.mine, "Old", library.ChoiceEntry, book)
	s.decide(t, second, "Tracks", library.ChoiceEntry, book)
	s.exec(t, `UPDATE files SET missing_since = now() WHERE id = $1`, gone)

	if err := library.NewEntries(store.NewDB(s.pool)).Delete(t.Context(), s.owner, false, book); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	requireNames(t, "entries", s.entries(t), "track||2|Tracks/2.mp3")
	requireNames(t, "waiting", s.waiting(t), "Old")
	requireNames(t, "files", s.rows(t, `SELECT path FROM files`), "Old/1.mp3", "Tracks/2.mp3")
}

func TestAPaperBookIsDeleted(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	added := s.addBook(t, library.PaperBook{Title: "Scales"})
	s.addBook(t, library.PaperBook{Title: "Chords"})
	entries := library.NewEntries(store.NewDB(s.pool))

	if err := entries.Delete(t.Context(), s.owner, false, added.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	s.requireFound(t, "", "Chords")

	if err := entries.Delete(t.Context(), s.owner, false, added.ID); !errors.Is(err, library.ErrEntryNotFound) {
		t.Errorf("deleting it again: %v, want ErrEntryNotFound", err)
	}
}

// A user changes only what is theirs, and an administrator the shared entries as well, but no private one.
func TestNobodyChangesOrDeletesWhatIsNotTheirs(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	entries := library.NewEntries(store.NewDB(s.pool))
	private := s.addBook(t, library.PaperBook{Title: "Scales"})
	shared := s.entry(t, s.shared, "book", "", "Chords", "", "Books/Chords/Chords.pdf")

	for _, tc := range []struct {
		name    string
		isAdmin bool
		id      uuid.UUID
		want    error
	}{
		{"another user", false, private.ID, library.ErrEntryNotFound},
		{"an administrator", true, private.ID, library.ErrEntryNotFound},
		{"nobody's", true, uuid.NewV7(), library.ErrEntryNotFound},
		{"a user, a shared entry", false, shared, library.ErrEntryShared},
	} {
		for _, change := range []library.EntryChange{{Title: new("Mine")}, {OwnPaper: new(false)}, {}} {
			got, err := entries.Change(t.Context(), s.other, tc.isAdmin, tc.id, change)
			if !errors.Is(err, tc.want) || !reflect.DeepEqual(got, library.Entry{}) {
				t.Errorf("%s: Change: %+v, %v, want nothing and %v", tc.name, got, err, tc.want)
			}
		}

		if err := entries.Delete(t.Context(), s.other, tc.isAdmin, tc.id); !errors.Is(err, tc.want) {
			t.Errorf("%s: Delete: %v, want %v", tc.name, err, tc.want)
		}
	}

	if got := s.show(t, private.ID); !reflect.DeepEqual(got, private) {
		t.Errorf("the book is now %+v, want %+v", got, private)
	}

	got, err := entries.Change(t.Context(), s.other, true, shared, library.EntryChange{OwnPaper: new(true)})
	if err != nil || !got.OwnPaper {
		t.Errorf("an administrator, a shared book: %+v, %v", got, err)
	}
}
