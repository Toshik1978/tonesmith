package facts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Toshik1978/ebook"
)

const (
	// bookVersion is the version of the readers of the module.
	bookVersion = ebook.ReaderVersion
	// bookTime bounds the reading of one e-book or PDF, which takes far less for an honest one.
	bookTime = time.Minute
)

// errSource says that a book could not be read. It has no cause, as that can name the file.
var errSource = errors.New("book could not be read")

// Readers reads what files say. It reads one e-book or PDF at a time, whoever asks, as a crafted one can take gigabytes
// of memory: a process has one Readers. It is safe for concurrent use.
type Readers struct {
	book     chan struct{} // holds one value while a book is read
	metadata func(context.Context, ebook.Source) (ebook.Metadata, error)
}

// NewReaders returns the readers of all kinds of files.
func NewReaders() *Readers {
	return &Readers{book: make(chan struct{}, 1), metadata: ebook.ReadMetadata}
}

// CrashError means that a reader crashed on the content of a file. It is an [ErrUnreadable] and holds nothing of the
// file, so it can be logged.
type CrashError struct {
	// Format is the kind of file, such as "epub".
	Format string
	// Operation is what was read: "metadata" or "cover".
	Operation string
}

func (e *CrashError) Error() string {
	return "reader of " + e.Format + " crashed on the " + e.Operation
}

// Unwrap returns [ErrUnreadable].
func (*CrashError) Unwrap() error { return ErrUnreadable }

// Cover returns the image that the e-book or PDF with that name and size has as its cover, or nil if it has none. The
// bytes are those of the file and need not be an image. Its errors are those of [Readers.Read].
func (r *Readers) Cover(ctx context.Context, name string, content io.ReaderAt, size int64) ([]byte, error) {
	var cover []byte

	err := r.readBook(ctx, name, content, size, func(ctx context.Context, book ebook.Source) (err error) {
		cover, err = ebook.ReadCover(ctx, book)

		return err //nolint:wrapcheck // readBook tells its kinds apart
	})

	return cover, err
}

// bookFacts reads the facts of an e-book or PDF.
func (r *Readers) bookFacts(ctx context.Context, name string, content io.ReaderAt, size int64) (Facts, error) {
	var said ebook.Metadata

	err := r.readBook(ctx, name, content, size, func(ctx context.Context, book ebook.Source) (err error) {
		said, err = r.metadata(ctx, book)

		return err
	})
	if err != nil {
		return Facts{}, err
	}

	facts := Facts{Title: Clean(said.Title), Description: PlainText(said.Description)}
	if isByProgram(facts.Title) {
		return Facts{Description: facts.Description}, nil
	}

	authors := make([]string, 0, len(said.Authors))
	for _, author := range said.Authors {
		if author = Clean(author); author != "" {
			authors = append(authors, author)
		}
	}

	facts.Person = Clean(strings.Join(authors, ", "))

	return facts, nil
}

// readBook calls read with a book when no other one is being read.
func (r *Readers) readBook(
	ctx context.Context,
	name string,
	content io.ReaderAt,
	size int64,
	read func(context.Context, ebook.Source) error,
) error {
	select {
	case r.book <- struct{}{}:
		defer func() { <-r.book }()
	case <-ctx.Done():
		return fmt.Errorf("waiting to read a book: %w", ctx.Err())
	}

	limited, cancel := context.WithTimeout(ctx, bookTime)
	defer cancel()

	// The ending tells the format, and the rest of the name is nothing to the reader.
	err := read(limited, ebook.Source{Name: "book" + path.Ext(name), R: content, Size: size})
	if err == nil {
		return nil
	}

	crash, isCrash := errors.AsType[*ebook.PanicError](err)

	// The texts of these errors can hold names and pieces of the book, so none is passed on.
	switch {
	case isCrash:
		return &CrashError{Format: string(crash.Format), Operation: crash.Op}
	case ctx.Err() != nil:
		return fmt.Errorf("reading a book: %w", ctx.Err())
	case errors.Is(err, ebook.ErrSourceIO):
		return errSource
	default:
		return ErrUnreadable
	}
}

// isByProgram reports whether a title was written by a program that knew no better, and not by a person. Whoever such a
// file names as its author is seldom the one of the book, either.
func isByProgram(title string) bool {
	title = strings.ToLower(title)

	return title == "untitled" || strings.HasPrefix(title, "microsoft word - ") ||
		slices.Contains([]string{".doc", ".docx", ".indd", ".qxd", ".pdf", ".tex", ".rtf"}, path.Ext(title))
}
