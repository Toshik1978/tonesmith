package library

import (
	"slices"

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
}

// addPlaces adds to the last of folders what a decision about file, which lies in it, can be about, unless a folder of
// the same library has it already. That is the folder of the file when it belongs to the entry alone: when it is the
// folder of a book or course, or one that was joined, or lies below one of these. Else it is the file by itself.
//
// The folder of the entry itself comes first when no file lies directly in it, as nothing else would name it then;
// direct has the folders that hold a file.
func addPlaces(
	folders []EntryFolder,
	file *dbq.ListFilesOfEntryRow,
	choices map[string]layout.Choice,
	direct map[libraryPlace]bool,
) {
	decided := layout.DecidedBy(file.Path, choices)
	made := "" // What the entry was made of.

	if entries := layout.File([]string{file.Path}, choices).Entries; len(entries) > 0 {
		made = entries[0].Key
	} else if choices[decided] == layout.New {
		made = decided
	}

	belongsTo := made
	if choices[decided] == layout.Joined {
		belongsTo = decided
	}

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

	if belongsTo == "" || belongsTo == file.Path {
		add(file.Path, file.Kind)

		return
	}

	if !direct[libraryPlace{file.LibraryID, belongsTo}] {
		add(belongsTo, "")
	}

	add(folderOf(file.Path), "")
}

// foldersWithFiles returns the folders that one of files lies directly in.
func foldersWithFiles(files []dbq.ListFilesOfEntryRow) map[libraryPlace]bool {
	folders := make(map[libraryPlace]bool)
	for i := range files {
		folders[libraryPlace{files[i].LibraryID, folderOf(files[i].Path)}] = true
	}

	return folders
}
