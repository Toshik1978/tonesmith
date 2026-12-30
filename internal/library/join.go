package library

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"uuid"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// The functions in this file join equal books: an e-book in one library and what came with it in another one of the
// same owner. Such a join is a decision like that of a user, about the folder or file of the one book, and is only
// marked.

// joinEqual joins the equal books in the libraries of owner, nil for the shared ones, in one transaction. Before that
// it takes back the joins of earlier readings that have lost the book that took the other. Without either it locks
// nothing.
func (r *Readings) joinEqual(ctx context.Context, owner *uuid.UUID) error {
	queries := dbq.New(r.db)

	ended, endedErr := endedJoins(ctx, queries, owner)
	found, foundErr := equalBooks(ctx, queries, owner)

	if err := errors.Join(endedErr, foundErr); err != nil {
		return err
	}

	if len(ended) == 0 && len(found) == 0 {
		return nil
	}

	err := r.db.InTx(ctx, func(tx store.Tx) error { return rejoin(ctx, dbq.New(tx), owner, entriesOfJoins(ended)) })
	if err != nil {
		return fmt.Errorf("joining equal books: %w", err)
	}

	return nil
}

// rejoin takes back the joins of owner that have ended, and joins equal books. It locks all libraries of owner first,
// as a book that is let go can be equal to one of a third library. Users correct entries under the lock of the entry
// alone. So it locks the entries takers before it looks whether they keep what they took, and the equal books before
// it compares them for good: what a user wrote just before counts, and who comes later finds the entry set aside.
func rejoin(ctx context.Context, queries *dbq.Queries, owner *uuid.UUID, takers []uuid.UUID) error {
	libraries, err := queries.LockLibrariesOfOwner(ctx, owner)
	if err != nil {
		return fmt.Errorf("locking the libraries: %w", err)
	}

	if err = queries.LockEntries(ctx, takers); err != nil {
		return fmt.Errorf("locking the books: %w", err)
	}

	ended, err := endedJoins(ctx, queries, owner)
	if err != nil {
		return err
	}

	err = changeJoins(ctx, queries, libraries, ended, func(d *deciding, joins []Decision) error {
		paths := make([]string, len(joins))
		for i := range joins {
			paths[i] = joins[i].Path
		}

		return d.takeBack(ctx, paths)
	})
	if err != nil {
		return err
	}

	_, equal, err := booksByName(ctx, queries, owner)
	if err != nil {
		return err
	}

	if err = queries.LockEntries(ctx, equal); err != nil {
		return fmt.Errorf("locking the equal books: %w", err)
	}

	found, err := equalBooks(ctx, queries, owner)
	if err != nil {
		return err
	}

	return changeJoins(ctx, queries, libraries, found, func(d *deciding, joins []Decision) error {
		_, storeErr := d.store(ctx, joins)

		return storeErr
	})
}

// entriesOfJoins returns the entries that joins, by library, name.
func entriesOfJoins(joins map[uuid.UUID][]Decision) []uuid.UUID {
	var ids []uuid.UUID

	for _, all := range joins {
		for i := range all {
			ids = append(ids, all[i].Entry)
		}
	}

	return ids
}

// changeJoins does change with the joins of each of libraries, in the name of its owner.
func changeJoins(
	ctx context.Context,
	queries *dbq.Queries,
	libraries []dbq.Library,
	joins map[uuid.UUID][]Decision,
	change func(d *deciding, joins []Decision) error,
) error {
	for i := range libraries {
		library := &libraries[i]
		if len(joins[library.ID]) == 0 {
			continue
		}

		var owner uuid.UUID
		if library.OwnerID != nil {
			owner = *library.OwnerID
		}

		err := decideWithin(ctx, queries, owner, library.OwnerID == nil, *library, func(d *deciding) error {
			return change(d, joins[library.ID])
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// endedJoins returns, by library, the joins that readings made for owner and whose entry has nothing of its own any
// more: it is no book that Calibre has, and no file is there but for those that were joined so. An entry with
// corrections or a paper copy keeps what was joined to it.
func endedJoins(ctx context.Context, queries *dbq.Queries, owner *uuid.UUID) (map[uuid.UUID][]Decision, error) {
	joins, err := queries.ListAutomaticJoins(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("listing the joins of readings: %w", err)
	}

	automatic, ids := placesOfJoins(joins), make([]uuid.UUID, len(joins))
	for i := range joins {
		ids[i] = joins[i].EntryID
	}

	files, choices, err := filesToName(ctx, queries, ids)
	if err != nil {
		return nil, err
	}

	ended := make(map[uuid.UUID][]Decision)

	for i := range joins {
		join := &joins[i]
		if join.Own || hasOwn(files[join.EntryID], join.CalibreLibraryID, choices, automatic) {
			continue
		}

		ended[join.LibraryID] = append(ended[join.LibraryID], Decision{Path: join.Path, Entry: join.EntryID})
	}

	return ended, nil
}

// placesOfJoins returns the folders and files that joins are about.
func placesOfJoins(joins []dbq.ListAutomaticJoinsRow) map[libraryPlace]bool {
	places := make(map[libraryPlace]bool, len(joins))
	for i := range joins {
		places[libraryPlace{joins[i].LibraryID, joins[i].Path}] = true
	}

	return places
}

// hasOwn reports whether a book with files has something of its own. calibre is its library of Calibre, if any: a book
// without a file there is one that Calibre has, and one whose files there are all gone is taken for none.
func hasOwn(
	files []dbq.ListFilesToNameRow,
	calibre *uuid.UUID,
	choices map[uuid.UUID]map[string]layout.Choice,
	automatic map[libraryPlace]bool,
) bool {
	isInCalibre := calibre != nil

	for i := range files {
		file := &files[i]
		decided := libraryPlace{file.LibraryID, layout.DecidedBy(file.Path, choices[file.LibraryID])}

		if file.SetAside || automatic[decided] {
			continue
		}

		if file.MissingSince == nil {
			return true
		}

		isInCalibre = isInCalibre && file.LibraryID != *calibre
	}

	return isInCalibre
}

// The ranks of books by what they are read with, 0 for nothing. The best one of equal books takes the others.
const (
	rankPDF = iota + 1
	rankEbook
	rankCalibre
)

// comparedBook is a book that can be equal to others.
type comparedBook struct {
	dbq.ListBooksToCompareRow

	files []dbq.ListFilesToNameRow
	// libraries are those that it is in.
	libraries map[uuid.UUID]bool
	rank      int
	// isRead says that it has a file to read it with.
	isRead bool
}

// equalBooks returns, by library, how the equal books of owner are to be joined. Of several equal ones in different
// libraries the one of the highest rank takes those that nobody decided or corrected anything about, and with each what
// readings had joined to it, so that with one best book that has a file to read it does not matter which book was read
// first. Nothing is joined when the highest rank is not that of one alone, or when one library has two of them.
func equalBooks(ctx context.Context, queries *dbq.Queries, owner *uuid.UUID) (map[uuid.UUID][]Decision, error) {
	groups, ids, err := booksByName(ctx, queries, owner)
	if err != nil || len(ids) == 0 {
		return nil, err
	}

	files, choices, err := filesToName(ctx, queries, ids)
	if err != nil {
		return nil, err
	}

	made, err := queries.ListAutomaticJoins(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("listing the joins of readings: %w", err)
	}

	placed := placedBooks{
		queries: queries, choices: choices, made: made, automatic: placesOfJoins(made),
		folders: make(map[uuid.UUID]map[string]bookFolder),
	}
	joins := make(map[uuid.UUID][]Decision)

	for _, rows := range groups {
		taker, others := partsOf(rows, files, choices)

		for i := range others {
			places, err := placed.placesOf(ctx, &others[i])
			if err != nil {
				return nil, err
			}

			for _, place := range places {
				joins[place.library] = append(joins[place.library], Decision{
					Path: place.path, Choice: ChoiceEntry, Entry: taker, isAutomatic: true,
				})
			}
		}
	}

	return joins, nil
}

// placedBooks is what tells where books are.
type placedBooks struct {
	queries *dbq.Queries
	// choices are what is decided, by library, and made are the joins of readings, whose places are automatic.
	choices   map[uuid.UUID]map[string]layout.Choice
	made      []dbq.ListAutomaticJoinsRow
	automatic map[libraryPlace]bool
	// folders are what the layout has as books, by library, as far as it was asked for.
	folders map[uuid.UUID]map[string]bookFolder
}

// placesOf returns the folders and files to join so that all of book goes to another one: its own one, and those that
// readings had joined to it. There is none when it is not all of one plain folder.
func (p *placedBooks) placesOf(ctx context.Context, book *comparedBook) ([]libraryPlace, error) {
	own := withoutJoined(book.files, p.choices, p.automatic)
	if len(own) == 0 {
		return nil, nil
	}

	library := own[0].LibraryID
	if p.folders[library] == nil {
		folders, err := foldersOfBooks(ctx, p.queries, library)
		if err != nil {
			return nil, err
		}

		p.folders[library] = folders
	}

	folder, isOwn := ownFolder(book.ID, own, p.folders[library], p.choices[library])
	if !isOwn {
		return nil, nil
	}

	places := []libraryPlace{{library, folder}}

	for i := range p.made {
		if p.made[i].EntryID == book.ID {
			places = append(places, libraryPlace{p.made[i].LibraryID, p.made[i].Path})
		}
	}

	return places, nil
}

// withoutJoined returns those of files that did not come to their book by an automatic join.
func withoutJoined(
	files []dbq.ListFilesToNameRow,
	choices map[uuid.UUID]map[string]layout.Choice,
	automatic map[libraryPlace]bool,
) []dbq.ListFilesToNameRow {
	return slices.DeleteFunc(slices.Clone(files), func(file dbq.ListFilesToNameRow) bool {
		return automatic[libraryPlace{file.LibraryID, layout.DecidedBy(file.Path, choices[file.LibraryID])}]
	})
}

// partsOf returns the one of the equal books rows that takes others, and those that it could take, by what is known of
// the books alone.
func partsOf(
	rows []dbq.ListBooksToCompareRow,
	files map[uuid.UUID][]dbq.ListFilesToNameRow,
	choices map[uuid.UUID]map[string]layout.Choice,
) (uuid.UUID, []comparedBook) {
	books := make([]comparedBook, 0, len(rows))

	for _, row := range rows {
		if book, takesPart := compared(row, files[row.ID], choices); takesPart {
			books = append(books, book)
		}
	}

	taker := takerOf(books)
	if taker == nil {
		return uuid.UUID{}, nil
	}

	var others []comparedBook

	for i := range books {
		book := &books[i]
		if book.ID != taker.ID && book.IsPlain && (book.isRead || taker.isRead) {
			others = append(others, *book)
		}
	}

	return taker.ID, others
}

// booksByName returns the books of owner that have equal names, and the IDs of all of them.
func booksByName(
	ctx context.Context, queries *dbq.Queries, owner *uuid.UUID,
) ([][]dbq.ListBooksToCompareRow, []uuid.UUID, error) {
	rows, err := queries.ListBooksToCompare(ctx, owner)
	if err != nil {
		return nil, nil, fmt.Errorf("listing the books: %w", err)
	}

	named := make(map[string][]dbq.ListBooksToCompareRow, len(rows))

	for _, row := range rows {
		if key := nameKey(row.Title, row.Person); key != "" {
			named[key] = append(named[key], row)
		}
	}

	var (
		groups [][]dbq.ListBooksToCompareRow
		ids    []uuid.UUID
	)

	for _, key := range slices.Sorted(maps.Keys(named)) {
		if len(named[key]) < 2 { //nolint:mnd // one alone has no equal
			continue
		}

		groups = append(groups, named[key])
		for _, row := range named[key] {
			ids = append(ids, row.ID)
		}
	}

	return groups, ids, nil
}

// compared returns the book row, all of whose files are given, with what decides about joining it, and whether it takes
// part. One that has files of which none is there does not, and nor does one outside of Calibre as long as the facts of
// a file wait, as it may get another name.
func compared(
	row dbq.ListBooksToCompareRow,
	files []dbq.ListFilesToNameRow,
	choices map[uuid.UUID]map[string]layout.Choice,
) (comparedBook, bool) {
	book := comparedBook{ListBooksToCompareRow: row, files: files, libraries: make(map[uuid.UUID]bool)}
	if row.CalibreLibraryID != nil {
		book.libraries[*row.CalibreLibraryID] = true
	}

	isThere := len(files) == 0

	for i := range files {
		book.libraries[files[i].LibraryID] = true

		if files[i].MissingSince != nil {
			continue
		}

		isThere = true

		if row.CalibreLibraryID == nil && files[i].FactsState == factsWaiting {
			return book, false
		}
	}

	for _, file := range readWith(files, choices) {
		book.rank, book.isRead = max(book.rank, rankPDF), true
		if file.Kind == string(layout.Ebook) {
			book.rank = rankEbook
		}
	}

	if row.CalibreLibraryID != nil {
		book.rank = rankCalibre
	}

	return book, isThere
}

// takerOf returns the one of equal books that takes others, or nil if there is none.
func takerOf(books []comparedBook) *comparedBook {
	var taker *comparedBook

	isAlone, seen := false, make(map[uuid.UUID]bool)

	for i := range books {
		book := &books[i]

		for library := range book.libraries {
			if seen[library] {
				return nil
			}

			seen[library] = true
		}

		if taker == nil || book.rank > taker.rank {
			taker, isAlone = book, true
		} else if book.rank == taker.rank {
			isAlone = false
		}
	}

	if !isAlone {
		return nil
	}

	return taker
}

// bookFolder is a folder or file that the layout has as a book, with the number of its files that each entry has.
type bookFolder map[uuid.UUID]int

// foldersOfBooks returns what the layout has as books in a library, by path.
func foldersOfBooks(ctx context.Context, queries *dbq.Queries, library uuid.UUID) (map[string]bookFolder, error) {
	rows, err := queries.ListFilesForReading(ctx, library)
	if err != nil {
		return nil, fmt.Errorf("listing the files: %w", err)
	}

	files, paths := byPath(rows), make([]string, len(rows))
	for i := range rows {
		paths[i] = rows[i].Path
	}

	folders := make(map[string]bookFolder)

	for _, entry := range layout.File(paths, nil).Entries {
		if entry.Kind != layout.Book {
			continue
		}

		folders[entry.Key] = make(bookFolder)

		for _, path := range entry.Files {
			if id := files[path].EntryID; id != nil {
				folders[entry.Key][*id]++
			}
		}
	}

	return folders, nil
}

// ownFolder returns the folder or file that the layout has as the book id, if its own files are all of that and
// nothing else, and nothing was decided about it, what is in it or what it is in. folders and choices are those of the
// library of the first file.
func ownFolder(
	id uuid.UUID, files []dbq.ListFilesToNameRow, folders map[string]bookFolder, choices map[string]layout.Choice,
) (string, bool) {
	entries := layout.File([]string{files[0].Path}, nil).Entries
	if len(entries) == 0 {
		return "", false
	}

	path := entries[0].Key
	if folder := folders[path]; len(folder) != 1 || folder[id] != len(files) {
		return "", false
	}

	for decided := range choices {
		if within(decided, path) || within(path, decided) {
			return "", false
		}
	}

	return path, true
}

// nameKey returns a text that two books have in common whose title and person are equal, each without regard to case,
// accents and punctuation. It is empty when one of them has neither a letter nor a digit: such a book equals none.
func nameKey(title, person string) string {
	title, person = foldName(title), foldName(person)
	if title == "" || person == "" {
		return ""
	}

	return title + "\n" + person
}

// foldName returns the words of a name in one spelling. An apostrophe does not part them, any other sign does. A sharp
// or flat after a letter stays, as it tells keys apart.
func foldName(name string) string {
	var folded strings.Builder

	var last rune // the last letter or digit, 0 after a sign

	isApart := false

	for _, char := range norm.NFKD.String(cases.Fold().String(name)) {
		char = spelled(char, last)

		switch {
		case unicode.IsLetter(char), unicode.IsNumber(char):
			if isApart && folded.Len() > 0 {
				folded.WriteByte(' ')
			}

			folded.WriteRune(char)

			last, isApart = char, false
		case isKeptMark(char, last):
			folded.WriteRune(char)
		case char == '#' && unicode.IsLetter(last):
			folded.WriteByte('#')

			last, isApart = 0, true
		case unicode.IsMark(char), strings.ContainsRune("'’ʼ", char):
		default:
			last, isApart = 0, true
		}
	}

	return folded.String()
}

// spelled returns char as most write it: a sharp as "#", and a flat that follows the letter last as "b".
func spelled(char, last rune) rune {
	switch {
	case char == '♯':
		return '#'
	case char == '♭' && unicode.IsLetter(last):
		return 'b'
	default:
		return char
	}
}

// isKeptMark reports whether char is a mark that tells words apart when it follows the letter last. Accents are dropped
// in scripts where many type the same word without them. In other scripts such marks can be vowels or other letters.
func isKeptMark(char, last rune) bool {
	return unicode.IsMark(char) && last != 0 && !unicode.In(last, unicode.Latin, unicode.Greek, unicode.Cyrillic)
}
