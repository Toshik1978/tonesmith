package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"path"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// ErrFileNotFound is returned for an ID that names no file, and likewise for a file that the user may not reach, so
// that the answer does not tell that it is there.
var ErrFileNotFound = errors.New("library: no such file")

// ErrFileMissing is returned for a file that the user may see but that cannot be opened now: it is not in its folder
// any more, or the folder cannot be reached.
var ErrFileMissing = errors.New("library: file is missing")

// OpenFile is a file of a library that is open for reading. Whoever gets it closes its Content.
type OpenFile struct {
	// Name is that of the file, with its ending and without a folder.
	Name string
	// ModTime is when the file was last changed.
	ModTime time.Time
	// Content is what is in it. The errors of its Read can name the file, so they must not be logged as they are.
	Content io.ReadSeekCloser
}

// Files opens the files of the libraries for those who may see them. It is safe for concurrent use.
type Files struct {
	db    *store.DB
	roots []string
}

// NewFiles returns a Files service on db. Roots are the folders, as absolute paths, that the operator opened; nothing
// outside them is opened.
func NewFiles(db *store.DB, roots []string) *Files {
	return &Files{db: db, roots: roots}
}

// Open opens the file id for reading, one without an entry too. It returns [ErrFileNotFound] for one that is neither
// the user's nor shared, and [ErrFileMissing] for one that cannot be opened. The folder decides that, not what the last
// reading found: a file that is there again is opened.
func (f *Files) Open(ctx context.Context, user, id uuid.UUID) (OpenFile, error) {
	row, err := dbq.New(f.db).GetFile(ctx, dbq.GetFileParams{ID: id, UserID: user})
	if errors.Is(err, sql.ErrNoRows) {
		return OpenFile{}, ErrFileNotFound
	}

	if err != nil {
		return OpenFile{}, fmt.Errorf("looking the file up: %w", err)
	}

	// The causes of the errors below are dropped, as they name the folder or the file.
	folder, err := openFolder(f.roots, row.LibraryPath)
	if err != nil {
		return OpenFile{}, ErrFileMissing
	}
	defer folder.Close() // The file stays open without it.

	content, info, err := folder.OpenFile(row.Path)
	if err != nil {
		return OpenFile{}, ErrFileMissing
	}

	return OpenFile{Name: path.Base(row.Path), ModTime: info.ModTime(), Content: content}, nil
}
