package library_test

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what waits to be sorted (003/FR-015), that a user decides what a folder or a file is,
// that later readings keep to it and that it can be undone (003/FR-016), that nothing on the disk changes (003/FR-003),
// and that nobody sees or changes the decisions of another user (003/FR-025, 003/SC-008).

// sorted returns a fixture whose library was read with these files, which say nothing about themselves.
func sorted(t *testing.T, files ...string) (*fixture, uuid.UUID) {
	t.Helper()

	f := newFixture(t, "Ada")
	for _, file := range files {
		f.write(t, file, file)
	}

	id := f.connect(t, f.path("Ada")).ID
	f.read(t, id, "ready")

	return f, id
}

func (f *fixture) placements() *library.Placements { return library.NewPlacements(store.NewDB(f.pool)) }

func (f *fixture) decide(t *testing.T, id uuid.UUID, path, choice string, entry ...uuid.UUID) library.Placement {
	t.Helper()

	decision := library.Decision{Library: id, Path: path, Choice: choice}
	if len(entry) > 0 {
		decision.Entry = entry[0]
	}

	placement, err := f.placements().Decide(t.Context(), f.owner, false, decision)
	if err != nil {
		t.Fatalf("Decide that %q is %s: %v", path, choice, err)
	}

	return placement
}

func (f *fixture) undo(t *testing.T, id uuid.UUID, path string) {
	t.Helper()

	if err := f.placements().Undo(t.Context(), f.owner, false, id, path, false); err != nil {
		t.Fatalf("Undo of %q: %v", path, err)
	}
}

// waiting returns the paths that wait to be sorted.
func (f *fixture) waiting(t *testing.T) []string {
	t.Helper()

	page, err := f.placements().Unsorted(t.Context(), f.owner, false, "", 100)
	if err != nil {
		t.Fatalf("Unsorted: %v", err)
	}

	paths := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		paths = append(paths, item.Path)
	}

	return paths
}

// decisions returns the decisions of the user, each as "path: choice title".
func (f *fixture) decisions(t *testing.T) []string {
	t.Helper()

	page, err := f.placements().List(t.Context(), f.owner, false, "", 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	made := make([]string, 0, len(page.Placements))

	for _, placement := range page.Placements {
		line := placement.Path + ": " + placement.Choice
		if placement.Entry != nil {
			line += " " + placement.Entry.Title
		}

		made = append(made, line)
	}

	return made
}

// found returns what the search finds.
func (f *fixture) found(t *testing.T, text string) []string {
	t.Helper()

	page, err := library.NewSearch(store.NewDB(f.pool)).Find(
		t.Context(), f.owner, library.SearchQuery{Text: text, Size: 100},
	)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}

	return lines(page)
}

func (f *fixture) entryID(t *testing.T, title string) uuid.UUID {
	t.Helper()

	var id uuid.UUID
	if err := f.pool.QueryRow(t.Context(), `SELECT id FROM entries WHERE title = $1`, title).Scan(&id); err != nil {
		t.Fatalf("looking %q up: %v", title, err)
	}

	return id
}

func TestAFolderThatWaitsIsOneItem(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, songFile, "Old 10/a.gp", "Old 2/CD/10.mp3", "Old 2/CD/9.mp3", "Old 2/book.epub",
		"Old 2/disc.iso", "Old 2/clip.mp4", "Old 2/gone.pdf", "riff.gp", "Gone/a.gp", "Tracks/pack.zip")
	f.move(t, "Old 2/gone.pdf", "_gone.pdf")
	f.move(t, "Gone", "_gone")
	f.read(t, id, "ready")

	want := []library.UnsortedItem{
		{
			Library: id, LibraryName: "Guitar", Path: "Old 2", IsFolder: true,
			Files: map[string]int{"track": 2, "ebook": 1, "other": 1, "video": 1},
			Names: []string{"book.epub", "clip.mp4", "disc.iso"},
		},
		{
			Library: id, LibraryName: "Guitar", Path: "Old 10", IsFolder: true, Files: map[string]int{"tab": 1},
			Names: []string{"a.gp"},
		},
		{
			Library:     id,
			LibraryName: "Guitar",
			Path:        "riff.gp",
			Files:       map[string]int{"tab": 1},
			Names:       []string{"riff.gp"},
		},
	}

	got, cursor := make([]library.UnsortedItem, 0, len(want)), ""

	for range want {
		page, err := f.placements().Unsorted(t.Context(), f.owner, false, cursor, 1)
		if err != nil || page.Total != len(want) || len(page.Items) != 1 {
			t.Fatalf("a page of one item = %+v, %v, want one of %d", page, err, len(want))
		}

		got, cursor = append(got, page.Items...), page.NextCursor
	}

	if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) || cursor != "" {
		t.Errorf("waiting = %+v and the cursor %q\nwant %+v and none", got, cursor, want)
	}

	for _, invalid := range []string{"x", "eA"} {
		_, err := f.placements().Unsorted(t.Context(), f.owner, false, invalid, 1)
		_, listErr := f.placements().List(t.Context(), f.owner, false, invalid, 1)

		if !errors.Is(err, library.ErrInvalidCursor) || !errors.Is(listErr, library.ErrInvalidCursor) {
			t.Errorf("the cursor %q: %v and %v, want ErrInvalidCursor", invalid, err, listErr)
		}
	}
}

func TestAFolderBecomesWhatItsUserSays(t *testing.T) {
	t.Parallel()

	const folder, pdf, track = "Ann Example - Old", "Ann Example - Old/Old.pdf", "Ann Example - Old/CD/1.mp3"

	held := track + ", " + pdf
	book := "book|Grace Example|Chords|" + bookFile

	for choice, want := range map[string]struct {
		entries  []string
		decision string
	}{
		library.ChoiceBook:   {[]string{"book|Ann Example|Old|" + held, book}, " Old"},
		library.ChoiceCourse: {[]string{"course|Ann Example|Old|" + held, book}, " Old"},
		library.ChoiceEntry:  {[]string{"book|Grace Example|Chords|" + track + ", " + pdf + ", " + bookFile}, " Chords"},
		library.ChoiceSingle: {[]string{"document||Old|" + pdf, "track||1|" + track, book}, ""},
		library.ChoiceSongs: {
			[]string{"document||Old|" + pdf, "track|CD|1|" + track, book}, "",
		},
		library.ChoiceSong: {
			[]string{"document||" + folder + "|" + pdf, "track||" + folder + "|" + track, book}, "",
		},
		library.ChoiceLeftOut: {[]string{book}, ""},
	} {
		t.Run(choice, func(t *testing.T) {
			t.Parallel()

			f, id := sorted(t, pdf, track, bookFile)
			before := snapshot(t, f.path("Ada"))
			slices.Sort(want.entries)
			requireNames(t, "waiting at first", f.waiting(t), folder)

			f.decide(t, id, folder, choice, f.entryID(t, "Chords"))

			for _, when := range []string{"at once", "after a reading"} {
				requireNames(t, "entries "+when, f.entries(t), want.entries...)
				requireNames(t, "waiting "+when, f.waiting(t))
				requireNames(t, "decisions "+when, f.decisions(t), folder+": "+choice+want.decision)
				f.read(t, id, "ready")
			}

			f.undo(t, id, folder)

			for _, when := range []string{"undone", "undone, after a reading"} {
				requireNames(t, "entries "+when, f.entries(t), book)
				requireNames(t, "waiting "+when, f.waiting(t), folder)
				requireNames(t, "decisions "+when, f.decisions(t))
				f.read(t, id, "ready")
			}

			if !maps.Equal(before, snapshot(t, f.path("Ada"))) {
				t.Error("a decision changed the folder")
			}

			f.requireNoNamesInTheLog(t)
		})
	}
}

// What comes later is filed by the nearest decision, and after that is undone by the one around it.
func TestLaterFilesFollowTheNearestDecision(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Old/book.pdf", "Old/CD/1.mp3")
	f.decide(t, id, "Old", library.ChoiceBook)
	f.decide(t, id, "Old/CD", library.ChoiceSingle)

	f.write(t, "Old/notes.txt", "new")
	f.write(t, "Old/CD/2.mp3", mp3("Said", "Said Artist"))
	f.read(t, id, "ready")
	requireNames(t, "entries by both", f.entries(t),
		"book||Old|Old/book.pdf, Old/notes.txt", "track|Said Artist|Said|Old/CD/2.mp3", "track||1|Old/CD/1.mp3")

	f.undo(t, id, "Old/CD")
	f.write(t, "Old/CD/3.mp3", "new")
	f.read(t, id, "ready")

	all := "Old/CD/1.mp3, Old/CD/2.mp3, Old/CD/3.mp3, Old/book.pdf, Old/notes.txt"
	requireNames(t, "entries without the inner one", f.entries(t), "book||Old|"+all)

	// The other way round: the outer one goes first.
	f.decide(t, id, "Old/CD", library.ChoiceSingle)
	f.undo(t, id, "Old")
	f.write(t, "Old/CD/4.mp3", "new")
	f.write(t, "Old/more.txt", "new")
	f.read(t, id, "ready")
	requireNames(t, "entries without the outer one", f.entries(t),
		"track|Said Artist|Said|Old/CD/2.mp3", "track||1|Old/CD/1.mp3", "track||3|Old/CD/3.mp3",
		"track||4|Old/CD/4.mp3")
	requireNames(t, "waiting without the outer one", f.waiting(t), "Old")

	f.undo(t, id, "Old/CD")
	requireNames(t, "entries without a decision", f.entries(t))
}

// The path is no pattern and no beginning of a name.
func TestADecisionIsOnlyAboutWhatIsBelowItsPath(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Foo/a.gp", "Foobar/b.gp", "Foo.gp", "100%/c.gp", "100 songs/d.gp", "a_b/e.gp", "axb/f.gp")
	for _, path := range []string{"Foo", "100%", "a_b"} {
		f.decide(t, id, path, library.ChoiceLeftOut)
	}

	f.read(t, id, "ready")
	requireNames(t, "waiting", f.waiting(t), "100 songs", "axb", "Foo.gp", "Foobar")
	requireNames(t, "left out", f.rows(t, `SELECT path FROM files WHERE left_out`), "100%/c.gp", "Foo/a.gp", "a_b/e.gp")
}

// 003/FR-013: a file that was read before it gets an entry names that entry, as it is not read again.
func TestAnEntryThatIsMadeLaterIsNamedByItsFile(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.write(t, songFile, gp(t, "Said Song", "Said Artist"))
	f.write(t, audioFile, mp3("Said Audio", ""))
	f.write(t, looseFile, "damaged")
	f.read(t, id, "ready")

	song := "tab|Said Artist|Said Song|f"
	requireNames(t, "at first", f.named(t), "book|Grace Example|Chords|t", song)

	f.decide(t, id, "Books", library.ChoiceSingle)
	f.decide(t, id, "Songs", library.ChoiceLeftOut)
	f.decide(t, id, looseFile, library.ChoiceSingle)
	requireNames(t, "decided", f.named(t), "document||Chords|t", "tab||riff|t", "track||Said Audio|f")

	f.undo(t, id, "Books")
	f.undo(t, id, "Songs")
	f.undo(t, id, looseFile)
	requireNames(t, "undone", f.named(t), "book|Grace Example|Chords|t", song)

	// Read again, a single file is still named by itself and not by a folder of the layout.
	f.decide(t, id, "Books", library.ChoiceSingle)
	f.write(t, audioFile, mp3("", ""))
	f.read(t, id, "ready")
	requireNames(t, "read again", f.named(t), "document||Chords|t", song, "track||01|t")
}

// A file that is an entry by itself before and after a decision stays the same one, with its corrections.
func TestASingleFileKeepsItsEntryAndCorrections(t *testing.T) {
	t.Parallel()

	const file = "Songs/Ada/Blues/take 1.gp"

	f, id := sorted(t, file)
	entry := f.entryID(t, "Blues")
	f.exec(t, `UPDATE entries SET own_title = 'Mine' WHERE id = $1`, entry)

	line := `SELECT concat_ws('|', id, title, person, own_title) FROM entries`
	f.decide(t, id, "Songs/Ada", library.ChoiceSingle)
	requireNames(t, "single", f.rows(t, line), entry.String()+"|take 1||Mine")
	f.undo(t, id, "Songs/Ada")
	requireNames(t, "undone", f.rows(t, line), entry.String()+"|Blues|Ada|Mine")

	// With another file it is more than this one, and stays without it.
	other := f.entryID(t, "Blues")
	f.exec(t, `UPDATE entries SET own_kind = 'book' WHERE id = $1`, other)
	f.write(t, "Old/1.mp3", "new")
	f.read(t, id, "ready")
	f.decide(t, id, "Old", library.ChoiceEntry, other)
	f.decide(t, id, "Songs/Ada", library.ChoiceSingle)
	requireNames(t, "separated", f.entries(t), "tab|Ada|Blues|Old/1.mp3", "tab||take 1|"+file)
}

func TestWhatIsLeftOutIsNotFound(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Old/quizzical.gp", "Songs/Ada/zebra.gp")
	requireNames(t, "found at first", f.found(t, "quizzical"), "quizzical: file Old/quizzical.gp")

	f.decide(t, id, "Old", library.ChoiceLeftOut)
	f.decide(t, id, "Songs", library.ChoiceLeftOut)

	// The second word is a typing error, whose correction would tell of the file.
	for _, text := range []string{"quizzical", "quizzicla", "zebra", ""} {
		requireNames(t, "found for "+text, f.found(t, text))
	}

	f.undo(t, id, "Old")
	f.undo(t, id, "Songs")
	requireNames(t, "found again", f.found(t, "quizzical"), "quizzical: file Old/quizzical.gp")
	requireNames(t, "found again", f.found(t, "zebra"), "zebra: name")

	f.decide(t, id, "Old", library.ChoiceBook)
	requireNames(t, "found with its book", f.found(t, "quizzical"), "Old: file Old/quizzical.gp")
}

// An entry without files goes, but not one that was added by hand or that has a file elsewhere.
func TestAnEntryThatADecisionLeavesEmptyGoes(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Books/Scales/Scales.pdf", "Disc/1.mp3", "Old/CD/2.mp3", "Tracks/3.mp3")
	f.exec(t, `UPDATE entries SET own_title = 'Mine', paper = true WHERE title = 'Scales'`)

	byHand, err := library.NewEntries(store.NewDB(f.pool)).AddPaperBook(
		t.Context(), f.owner, library.PaperBook{Title: "By hand"},
	)
	if err != nil {
		t.Fatalf("AddPaperBook: %v", err)
	}

	f.decide(t, id, "Disc", library.ChoiceEntry, byHand.ID)
	f.decide(t, id, "Books/Scales", library.ChoiceEntry, byHand.ID)
	requireNames(t, "joined", f.entries(t),
		"book||By hand|Books/Scales/Scales.pdf, Disc/1.mp3", "track||3|Tracks/3.mp3")

	f.undo(t, id, "Disc")
	f.undo(t, id, "Books/Scales")
	requireNames(t, "undone", f.entries(t), "book||By hand", "book||Scales|Books/Scales/Scales.pdf",
		"track||3|Tracks/3.mp3")

	// A new book whose last file is decided about by itself goes with the decision that made it.
	f.decide(t, id, "Old", library.ChoiceBook)
	f.decide(t, id, "Old/CD", library.ChoiceLeftOut)
	requireNames(t, "decisions", f.decisions(t), "Old/CD: left_out")
}

// Saying the same again changes nothing, and a book that turns out to be a course stays the same entry.
func TestADecisionCanBeSaidAgainAndChanged(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Old/1.mp3", "Books/Scales/Scales.pdf")
	made := f.decide(t, id, "Old", library.ChoiceBook)

	if made.Entry == nil || made.Library != id || made.LibraryName != "Guitar" || made.Path != "Old" ||
		made.Choice != library.ChoiceBook || *made.Entry != (library.PlacedEntry{
		ID: f.entryID(t, "Old"), Kind: "book", Title: "Old",
	}) {
		t.Fatalf("made %+v with the entry %+v", made, made.Entry)
	}

	f.exec(t, `UPDATE entries SET own_title = 'Mine', own_kind = 'course' WHERE id = $1`, made.Entry.ID)

	for _, choice := range []string{library.ChoiceBook, library.ChoiceCourse} {
		again := f.decide(t, id, "Old", choice)
		if again.Choice != choice || *again.Entry != (library.PlacedEntry{
			ID: made.Entry.ID, Kind: choice, Title: "Mine",
		}) {
			t.Errorf("%s again: %+v with %+v", choice, again, again.Entry)
		}
	}

	f.exec(t, `UPDATE entries SET own_title = NULL WHERE id = $1`, made.Entry.ID)
	f.decide(t, id, "Old", library.ChoiceEntry, f.entryID(t, "Scales"))
	requireNames(t, "entries", f.entries(t), "book||Scales|Books/Scales/Scales.pdf, Old/1.mp3")
	requireNames(t, "decisions", f.decisions(t), "Old: entry Scales")
}

// A missing file goes where the rest of its folder goes, for as long as it had an entry.
func TestAMissingFileStaysWithItsFolder(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Books/Scales/1.mp3", "Books/Scales/2.mp3", "Books/Chords/Chords.pdf", "Old/1.gp", "Old/2.gp")
	f.move(t, "Books/Scales/2.mp3", "_2.mp3")
	f.move(t, "Old/2.gp", "_2.gp")
	f.read(t, id, "ready")

	f.decide(t, id, "Books/Scales", library.ChoiceEntry, f.entryID(t, "Chords"))
	f.decide(t, id, "Old", library.ChoiceBook)
	requireNames(t, "entries", f.entries(t),
		"book||Chords|Books/Chords/Chords.pdf, Books/Scales/1.mp3, Books/Scales/2.mp3", "book||Old|Old/1.gp")

	f.move(t, "_2.gp", "Old/2.gp")
	f.read(t, id, "ready")
	requireNames(t, "files of the book after one is back",
		f.rows(t, `SELECT path FROM files WHERE path LIKE 'Old/%' AND entry_id IS NOT NULL`), "Old/1.gp", "Old/2.gp")
}

// Nothing that is not there is decided about, and nothing changes then.
func TestADecisionNeedsAPathAndAnEntryThatAreThere(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Old/CD/1.mp3", "Tracks/2.mp3", "Books/Scales/Scales.pdf")
	f.decide(t, id, "Old/CD", library.ChoiceSingle)
	before := f.versions(t)

	for _, decision := range []library.Decision{
		{Library: id, Path: "", Choice: library.ChoiceSingle},
		{Library: id, Path: "Older", Choice: library.ChoiceSingle},
		{Library: id, Path: "Old/", Choice: library.ChoiceSingle},
		{Library: id, Path: "/Old", Choice: library.ChoiceSingle},
		{Library: id, Path: "Tracks/../Old", Choice: library.ChoiceSingle},
		{Library: id, Path: "Old/CD/1.mp3/x", Choice: library.ChoiceSingle},
		{Library: id, Path: "Old\x00", Choice: library.ChoiceSingle},
		{Library: uuid.NewV7(), Path: "Old", Choice: library.ChoiceSingle},
		{Library: id, Path: "Old", Choice: library.ChoiceBook}, // Its only file has a nearer decision.
		{Library: id, Path: "Tracks/2.mp3", Choice: library.ChoiceSongs},
		{Library: id, Path: "Tracks/2.mp3", Choice: library.ChoiceSong},
		{Library: id, Path: "Older", Choice: library.ChoiceSongs},
		{Library: id, Path: "Old", Choice: library.ChoiceEntry, Entry: uuid.NewV7()},
		{Library: id, Path: "Old", Choice: library.ChoiceEntry, Entry: f.entryID(t, "2")}, // A track.
	} {
		_, err := f.placements().Decide(t.Context(), f.owner, false, decision)
		if !errors.Is(err, library.ErrPlaceNotFound) {
			t.Errorf("%+v: %v, want ErrPlaceNotFound", decision, err)
		}
	}

	for _, path := range []string{"Old", "Old/CD/", "Old/CD/1.mp3", ""} {
		err := f.placements().Undo(t.Context(), f.owner, false, id, path, false)
		if !errors.Is(err, library.ErrPlaceNotFound) {
			t.Errorf("Undo of %q: %v, want ErrPlaceNotFound", path, err)
		}
	}

	requireNames(t, "files and entries", f.versions(t), before...)
	requireNames(t, "decisions", f.decisions(t), "Old/CD: single")
}

// sortedShelf returns a shelf with these in each library: a folder "Old <name>" that waits, a folder "Left <name>" that
// is left out, and a book. It returns the names and the books by library.
func sortedShelf(t *testing.T) (s *shelf, names map[uuid.UUID]string, books map[uuid.UUID]uuid.UUID) {
	t.Helper()

	s, books = newShelf(t), map[uuid.UUID]uuid.UUID{}
	names = map[uuid.UUID]string{s.mine: "mine", s.theirs: "theirs", s.shared: "shared"}

	for id, name := range names {
		s.loose(t, id, "track", "Old "+name+"/1.mp3")
		s.loose(t, id, "track", "Left "+name+"/1.mp3")
		s.exec(t, `INSERT INTO placements (library_id, path, choice) VALUES ($1, $2, 'left_out')`, id, "Left "+name)
		s.exec(t, `UPDATE files SET left_out = true WHERE library_id = $1 AND path LIKE 'Left%'`, id)
		books[id] = s.entry(t, id, "book", "", "Book "+name, "", "Books/B/b.pdf")
	}

	return s, names, books
}

// Each user sees and sorts what is theirs, and an administrator the shared libraries as well.
func TestEachUserSeesOnlyWhatTheySort(t *testing.T) {
	t.Parallel()

	s, _, _ := sortedShelf(t)

	for isAdmin, want := range map[bool][]string{false: {"mine"}, true: {"mine", "shared"}} {
		waiting, err := s.placements().Unsorted(t.Context(), s.owner, isAdmin, "", 10)
		made, listErr := s.placements().List(t.Context(), s.owner, isAdmin, "", 10)

		if err = errors.Join(err, listErr); err != nil {
			t.Fatalf("as an administrator %t: %v", isAdmin, err)
		}

		if waiting.Libraries != len(want) {
			t.Errorf("as an administrator %t: %d libraries, want %d", isAdmin, waiting.Libraries, len(want))
		}

		for _, item := range waiting.Items {
			if item.Shared != (item.Library == s.shared) {
				t.Errorf("%s is shared: %t", item.Path, item.Shared)
			}
		}

		old, left := make([]string, len(waiting.Items)), make([]string, len(made.Placements))
		for i, item := range waiting.Items {
			old[i] = strings.TrimPrefix(item.Path, "Old ")
		}

		for i, placement := range made.Placements {
			if placement.Shared != (placement.Library == s.shared) {
				t.Errorf("the decision about %s is shared: %t", placement.Path, placement.Shared)
			}

			left[i] = strings.TrimPrefix(placement.Path, "Left ")
		}

		requireNames(t, "what waits", old, want...)
		requireNames(t, "what was decided", left, want...)
	}
}

func TestNobodyDecidesAboutWhatIsNotTheirs(t *testing.T) {
	t.Parallel()

	s, names, books := sortedShelf(t)
	before := s.versions(t)

	for _, tc := range []struct {
		name    string
		isAdmin bool
		library uuid.UUID
		want    error
	}{
		{"a user, another user's", false, s.theirs, library.ErrPlaceNotFound},
		{"a user, a shared one", false, s.shared, library.ErrLibraryShared},
		{"an administrator, another user's", true, s.theirs, library.ErrPlaceNotFound},
	} {
		_, err := s.placements().Decide(t.Context(), s.owner, tc.isAdmin, library.Decision{
			Library: tc.library, Path: "Old " + names[tc.library], Choice: library.ChoiceSingle,
		})
		_, joinErr := s.placements().Decide(t.Context(), s.owner, tc.isAdmin, library.Decision{
			Library: tc.library,
			Path:    "Old " + names[tc.library],
			Choice:  library.ChoiceEntry,
			Entry:   books[tc.library],
		})
		undoErr := s.placements().Undo(t.Context(), s.owner, tc.isAdmin, tc.library, "Left "+names[tc.library], false)

		if !errors.Is(err, tc.want) || !errors.Is(joinErr, tc.want) || !errors.Is(undoErr, tc.want) {
			t.Errorf("%s: %v, %v and %v, want %v", tc.name, err, joinErr, undoErr, tc.want)
		}
	}

	requireNames(t, "files and entries", s.versions(t), before...)

	_, err := s.placements().Decide(t.Context(), s.owner, true, library.Decision{
		Library: s.shared, Path: "Old shared", Choice: library.ChoiceSingle,
	})
	undoErr := s.placements().Undo(t.Context(), s.owner, true, s.shared, "Left shared", false)

	if err = errors.Join(err, undoErr); err != nil {
		t.Errorf("an administrator decides about a shared library: %v", err)
	}
}

// Entries of different owners are never joined, also not a shared one with that of its administrator.
func TestAFolderIsOnlyJoinedToAnEntryOfTheSameOwner(t *testing.T) {
	t.Parallel()

	s, names, books := sortedShelf(t)

	for _, tc := range []struct {
		library, entryOf uuid.UUID
		fine             bool
	}{
		{s.mine, s.theirs, false},
		{s.mine, s.shared, false},
		{s.shared, s.mine, false},
		{s.shared, s.shared, true},
		{s.mine, s.mine, true},
	} {
		before := s.versions(t)

		_, err := s.placements().Decide(t.Context(), s.owner, true, library.Decision{
			Library: tc.library,
			Path:    "Old " + names[tc.library],
			Choice:  library.ChoiceEntry,
			Entry:   books[tc.entryOf],
		})
		if tc.fine && err != nil || !tc.fine && !errors.Is(err, library.ErrPlaceNotFound) {
			t.Errorf("%s to the entry of %s: %v, want it done: %t", names[tc.library], names[tc.entryOf], err, tc.fine)
		}

		if !tc.fine {
			requireNames(t, "files and entries", s.versions(t), before...)
		}
	}
}

func TestDecisionsAreReadPageByPage(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Old 10/1.mp3", "Old 2/1.mp3", "Old 1/1.mp3")
	for _, path := range []string{"Old 10", "Old 2", "Old 1"} {
		f.decide(t, id, path, library.ChoiceSingle)
	}

	f.decide(t, id, "Old 1/1.mp3", library.ChoiceLeftOut)
	requireNames(t, "decisions", f.decisions(t),
		"Old 1: single", "Old 1/1.mp3: left_out", "Old 2: single", "Old 10: single")
	f.undo(t, id, "Old 1/1.mp3")

	first, err := f.placements().List(t.Context(), f.owner, false, "", 2)
	second, secondErr := f.placements().List(t.Context(), f.owner, false, cmp.Or(first.NextCursor, "none"), 2)

	if err = errors.Join(err, secondErr); err != nil || len(first.Placements) != 2 || len(second.Placements) != 1 ||
		first.Placements[1].Path != "Old 2" || second.Placements[0].Path != "Old 10" || second.NextCursor != "" {
		t.Errorf("pages = %+v, %+v, %v", first, second, err)
	}
}

// Nothing that a user corrected or noted goes unasked: a decision that would delete such an entry is refused, and
// nothing changes, until the user says that they want it.
func TestCorrectionsAreNotLostUnasked(t *testing.T) {
	t.Parallel()

	singles := func(f *fixture, id uuid.UUID) { f.decide(t, id, "Books/Scales/CD", library.ChoiceSingle) }
	course := func(f *fixture, id uuid.UUID) { f.decide(t, id, "Old", library.ChoiceCourse) }

	for name, tc := range map[string]struct {
		files   []string
		prepare func(f *fixture, id uuid.UUID)
		// title is that of the entry that the user corrects, by correct or else its title.
		title, correct string
		// Either the decision about undo is taken back, or leaveOut is left out.
		undo, leaveOut string
		// without are the entries once it is gone.
		without []string
	}{
		"a single file goes back into its book": {
			files:   []string{"Books/Scales/Scales.pdf", "Books/Scales/CD/1.mp3"},
			prepare: singles, title: "1", undo: "Books/Scales/CD",
			without: []string{"book||Scales|Books/Scales/CD/1.mp3, Books/Scales/Scales.pdf"},
		},
		"a single file of a book is left out": {
			files:   []string{"Books/Scales/Scales.pdf", "Books/Scales/CD/1.mp3"},
			prepare: singles, title: "1", leaveOut: "Books/Scales/CD/1.mp3",
			without: []string{"book||Scales|Books/Scales/Scales.pdf"},
		},
		"the last folder that was joined to a book": {
			files: []string{"Old/1.mp3", "Disc/2.mp3"},
			prepare: func(f *fixture, id uuid.UUID) {
				made := f.decide(t, id, "Old", library.ChoiceBook)
				f.decide(t, id, "Disc", library.ChoiceEntry, made.Entry.ID)
				f.undo(t, id, "Old")
			},
			title: "Old", undo: "Disc",
		},
		"the only subfolder of a course": {
			files: []string{"Old/CD/1.mp4"}, prepare: course, title: "Old", leaveOut: "Old/CD",
		},
		"a course with a note only that there is a paper copy": {
			files: []string{"Old/1.mp4"}, prepare: course, title: "Old", correct: "paper = true", undo: "Old",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := sorted(t, tc.files...)
			tc.prepare(f, id)
			f.exec(t, "UPDATE entries SET "+cmp.Or(tc.correct, "own_description = 'Mine'")+" WHERE id = $1",
				f.entryID(t, tc.title))

			change := func(wanted bool) error {
				if tc.undo != "" {
					return f.placements().Undo(t.Context(), f.owner, false, id, tc.undo, wanted)
				}

				_, err := f.placements().Decide(t.Context(), f.owner, false, library.Decision{
					Library: id, Path: tc.leaveOut, Choice: library.ChoiceLeftOut, LoseCorrections: wanted,
				})

				return errors.Join(err)
			}
			before := [][]string{f.versions(t), f.decisions(t)}

			if err := change(false); !errors.Is(err, library.ErrCorrectionsLost) {
				t.Errorf("unasked: %v, want ErrCorrectionsLost", err)
			}

			requireNames(t, "files and entries", f.versions(t), before[0]...)
			requireNames(t, "decisions", f.decisions(t), before[1]...)

			if err := change(true); err != nil {
				t.Errorf("wanted: %v", err)
			}

			requireNames(t, "entries", f.entries(t), tc.without...)
		})
	}
}

// Only what is lost is asked about.
func TestADecisionThatLosesNothingIsNotRefused(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Old/1.mp3", "Disc/2.mp3", "Books/Scales/Scales.pdf", "New/3.mp3")

	// The book stays with what was joined to it.
	made := f.decide(t, id, "Old", library.ChoiceBook)
	f.corrected(t, "Old")
	f.decide(t, id, "Disc", library.ChoiceEntry, made.Entry.ID)
	f.undo(t, id, "Old")

	// The files of this one can go back to it.
	f.corrected(t, "Scales")
	f.decide(t, id, "Books/Scales", library.ChoiceLeftOut)

	// This one can be made again.
	f.decide(t, id, "New", library.ChoiceBook)
	f.undo(t, id, "New")

	requireNames(t, "entries", f.entries(t), "book||Old|Disc/2.mp3")
}

// Whether files are single entries, songs by artist or one song, each is the same entry: only what its place says of it
// changes, 003/FR-016.
func TestAFileOfASongKeepsItsEntryAndCorrections(t *testing.T) {
	t.Parallel()

	const file, sheet = "Tabs/Bands/Ann Example/Blues/take 1.gp", "Tabs/Bands/Ann Example/Blues/sheet.pdf"

	f := newFixture(t, "Ada")
	f.write(t, file, "says nothing")
	f.write(t, sheet, testutil.PDF(said("Said")))

	id := f.connect(t, f.path("Ada")).ID
	f.read(t, id, "ready")
	f.decide(t, id, "Tabs", library.ChoiceSingle)

	tab, document := f.entryID(t, "take 1").String(), f.entryID(t, "Said").String()
	f.exec(t, `UPDATE entries SET own_title = 'Mine'`)

	require := func(when, tabNames, sheetNames string) {
		t.Helper()
		requireNames(
			t,
			when,
			f.rows(t, `SELECT concat_ws('|', entries.id, entries.person, entries.title, own_title)
			FROM files JOIN entries ON entries.id = entry_id ORDER BY path DESC`),
			slices.Sorted(
				slices.Values([]string{tab + "|" + tabNames + "|Mine", document + "|" + sheetNames + "|Mine"}),
			)...,
		)
	}

	require("single", "|take 1", "Said Author|Said")
	f.decide(t, id, "Tabs/Bands", library.ChoiceSongs)
	require("songs by artist", "Ann Example|Blues", "Ann Example|Blues")
	f.decide(t, id, "Tabs/Bands", library.ChoiceSong)
	require("one song", "|Bands", "|Bands")
	f.decide(t, id, "Tabs/Bands", library.ChoiceSingle)
	require("single again", "|take 1", "Said Author|Said")
	f.decide(t, id, "Tabs/Bands", library.ChoiceSongs)
	f.undo(t, id, "Tabs/Bands")
	require("undone", "|take 1", "Said Author|Said")
}

func TestLaterFilesOfASongAreFiledAlike(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, "Tabs/Ann Example/Blues.gp", "Packs/Long Road/lead.gp")
	f.decide(t, id, "Tabs", library.ChoiceSongs)
	f.decide(t, id, "Packs/Long Road", library.ChoiceSong)
	f.write(t, "Tabs/Bob Sample/Slow/a.gp", "new")
	f.write(t, "Packs/Long Road/CD/drums.mp3", "new too")
	f.write(t, "Packs/Long Road/book.epub", "found by its name")
	f.read(t, id, "ready")

	requireNames(t, "entries", f.entries(t),
		"tab|Ann Example|Blues|Tabs/Ann Example/Blues.gp", "tab|Bob Sample|Slow|Tabs/Bob Sample/Slow/a.gp",
		"tab||Long Road|Packs/Long Road/lead.gp", "track||Long Road|Packs/Long Road/CD/drums.mp3")
	requireNames(t, "waiting", f.waiting(t))
}

// songsNow returns the songs that the user has now, in the order of the start page.
func (f *fixture) songsNow(t *testing.T) []layout.SongPlace {
	t.Helper()

	if err := songs.NewSongs(store.NewDB(f.pool), f.clock, nil).Follow(t.Context(), f.owner); err != nil {
		t.Fatalf("Follow: %v", err)
	}

	names := f.rows(t, `SELECT concat_ws('|', artist = '', name_key[1], name_key[2], artist, title) FROM songs`)
	made := make([]layout.SongPlace, 0, len(names))

	for _, name := range names {
		parts := strings.Split(name, "|")
		made = append(made, layout.SongPlace{Artist: parts[3], Title: parts[4]})
	}

	return made
}

// bands returns a fixture whose library has the folder "Bands" with songs and more. Three decisions are made about what
// is below it, and one of its files went missing before it had an entry.
func bands(t *testing.T) (*fixture, uuid.UUID) {
	t.Helper()

	const pack = "Bands/Packs/Slow Tune"

	f := newFixture(t, "Ada")
	for file, artist := range map[string]string{
		"Bands/The Placeholders/Blue Door.gp":        "Said Later",
		"Bands/the placeholders/blue door/sheet.pdf": "",
		"Bands/Ann Example/Chart.pdf":                "",
		"Bands/Ann Example/Etude/CD/1.mp3":           "",
		"Bands/Cy Placeholder/Waltz.gp":              "The Examples",
		"Bands/Gone Before/Jig.gp":                   "Nobody",
		"Bands/Later Gone/Reel.gp":                   "Nobody",
		"Bands/Old Riff.gp":                          "",
		"Bands/Only Books/Scales.epub":               "",
		"Bands/Only Books/sounds.zip":                "",
		"Bands/A Licks/Lick/1.gp":                    "Nearer",
		"Bands/A Rest/Rest/1.gp":                     "Nearer",
		pack + "/lead.gp":                            "Bob Sample",
		"Bands of others/Else/Else.gp":               "Nobody",
	} {
		content := file
		if artist != "" {
			content = gp(t, "Said by "+file, artist)
		}

		f.write(t, file, content)
	}

	id := f.connect(t, f.path("Ada")).ID
	f.read(t, id, "ready")
	f.decide(t, id, "Bands/A Licks", library.ChoiceSingle)
	f.decide(t, id, "Bands/A Rest", library.ChoiceLeftOut)
	f.decide(t, id, pack, library.ChoiceSong)
	f.move(t, "Bands/Gone Before", "_gone")
	f.read(t, id, "ready")

	return f, id
}

// The numbers and the names are those of the songs that come of the decision, 004/FR-002, 004/FR-003: with nearer
// decisions, two spellings of one name, files that are missing or never of a song, and a corrected kind.
func TestThePreviewIsWhatADecisionMakes(t *testing.T) {
	t.Parallel()

	place := func(artist, title string) layout.SongPlace { return layout.SongPlace{Artist: artist, Title: title} }

	for _, tc := range []struct {
		name string
		// before is decided about the folder before; empty while it waits.
		before, choice string
		artists        int
		want           []layout.SongPlace
	}{
		{"waiting, songs by artist", "", library.ChoiceSongs, 4, []layout.SongPlace{
			place("Ann Example", "Chart"), place("Ann Example", "Etude"), place("Bob Sample", "Slow Tune"),
			place("Cy Placeholder", "Waltz"), place("The Placeholders", "Blue Door"), place("", "Old Riff"),
		}},
		{"waiting, one song", "", library.ChoiceSong, 2, []layout.SongPlace{
			place("Bob Sample", "Slow Tune"), place("The Examples", "Bands"),
		}},
		// The document that was corrected to a book is of no song. The tab that went missing later had an entry.
		{"single entries, songs by artist", library.ChoiceSingle, library.ChoiceSongs, 5, []layout.SongPlace{
			place("Ann Example", "Etude"), place("Bob Sample", "Slow Tune"), place("Cy Placeholder", "Waltz"),
			place("Later Gone", "Reel"), place("The Placeholders", "Blue Door"), place("", "Old Riff"),
		}},
		{"a book, songs by artist", library.ChoiceBook, library.ChoiceSongs, 5, []layout.SongPlace{
			place("Ann Example", "Chart"), place("Ann Example", "Etude"), place("Bob Sample", "Slow Tune"),
			place("Cy Placeholder", "Waltz"), place("Later Gone", "Reel"), place("The Placeholders", "Blue Door"),
			place("", "Old Riff"),
		}},
		{"left out, one song", library.ChoiceLeftOut, library.ChoiceSong, 2, []layout.SongPlace{
			place("Bob Sample", "Slow Tune"), place("The Examples", "Bands"),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f, id := bands(t)
			if tc.before != "" {
				f.decide(t, id, "Bands", tc.before)
			}

			if tc.before == library.ChoiceSingle {
				f.exec(t, `UPDATE entries SET own_kind = 'book' WHERE title = 'Chart'`)
			}

			f.move(t, "Bands/Later Gone", "_later")
			f.read(t, id, "ready")

			decisions := f.decisions(t)

			preview, err := f.placements().PreviewSongs(t.Context(), f.owner, false, id, "Bands", tc.choice)
			if err != nil {
				t.Fatalf("PreviewSongs: %v", err)
			}

			requireNames(t, "decisions after the preview", f.decisions(t), decisions...)
			f.decide(t, id, "Bands", tc.choice)

			if made := f.songsNow(t); !slices.Equal(made, tc.want) {
				t.Errorf("the decision makes %q, want %q", made, tc.want)
			}

			requirePreview(t, preview, tc.want, tc.artists)
		})
	}
}

// requirePreview requires the numbers of these songs, which are in the order of the start page. Of more than five,
// whose
// last one has no artist, the examples are the first four and the first without an artist.
func requirePreview(t *testing.T, got library.SongPreview, want []layout.SongPlace, artists int) {
	t.Helper()

	loose := slices.IndexFunc(want, func(song layout.SongPlace) bool { return song.Artist == "" })
	without, examples := 0, want[:min(5, len(want))]

	if loose >= 0 {
		without = len(want) - loose
	}

	if loose >= 5 {
		examples = append(slices.Clone(want[:4]), want[loose])
	}

	if got.Songs != len(want) || got.Artists != artists || got.WithoutArtist != without {
		t.Errorf("the preview has %d songs by %d artists, %d without one, want %d by %d, %d without one",
			got.Songs, got.Artists, got.WithoutArtist, len(want), artists, without)
	}

	if !slices.Equal(got.Examples, examples) {
		t.Errorf("the examples are %q, want %q", got.Examples, examples)
	}
}

// A song without an artist is a sign that the folder is arranged in another way, so one is named when there is one.
func TestAPreviewNamesASongWithoutAnArtist(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ byArtist, loose int }{{7, 0}, {5, 0}, {5, 1}, {6, 3}, {4, 3}, {2, 1}, {0, 7}} {
		t.Run(fmt.Sprintf("%d by an artist, %d without", tc.byArtist, tc.loose), func(t *testing.T) {
			t.Parallel()

			s, want := newShelf(t), make([]layout.SongPlace, 0, tc.byArtist+tc.loose)

			for i := range tc.byArtist {
				song := layout.SongPlace{Artist: "Ann Example", Title: fmt.Sprintf("Etude %d", i)}
				s.loose(t, s.mine, "tab", "Bands/"+song.Artist+"/"+song.Title+".gp")
				want = append(want, song)
			}

			for i := range tc.loose {
				song := layout.SongPlace{Title: fmt.Sprintf("Riff %d", i)}
				s.loose(t, s.mine, "tab", "Bands/"+song.Title+".gp")
				want = append(want, song)
			}

			preview, err := s.placements().PreviewSongs(
				t.Context(), s.owner, false, s.mine, "Bands", library.ChoiceSongs,
			)
			if err != nil {
				t.Fatalf("PreviewSongs: %v", err)
			}

			requirePreview(t, preview, want, min(tc.byArtist, 1))
		})
	}
}

// 003/FR-025: whoever may not decide about a folder does not learn what is in it either.
func TestAPreviewIsRefusedAsADecisionIs(t *testing.T) {
	t.Parallel()

	s, _, _ := sortedShelf(t)
	calibre := s.library(t, &s.owner)
	s.loose(t, calibre, "track", "Old/1.mp3")
	s.exec(t, `UPDATE libraries SET kind = 'calibre' WHERE id = $1`, calibre)

	for _, tc := range []struct {
		name    string
		isAdmin bool
		library uuid.UUID
		path    string
		want    error
	}{
		{"their own", false, s.mine, "Old mine", nil},
		{"another user's", false, s.theirs, "Old theirs", library.ErrPlaceNotFound},
		{"another user's, as an administrator", true, s.theirs, "Old theirs", library.ErrPlaceNotFound},
		{"a shared one", false, s.shared, "Old shared", library.ErrLibraryShared},
		{"a shared one, as an administrator", true, s.shared, "Old shared", nil},
		{"one of Calibre", false, calibre, "Old", library.ErrLibraryOfCalibre},
		{"no library", false, uuid.NewV7(), "Old mine", library.ErrPlaceNotFound},
		{"an unknown path", false, s.mine, "Old", library.ErrPlaceNotFound},
		{"no path", false, s.mine, "", library.ErrPlaceNotFound},
		{"a path with a slash at its end", false, s.mine, "Old mine/", library.ErrPlaceNotFound},
		{"a path that nothing can have", false, s.mine, "Old\x00", library.ErrPlaceNotFound},
		{"a file", false, s.mine, "Old mine/1.mp3", library.ErrPlaceNotFound},
	} {
		for _, choice := range []string{library.ChoiceSongs, library.ChoiceSong} {
			_, err := s.placements().PreviewSongs(t.Context(), s.owner, tc.isAdmin, tc.library, tc.path, choice)
			_, decideErr := s.placements().Decide(t.Context(), s.owner, tc.isAdmin, library.Decision{
				Library: tc.library, Path: tc.path, Choice: choice,
			})

			if !errors.Is(err, tc.want) || !errors.Is(decideErr, tc.want) {
				t.Errorf(
					"%s, %s: the preview says %v and the decision %v, want %v",
					tc.name,
					choice,
					err,
					decideErr,
					tc.want,
				)
			}
		}
	}
}
