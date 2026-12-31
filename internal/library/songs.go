package library

import (
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
)

// SongFile is a file of a library with what tells the song that it is of.
type SongFile struct {
	Library uuid.UUID
	// Path is relative to the folder of the library.
	Path string
	// Person is whom the file names as its artist; empty when it names nobody.
	Person string
}

// PlacesOfSongs returns the place of the song of each of files, by what was decided in their libraries and else by the
// layout; one without a title for a file that is of no song. All files of a folder that is one song have the artist of
// its first tab by path that says one, so files has all of them.
func PlacesOfSongs(files []SongFile, choices map[uuid.UUID]map[string]layout.Choice) []layout.SongPlace {
	first := make(map[libraryPlace]*SongFile) // the tab that says the artist, by the folder that is one song

	folderOf := func(file *SongFile) (libraryPlace, bool) {
		made := choices[file.Library]
		decided := layout.DecidedBy(file.Path, made)

		return libraryPlace{library: file.Library, path: decided}, made[decided] == layout.Song
	}

	for i := range files {
		file := &files[i]

		folder, isSong := folderOf(file)
		if !isSong || file.Person == "" || layout.KindOf(file.Path) != layout.Tab {
			continue
		}

		if tab := first[folder]; tab == nil || file.Path < tab.Path {
			first[folder] = file
		}
	}

	places := make([]layout.SongPlace, len(files))

	for i := range files {
		places[i], _ = layout.PlaceOfSong(files[i].Path, choices[files[i].Library])

		if folder, isSong := folderOf(&files[i]); isSong && first[folder] != nil {
			places[i].Artist = first[folder].Person
		}
	}

	return places
}
