// Package scan walks a connected folder, gives each of its files an identity, and adds a new file. Only that, in
// write.go, writes into a folder, and never changes what is there. The package logs nothing and knows no database. Its
// errors can hold names of files, so they must not be logged.
package scan

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// ErrUnreachable means that the folder is gone or cannot be opened or listed.
var ErrUnreachable = errors.New("folder cannot be opened")

// errNotRegular is returned for a folder, a link, a pipe or the like where a file was expected.
var errNotRegular = errors.New("not a regular file")

// identityPart is how much of the start and of the end of a file its identity reads.
const identityPart = 64 << 10

// File is a file as a walk found it.
type File struct {
	Path    string    // relative to the folder, with forward slashes
	Size    int64     // in bytes
	ModTime time.Time // cut to microseconds, which is what the database keeps
}

// Listing is what a walk found.
type Listing struct {
	Files []File
	// Unread are the folders and files that are there but could not be read. Nothing is known about them or about
	// what lies below them, so a file known from before that is one of them, or lies below one, is not gone.
	Unread []string
	// Skipped counts what was left out although it should have been listed: the unread, and the names that are not
	// valid UTF-8, which the database cannot store.
	Skipped int
	// Unfinished are the files with a name that [Folder.Add] gives while a file comes in. They are no files of the
	// folder, and are neither in Files nor counted.
	Unfinished []string
}

// Folder is a connected folder that is open. Nothing outside it can be reached through it.
type Folder struct {
	root *os.Root
}

// Open opens the folder at dir. A folder that is gone or cannot be opened or listed is ErrUnreachable.
func Open(dir string) (*Folder, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}

	return &Folder{root: root}, nil
}

// Close releases the folder.
func (f *Folder) Close() error {
	if err := f.root.Close(); err != nil {
		return fmt.Errorf("close folder: %w", err)
	}

	return nil
}

// Walk lists the regular files of the folder. Files and folders whose names begin with an underscore or a dot are
// ignored, and so are links, wherever they lead. What cannot be read does not end the walk.
func (f *Folder) Walk(ctx context.Context) (Listing, error) {
	var listing Listing

	err := fs.WalkDir(f.root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case path == ".":
			if err != nil {
				return fmt.Errorf("%w: %w", ErrUnreachable, err)
			}

			return nil
		case err != nil: // a folder that could not be listed; it is noted and the walk goes on
			listing.unread(path)

			return nil //nolint:nilerr // one folder that cannot be read does not end the walk
		}

		return f.visit(&listing, path, entry)
	})
	if err != nil {
		return Listing{}, fmt.Errorf("walk folder: %w", err)
	}

	return listing, nil
}

// Stat returns the file at path as a walk would list it. When no regular file is there, such as when it is a link, the
// error is [fs.ErrNotExist].
func (f *Folder) Stat(path string) (File, error) {
	info, err := f.root.Lstat(path)

	switch {
	case errors.Is(err, syscall.ENOTDIR), err == nil && !info.Mode().IsRegular():
		return File{}, fs.ErrNotExist
	case err != nil:
		return File{}, fmt.Errorf("stat file: %w", err)
	}

	return File{Path: path, Size: info.Size(), ModTime: info.ModTime().Truncate(time.Microsecond)}, nil
}

// OpenFile opens the file at path for reading and returns it with what is known about it. The caller closes it.
// Like a walk, it takes only a regular file, no link to one.
func (f *Folder) OpenFile(path string) (*os.File, fs.FileInfo, error) {
	// Before it is opened: opening a pipe waits for somebody who writes into it.
	found, err := f.root.Lstat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("stat file: %w", err)
	}

	if !found.Mode().IsRegular() {
		return nil, nil, errNotRegular
	}

	file, err := f.root.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open file: %w", err)
	}

	info, err := file.Stat()
	if err != nil {
		return nil, nil, fmt.Errorf("stat file: %w", errors.Join(err, file.Close()))
	}

	return file, info, nil
}

// Identity is a SHA-256 of the size of the file at path and of its first and last 64 KiB, which recognises the file
// under another name without reading all of it. A file of up to 128 KiB is read as a whole.
func (f *Folder) Identity(path string) ([]byte, error) {
	file, info, err := f.OpenFile(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	size := info.Size()
	head := min(size, identityPart)
	tail := max(head, size-identityPart)

	hash := sha256.New()
	hash.Write(binary.BigEndian.AppendUint64(nil, uint64(size))) //nolint:gosec // a size is not negative

	// CopyN fails when the file has become shorter meanwhile.
	for _, part := range []*io.SectionReader{
		io.NewSectionReader(file, 0, head),
		io.NewSectionReader(file, tail, size-tail),
	} {
		if _, err := io.CopyN(hash, part, part.Size()); err != nil {
			return nil, fmt.Errorf("read file: %w", err)
		}
	}

	return hash.Sum(nil), nil
}

// visit adds what a walk came to, a file or a folder below the connected one, to the listing.
func (f *Folder) visit(listing *Listing, path string, entry fs.DirEntry) error {
	name := entry.Name()
	ignored := strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".")

	switch {
	case isUnfinished(name) && entry.Type().IsRegular():
		listing.Unfinished = append(listing.Unfinished, path)
	case ignored:
	case !utf8.ValidString(name):
		listing.Skipped++
	case entry.Type().IsRegular():
		// Through the root, not by entry.Info, which would look the file up by the whole path of the folder.
		file, err := f.Stat(path)
		if err != nil {
			listing.unread(path)
		} else {
			listing.Files = append(listing.Files, file)
		}

		return nil
	default: // a folder to go into, or a link, a pipe or the like, which WalkDir does not follow
		return nil
	}

	if entry.IsDir() {
		return fs.SkipDir
	}

	return nil
}

func (l *Listing) unread(path string) {
	l.Unread = append(l.Unread, path)
	l.Skipped++
}
