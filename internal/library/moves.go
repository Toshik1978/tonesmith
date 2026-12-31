package library

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/library/scan"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// The functions in this file follow files and folders that were renamed or moved within a library. The caller has
// locked the row of the library.

// matched returns the paths of the files that were renamed or moved, by their paths of before. What is at a path with
// another content than before is a new file there, and the one of before is gone, as two files can exchange names.
func matched(rows []dbq.ListFilesForReadingRow, found *changes) map[string]string {
	stored := make(map[string][]byte, len(found.stored))
	for _, file := range found.stored {
		stored[file.Path] = file.identity
	}

	isGone := make(map[uuid.UUID]bool, len(found.gone))
	for _, id := range found.gone {
		isGone[id] = true
	}

	var gone []scan.Identified

	for i := range rows {
		identity, isStored := stored[rows[i].Path]
		if isStored && bytes.Equal(identity, rows[i].Identity) {
			delete(stored, rows[i].Path) // Only its time has changed, or it is there again.
		} else if isStored || isGone[rows[i].ID] {
			gone = append(gone, scan.Identified{Path: rows[i].Path, Identity: rows[i].Identity})
		}
	}

	appeared := make([]scan.Identified, 0, len(stored))
	for path, identity := range stored {
		appeared = append(appeared, scan.Identified{Path: path, Identity: identity})
	}

	return scan.Match(gone, appeared)
}

// moveFiles stores the new paths of the files that moved has, among rows. A file whose path one of them has now, and
// that is found nowhere else, is forgotten with what was decided about it.
func moveFiles(
	ctx context.Context,
	queries *dbq.Queries,
	library uuid.UUID,
	rows []dbq.ListFilesForReadingRow,
	found *changes,
	moved map[string]string,
) error {
	if len(moved) == 0 {
		return nil
	}

	known, moves := byPath(rows), dbq.MoveFilesForReadingParams{LibraryID: library}
	at := make(map[string]identified, len(found.stored))

	for _, file := range found.stored {
		at[file.Path] = file
	}

	var (
		replaced      []uuid.UUID
		replacedPaths []string
	)

	for from, to := range moved {
		moves.Ids, moves.Paths = append(moves.Ids, known[from].ID), append(moves.Paths, to)
		moves.Sizes, moves.Modified = append(moves.Sizes, at[to].Size), append(moves.Modified, at[to].ModTime)
		moves.Kinds = append(moves.Kinds, string(layout.KindOf(to)))
		// The ending tells which reader reads it.
		moves.Waits = append(
			moves.Waits,
			!strings.EqualFold(filepath.Ext(from), filepath.Ext(to)) && facts.HasReader(to),
		)

		if _, movesToo := moved[to]; known[to] != nil && !movesToo {
			replaced, replacedPaths = append(replaced, known[to].ID), append(replacedPaths, to)
		}
	}

	if err := forgetFiles(ctx, queries, library, replaced, replacedPaths); err != nil {
		return err
	}

	err := queries.ReleasePathsOfFiles(ctx, dbq.ReleasePathsOfFilesParams{LibraryID: library, Ids: moves.Ids})
	if err != nil {
		return fmt.Errorf("releasing the paths of renamed files: %w", err)
	}

	if err := queries.MoveFilesForReading(ctx, moves); err != nil {
		return fmt.Errorf("storing the paths of renamed files: %w", err)
	}

	return nil
}

// forgetFiles deletes what is known of files of a library, whose paths are given, too, and what was decided about them.
func forgetFiles(ctx context.Context, queries *dbq.Queries, library uuid.UUID, ids []uuid.UUID, paths []string) error {
	if len(ids) == 0 {
		return nil
	}

	err := queries.DeleteFilesForReading(ctx, dbq.DeleteFilesForReadingParams{LibraryID: library, Ids: ids})
	if err != nil {
		return fmt.Errorf("deleting files whose names others have: %w", err)
	}

	err = queries.DeletePlacementsForReading(ctx, dbq.DeletePlacementsForReadingParams{
		LibraryID: library, Paths: paths,
	})
	if err != nil {
		return fmt.Errorf("deleting the decisions about these files: %w", err)
	}

	return nil
}

// moves are the files of a library that were renamed or moved, with what is needed to file them.
type moves struct {
	queries *dbq.Queries
	library uuid.UUID
	// rows are all files of the library as they are stored now, and files those of them that moved.
	rows  []dbq.ListFilesForReadingRow
	files []movedFile
	// before and after are what was decided, by the paths of before and of now, and placed has the new paths of the
	// decisions that moved.
	before, after map[string]layout.Choice
	placed        map[string]string
	// entries are those that the files have or can go back to.
	entries map[uuid.UUID]dbq.ListEntriesForReadingRow
}

// movedFile is a file that was renamed or moved, with its path of before.
type movedFile struct {
	*dbq.ListFilesForReadingRow

	from string
}

// followMoves takes the decisions about folders and files of the library along with those that were renamed, and gives
// the files that moved the entries that they have now, as far as these are stored. old are the files of before, and
// moved has the new paths by the old ones.
func followMoves(
	ctx context.Context,
	queries *dbq.Queries,
	library dbq.Library,
	old []dbq.ListFilesForReadingRow,
	moved map[string]string,
) error {
	if len(moved) == 0 {
		return nil
	}

	rows, made, err := filesAndDecisions(ctx, queries, library.ID)
	if err != nil {
		return err
	}

	entries, err := entriesOf(ctx, queries, library.ID)
	if err != nil {
		return err
	}

	m := moves{
		queries: queries, library: library.ID, rows: rows, before: choicesOf(made), entries: entries,
		placed: followed(made, old, rows, moved),
	}
	m.after = m.before

	if len(m.placed) > 0 {
		m.after = make(map[string]layout.Choice, len(made))
		for path, choice := range m.before {
			m.after[cmp.Or(m.placed[path], path)] = choice
		}

		if err := m.movePlacements(ctx, made, byPath(old)); err != nil {
			return err
		}
	}

	files := byPath(rows)
	for from, to := range moved {
		m.files = append(m.files, movedFile{files[to], from})
	}

	slices.SortFunc(m.files, func(a, b movedFile) int { return cmp.Compare(a.Path, b.Path) })

	if err := m.settle(ctx, made); err != nil {
		return err
	}

	if err := m.joinBooks(ctx); err != nil {
		return err
	}

	return m.renameBooks(ctx)
}

// followed returns the new paths of the decisions made that go along with their folders and files, by the old paths. A
// decision does not take the place of another one that stays.
func followed(made decisions, old, rows []dbq.ListFilesForReadingRow, moved map[string]string) map[string]string {
	placed := make(map[string]string)

	for path := range made {
		if to := newPathOf(path, old, rows, moved); to != "" {
			placed[path] = to
		}
	}

	for isDone := false; !isDone; {
		isDone = true

		for path, to := range placed {
			if _, isTaken := made[to]; isTaken && placed[to] == "" {
				delete(placed, path)

				isDone = false
			}
		}
	}

	return placed
}

// newPathOf returns the path that the file or folder at path has now, or nothing when it is still there or was not
// renamed as a whole. A folder was renamed when no file is there any more, and all of its files that were found again
// are in one other folder, at the same paths below it. That folder is a new one: with a file in it that was known
// before, the files were put to others, and a decision about them says nothing about these.
func newPathOf(path string, old, rows []dbq.ListFilesForReadingRow, moved map[string]string) string {
	if to, isFile := moved[path]; isFile {
		return to
	}

	folder := newFolderOf(path, old, moved)
	if folder == "" {
		return ""
	}

	own := make(map[uuid.UUID]bool, len(old)) // Whether a file that was known before was below path.
	for i := range old {
		own[old[i].ID] = within(old[i].Path, path)
	}

	for i := range rows {
		wasBelow, wasKnown := own[rows[i].ID]
		if isThere(rows[i]) &&
			(within(rows[i].Path, path) || within(rows[i].Path, folder) && wasKnown && !wasBelow) {
			return ""
		}
	}

	return folder
}

// newFolderOf returns the one folder that the files from below path are in now, at the same paths below it, or nothing.
// Files that were not found again say nothing.
func newFolderOf(path string, old []dbq.ListFilesForReadingRow, moved map[string]string) string {
	folder := ""

	for i := range old {
		to, isMoved := moved[old[i].Path]
		if !isMoved || !within(old[i].Path, path) {
			continue
		}

		now, isSame := strings.CutSuffix(to, strings.TrimPrefix(old[i].Path, path))
		if !isSame || folder != "" && now != folder {
			return ""
		}

		folder = now
	}

	return folder
}

// movePlacements stores the new paths of the decisions made that moved. A book or course that was named after its
// folder or file, one of those of before, is named anew.
func (m *moves) movePlacements(
	ctx context.Context, made decisions, before map[string]*dbq.ListFilesForReadingRow,
) error {
	paths := slices.Sorted(maps.Keys(m.placed))
	now := make([]string, len(paths))

	for i, path := range paths {
		now[i] = m.placed[path]

		if made[path].Choice != string(layout.New) {
			continue
		}

		id, isFile := *made[path].EntryID, before[path] != nil
		kind := layout.Kind(m.entries[id].Kind)

		if kind == "" { // It has no file, so there is nothing to see.
			continue
		}

		if err := m.rename(ctx, id, layout.Named(kind, path, isFile), layout.Named(kind, now[i], isFile)); err != nil {
			return err
		}
	}

	err := m.queries.ReleasePathsOfPlacements(ctx, dbq.ReleasePathsOfPlacementsParams{
		LibraryID: m.library, Paths: paths,
	})
	if err != nil {
		return fmt.Errorf("releasing the paths of decisions: %w", err)
	}

	err = m.queries.MovePlacementsForReading(ctx, dbq.MovePlacementsForReadingParams{
		LibraryID: m.library, OldPaths: paths, NewPaths: now,
	})
	if err != nil {
		return fmt.Errorf("storing the paths of decisions: %w", err)
	}

	return nil
}

// rename gives the entry id the kind and the place of the entry now, if it was made of the entry before.
func (m *moves) rename(ctx context.Context, id uuid.UUID, before, now layout.Entry) error {
	if !isMadeOf(m.entries[id], before) {
		return nil
	}

	err := m.queries.RenameEntryForReading(ctx, dbq.RenameEntryForReadingParams{
		ID: id, Kind: string(now.Kind), PlaceTitle: now.Title, PlacePerson: now.Person,
		PlaceLibraryID: m.library,
	})
	if err != nil {
		return fmt.Errorf("storing the renamed folder of an entry: %w", err)
	}

	return nil
}

// settle gives the files that moved the entries that the decisions before, by the paths that these have now, leave
// them.
func (m *moves) settle(ctx context.Context, before decisions) error {
	entering, err := m.placeSingles(ctx)
	if err != nil {
		return err
	}

	now := make(decisions, len(before))
	for path, decision := range before {
		now[cmp.Or(m.placed[path], path)] = decision
	}

	return settle(ctx, m.queries, m.library, m.rows, now, entering)
}

// placeSingles gives the entries that are one file that moved its new place, when that still stands for itself. It
// returns the files that came to a decision that lets each stand for itself, also as one of a song, and whether they
// have to leave their entries for that. What other decisions make of a file can be told at any time, but these name no
// entry.
func (m *moves) placeSingles(ctx context.Context) (map[uuid.UUID]bool, error) {
	entering := make(map[uuid.UUID]bool)

	for _, file := range m.files {
		stays, err := m.staysSingle(ctx, file)
		if err != nil {
			return nil, err
		}

		old, now := layout.DecidedBy(file.from, m.before), layout.DecidedBy(file.Path, m.after)
		if m.after[now].StandsAlone() && now != cmp.Or(m.placed[old], old) {
			entering[file.ID] = !stays
		}
	}

	return entering, nil
}

// staysSingle tells whether file was and is an entry by itself, and gives that its new place.
func (m *moves) staysSingle(ctx context.Context, file movedFile) (bool, error) {
	_, wasSingle := singleOf(file.from, m.before)
	entry, isSingle := singleOf(file.Path, m.after)

	if file.EntryID == nil || !wasSingle || !isSingle {
		return false, nil
	}

	return placeSingle(ctx, m.queries, file.ListFilesForReadingRow, m.library, entry)
}

// joinBooks makes files part of the book or course into whose folder they moved, when other files have it already
// and no decision is or was about them. An entry gives way only with all of its files, and only if there is nothing
// more to it.
func (m *moves) joinBooks(ctx context.Context) error {
	leaving, order := make(map[uuid.UUID][]movedFile), []uuid.UUID{}

	for _, file := range m.files {
		if file.EntryID == nil || layout.DecidedBy(file.from, m.before) != "" ||
			layout.DecidedBy(file.Path, m.after) != "" {
			continue
		}

		if leaving[*file.EntryID] == nil {
			order = append(order, *file.EntryID)
		}

		leaving[*file.EntryID] = append(leaving[*file.EntryID], file)
	}

	folders, books := m.byFolder(m.after)
	homes := m.homes(m.after)

	for _, id := range order {
		if m.entries[id].Own || int(m.entries[id].Files) != len(leaving[id]) {
			continue
		}

		if err := m.join(ctx, id, leaving[id], folders, books, homes); err != nil {
			return err
		}
	}

	return nil
}

// join gives files, which are all that the entry id has, to the books or courses in whose folders they are, if each of
// them is in one that has other files. folders and books are those of [moves.byFolder].
func (m *moves) join(
	ctx context.Context,
	id uuid.UUID,
	files []movedFile,
	folders map[string][]*dbq.ListFilesForReadingRow,
	books map[string]layout.Entry,
	homes bookHomes,
) error {
	joined := make([]uuid.UUID, len(files))

	for i, file := range files {
		book := books[file.Path]
		others := slices.DeleteFunc(slices.Clone(folders[book.Key]), func(other *dbq.ListFilesForReadingRow) bool {
			return other.EntryID == nil || *other.EntryID == id
		})

		home := homes.of(book, others)
		if home == nil {
			return nil
		}

		joined[i] = *home
	}

	for i, file := range files {
		if err := setEntry(ctx, m.queries, m.library, joined[i], []uuid.UUID{file.ID}); err != nil {
			return err
		}

		file.EntryID = &joined[i]
		home := m.entries[joined[i]]
		home.Files++
		m.entries[joined[i]] = home
	}

	return nil
}

// homes returns the entries with the folders that they were made of, when these choices count.
func (m *moves) homes(choices map[string]layout.Choice) bookHomes {
	paths := make([]string, len(m.rows))
	for i := range m.rows {
		paths[i] = m.rows[i].Path
	}

	return ownFolders(layout.File(paths, choices).Entries, byPath(m.rows), m.entries)
}

// byFolder returns the files that are there by the folders of the books and courses that they are in when these choices
// count, and the book or course of each of them by its path.
func (m *moves) byFolder(
	choices map[string]layout.Choice,
) (map[string][]*dbq.ListFilesForReadingRow, map[string]layout.Entry) {
	paths, files := make([]string, 0, len(m.rows)), byPath(m.rows)

	for i := range m.rows {
		if isThere(m.rows[i]) {
			paths = append(paths, m.rows[i].Path)
		}
	}

	folders := make(map[string][]*dbq.ListFilesForReadingRow)
	books := booksAt(paths, choices)

	for _, path := range paths {
		if book, isIn := books[path]; isIn {
			folders[book.Key] = append(folders[book.Key], files[path])
		}
	}

	return folders, books
}

// booksAt returns the book or course that the layout has for each of paths, without those that have none.
func booksAt(paths []string, choices map[string]layout.Choice) map[string]layout.Entry {
	books := make(map[string]layout.Entry)

	for _, entry := range layout.File(paths, choices).Entries {
		if isNew(string(entry.Kind)) {
			for _, path := range entry.Files {
				books[path] = entry
			}
		}
	}

	return books
}

// renameBooks names the books and courses anew whose folders were renamed, those included that are set aside: none
// of their files is in the old folder any more, those of them that moved to a folder of the layout are in one, and
// no other book has files there.
func (m *moves) renameBooks(ctx context.Context) error {
	folders, books := m.byFolder(nil)

	for from, now := range m.newFolders(books) {
		if len(now) != 1 || m.hasFileIn(folders[from.folder], from.entry) ||
			!m.isOnlyBookIn(folders[now[0].Key], from.entry) {
			continue
		}

		if err := m.rename(ctx, from.entry, from.made(), now[0]); err != nil {
			return err
		}
	}

	return nil
}

// oldFolder is the folder of a book or course that files left, with the names that the layout has for it.
type oldFolder struct {
	entry                       uuid.UUID
	folder, kind, title, person string
}

func (f oldFolder) made() layout.Entry {
	return layout.Entry{Kind: layout.Kind(f.kind), Title: f.title, Person: f.person}
}

// newFolders returns the folders in which the files that left the one of a book or course are now, among books,
// which are by path.
func (m *moves) newFolders(books map[string]layout.Entry) map[oldFolder][]layout.Entry {
	paths := make([]string, len(m.files))
	for i, file := range m.files {
		paths[i] = file.from
	}

	old, folders := booksAt(paths, nil), make(map[oldFolder][]layout.Entry)

	for _, file := range m.files {
		id := m.ownEntryOf(file.ListFilesForReadingRow)
		before, wasIn := old[file.from]
		now, isIn := books[file.Path]

		if id == nil || !wasIn || !isIn {
			continue
		}

		from := oldFolder{*id, before.Key, string(before.Kind), before.Title, before.Person}
		if !slices.ContainsFunc(folders[from], func(known layout.Entry) bool { return known.Key == now.Key }) {
			folders[from] = append(folders[from], now)
		}
	}

	return folders
}

// ownEntryOf returns the entry that file has without a decision: the one that is kept for it, or else the one that it
// has when no decision is about it.
func (m *moves) ownEntryOf(file *dbq.ListFilesForReadingRow) *uuid.UUID {
	if file.FormerEntryID != nil || layout.DecidedBy(file.Path, m.after) != "" {
		return file.FormerEntryID
	}

	return file.EntryID
}

// hasFileIn reports whether one of files belongs to the entry id without a decision.
func (m *moves) hasFileIn(files []*dbq.ListFilesForReadingRow, id uuid.UUID) bool {
	return slices.ContainsFunc(files, func(file *dbq.ListFilesForReadingRow) bool {
		own := m.ownEntryOf(file)

		return own != nil && *own == id
	})
}

// isOnlyBookIn reports whether none of files belongs to another book or course than the entry id without a decision.
func (m *moves) isOnlyBookIn(files []*dbq.ListFilesForReadingRow, id uuid.UUID) bool {
	return !slices.ContainsFunc(files, func(file *dbq.ListFilesForReadingRow) bool {
		own := m.ownEntryOf(file)

		return own != nil && *own != id && isNew(m.entries[*own].Kind)
	})
}
