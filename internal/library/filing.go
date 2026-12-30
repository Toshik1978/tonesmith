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
// does it for new files, a decision for those that it is about, and a change of who sees a library for all of them. The
// caller has locked the row of the library.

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

	if err := settle(ctx, queries, library.ID, rows, made, nil); err != nil {
		return 0, err
	}

	return present, fileRows(ctx, queries, library, rows, made, nil)
}

// fileAnew files the files of a library as if it had just been read for the owner that row has now. Its entries go,
// with their corrections and what was decided; one that also has files of another library, or was made by hand, stays
// with its owner without the files of this one. The missing files are forgotten: whoever sees the library now is not to
// learn the names of what was removed before.
func fileAnew(ctx context.Context, queries *dbq.Queries, library dbq.Library) error {
	if err := queries.DeleteEntriesOnlyInLibrary(ctx, library.ID); err != nil {
		return fmt.Errorf("deleting the entries: %w", err)
	}

	if err := queries.DeletePlacementsOfLibrary(ctx, library.ID); err != nil {
		return fmt.Errorf("deleting the decisions: %w", err)
	}

	// The entries are deleted by now, as their files tell which ones are of the library.
	if err := queries.DeleteMissingFilesOfLibrary(ctx, library.ID); err != nil {
		return fmt.Errorf("forgetting the missing files: %w", err)
	}

	if err := queries.ForgetFilingOfLibrary(ctx, library.ID); err != nil {
		return fmt.Errorf("taking the files out of their entries: %w", err)
	}

	rows, err := queries.ListFilesForReading(ctx, library.ID)
	if err != nil {
		return fmt.Errorf("listing the files: %w", err)
	}

	return fileRows(ctx, queries, library, rows, nil, nil)
}

// fileRows gives each of the files rows of a library that has no entry the one that the decisions or the layout have
// for it, or marks it as left out. A missing file is only filed when it is one of moved.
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

	entries, err := entriesOf(ctx, queries, library.ID)
	if err != nil {
		return err
	}

	files, filing := byPath(rows), layout.File(paths, choicesOf(made))
	homes := ownFolders(filing.Entries, files, entries)

	for _, entry := range filing.Entries {
		if err := fileEntry(ctx, queries, library, entry, files, homes, moved); err != nil {
			return err
		}
	}

	for path, placed := range filing.Placed {
		unfiled := unfiledOf(placed, files, moved)
		if err := setEntry(ctx, queries, library.ID, *made[path].EntryID, unfiled); err != nil {
			return err
		}
	}

	return leaveOut(ctx, queries, library.ID, filing.LeftOut, files)
}

// settle makes the files rows of a library that are there agree with what is decided now, whatever led to where they
// are: a decision, or they themselves, can have moved, also while they were missing. A file that is left out without a
// decision is to be filed. One that a decision puts elsewhere leaves its entry, which is kept for it unless one is
// already, to be filed by the decision; and so do those of entering for which that is true, while for the others of
// them the entry is only kept. Without a decision a file goes back to the entry that is kept for it.
//
// Nobody is asked here, so an entry with corrections or a paper copy that would be deleted without files is not left
// empty: its files remember it in place of an earlier one. Without a decision they so stay in it.
func settle(
	ctx context.Context,
	queries *dbq.Queries,
	library uuid.UUID,
	rows []dbq.ListFilesForReadingRow,
	made decisions,
	entering map[uuid.UUID]bool,
) error {
	entries, err := entriesOf(ctx, queries, library)
	if err != nil {
		return err
	}

	var change refiling

	choices, leaving := choicesOf(made), make(map[uuid.UUID][]*dbq.ListFilesForReadingRow)

	for i := range rows {
		file := &rows[i]
		if !isThere(*file) {
			continue
		}

		had := file.EntryID
		mustLeave, enters := entering[file.ID]
		leaves := mustLeave || isElsewhere(file, made[layout.DecidedBy(file.Path, choices)])

		if change.add(file, enters, leaves, goesBack(file, choices)) && had != nil {
			leaving[*had] = append(leaving[*had], file)
		}
	}

	change.keep(leaving, entries)

	return change.store(ctx, queries, library, choices)
}

// isElsewhere reports whether file is not where the decision about it, or that there is none, puts it: left out, or in
// the entry that it names. Which entry a file has by itself, a decision does not tell.
func isElsewhere(file *dbq.ListFilesForReadingRow, decision dbq.ListPlacementsForReadingRow) bool {
	isOut := decision.Choice == string(layout.LeftOut)
	if file.EntryID == nil {
		return file.LeftOut && !isOut
	}

	return isOut || decision.EntryID != nil && *decision.EntryID != *file.EntryID
}

// refiling is what becomes of files that are to be filed anew.
type refiling struct {
	// remembering are the files for which the entry is kept that they have, and unfiled those that leave theirs.
	remembering, unfiled []uuid.UUID
	// returned go back to the entry that is kept for them.
	returned []*dbq.ListFilesForReadingRow
}

// add notes what becomes of file: whether it comes to a decision, leaves where it is, or goes back to the entry that is
// kept for it. It reports whether it does one of the last two.
func (r *refiling) add(file *dbq.ListFilesForReadingRow, enters, leaves, isBack bool) bool {
	if isBack {
		r.returned = append(r.returned, file)

		return true
	}

	if (enters || leaves) && file.EntryID != nil && file.FormerEntryID == nil {
		r.remembering = append(r.remembering, file.ID)
		file.FormerEntryID = file.EntryID
	}

	if leaves {
		r.unfiled = append(r.unfiled, file.ID)
		file.EntryID, file.LeftOut = nil, false
	}

	return leaves
}

// keep lets the files that leave an entry with corrections or a paper copy remember it, when it would be deleted as it
// has none left. leaving has the files by the entries that they leave.
func (r *refiling) keep(
	leaving map[uuid.UUID][]*dbq.ListFilesForReadingRow, entries map[uuid.UUID]dbq.ListEntriesForReadingRow,
) {
	for id, files := range leaving {
		entry := entries[id]
		if !entry.Own || entry.NeedsNoFile || int(entry.Files) != len(files) {
			continue
		}

		for _, file := range files {
			r.remembering = append(r.remembering, file.ID)
			file.FormerEntryID = &id
		}
	}
}

// store takes the files of a library out of their entries and puts back those that go back, when these choices count.
func (r *refiling) store(
	ctx context.Context, queries *dbq.Queries, library uuid.UUID, choices map[string]layout.Choice,
) error {
	err := queries.RememberEntryOfFiles(ctx, dbq.RememberEntryOfFilesParams{LibraryID: library, Ids: r.remembering})
	if err != nil {
		return fmt.Errorf("keeping the entries of files: %w", err)
	}

	err = queries.UnfileFiles(ctx, dbq.UnfileFilesParams{LibraryID: library, Ids: r.unfiled})
	if err != nil {
		return fmt.Errorf("taking files out of their entries: %w", err)
	}

	return returnToEntries(ctx, queries, library, r.returned, choices)
}

// returnToEntries puts files, about which no choice is any more, back into the entries that are kept for them. For an
// entry that is one file, what was read is said anew: it may have been changed meanwhile. A book or course does not
// become the track that its last file is by itself.
func returnToEntries(
	ctx context.Context,
	queries *dbq.Queries,
	library uuid.UUID,
	files []*dbq.ListFilesForReadingRow,
	choices map[string]layout.Choice,
) error {
	if len(files) == 0 {
		return nil
	}

	entries, err := entriesOf(ctx, queries, library)
	if err != nil {
		return err
	}

	ids := make([]uuid.UUID, len(files))
	for i, file := range files {
		ids[i] = file.ID
		file.EntryID, file.LeftOut, file.FormerEntryID = file.FormerEntryID, false, nil
	}

	err = queries.ReturnFilesToEntry(ctx, dbq.ReturnFilesToEntryParams{LibraryID: library, Ids: ids})
	if err != nil {
		return fmt.Errorf("putting files back into their entries: %w", err)
	}

	for _, file := range files {
		entry, isSingle := singleOf(file.Path, choices)
		if !isSingle || isNew(entries[*file.EntryID].Kind) && !isNew(string(entry.Kind)) {
			continue
		}

		if _, err := nameSingle(ctx, queries, file, library, entry); err != nil {
			return err
		}
	}

	return nil
}

// goesBack reports whether file goes back to the entry that is kept for it, as no choice is about it any more.
func goesBack(file *dbq.ListFilesForReadingRow, choices map[string]layout.Choice) bool {
	return file.FormerEntryID != nil && layout.DecidedBy(file.Path, choices) == ""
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
	homes bookHomes,
	moved map[uuid.UUID]bool,
) error {
	unfiled := unfiledOf(entry.Files, files, moved)
	if len(unfiled) == 0 {
		return nil
	}

	held := make([]*dbq.ListFilesForReadingRow, len(entry.Files))
	for i, path := range entry.Files {
		held[i] = files[path]
	}

	entryID := homes.of(entry, held)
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

// unfiledOf returns those of the files at paths that are to be filed: they belong to no entry, and are there or in
// moved.
func unfiledOf(
	paths []string,
	files map[string]*dbq.ListFilesForReadingRow,
	moved map[uuid.UUID]bool,
) []uuid.UUID {
	var unfiled []uuid.UUID

	for _, path := range paths {
		if file := files[path]; file.EntryID == nil && (isThere(*file) || moved[file.ID]) {
			unfiled = append(unfiled, file.ID)
		}
	}

	return unfiled
}

// bookHomes are the entries of the files of a library, with the folders that some of them were made of.
type bookHomes struct {
	entries map[uuid.UUID]dbq.ListEntriesForReadingRow
	// folders are the books and courses of the layout, by their keys, that have the names of a stored one and files of
	// it.
	folders map[uuid.UUID][]string
}

// ownFolders returns the entries with those of the books and courses found that they were made of: they have the same
// names, and one of files that is there belongs to both.
func ownFolders(
	found []layout.Entry,
	files map[string]*dbq.ListFilesForReadingRow,
	entries map[uuid.UUID]dbq.ListEntriesForReadingRow,
) bookHomes {
	folders := make(map[uuid.UUID][]string)

	for _, entry := range found {
		for _, path := range entry.Files {
			file := files[path]
			if file.EntryID != nil && isThere(*file) && isMadeOf(entries[*file.EntryID], entry) &&
				!slices.Contains(folders[*file.EntryID], entry.Key) {
				folders[*file.EntryID] = append(folders[*file.EntryID], entry.Key)
			}
		}
	}

	return bookHomes{entries: entries, folders: folders}
}

// isMadeOf reports whether stored is a book or course with the names that the layout gives to entry, another one.
func isMadeOf(stored dbq.ListEntriesForReadingRow, entry layout.Entry) bool {
	return isNew(stored.Kind) && isNew(string(entry.Kind)) &&
		stored.Title == entry.Title && stored.Person == entry.Person
}

// of returns the stored entry of the book or course that the layout has as entry, or nil if there is none: that of one
// of its files. Files that moved here can have brought entries of their own. So a tab or track is not taken, nor a book
// that still has a folder of its own elsewhere. Of several the one that has the name of this folder comes first, and
// then one with a file that is there.
func (h bookHomes) of(entry layout.Entry, files []*dbq.ListFilesForReadingRow) *uuid.UUID {
	var home *uuid.UUID

	best := -1

	for _, file := range files {
		if file.EntryID == nil || !isNew(h.entries[*file.EntryID].Kind) {
			continue
		}

		own := h.folders[*file.EntryID]
		if len(own) > 0 && !slices.Contains(own, entry.Key) {
			continue
		}

		rank := 0
		if isMadeOf(h.entries[*file.EntryID], entry) {
			rank += 2
		}

		if isThere(*file) {
			rank++
		}

		if rank > best {
			home, best = file.EntryID, rank
		}
	}

	return home
}

// entriesOf returns the entries that files of a library have or can go back to.
func entriesOf(
	ctx context.Context, queries *dbq.Queries, library uuid.UUID,
) (map[uuid.UUID]dbq.ListEntriesForReadingRow, error) {
	rows, err := queries.ListEntriesForReading(ctx, library)
	if err != nil {
		return nil, fmt.Errorf("listing the entries of the files: %w", err)
	}

	entries := make(map[uuid.UUID]dbq.ListEntriesForReadingRow, len(rows))
	for _, row := range rows {
		entries[row.ID] = row
	}

	return entries, nil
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

	var (
		change refiling
		left   []uuid.UUID
	)

	for _, file := range decidedAt(path, rows, old, now) {
		if file.EntryID != nil {
			stays, err := staysSingle(ctx, queries, file, library.ID, old, now)
			if err != nil {
				return err
			}

			if layout.DecidedBy(file.Path, old) == "" {
				change.remembering = append(change.remembering, file.ID)
			}

			if stays {
				continue
			}

			moved[file.ID], left = true, append(left, *file.EntryID)
		}

		if goesBack(file, now) {
			change.returned = append(change.returned, file)

			continue
		}

		change.unfiled = append(change.unfiled, file.ID)
		file.EntryID, file.LeftOut = nil, false
	}

	if err := change.store(ctx, queries, library.ID, now); err != nil {
		return err
	}

	if err := fileRows(ctx, queries, library, rows, after, moved); err != nil {
		return err
	}

	return deleteLeftEmpty(ctx, queries, left)
}

// decidedAt returns those of the files rows that the decision about path is about, with the choices of before or of
// now.
func decidedAt(
	path string, rows []dbq.ListFilesForReadingRow, before, now map[string]layout.Choice,
) []*dbq.ListFilesForReadingRow {
	var files []*dbq.ListFilesForReadingRow

	for i := range rows {
		if layout.DecidedBy(rows[i].Path, before) == path || layout.DecidedBy(rows[i].Path, now) == path {
			files = append(files, &rows[i])
		}
	}

	return files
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

	if !wasSingle || !isSingle || goesBack(file, after) {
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
