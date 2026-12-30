// Package facts reads what a file says about itself. It logs nothing, and its errors carry neither a name nor any
// content of a file.
package facts

import (
	"errors"
	"io"
	"path"
	"strings"
	"unicode/utf8"
)

// ErrUnreadable means that a file is damaged or locked, so that nothing can be read from it.
var ErrUnreadable = errors.New("file is damaged or locked")

// Version is the version of the readers. It rises when one is added or finds more, so that files are read again.
const Version = 1

// maxName bounds a title and a name of a person, in characters.
const maxName = 500

// Facts is what a file says about itself. A field is empty when the file does not say.
type Facts struct {
	Title  string
	Person string // the artist or the author
	Tuning string // note names from the lowest string up
}

// Reader reads the facts of a file of the given size. A file that is damaged or locked is [ErrUnreadable]; any other
// error is one of reading it.
type Reader func(r io.ReaderAt, size int64) (Facts, error)

// ReaderOf returns the reader for a file by the ending of its name, in any case, or nil if there is none for it.
func ReaderOf(name string) Reader {
	switch strings.ToLower(path.Ext(name)) {
	case ".gp":
		return Tab
	case ".mp3":
		return Track
	default:
		return nil
	}
}

// clean makes a text of a file fit to be stored and shown: valid UTF-8 without NUL, which the database refuses, with
// single spaces, and not longer than a name can sensibly be.
func clean(text string) string {
	text = strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\x00", "")
	text = strings.Join(strings.Fields(text), " ")

	if utf8.RuneCountInString(text) > maxName {
		text = strings.TrimSpace(string([]rune(text)[:maxName]))
	}

	return text
}
