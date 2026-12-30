package library

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// ErrEntryNotFound is returned for an ID that names no entry, and likewise for an entry that the user may not reach, so
// that the answer does not tell that it is there.
var ErrEntryNotFound = errors.New("library: no such entry")

// Entry is what a user has: a book or course with everything that belongs to it, or a single tab, track, video or
// document.
type Entry struct {
	ID uuid.UUID
	// Kind, Title, Person and Description are the corrections of the user, or else what was read.
	Kind, Title, Person, Description string
	// Guessed says that some of Title and Person was only taken from a name.
	Guessed bool
	// Shared says that every user sees it.
	Shared bool
	// ByHand says that the user added it as a paper book, without a file.
	ByHand bool
	// Paper says that it is a book on paper: one without a file to read it with, or of which the user owns a paper
	// copy.
	Paper bool
	// OwnPaper says that the user said that they own a paper copy.
	OwnPaper bool
	// Folders are those that hold its files, by library and path.
	Folders []EntryFolder
}

// EntryFolder is a folder with files of an entry.
type EntryFolder struct {
	// Library is the name of the library.
	Library string
	// Path is relative to the folder of the entry in this library; empty for that folder. It is the deepest one that
	// holds all files of the entry there, but never one below the folder that the layout gives a book or course.
	Path string
	// Files are those directly in the folder, by name.
	Files []EntryFile
}

// EntryFile is a file of an entry.
type EntryFile struct {
	ID uuid.UUID
	// Name is that of the file, with its ending and without a folder.
	Name string
	// Kind is that of the file.
	Kind string
	// Size is in bytes.
	Size int64
	// Title and Tuning are what the file itself says; empty when it does not.
	Title, Tuning string
	// Missing says that the last reading did not find it any more.
	Missing bool
	// ReadsBook says that the entry is a book that can be read with this file.
	ReadsBook bool
}

// Entries shows what a user may see, what is theirs and what is shared, and changes what they may change: what is
// theirs, and for an administrator what is shared. It is safe for concurrent use.
type Entries struct {
	db      *store.DB
	queries *dbq.Queries
}

// NewEntries returns an Entries service on db.
func NewEntries(db *store.DB) *Entries {
	return &Entries{db: db, queries: dbq.New(db)}
}

// Entry returns the entry id with all its files, those that are missing included. It returns [ErrEntryNotFound] for one
// that is neither the user's nor shared.
func (e *Entries) Entry(ctx context.Context, user, id uuid.UUID) (Entry, error) {
	row, err := e.lookUp(ctx, user, id)
	if err != nil {
		return Entry{}, err
	}

	files, err := e.queries.ListFilesOfEntry(ctx, dbq.ListFilesOfEntryParams{ID: id, UserID: user})
	if err != nil {
		return Entry{}, fmt.Errorf("listing the files of the entry: %w", err)
	}

	entry := Entry{
		ID: id, Kind: corrected(row.OwnKind, row.Kind), Title: corrected(row.OwnTitle, row.Title),
		Person: corrected(row.OwnPerson, row.Person), Description: corrected(row.OwnDescription, row.Description),
		Guessed: row.Guessed && (row.OwnTitle == nil || (row.OwnPerson == nil && row.Person != "")),
		Shared:  row.OwnerID == nil, ByHand: row.ByHand, OwnPaper: row.Paper,
	}

	isBook := entry.Kind == string(layout.Book)
	entry.Folders = foldersOf(files, isBook)

	readable := slices.ContainsFunc(entry.Folders, func(folder EntryFolder) bool {
		return slices.ContainsFunc(folder.Files, func(file EntryFile) bool { return file.ReadsBook })
	})
	entry.Paper = isBook && (row.Paper || !readable)

	return entry, nil
}

// lookUp returns the row of the entry id, or [ErrEntryNotFound] for one that is neither the user's nor shared.
func (e *Entries) lookUp(ctx context.Context, user, id uuid.UUID) (dbq.GetEntryRow, error) {
	row, err := e.queries.GetEntry(ctx, dbq.GetEntryParams{ID: id, UserID: user})
	if errors.Is(err, sql.ErrNoRows) {
		return dbq.GetEntryRow{}, ErrEntryNotFound
	}

	if err != nil {
		return dbq.GetEntryRow{}, fmt.Errorf("looking the entry up: %w", err)
	}

	return row, nil
}

// corrected returns the correction, or without one what was read.
func corrected(correction *string, read string) string {
	if correction != nil {
		return *correction
	}

	return read
}

// foldersOf groups the files of an entry, which it sorts, by library and folder.
func foldersOf(files []dbq.ListFilesOfEntryRow, isBook bool) []EntryFolder {
	tops := topFolders(files)

	slices.SortFunc(files, func(a, b dbq.ListFilesOfEntryRow) int {
		return cmp.Or(
			compareNames(a.LibraryName, b.LibraryName),
			a.LibraryID.Compare(b.LibraryID),
			// Part by part, so that what is in a folder comes before the folder's neighbours.
			slices.CompareFunc(
				strings.Split(folderOf(a.Path), "/"), strings.Split(folderOf(b.Path), "/"), compareNames,
			),
			compareNames(path.Base(a.Path), path.Base(b.Path)),
		)
	})

	var folders []EntryFolder

	for i := range files {
		file, folder := &files[i], folderOf(files[i].Path)
		if i == 0 || files[i-1].LibraryID != file.LibraryID || folderOf(files[i-1].Path) != folder {
			folders = append(folders, EntryFolder{
				Library: file.LibraryName,
				Path:    strings.TrimPrefix(strings.TrimPrefix(folder, tops[file.LibraryID]), "/"),
			})
		}

		last := &folders[len(folders)-1]
		isPDF := strings.EqualFold(path.Ext(file.Path), ".pdf")
		last.Files = append(last.Files, EntryFile{
			ID: file.ID, Name: path.Base(file.Path), Kind: file.Kind, Size: file.Size, Title: file.Title,
			Tuning: file.Tuning, Missing: file.Missing,
			ReadsBook: isBook && (file.Kind == string(layout.Ebook) || (isPDF && last.Path == "")),
		})
	}

	return folders
}

// topFolders returns the folder of an entry in each library: the deepest one that holds all of these files there, but
// never one below the folder that the layout gives a book or course.
func topFolders(files []dbq.ListFilesOfEntryRow) map[uuid.UUID]string {
	tops := make(map[uuid.UUID]string)

	for i := range files {
		top, known := tops[files[i].LibraryID]
		if !known {
			top = startFolder(files[i].Path)
		}

		for top != "" && !strings.HasPrefix(files[i].Path, top+"/") {
			top = folderOf(top)
		}

		tops[files[i].LibraryID] = top
	}

	return tops
}

// startFolder returns the folder of the book or course that a file has by the layout, or else the one that it lies in.
func startFolder(file string) string {
	for _, entry := range layout.File([]string{file}).Entries {
		if entry.Key != file { // A file that stands for itself is its own key.
			return entry.Key
		}
	}

	return folderOf(file)
}

// folderOf returns the folder of a path; empty at the top of the library.
func folderOf(name string) string {
	return name[:max(strings.LastIndexByte(name, '/'), 0)]
}

// compareNames orders names without regard to case, and the numbers in them by their value. Names that are equal so far
// are ordered by their bytes, so that only the same name is equal.
func compareNames(a, b string) int {
	const digits = "0123456789"

	restA, restB := strings.ToLower(a), strings.ToLower(b)
	for restA != "" && restB != "" {
		afterA, afterB := strings.TrimLeft(restA, digits), strings.TrimLeft(restB, digits)
		if len(afterA) == len(restA) || len(afterB) == len(restB) { // Not a number in both.
			if restA[0] != restB[0] {
				return cmp.Compare(restA[0], restB[0])
			}

			restA, restB = restA[1:], restB[1:]

			continue
		}

		// Without leading zeros the longer number is the larger one.
		numberA := strings.TrimLeft(restA[:len(restA)-len(afterA)], "0")
		numberB := strings.TrimLeft(restB[:len(restB)-len(afterB)], "0")

		if order := cmp.Or(cmp.Compare(len(numberA), len(numberB)), cmp.Compare(numberA, numberB)); order != 0 {
			return order
		}

		restA, restB = afterA, afterB
	}

	return cmp.Or(cmp.Compare(len(restA), len(restB)), cmp.Compare(a, b))
}
