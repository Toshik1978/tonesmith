package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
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
	stateReading       = "reading"
	stateUnreachable   = "unreachable"
	stateNoTaggedBooks = "no_tagged_books"
	stateFailed        = "failed"
)

// What became of the facts of a file.
const (
	factsWaiting    = "waiting"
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
	// Facts reads what files say about themselves.
	Facts FactsReader
	// Logger receives one entry about each reading, without names of files.
	Logger *slog.Logger
}

// FactsReader reads what a file says about itself, as [facts.Readers.Read] does.
type FactsReader interface {
	Read(ctx context.Context, name string, content io.ReaderAt, size int64) (facts.Facts, error)
}

// Readings reads connected folders and files what it finds there. It writes nothing into them, and removes only what
// ToneSmith itself left unfinished in one that accepts files.
type Readings struct {
	db     *store.DB
	roots  []string
	clock  clock.Clock
	facts  FactsReader
	logger *slog.Logger
}

// NewReadings returns a Readings service built from cfg.
func NewReadings(cfg ReadingsConfig) *Readings {
	return &Readings{db: cfg.DB, roots: cfg.Roots, clock: cfg.Clock, facts: cfg.Facts, logger: cfg.Logger}
}

// changes is how a folder differs from what is stored about it.
type changes struct {
	stored []identified // files that are new or have changed
	gone   []uuid.UUID  // files that are not there, also those that were missing before
	back   []uuid.UUID  // files that were missing and are there again as they were

	// created, changed, renamed, returned and missing count files for the log, and skipped what could not be read.
	created, changed, renamed, returned, missing, skipped int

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
	if row != nil && row.Size == file.Size && row.ModifiedAt.Equal(file.ModTime) {
		if !isThere(*row) {
			c.back = append(c.back, row.ID)
		}

		return
	}

	identity, err := folder.Identity(file.Path)
	if err != nil {
		c.skipped++ // without the error, which names the file

		return
	}

	c.stored = append(c.stored, identified{File: file, identity: identity})
}

// count counts what was stored, when the files known were there before, moved has the new paths of the renamed ones by
// the old ones, renamed says which paths these are, and so many files are newly missing.
func (c *changes) count(
	known map[string]*dbq.ListFilesForReadingRow, moved map[string]string, renamed map[string]bool, missing int,
) {
	c.renamed, c.missing, c.returned, c.created, c.changed = len(moved), missing, len(c.back), 0, 0

	for _, file := range c.stored {
		row := known[file.Path]
		_, hasLeft := moved[file.Path]

		switch {
		case renamed[file.Path]:
		case row == nil || hasLeft:
			c.created++
		case !isThere(*row):
			c.returned++
		default:
			c.changed++
		}
	}
}

// Read reads the library id: it compares the folder with what is stored, and stores and files the difference in one
// transaction. Then it reads what new and changed files say about themselves, and stores that file by file. A reading
// that is stopped or fails before the transaction ends leaves everything as it was; after that, the next reading goes
// on with the files that still wait. At the end, equal books of the owner in different libraries are joined. At most
// one reading of a library may run at a time.
//
// A library of Calibre is stored in one transaction with the time of the reading, and only if the database of Calibre
// changed since the last one.
//
// A folder that cannot be reached is a result and no error: the library is then unreachable, which is logged when it
// becomes so. So is a library of Calibre in which no book has the tag: it keeps everything, for the tag can have been
// renamed there, and its state says so. A library that is disconnected, also during the reading, is nothing to report.
// For any other failure the library is failed, and Read returns an error, which holds no name of a file; when ctx is
// cancelled, the state is put back.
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
		return r.leave(ctx, row, stateUnreachable, "library unreachable")
	case errors.Is(err, errNoTaggedBooks):
		return r.leave(ctx, row, stateNoTaggedBooks, "library without tagged books")
	case err != nil:
		return fmt.Errorf("reading library %s: %w", id, errors.Join(err, r.giveUp(ctx, row, err)))
	}

	r.logger.InfoContext(ctx, "library read",
		slog.String("library_id", id.String()),
		slog.Int("files", files),
		slog.Int("new", found.created),
		slog.Int("changed", found.changed),
		slog.Int("renamed", found.renamed),
		slog.Int("missing", found.missing),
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

	if row.Kind == KindCalibre {
		found, files, calibreErr := r.readCalibre(ctx, folder, row)
		if calibreErr != nil {
			return found, files, calibreErr
		}

		return found, files, r.joinEqual(ctx, row.OwnerID)
	}

	err = r.setState(ctx, row.ID, stateReading)
	if err != nil {
		return changes{}, 0, err
	}

	found, err := r.compare(ctx, folder, row)
	if err != nil {
		return changes{}, 0, err
	}

	files, err := r.store(ctx, row.ID, &found)
	if err != nil {
		return changes{}, 0, err
	}

	if err := r.readFacts(ctx, folder, row.ID, &found); err != nil {
		return changes{}, 0, err
	}

	if err := r.joinEqual(ctx, row.OwnerID); err != nil {
		return changes{}, 0, err
	}

	return found, files, r.complete(ctx, dbq.New(r.db), row.ID, "", found.skipped)
}

// compare walks the folder of the library row and compares it with the files that are stored. In one that accepts files
// it removes what was left unfinished.
func (r *Readings) compare(ctx context.Context, folder *scan.Folder, row dbq.Library) (changes, error) {
	rows, err := dbq.New(r.db).ListFilesForReading(ctx, row.ID)
	if err != nil {
		return changes{}, fmt.Errorf("listing the known files: %w", err)
	}

	listing, err := folder.Walk(ctx)
	if err != nil {
		// Either the folder is unreachable, which the caller tells apart, or ctx has ended, which names nothing.
		return changes{}, fmt.Errorf("walking the folder: %w", err)
	}

	// What an unmounted disk leaves behind is an empty folder.
	if len(listing.Files) == 0 && slices.ContainsFunc(rows, isThere) {
		return changes{}, scan.ErrUnreachable
	}

	if row.AcceptsFiles {
		// Nobody sees these files, so the reading goes on with them.
		if err := folder.RemoveUnfinished(listing, r.clock.Now()); err != nil {
			r.logger.WarnContext(ctx, "unfinished files not removed", // without the error, which names them
				slog.String("library_id", row.ID.String()))
		}
	}

	return differences(ctx, folder, rows, listing)
}

// differences compares the files of listing, which are in folder, with those that are stored as rows. It reads new and
// changed files for their identity. A file that cannot be read now is neither stored nor gone.
func differences(
	ctx context.Context, folder *scan.Folder, rows []dbq.ListFilesForReadingRow, listing scan.Listing,
) (changes, error) {
	known := byPath(rows)
	found := changes{skipped: listing.Skipped, gone: gone(known, listing)}

	for _, file := range listing.Files {
		if ctx.Err() != nil {
			return changes{}, fmt.Errorf("identifying the files: %w", ctx.Err())
		}

		found.add(folder, file, known[file.Path])
	}

	return found, nil
}

// store stores what was found in the folder of the library id and files it, all in one transaction. It adds to the
// counts of found and returns how many files are there now, or [ErrLibraryNotFound].
//
// Files that were renamed are recognised first, and what was decided about them and their folders goes with them; then
// everything is filed, and only then are entries without files deleted. So nothing is taken for left empty in between.
func (r *Readings) store(ctx context.Context, id uuid.UUID, found *changes) (int, error) {
	var files int

	err := r.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		// Were the library disconnected meanwhile, its new entries would be left without files.
		row, txErr := lockLibrary(ctx, queries, id)
		if txErr != nil {
			return txErr
		}

		before, txErr := queries.ListFilesForReading(ctx, id)
		if txErr != nil {
			return fmt.Errorf("listing the files of before: %w", txErr)
		}

		return withNames(ctx, queries, id, func() error {
			moved, err := storeFiles(ctx, queries, id, before, found, r.clock.Now())
			if err != nil {
				return err
			}

			err = followMoves(ctx, queries, row, before, moved)
			if err != nil {
				return err
			}

			if files, err = fileUnfiled(ctx, queries, row); err != nil {
				return err
			}

			if err = queries.DeleteEmptyEntries(ctx, row.OwnerID); err != nil {
				return fmt.Errorf("deleting the empty entries: %w", err)
			}

			return nil
		})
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

		said, state := r.factsOf(ctx, folder, file.Path)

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
		if !facts.HasReader(file.Path) {
			silent = append(silent, file.ID)
		} else {
			waiting = append(waiting, file)
		}
	}

	_, err = setFacts(ctx, queries, id, silent, facts.Facts{}, factsRead)

	return waiting, err
}

// storeFacts stores what a file of the library id says about itself, and names the entries anew that it can name.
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

		entries, txErr := setFacts(ctx, queries, id, []uuid.UUID{file.ID}, said, state)
		if txErr != nil {
			return txErr
		}

		return nameEntries(ctx, queries, entries)
	})
	if err != nil {
		return fmt.Errorf("storing the facts of a file: %w", err)
	}

	return nil
}

// complete records that the library id was read, with the fingerprint that Calibre had, and how many files and folders
// were skipped. It returns [ErrLibraryNotFound] when the library was disconnected meanwhile.
func (r *Readings) complete(
	ctx context.Context, queries *dbq.Queries, id uuid.UUID, fingerprint string, skipped int,
) error {
	completed, err := queries.CompleteLibraryReading(ctx, dbq.CompleteLibraryReadingParams{
		ID: id, LastReadAt: r.clock.Now(), SkippedFiles: int64(skipped), Fingerprint: fingerprint,
	})
	if err != nil {
		return fmt.Errorf("completing the reading: %w", err)
	}

	if completed == 0 {
		return ErrLibraryNotFound
	}

	return nil
}

// leave records that a reading of the library row ended in state and changed nothing else, and logs message unless it
// was so before.
func (r *Readings) leave(ctx context.Context, row dbq.Library, state, message string) error {
	if err := r.setState(ctx, row.ID, state); err != nil {
		return err
	}

	if row.State != state {
		r.logger.WarnContext(ctx, message, slog.String("library_id", row.ID.String()))
	}

	return nil
}

// giveUp records that the reading of the library row failed with cause. One that was stopped, as when the service
// stops, or that is to start again, did not fail: the library gets the state from before. It works after the end of
// ctx, too.
func (r *Readings) giveUp(ctx context.Context, row dbq.Library, cause error) error {
	state := stateFailed
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(cause, errLibraryChanged) {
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

// gone returns the known files that are not in listing, those that were missing before included, without those of
// which it says nothing: the unread and what lies below them.
func gone(known map[string]*dbq.ListFilesForReadingRow, listing scan.Listing) []uuid.UUID {
	listed := make(map[string]bool, len(listing.Files))
	for _, file := range listing.Files {
		listed[file.Path] = true
	}

	var ids []uuid.UUID

	for path, file := range known {
		unread := slices.ContainsFunc(listing.Unread, func(folder string) bool { return within(path, folder) })
		if !listed[path] && !unread {
			ids = append(ids, file.ID)
		}
	}

	return ids
}

// storeFiles stores the files of the library id, which are stored as rows, that are new or have changed or were
// renamed, and which are gone or there again, and counts them in found. It returns the paths of those that were
// renamed, by their paths of before.
func storeFiles(
	ctx context.Context,
	queries *dbq.Queries,
	id uuid.UUID,
	rows []dbq.ListFilesForReadingRow,
	found *changes,
	now time.Time,
) (map[string]string, error) {
	moved := matched(rows, found)
	if err := moveFiles(ctx, queries, id, rows, found, moved); err != nil {
		return nil, err
	}

	known, renamed, renamedIDs := byPath(rows), make(map[string]bool), make(map[uuid.UUID]bool)

	for from, to := range moved {
		renamed[to], renamedIDs[known[from].ID] = true, true
	}

	for _, file := range found.stored {
		if renamed[file.Path] {
			continue
		}

		if _, err := storeFile(ctx, queries, id, file); err != nil {
			return nil, err
		}
	}

	missing, err := queries.MarkFilesMissingForReading(ctx, dbq.MarkFilesMissingForReadingParams{
		LibraryID: id, Now: now,
		Ids: slices.DeleteFunc(slices.Clone(found.gone), func(file uuid.UUID) bool { return renamedIDs[file] }),
	})
	if err != nil {
		return nil, fmt.Errorf("marking the missing files: %w", err)
	}

	err = queries.MarkFilesFoundForReading(ctx, dbq.MarkFilesFoundForReadingParams{LibraryID: id, Ids: found.back})
	if err != nil {
		return nil, fmt.Errorf("marking the files that are there again: %w", err)
	}

	found.count(known, moved, renamed, int(missing))

	return moved, nil
}

// storeFile stores a file of the library id that is new, has changed or is there again, and returns its ID.
func storeFile(ctx context.Context, queries *dbq.Queries, id uuid.UUID, file identified) (uuid.UUID, error) {
	stored, err := queries.UpsertFileForReading(ctx, dbq.UpsertFileForReadingParams{
		ID: uuid.NewV7(), LibraryID: id, Path: file.Path, Size: file.Size, ModifiedAt: file.ModTime,
		Identity: file.identity, Kind: string(layout.KindOf(file.Path)),
	})
	if err != nil {
		return uuid.Nil(), fmt.Errorf("storing a file: %w", err)
	}

	return stored, nil
}

// factsOf reads what the file at path says about itself. It returns that with the state of the facts, which is empty
// when the file could not be opened or read. The error is dropped: it can name the file. Only that a reader crashed is
// logged, as that is a mistake of the reader.
func (r *Readings) factsOf(ctx context.Context, folder *scan.Folder, path string) (facts.Facts, string) {
	file, info, err := folder.OpenFile(path)
	if err != nil {
		return facts.Facts{}, ""
	}
	defer file.Close()

	said, err := r.facts.Read(ctx, path, file, info.Size())

	if crash, isCrash := errors.AsType[*facts.CrashError](err); isCrash {
		logCrash(ctx, r.logger, crash)
	}

	switch {
	case errors.Is(err, facts.ErrUnreadable):
		return facts.Facts{}, factsUnreadable
	case err != nil:
		return facts.Facts{}, ""
	}

	return said, factsRead
}

// logCrash logs that a reader of books crashed.
func logCrash(ctx context.Context, logger *slog.Logger, crash *facts.CrashError) {
	logger.WarnContext(ctx, "reader of a book crashed",
		slog.String("format", crash.Format), slog.String("operation", crash.Operation))
}

// setFacts stores that files of the library id say this about themselves, with the state of their facts. It returns the
// entries that these files have or can go back to.
func setFacts(
	ctx context.Context,
	queries *dbq.Queries,
	id uuid.UUID,
	files []uuid.UUID,
	said facts.Facts,
	state string,
) ([]uuid.UUID, error) {
	rows, err := queries.SetFactsOfFilesForReading(ctx, dbq.SetFactsOfFilesForReadingParams{
		LibraryID: id, Ids: files, Title: said.Title, Person: said.Person, Tuning: said.Tuning,
		Description: said.Description, FactsState: state, Version: facts.Version,
	})
	if err != nil {
		return nil, fmt.Errorf("storing facts: %w", err)
	}

	var entries []uuid.UUID

	for _, row := range rows {
		for _, entry := range []*uuid.UUID{row.EntryID, row.FormerEntryID} {
			if entry != nil {
				entries = append(entries, *entry)
			}
		}
	}

	return entries, nil
}
