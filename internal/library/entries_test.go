package library_test

import (
	"errors"
	"reflect"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// The tests in this file prove what an entry shows: its files by folder with numbers counted as numbers, when a book is
// a paper book (003/FR-017), the corrections, and that nobody reaches an entry of another user (003/FR-025,
// 003/SC-008).

func (s *shelf) show(t *testing.T, id uuid.UUID) library.Entry {
	t.Helper()

	entry, err := library.NewEntries(store.NewDB(s.pool)).Entry(t.Context(), s.owner, id)
	if err != nil {
		t.Fatalf("Entry: %v", err)
	}

	return entry
}

// file stores a file of the entry.
func (s *shelf) file(t *testing.T, of, entry uuid.UUID, kind, path string) uuid.UUID {
	t.Helper()

	id := s.loose(t, of, kind, path)
	s.exec(t, `UPDATE files SET entry_id = $1 WHERE id = $2`, entry, id)

	return id
}

// tree returns the folders of an entry, each as "library:path" and followed by the names of its files.
func tree(entry library.Entry) []string {
	var lines []string

	for _, folder := range entry.Folders {
		lines = append(lines, folder.Library+":"+folder.Path)
		for _, file := range folder.Files {
			lines = append(lines, file.Name)
		}
	}

	return lines
}

// readers returns the names of the files that the book is read with.
func readers(entry library.Entry) []string {
	var names []string

	for _, folder := range entry.Folders {
		for _, file := range folder.Files {
			if file.ReadsBook {
				names = append(names, file.Name)
			}
		}
	}

	return names
}

func TestTheFilesOfAnEntryAreGroupedByFolderInTheOrderOfTheirNames(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		files []string
		want  []string
	}{
		{"no file", nil, nil},
		{"one file", []string{"Songs/Ada/One.gp"}, []string{"Guitar:", "One.gp"}},
		{"a file at the top of the library", []string{"One.gp", "Books/Two.pdf"}, []string{
			"Guitar:", "One.gp", "Guitar:Books", "Two.pdf",
		}},
		{
			"numbers in names",
			[]string{"B/CD 10/a.mp3", "B/CD 2/track 10.mp3", "B/CD 2/Track 2.mp3", "B/cd 1/a.mp3", "B/Notes.pdf"},
			[]string{
				"Guitar:", "Notes.pdf", "Guitar:cd 1", "a.mp3", "Guitar:CD 2", "Track 2.mp3", "track 10.mp3",
				"Guitar:CD 10", "a.mp3",
			},
		},
		{
			"numbers of any length, and ties",
			[]string{"B/100000000000000000000.mp3", "B/99999999999999999999.mp3", "B/a1.mp3", "B/A1.mp3", "B/a01.mp3"},
			[]string{
				"Guitar:", "99999999999999999999.mp3", "100000000000000000000.mp3", "A1.mp3", "a01.mp3", "a1.mp3",
			},
		},
		{
			"a folder before what is in it, and that before its neighbour",
			[]string{"B/CD 1-2/a.mp3", "B/CD 1/Extra/a.mp3", "B/CD 1/a.mp3"},
			[]string{"Guitar:CD 1", "a.mp3", "Guitar:CD 1/Extra", "a.mp3", "Guitar:CD 1-2", "a.mp3"},
		},
		{
			"a book with one subfolder",
			[]string{"Books/Ada - Scales/CD/Disc 1/1.mp3", "Books/Ada - Scales/CD/Disc 1/2.mp3"},
			[]string{"Guitar:CD/Disc 1", "1.mp3", "2.mp3"},
		},
		{
			"a course with one subfolder",
			[]string{"Courses/Ada - Scales/Week 1/1.mp4"},
			[]string{"Guitar:Week 1", "1.mp4"},
		},
		{
			"folders whose names begin alike",
			[]string{"Books/Disc/a.mp3", "Books/Disc 2/a.mp3"},
			[]string{"Guitar:Disc", "a.mp3", "Guitar:Disc 2", "a.mp3"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newShelf(t)
			id := s.entry(t, s.mine, "book", "", "Scales", "", tc.files...)
			requireNames(t, "files", tree(s.show(t, id)), tc.want...)
		})
	}
}

func TestEachLibraryOfAnEntryHasATopFolderOfItsOwn(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	first, second := s.library(t, &s.owner), s.library(t, &s.owner)
	s.exec(t, `UPDATE libraries SET name = 'Shelf 10' WHERE id = $1`, s.mine)
	s.exec(t, `UPDATE libraries SET name = 'shelf 2' WHERE id = ANY($1)`, []uuid.UUID{first, second})

	id := s.entry(t, s.mine, "book", "", "Scales", "", "Books/Scales/Disc/1.mp3", "Books/Scales/Notes.txt")
	s.file(t, second, id, "ebook", "Later/Scales.epub")
	s.file(t, first, id, "ebook", "Deep/er/Scales.epub")
	s.file(t, first, id, "document", "Deep/er/Scales.pdf")

	entry := s.show(t, id)
	requireNames(t, "files", tree(entry),
		"shelf 2:", "Scales.epub", "Scales.pdf", "shelf 2:", "Scales.epub",
		"Shelf 10:", "Notes.txt", "Shelf 10:Disc", "1.mp3")
	requireNames(t, "files to read", readers(entry), "Scales.epub", "Scales.pdf", "Scales.epub")
}

func TestABookWithoutAFileToReadItIsAPaperBook(t *testing.T) {
	t.Parallel()

	type file struct{ kind, path string }

	track := file{"track", "Books/Scales/Disc/1.mp3"}

	for _, tc := range []struct {
		name    string
		files   []file
		change  string // of the entry or its files
		readers []string
		paper   bool
	}{
		{"no file at all", nil, "", nil, true},
		{"only companions", []file{track, {"document", "Books/Scales/Notes.txt"}}, "", nil, true},
		{"a PDF in a subfolder", []file{
			track, {"document", "Books/Scales/Sheets/1.pdf"},
		}, "", nil, true},
		{"all files in one subfolder", []file{
			{"track", "Books/Scales/CD/01.mp3"}, {"document", "Books/Scales/CD/booklet.pdf"},
		}, "", nil, true},
		{"only PDFs in a subfolder", []file{
			{"document", "Books/Scales/Sheets/1.pdf"}, {"document", "Books/Scales/Sheets/2.pdf"},
		}, "", nil, true},
		{"a PDF that is the book", []file{{"document", "Books/Scales.pdf"}}, "", []string{"Scales.pdf"}, false},
		{"a PDF in its folder", []file{track, {"document", "Books/Scales/Scales.PDF"}}, "", []string{"Scales.PDF"}, false},
		{"an e-book in a subfolder", []file{
			track, {"ebook", "Books/Scales/Text/Scales.epub"},
		}, "", []string{"Scales.epub"}, false},
		{
			"an e-book that is missing",
			[]file{{"ebook", "Books/Scales.epub"}},
			`UPDATE files SET missing_since = now() WHERE entry_id = $1`,
			[]string{"Scales.epub"},
			false,
		},
		{
			"a paper copy beside the file",
			[]file{{"ebook", "Books/Scales.epub"}},
			`UPDATE entries SET paper = true WHERE id = $1`,
			[]string{"Scales.epub"},
			true,
		},
		{
			"a course, whatever was said about paper",
			[]file{{"document", "Books/Scales/Scales.pdf"}},
			`UPDATE entries SET own_kind = 'course', paper = true WHERE id = $1`,
			nil, false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newShelf(t)
			id := s.entry(t, s.mine, "book", "", "Scales", "")

			for _, f := range tc.files {
				s.file(t, s.mine, id, f.kind, f.path)
			}

			if tc.change != "" {
				s.exec(t, tc.change, id)
			}

			entry := s.show(t, id)
			requireNames(t, "files to read", readers(entry), tc.readers...)

			if entry.Paper != tc.paper {
				t.Errorf("paper = %t, want %t", entry.Paper, tc.paper)
			}
		})
	}
}

func TestAnEntryShowsTheCorrectionsOrElseWhatWasRead(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	read := library.Entry{
		Kind: "tab", Title: "Read", Person: "Jane Example", Description: "Read, too.", Guessed: true,
	}

	for _, tc := range []struct {
		name   string
		change string
		want   func(*library.Entry)
	}{
		{"no correction", `kind = kind`, func(*library.Entry) {}},
		{
			"all corrected", `own_kind = 'video', own_title = 'Right', own_person = '', own_description = ''`,
			func(e *library.Entry) {
				*e = library.Entry{Kind: "video", Title: "Right"}
			},
		},
		{"only the title", `own_title = 'Right'`, func(e *library.Entry) { e.Title = "Right" }},
		{"only the person", `own_person = 'Joe'`, func(e *library.Entry) { e.Person = "Joe" }},
		{"the title, and no person is known", `own_title = 'Right', person = ''`, func(e *library.Entry) {
			e.Title, e.Person, e.Guessed = "Right", "", false
		}},
		{"said by the file", `guessed = false`, func(e *library.Entry) { e.Guessed = false }},
		{"added by hand", `kind = 'book', by_hand = true, paper = true`, func(e *library.Entry) {
			e.Kind, e.ByHand, e.Paper, e.OwnPaper = "book", true, true, true
		}},
		{"shared", `owner_id = NULL`, func(e *library.Entry) { e.Shared = true }},
	} {
		id := s.entry(t, s.mine, read.Kind, read.Person, read.Title, read.Description)
		s.exec(t, `UPDATE entries SET `+tc.change+` WHERE id = $1`, id)

		want := read
		tc.want(&want)
		want.ID = id

		if got := s.show(t, id); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", tc.name, got, want)
		}
	}
}

func TestAnEntryOfAnotherUserIsAsOneThatDoesNotExist(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	entries := library.NewEntries(store.NewDB(s.pool))

	for name, id := range map[string]uuid.UUID{
		"another user's": s.entry(t, s.theirs, "book", "", "Scales", "", "Books/Scales/Scales.pdf"),
		"none":           uuid.NewV7(),
	} {
		if got, err := entries.Entry(t.Context(), s.owner, id); !errors.Is(err, library.ErrEntryNotFound) ||
			!reflect.DeepEqual(got, library.Entry{}) {
			t.Errorf("%s: %+v, %v, want nothing and ErrEntryNotFound", name, got, err)
		}
	}

	id := s.entry(t, s.shared, "book", "", "Chords", "", "Books/Chords/Chords.pdf")
	requireNames(t, "files of a shared entry", tree(s.show(t, id)), "Guitar:", "Chords.pdf")
}
