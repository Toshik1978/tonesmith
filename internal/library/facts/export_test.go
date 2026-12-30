package facts

import (
	"context"
	"io"

	"github.com/Toshik1978/ebook"
)

// TabLimited is Tab with a limit of the score that a test can reach quickly.
func TabLimited(r io.ReaderAt, size, limit int64) (Facts, error) {
	return tab(r, size, limit)
}

// ReadersOfBooks returns readers that read the metadata of e-books and PDFs with read, which can fail in ways that no
// file makes the real one fail.
func ReadersOfBooks(read func(context.Context, ebook.Source) (ebook.Metadata, error)) *Readers {
	readers := NewReaders()
	readers.metadata = read

	return readers
}
