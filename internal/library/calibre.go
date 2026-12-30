package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Toshik1978/ebook"
	"github.com/Toshik1978/ebook/calibre"

	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/library/scan"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// The functions in this file ask Calibre what it knows of a library: its tags, and its books with one tag. No other
// file knows the module that reads the database. Its errors can hold names, so only their kinds leave this file. What
// it says about files is not trusted: they are looked for through the folder of the library, which nothing leads out
// of.

const (
	// databaseName is the file by which a folder is a library of Calibre.
	databaseName = "metadata.db"
	// tagsTimeout bounds what an administrator waits for the tags, and shelfTimeout what a reading waits for the books.
	// A damaged database can keep a listing running.
	tagsTimeout, shelfTimeout = 20 * time.Second, time.Minute
	// unknownTitle is the title of a book that has none, as Calibre itself shows it.
	unknownTitle = "Unknown"
)

// These errors hold no text of the database.
var (
	errCalibreDamaged    = errors.New("the database of Calibre is damaged")
	errCalibreTooLarge   = errors.New("the database of Calibre is too large")
	errCalibreNeedsWrite = errors.New("the database of Calibre must be opened in Calibre once")
	errCalibreTooSlow    = errors.New("the database of Calibre takes too long to read")
)

// Tag is a tag of a library of Calibre.
type Tag struct {
	// Name is exactly as Calibre has it.
	Name string
	// Books is how many books have it.
	Books int
}

// shelf is what a library of Calibre has, for one tag.
type shelf struct {
	// fingerprint is that of the database, and isUnchanged says that the last reading stored it; nothing else is known
	// then.
	fingerprint string
	isUnchanged bool
	// tagged are the books with the tag, in the order in which Calibre got them.
	tagged []shelved
	// known has the UUID of every book, with whether the book has the tag.
	known map[string]bool
	// listing has the files of the tagged books that are there.
	listing scan.Listing
	// skipped counts the books that cannot be stored, and absent has the files that are not there.
	skipped int
	absent  []string
}

// shelved is a book of Calibre with the names that an entry gets from it.
type shelved struct {
	uuid                       string
	title, person, description string
	files                      []string
}

// isWhole reports whether everything that Calibre names could be read. Else the next reading looks for it again, as
// nothing in the database tells when a file arrives.
func (s *shelf) isWhole() bool { return len(s.absent) == 0 && len(s.listing.Unread) == 0 }

// hasDatabase reports whether folder holds the database of a library of Calibre. One that is a link counts as none, for
// it can lead out of the folder, and Calibre makes no such link.
func hasDatabase(folder *scan.Folder) bool {
	_, err := folder.Stat(databaseName)

	return err == nil
}

// holdsCalibre reports whether the folder at name holds a library of Calibre.
func holdsCalibre(name string) bool {
	folder, err := scan.Open(name)
	if err != nil {
		return false
	}
	defer folder.Close()

	return hasDatabase(folder)
}

// kindToConnect returns the kind of the library that the folder at name is, for which tag must be one of its tags, or
// empty for a plain folder. Else it returns [ErrInvalidTag] or [ErrCalibreUnreadable].
func kindToConnect(ctx context.Context, name, tag string) (string, error) {
	switch {
	case holdsCalibre(name):
		return KindCalibre, requireTag(ctx, name, tag)
	case tag != "":
		return "", ErrInvalidTag
	}

	return KindFolder, nil
}

// requireTag returns [ErrInvalidTag] unless a book of the library of Calibre at name has tag.
func requireTag(ctx context.Context, name, tag string) error {
	tags, err := tagsIn(ctx, name)
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(tags, func(known Tag) bool { return known.Name == tag }) {
		return ErrInvalidTag
	}

	return nil
}

// tagsIn returns the tags of the library of Calibre at name, whose links are resolved, by their names, or
// [ErrCalibreUnreadable].
func tagsIn(ctx context.Context, name string) ([]Tag, error) {
	limited, cancel := context.WithTimeout(ctx, tagsTimeout)
	defer cancel()

	folder, err := scan.Open(name)
	if err != nil {
		return nil, ErrCalibreUnreadable
	}
	defer folder.Close()

	books, err := booksIn(limited, folder, name)

	switch {
	case ctx.Err() != nil:
		return nil, fmt.Errorf("listing the tags of Calibre: %w", ctx.Err())
	case err != nil:
		return nil, ErrCalibreUnreadable
	}

	counts := make(map[string]int)

	for i := range books {
		slices.Sort(books[i].Tags)

		for _, tag := range slices.Compact(books[i].Tags) {
			if tag != "" && isStorable(tag) {
				counts[tag]++
			}
		}
	}

	tags := make([]Tag, 0, len(counts))
	for _, tag := range slices.SortedFunc(maps.Keys(counts), compareNames) {
		tags = append(tags, Tag{Name: tag, Books: counts[tag]})
	}

	return tags, nil
}

// fingerprintOf returns what changes with every change of the database in folder, whose path is name. Its errors are as
// those of [booksIn].
func fingerprintOf(ctx context.Context, folder *scan.Folder, name string) (string, error) {
	if !hasDatabase(folder) {
		return "", scan.ErrUnreachable
	}

	fingerprint, err := calibre.Fingerprint(ctx, name)

	return fingerprint, kindOfError(ctx, err)
}

// booksIn returns the books of the library of Calibre in folder, whose path is name. It returns [scan.ErrUnreachable]
// when there is none or Calibre is writing to it, which passes by itself.
func booksIn(ctx context.Context, folder *scan.Folder, name string) ([]calibre.Book, error) {
	if !hasDatabase(folder) {
		return nil, scan.ErrUnreachable
	}

	books, err := calibre.List(ctx, name)

	return books, kindOfError(ctx, err)
}

// kindOfError returns an error without names for err, which the module returned for a call with ctx.
func kindOfError(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errCalibreTooSlow
	case ctx.Err() != nil:
		return fmt.Errorf("asking Calibre: %w", ctx.Err())
	case errors.Is(err, calibre.ErrNeedsWrite):
		return errCalibreNeedsWrite
	case errors.Is(err, ebook.ErrMalformed):
		return errCalibreDamaged
	case errors.Is(err, ebook.ErrTooLarge):
		return errCalibreTooLarge
	default: // not there, in use, or not to be read
		return scan.ErrUnreachable
	}
}

// shelve returns what books, all those of the library in folder, have for the tag. Of two books with one UUID the first
// counts.
func shelve(folder *scan.Folder, books []calibre.Book, tag string) shelf {
	found := shelf{known: make(map[string]bool, len(books))}
	isListed := make(map[string]bool)

	for i := range books {
		book := &books[i]

		switch hasTag := slices.Contains(book.Tags, tag); {
		case !hasTag:
			if !found.known[book.UUID] { // Another book with this UUID can have the tag.
				found.known[book.UUID] = false
			}
		case book.UUID == "" || !isStorable(book.UUID) || found.known[book.UUID]:
			found.skipped++
		default:
			found.known[book.UUID] = true
			found.tagged = append(found.tagged, found.place(folder, book, isListed))
		}
	}

	return found
}

// place returns book with those of its formats that are in folder. A file that isListed has is of an earlier book.
func (s *shelf) place(folder *scan.Folder, book *calibre.Book, isListed map[string]bool) shelved {
	placed := namedByCalibre(book)

	for _, format := range book.Formats {
		if !isListed[format.Path] && s.list(folder, format.Path) {
			isListed[format.Path] = true
			placed.files = append(placed.files, format.Path)
		}
	}

	slices.Sort(placed.files)

	return placed
}

// list looks in folder for the file that Calibre has at name, and reports whether it is there.
func (s *shelf) list(folder *scan.Folder, name string) bool {
	if !isStorable(name) || !filepath.IsLocal(name) || path.Clean(name) != name {
		s.skipped++

		return false
	}

	file, err := folder.Stat(name)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.absent = append(s.absent, name)
	case err != nil:
		s.listing.Unread = append(s.listing.Unread, name)
		s.listing.Skipped++
	default:
		s.listing.Files = append(s.listing.Files, file)
	}

	return err == nil
}

// namedByCalibre returns book with the texts that an entry shows, and no files.
func namedByCalibre(book *calibre.Book) shelved {
	authors := make([]string, 0, len(book.Authors))

	for _, author := range book.Authors {
		if name := facts.Clean(strings.ReplaceAll(author.Name, "|", ",")); name != "" {
			authors = append(authors, name)
		}
	}

	return shelved{
		uuid: book.UUID, title: cmp.Or(facts.Clean(book.Title), unknownTitle),
		person: facts.Clean(strings.Join(authors, ", ")), description: facts.PlainText(book.Description),
	}
}

// isStorable reports whether the database takes text as it is.
func isStorable(text string) bool { return utf8.ValidString(text) && !strings.Contains(text, "\x00") }

// readShelf returns what the library row in folder has.
func readShelf(ctx context.Context, folder *scan.Folder, row dbq.Library) (shelf, error) {
	limited, cancel := context.WithTimeout(ctx, shelfTimeout)
	defer cancel()

	// Before the books: what changes in between is then read the next time.
	fingerprint, err := fingerprintOf(limited, folder, row.Path)
	if err != nil || fingerprint == row.Fingerprint {
		return shelf{fingerprint: fingerprint, isUnchanged: true}, err
	}

	books, err := booksIn(limited, folder, row.Path)
	if err != nil {
		return shelf{}, err
	}

	found := shelve(folder, books, row.Tag)
	found.fingerprint = fingerprint

	return found, nil
}
