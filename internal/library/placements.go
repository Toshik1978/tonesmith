package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

var (
	// ErrPlaceNotFound is returned for a decision about a library or a path that is not there or belongs to another
	// user, for one that names an entry that cannot be joined, and for a new book or course that would get no file.
	// Which of them it is, is not told.
	ErrPlaceNotFound = errors.New("library: no such folder, file or entry to decide about")
	// ErrCorrectionsLost is returned for a decision that would delete an entry on which the user corrected something or
	// noted a paper copy, unless they want that.
	ErrCorrectionsLost = errors.New("library: an entry with corrections would be deleted")
	// ErrLibraryShared is returned to a user who is no administrator for a decision about a library that everyone sees.
	ErrLibraryShared = errors.New("library: only administrators decide about a shared library")
)

// The choices of a user about a folder or a file.
const (
	// ChoiceBook and ChoiceCourse make it a new book or course, which is named after it.
	ChoiceBook   = "book"
	ChoiceCourse = "course"
	// ChoiceEntry joins it to a book or course that is there.
	ChoiceEntry = "entry"
	// ChoiceSingle makes each of its files an entry of its own.
	ChoiceSingle = "single"
	// ChoiceLeftOut keeps it out of the library, the list of what waits and the search.
	ChoiceLeftOut = "left_out"
)

// Decision is what a user says about a folder or a file.
type Decision struct {
	Library uuid.UUID
	// Path is relative to the folder of the library.
	Path string
	// Choice is one of the choices above.
	Choice string
	// Entry is the entry to join, for [ChoiceEntry]; else it is not looked at.
	Entry uuid.UUID
	// LoseCorrections says that an entry with corrections may be deleted.
	LoseCorrections bool
}

// Placement is a decision that is stored.
type Placement struct {
	Library     uuid.UUID
	LibraryName string
	// Shared says that every user sees what is in the library.
	Shared bool
	Path   string
	Choice string
	// Entry is the entry that was made or joined; nil for the other choices.
	Entry *PlacedEntry
}

// PlacedEntry is the entry of a decision as it is shown.
type PlacedEntry struct {
	ID          uuid.UUID
	Kind, Title string
}

// PlacementPage is one page of decisions.
type PlacementPage struct {
	Placements []Placement
	// NextCursor returns the decisions after this page; empty when this is the last page.
	NextCursor string
}

// Placements keeps what users decide about the folders and files of their libraries, and files these by it. For a file
// the decision about itself or the nearest folder above it counts, before the layout. Nothing on the disk is opened or
// changed. It is safe for concurrent use.
type Placements struct {
	db *store.DB
}

// NewPlacements returns a Placements service on db.
func NewPlacements(db *store.DB) *Placements { return &Placements{db: db} }

// List returns a page of the decisions about the libraries of user, and for an administrator about the shared ones,
// too: by library and then by path. It returns [ErrInvalidCursor] for a cursor it did not issue.
func (p *Placements) List(
	ctx context.Context, user uuid.UUID, isAdmin bool, cursor string, size int,
) (PlacementPage, error) {
	placements, err := ListPlacements(ctx, dbq.New(p.db), user, isAdmin)
	if err != nil {
		return PlacementPage{}, err
	}

	page, next, err := pageOfPlaces(placements, cursor, size, func(placement *Placement) libraryPlace {
		return libraryPlace{library: placement.Library, path: placement.Path}
	})

	return PlacementPage{Placements: page, NextCursor: next}, err
}

// Decide stores a decision of user, who may be an administrator, in place of an earlier one about the same path, and
// files the files anew that it is about. A file keeps the entry that it had before the first
// decision about it and goes back there when none is left; until then that entry is set aside if it has no other file,
// and nobody sees it. Any other entry that is left without files is deleted with its corrections, unless it was added
// by hand.
// It returns [ErrPlaceNotFound], [ErrLibraryShared] or [ErrCorrectionsLost] for what it refuses, and changes nothing
// then.
func (p *Placements) Decide(
	ctx context.Context, user uuid.UUID, isAdmin bool, decision Decision,
) (Placement, error) {
	err := p.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		library, txErr := lockToDecide(ctx, queries, user, isAdmin, decision.Library)
		if txErr != nil {
			return txErr
		}

		return decide(ctx, queries, user, isAdmin, library, decision)
	})
	if err != nil {
		return Placement{}, fmt.Errorf("deciding about a folder or file: %w", err)
	}

	placements, err := ListPlacements(ctx, dbq.New(p.db), user, isAdmin)
	if err != nil {
		return Placement{}, err
	}

	for _, placement := range placements {
		if placement.Library == decision.Library && placement.Path == decision.Path {
			return placement, nil
		}
	}

	return Placement{}, ErrPlaceNotFound // Taken back meanwhile.
}

// Undo takes the decision about path back for user, who may be an administrator, and files the files anew that it was
// about. What becomes of entries is as with [Placements.Decide], and so is what it refuses; a path without a decision
// is [ErrPlaceNotFound]. loseCorrections is as in [Decision].
func (p *Placements) Undo(
	ctx context.Context, user uuid.UUID, isAdmin bool, id uuid.UUID, path string, loseCorrections bool,
) error {
	err := p.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		library, txErr := lockToDecide(ctx, queries, user, isAdmin, id)
		if txErr != nil {
			return txErr
		}

		rows, before, txErr := filesAndDecisions(ctx, queries, id)
		if txErr != nil {
			return txErr
		}

		if _, decided := before[path]; !decided {
			return ErrPlaceNotFound
		}

		_, txErr = queries.DeletePlacement(ctx, dbq.DeletePlacementParams{
			LibraryID: id, Path: path, UserID: user, IsAdmin: isAdmin,
		})
		if txErr != nil {
			return fmt.Errorf("deleting the decision: %w", txErr)
		}

		after := maps.Clone(before)
		delete(after, path)

		return unlessWanted(refile(ctx, queries, library, rows, path, before, after), loseCorrections)
	})
	if err != nil {
		return fmt.Errorf("taking a decision back: %w", err)
	}

	return nil
}

// ListPlacements returns, in no order, all decisions about the libraries of user, and for an administrator about the
// shared ones, too.
func ListPlacements(ctx context.Context, queries *dbq.Queries, user uuid.UUID, isAdmin bool) ([]Placement, error) {
	rows, err := queries.ListPlacements(ctx, dbq.ListPlacementsParams{UserID: user, IsAdmin: isAdmin})
	if err != nil {
		return nil, fmt.Errorf("listing the decisions: %w", err)
	}

	placements := make([]Placement, len(rows))
	for i := range rows {
		row := &rows[i]
		placements[i] = Placement{
			Library: row.LibraryID, LibraryName: row.LibraryName, Shared: row.Shared, Path: row.Path,
			Choice: row.Choice,
		}

		if row.EntryID != nil {
			placements[i].Entry = &PlacedEntry{ID: *row.EntryID, Kind: row.Kind, Title: row.Title}
		}

		if row.Choice == string(layout.New) {
			placements[i].Choice = row.MadeKind
		}
	}

	return placements, nil
}

// lockToDecide returns the library id with its row locked until the transaction of queries ends, if user decides about
// it: it is theirs, or shared and they are an administrator. Else it returns [ErrPlaceNotFound] or [ErrLibraryShared].
func lockToDecide(
	ctx context.Context, queries *dbq.Queries, user uuid.UUID, isAdmin bool, id uuid.UUID,
) (dbq.Library, error) {
	library, err := queries.LockLibraryToDecide(ctx, dbq.LockLibraryToDecideParams{ID: id, UserID: user})

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return dbq.Library{}, ErrPlaceNotFound
	case err != nil:
		return dbq.Library{}, fmt.Errorf("locking the library: %w", err)
	case library.OwnerID == nil && !isAdmin:
		return dbq.Library{}, ErrLibraryShared
	}

	return library, nil
}

func filesAndDecisions(
	ctx context.Context, queries *dbq.Queries, library uuid.UUID,
) ([]dbq.ListFilesForReadingRow, decisions, error) {
	rows, err := queries.ListFilesForReading(ctx, library)
	if err != nil {
		return nil, nil, fmt.Errorf("listing the files: %w", err)
	}

	made, err := decisionsAbout(ctx, queries, library)

	return rows, made, err
}

// decide stores the decision about the library, whose row is locked, and files by it.
func decide(
	ctx context.Context, queries *dbq.Queries, user uuid.UUID, isAdmin bool, library dbq.Library, decision Decision,
) error {
	rows, before, err := filesAndDecisions(ctx, queries, library.ID)
	if err != nil {
		return err
	}

	if !isKnown(rows, decision.Path) {
		return ErrPlaceNotFound
	}

	if made := before[decision.Path]; isNew(decision.Choice) && made.Choice == string(layout.New) {
		return sayKind(ctx, queries, *made.EntryID, decision.Choice)
	}

	placement, err := entryToPlace(ctx, queries, library, rows, decision)
	if err != nil {
		return err
	}

	_, err = queries.PutPlacement(ctx, dbq.PutPlacementParams{
		LibraryID: library.ID, Path: placement.Path, Choice: placement.Choice, EntryID: placement.EntryID,
		UserID: user, IsAdmin: isAdmin,
	})
	if err != nil {
		return fmt.Errorf("storing the decision: %w", err)
	}

	after := maps.Clone(before)
	after[decision.Path] = placement

	err = unlessWanted(refile(ctx, queries, library, rows, decision.Path, before, after), decision.LoseCorrections)
	if err != nil || !isNew(decision.Choice) {
		return err
	}

	return requireFiles(ctx, queries, *placement.EntryID)
}

// unlessWanted returns err, but nil for [ErrCorrectionsLost] when the user wants that.
func unlessWanted(err error, loseCorrections bool) error {
	if loseCorrections && errors.Is(err, ErrCorrectionsLost) {
		return nil
	}

	return err
}

// requireFiles returns [ErrPlaceNotFound] when the new entry id got no file: nearer decisions can have them all, and
// files that were missing before stay without an entry.
func requireFiles(ctx context.Context, queries *dbq.Queries, id uuid.UUID) error {
	count, err := queries.CountFilesOfEntry(ctx, id)
	if err != nil {
		return fmt.Errorf("counting the files of the new entry: %w", err)
	}

	if count.Files == 0 {
		return ErrPlaceNotFound
	}

	return nil
}

// isKnown reports whether one of the files of a library is at path or below it. The path comes from the user: it is
// compared with what is stored and leads to nothing on the disk.
func isKnown(files []dbq.ListFilesForReadingRow, path string) bool {
	return slices.ContainsFunc(files, func(file dbq.ListFilesForReadingRow) bool {
		return file.Path == path || strings.HasPrefix(file.Path, path+"/")
	})
}

// isNew reports whether a choice of the user makes a new entry, whose kind it is then.
func isNew(choice string) bool { return choice == ChoiceBook || choice == ChoiceCourse }

// sayKind stores that the entry id, which a decision made, is a book or a course.
func sayKind(ctx context.Context, queries *dbq.Queries, id uuid.UUID, kind string) error {
	if err := queries.SetKindOfPlacedEntry(ctx, dbq.SetKindOfPlacedEntryParams{ID: id, Kind: kind}); err != nil {
		return fmt.Errorf("storing the kind of an entry: %w", err)
	}

	return nil
}

// entryToPlace returns the decision as it is stored, with the entry that it names: a new one, or the one to join, whose
// row it locks. It returns [ErrPlaceNotFound] for one that cannot be joined.
func entryToPlace(
	ctx context.Context,
	queries *dbq.Queries,
	library dbq.Library,
	rows []dbq.ListFilesForReadingRow,
	decision Decision,
) (dbq.ListPlacementsForReadingRow, error) {
	placement := dbq.ListPlacementsForReadingRow{Path: decision.Path, Choice: decision.Choice}

	var err error

	switch {
	case isNew(decision.Choice):
		isFile := byPath(rows)[decision.Path] != nil
		entry := layout.Named(layout.Kind(decision.Choice), decision.Path, isFile)
		placement.Choice = string(layout.New)
		placement.EntryID, err = createEntry(ctx, queries, library.OwnerID, entry, true)
	case decision.Choice == ChoiceEntry:
		var id uuid.UUID

		id, err = queries.LockEntryToJoin(ctx, dbq.LockEntryToJoinParams{ID: decision.Entry, OwnerID: library.OwnerID})
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrPlaceNotFound
		}

		placement.EntryID = &id
	}

	if err != nil {
		return placement, fmt.Errorf("finding the entry of the decision: %w", err)
	}

	return placement, nil
}
