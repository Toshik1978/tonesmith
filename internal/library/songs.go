package library

import (
	"context"
	"fmt"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// SongFile is a file of a library with what tells the song that it is of.
type SongFile struct {
	Library uuid.UUID
	// Path is relative to the folder of the library.
	Path string
	// Title is what the file says; empty when it says nothing.
	Title string
	// Person is whom the file names as its artist; empty when it names nobody.
	Person string
	// Entry is the entry of the file, which tells nothing of the song.
	Entry uuid.UUID
}

// FilesOfSongs returns the files in the folders with songs that user may see, in no order, and what was decided in
// their libraries, as [PlacesOfSongs] takes them.
func FilesOfSongs(
	ctx context.Context, queries *dbq.Queries, user uuid.UUID,
) ([]SongFile, map[uuid.UUID]map[string]layout.Choice, error) {
	rows, err := queries.ListFilesOfSongs(ctx, user)
	if err != nil {
		return nil, nil, fmt.Errorf("listing the files of songs: %w", err)
	}

	files := make([]SongFile, 0, len(rows))
	choices := map[uuid.UUID]map[string]layout.Choice{}

	for _, row := range rows {
		if row.Choice == "" {
			files = append(files, SongFile{
				Library: row.LibraryID, Path: row.Path, Title: row.Title, Person: row.Person,
				Entry: row.EntryID,
			})

			continue
		}

		if choices[row.LibraryID] == nil {
			choices[row.LibraryID] = map[string]layout.Choice{}
		}

		choices[row.LibraryID][row.Path] = layout.Choice(row.Choice)
	}

	return files, choices, nil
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

// SaidOfSong returns the title and the artist by which file calls its song, each empty when it does not; choices are
// those of its library. Only a tab names its song, and not one in a folder that is one song: that is called like the
// folder, and has the artist in its place.
func SaidOfSong(file *SongFile, choices map[string]layout.Choice) layout.SongPlace {
	if layout.KindOf(file.Path) != layout.Tab || choices[layout.DecidedBy(file.Path, choices)] == layout.Song {
		return layout.SongPlace{}
	}

	return layout.SongPlace{Artist: file.Person, Title: file.Title}
}

// NamesOfSongs returns for each of files how its song is called if the user has no other songs than those of files; one
// without a title for a file that is of no song.
func NamesOfSongs(files []SongFile, choices map[uuid.UUID]map[string]layout.Choice) []layout.SongPlace {
	names, tabs := PlacesOfSongs(files, choices), layout.NewTabNames(layout.NameKey)

	for i, place := range names {
		if place.Title != "" {
			tabs.Add(files[i].Path, place, SaidOfSong(&files[i], choices[files[i].Library]))
		}
	}

	byTabs := tabs.ByTabs()

	for i, place := range names {
		if name, isNamed := byTabs[keyOf(place)]; isNamed {
			names[i] = name
		}
	}

	return names
}

// keyOf returns a place in the form in which places are compared.
func keyOf(place layout.SongPlace) layout.SongPlace {
	return layout.SongPlace{Artist: layout.NameKey(place.Artist), Title: layout.NameKey(place.Title)}
}
