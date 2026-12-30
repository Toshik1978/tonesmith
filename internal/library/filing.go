package library

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// The functions in this file give files their entries, by the decisions of the user and else by the layout. A reading
// does it for new files and a decision for those that it is about. The caller has locked the row of the library.

// decisions are what was decided about the folders and files of a library, by path.
type decisions map[string]dbq.ListPlacementsForReadingRow

func decisionsAbout(ctx context.Context, queries *dbq.Queries, library uuid.UUID) (decisions, error) {
	rows, err := queries.ListPlacementsForReading(ctx, library)
	if err != nil {
		return nil, fmt.Errorf("listing the decisions: %w", err)
	}

	made := make(decisions, len(rows))
	for _, row := range rows {
		made[row.Path] = row
	}

	return made, nil
}

// choicesOf returns the decisions as the layout takes them.
func choicesOf(made decisions) map[string]layout.Choice {
	choices := make(map[string]layout.Choice, len(made))
	for path, decision := range made {
		choices[path] = layout.Choice(decision.Choice)
	}

	return choices
}

// fileUnfiled files the files of the library row that are there and have no entry, and returns how many files are
// there.
func fileUnfiled(ctx context.Context, queries *dbq.Queries, library dbq.Library) (int, error) {
	rows, err := queries.ListFilesForReading(ctx, library.ID)
	if err != nil {
		return 0, fmt.Errorf("listing the files: %w", err)
	}

	made, err := decisionsAbout(ctx, queries, library.ID)
	if err != nil {
		return 0, err
	}

	present := 0

	for i := range rows {
		if isThere(rows[i]) {
			present++
		}
	}

	return present, fileRows(ctx, queries, library, rows, made, nil)
}

// fileRows gives each of the files rows of a library that has no entry the one that the decisions or the layout have
// for it, or marks it as left out. One that no decision is about any more goes back to the entry that is kept for it. A
// missing file is only filed when it is one of moved.
func fileRows(
	ctx context.Context,
	queries *dbq.Queries,
	library dbq.Library,
	rows []dbq.ListFilesForReadingRow,
	made decisions,
	moved map[uuid.UUID]bool,
) error {
	paths := make([]string, len(rows))
	for i := range rows {
		paths[i] = rows[i].Path
	}

	choices := choicesOf(made)
	if err := returnToEntries(ctx, queries, library.ID, rows, choices); err != nil {
		return err
	}

	files, filing := byPath(rows), layout.File(paths, choices)

	for _, entry := range filing.Entries {
		if err := fileEntry(ctx, queries, library, entry, files, moved); err != nil {
			return err
		}
	}

	for path, placed := range filing.Placed {
		_, unfiled := filed(placed, files, moved)
		if err := setEntry(ctx, queries, library.ID, *made[path].EntryID, unfiled); err != nil {
			return err
		}
	}

	return leaveOut(ctx, queries, library.ID, filing.LeftOut, files)
}

// returnToEntries puts those of the files rows back into the entry that is kept for them that no choice is about any
// more. For an entry that is one file, what was read is said anew: it may have been changed meanwhile.
func returnToEntries(
	ctx context.Context,
	queries *dbq.Queries,
	library uuid.UUID,
	rows []dbq.ListFilesForReadingRow,
	choices map[string]layout.Choice,
) error {
	var returned []*dbq.ListFilesForReadingRow

	for i := range rows {
		if rows[i].FormerEntryID != nil && layout.DecidedBy(rows[i].Path, choices) == "" {
			returned = append(returned, &rows[i])
		}
	}

	if len(returned) == 0 {
		return nil
	}

	ids := make([]uuid.UUID, len(returned))
	for i, file := range returned {
		ids[i] = file.ID
		file.EntryID, file.LeftOut, file.FormerEntryID = file.FormerEntryID, false, nil
	}

	err := queries.ReturnFilesToEntry(ctx, dbq.ReturnFilesToEntryParams{LibraryID: library, Ids: ids})
	if err != nil {
		return fmt.Errorf("putting files back into their entries: %w", err)
	}

	for _, file := range returned {
		if entry, isSingle := singleOf(file.Path, choices); isSingle {
			if _, err := nameSingle(ctx, queries, file, library, entry); err != nil {
				return err
			}
		}
	}

	return nil
}

// leaveOut marks those of the files at paths as left out that are not yet.
func leaveOut(
	ctx context.Context,
	queries *dbq.Queries,
	library uuid.UUID,
	paths []string,
	files map[string]*dbq.ListFilesForReadingRow,
) error {
	var out []uuid.UUID

	for _, path := range paths {
		if file := files[path]; file.EntryID == nil && !file.LeftOut {
			out = append(out, file.ID)
		}
	}

	if len(out) == 0 {
		return nil
	}

	if err := queries.LeaveOutFiles(ctx, dbq.LeaveOutFilesParams{LibraryID: library, Ids: out}); err != nil {
		return fmt.Errorf("leaving files out: %w", err)
	}

	return nil
}

// fileEntry gives the files of entry that have none the stored entry of the others, or a new one. A file that has an
// entry keeps it, and a stored entry stays as it is: it can hold files of other places in the layout, too.
func fileEntry(
	ctx context.Context,
	queries *dbq.Queries,
	library dbq.Library,
	entry layout.Entry,
	files map[string]*dbq.ListFilesForReadingRow,
	moved map[uuid.UUID]bool,
) error {
	entryID, unfiled := filed(entry.Files, files, moved)
	if len(unfiled) == 0 {
		return nil
	}

	if entryID == nil {
		// Its first file is its only one, if it is of a kind that a file names.
		first := files[entry.Files[0]]
		named, guessed := namedByFile(entry, first.Title, first.Person)

		var err error
		if entryID, err = createEntry(ctx, queries, library.OwnerID, named, guessed); err != nil {
			return err
		}
	}

	return setEntry(ctx, queries, library.ID, *entryID, unfiled)
}

// filed returns the stored entry that one of the files at paths belongs to, the missing ones included, or nil if none
// does, and those of them that are to be filed: they belong to no entry, and are there or in moved.
func filed(
	paths []string,
	files map[string]*dbq.ListFilesForReadingRow,
	moved map[uuid.UUID]bool,
) (*uuid.UUID, []uuid.UUID) {
	var (
		entryID *uuid.UUID
		unfiled []uuid.UUID
	)

	for _, path := range paths {
		switch file := files[path]; {
		case file.EntryID == nil && (isThere(*file) || moved[file.ID]):
			unfiled = append(unfiled, file.ID)
		case entryID == nil:
			entryID = file.EntryID
		}
	}

	return entryID, unfiled
}

// setEntry makes files of the library part of an entry.
func setEntry(ctx context.Context, queries *dbq.Queries, library, entry uuid.UUID, files []uuid.UUID) error {
	if len(files) == 0 {
		return nil
	}

	err := queries.SetEntryOfFilesForReading(ctx, dbq.SetEntryOfFilesForReadingParams{
		EntryID: entry, LibraryID: library, Ids: files,
	})
	if err != nil {
		return fmt.Errorf("filing the files of an entry: %w", err)
	}

	return nil
}

// createEntry stores entry, of whose title and person some are guessed or none, for owner and returns its ID.
func createEntry(
	ctx context.Context,
	queries *dbq.Queries,
	owner *uuid.UUID,
	entry layout.Entry,
	guessed bool,
) (*uuid.UUID, error) {
	id := uuid.NewV7()

	err := queries.CreateEntry(ctx, dbq.CreateEntryParams{
		ID: id, OwnerID: owner, Kind: string(entry.Kind), Title: entry.Title, Person: entry.Person, Guessed: guessed,
	})
	if err != nil {
		return nil, fmt.Errorf("storing an entry: %w", err)
	}

	return &id, nil
}

// namedByFile returns entry with the title and the person that its file says, each by itself, and else those that it
// has. They count as guessed unless the file says all that is shown. An entry of a kind that is not named by its file
// is returned as it is.
func namedByFile(entry layout.Entry, title, person string) (layout.Entry, bool) {
	if slices.Contains([]layout.Kind{layout.Book, layout.Course, layout.Video, layout.Document}, entry.Kind) {
		return entry, true
	}

	entry.Title, entry.Person = cmp.Or(title, entry.Title), cmp.Or(person, entry.Person)

	return entry, entry.Title != title || entry.Person != person
}

// refile files the files anew that the decision about path is or was about, when the decisions of the library changed
// from before to after. Before the first decision about a file its entry is kept for it. Any other entry that is left
// without files is deleted; it returns [ErrCorrectionsLost] at the end, with all of it done, when one had corrections.
// Files that a nearer decision is about stay as they are.
func refile(
	ctx context.Context,
	queries *dbq.Queries,
	library dbq.Library,
	rows []dbq.ListFilesForReadingRow,
	path string,
	before, after decisions,
) error {
	old, now := choicesOf(before), choicesOf(after)
	moved := make(map[uuid.UUID]bool) // The files that had an entry.

	var undecided, unfiled, left []uuid.UUID

	for i := range rows {
		file := &rows[i]

		decidedBy := layout.DecidedBy(file.Path, old)
		if decidedBy != path && layout.DecidedBy(file.Path, now) != path {
			continue
		}

		if file.EntryID != nil {
			if decidedBy == "" {
				undecided = append(undecided, file.ID)
			}

			stays, err := staysSingle(ctx, queries, file, library.ID, old, now)
			if err != nil {
				return err
			}

			if stays {
				continue
			}

			moved[file.ID], left = true, append(left, *file.EntryID)
		}

		unfiled = append(unfiled, file.ID)
		file.EntryID, file.LeftOut = nil, false
	}

	if err := takeOut(ctx, queries, library.ID, undecided, unfiled); err != nil {
		return err
	}

	if err := fileRows(ctx, queries, library, rows, after, moved); err != nil {
		return err
	}

	return deleteLeftEmpty(ctx, queries, left)
}

// takeOut keeps for the files undecided of a library which entry they have, and takes the files unfiled out of theirs.
func takeOut(ctx context.Context, queries *dbq.Queries, library uuid.UUID, undecided, unfiled []uuid.UUID) error {
	err := queries.RememberEntryOfFiles(ctx, dbq.RememberEntryOfFilesParams{LibraryID: library, Ids: undecided})
	if err != nil {
		return fmt.Errorf("keeping the entries of files: %w", err)
	}

	err = queries.UnfileFiles(ctx, dbq.UnfileFilesParams{LibraryID: library, Ids: unfiled})
	if err != nil {
		return fmt.Errorf("taking files out of their entries: %w", err)
	}

	return nil
}

// deleteLeftEmpty deletes those of entries that have no file any more and to which none can go back. It returns
// [ErrCorrectionsLost] when the user had corrected something on one of them or noted a paper copy.
func deleteLeftEmpty(ctx context.Context, queries *dbq.Queries, entries []uuid.UUID) error {
	if err := queries.LockEntries(ctx, entries); err != nil {
		return fmt.Errorf("locking the entries that files left: %w", err)
	}

	corrected, err := queries.DeleteEntriesLeftEmpty(ctx, entries)
	if err != nil {
		return fmt.Errorf("deleting the entries that are left empty: %w", err)
	}

	if slices.Contains(corrected, true) {
		return ErrCorrectionsLost
	}

	return nil
}

// staysSingle tells whether file keeps its entry when the choices change from before to after: it is an entry by itself
// with both, and no other file has come to it. What was read is then said anew, as the name can depend on the choice,
// and the corrections stay. A file that goes back to the entry that is kept for it does not stay.
func staysSingle(
	ctx context.Context,
	queries *dbq.Queries,
	file *dbq.ListFilesForReadingRow,
	library uuid.UUID,
	before, after map[string]layout.Choice,
) (bool, error) {
	old, wasSingle := singleOf(file.Path, before)
	entry, isSingle := singleOf(file.Path, after)

	goesBack := file.FormerEntryID != nil && layout.DecidedBy(file.Path, after) == ""
	if !wasSingle || !isSingle || goesBack {
		return false, nil
	}

	if old.Kind == entry.Kind && old.Title == entry.Title && old.Person == entry.Person {
		return true, nil
	}

	return nameSingle(ctx, queries, file, library, entry)
}

// nameSingle says anew what was read of the entry that file is by itself, which the layout or a decision has as entry.
// It returns false, and changes nothing, when the stored entry has another file, too, or was made by hand.
func nameSingle(
	ctx context.Context,
	queries *dbq.Queries,
	file *dbq.ListFilesForReadingRow,
	library uuid.UUID,
	entry layout.Entry,
) (bool, error) {
	named, guessed := namedByFile(entry, file.Title, file.Person)

	kept, err := queries.RefileSingleEntry(ctx, dbq.RefileSingleEntryParams{
		FileID: file.ID, LibraryID: library,
		Kind: string(named.Kind), Title: named.Title, Person: named.Person, Guessed: guessed,
	})
	if err != nil {
		return false, fmt.Errorf("naming the entry of a file anew: %w", err)
	}

	return kept > 0, nil
}

// singleOf returns the entry that the file at path is by itself, if it is one.
func singleOf(path string, choices map[string]layout.Choice) (layout.Entry, bool) {
	entries := layout.File([]string{path}, choices).Entries
	if len(entries) == 0 || entries[0].Key != path {
		return layout.Entry{}, false
	}

	return entries[0], true
}
