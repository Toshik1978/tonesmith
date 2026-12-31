package library

import (
	"context"
	"fmt"
	"path"
	"slices"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// PlaceOfFile returns the place of the song of file, a path in library, by what is decided there now, or none. It is
// that of the path: who has all files of a folder that is one song asks [PlacesOfSongs] for the artist.
func PlaceOfFile(
	ctx context.Context, queries *dbq.Queries, library uuid.UUID, file string,
) (layout.SongPlace, error) {
	made, err := decisionsAbout(ctx, queries, library)
	if err != nil {
		return layout.SongPlace{}, err
	}

	place, _ := layout.PlaceOfSong(file, choicesOf(made))

	return place, nil
}

// folderFor returns the folder for file, a new one of user, relative to that of its library: the one that the song has,
// else one in the folder of its artist, else one in Songs. The error is [ErrFileName], [ErrNoFolderName] or
// [ErrNoFolder] when there is none in which the file would be of the song.
func folderFor(ctx context.Context, queries *dbq.Queries, user uuid.UUID, file NewFile) (string, error) {
	made, err := decisionsAbout(ctx, queries, file.Library)
	if err != nil {
		return "", err
	}

	choices := choicesOf(made)

	var sorted []string // as songs by artist

	for folder, choice := range choices {
		if choice == layout.Songs {
			sorted = append(sorted, folder)
		}
	}

	artists, err := queries.ListFoldersOfArtists(ctx, dbq.ListFoldersOfArtistsParams{
		LibraryID: file.Library, UserID: user, Folders: sorted,
	})
	if err != nil {
		return "", fmt.Errorf("listing the folders of the artists: %w", err)
	}

	if file.Place.Title != "" {
		own, holders, err := folderOfSong(ctx, queries, user, file, artists, choices)
		if err != nil || own != "" {
			return own, err
		}

		artists = append(holders, artists...)
	}

	return newFolderFor(file, artists, choices)
}

// folderOfSong returns the folder that the song of file has, or none, and the folders of the artist that hold it as a
// single file. Of several folders the first by path counts. One that only missing files tell of comes after those that
// are there, and after a single file that is there, as it may be gone. artists are the folders of all artists.
func folderOfSong(
	ctx context.Context, queries *dbq.Queries, user uuid.UUID, file NewFile, artists []string,
	choices map[string]layout.Choice,
) (own string, holders []string, err error) {
	// The song can be in no others.
	folders := foldersOfArtist(file.Place.Artist, "", artists)

	for folder, choice := range choices {
		if choice == layout.Song && isSameName(path.Base(folder), file.Place.Title) {
			folders = append(folders, folder)
		}
	}

	files, there, err := filesOfSongsIn(ctx, queries, user, file.Library, folders)
	if err != nil {
		return "", nil, err
	}

	places := PlacesOfSongs(files, map[uuid.UUID]map[string]layout.Choice{file.Library: choices})

	for i, place := range places {
		if !isSamePlace(place, file.Place) {
			continue
		}

		folder, isOwn := layout.FolderOfSong(files[i].Path, choices)

		switch {
		case !isOwn:
			holders = append(holders, folder)
		case i < there || len(holders) == 0:
			return folder, nil, nil
		}
	}

	return "", holders, nil
}

// filesOfSongsIn returns the files in folders of a library of user that can be of songs, by path, the missing ones
// after those that are there, of which it returns the number, too.
func filesOfSongsIn(
	ctx context.Context, queries *dbq.Queries, user, library uuid.UUID, folders []string,
) (files []SongFile, there int, err error) {
	rows, err := queries.ListFilesOfSongsInFolders(ctx, dbq.ListFilesOfSongsInFoldersParams{
		LibraryID: library, UserID: user, Folders: folders,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing the files of songs: %w", err)
	}

	for _, row := range rows {
		files = append(files, SongFile{Library: library, Path: row.Path, Person: row.Person})

		if !row.Missing {
			there++
		}
	}

	return files, there, nil
}

// newFolderFor returns the folder to make for the song of file: in the first of artists, the folders of all artists,
// that is of its artist and not sorted as something else, or else in Songs.
func newFolderFor(file NewFile, artists []string, choices map[string]layout.Choice) (string, error) {
	// A file directly in Songs has a place without an artist.
	isShown := file.Place.Title == "" || file.Place.Artist == ""

	names, safe, err := namesOfFolders(file, isShown)
	if err != nil {
		return "", err
	}

	alike := "" // A place has only the folder of its very name.
	if isShown {
		alike = safe.Artist
	}

	// The disk is searched for a folder by the keys of the names, so a decision about any spelling counts.
	byKey := make(map[string]layout.Choice, len(choices))
	for folder, choice := range choices {
		byKey[layout.NameKey(folder)] = choice
	}

	for _, folder := range append(foldersOfArtist(names.Artist, alike, artists), "Songs/"+safe.Artist) {
		wanted := layout.SongPlace{Artist: path.Base(folder), Title: safe.Title}

		made := folder + "/" + safe.Title
		if at, ok := layout.PlaceOfSong(layout.NameKey(made)+"/file", byKey); ok && isSamePlace(at, wanted) {
			return made, nil
		}
	}

	return "", ErrNoFolder
}

// namesOfFolders returns the names by which folders are made for the song of file, and what these are called. The names
// of its place are those on a disk, so they stay as they are; the names shown are made safe.
func namesOfFolders(file NewFile, isShown bool) (names, safe layout.SongPlace, err error) {
	names, nameOf := file.Place, layout.KnownFolderName
	if isShown {
		names, nameOf = file.Shown, layout.SafeFolderName
	}

	artist, artistErr := nameOf(names.Artist)
	title, titleErr := nameOf(names.Title)

	if artistErr != nil || titleErr != nil {
		return names, safe, ErrFileName
	}

	safe = layout.SongPlace{Artist: artist, Title: title}
	if !isShown && safe != names {
		return names, safe, ErrNoFolderName // A tab can say such an artist. Another name would make a second song.
	}

	return names, safe, nil
}

// foldersOfArtist returns those of folders that are called like the artist, and after them those whose name made safe
// is the same as safe, unless that is empty.
func foldersOfArtist(artist, safe string, folders []string) []string {
	var called, alike []string

	for _, folder := range folders {
		name := path.Base(folder)
		if isSameName(name, artist) {
			called = append(called, folder)

			continue
		}

		if made, err := layout.SafeFolderName(name); err == nil && isSameName(made, safe) {
			alike = append(alike, folder)
		}
	}

	return slices.Concat(called, alike)
}

// isSamePlace reports whether two places are one, by the rule that also finds a folder on the disk.
func isSamePlace(a, b layout.SongPlace) bool {
	return isSameName(a.Artist, b.Artist) && isSameName(a.Title, b.Title)
}

func isSameName(a, b string) bool { return layout.NameKey(a) == layout.NameKey(b) }
