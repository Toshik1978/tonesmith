package library_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// The tests in this file prove the search: what it covers (003/FR-018), typing errors (003/FR-019), what a result shows
// and that a book comes once (003/FR-020), the kinds and browsing (003/FR-021), and that nobody finds or learns
// anything
// of another user's library (003/FR-025, 003/SC-008).

// shelf is a database with a library of the user, one of another user and a shared one, filled without a reading.
type shelf struct {
	*fixture

	search *library.Search
	other  uuid.UUID
	mine   uuid.UUID // the library of the user, f.owner
	theirs uuid.UUID // the library of the other user
	shared uuid.UUID
}

func newShelf(t *testing.T) *shelf {
	t.Helper()

	f := newFixture(t)
	s := &shelf{fixture: f, search: library.NewSearch(store.NewDB(f.pool)), other: f.newUser(t)}
	s.mine, s.theirs, s.shared = s.library(t, &f.owner), s.library(t, &s.other), s.library(t, nil)

	return s
}

func (s *shelf) library(t *testing.T, owner *uuid.UUID) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	s.exec(t, `INSERT INTO libraries (id, created_at, owner_id, name, kind, path, state, shared_at)
		VALUES ($1::uuid, now(), $2, 'Guitar', 'folder', '/srv/' || $1::text, 'ready', now())`, id, owner)

	return id
}

// entry stores an entry of the owner of the library, with these files.
func (s *shelf) entry(t *testing.T, of uuid.UUID, kind, person, title, description string, files ...string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	s.exec(t, `INSERT INTO entries (id, owner_id, kind, person, title, description, guessed)
		SELECT $1, owner_id, $3, $4, $5, $6, true FROM libraries WHERE id = $2`, id, of, kind, person, title, description)

	for _, path := range files {
		s.exec(t, `UPDATE files SET entry_id = $1 WHERE id = $2`, id, s.loose(t, of, "document", path))
	}

	return id
}

// loose stores a file that has no entry.
func (s *shelf) loose(t *testing.T, of uuid.UUID, kind, path string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	s.exec(t, `INSERT INTO files (id, library_id, path, size, modified_at, identity, kind, facts_state)
		VALUES ($1, $2, $3, 1, now(), sha256(''), $4, 'read')`, id, of, path, kind)

	return id
}

func (s *shelf) find(t *testing.T, user uuid.UUID, query library.SearchQuery) library.SearchPage {
	t.Helper()

	if query.Size == 0 {
		query.Size = 50
	}

	page, err := s.search.Find(t.Context(), user, query)
	if err != nil {
		t.Fatalf("Find(%q): %v", query.Text, err)
	}

	return page
}

// requireFound requires that the user finds these results with text, in this order. A result is its title and, if there
// is one, the reason, with the path of the file that matched.
func (s *shelf) requireFound(t *testing.T, text string, want ...string) {
	t.Helper()
	requireNames(
		t,
		fmt.Sprintf("results of %q", text),
		lines(s.find(t, s.owner, library.SearchQuery{Text: text})),
		want...,
	)
}

func lines(page library.SearchPage) []string {
	found := make([]string, len(page.Results))

	for i, result := range page.Results {
		found[i] = result.Title
		if result.Reason != "" {
			found[i] += ": " + result.Reason
		}

		if result.File != nil {
			found[i] += " " + result.File.Path
		}
	}

	return found
}

func TestTheSearchCoversNamesFilesAndDescriptions(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.entry(t, s.mine, "book", "Jane Example", "Scales for Everyone", "How to setup a guitar, step by step.",
		"Books/Jane Example - Scales/Disc 1/01 Warm-up.mp3", "Books/Jane Example - Scales/Disc 1/02 Major_shape.mp3",
		"Books/Jane Example - Scales/Notes.pdf")
	s.entry(t, s.shared, "tab", "Les Démos", "Été", "", "Songs/Les Démos/Été.gp")
	s.loose(t, s.mine, "ebook", "Old stuff/Zebra.v2.epub")

	const book = "Scales for Everyone"

	for _, tc := range []struct {
		name  string
		query string
		want  []string
	}{
		{"a word of the title", "scales", []string{book + ": name"}},
		{"the person, in any case", "JANE", []string{book + ": name"}},
		{"the start of a word", "exam", []string{book + ": name"}},
		{"title and person", "example everyone", []string{book + ": name"}},
		{"a word of the description", "setup", []string{book + ": description"}},
		{"the title and the description", "scales setup", []string{book + ": description"}},
		{"a file of the book", "major", []string{book + ": file Books/Jane Example - Scales/Disc 1/02 Major_shape.mp3"}},
		{"a folder and a file", "disc 02", []string{
			book + ": file Books/Jane Example - Scales/Disc 1/02 Major_shape.mp3",
		}},
		{"the title and a file", "everyone notes", []string{book + ": file Books/Jane Example - Scales/Notes.pdf"}},
		{"a file and the description", "notes setup", []string{book + ": description"}},
		{"separators of names", "warm_up.mp3", []string{book + ": file Books/Jane Example - Scales/Disc 1/01 Warm-up.mp3"}},
		{"a file without an entry", "zebra", []string{"Zebra.v2: file Old stuff/Zebra.v2.epub"}},
		{"an accent that is a character of its own", "E\u0301te\u0301", []string{"Été: name"}},
		{"one word that is nowhere", "scales 77", nil},
		{"words of different results", "scales zebra", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s.requireFound(t, tc.query, tc.want...)
		})
	}
}

func TestAWordWithATypingErrorIsFound(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.entry(t, s.mine, "book", "Jane Example", "Pentatonic", "Improvisation")
	s.entry(t, s.mine, "tab", "", "Lang", "")
	s.entry(t, s.mine, "tab", "", "Long", "")
	s.entry(t, s.mine, "tab", "", "Süße", "")
	s.entry(t, s.mine, "tab", "", "Track 12", "")
	s.loose(t, s.mine, "tab", "Old stuff/Harmonics.gp")

	for _, tc := range []struct {
		name  string
		query string
		want  []string
	}{
		{"swapped neighbours", "Exapmle", []string{"Pentatonic: name"}},
		{"three errors in a long word", "pantatonnik", []string{"Pentatonic: name"}},
		{"four errors in a long word", "pantaconnik", nil},
		{"two errors in seven letters", "exanpel", []string{"Pentatonic: name"}},
		{"three errors in seven letters", "exonpel", nil},
		{"one error in four letters", "lonk", []string{"Long: name"}},
		{"two errors in four letters", "lokk", nil},
		{"every one of the closest words", "leng", []string{"Lang: name", "Long: name"}},
		{"letters and not bytes", "suse", nil},
		{"one letter of two bytes", "süse", []string{"Süße: name"}},
		{"the name of a file", "harmoncis", []string{"Harmonics: file Old stuff/Harmonics.gp"}},
		{"a right word next to a wrong one", "jane pentatnoic", []string{"Pentatonic: name"}},
		{"no words of descriptions", "improvisatoin", nil},
		{"not a word with a digit", "track 13", nil},
		{"not a word of two letters", "ln", nil},
		// "lang" is there, so it is not taken for "long".
		{"a word that is there", "lang", []string{"Lang: name"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s.requireFound(t, tc.query, tc.want...)
		})
	}
}

func TestResultsAreOrderedAndReadPageByPage(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.entry(t, s.mine, "book", "", "E", "About blues.")
	s.entry(t, s.mine, "book", "", "A", "About blueshift.")
	s.entry(t, s.mine, "book", "", "D", "", "Books/D/Blues.pdf")
	s.entry(t, s.mine, "tab", "", "Bluesy", "")
	s.entry(t, s.mine, "tab", "", "same blues", "")
	s.entry(t, s.mine, "tab", "", "Same Blues", "")
	s.entry(t, s.mine, "tab", "", "a blues", "")
	s.loose(t, s.mine, "tab", "C blues.gp")

	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"blues", []string{
			"a blues: name", "same blues: name", "Same Blues: name", "Bluesy: name",
			"C blues: file C blues.gp", "D: file Books/D/Blues.pdf",
			"E: description", "A: description",
		}},
		{" ", []string{"A", "a blues", "Bluesy", "D", "E", "same blues", "Same Blues"}},
	} {
		s.requireFound(t, tc.query, tc.want...)

		for size := 1; size <= len(tc.want); size++ {
			var (
				got    []string
				cursor string
			)

			for range tc.want {
				page := s.find(t, s.owner, library.SearchQuery{Text: tc.query, Cursor: cursor, Size: size})
				got = append(got, lines(page)...)

				if cursor = page.NextCursor; cursor == "" {
					break
				}
			}

			requireNames(t, fmt.Sprintf("%q in pages of %d", tc.query, size), got, tc.want...)

			if cursor != "" {
				t.Errorf("%q in pages of %d: the last page leads to another", tc.query, size)
			}
		}
	}
}

func TestAResultShowsWhatItIs(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	corrected := s.entry(t, s.mine, "document", "Someone", "Wrnog", "")
	s.exec(t, `UPDATE entries SET own_kind = 'book', own_title = 'Right', own_person = 'Jane Example' WHERE id = $1`,
		corrected)

	half := s.entry(t, s.mine, "tab", "Grace Example", "Hlaf", "")
	s.exec(t, `UPDATE entries SET own_title = 'Half' WHERE id = $1`, half)

	shared := s.entry(t, s.shared, "track", "", "Drone", "")
	named, silent := s.loose(t, s.shared, "ebook", "x1.epub"), s.loose(t, s.mine, "other", "Old/x2.zip")
	s.exec(t, `UPDATE files SET title = 'Tuning', person = 'Joe Example' WHERE id = $1`, named)

	for query, want := range map[string]library.SearchResult{
		"wrnog": {EntryID: corrected, Kind: "book", Title: "Right", Person: "Jane Example", Reason: "name"},
		"half":  {EntryID: half, Kind: "tab", Title: "Half", Person: "Grace Example", Guessed: true, Reason: "name"},
		"drone": {EntryID: shared, Kind: "track", Title: "Drone", Guessed: true, Shared: true, Reason: "name"},
		"x1":    {Kind: "book", Title: "Tuning", Person: "Joe Example", Shared: true, Reason: "file"},
		"x2":    {Kind: "other", Title: "x2", Guessed: true, Reason: "file"},
	} {
		page := s.find(t, s.owner, library.SearchQuery{Text: query})
		if len(page.Results) != 1 {
			t.Errorf("%q has %d results, want 1", query, len(page.Results))

			continue
		}

		got := page.Results[0]

		file := got.File
		if got.File, got.Single = nil, nil; got != want {
			t.Errorf("%q = %+v, want %+v", query, got, want)
		}

		switch {
		case query == "x1" && (file == nil || *file != library.SearchFile{ID: named, Path: "x1.epub", Kind: "ebook"}),
			query == "x2" && (file == nil || *file != library.SearchFile{ID: silent, Path: "Old/x2.zip", Kind: "other"}):
			t.Errorf("the file of %q = %+v", query, file)
		}
	}
}

// Only what is one file can be opened from the results. A file that is missing cannot, and does not count.
func TestAResultThatIsOneFileNamesIt(t *testing.T) {
	t.Parallel()

	s := newShelf(t)

	for kind, title := range map[string]string{
		"tab": "Blues tab", "track": "Blues track", "video": "Blues video", "document": "Blues document",
		"book": "Blues book", "course": "Blues course",
	} {
		s.entry(t, s.mine, kind, "", title, "", "One/"+title+".x")
	}

	s.entry(t, s.shared, "track", "", "Blues shared", "", "Blues shared.mp3")
	s.entry(t, s.mine, "track", "", "Blues twice", "", "Twice/1.mp3", "Twice/2.mp3")
	s.entry(t, s.mine, "track", "", "Blues left", "", "Left/1.mp3", "Left/gone.mp3")
	s.entry(t, s.mine, "track", "", "Blues away", "", "Away/gone.mp3")
	s.entry(t, s.mine, "track", "", "Blues never", "")
	s.exec(t, `UPDATE entries SET own_kind = 'document' WHERE id = $1`,
		s.entry(t, s.mine, "book", "", "Blues corrected", "", "Corrected.pdf"))
	s.exec(t, `UPDATE files SET missing_since = now() WHERE path LIKE '%gone.mp3'`)
	s.loose(t, s.mine, "other", "Old/Blues disc.iso")

	want := map[string]string{
		"Blues tab": "Blues tab.x", "Blues track": "Blues track.x", "Blues video": "Blues video.x",
		"Blues document": "Blues document.x", "Blues shared": "Blues shared.mp3", "Blues left": "1.mp3",
		"Blues corrected": "Corrected.pdf", "Blues book": "", "Blues course": "", "Blues twice": "",
		"Blues away": "", "Blues never": "",
	}

	for _, text := range []string{"", "blues"} {
		if text != "" { // Browsing lists entries only.
			want["Blues disc"] = "Blues disc.iso"
		}

		got := make(map[string]string)

		for _, result := range s.find(t, s.owner, library.SearchQuery{Text: text}).Results {
			got[result.Title] = ""

			if file := result.Single; file != nil {
				got[result.Title] = file.Path[strings.LastIndexByte(file.Path, '/')+1:]

				requireRow(t, s, file.ID, file.Path)
			}
		}

		if !maps.Equal(got, want) {
			t.Errorf("the files of the results of %q are %v, want %v", text, got, want)
		}
	}
}

// requireRow requires that id is the file at this path.
func requireRow(t *testing.T, s *shelf, id uuid.UUID, want string) {
	t.Helper()

	var path string
	if err := s.pool.QueryRow(t.Context(), `SELECT path FROM files WHERE id = $1`, id).Scan(&path); err != nil {
		t.Fatal(err)
	}

	if path != want {
		t.Errorf("the file %q has the ID of %q", want, path)
	}
}

func TestResultsAreNarrowedByKind(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.entry(t, s.mine, "tab", "", "Blues tab", "")
	s.entry(t, s.mine, "track", "", "Blues track", "")
	s.exec(t, `UPDATE entries SET own_kind = 'video' WHERE id = $1`, s.entry(t, s.mine, "tab", "", "Blues video", ""))
	s.loose(t, s.mine, "ebook", "Blues book.epub")

	for _, tc := range []struct {
		text, kind string
		want       []string
	}{
		{"blues", "tab", []string{"Blues tab: name"}},
		{"blues", "video", []string{"Blues video: name"}},
		{"blues", "book", []string{"Blues book: file Blues book.epub"}},
		{"", "track", []string{"Blues track"}},
		{"", "book", nil},
		// The word is there, though not in this kind: it is not taken for "track".
		{"tab", "track", nil},
	} {
		got := lines(s.find(t, s.owner, library.SearchQuery{Text: tc.text, Kind: tc.kind}))
		requireNames(t, fmt.Sprintf("%q among %s", tc.text, tc.kind), got, tc.want...)
	}
}

// Only entries have an audience to ask for: a file without one is left out then.
func TestResultsAreNarrowedByWhoSeesThem(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.entry(t, s.mine, "book", "", "Blues mine", "")
	s.entry(t, s.shared, "book", "", "Blues shared", "")
	s.entry(t, s.theirs, "book", "", "Blues theirs", "")
	s.loose(t, s.mine, "ebook", "Blues loose.epub")
	s.loose(t, s.shared, "ebook", "Blues loose shared.epub")

	for _, text := range []string{"", "blues"} {
		for shared, want := range map[bool]string{false: "Blues mine", true: "Blues shared"} {
			results := s.find(t, s.owner, library.SearchQuery{Text: text, Shared: &shared}).Results

			got := make([]string, len(results))
			for i := range results {
				got[i] = results[i].Title
			}

			requireNames(t, fmt.Sprintf("%q, shared %t", text, shared), got, want)
		}
	}
}

func TestMissingFilesAreFoundOnlyWithTheirEntry(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.entry(t, s.mine, "book", "", "Chords", "", "Books/Chords/a sheet.pdf", "Books/Chords/b sheet.pdf")
	s.entry(t, s.mine, "tab", "", "Gone", "", "Songs/lonely.gp")
	s.loose(t, s.mine, "tab", "Old/sheets.gp")
	s.exec(t, `UPDATE files SET missing_since = now() WHERE path !~ 'b sheet'`)

	s.requireFound(t, "sheet", "Chords: file Books/Chords/b sheet.pdf")
	s.requireFound(t, "lonely", "Gone: file Songs/lonely.gp")
	// The closest word would be "sheets", were its file there.
	s.requireFound(t, "sheeets", "Chords: file Books/Chords/b sheet.pdf")
}

// An entry is missing when it has files and none of them is there, unless its user has the book on paper. A library
// that cannot be reached has no part in that.
func TestAResultSaysThatAllItsFilesAreMissing(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.entry(t, s.mine, "book", "", "Blues away", "", "Away/1.pdf", "Away/2.mp3")
	s.entry(t, s.shared, "tab", "", "Blues shared", "", "Away/3.gp")
	s.entry(t, s.mine, "book", "", "Blues half", "", "Away/4.pdf", "Here/4.mp3")
	s.entry(t, s.mine, "book", "", "Blues here", "", "Here/5.pdf")
	s.entry(t, s.mine, "book", "", "Blues on paper", "")
	owned := s.entry(t, s.mine, "book", "", "Blues owned", "", "Away/6.pdf")
	byHand := s.entry(t, s.mine, "book", "", "Blues by hand", "", "Away/7.pdf")
	course := s.entry(t, s.mine, "book", "", "Blues no longer a book", "", "Away/8.pdf")
	s.loose(t, s.mine, "tab", "Here/Blues loose.gp")
	s.exec(t, `UPDATE files SET missing_since = now() WHERE path LIKE 'Away/%'`)
	s.exec(t, `UPDATE libraries SET state = 'unreachable'`)
	s.exec(t, `UPDATE entries SET paper = true WHERE id = ANY($1)`, []uuid.UUID{owned, course})
	s.exec(t, `UPDATE entries SET own_kind = 'course' WHERE id = $1`, course)
	s.exec(t, `UPDATE entries SET by_hand = true WHERE id = $1`, byHand)

	for _, text := range []string{"", "blues"} {
		var got []string

		for _, result := range s.find(t, s.owner, library.SearchQuery{Text: text}).Results {
			if result.Missing {
				got = append(got, result.Title)
			}
		}

		requireNames(
			t,
			fmt.Sprintf("missing among the results of %q", text),
			got,
			"Blues away",
			"Blues no longer a book",
			"Blues shared",
		)
	}
}

func TestNobodyFindsAnythingOfAnotherUser(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.entry(t, s.mine, "book", "", "Example", "")
	// The words of the last two queries: one is there exactly, one is closer to it than "Example" is.
	s.entry(t, s.theirs, "book", "Exapmle", "Secret", "Hidden", "Books/Secret/Exmpell.pdf")
	s.loose(t, s.theirs, "tab", "Private.gp")

	for _, text := range []string{"secret", "hidden", "private", "secrte", "privaet", "pdf"} {
		s.requireFound(t, text)
	}

	s.requireFound(t, "exapmle", "Example: name")
	s.requireFound(t, "exmpel", "Example: name")
	s.requireFound(t, "", "Example")

	theirs := lines(s.find(t, s.other, library.SearchQuery{Text: "exmpel"}))
	requireNames(t, "results of the other user", theirs, "Secret: file Books/Secret/Exmpell.pdf")
	requireNames(t, "what the other user browses", lines(s.find(t, s.other, library.SearchQuery{})), "Secret")
}

func TestAnyTextIsAQuery(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.entry(t, s.mine, "tab", "", "Don't stop", "")

	for _, text := range []string{
		"!", "' | '", "&", ":*", "\\", "<->", "%", "\x00", "\xff", "(((", "stop & !zzz", "stop\x00\xffzzz",
		strings.Repeat("x", 5000), strings.Repeat("'\\ ", 2000), strings.Repeat("q ", 2000),
	} {
		s.requireFound(t, text)
	}

	for _, text := range []string{
		"don't", "stop:*", "!stop", "(stop", "stop | don", "<stop>", "don\\stop", "stop\x00",
		strings.Repeat("stop ", 2000),
	} {
		s.requireFound(t, text, "Don't stop: name")
	}
}

func TestACursorOfNobodyIsRefused(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	s.entry(t, s.mine, "tab", "", "One", "")
	s.entry(t, s.mine, "tab", "", "Two", "")

	encode := func(raw string) string { return base64.RawURLEncoding.EncodeToString([]byte(raw)) }
	id := uuid.NewV7().String()

	cursors := []string{
		"?", encode("0.false." + id), encode("x.false." + id + ".one"), encode("0.maybe." + id + ".one"),
		encode("0.false.x.one"), encode("0.false." + id + ".o\x00ne"), encode("0.false." + id + ".o\xffne"),
		encode("99999999999.false." + id + ".one"), encode("+0.false." + id + ".one"),
	}
	for _, cursor := range cursors {
		for _, text := range []string{"", "one"} {
			_, err := s.search.Find(t.Context(), s.owner, library.SearchQuery{Text: text, Cursor: cursor, Size: 1})
			if !errors.Is(err, library.ErrInvalidCursor) {
				t.Errorf("Find with the cursor %q = %v, want ErrInvalidCursor", cursor, err)
			}
		}
	}
}

// Entries that are named by their IDs are described as browsing shows them, under the same rule of who sees what.
func TestEntriesAreDescribedByTheirIDs(t *testing.T) {
	t.Parallel()

	s := newShelf(t)
	tenth := s.entry(t, s.mine, "tab", "Ann", "A", "", "Songs/Ann/a/take 10.gp")
	second := s.entry(t, s.shared, "tab", "Ann", "B", "", "Songs/Ann/b/Take 2.gp")
	// Two equal files are one entry; the one that is there gives the name.
	equal := s.entry(t, s.mine, "tab", "Ann", "C", "", "Songs/Ann/c/take 1.gp", "Songs/Ann/c/take 3.gp")
	missing := s.entry(t, s.mine, "tab", "Ann", "D", "", "Songs/Ann/d/take 11.gp")
	without := s.entry(t, s.mine, "tab", "Ann", "Take 12", "")
	course := s.entry(t, s.mine, "course", "Ann", "Take 4", "", "Courses/a.mp4", "Courses/b.mp4")
	book := s.entry(t, s.mine, "book", "Ann", "Take 5", "", "Books/one.pdf")
	foreign := s.entry(t, s.theirs, "tab", "Ann", "Foreign", "", "Songs/Ann/Foreign.gp")
	aside := s.entry(t, s.mine, "tab", "Ann", "Aside", "", "Songs/Ann/Aside.gp")
	s.entry(t, s.mine, "tab", "Ann", "Not asked for", "", "Songs/Ann/Other.gp")
	s.exec(t, `UPDATE files SET tuning = 'DADGAD'`)
	s.exec(t, `UPDATE files SET missing_since = now(), tuning = 'gone' WHERE path LIKE '%take 1.gp'`)
	s.exec(t, `UPDATE files SET missing_since = now() WHERE path LIKE '%take 11.gp'`)
	s.exec(t, `UPDATE files SET former_entry_id = entry_id, entry_id = $1 WHERE path LIKE '%Aside.gp'`, course)
	s.exec(t, `UPDATE libraries SET state = 'unreachable' WHERE id <> $1`, s.mine)

	ids := []uuid.UUID{tenth, second, equal, missing, without, course, book, foreign, aside, uuid.NewV7()}

	described, unreachable, err := s.search.Describe(t.Context(), s.owner, ids)
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}

	browsed := map[uuid.UUID]library.SearchResult{}
	for _, result := range s.find(t, s.owner, library.SearchQuery{}).Results {
		browsed[result.EntryID] = result
	}

	got := make([]string, len(described))
	for i, one := range described {
		got[i] = one.Title + "|" + one.FileName + "|" + one.Tuning

		if !reflect.DeepEqual(one.SearchResult, browsed[one.EntryID]) {
			t.Errorf("%s = %+v, browsing shows %+v", one.Title, one.SearchResult, browsed[one.EntryID])
		}
	}

	requireNames(t, "entries by the names of their files", got, "B|Take 2.gp|DADGAD", "C|take 3.gp|DADGAD",
		"Take 4||", "Take 5||", "A|take 10.gp|DADGAD", "D|take 11.gp|DADGAD", "Take 12||")

	if len(unreachable) != 1 || unreachable[0].ID != s.shared {
		t.Errorf("libraries out of reach = %v, want only the shared one", unreachable)
	}

	if described, _, err = s.search.Describe(t.Context(), s.owner, nil); err != nil || len(described) != 0 {
		t.Errorf("Describe of nothing = %v, %v", described, err)
	}
}
