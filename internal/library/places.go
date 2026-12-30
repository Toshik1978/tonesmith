package library

import (
	"context"
	"fmt"
	"slices"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// EntryPlace is what [Placements.Decide] can be asked about without saying anything about other entries: a folder that
// has files of this entry only, or else a file.
type EntryPlace struct {
	// Path is relative to the folder of the library.
	Path string
	// FileKind is the kind of the file; empty for a folder.
	FileKind string
	// MakesEntry says that the entry was made of this folder or file, by the layout or by a decision.
	MakesEntry bool
	// Decision is the path of the decision by which its files are here, which can be a folder further up. It is empty
	// when the layout has them so.
	Decision string
	// Automatic says that no user made this decision, as in [Placement].
	Automatic bool
}

// addPlaces adds to the last of folders what a decision about file, which lies in it, can be about, unless a folder
// of the same library has it already. That is the folder of the file when it belongs to the entry alone: when it is
// the folder of a book or course, or one that was joined, or lies below one of these, and isAlone tells that a
// decision about it would move no file of another entry. Else it is the file by itself.
//
// The folder of the entry itself comes first when no file lies directly in it, as nothing else would name it then;
// direct has the folders that hold a file.
func addPlaces(
	folders []EntryFolder,
	file *dbq.ListFilesOfEntryRow,
	choices map[string]layout.Choice,
	direct map[libraryPlace]bool,
	isAlone func(folder libraryPlace) bool,
) {
	decided := layout.DecidedBy(file.Path, choices)
	made, belongsTo := originOf(file.Path, choices)

	add := func(path, kind string) {
		for _, folder := range folders {
			if folder.LibraryID == file.LibraryID &&
				slices.ContainsFunc(folder.Places, func(known EntryPlace) bool { return known.Path == path }) {
				return
			}
		}

		last := &folders[len(folders)-1]
		last.Places = append(last.Places, EntryPlace{
			Path: path, FileKind: kind, MakesEntry: path == made, Decision: decided,
		})
	}

	hasFolder := belongsTo != "" && belongsTo != file.Path
	if own := (libraryPlace{file.LibraryID, belongsTo}); hasFolder && !direct[own] && isAlone(own) {
		add(belongsTo, "")
	}

	if folder := folderOf(file.Path); hasFolder && isAlone(libraryPlace{file.LibraryID, folder}) {
		add(folder, "")
	} else {
		add(file.Path, file.Kind)
	}
}

// markAutomatic says at the places of folders which decisions no user made; automatic has these.
func markAutomatic(folders []EntryFolder, automatic map[libraryPlace]bool) {
	for i := range folders {
		for j := range folders[i].Places {
			place := &folders[i].Places[j]
			place.Automatic = automatic[libraryPlace{folders[i].LibraryID, place.Decision}]
		}
	}
}

// originOf returns the path that the entry of a file was made of, by the layout or a decision, and the folder or file
// that brought the file to its entry: the same, or what was joined. Both are empty when there is none.
func originOf(file string, choices map[string]layout.Choice) (made, belongsTo string) {
	decided := layout.DecidedBy(file, choices)

	if entries := layout.File([]string{file}, choices).Entries; len(entries) > 0 {
		return entries[0].Key, entries[0].Key
	}

	if choices[decided] == layout.New {
		return decided, decided
	}

	if choices[decided] == layout.Joined {
		return "", decided
	}

	return "", ""
}

// aloneIn returns a function that tells whether a decision about a folder that holds files of the entry id would move
// only these: no file of another entry lies below it, but for those with a nearer decision.
func (e *Entries) aloneIn(
	ctx context.Context,
	user, id uuid.UUID,
	files []dbq.ListFilesOfEntryRow,
	choices map[uuid.UUID]map[string]layout.Choice,
) (func(folder libraryPlace) bool, error) {
	below := dbq.ListOtherFilesBelowParams{EntryID: id, UserID: user}
	seen := make(map[libraryPlace]bool)

	for i := range files {
		_, folder := originOf(files[i].Path, choices[files[i].LibraryID])

		place := libraryPlace{files[i].LibraryID, folder}
		if folder != "" && folder != files[i].Path && !seen[place] {
			seen[place] = true
			below.LibraryIds, below.Folders = append(below.LibraryIds, place.library), append(below.Folders, folder)
		}
	}

	others, err := e.queries.ListOtherFilesBelow(ctx, below)
	if err != nil {
		return nil, fmt.Errorf("listing the files of other entries: %w", err)
	}

	return func(folder libraryPlace) bool {
		return !slices.ContainsFunc(others, func(other dbq.ListOtherFilesBelowRow) bool {
			if other.LibraryID != folder.library || !within(other.Path, folder.path) {
				return false
			}

			decided := layout.DecidedBy(other.Path, choices[folder.library])

			return decided == folder.path || !within(decided, folder.path)
		})
	}, nil
}

// foldersWithFiles returns the folders that one of files lies directly in.
func foldersWithFiles(files []dbq.ListFilesOfEntryRow) map[libraryPlace]bool {
	folders := make(map[libraryPlace]bool)
	for i := range files {
		folders[libraryPlace{files[i].LibraryID, folderOf(files[i].Path)}] = true
	}

	return folders
}
