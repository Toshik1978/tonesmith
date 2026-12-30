package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// maxCoverSize is how many bytes an image may have that is shown as a cover.
	maxCoverSize = 10 << 20
	// calibreCover is the image that Calibre keeps in the folder of a book.
	calibreCover = "cover.jpg"
)

// ErrCoverNotFound is returned for an entry without a cover that can be shown, and likewise for one that is no book or
// that the user may not reach, so that the answer does not tell that it is there.
var ErrCoverNotFound = errors.New("library: no cover")

// CoverReader reads the image that an e-book or PDF has as its cover, as [facts.Readers.Cover] does.
type CoverReader interface {
	Cover(ctx context.Context, name string, content io.ReaderAt, size int64) ([]byte, error)
}

// Cover says where the cover of a book is to be read. That there is one shows only when it is read.
type Cover struct {
	// ETag is another one when the file is another one. It tells nothing about the file.
	ETag string

	// library is the folder of the library, and path that of the file in it.
	library, path string
	// isImage says that the file is the image itself and no book that has one.
	isImage bool
}

// Covers finds and reads the covers of books, from their files at each time. It is safe for concurrent use.
type Covers struct {
	queries *dbq.Queries
	roots   []string
	reader  CoverReader
	logger  *slog.Logger
}

// NewCovers returns a Covers service on db. Roots are the folders, as absolute paths, that the operator opened; nothing
// outside them is opened. The reader is the one that the readings of libraries use, so that one book is read at a time.
func NewCovers(db *store.DB, roots []string, reader CoverReader, logger *slog.Logger) *Covers {
	return &Covers{queries: dbq.New(db), roots: roots, reader: reader, logger: logger}
}

// Find returns where the cover of the entry id is, without reading it, or [ErrCoverNotFound]. For a book of Calibre
// that is the image beside its files, if there is one. Else it is the first e-book that the book is read with, in the
// order in which they name it, or its PDF if it is read with exactly one.
func (c *Covers) Find(ctx context.Context, user, id uuid.UUID) (Cover, error) {
	entry, err := c.queries.GetEntry(ctx, dbq.GetEntryParams{ID: id, UserID: user})
	if errors.Is(err, sql.ErrNoRows) {
		return Cover{}, ErrCoverNotFound
	}

	if err != nil {
		return Cover{}, fmt.Errorf("looking the entry up: %w", err)
	}

	shown, _ := EntryCorrections{Kind: entry.OwnKind}.Apply(EntryTexts{Kind: entry.Kind})
	if shown.Kind != string(layout.Book) {
		return Cover{}, ErrCoverNotFound
	}

	files, choices, err := filesToName(ctx, c.queries, []uuid.UUID{id})
	if err != nil {
		return Cover{}, err
	}

	if entry.CalibreLibraryID != nil {
		beside, besideErr := c.besideFiles(ctx, user, *entry.CalibreLibraryID, files[id])
		if !errors.Is(besideErr, ErrCoverNotFound) {
			return beside, besideErr
		}
	}

	file := coverFile(readWith(files[id], choices))
	if file == nil {
		return Cover{}, ErrCoverNotFound
	}

	row, err := c.fileOf(ctx, user, file.ID)

	return Cover{
		ETag: etagOf("book %d %x", facts.Version, row.Identity), library: row.LibraryPath, path: row.Path,
	}, err
}

// Read returns the bytes of a cover that [Covers.Find] returned, which need not be an image. It returns
// [ErrCoverNotFound] when the file has none, is damaged or cannot be read, or when the image is too large; any other
// error tells that ctx is done. A book waits until no other one is read.
func (c *Covers) Read(ctx context.Context, cover Cover) ([]byte, error) {
	// The causes of the errors below are dropped, as they name the folder or the file.
	folder, err := openFolder(c.roots, cover.library)
	if err != nil {
		return nil, ErrCoverNotFound
	}
	defer folder.Close()

	file, info, err := folder.OpenFile(cover.path)
	if err != nil {
		return nil, ErrCoverNotFound
	}
	defer file.Close()

	var image []byte

	if cover.isImage {
		image, err = io.ReadAll(io.LimitReader(file, maxCoverSize+1))
	} else {
		image, err = c.reader.Cover(ctx, cover.path, file, info.Size())
	}

	if crash, isCrash := errors.AsType[*facts.CrashError](err); isCrash {
		logCrash(ctx, c.logger, crash)
	}

	switch {
	case ctx.Err() != nil:
		return nil, fmt.Errorf("reading a cover: %w", ctx.Err())
	case err != nil, len(image) == 0, len(image) > maxCoverSize:
		return nil, ErrCoverNotFound
	}

	return image, nil
}

// besideFiles returns the image that Calibre keeps in the folder of those of files that are in the library calibre.
func (c *Covers) besideFiles(
	ctx context.Context, user, calibre uuid.UUID, files []dbq.ListFilesToNameRow,
) (Cover, error) {
	seen := make(map[string]bool)

	for i := range files {
		image := path.Join(path.Dir(files[i].Path), calibreCover)
		if files[i].LibraryID != calibre || seen[image] {
			continue
		}

		seen[image] = true

		row, err := c.fileOf(ctx, user, files[i].ID)
		if err != nil {
			return Cover{}, err
		}

		// The causes are dropped, as they name the folder or the file.
		folder, err := openFolder(c.roots, row.LibraryPath)
		if err != nil {
			continue
		}

		found, err := folder.Stat(image)
		folder.Close()

		if err == nil {
			return Cover{
				ETag:    etagOf("image %s %d %d", files[i].ID, found.Size, found.ModTime.UnixMicro()),
				library: row.LibraryPath, path: image, isImage: true,
			}, nil
		}
	}

	return Cover{}, ErrCoverNotFound
}

// fileOf returns where the file id is, or [ErrCoverNotFound] when a reading has just forgotten it.
func (c *Covers) fileOf(ctx context.Context, user, id uuid.UUID) (dbq.GetFileRow, error) {
	row, err := c.queries.GetFile(ctx, dbq.GetFileParams{ID: id, UserID: user})
	if errors.Is(err, sql.ErrNoRows) {
		return row, ErrCoverNotFound
	}

	if err != nil {
		return row, fmt.Errorf("looking the file up: %w", err)
	}

	return row, nil
}

// coverFile returns the one of files, with which a book is read, that has its cover, or nil if none can have it.
func coverFile(files []*dbq.ListFilesToNameRow) *dbq.ListFilesToNameRow {
	var (
		ebook *dbq.ListFilesToNameRow
		pdfs  []*dbq.ListFilesToNameRow
	)

	for _, file := range files {
		switch {
		case !facts.HasReader(file.Path):
		case file.Kind != string(layout.Ebook):
			pdfs = append(pdfs, file)
		case ebook == nil || compareEbooks(file, ebook) < 0:
			ebook = file
		}
	}

	if ebook == nil && len(pdfs) == 1 {
		return pdfs[0]
	}

	return ebook
}

// etagOf returns an ETag made of what tells one state of a file from another.
func etagOf(format string, parts ...any) string {
	sum := sha256.Sum256(fmt.Appendf(nil, format, parts...))

	return `"` + hex.EncodeToString(sum[:16]) + `"`
}
