package library

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/library/scan"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// The states of a library that a reading sets, besides ready.
const (
	stateReading     = "reading"
	stateUnreachable = "unreachable"
	stateFailed      = "failed"
)

// What became of the facts of a file that no longer waits.
const (
	factsRead       = "read"
	factsUnreadable = "unreadable"
)

// giveUpTimeout bounds the note about a reading that failed or was stopped. It is shorter than what a stop of the
// service leaves to its jobs.
const giveUpTimeout = 3 * time.Second

// ReadingsConfig holds what a [Readings] service needs.
type ReadingsConfig struct {
	// DB is the database the files and entries are stored in.
	DB *store.DB
	// Roots are the folders, as absolute paths, that the operator opened. A library that is no longer within them is
	// not read.
	Roots []string
	// Clock times the readings.
	Clock clock.Clock
	// Logger receives one entry about each reading, without names of files.
	Logger *slog.Logger
}

// Readings reads connected folders and files what it finds there. It writes nothing into them.
type Readings struct {
	db     *store.DB
	roots  []string
	clock  clock.Clock
	logger *slog.Logger
}

// NewReadings returns a Readings service built from cfg.
func NewReadings(cfg ReadingsConfig) *Readings {
	return &Readings{db: cfg.DB, roots: cfg.Roots, clock: cfg.Clock, logger: cfg.Logger}
}

// changes is how a folder differs from what is stored about it.
type changes struct {
	stored []identified // files that are new or have changed
	gone   []uuid.UUID
	back   []uuid.UUID // files that were missing and are there again as they were

	// created, changed and returned count files for the log, and skipped what could not be read.
	created, changed, returned, skipped int

	// factsRead and factsUnreadable count the files whose facts a reader read, and those that are damaged or locked.
	factsRead, factsUnreadable int
}

// identified is a file of a folder with its identity.
type identified struct {
	scan.File

	identity []byte
}

// add adds a file that the walk came to and that is stored as row, nil if it is not known.
func (c *changes) add(folder *scan.Folder, file scan.File, row *dbq.ListFilesForReadingRow) {
	wasMissing := row != nil && row.MissingSince != nil

	if row != nil && row.Size == file.Size && row.ModifiedAt.Equal(file.ModTime) {
		if wasMissing {
			c.back = append(c.back, row.ID)
			c.returned++
		}

		return
	}

	identity, err := folder.Identity(file.Path)
	if err != nil {
		c.skipped++ // without the error, which names the file

		return
	}

	c.stored = append(c.stored, identified{File: file, identity: identity})

	switch {
	case row == nil:
		c.created++
	case wasMissing:
		c.returned++
	default:
		c.changed++
	}
}

// Read reads the library id: it compares the folder with what is stored, and stores and files the difference in one
// transaction. Then it reads what new and changed files say about themselves, and stores that file by file. A reading
// that is stopped or fails before the transaction ends leaves everything as it was; after that, the next reading goes
// on with the files that still wait. At most one reading of a library may run at a time.
//
// A folder that cannot be reached is a result and no error: the library is then unreachable, which is logged when it
// becomes so. A library that is disconnected, also during the reading, is nothing to report. For any other failure the
// library is failed, and Read returns an error, which holds no name of a file; when ctx is cancelled, the state is put
// back.
func (r *Readings) Read(ctx context.Context, id uuid.UUID) error {
	started := r.clock.Now()

	row, err := dbq.New(r.db).GetLibraryOfAnyOwner(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("looking the library up: %w", err)
	}

	found, files, err := r.read(ctx, row)

	switch {
	case errors.Is(err, ErrLibraryNotFound):
		return nil
	case errors.Is(err, scan.ErrUnreachable):
		return r.unreachable(ctx, row)
	case err != nil:
		return fmt.Errorf("reading library %s: %w", id, errors.Join(err, r.giveUp(ctx, row)))
	}

	r.logger.InfoContext(ctx, "library read",
		slog.String("library_id", id.String()),
		slog.Int("files", files),
		slog.Int("new", found.created),
		slog.Int("changed", found.changed),
		slog.Int("missing", len(found.gone)),
		slog.Int("returned", found.returned),
		slog.Int("skipped", found.skipped),
		slog.Int("facts_read", found.factsRead),
		slog.Int("facts_unreadable", found.factsUnreadable),
		slog.Duration("duration", r.clock.Now().Sub(started)),
	)

	return nil
}

// openFolder opens the folder of a library, whose stored path is given, or returns [scan.ErrUnreachable] without the
// cause, which names the path.
//
// Links and roots change after a folder was connected. The path was stored with every link resolved, so one that now
// leads elsewhere is not the folder that was connected.
func openFolder(roots []string, stored string) (*scan.Folder, error) {
	if path, err := resolveInRoots(roots, stored); err != nil || path != stored {
		return nil, scan.ErrUnreachable
	}

	folder, err := scan.Open(stored)
	if err != nil {
		return nil, scan.ErrUnreachable
	}

	return folder, nil
}

// read does the steps of a reading and returns what was different and how many files are there now.
func (r *Readings) read(ctx context.Context, row dbq.Library) (changes, int, error) {
	folder, err := openFolder(r.roots, row.Path)
	if err != nil {
		return changes{}, 0, err
	}
	defer folder.Close()

	err = r.setState(ctx, row.ID, stateReading)
	if err != nil {
		return changes{}, 0, err
	}

	found, err := r.compare(ctx, folder, row.ID)
	if err != nil {
		return changes{}, 0, err
	}

	files, err := r.store(ctx, row.ID, found)
	if err != nil {
		return changes{}, 0, err
	}

	if err := r.readFacts(ctx, folder, row.ID, &found); err != nil {
		return changes{}, 0, err
	}

	return found, files, r.complete(ctx, row.ID, found.skipped)
}

// compare walks the folder of the library id and compares it with the files that are stored. It reads new and changed
// files for their identity. A file that cannot be read now is neither stored nor gone.
func (r *Readings) compare(ctx context.Context, folder *scan.Folder, id uuid.UUID) (changes, error) {
	rows, err := dbq.New(r.db).ListFilesForReading(ctx, id)
	if err != nil {
		return changes{}, fmt.Errorf("listing the known files: %w", err)
	}

	listing, err := folder.Walk(ctx)
	if err != nil {
		// Either the folder is unreachable, which the caller tells apart, or ctx has ended, which names nothing.
		return changes{}, fmt.Errorf("walking the folder: %w", err)
	}

	known := byPath(rows)
	found := changes{skipped: listing.Skipped, gone: gone(known, listing)}

	// What an unmounted disk leaves behind is an empty folder.
	if len(listing.Files) == 0 && slices.ContainsFunc(rows, isThere) {
		return changes{}, scan.ErrUnreachable
	}

	for _, file := range listing.Files {
		if ctx.Err() != nil {
			return changes{}, fmt.Errorf("identifying the files: %w", ctx.Err())
		}

		found.add(folder, file, known[file.Path])
	}

	return found, nil
}

// store stores what was found in the folder of the library id and files it, all in one transaction. It returns how many
// files are there now, or [ErrLibraryNotFound].
func (r *Readings) store(ctx context.Context, id uuid.UUID, found changes) (int, error) {
	var files int

	err := r.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		// Were the library disconnected meanwhile, its new entries would be left without files.
		row, txErr := lockLibrary(ctx, queries, id)
		if txErr != nil {
			return txErr
		}

		txErr = storeFiles(ctx, queries, id, found, r.clock.Now())
		if txErr != nil {
			return txErr
		}

		if files, txErr = fileByLayout(ctx, queries, row); txErr != nil {
			return txErr
		}

		if txErr = queries.DeleteEmptyEntriesForReading(ctx, row.OwnerID); txErr != nil {
			return fmt.Errorf("deleting the empty entries: %w", txErr)
		}

		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("storing what was found: %w", err)
	}

	return files, nil
}

// readFacts reads what the files of the library id that wait for it say about themselves, stores that for each file by
// itself, and adds to the counts of found. A file that cannot be opened or read is skipped and still waits, for that is
// no damage of the file. It returns [ErrLibraryNotFound] when the library was disconnected meanwhile.
func (r *Readings) readFacts(ctx context.Context, folder *scan.Folder, id uuid.UUID, found *changes) error {
	waiting, err := r.waitingForFacts(ctx, id)
	if err != nil {
		return err
	}

	for _, file := range waiting {
		if ctx.Err() != nil {
			return fmt.Errorf("reading the facts of the files: %w", ctx.Err())
		}

		said, state := factsOf(folder, file.Path)

		switch state {
		case factsRead:
			found.factsRead++
		case factsUnreadable:
			found.factsUnreadable++
		default:
			found.skipped++

			continue
		}

		if err := r.storeFacts(ctx, id, file, said, state); err != nil {
			return err
		}
	}

	return nil
}

// waitingForFacts returns the files of the library id whose facts are to be read. Those of a kind without a reader say
// nothing, which it stores at once.
func (r *Readings) waitingForFacts(ctx context.Context, id uuid.UUID) ([]dbq.ListFilesToReadFactsRow, error) {
	queries := dbq.New(r.db)

	files, err := queries.ListFilesToReadFacts(ctx, dbq.ListFilesToReadFactsParams{
		LibraryID: id, Version: facts.Version,
	})
	if err != nil {
		return nil, fmt.Errorf("listing the files whose facts wait: %w", err)
	}

	var (
		silent  []uuid.UUID
		waiting []dbq.ListFilesToReadFactsRow
	)

	for _, file := range files {
		if facts.ReaderOf(file.Path) == nil {
			silent = append(silent, file.ID)
		} else {
			waiting = append(waiting, file)
		}
	}

	return waiting, setFacts(ctx, queries, id, silent, facts.Facts{}, factsRead)
}

// storeFacts stores what a file of the library id says about itself, and names the entry that is this file by it.
func (r *Readings) storeFacts(
	ctx context.Context,
	id uuid.UUID,
	file dbq.ListFilesToReadFactsRow,
	said facts.Facts,
	state string,
) error {
	err := r.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		// Files are joined to other entries under the same lock.
		if _, txErr := lockLibrary(ctx, queries, id); txErr != nil {
			return txErr
		}

		if txErr := setFacts(ctx, queries, id, []uuid.UUID{file.ID}, said, state); txErr != nil {
			return txErr
		}

		return nameEntry(ctx, queries, id, file, said)
	})
	if err != nil {
		return fmt.Errorf("storing the facts of a file: %w", err)
	}

	return nil
}

// complete records that the library id was read, and how many files and folders were skipped. It returns
// [ErrLibraryNotFound] when the library was disconnected meanwhile.
func (r *Readings) complete(ctx context.Context, id uuid.UUID, skipped int) error {
	completed, err := dbq.New(r.db).CompleteLibraryReading(ctx, dbq.CompleteLibraryReadingParams{
		ID: id, LastReadAt: r.clock.Now(), SkippedFiles: int64(skipped),
	})
	if err != nil {
		return fmt.Errorf("completing the reading: %w", err)
	}

	if completed == 0 {
		return ErrLibraryNotFound
	}

	return nil
}

// unreachable records that the folder of the library row cannot be reached, and logs it unless it was so before.
func (r *Readings) unreachable(ctx context.Context, row dbq.Library) error {
	if err := r.setState(ctx, row.ID, stateUnreachable); err != nil {
		return err
	}

	if row.State != stateUnreachable {
		r.logger.WarnContext(ctx, "library unreachable", slog.String("library_id", row.ID.String()))
	}

	return nil
}

// giveUp records that the reading of the library row failed. One that was stopped, as when the service stops, did not
// fail: the library gets the state from before. It works after the end of ctx, too.
func (r *Readings) giveUp(ctx context.Context, row dbq.Library) error {
	state := stateFailed
	if errors.Is(ctx.Err(), context.Canceled) {
		state = row.State
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), giveUpTimeout)
	defer cancel()

	return r.setState(ctx, row.ID, state)
}

func (r *Readings) setState(ctx context.Context, id uuid.UUID, state string) error {
	err := dbq.New(r.db).SetLibraryStateForReading(ctx, dbq.SetLibraryStateForReadingParams{ID: id, State: state})
	if err != nil {
		return fmt.Errorf("storing the state of the library: %w", err)
	}

	return nil
}

// byPath returns the stored files by their paths.
func byPath(rows []dbq.ListFilesForReadingRow) map[string]*dbq.ListFilesForReadingRow {
	files := make(map[string]*dbq.ListFilesForReadingRow, len(rows))
	for i := range rows {
		files[rows[i].Path] = &rows[i]
	}

	return files
}

// isThere reports whether a stored file was there at the last reading.
func isThere(file dbq.ListFilesForReadingRow) bool { return file.MissingSince == nil }

// gone returns the known files that were there and are not in listing, without those of which it says nothing: the
// unread and what lies below them.
func gone(known map[string]*dbq.ListFilesForReadingRow, listing scan.Listing) []uuid.UUID {
	listed := make(map[string]bool, len(listing.Files))
	for _, file := range listing.Files {
		listed[file.Path] = true
	}

	var ids []uuid.UUID

	for path, file := range known {
		unread := slices.ContainsFunc(listing.Unread, func(folder string) bool { return within(path, folder) })
		if isThere(*file) && !listed[path] && !unread {
			ids = append(ids, file.ID)
		}
	}

	return ids
}

// storeFiles stores the files of the library id that are new or have changed, and which are gone or there again.
func storeFiles(ctx context.Context, queries *dbq.Queries, id uuid.UUID, found changes, now time.Time) error {
	for _, file := range found.stored {
		_, err := queries.UpsertFileForReading(ctx, dbq.UpsertFileForReadingParams{
			ID: uuid.NewV7(), LibraryID: id, Path: file.Path, Size: file.Size, ModifiedAt: file.ModTime,
			Identity: file.identity, Kind: string(layout.KindOf(file.Path)),
		})
		if err != nil {
			return fmt.Errorf("storing a file: %w", err)
		}
	}

	_, err := queries.MarkFilesMissingForReading(ctx, dbq.MarkFilesMissingForReadingParams{
		LibraryID: id, Ids: found.gone, Now: now,
	})
	if err != nil {
		return fmt.Errorf("marking the missing files: %w", err)
	}

	err = queries.MarkFilesFoundForReading(ctx, dbq.MarkFilesFoundForReadingParams{LibraryID: id, Ids: found.back})
	if err != nil {
		return fmt.Errorf("marking the files that are there again: %w", err)
	}

	return nil
}

// fileByLayout gives each file of the library row that has no entry the one that the layout has for it, and returns how
// many files are there. The caller has locked the row.
func fileByLayout(ctx context.Context, queries *dbq.Queries, row dbq.Library) (int, error) {
	rows, err := queries.ListFilesForReading(ctx, row.ID)
	if err != nil {
		return 0, fmt.Errorf("listing the files: %w", err)
	}

	files, paths, present := byPath(rows), make([]string, len(rows)), 0

	for i := range rows {
		paths[i] = rows[i].Path

		if isThere(rows[i]) {
			present++
		}
	}

	for _, entry := range layout.File(paths).Entries {
		if entryErr := fileEntry(ctx, queries, row, entry, files); entryErr != nil {
			return 0, entryErr
		}
	}

	return present, nil
}

// fileEntry gives the files of entry that have none the stored entry of the others, or a new one. A file that has an
// entry keeps it, and a stored entry stays as it is: it can hold files of other places in the layout, too.
func fileEntry(
	ctx context.Context,
	queries *dbq.Queries,
	library dbq.Library,
	entry layout.Entry,
	files map[string]*dbq.ListFilesForReadingRow,
) error {
	entryID, unfiled := filed(entry, files)
	if len(unfiled) == 0 {
		return nil
	}

	if entryID == nil {
		var err error

		if entryID, err = createEntry(ctx, queries, library.OwnerID, entry); err != nil {
			return err
		}
	}

	err := queries.SetEntryOfFilesForReading(ctx, dbq.SetEntryOfFilesForReadingParams{
		EntryID: *entryID, LibraryID: library.ID, Ids: unfiled,
	})
	if err != nil {
		return fmt.Errorf("filing the files of an entry: %w", err)
	}

	return nil
}

// filed returns the stored entry that files of entry belong to, the missing ones included, or nil if none does, and
// those of its files that are there and belong to no entry.
func filed(entry layout.Entry, files map[string]*dbq.ListFilesForReadingRow) (*uuid.UUID, []uuid.UUID) {
	var (
		entryID *uuid.UUID
		unfiled []uuid.UUID
	)

	for _, path := range entry.Files {
		switch file := files[path]; {
		case file.EntryID == nil && file.MissingSince == nil:
			unfiled = append(unfiled, file.ID)
		case entryID == nil:
			entryID = file.EntryID
		}
	}

	return entryID, unfiled
}

// createEntry stores entry, whose title and person are guesses, for owner and returns its ID.
func createEntry(
	ctx context.Context,
	queries *dbq.Queries,
	owner *uuid.UUID,
	entry layout.Entry,
) (*uuid.UUID, error) {
	id := uuid.NewV7()

	err := queries.CreateEntry(ctx, dbq.CreateEntryParams{
		ID: id, OwnerID: owner, Kind: string(entry.Kind), Title: entry.Title, Person: entry.Person, Guessed: true,
	})
	if err != nil {
		return nil, fmt.Errorf("storing an entry: %w", err)
	}

	return &id, nil
}

// factsOf reads what the file at path, for which there is a reader, says about itself. It returns that with the state
// of the facts, which is empty when the file could not be opened or read. The error is dropped: it can name the file.
func factsOf(folder *scan.Folder, path string) (facts.Facts, string) {
	file, info, err := folder.OpenFile(path)
	if err != nil {
		return facts.Facts{}, ""
	}
	defer file.Close()

	said, err := facts.ReaderOf(path)(file, info.Size())

	switch {
	case errors.Is(err, facts.ErrUnreadable):
		return facts.Facts{}, factsUnreadable
	case err != nil:
		return facts.Facts{}, ""
	}

	return said, factsRead
}

// setFacts stores that files of the library id say this about themselves, with the state of their facts.
func setFacts(
	ctx context.Context,
	queries *dbq.Queries,
	id uuid.UUID,
	files []uuid.UUID,
	said facts.Facts,
	state string,
) error {
	err := queries.SetFactsOfFilesForReading(ctx, dbq.SetFactsOfFilesForReadingParams{
		LibraryID: id, Ids: files, Title: said.Title, Person: said.Person, Tuning: said.Tuning,
		FactsState: state, Version: facts.Version,
	})
	if err != nil {
		return fmt.Errorf("storing facts: %w", err)
	}

	return nil
}

// nameEntry names the entry that is the file and nothing else: title and person are each what the file says, or else
// what the layout has for its path. They count as guessed unless the file says all that is shown.
func nameEntry(
	ctx context.Context,
	queries *dbq.Queries,
	library uuid.UUID,
	file dbq.ListFilesToReadFactsRow,
	said facts.Facts,
) error {
	var guess layout.Entry
	if entries := layout.File([]string{file.Path}).Entries; len(entries) > 0 {
		guess = entries[0]
	}

	title, person := cmp.Or(said.Title, guess.Title), cmp.Or(said.Person, guess.Person)
	if title == "" { // the layout has no place for the file, and the file does not say
		return nil
	}

	err := queries.NameEntryOfFileForReading(ctx, dbq.NameEntryOfFileForReadingParams{
		LibraryID: library, FileID: file.ID, Title: title, Person: person,
		Guessed: title != said.Title || person != said.Person,
	})
	if err != nil {
		return fmt.Errorf("naming the entry of a file: %w", err)
	}

	return nil
}
