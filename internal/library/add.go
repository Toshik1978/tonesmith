package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/library/scan"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

var (
	// ErrFileKind is returned for a new file that by its name is no tab, track, video or document.
	ErrFileKind = errors.New("library: files of this kind are not added")
	// ErrFileName is returned when nothing of the name of a new file, or of its song, can name a file or folder.
	ErrFileName = errors.New("library: no safe name is left")
	// ErrNoFolder is returned when the library has no folder for a song, and each that could be made is sorted as
	// something else, so that the new file would not be of that song.
	ErrNoFolder = errors.New("library: the folder for the song is sorted as something else")
	// ErrNoFolderName is returned when the library has no folder for a song and none can have the name of its artist,
	// which a tab says: a folder of another name would make a second song.
	ErrNoFolderName = errors.New("library: no folder can be called like the artist of the song")
	// ErrFileEmpty is returned for a new file without content.
	ErrFileEmpty = errors.New("library: the new file is empty")
	// ErrFileKept is returned when a new file is complete in the folder, but something failed after that, such as
	// storing or attaching it. It stays there, and a reading of the library finds it.
	ErrFileKept = errors.New("library: the new file is in the folder, but not all was done")
)

// errFileMoved means that a new file is not where it was written: its folder was moved meanwhile.
var errFileMoved = errors.New("library: the new file cannot be read where it was written")

// storeTimeout bounds each of the two steps that are left for a file that is in its folder: reading what it says, and
// storing it. They go on when its user has left.
const storeTimeout = 2 * time.Minute

// Additions adds files to the folders of the users who may do that. It is safe for concurrent use.
type Additions struct {
	// readings files a new file, and reads what it says, as a reading does.
	readings *Readings
}

// NewAdditions returns an Additions service built from cfg. Its logger receives one entry about each file, without its
// name.
func NewAdditions(cfg ReadingsConfig) *Additions { return &Additions{readings: NewReadings(cfg)} }

// AcceptingLibrary is a library to which its user may add files.
type AcceptingLibrary struct {
	ID   uuid.UUID
	Name string
}

// NewFile is a file that a user adds for a song.
type NewFile struct {
	// Library is the ID of the library that gets the file.
	Library uuid.UUID
	// Name is what the user calls the file, with its ending.
	Name string
	// Content is read once, until its end. The caller limits its length, and ends a Read that waits when the context
	// ends.
	Content io.Reader
	// Place is the place of the song in the layout, empty when it has none. Shown are its artist and title, which count
	// only when no folder can be made from Place.
	Place, Shown layout.SongPlace
}

// Attach attaches the stored file with this ID, which is at path in its library, to its song.
type Attach func(ctx context.Context, tx store.Tx, file uuid.UUID, path string) error

// Libraries returns the libraries to which user may add files, by name. One that cannot be reached is among them, as
// only the attempt to add a file tells that for sure.
func (a *Additions) Libraries(ctx context.Context, user uuid.UUID) ([]AcceptingLibrary, error) {
	rows, err := dbq.New(a.readings.db).ListLibrariesToAddTo(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("listing the libraries that accept files: %w", err)
	}

	libraries := make([]AcceptingLibrary, len(rows))
	for i, row := range rows {
		libraries[i] = AcceptingLibrary{ID: row.ID, Name: row.Name}
	}

	return libraries, nil
}

// Add stores file in the folder of its song and files it as a reading does, and has attach attach it to the song. The
// folder is that of the place of the song, below Songs or wherever its user sorted it, as it is written on the disk.
// When the library has none, it is made with the names of the place, also when the song shows others. Only for a song
// without a place, or with one that has no artist, it is made from the names shown. It is made in the folder of the
// artist if there is one, and else in Songs.
//
// Before it reads anything of the content it returns [ErrLibraryNotFound] unless the library is one of user that
// accepts files, [ErrFileName], [ErrFileKind], [ErrNoFolder], [ErrNoFolderName], or [ErrLibraryNotWritable] for a
// folder that cannot be reached. Later it returns [ErrFileEmpty], the error of the content or of ctx,
// [ErrLibraryNotWritable] or [ErrNoHardLinks]. After each of them the folder is as it was. Nothing is locked while the
// content comes in.
//
// Once the file is in the folder, it stays. Then every failure is an [ErrFileKept], also when the library belongs to
// somebody else by now. That it accepts files no more does not count then: a reading would store the file for the same
// user.
//
// attach runs in the transaction that stores the file, under the locks of the library and of the songs of user, and
// more than once when that is repeated.
func (a *Additions) Add(ctx context.Context, user uuid.UUID, file NewFile, attach Attach) error {
	library, err := a.accepting(ctx, user, file.Library)
	if err != nil {
		return err
	}

	place, err := a.placeFor(ctx, user, file)
	if err != nil {
		return err
	}

	folder, err := openFolder(a.readings.roots, library.Path)
	if err != nil {
		return ErrLibraryNotWritable
	}
	defer folder.Close()

	content := &incoming{Reader: file.Content}

	path, err := folder.Add(ctx, place, file.Name, content)

	switch {
	case err == nil:
	case content.failure != nil:
		return fmt.Errorf("receiving a file: %w", content.failure)
	case ctx.Err() != nil:
		return fmt.Errorf("adding a file: %w", ctx.Err())
	default:
		return refusalOfAdding(err) // without the cause, which names the folder
	}

	// Its user may close the page now.
	ctx = context.WithoutCancel(ctx)

	size, err := a.store(ctx, user, library.ID, folder, path, attach)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrFileKept, err)
	}

	a.readings.logger.InfoContext(ctx, "file added",
		slog.String("library_id", library.ID.String()), slog.Int64("size", size))

	return nil
}

// accepting returns the library id if user may add files to it, or [ErrLibraryNotFound].
func (a *Additions) accepting(ctx context.Context, user, id uuid.UUID) (dbq.ListLibrariesToAddToRow, error) {
	rows, err := dbq.New(a.readings.db).ListLibrariesToAddTo(ctx, user)
	if err != nil {
		return dbq.ListLibrariesToAddToRow{}, fmt.Errorf("looking the library up: %w", err)
	}

	at := slices.IndexFunc(rows, func(row dbq.ListLibrariesToAddToRow) bool { return row.ID == id })
	if at < 0 {
		return dbq.ListLibrariesToAddToRow{}, ErrLibraryNotFound
	}

	return rows[at], nil
}

// placeFor returns the folder for file, relative to that of its library, or [ErrFileKind], [ErrFileName],
// [ErrNoFolder] or [ErrNoFolderName] when it cannot be added.
func (a *Additions) placeFor(ctx context.Context, user uuid.UUID, file NewFile) (string, error) {
	name, err := layout.SafeFileName(file.Name, 1)
	if err != nil {
		return "", ErrFileName
	}

	if !slices.Contains([]layout.Kind{layout.Tab, layout.Track, layout.Video, layout.Document}, layout.KindOf(name)) {
		return "", ErrFileKind
	}

	return folderFor(ctx, dbq.New(a.readings.db), user, file)
}

// store stores the new file at path in the folder of the library id, and returns its size. The errors do not name it.
func (a *Additions) store(
	ctx context.Context, user, id uuid.UUID, folder *scan.Folder, path string, attach Attach,
) (int64, error) {
	file, err := folder.Stat(path)
	if err != nil {
		return 0, errFileMoved
	}

	identity, err := folder.Identity(path)
	if err != nil {
		return 0, errFileMoved
	}

	// Before the transaction, as it can take long. Without an answer the file waits for the next reading, and is stored
	// all the same: so the transaction has a time of its own.
	asking, cancel := context.WithTimeout(ctx, storeTimeout)
	said, state := a.readings.factsOf(asking, folder, path)

	cancel()

	ctx, cancel = context.WithTimeout(ctx, storeTimeout)
	defer cancel()

	err = a.readings.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		// A reading files under this lock. One that listed the folder before does not know a new name, and so does not
		// miss the file; one that listed it later finds it by its path. Only a name that was known as missing can be
		// marked as missing once more, by a reading that listed the folder before; the next one finds the file.
		row, txErr := lockLibrary(ctx, queries, id)
		if txErr != nil {
			return txErr
		}

		if row.OwnerID == nil || *row.OwnerID != user {
			return ErrLibraryNotFound
		}

		// LockSongs says why it comes now, before any entry is locked.
		if txErr = queries.LockSongs(ctx, user); txErr != nil {
			return fmt.Errorf("locking the songs: %w", txErr)
		}

		return withNames(ctx, queries, id, func() error {
			fileID, fileErr := fileOne(ctx, queries, row, identified{File: file, identity: identity}, said, state)
			if fileErr != nil {
				return fileErr
			}

			return attach(ctx, tx, fileID, path)
		})
	})
	if err != nil {
		return 0, fmt.Errorf("storing a new file: %w", err)
	}

	return file.Size, nil
}

// fileOne stores a file of library with what it said, unless it could not be asked, and files it. It returns its ID.
func fileOne(
	ctx context.Context, queries *dbq.Queries, library dbq.Library, file identified, said facts.Facts, state string,
) (uuid.UUID, error) {
	id, err := storeFile(ctx, queries, library.ID, file)
	if err != nil {
		return uuid.Nil(), err
	}

	if _, err = fileUnfiled(ctx, queries, library); err != nil {
		return uuid.Nil(), err
	}

	if state != "" {
		_, err = setFacts(ctx, queries, library.ID, []uuid.UUID{id}, said, state)
	}

	return id, err
}

// incoming is the content of a new file while it comes in.
type incoming struct {
	io.Reader

	hasContent bool
	// failure is why the content did not come to its end, or [ErrFileEmpty] when there was none.
	failure error
}

func (i *incoming) Read(into []byte) (int, error) {
	n, err := i.Reader.Read(into)
	i.hasContent = i.hasContent || n > 0

	switch {
	case errors.Is(err, io.EOF) && !i.hasContent:
		i.failure = ErrFileEmpty

		return 0, i.failure
	case err != nil && !errors.Is(err, io.EOF):
		i.failure = err
	}

	return n, err //nolint:wrapcheck // a decorator passes the reader's error through unchanged
}
