package library

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// SongPreview is what comes of a folder when it is sorted as songs.
type SongPreview struct {
	// Songs is how many songs its files are of then, one that a user has already included, and Artists how many artists
	// these have.
	Songs, Artists int
	// WithoutArtist is how many of the songs have no artist.
	WithoutArtist int
	// Examples are the first few of the songs, by artist and then title, those without an artist last. When there is
	// one without an artist, at least one of them is among these.
	Examples []layout.SongPlace
	// ArtistAsTitle is the first by path of the folders that would be songs and that their tabs name as their artist:
	// a sign that the artists are one folder further down. It is empty for fewer than two such songs.
	ArtistAsTitle string
}

// previewExamples is how many songs a preview names.
const previewExamples = 5

// PreviewSongs tells which songs the files below the folder path are of once user, who may be an administrator, makes
// choice about it, [ChoiceSongs] or [ChoiceSong], in place of what was decided about it. It stores and locks nothing.
// It refuses what [Placements.Decide] does, but does not tell of [ErrCorrectionsLost].
func (p *Placements) PreviewSongs(
	ctx context.Context, user uuid.UUID, isAdmin bool, library uuid.UUID, path, choice string,
) (SongPreview, error) {
	queries := dbq.New(p.db)

	_, files, err := filesToDecide(ctx, queries, user, isAdmin, library, path)
	if err != nil {
		return SongPreview{}, err
	}

	made, err := decisionsAbout(ctx, queries, library)
	if err != nil {
		return SongPreview{}, err
	}

	before, after := choicesOf(made), choicesOf(made)
	after[path] = layout.Choice(choice)

	var ofSongs []SongFile

	for i := range files {
		if canBeOfSong(kindOfEntry(&files[i], path, before, after)) {
			ofSongs = append(ofSongs, SongFile{
				Library: library, Path: files[i].Path, Title: files[i].Title, Person: files[i].Person,
			})
		}
	}

	// A tab elsewhere can name a song that has files in this folder, too.
	all, choices, err := FilesOfSongs(ctx, queries, user)
	if err != nil {
		return SongPreview{}, err
	}

	choices[library] = after
	all = slices.DeleteFunc(all, func(file SongFile) bool {
		return file.Library == library && strings.HasPrefix(file.Path, path+"/")
	})

	preview := previewOf(NamesOfSongs(append(ofSongs, all...), choices)[:len(ofSongs)])
	if choice == ChoiceSongs {
		preview.ArtistAsTitle = artistAsTitle(ofSongs, path, after)
	}

	return preview, nil
}

// artistAsTitle returns [SongPreview.ArtistAsTitle] for files, which are in the order of their paths, once choices has
// folder as songs by artist. Files that a nearer decision is about do not count. The titles are those of the paths, as
// a tab can name its song rightly in the wrong place.
func artistAsTitle(files []SongFile, folder string, choices map[string]layout.Choice) string {
	first, songs := "", make(map[layout.SongPlace]bool)

	for i := range files {
		file := &files[i]
		if layout.KindOf(file.Path) != layout.Tab || layout.DecidedBy(file.Path, choices) != folder {
			continue
		}

		// A song that is a file has no folder further down.
		if _, isOwn := layout.FolderOfSong(file.Path, choices); !isOwn {
			continue
		}

		place, _ := layout.PlaceOfSong(file.Path, choices)
		if !isSameName(place.Title, file.Person) || isSameName(place.Title, place.Artist) {
			continue
		}

		if first == "" {
			first = place.Title
		}

		songs[keyOf(place)] = true
	}

	if len(songs) < 2 {
		return ""
	}

	return first
}

// filesToDecide returns the files below the folder path of a library, the missing ones included, with the library, if
// user, who may be an administrator, decides about it. Else, and for a path that is no folder, it returns the error of
// [Placements.Decide]. The path is compared with those of known files, and leads to nothing on the disk.
func filesToDecide(
	ctx context.Context, queries *dbq.Queries, user uuid.UUID, isAdmin bool, id uuid.UUID, path string,
) (dbq.Library, []dbq.ListFilesBelowFolderRow, error) {
	library, err := queries.GetLibraryToDecide(ctx, dbq.GetLibraryToDecideParams{ID: id, UserID: user})

	err = whyNotToDecide(&library, err, isAdmin)
	if err != nil {
		return library, nil, err
	}

	if !isStorable(path) {
		return library, nil, ErrPlaceNotFound
	}

	files, err := queries.ListFilesBelowFolder(ctx, dbq.ListFilesBelowFolderParams{
		LibraryID: id, UserID: user, IsAdmin: isAdmin, Folder: path,
	})
	if err != nil {
		return library, nil, fmt.Errorf("listing the files of a folder: %w", err)
	}

	if len(files) == 0 {
		return library, nil, ErrPlaceNotFound
	}

	return library, files, nil
}

// kindOfEntry returns the kind of the entry that file has once the choices change from before to after by a decision
// about folder, which is above it, or none. It foretells what refile does.
func kindOfEntry(file *dbq.ListFilesBelowFolderRow, folder string, before, after map[string]layout.Choice) layout.Kind {
	if layout.DecidedBy(file.Path, after) != folder {
		return layout.Kind(file.EntryKind) // A nearer decision is about it.
	}

	hasEntry := file.EntryKind != ""

	entry, isSingle := singleOf(file.Path, after)
	if !isSingle || file.Missing && !hasEntry {
		return ""
	}

	// An entry that is one file stays, with the kind that the user gave it.
	if _, wasSingle := singleOf(file.Path, before); wasSingle && file.OwnKind != "" {
		return layout.Kind(file.OwnKind)
	}

	return entry.Kind
}

// canBeOfSong reports whether songs are made of entries of this kind, as ListFilesOfSongs has it.
func canBeOfSong(kind layout.Kind) bool {
	return slices.Contains([]layout.Kind{layout.Tab, layout.Track, layout.Video, layout.Document}, kind)
}

// previewOf counts the songs of these names, one for each file in the order of the paths. A song is spelled as at its
// first file. A name without a title is none.
func previewOf(names []layout.SongPlace) SongPreview {
	songs, artists := make(map[layout.SongPlace]layout.SongPlace), make(map[string]bool)

	for _, name := range names {
		key := keyOf(name)
		if _, known := songs[key]; known || name.Title == "" {
			continue
		}

		songs[key] = name

		if name.Artist != "" {
			artists[key.Artist] = true
		}
	}

	keys := make([]layout.SongPlace, 0, len(songs))
	for key := range songs {
		keys = append(keys, key)
	}

	slices.SortFunc(keys, func(a, b layout.SongPlace) int {
		if (a.Artist == "") != (b.Artist == "") {
			return -strings.Compare(a.Artist, b.Artist)
		}

		return cmp.Or(strings.Compare(a.Artist, b.Artist), strings.Compare(a.Title, b.Title))
	})

	preview := SongPreview{Songs: len(keys), Artists: len(artists)}
	for _, key := range examplesOf(keys) {
		preview.Examples = append(preview.Examples, songs[key])
	}

	preview.WithoutArtist = len(keys) - countWithArtist(keys)

	return preview
}

// examplesOf returns the first few of songs, those without an artist last. When there is one without an artist, the
// last of the few is none that has one.
func examplesOf(songs []layout.SongPlace) []layout.SongPlace {
	if len(songs) <= previewExamples {
		return songs
	}

	examples := slices.Clone(songs[:previewExamples])
	if loose := countWithArtist(songs); loose >= previewExamples && loose < len(songs) {
		examples[previewExamples-1] = songs[loose]
	}

	return examples
}

// countWithArtist returns how many of songs, those without an artist last, have one.
func countWithArtist(songs []layout.SongPlace) int {
	first := slices.IndexFunc(songs, func(song layout.SongPlace) bool { return song.Artist == "" })
	if first < 0 {
		return len(songs)
	}

	return first
}
