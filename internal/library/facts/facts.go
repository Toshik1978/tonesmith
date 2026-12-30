// Package facts reads what a file says about itself. It logs nothing, and its errors carry neither a name nor any
// content of a file.
package facts

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"
	"unicode/utf8"
)

// ErrUnreadable means that a file is damaged or locked, so that nothing can be read from it.
var ErrUnreadable = errors.New("file is damaged or locked")

// Version is the version of the readers, those of the module for books included. It rises when one is added or finds
// more, so that files are read again: ownVersion with a change of the readers here, the rest with that module.
const Version = ownVersion*1000 + bookVersion

const ownVersion = 2

// maxName bounds a title and a name of a person, in characters.
const maxName = 500

// Facts is what a file says about itself. A field is empty when the file does not say.
type Facts struct {
	Title  string
	Person string // the artist or the author
	Tuning string // note names from the lowest string up
	// Description is plain text of a few paragraphs, each in a line of its own.
	Description string
}

// HasReader reports whether there is a reader for a file, by the ending of its name in any case.
func HasReader(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".gp", ".mp3", ".epub", ".mobi", ".azw3", ".fb2", ".pdf":
		return true
	default:
		return false
	}
}

// Read reads the facts of the file with that name and size. One without a reader says nothing. A file that is damaged
// or locked is [ErrUnreadable], and so is one on which the reader crashed, as a [CrashError]; any other error is one of
// reading it, or tells that ctx is done.
func (r *Readers) Read(ctx context.Context, name string, content io.ReaderAt, size int64) (Facts, error) {
	switch {
	case !HasReader(name):
		return Facts{}, nil
	case strings.EqualFold(path.Ext(name), ".gp"):
		return Tab(content, size)
	case strings.EqualFold(path.Ext(name), ".mp3"):
		return Track(content, size)
	default:
		return r.bookFacts(ctx, name, content, size)
	}
}

// Clean makes a text of a file fit to be stored and shown: valid UTF-8 without NUL, which the database refuses, with
// single spaces, and not longer than a name can sensibly be.
func Clean(text string) string {
	text = strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\x00", "")
	text = strings.Join(strings.Fields(text), " ")

	if utf8.RuneCountInString(text) > maxName {
		text = strings.TrimSpace(string([]rune(text)[:maxName]))
	}

	return text
}
