package library

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// The functions in this file give entries their names: the title, the person and the description that were read, and
// whether they are guessed. Nothing else does that, so an entry has the names that its files and its place give it now,
// however it came to have them. A book of Calibre has the names that Calibre gives it, whatever its files say.
// Corrections are kept apart and never touched.

// withNames does change, which files files of the library anew, and names the entries that the files of the library had
// or could go back to before it, or have or can go back to after it. The caller has locked the row of the library.
//
// An entry can have files of two libraries. When both are changed at the same moment, neither change sees the other;
// the next reading of either library names the entry by all of its files.
func withNames(ctx context.Context, queries *dbq.Queries, library uuid.UUID, change func() error) error {
	named, err := entriesOf(ctx, queries, library)
	if err != nil {
		return err
	}

	err = change()
	if err != nil {
		return err
	}

	after, err := entriesOf(ctx, queries, library)
	if err != nil {
		return err
	}

	maps.Copy(named, after)

	return nameEntries(ctx, queries, slices.Collect(maps.Keys(named)))
}

// nameEntries names those of the entries ids that are still there by what is stored of their files and their place. A
// book that was added by hand has the names that its user gave it.
func nameEntries(ctx context.Context, queries *dbq.Queries, ids []uuid.UUID) error {
	entries, err := queries.ListEntriesToName(ctx, ids)
	if err != nil {
		return fmt.Errorf("listing the entries to name: %w", err)
	}

	files, choices, err := filesToName(ctx, queries, ids)
	if err != nil {
		return err
	}

	var names dbq.NameEntriesForReadingParams

	for _, entry := range entries {
		// A book of a Calibre library that is disconnected has no place, so without a file that names it, it keeps the
		// names that it had there.
		said := namesOf(entry, files[entry.ID], choices)
		if said.title == "" {
			continue
		}

		names.Ids, names.Describing = append(names.Ids, entry.ID), append(names.Describing, said.describedBy)
		names.Titles, names.Persons = append(names.Titles, said.title), append(names.Persons, said.person)
		names.Guessed = append(names.Guessed, said.guessed)
	}

	if err := queries.NameEntriesForReading(ctx, names); err != nil {
		return fmt.Errorf("naming entries: %w", err)
	}

	return nil
}

// nameByCalibre gives the entry id, a book of a library of Calibre, the names that Calibre has for it now.
func nameByCalibre(ctx context.Context, queries *dbq.Queries, library, id uuid.UUID, book *shelved) error {
	err := queries.NameCalibreEntryForReading(ctx, dbq.NameCalibreEntryForReadingParams{
		ID: id, LibraryID: library, CalibreUuid: book.uuid,
		Title: book.title, Person: book.person, Description: book.description,
	})
	if err != nil {
		return fmt.Errorf("naming a book of Calibre: %w", err)
	}

	return nil
}

// filesToName returns the files that can name the entries ids, by entry and each in the order of library and path, with
// what was chosen in their libraries.
func filesToName(ctx context.Context, queries *dbq.Queries, ids []uuid.UUID) (
	map[uuid.UUID][]dbq.ListFilesToNameRow, map[uuid.UUID]map[string]layout.Choice, error,
) {
	rows, err := queries.ListFilesToName(ctx, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("listing the files that name entries: %w", err)
	}

	files := make(map[uuid.UUID][]dbq.ListFilesToNameRow, len(ids))
	choices := make(map[uuid.UUID]map[string]layout.Choice)

	for i := range rows {
		file := &rows[i]
		files[file.EntryID] = append(files[file.EntryID], *file)

		if _, isKnown := choices[file.LibraryID]; !isKnown {
			made, err := decisionsAbout(ctx, queries, file.LibraryID)
			if err != nil {
				return nil, nil, err
			}

			choices[file.LibraryID] = choicesOf(made)
		}
	}

	return files, choices, nil
}

// hidingPlaces does change, by which users lose sight of library, as it was before. The shared entries whose place is
// there and that stay get another one, and are named: others must not learn the name of a folder or file that is
// private now, whatever became of the files there before. An entry of a user keeps its place, which this one knew.
func hidingPlaces(ctx context.Context, queries *dbq.Queries, library dbq.Library, change func() error) error {
	if library.OwnerID != nil {
		return change()
	}

	placed, err := queries.ListSharedEntriesPlacedIn(ctx, library.ID)
	if err != nil {
		return fmt.Errorf("listing the entries with a place in the library: %w", err)
	}

	err = change()
	if err != nil {
		return err
	}

	err = placeAnew(ctx, queries, placed)
	if err != nil {
		return err
	}

	return nameEntries(ctx, queries, placed)
}

// placeAnew gives those of the entries ids that are still there the place that a decision to make a book of the first
// joined folder or file that they have left would give, or else of the first file. A tab, track, video or document
// becomes a book, as it is not the file any more that it was.
func placeAnew(ctx context.Context, queries *dbq.Queries, ids []uuid.UUID) error {
	entries, err := queries.ListEntriesToName(ctx, ids)
	if err != nil {
		return fmt.Errorf("listing the entries to place: %w", err)
	}

	files, choices, err := filesToName(ctx, queries, ids)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		left := files[entry.ID]
		if len(left) == 0 {
			continue
		}

		joined := slices.IndexFunc(left, func(file dbq.ListFilesToNameRow) bool {
			return isJoined(&file, choices)
		})
		file := &left[max(joined, 0)]

		at := file.Path
		if joined >= 0 {
			at = layout.DecidedBy(file.Path, choices[file.LibraryID])
		}

		kind := layout.Book
		if isNew(entry.Kind) {
			kind = layout.Kind(entry.Kind)
		}

		place := layout.Named(kind, at, at == file.Path)

		err := queries.RenameEntryForReading(ctx, dbq.RenameEntryForReadingParams{
			ID: entry.ID, Kind: string(kind),
			PlaceTitle: place.Title, PlacePerson: place.Person, PlaceLibraryID: file.LibraryID,
		})
		if err != nil {
			return fmt.Errorf("storing the place of an entry: %w", err)
		}
	}

	return nil
}

// isJoined reports whether file is in its entry by a decision to join it.
func isJoined(file *dbq.ListFilesToNameRow, choices map[uuid.UUID]map[string]layout.Choice) bool {
	chosen := choices[file.LibraryID]

	return chosen[layout.DecidedBy(file.Path, chosen)] == layout.Joined
}

// entryNames is what was read of an entry.
type entryNames struct {
	title, person string
	guessed       bool
	describedBy   uuid.UUID // the file whose description it has; zero for none
}

// namesOf decides the names of entry by its files, with what was chosen in their libraries. The file that names it
// gives the title and the person, each by itself, and what it does not say comes from the place of the entry. They
// count as guessed unless the file says all that is shown. A course has the names of its place, and so has a document
// of a song, as the author in it is not the artist. A tab, track, video or document is named by the file that it was
// made of, whatever was joined to it, and without that file by its place.
func namesOf(
	entry dbq.ListEntriesToNameRow,
	files []dbq.ListFilesToNameRow,
	choices map[uuid.UUID]map[string]layout.Choice,
) entryNames {
	if len(files) > 0 && files[0].SetAside {
		choices = nil // Its files are here as they go back to it, when no decision is about them any more.
	}

	names := entryNames{title: entry.PlaceTitle, person: entry.PlacePerson, guessed: true}

	if isNew(entry.Kind) {
		if file := namingFile(files, choices); entry.Kind == string(layout.Book) && file != nil {
			names.takeFrom(file)
		}

		return names
	}

	file := madeOf(entry, files, choices)

	switch {
	case file == nil:
	case file.Kind == string(layout.Document) && layout.IsOfSong(file.Path, choices[file.LibraryID]):
		names.describedBy = file.ID
	default:
		names.takeFrom(file)
	}

	return names
}

// madeOf returns the one of files, all that entry has, that it was made of, or nil if that is not there: the first one
// in the library of its place that is not joined.
func madeOf(
	entry dbq.ListEntriesToNameRow,
	files []dbq.ListFilesToNameRow,
	choices map[uuid.UUID]map[string]layout.Choice,
) *dbq.ListFilesToNameRow {
	if entry.PlaceLibraryID == nil {
		return nil
	}

	for i := range files {
		if files[i].LibraryID == *entry.PlaceLibraryID && !isJoined(&files[i], choices) {
			return &files[i]
		}
	}

	return nil
}

// takeFrom takes from file what it says, in place of the names of a place.
func (n *entryNames) takeFrom(file *dbq.ListFilesToNameRow) {
	n.title, n.person = cmp.Or(file.Title, n.title), cmp.Or(file.Person, n.person)
	n.guessed = n.title != file.Title || n.person != file.Person
	n.describedBy = file.ID
}

// namingFile returns the one of files, all that a book has, that names it, or nil if its place does. A book that is one
// file is named by that. Else it is the first e-book with a title of those that the book is read with, or without one
// its PDF, if it is read with exactly one. A missing file counts only when all are missing.
func namingFile(
	files []dbq.ListFilesToNameRow,
	choices map[uuid.UUID]map[string]layout.Choice,
) *dbq.ListFilesToNameRow {
	if len(files) == 1 {
		if made, _ := originOf(files[0].Path, choices[files[0].LibraryID]); made == files[0].Path {
			return &files[0]
		}
	}

	var (
		ebook *dbq.ListFilesToNameRow
		pdfs  []*dbq.ListFilesToNameRow
	)

	for _, file := range readWith(files, choices) {
		switch {
		case file.Kind != string(layout.Ebook):
			pdfs = append(pdfs, file)
		case file.Title != "" && (ebook == nil || compareEbooks(file, ebook) < 0):
			ebook = file
		}
	}

	if ebook == nil && len(pdfs) == 1 {
		return pdfs[0]
	}

	return ebook
}

// readWith returns those of files, all that a book has, that it is read with: the ones that are there, or all if none
// is.
func readWith(
	files []dbq.ListFilesToNameRow,
	choices map[uuid.UUID]map[string]layout.Choice,
) []*dbq.ListFilesToNameRow {
	placed := make([]dbq.ListFilesOfEntryRow, len(files))
	for i := range files {
		placed[i] = dbq.ListFilesOfEntryRow{
			LibraryID: files[i].LibraryID, Path: files[i].Path, Kind: files[i].Kind, LibraryKind: files[i].LibraryKind,
		}
	}

	var present, missing []*dbq.ListFilesToNameRow

	tops, hasPresent := topFolders(placed, choices), false

	for i := range files {
		file := &files[i]
		hasPresent = hasPresent || file.MissingSince == nil

		switch {
		case !readsBook(&placed[i], choices[file.LibraryID], tops[file.LibraryID]):
		case file.MissingSince == nil:
			present = append(present, file)
		default:
			missing = append(missing, file)
		}
	}

	if hasPresent {
		return present
	}

	return missing
}

// compareEbooks orders e-books by how well their formats say what a book is, and then by path.
func compareEbooks(a, b *dbq.ListFilesToNameRow) int {
	rank := func(file *dbq.ListFilesToNameRow) int {
		return slices.Index([]string{".epub", ".azw3", ".fb2", ".mobi"}, strings.ToLower(path.Ext(file.Path)))
	}

	return cmp.Or(
		cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Path, b.Path), a.LibraryID.Compare(b.LibraryID),
	)
}
