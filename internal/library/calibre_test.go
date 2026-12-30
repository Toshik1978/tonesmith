package library_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove a library of Calibre: that it is connected with a tag (003/FR-004), what becomes of its
// books and of their corrections (003/FR-008, 003/FR-009, 003/FR-016), that names with an underscore count
// (003/FR-010), and that nothing of it stays with those who no longer see it (003/FR-025, 003/SC-008).

const guitar = "Guitar"

func chords() testutil.CalibreBook {
	return testutil.CalibreBook{
		UUID:        "u-chords",
		Title:       "Chords",
		Authors:     []string{"Example| Ann", "Bob Sample"},
		Tags:        []string{"Theory", guitar},
		Description: `<p>About <b>chords</b></p><script>alert("x")</script><p>Twice &amp; more</p>`,
		Formats:     []string{"PDF", "EPUB"},
	}
}

func scales() testutil.CalibreBook {
	return testutil.CalibreBook{
		UUID: "u-scales", Title: "Scales", Authors: []string{"Cy Placeholder"}, Tags: []string{guitar},
		Formats: []string{"PDF"},
	}
}

func cooking() testutil.CalibreBook {
	return testutil.CalibreBook{
		UUID:    "u-cooking",
		Title:   "Cooking",
		Tags:    []string{"Kitchen"},
		Formats: []string{"PDF"},
	}
}

// calibre writes the database of the folder "Ada", and the files of these books that are not there yet. Each has its
// path as its content.
func (f *fixture) calibre(t *testing.T, books ...testutil.CalibreBook) {
	t.Helper()

	for i := range books {
		for _, format := range books[i].Formats {
			path := books[i].Path(map[string]string{"PDF": "pdf", "EPUB": "epub"}[format])
			if _, err := os.Stat(f.file(path)); err != nil {
				f.write(t, path, path)
			}
		}
	}

	testutil.CalibreDatabase(t, f.path("Ada"), books...)
}

func (f *fixture) tryConnectTagged(path, tag string) (library.Library, error) {
	connected, err := f.libraries.Connect(context.Background(), f.admin, library.ConnectInput{
		OwnerID: f.owner, Name: "Guitar", Path: path, Tag: tag,
	}, adminClient())
	if err != nil {
		return library.Library{}, fmt.Errorf("Connect: %w", err)
	}

	return connected, nil
}

// calibreOf returns a fixture whose administrator has a library of Calibre with these books, which was read.
func calibreOf(t *testing.T, books ...testutil.CalibreBook) (*fixture, uuid.UUID) {
	t.Helper()

	f := newFixture(t, "Ada", "Bob")
	f.owner = f.admin
	f.calibre(t, books...)

	connected, err := f.tryConnectTagged(f.path("Ada"), guitar)
	if err != nil {
		t.Fatal(err)
	}

	<-f.enqueued
	f.read(t, connected.ID, "ready")

	return f, connected.ID
}

// joinFolder connects the folder "Bob" with one track, for everyone or for the administrator, and joins it to the entry
// with this title. It returns the library.
func (f *fixture) joinFolder(t *testing.T, title string, isShared bool) uuid.UUID {
	t.Helper()

	f.write(t, "../Bob/Extra/a.mp3", "sound")

	id := f.connect(t, f.path("Bob")).ID
	<-f.enqueued

	if isShared {
		f.share(t, id)
	}

	f.readAny(t, id)
	f.decideShared(t, id, "Extra", library.ChoiceEntry, f.entryID(t, title))

	return id
}

// requireBooks requires these entries, each as "person|title|correction|files", in which a missing file ends with "?".
func (f *fixture) requireBooks(t *testing.T, when string, want ...string) {
	t.Helper()

	requireNames(t, "entries "+when, f.rows(t, `SELECT concat_ws('|', person, title, coalesce(own_title, ''),
		coalesce((SELECT string_agg(path || CASE WHEN missing_since IS NULL THEN '' ELSE '?' END, ', '
			ORDER BY path COLLATE "C") FROM files WHERE entry_id = entries.id), '')) FROM entries`), want...)
}

// requireAsked requires that one reading was asked for since the last time, of the library id.
func (f *fixture) requireAsked(t *testing.T, id uuid.UUID) {
	t.Helper()

	select {
	case got := <-f.enqueued:
		if got != id || len(f.enqueued) != 0 {
			t.Errorf("a reading of %s and %d more were asked for, want one of %s", got, len(f.enqueued), id)
		}
	default:
		t.Errorf("no reading was asked for, want one of %s", id)
	}
}

func (f *fixture) fingerprint(t *testing.T) string {
	t.Helper()

	fingerprints := f.rows(t, `SELECT fingerprint FROM libraries WHERE kind = 'calibre'`)
	if len(fingerprints) != 1 {
		t.Fatalf("%d libraries of Calibre, want 1", len(fingerprints))
	}

	return fingerprints[0]
}

const (
	chordsBook = "Example, Ann, Bob Sample|Chords||Chords/Chords.epub, Chords/Chords.pdf"
	scalesBook = "Cy Placeholder|Scales||Scales/Scales.pdf"
)

func TestACalibreLibraryIsConnectedWithATagOfItsBooks(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada", "Plain", "Linked", "Damaged")
	f.calibre(t, chords(), cooking())
	symlink(t, f.file("metadata.db"), f.path("Linked/metadata.db"))
	f.write(t, "../Damaged/metadata.db", "no database")

	folders, err := f.libraries.Folders(t.Context(), f.root)
	if err != nil {
		t.Fatalf("Folders: %v", err)
	}

	// What a link leads to is not in the folder.
	want := []library.Folder{
		{Name: "Ada", Path: f.path("Ada"), Calibre: true},
		{Name: "Damaged", Path: f.path("Damaged"), Calibre: true},
		{Name: "Linked", Path: f.path("Linked")},
		{Name: "Plain", Path: f.path("Plain")},
	}
	if !slices.Equal(folders, want) {
		t.Errorf("folders = %+v, want %+v", folders, want)
	}

	for name, tc := range map[string]struct {
		folder, tag string
		want        error
	}{
		"without a tag":          {"Ada", "", library.ErrInvalidTag},
		"a tag in another case":  {"Ada", "guitar", library.ErrInvalidTag},
		"a tag of no book":       {"Ada", "Piano", library.ErrInvalidTag},
		"a damaged database":     {"Damaged", guitar, library.ErrCalibreUnreadable},
		"a plain folder":         {"Plain", guitar, library.ErrInvalidTag},
		"a link to the database": {"Linked", guitar, library.ErrInvalidTag},
	} {
		if _, refusal := f.tryConnectTagged(f.path(tc.folder), tc.tag); !errors.Is(refusal, tc.want) {
			t.Errorf("%s: Connect = %v, want %v", name, refusal, tc.want)
		}
	}

	connected, err := f.tryConnectTagged(f.path("Ada"), guitar)
	if err != nil {
		t.Fatal(err)
	}

	if connected.Kind != library.KindCalibre || connected.Tag != guitar || connected != f.list(t)[0] {
		t.Errorf("connected = %+v, listed as %+v, want Calibre with the tag", connected, f.list(t))
	}
}

func TestTheTagsOfACalibreLibraryAreListedWithTheirBooks(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada/Chords", "Untagged", "Damaged", "Plain/In")
	f.calibre(t, chords(), scales(), cooking())
	testutil.CalibreDatabase(t, f.path("Untagged"), testutil.CalibreBook{UUID: "u", Title: "Untagged"})
	testutil.CalibreDatabase(t, f.path("Plain/In"), chords())
	f.write(t, "../Damaged/metadata.db", "no database")

	want := []library.Tag{{Name: guitar, Books: 2}, {Name: "Kitchen", Books: 1}, {Name: "Theory", Books: 1}}

	requireTags := func(when string) {
		if got, err := f.libraries.Tags(t.Context(), f.path("Ada")); err != nil || !slices.Equal(got, want) {
			t.Errorf("Tags %s = %+v, %v, want %+v", when, got, err, want)
		}
	}
	requireTags("before it is connected")

	if _, err := f.tryConnectTagged(f.path("Ada"), guitar); err != nil {
		t.Fatal(err)
	}

	requireTags("of a connected library")
	f.connect(t, f.path("Plain"))

	if got, err := f.libraries.Tags(t.Context(), f.path("Untagged")); err != nil || len(got) != 0 {
		t.Errorf("Tags of books without one = %+v, %v, want none", got, err)
	}

	for path, want := range map[string]error{
		f.path("Damaged"):    library.ErrCalibreUnreadable,
		f.path("Untagged/x"): library.ErrFolderNotFound,
		f.path("Ada/Chords"): library.ErrFolderNotFound,
		f.path("Plain"):      library.ErrFolderNotFound,
		f.path("Plain/In"):   library.ErrFolderNotFound,
		f.outside:            library.ErrFolderNotFound,
	} {
		if _, err := f.libraries.Tags(t.Context(), path); !errors.Is(err, want) {
			t.Errorf("Tags of %s = %v, want %v", path, err, want)
		}
	}
}

func TestTheBooksWithTheTagAreRead(t *testing.T) {
	t.Parallel()

	paper := testutil.CalibreBook{UUID: "u-paper", Title: "Paper", Tags: []string{guitar}}
	again := scales()
	again.Title = "The same again"

	f := newFixture(t, "Ada")
	f.calibre(t, chords(), scales(), again, cooking(), paper)

	// Its names come from Calibre, not from the file.
	f.write(t, "Scales/Scales.pdf", testutil.PDF(said("Said")))

	before := snapshot(t, f.path("Ada"))

	connected, err := f.tryConnectTagged(f.path("Ada"), guitar)
	if err != nil {
		t.Fatal(err)
	}

	f.read(t, connected.ID, "ready")

	requireNames(t, "entries", f.rows(t, `SELECT concat_ws('|', kind, person, title, guessed, description, owner_id)
		FROM entries`),
		"book|Cy Placeholder|Scales|f||"+f.owner.String(),
		"book|Example, Ann, Bob Sample|Chords|f|About chords\nTwice & more|"+f.owner.String(),
		"book||Paper|f||"+f.owner.String())
	f.requireBooks(t, "with their files", scalesBook, chordsBook, "|Paper||")
	requireNames(t, "kinds and titles of files", f.rows(t, `SELECT kind || title FROM files`),
		"document", "document", "ebook")

	if got := f.list(t)[0]; got.Files != 3 || got.UnreadableFiles != 1 || got.LastReadAt == nil {
		t.Errorf("library = %+v, want 3 files, and the book with the UUID of another one skipped", got)
	}

	if !maps.Equal(before, snapshot(t, f.path("Ada"))) {
		t.Error("the reading changed the folder")
	}

	for _, name := range []string{f.root, guitar, "Chords", "Placeholder", "Paper", "u-scales"} {
		if f.capture.Contains(name) {
			t.Errorf("the log holds %q:\n%s", name, f.capture.String())
		}
	}
}

func TestACalibreLibraryIsNotListedWhileItIsUnchanged(t *testing.T) {
	t.Parallel()

	f, id := calibreOf(t, chords(), scales())
	before, fingerprint := f.versions(t), f.fingerprint(t)

	// Only a listing would notice that.
	f.remove(t, "Scales/Scales.pdf")
	f.clock.Advance(time.Hour)
	f.read(t, id, "ready")

	requireNames(t, "files and entries", f.versions(t), before...)

	if got := f.list(t)[0]; !got.LastReadAt.Equal(connectedAt().Add(time.Hour)) || fingerprint == "" ||
		f.fingerprint(t) != fingerprint {
		t.Errorf("library = %+v with the fingerprint %q, want it read now with %q", got, f.fingerprint(t), fingerprint)
	}
}

// Nothing in the database tells that a file arrived late, came back or may be read now.
func TestAFileOfCalibreThatWasNotThereIsLookedForAgain(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		change func(t *testing.T, f *fixture)
		heal   func(t *testing.T, f *fixture)
		until  string
	}{
		"it arrives late": {
			func(t *testing.T, f *fixture) { t.Helper(); f.remove(t, "Scales/Scales.pdf") },
			func(t *testing.T, f *fixture) { t.Helper(); f.write(t, "Scales/Scales.pdf", "late") },
			"Cy Placeholder|Scales||",
		},
		"it may not be read": {
			func(t *testing.T, f *fixture) { t.Helper(); lock(t, f.file("Scales/Scales.pdf")) },
			func(t *testing.T, f *fixture) {
				t.Helper()

				if err := os.Chmod(f.file("Scales/Scales.pdf"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			"Cy Placeholder|Scales||",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if os.Geteuid() == 0 {
				t.Skip("root may read everything")
			}

			f := newFixture(t, "Ada")
			f.calibre(t, chords(), scales())
			tc.change(t, f)

			connected, err := f.tryConnectTagged(f.path("Ada"), guitar)
			if err != nil {
				t.Fatal(err)
			}

			f.read(t, connected.ID, "ready")
			f.requireBooks(t, "without the file", tc.until, chordsBook)

			if got := f.list(t)[0].UnreadableFiles; got != 1 {
				t.Errorf("%d files could not be read, want 1", got)
			}

			tc.heal(t, f)
			f.read(t, connected.ID, "ready")
			f.requireBooks(t, "with the file", scalesBook, chordsBook)

			if got := f.list(t)[0].UnreadableFiles; got != 0 || f.fingerprint(t) == "" {
				t.Errorf("%d files could not be read, want 0 and a fingerprint", got)
			}
		})
	}

	t.Run("it comes back", func(t *testing.T) {
		t.Parallel()

		f, id := calibreOf(t, scales())
		f.move(t, "Scales/Scales.pdf", "away")
		f.calibre(t) // writes no file
		testutil.CalibreDatabase(t, f.path("Ada"), scales())
		f.read(t, id, "ready")
		f.requireBooks(t, "without the file", scalesBook+"?")

		f.move(t, "away", "Scales/Scales.pdf")
		f.read(t, id, "ready")
		f.requireBooks(t, "with the file", scalesBook)
	})
}

// Calibre itself makes such names, for a title in quotation marks for example.
func TestFilesOfCalibreCountWhateverTheirNamesBeginWith(t *testing.T) {
	t.Parallel()

	book := scales()
	book.Folder = "_Quoted/.Scales"
	f, _ := calibreOf(t, book)

	f.requireBooks(t, "after a reading", "Cy Placeholder|Scales||_Quoted/.Scales/Scales.pdf")
}

func TestABookOfCalibreFollowsItsLibrary(t *testing.T) {
	t.Parallel()

	changed := scales()
	changed.Title, changed.Folder, changed.Authors = "New Scales", "Scales", nil
	untagged := scales()
	untagged.Tags = []string{"Kitchen"}
	fileless := scales()
	fileless.Formats = nil

	const joined = ", Scales/Scales.pdf"

	for name, tc := range map[string]struct {
		change func(t *testing.T, f *fixture)
		// The entry of the book as it was, corrected, and with a folder of another library; empty when it is gone.
		plain, corrected, joined string
	}{
		"changed": {
			func(t *testing.T, f *fixture) {
				t.Helper()
				f.move(t, "Scales/Scales.pdf", "Scales/New Scales.pdf")
				f.calibre(t, chords(), changed)
			},
			"|New Scales||Scales/New Scales.pdf", "|New Scales|Mine|Scales/New Scales.pdf",
			"|New Scales||Extra/a.mp3, Scales/New Scales.pdf",
		},
		"moved to another folder": {
			func(t *testing.T, f *fixture) {
				t.Helper()
				f.move(t, "Scales", "Elsewhere")

				moved := scales()
				moved.Folder = "Elsewhere"
				f.calibre(t, chords(), moved)
			},
			"Cy Placeholder|Scales||Elsewhere/Scales.pdf", "Cy Placeholder|Scales|Mine|Elsewhere/Scales.pdf",
			"Cy Placeholder|Scales||Elsewhere/Scales.pdf, Extra/a.mp3",
		},
		"deleted": {
			func(t *testing.T, f *fixture) { t.Helper(); f.calibre(t, chords()) },
			scalesBook + "?", "Cy Placeholder|Scales|Mine|Scales/Scales.pdf?",
			"Cy Placeholder|Scales||Extra/a.mp3" + joined + "?",
		},
		"without the tag": {
			func(t *testing.T, f *fixture) { t.Helper(); f.calibre(t, chords(), untagged) },
			"", "", "Cy Placeholder|Scales||Extra/a.mp3",
		},
		"without its format": {
			func(t *testing.T, f *fixture) { t.Helper(); f.calibre(t, chords(), fileless) },
			scalesBook + "?", "Cy Placeholder|Scales|Mine|Scales/Scales.pdf?",
			"Cy Placeholder|Scales||Extra/a.mp3" + joined + "?",
		},
	} {
		for how, want := range map[string]string{"plain": tc.plain, "corrected": tc.corrected, "joined": tc.joined} {
			t.Run(name+", "+how, func(t *testing.T) {
				t.Parallel()

				f, id := calibreOf(t, chords(), scales())
				before := f.entryID(t, "Scales")

				switch how {
				case "corrected":
					f.exec(t, `UPDATE entries SET own_title = 'Mine' WHERE id = $1`, before)
				case "joined":
					f.joinFolder(t, "Scales", false)
				}

				tc.change(t, f)

				for _, when := range []string{"after a reading", "after another one"} {
					f.readAny(t, id)

					books := []string{chordsBook}
					if want != "" {
						books = append(books, want)
					}

					got := f.rows(t, `SELECT id::text FROM entries WHERE title <> 'Chords'`)
					if want != "" && !slices.Equal(got, []string{before.String()}) {
						t.Errorf("the entry of the book is %q %s, want %s", got, when, before)
					}

					requireSame(t, f, when, books)
				}
			})
		}
	}
}

// requireSame is requireBooks for entries in any order.
func requireSame(t *testing.T, f *fixture, when string, want []string) {
	t.Helper()

	rows := f.rows(t, `SELECT unnest($$`+pgArray(want)+`$$::text[])`)
	f.requireBooks(t, when, rows...)
}

func pgArray(texts []string) string {
	return `{"` + strings.Join(texts, `","`) + `"}`
}

func TestABookWithoutFilesGoesWhenCalibreHasItNoMore(t *testing.T) {
	t.Parallel()

	paper := scales()
	paper.Formats = nil
	f, id := calibreOf(t, chords(), paper)
	f.requireBooks(t, "before", "Cy Placeholder|Scales||", chordsBook)

	f.calibre(t, chords())
	f.read(t, id, "ready")
	f.requireBooks(t, "after", chordsBook)
}

// A book that is deleted in Calibre and added again has another UUID there.
func TestABookOfCalibreWithAnotherUUIDKeepsItsEntry(t *testing.T) {
	t.Parallel()

	t.Run("with corrections and joined files", func(t *testing.T) {
		t.Parallel()

		f, id := calibreOf(t, chords(), scales())
		f.joinFolder(t, "Scales", false)
		f.exec(t, `UPDATE entries SET own_title = 'Mine' WHERE title = 'Scales'`)
		before := f.entryID(t, "Scales")

		again := scales()
		again.UUID, again.Folder = "u-again", "Again"
		f.move(t, "Scales", "Again")
		f.calibre(t, chords(), again)
		f.readAny(t, id)

		f.requireBooks(t, "after", "Cy Placeholder|Scales|Mine|Again/Scales.pdf, Extra/a.mp3", chordsBook)

		if after := f.entryID(t, "Scales"); after != before {
			t.Errorf("entry = %s, want %s", after, before)
		}
	})

	t.Run("the first of two that could take it", func(t *testing.T) {
		t.Parallel()

		one, two := scales(), chords()
		one.Folder, one.Formats, one.Title = "A", []string{"PDF"}, "Late"
		two.Folder, two.Formats, two.Title = "B", []string{"EPUB"}, "Early"
		f, id := calibreOf(t, one, two)
		want := f.entryID(t, "Late")

		// Both files are formats of one book now. By their paths that of the entry "Late" comes first.
		merged := testutil.CalibreBook{
			UUID: "u-merged", Title: "Merged", Folder: "C", Tags: []string{guitar}, Formats: []string{"EPUB", "PDF"},
		}

		mkdir(t, f.file("C"))
		f.move(t, "A/Late.pdf", "C/Merged.epub")
		f.move(t, "B/Early.epub", "C/Merged.pdf")
		f.calibre(t, merged)
		f.read(t, id, "ready")

		f.requireBooks(t, "after", "|Merged||C/Merged.epub, C/Merged.pdf")

		if got := f.entryID(t, "Merged"); got != want {
			t.Errorf("entry = %s, want %s, whose file comes first", got, want)
		}
	})

	t.Run("not that of a book that Calibre still has", func(t *testing.T) {
		t.Parallel()

		f, id := calibreOf(t, chords())
		before := f.entryID(t, "Chords")

		// The PDF was of another book, and is one of its own now.
		left, split := chords(), scales()
		left.Formats = []string{"EPUB"}
		mkdir(t, f.file("Scales"))
		f.move(t, "Chords/Chords.pdf", "Scales/Scales.pdf")
		f.calibre(t, left, split)
		f.read(t, id, "ready")

		if after := f.entryID(t, "Chords"); after != before || f.entryID(t, "Scales") == before {
			t.Errorf("the entry of the book is %s, want it to stay %s", after, before)
		}
	})
}

func TestWhichBooksOfCalibreCanBeRemoved(t *testing.T) {
	t.Parallel()

	paper := testutil.CalibreBook{UUID: "u-paper", Title: "Paper", Tags: []string{guitar}}
	f, id := calibreOf(t, scales(), paper)
	entries := library.NewEntries(store.NewDB(f.pool))

	for _, title := range []string{"Paper", "Scales"} {
		if err := entries.Delete(t.Context(), f.owner, true, f.entryID(t, title)); !errors.Is(
			err, library.ErrEntryNotChangeable,
		) {
			t.Errorf("Delete of %s = %v, want ErrEntryNotChangeable", title, err)
		}
	}

	f.exec(t, `UPDATE entries SET own_title = 'Mine' WHERE title = 'Scales'`)
	f.move(t, "Scales", "away")
	testutil.CalibreDatabase(t, f.path("Ada"), scales(), paper)
	f.read(t, id, "ready")

	if err := entries.Delete(t.Context(), f.owner, true, f.entryID(t, "Scales")); err != nil {
		t.Errorf("Delete of a book whose files are missing: %v", err)
	}

	f.requireBooks(t, "after it was removed", "|Paper||")
	f.move(t, "away", "Scales")
	f.read(t, id, "ready")
	f.requireBooks(t, "after another reading", scalesBook, "|Paper||")
}

func TestTheTagOfACalibreLibraryChanges(t *testing.T) {
	t.Parallel()

	f, id := calibreOf(t, chords(), scales())
	f.exec(t, `UPDATE entries SET own_title = 'Mine'`)

	change := func(id uuid.UUID, tag string) error {
		return f.libraries.Change(t.Context(), f.admin, id, library.ChangeInput{Tag: &tag}, adminClient())
	}

	if err := change(id, guitar); err != nil || len(f.enqueued) != 0 || f.fingerprint(t) == "" {
		t.Errorf("the tag that it has: %v, with %d readings asked for, want no change", err, len(f.enqueued))
	}

	if err := change(id, "Piano"); !errors.Is(err, library.ErrInvalidTag) {
		t.Errorf("a tag of no book = %v, want ErrInvalidTag", err)
	}

	if err := change(id, "Theory"); err != nil {
		t.Fatalf("Change: %v", err)
	}

	f.requireAsked(t, id)

	if now := f.list(t)[0]; f.fingerprint(t) != "" || now.Tag != "Theory" || now.State != "new" {
		t.Errorf("library = %+v, want the new tag, no fingerprint and the state of one that was not read", now)
	}

	f.read(t, id, "ready")
	f.requireBooks(t, "with the new tag", "Example, Ann, Bob Sample|Chords|Mine|Chords/Chords.epub, Chords/Chords.pdf")

	if err := change(f.connect(t, f.path("Bob")).ID, guitar); !errors.Is(err, library.ErrInvalidTag) {
		t.Errorf("a tag for a folder = %v, want ErrInvalidTag", err)
	}
}

// kept returns each entry with everything that a user did to it, and its files.
func (f *fixture) kept(t *testing.T) []string {
	t.Helper()

	return f.rows(t, `SELECT concat_ws('|', id, title, own_title, paper, calibre_uuid, (SELECT string_agg(
		concat_ws(' ', id, path, missing_since), ', ' ORDER BY path) FROM files WHERE entry_id = entries.id)) FROM entries`)
}

// readWithoutTag reads the library id, of which Calibre has no book with the tag, and requires that this changes
// nothing but the state.
func (f *fixture) readWithoutTag(t *testing.T, id uuid.UUID) {
	t.Helper()

	before := f.versions(t)
	f.clock.Advance(time.Hour)
	f.readAny(t, id)
	requireNames(t, "files and entries", f.versions(t), before...)
	requireNames(t, "the library", f.rows(t, `SELECT concat_ws('|', state, skipped_files, last_read_at < '`+
		f.clock.Now().Format(time.RFC3339)+`') FROM libraries WHERE kind = 'calibre'`), "no_tagged_books|0|t")
}

// Renaming a tag is one step in Calibre, and takes nothing that a user did (003/FR-016).
func TestATagThatIsRenamedInCalibreKeepsItsBooks(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"Guitar books", "guitar"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			paper := testutil.CalibreBook{UUID: "u-paper", Title: "Paper", Tags: []string{guitar}}
			f, id := calibreOf(t, chords(), scales(), paper)
			f.joinFolder(t, "Scales", false)
			f.exec(t, `UPDATE entries SET own_title = 'Mine', paper = true`)
			before := f.kept(t)

			books := []testutil.CalibreBook{chords(), scales(), paper}
			for i := range books {
				books[i].Tags = []string{name}
			}

			f.calibre(t, books...)
			f.readWithoutTag(t, id)
			f.readWithoutTag(t, id)

			logged := f.logged("library without tagged books")
			if len(logged) != 1 || logged[0]["library_id"] != id.String() || f.capture.Contains(name) {
				t.Errorf("logged %v, want one entry that names only the library:\n%s", logged, f.capture.String())
			}

			err := f.libraries.Change(t.Context(), f.admin, id, library.ChangeInput{Tag: &name}, adminClient())
			if err != nil {
				t.Fatalf("Change: %v", err)
			}

			f.readAny(t, id)
			requireNames(t, "entries with the new tag", f.kept(t), before...)
			requireNames(t, "the state", f.rows(t, `SELECT state FROM libraries WHERE kind = 'calibre'`), "ready")
		})
	}
}

func TestAnotherDatabaseOfCalibreTakesNoBook(t *testing.T) {
	t.Parallel()

	for name, others := range map[string][]testutil.CalibreBook{"an empty one": nil, "another one": {cooking()}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			paper := testutil.CalibreBook{UUID: "u-paper", Title: "Paper", Tags: []string{guitar}}
			f, id := calibreOf(t, scales(), paper)
			f.exec(t, `UPDATE entries SET own_title = 'Mine', paper = true`)
			before := f.kept(t)

			// Kept beside, so that the other one is written later than it.
			if err := os.Link(f.file("metadata.db"), f.file("away")); err != nil {
				t.Fatal(err)
			}

			testutil.CalibreDatabase(t, f.path("Ada"), others...)
			f.readWithoutTag(t, id)

			f.move(t, "away", "metadata.db")
			f.read(t, id, "ready")
			requireNames(t, "entries with the old database", f.kept(t), before...)
		})
	}
}

// changeUnderway starts a reading that looked the library up, and does change before it goes on.
func (f *fixture) changeUnderway(t *testing.T, id uuid.UUID, change string) error {
	t.Helper()

	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err = tx.Exec(t.Context(), change); err != nil {
		t.Fatalf("%s: %v", change, err)
	}

	done := make(chan error, 1)
	go func() { done <- f.readings.Read(context.WithoutCancel(t.Context()), id) }()

	f.awaitBlocked(t)

	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	return <-done
}

// awaitBlocked waits until a reading waits for the row of its library.
func (f *fixture) awaitBlocked(t *testing.T) {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if len(f.rows(t, `SELECT pid::text FROM pg_stat_activity WHERE datname = current_database()
			AND wait_event_type = 'Lock' AND query LIKE '%UPDATE libraries SET state%'`)) > 0 {
			return
		}
	}

	t.Fatal("the reading never waited for the library")
}

func TestAReadingStartsAgainWhenTheTagChanges(t *testing.T) {
	t.Parallel()

	f, id := calibreOf(t, chords(), scales())

	if err := f.changeUnderway(t, id, `UPDATE libraries SET tag = 'Theory', fingerprint = ''`); err != nil {
		t.Fatalf("Read: %v", err)
	}

	f.requireBooks(t, "with the new tag", chordsBook)
	f.requireState(t, "ready")

	if f.fingerprint(t) == "" {
		t.Error("the second reading, with the new tag, stored no fingerprint")
	}
}

// At the second change it stops: the job tries again later.
func TestAReadingDoesNotStartAgainForever(t *testing.T) {
	t.Parallel()

	f, id := calibreOf(t, chords(), scales())
	before := f.versions(t)

	// Each reading changes the tag for the next one.
	f.exec(t, `UPDATE libraries SET fingerprint = ''`)
	f.exec(t, `CREATE FUNCTION retag() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN NEW.tag := CASE OLD.tag WHEN 'Guitar' THEN 'Theory' ELSE 'Guitar' END; RETURN NEW; END $$`)
	f.exec(t, `CREATE TRIGGER retag BEFORE UPDATE OF state ON libraries FOR EACH ROW
		WHEN (NEW.state = 'reading') EXECUTE FUNCTION retag()`)

	if err := f.readings.Read(t.Context(), id); err == nil {
		t.Error("Read = nil, want an error, so that the job is tried again")
	}

	requireNames(t, "files and entries", f.versions(t), before...)
	f.requireState(t, "ready")
}

func TestACalibreLibraryThatCannotBeReadKeepsEverything(t *testing.T) {
	t.Parallel()

	alter := func(statement string) func(t *testing.T, f *fixture) {
		return func(t *testing.T, f *fixture) {
			t.Helper()
			f.calibre(t, chords())

			db, err := sql.Open("sqlite", f.file("metadata.db"))
			if err != nil {
				t.Fatal(err)
			}

			// One connection holds what it did until the test ends.
			db.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = db.Close() })

			if _, err = db.ExecContext(context.Background(), statement); err != nil {
				t.Fatal(err)
			}
		}
	}

	for name, tc := range map[string]struct {
		spoil func(t *testing.T, f *fixture)
		state string
	}{
		"missing": {func(t *testing.T, f *fixture) { t.Helper(); f.remove(t, "metadata.db") }, "unreachable"},
		"a link": {func(t *testing.T, f *fixture) {
			t.Helper()
			f.move(t, "metadata.db", "other.db")
			symlink(t, f.file("other.db"), f.file("metadata.db"))
		}, "unreachable"},
		"no database":       {func(t *testing.T, f *fixture) { t.Helper(); f.write(t, "metadata.db", "none") }, "unreachable"},
		"busy":              {alter(`BEGIN EXCLUSIVE`), "unreachable"},
		"damaged":           {alter(`DROP TABLE comments`), "failed"},
		"needs to be saved": {alter(`PRAGMA journal_mode = WAL`), "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := calibreOf(t, chords(), scales())
			before, readAt := f.versions(t), *f.list(t)[0].LastReadAt
			tc.spoil(t, f)
			f.clock.Advance(time.Hour)

			err := f.readings.Read(t.Context(), id)
			if (err != nil) != (tc.state == "failed") {
				t.Errorf("Read = %v", err)
			}

			f.requireState(t, tc.state)
			requireNames(t, "files and entries", f.versions(t), before...)

			if got := *f.list(t)[0].LastReadAt; !got.Equal(readAt) {
				t.Errorf("last read at %v, want %v", got, readAt)
			}

			for _, name := range []string{f.root, "Ada", "metadata", "Chords", "comments"} {
				if f.capture.Contains(name) || err != nil && strings.Contains(err.Error(), name) {
					t.Errorf("the log or the error holds %q: %v\n%s", name, err, f.capture.String())
				}
			}
		})
	}
}

func TestNothingIsDecidedAboutACalibreLibrary(t *testing.T) {
	t.Parallel()

	f, id := calibreOf(t, chords())
	before := f.versions(t)

	decision := library.Decision{Library: id, Path: "Chords", Choice: library.ChoiceLeftOut}
	if _, err := f.placements().Decide(t.Context(), f.owner, true, decision); !errors.Is(
		err, library.ErrLibraryOfCalibre,
	) {
		t.Errorf("Decide = %v, want ErrLibraryOfCalibre", err)
	}

	err := f.placements().Undo(t.Context(), f.owner, true, id, "Chords", false)
	if !errors.Is(err, library.ErrLibraryOfCalibre) {
		t.Errorf("Undo = %v, want ErrLibraryOfCalibre", err)
	}

	// Nobody else learns that there is such a library.
	_, err = f.placements().Decide(t.Context(), f.newUser(t), false, decision)
	if !errors.Is(err, library.ErrPlaceNotFound) {
		t.Errorf("Decide of another user = %v, want ErrPlaceNotFound", err)
	}

	requireNames(t, "files and entries", f.versions(t), before...)

	page, err := f.placements().Unsorted(t.Context(), f.owner, true, "", 10)
	if err != nil || page.Total != 0 || page.Libraries != 0 {
		t.Errorf("Unsorted = %+v, %v, want nothing to sort and no library to sort", page, err)
	}

	for _, folder := range f.shown(t, f.entryID(t, "Chords")).Folders {
		if len(folder.Places) != 0 {
			t.Errorf("places = %+v, want none", folder.Places)
		}
	}
}

// The layout of folders says nothing about a library of Calibre, in which a folder has the name of an author.
func TestABookOfCalibreIsShownAndFound(t *testing.T) {
	t.Parallel()

	book, paper := scales(), testutil.CalibreBook{UUID: "u-paper", Title: "Paper", Tags: []string{guitar}}
	book.Folder = "Courses/Scales (1)"
	f, _ := calibreOf(t, book, paper)

	shown := f.shown(t, f.entryID(t, "Scales"))
	if got := readers(shown); !slices.Equal(got, []string{"Scales.pdf"}) || shown.Paper || shown.Kind != "book" {
		t.Errorf("the book is %+v, want it read with its PDF", shown)
	}

	if shown = f.shown(t, f.entryID(t, "Paper")); !shown.Paper || shown.ByHand || len(shown.Folders) != 0 {
		t.Errorf("the book without formats is %+v, want a paper book", shown)
	}

	for _, text := range []string{"placeholder", "scales", "paper"} {
		if found := f.found(t, text); len(found) != 1 {
			t.Errorf("found %q by %q, want one book", found, text)
		}
	}
}

// A format that Calibre has no more is missing at its old place, and the other one still reads the book.
func TestABookOfCalibreIsReadWithEachOfItsFiles(t *testing.T) {
	t.Parallel()

	f, id := calibreOf(t, scales())

	moved := scales()
	moved.Folder = "Elsewhere"
	f.write(t, "Elsewhere/Scales.pdf", "another edition")
	testutil.CalibreDatabase(t, f.path("Ada"), moved)
	f.read(t, id, "ready")

	shown := f.shown(t, f.entryID(t, "Scales"))
	if got := readers(shown); !slices.Equal(got, []string{"Scales.pdf", "Scales.pdf"}) || shown.Paper {
		t.Errorf("the book is %+v, want it read with its PDFs", shown)
	}
}

// Calibre has the book also when the folder that was joined to it is gone.
func TestABookOfCalibreOutlivesWhatWasJoinedToIt(t *testing.T) {
	t.Parallel()

	paper := scales()
	paper.Formats = nil

	for name, change := range map[string]func(t *testing.T, f *fixture, joined uuid.UUID){
		"disconnected": func(t *testing.T, f *fixture, joined uuid.UUID) {
			t.Helper()

			if err := f.libraries.Disconnect(t.Context(), f.admin, joined, adminClient()); err != nil {
				t.Fatalf("Disconnect: %v", err)
			}
		},
		"shared": func(t *testing.T, f *fixture, joined uuid.UUID) { t.Helper(); f.share(t, joined) },
		"left out": func(t *testing.T, f *fixture, joined uuid.UUID) {
			t.Helper()
			f.decideShared(t, joined, "Extra", library.ChoiceLeftOut)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, _ := calibreOf(t, paper)
			joined := f.joinFolder(t, "Scales", false)
			f.exec(t, `UPDATE entries SET own_title = 'Mine' WHERE title = 'Scales'`)

			change(t, f, joined)
			f.requireBooks(t, "after", "Cy Placeholder|Scales|Mine|")
		})
	}
}

// What another user sees and finds once a shared library of Calibre is no longer theirs to see.
func TestNothingOfCalibreStaysOnASharedEntry(t *testing.T) {
	t.Parallel()

	untagged := chords()
	untagged.Tags = nil

	for name, change := range map[string]func(t *testing.T, f *fixture, id uuid.UUID){
		"no longer shared": func(t *testing.T, f *fixture, id uuid.UUID) { t.Helper(); f.unshare(t, id) },
		"disconnected": func(t *testing.T, f *fixture, id uuid.UUID) {
			t.Helper()

			if err := f.libraries.Disconnect(t.Context(), f.admin, id, adminClient()); err != nil {
				t.Fatalf("Disconnect: %v", err)
			}
		},
		"without the tag": func(t *testing.T, f *fixture, id uuid.UUID) {
			t.Helper()
			testutil.CalibreDatabase(t, f.path("Ada"), untagged, scales())
			f.readAny(t, id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := calibreOf(t, chords(), scales())
			f.share(t, id)

			f.requireAsked(t, id)
			f.readAny(t, id)
			f.joinFolder(t, "Chords", true)

			entry := f.entryID(t, "Chords")
			f.owner = f.newUser(t)

			if got := f.shown(t, entry); got.Title != "Chords" || len(f.found(t, "chords")) != 1 {
				t.Errorf("before, another user sees %+v", got)
			}

			change(t, f, id)

			got := f.shown(t, entry)
			f.requireNothingFound(t, "chords", "example", "twice", "epub")
			requireNames(t, "entries of Calibre", f.rows(t, `SELECT title FROM entries
				WHERE title <> 'Scales' AND (calibre_library_id IS NOT NULL OR calibre_uuid IS NOT NULL)`))

			if got.Title != "Extra" || got.Person != "" || got.Description != "" || !got.Guessed ||
				!slices.Equal(tree(got), []string{"Guitar:", "a.mp3"}) {
				t.Errorf("after, another user sees %+v, want a book named after what is left", got)
			}
		})
	}
}

// requireNothingFound requires that the user finds nothing by any of these texts.
func (f *fixture) requireNothingFound(t *testing.T, texts ...string) {
	t.Helper()

	for _, text := range texts {
		if found := f.found(t, text); len(found) != 0 {
			t.Errorf("another user finds %q by %q", found, text)
		}
	}
}

func TestAChangeOfAudienceForgetsWhatCalibreSaid(t *testing.T) {
	t.Parallel()

	f, id := calibreOf(t, chords(), scales())
	f.exec(t, `UPDATE entries SET own_title = 'Mine'`)
	f.joinFolder(t, "Chords", false)
	other := f.newUser(t)

	if err := f.setAudience(id, other, false); err != nil {
		t.Fatal(err)
	}

	// The entry with files of another library stays with its owner, who knew its names.
	requireNames(t, "entries", f.rows(t, `SELECT concat_ws('|', owner_id = '`+f.owner.String()+`', person, title,
		own_title, description) FROM entries`), "t|Example, Ann, Bob Sample|Chords|Mine|")
	requireNames(t, "files", f.rows(t, `SELECT path FROM files`), "Extra/a.mp3")
	requireNames(t, "the library is as before its first reading", f.rows(t, `SELECT concat_ws('|', state, fingerprint,
		skipped_files, last_read_at, tag) FROM libraries WHERE kind = 'calibre'`), "new||0|Guitar")

	f.requireAsked(t, id)
	f.readAny(t, id)
	requireNames(t, "entries of the other user", f.rows(t, `SELECT concat_ws('|', title, own_title) FROM entries
		WHERE owner_id = '`+other.String()+`'`), "Chords", "Scales")
}

// The rows of the files are gone then, so what the reading compared is of no use.
func TestAReadingStartsAgainWhenTheAudienceChanges(t *testing.T) {
	t.Parallel()

	f, id := calibreOf(t, scales())
	other := f.newUser(t)

	err := f.changeUnderway(t, id, `WITH gone AS (DELETE FROM files), entry AS (DELETE FROM entries)
		UPDATE libraries SET fingerprint = '', state = 'new', owner_id = '`+other.String()+`'`)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	f.requireBooks(t, "after", scalesBook)
	requireNames(t, "owners", f.rows(t, `SELECT owner_id::text FROM entries`), other.String())
}
