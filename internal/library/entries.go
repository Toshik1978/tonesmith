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
	"time"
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
	// Read is what was read, whether it is corrected or not; for a book added by hand what the user wrote.
	Read EntryTexts
	// Corrected are the fields that show a correction: some of [FieldKind], [FieldTitle], [FieldPerson] and
	// [FieldDescription], in this order.
	Corrected []string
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
	// Unreachable are those of the libraries with its files that could not be reached, by name.
	Unreachable []UnreachableLibrary
}

// The fields of an entry that a user can correct, by their names in the API.
const (
	FieldKind        = "kind"
	FieldTitle       = "title"
	FieldPerson      = "person"
	FieldDescription = "description"
)

// EntryTexts are the kind of an entry and the texts about it.
type EntryTexts struct {
	Kind, Title, Person, Description string
}

// EntryFolder is a folder with files of an entry.
type EntryFolder struct {
	// LibraryID and Library are the ID and the name of the library.
	LibraryID uuid.UUID
	Library   string
	// PathInLibrary is relative to the folder of the library; empty for that folder.
	PathInLibrary string
	// Path is relative to the folder of the entry in this library; empty for that folder. It is the deepest one that
	// holds all files of the entry there, but never one below the folder that the layout gives a book or course, or
	// that a decision is about.
	Path string
	// Files are those directly in the folder, by name.
	Files []EntryFile
	// Places are what a decision about these files can be about.
	Places []EntryPlace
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
	// MissingSince is when a reading first did not find it any more, in UTC; nil while it is not missing.
	MissingSince *time.Time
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

	files, unreachable, err := e.filesOf(ctx, user, id)
	if err != nil {
		return Entry{}, err
	}

	choices, err := e.choicesAround(ctx, user, id)
	if err != nil {
		return Entry{}, err
	}

	isAlone, err := e.aloneIn(ctx, user, id, files, choices)
	if err != nil {
		return Entry{}, err
	}

	entry := Entry{
		ID: id, Kind: corrected(row.OwnKind, row.Kind), Title: corrected(row.OwnTitle, row.Title),
		Person: corrected(row.OwnPerson, row.Person), Description: corrected(row.OwnDescription, row.Description),
		Read:      EntryTexts{Kind: row.Kind, Title: row.Title, Person: row.Person, Description: row.Description},
		Corrected: correctedFields(row),
		Guessed:   row.Guessed && (row.OwnTitle == nil || (row.OwnPerson == nil && row.Person != "")),
		Shared:    row.OwnerID == nil, ByHand: row.ByHand, OwnPaper: row.Paper, Unreachable: unreachable,
	}

	isBook := entry.Kind == string(layout.Book)
	entry.Folders = foldersOf(files, choices, isBook, isAlone)

	readable := slices.ContainsFunc(entry.Folders, func(folder EntryFolder) bool {
		return slices.ContainsFunc(folder.Files, func(file EntryFile) bool { return file.ReadsBook })
	})
	entry.Paper = isBook && (row.Paper || !readable)

	return entry, nil
}

// filesOf returns the files of the entry id, and those of their libraries that cannot be reached.
func (e *Entries) filesOf(
	ctx context.Context, user, id uuid.UUID,
) ([]dbq.ListFilesOfEntryRow, []UnreachableLibrary, error) {
	files, err := e.queries.ListFilesOfEntry(ctx, dbq.ListFilesOfEntryParams{ID: id, UserID: user})
	if err != nil {
		return nil, nil, fmt.Errorf("listing the files of the entry: %w", err)
	}

	libraries, err := unreachableLibraries(ctx, e.queries, user)
	if err != nil {
		return nil, nil, err
	}

	var unreachable []UnreachableLibrary

	for _, one := range libraries {
		if slices.ContainsFunc(files, func(file dbq.ListFilesOfEntryRow) bool { return file.LibraryID == one.ID }) {
			unreachable = append(unreachable, one)
		}
	}

	return files, unreachable, nil
}

// choicesAround returns, by library, what was chosen for folders and files in the libraries of the entry id.
func (e *Entries) choicesAround(
	ctx context.Context, user, id uuid.UUID,
) (map[uuid.UUID]map[string]layout.Choice, error) {
	rows, err := e.queries.ListPlacementsAroundEntry(
		ctx,
		dbq.ListPlacementsAroundEntryParams{EntryID: id, UserID: user},
	)
	if err != nil {
		return nil, fmt.Errorf("listing the decisions around the entry: %w", err)
	}

	choices := make(map[uuid.UUID]map[string]layout.Choice)
	for _, row := range rows {
		if choices[row.LibraryID] == nil {
			choices[row.LibraryID] = make(map[string]layout.Choice)
		}

		choices[row.LibraryID][row.Path] = layout.Choice(row.Choice)
	}

	return choices, nil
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

// correctedFields returns the names of the fields that are corrected.
func correctedFields(row dbq.GetEntryRow) []string {
	var fields []string

	for _, field := range []struct {
		name       string
		correction *string
	}{
		{FieldKind, row.OwnKind},
		{FieldTitle, row.OwnTitle},
		{FieldPerson, row.OwnPerson},
		{FieldDescription, row.OwnDescription},
	} {
		if field.correction != nil {
			fields = append(fields, field.name)
		}
	}

	return fields
}

// foldersOf groups the files of an entry, which it sorts, by library and folder. isAlone is as for [addPlaces].
func foldersOf(
	files []dbq.ListFilesOfEntryRow,
	choices map[uuid.UUID]map[string]layout.Choice,
	isBook bool,
	isAlone func(folder libraryPlace) bool,
) []EntryFolder {
	tops := topFolders(files, choices)

	slices.SortFunc(files, func(a, b dbq.ListFilesOfEntryRow) int {
		return cmp.Or(
			compareNames(a.LibraryName, b.LibraryName),
			a.LibraryID.Compare(b.LibraryID),
			comparePaths(a.Path, b.Path),
		)
	})

	var folders []EntryFolder

	direct := foldersWithFiles(files)

	for i := range files {
		file, folder := &files[i], folderOf(files[i].Path)
		if i == 0 || files[i-1].LibraryID != file.LibraryID || folderOf(files[i-1].Path) != folder {
			folders = append(folders, EntryFolder{
				LibraryID: file.LibraryID, Library: file.LibraryName, PathInLibrary: folder,
				Path: strings.TrimPrefix(strings.TrimPrefix(folder, tops[file.LibraryID]), "/"),
			})
		}

		last := &folders[len(folders)-1]
		last.Files = append(last.Files, EntryFile{
			ID: file.ID, Name: path.Base(file.Path), Kind: file.Kind, Size: file.Size, Title: file.Title,
			Tuning: file.Tuning, MissingSince: inUTC(file.MissingSince),
			ReadsBook: isBook && readsBook(file, choices[file.LibraryID], tops[file.LibraryID]),
		})

		addPlaces(folders, file, choices[file.LibraryID], direct, isAlone)
	}

	return folders
}

// readsBook reports whether a book can be read with one of its files: an e-book, or a PDF directly in the folder of the
// book. That is the one that the layout or a decision made the book, or else top. A PDF that was joined to the book
// came with it.
func readsBook(file *dbq.ListFilesOfEntryRow, choices map[string]layout.Choice, top string) bool {
	if file.Kind == string(layout.Ebook) {
		return true
	}

	if !strings.EqualFold(path.Ext(file.Path), ".pdf") ||
		choices[layout.DecidedBy(file.Path, choices)] == layout.Joined {
		return false
	}

	folder, placed := startFolder(file.Path, choices)
	if !placed {
		folder = top
	}

	return folderOf(file.Path) == folder
}

// topFolders returns the folder of an entry in each library: the deepest one that holds all of these files there, but
// never one below the folder that the layout gives a book or course, or that a decision is about.
func topFolders(
	files []dbq.ListFilesOfEntryRow, choices map[uuid.UUID]map[string]layout.Choice,
) map[uuid.UUID]string {
	tops := make(map[uuid.UUID]string)

	for i := range files {
		top, known := tops[files[i].LibraryID]
		start, _ := startFolder(files[i].Path, choices[files[i].LibraryID])

		if !known {
			top = start
		}

		for top != "" && start != top && !strings.HasPrefix(start, top+"/") {
			top = folderOf(top)
		}

		tops[files[i].LibraryID] = top
	}

	return tops
}

// startFolder returns the folder of the book or course that a file has by a decision or by the layout, or else the one
// that it lies in, and whether the file has a place at all.
func startFolder(file string, choices map[string]layout.Choice) (folder string, placed bool) {
	filing := layout.File([]string{file}, choices)

	for decided := range filing.Placed {
		if decided != file {
			return decided, true
		}
	}

	for _, entry := range filing.Entries {
		if entry.Key != file { // A file that stands for itself is its own key.
			return entry.Key, true
		}
	}

	return folderOf(file), len(filing.Placed)+len(filing.Entries) > 0
}

// folderOf returns the folder of a path; empty at the top of the library.
func folderOf(name string) string {
	return name[:max(strings.LastIndexByte(name, '/'), 0)]
}

// comparePaths orders files by folder and then by name. Folders are compared part by part, so that what is in a folder
// comes before the folder's neighbours.
func comparePaths(a, b string) int {
	return cmp.Or(
		slices.CompareFunc(strings.Split(folderOf(a), "/"), strings.Split(folderOf(b), "/"), compareNames),
		compareNames(path.Base(a), path.Base(b)),
	)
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
