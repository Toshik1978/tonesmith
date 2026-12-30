package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/library/scan"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// The functions in this file make the entries of a library of Calibre agree with what Calibre has. Each book with the
// tag is one entry, found by its UUID. The layout of folders and the facts of files say nothing about them.

// errLibraryChanged is returned when the tag or the audience of a library of Calibre changed while it was read.
var errLibraryChanged = errors.New("the library changed during the reading")

// errNoTaggedBooks is returned when no book of a library of Calibre has its tag. Nothing is stored then: the tag was
// renamed, or another database is in the folder, and nobody agreed to lose the corrections of all books.
var errNoTaggedBooks = errors.New("no book in Calibre has the tag")

// readCalibre reads the library row of Calibre in folder, and returns what [Readings.read] does. When the tag or the
// audience changes meanwhile, it starts again, and at the second time returns [errLibraryChanged]: the job then tries
// again later.
func (r *Readings) readCalibre(ctx context.Context, folder *scan.Folder, row dbq.Library) (changes, int, error) {
	found, files, err := r.readCalibreOnce(ctx, folder, row)
	if !errors.Is(err, errLibraryChanged) {
		return found, files, err
	}

	row, err = dbq.New(r.db).GetLibraryOfAnyOwner(ctx, row.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return changes{}, 0, ErrLibraryNotFound
	}

	if err != nil {
		return changes{}, 0, fmt.Errorf("looking the library up again: %w", err)
	}

	return r.readCalibreOnce(ctx, folder, row)
}

func (r *Readings) readCalibreOnce(ctx context.Context, folder *scan.Folder, row dbq.Library) (changes, int, error) {
	if err := r.setState(ctx, row.ID, stateReading); err != nil {
		return changes{}, 0, err
	}

	books, found, err := r.compareShelf(ctx, folder, row)
	if err != nil {
		return changes{}, 0, err
	}

	var files int

	err = r.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		txErr := lockUnchanged(ctx, queries, row)
		if txErr != nil {
			return txErr
		}

		if !books.isUnchanged {
			if len(books.tagged) == 0 {
				return errNoTaggedBooks
			}

			txErr = r.storeShelf(ctx, queries, row, &books, &found)
			if txErr != nil {
				return txErr
			}
		}

		files, txErr = countThere(ctx, queries, row.ID)
		if txErr != nil {
			return txErr
		}

		return r.complete(ctx, queries, row.ID, books.fingerprint, found.skipped)
	})
	if err != nil {
		return changes{}, 0, fmt.Errorf("storing the books: %w", err)
	}

	return found, files, nil
}

// compareShelf returns what the library row in folder has, with the fingerprint that is to be stored, and how its files
// differ from what is stored.
func (r *Readings) compareShelf(ctx context.Context, folder *scan.Folder, row dbq.Library) (shelf, changes, error) {
	rows, err := dbq.New(r.db).ListFilesForReading(ctx, row.ID)
	if err != nil {
		return shelf{}, changes{}, fmt.Errorf("listing the known files: %w", err)
	}

	books, err := readShelf(ctx, folder, row)
	if err != nil {
		return shelf{}, changes{}, err
	}

	if books.isUnchanged {
		return books, changes{skipped: int(row.SkippedFiles)}, nil
	}

	found, err := differences(ctx, folder, rows, books.listing)
	if err != nil {
		return shelf{}, changes{}, err
	}

	if !books.isWhole() || found.skipped > books.listing.Skipped {
		books.fingerprint = ""
	}

	found.skipped += books.skipped + unknownAmong(books.absent, rows)

	return books, found, nil
}

// lockUnchanged locks the row of a library of Calibre until the transaction of queries ends. It returns
// [errLibraryChanged] unless the library still has the tag, the fingerprint and the owner of row.
func lockUnchanged(ctx context.Context, queries *dbq.Queries, row dbq.Library) error {
	now, err := lockLibrary(ctx, queries, row.ID)
	if err != nil {
		return err
	}

	if now.Tag != row.Tag || now.Fingerprint != row.Fingerprint || libraryOf(now).OwnerID != libraryOf(row).OwnerID {
		return errLibraryChanged
	}

	return nil
}

// unknownAmong returns how many of the files at paths, which are not there, are in none of rows: those that are known
// are shown as missing.
func unknownAmong(paths []string, rows []dbq.ListFilesForReadingRow) int {
	known, count := byPath(rows), 0

	for _, path := range paths {
		if known[path] == nil {
			count++
		}
	}

	return count
}

// countThere returns how many files of the library id are there.
func countThere(ctx context.Context, queries *dbq.Queries, id uuid.UUID) (int, error) {
	rows, err := queries.ListFilesForReading(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("listing the files: %w", err)
	}

	return len(slices.DeleteFunc(rows, func(file dbq.ListFilesForReadingRow) bool { return !isThere(file) })), nil
}

// shelving is what is known while the books of a library of Calibre are stored.
type shelving struct {
	queries *dbq.Queries
	library dbq.Library
	// entries are those of the books with the tag, by UUID, and orphans those of books that Calibre has no more.
	entries map[string]uuid.UUID
	orphans map[uuid.UUID]bool
	// files are those of the library as they are now, by path.
	files map[string]*dbq.ListFilesForReadingRow
}

// storeShelf stores the books of the library row, which is locked, with their files, of which found has the changes. A
// book that has lost the tag goes with its corrections. One that Calibre has no more stays with its missing files.
func (r *Readings) storeShelf(
	ctx context.Context, queries *dbq.Queries, row dbq.Library, books *shelf, found *changes,
) error {
	stored, err := queries.ListCalibreEntriesForReading(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("listing the stored books: %w", err)
	}

	state := shelving{
		queries: queries, library: row, entries: make(map[string]uuid.UUID), orphans: make(map[uuid.UUID]bool),
	}

	// Before the files, so that none of theirs is taken for one that was renamed.
	err = letGo(ctx, queries, row, state.sort(stored, books.known))
	if err != nil {
		return err
	}

	rows, err := queries.ListFilesForReading(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("listing the files of before: %w", err)
	}

	_, err = storeFiles(ctx, queries, row.ID, rows, found, r.clock.Now())
	if err != nil {
		return err
	}

	rows, err = queries.ListFilesForReading(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("listing the files of now: %w", err)
	}

	state.files = byPath(rows)

	for i := range books.tagged {
		err = state.shelve(ctx, &books.tagged[i])
		if err != nil {
			return err
		}
	}

	return state.deleteOrphans(ctx)
}

// sort notes which of the stored entries have the tag and which are orphans, and returns the others, whose books have
// lost the tag. known is as in [shelf].
func (s *shelving) sort(stored []dbq.ListCalibreEntriesForReadingRow, known map[string]bool) []uuid.UUID {
	var untagged []uuid.UUID

	for _, entry := range stored {
		hasTag, isInCalibre := known[entry.CalibreUuid]

		switch {
		case hasTag:
			s.entries[entry.CalibreUuid] = entry.ID
		case isInCalibre:
			untagged = append(untagged, entry.ID)
		default:
			s.orphans[entry.ID] = true
		}
	}

	return untagged
}

// shelve gives book its entry, its names and its files.
func (s *shelving) shelve(ctx context.Context, book *shelved) error {
	id, isStored := s.entryOf(book)
	if !isStored {
		id = uuid.NewV7()

		err := s.queries.CreateEntry(ctx, dbq.CreateEntryParams{
			ID: id, OwnerID: s.library.OwnerID, Kind: string(layout.Book), Title: book.title,
			CalibreLibraryID: &s.library.ID, CalibreUuid: &book.uuid,
		})
		if err != nil {
			return fmt.Errorf("storing a book: %w", err)
		}
	}

	if err := nameByCalibre(ctx, s.queries, s.library.ID, id, book); err != nil {
		return err
	}

	var unfiled []uuid.UUID

	for _, path := range book.files {
		if file := s.files[path]; file != nil && (file.EntryID == nil || *file.EntryID != id) {
			unfiled = append(unfiled, file.ID)
		}
	}

	return setEntry(ctx, s.queries, s.library.ID, id, unfiled)
}

// entryOf returns the entry of book, if there is one: that with its UUID, or else the first orphan that has a file of
// the book, by their paths. A book that was deleted in Calibre and added again has another UUID, and is the same to its
// user.
func (s *shelving) entryOf(book *shelved) (uuid.UUID, bool) {
	if id, isStored := s.entries[book.uuid]; isStored {
		return id, true
	}

	for _, path := range book.files {
		if file := s.files[path]; file != nil && file.EntryID != nil && s.orphans[*file.EntryID] {
			delete(s.orphans, *file.EntryID)

			return *file.EntryID, true
		}
	}

	return uuid.Nil(), false
}

// deleteOrphans deletes those of the orphans that have no file: nothing of them could be missing.
func (s *shelving) deleteOrphans(ctx context.Context) error {
	ids := slices.Collect(maps.Keys(s.orphans))

	// Another library can give one of them a file at this moment.
	if err := s.queries.LockEntries(ctx, ids); err != nil {
		return fmt.Errorf("locking the books that Calibre has no more: %w", err)
	}

	err := s.queries.DeleteCalibreEntriesLeftEmpty(ctx, dbq.DeleteCalibreEntriesLeftEmptyParams{
		LibraryID: s.library.ID, Ids: ids,
	})
	if err != nil {
		return fmt.Errorf("deleting the books that Calibre has no more: %w", err)
	}

	return nil
}

// letGo takes the entries ids out of the library of Calibre row, as it is or was before its audience changed, with
// their files there and the description. They are deleted with their corrections, but for those with files of another
// library. Such a shared one is named by what is left, for others may no longer learn what Calibre said. One of a
// user, who knew it, keeps its names.
func letGo(ctx context.Context, queries *dbq.Queries, row dbq.Library, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}

	err := queries.DeleteFilesOfEntriesInLibrary(ctx, dbq.DeleteFilesOfEntriesInLibraryParams{
		LibraryID: row.ID, Ids: ids,
	})
	if err != nil {
		return fmt.Errorf("deleting the files of books: %w", err)
	}

	err = queries.ReleaseCalibreEntries(ctx, dbq.ReleaseCalibreEntriesParams{LibraryID: row.ID, Ids: ids})
	if err != nil {
		return fmt.Errorf("taking books out of the library: %w", err)
	}

	// Whoever changes the library was told that the corrections go.
	err = unlessWanted(deleteLeftEmpty(ctx, queries, ids), true)
	if err != nil || row.OwnerID != nil {
		return err
	}

	err = placeAnew(ctx, queries, ids)
	if err != nil {
		return err
	}

	return nameEntries(ctx, queries, ids)
}

// letGoOfAll is [letGo] for all books of the library row.
func letGoOfAll(ctx context.Context, queries *dbq.Queries, row dbq.Library) error {
	stored, err := queries.ListCalibreEntriesForReading(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("listing the books: %w", err)
	}

	ids := make([]uuid.UUID, len(stored))
	for i := range stored {
		ids[i] = stored[i].ID
	}

	return letGo(ctx, queries, row, ids)
}
