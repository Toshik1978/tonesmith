// Package layout says what the files of a connected folder are by where they lie in it and what they are called, and
// makes the names of those that are added. It knows only paths: it opens no file and no database.
package layout

import (
	"path"
	"slices"
	"strings"
)

// Kind is what a file or an entry is. A file is anything but a book or a course; an entry is anything but an e-book or
// another file.
type Kind string

// The kinds, as they are stored.
const (
	Book     Kind = "book"
	Course   Kind = "course"
	Tab      Kind = "tab"
	Track    Kind = "track"
	Video    Kind = "video"
	Document Kind = "document"
	Ebook    Kind = "ebook"
	Other    Kind = "other"
)

// songs is the folder at the top that holds songs, by artist and title.
const songs = "songs"

// Choice is what a user decided about a folder or a file. For a file the decision about itself or about the nearest
// folder above it counts, before what the layout has.
type Choice string

// The choices, as they are stored.
const (
	// New makes a folder a book or course of its own.
	New Choice = "new"
	// Joined adds a folder or file to an entry that is there.
	Joined Choice = "entry"
	// Single lets each file stand for itself.
	Single Choice = "single"
	// Songs makes the folders in a folder artists, as those of the folder songs at the top.
	Songs Choice = "songs"
	// Song makes all that is below a folder one song, which is named after the folder.
	Song Choice = "song"
	// LeftOut keeps files out of the library.
	LeftOut Choice = "left_out"
)

// Entry is what a user finds: a book or course with its files, or a single file.
type Entry struct {
	// Key is the path of the folder or file that the entry is made of. It is unique in its library and the same in
	// each reading for as long as that folder or file is not renamed or moved.
	Key  string
	Kind Kind
	// Title and Person are always guesses from names; what a file says about itself is better. Title is never empty,
	// Person is when the names do not tell it.
	Title  string
	Person string
	Files  []string // paths, in the order they were given
}

// SongPlace is the artist and title that the place of a file of a song gives, spelled as the names there are. A file
// directly in songs gives no artist, and a folder that is one song none either.
type SongPlace struct {
	Artist string
	Title  string
}

// Filing is what became of the files of a library. A file that is in none of the lists is nothing
// that a user would open by itself, such as an archive between songs. It has no entry, is found by its name and is not
// a question to the user.
type Filing struct {
	Entries []Entry
	// Placed are the files that a decision, New or Joined, makes part of an entry, by the path that was decided about.
	Placed map[string][]string
	// LeftOut are the files that a decision leaves out.
	LeftOut []string
	// Waiting are the paths that the user has to decide about: folders at the top that the layout does not know, each
	// as one item, and single files where the layout has no place for them.
	Waiting []string
}

// KindOf tells the kind of a file by the ending of its name, in any case.
func KindOf(file string) Kind {
	switch strings.ToLower(path.Ext(file)) {
	case ".gp", ".gpx", ".gp5", ".gp4", ".gp3", ".gtp", ".ptb", ".tg":
		return Tab
	case ".mp3", ".wav", ".flac", ".ogg", ".opus", ".m4a", ".aac", ".wma", ".aif", ".aiff":
		return Track
	case ".mp4", ".m4v", ".mov", ".webm", ".mkv", ".avi", ".wmv", ".mpg":
		return Video
	case ".pdf", ".txt", ".doc", ".docx", ".png", ".jpg", ".jpeg", ".musicxml", ".mxl":
		return Document
	case ".epub", ".mobi", ".azw3", ".fb2", ".djvu":
		return Ebook
	default:
		return Other
	}
}

// File files the paths of a library, which are relative to its folder and have forward slashes, by what the user chose
// for folders and files and else by the layout. Each path is judged by itself, so what is said about one never depends
// on the others.
func File(paths []string, choices map[string]Choice) Filing {
	filing := Filing{Placed: make(map[string][]string)}
	at := make(map[string]int) // the place of each entry by its key

	for _, file := range paths {
		decision := DecidedBy(file, choices)

		switch choices[decision] {
		case New, Joined:
			filing.Placed[decision] = append(filing.Placed[decision], file)
		case LeftOut:
			filing.LeftOut = append(filing.LeftOut, file)
		case Single:
			filing.hold(single(file), file, at)
		case Songs, Song:
			filing.hold(song(file, choices), file, at)
		default:
			entry, waits := place(file)
			filing.hold(entry, file, at)

			if waits != "" && !slices.Contains(filing.Waiting, waits) {
				filing.Waiting = append(filing.Waiting, waits)
			}
		}
	}

	return filing
}

// hold adds file to entry, unless that is none. The entries that are there have their places in at, by their keys.
func (f *Filing) hold(entry Entry, file string, at map[string]int) {
	if entry.Key == "" {
		return
	}

	i, known := at[entry.Key]
	if !known {
		i = len(f.Entries)
		at[entry.Key] = i
		f.Entries = append(f.Entries, entry)
	}

	f.Entries[i].Files = append(f.Entries[i].Files, file)
}

// DecidedBy returns the path of the decision that counts for file: of those about itself and the folders above it the
// nearest one. It is empty when there is none.
func DecidedBy(file string, choices map[string]Choice) string {
	for name := file; name != ""; name = name[:max(strings.LastIndexByte(name, '/'), 0)] {
		if _, decided := choices[name]; decided {
			return name
		}
	}

	return ""
}

// StandsAlone reports whether each file that the choice is about is an entry of its own, however it is named.
func (c Choice) StandsAlone() bool { return c == Single || c == Songs || c == Song }

// IsOfSong reports whether file is one of a song by its place, as [PlaceOfSong] does.
func IsOfSong(file string, choices map[string]Choice) bool {
	_, isOf := PlaceOfSong(file, choices)

	return isOf
}

// Named returns the new book or course that the folder or file at name becomes, still without its files.
func Named(kind Kind, name string, isFile bool) Entry {
	base := path.Base(name)
	if isFile {
		base = withoutEnding(base)
	}

	person, title := split(base)

	return Entry{Key: name, Kind: kind, Title: title, Person: person}
}

// place finds the entry that a file belongs to, still without its files, or else the path that waits for the user. A
// file that is nothing by itself has neither.
func place(file string) (entry Entry, waits string) {
	parts := strings.Split(file, "/")
	if len(parts) == 1 {
		return Entry{}, file
	}

	switch strings.ToLower(parts[0]) {
	case songs:
		return song(file, nil), ""
	case "tracks", "exercises":
		return single(file), ""
	case "books":
		return holder(Book, file, parts)
	case "courses":
		return holder(Course, file, parts)
	default:
		return Entry{}, parts[0]
	}
}

// single is the entry of a file that stands for itself, or none if it is of no kind that does.
func single(file string) Entry {
	kind := KindOf(file)
	if kind == Ebook || kind == Other {
		return Entry{}
	}

	return Entry{Key: file, Kind: kind, Title: withoutEnding(path.Base(file))}
}

// song is a single file of a song, named by its place.
func song(file string, choices map[string]Choice) Entry {
	entry := single(file)
	if entry.Key == "" {
		return entry
	}

	if at, ok := PlaceOfSong(file, choices); ok {
		entry.Title, entry.Person = at.Title, at.Artist
	}

	return entry
}

// PlaceOfSong tells which song the place of a file names, by the nearest decision and else by the layout.
// Below songs, and below a folder that is [Songs], that is <artist>/<title>, where the title is a folder with all below
// it or a file without its ending. For a folder that is a [Song] it is the name of that folder, without an artist: who
// has the files takes the one that their first tab says. It knows nothing of kinds.
func PlaceOfSong(file string, choices map[string]Choice) (SongPlace, bool) {
	folder, below, choice := songsAround(file, choices)

	if choice == Song {
		return SongPlace{Title: path.Base(folder)}, true
	}

	if choice != Songs {
		return SongPlace{}, false
	}

	return placeByArtist(below), true
}

// FolderOfSong returns the folder that the song of a file has, where [PlaceOfSong] tells one, and true. For a file that
// is a song by itself it returns the folder that it lies in, which is that of the artist if there is one, and false.
func FolderOfSong(file string, choices map[string]Choice) (folder string, isOwn bool) {
	around, below, choice := songsAround(file, choices)

	if choice == Song {
		return around, true
	}

	if choice != Songs {
		return "", false
	}

	if parts := strings.Split(below, "/"); len(parts) > 2 { // <artist>/<title>/<anything>
		return path.Join(around, parts[0], parts[1]), true
	}

	return path.Dir(file), false
}

// songsAround returns the folder that makes a file one of a song, the path of the file below it, and whether that is a
// folder of [Songs], as that at the top is, or one [Song]. The choice is another one, or none, for any other file.
func songsAround(file string, choices map[string]Choice) (folder, below string, choice Choice) {
	folder = DecidedBy(file, choices)
	if folder == "" {
		top, rest, isIn := strings.Cut(file, "/")
		if !isIn || !strings.EqualFold(top, songs) {
			return "", "", ""
		}

		return top, rest, Songs
	}

	below, isIn := strings.CutPrefix(file, folder+"/")
	if !isIn {
		return "", "", ""
	}

	return folder, below, choices[folder]
}

// placeByArtist is the place of a file whose path is below a folder with songs by artist.
func placeByArtist(below string) SongPlace {
	parts := strings.Split(below, "/")

	switch len(parts) {
	case 1: // <title>.gp
		return SongPlace{Title: withoutEnding(parts[0])}
	case 2: // <artist>/<title>.gp
		return SongPlace{Artist: parts[0], Title: withoutEnding(parts[1])}
	default: // <artist>/<title>/<anything>
		return SongPlace{Artist: parts[0], Title: parts[1]}
	}
}

// holder is the book or course that a file belongs to: the folder below the top one, with everything in it. A file
// that lies beside these folders is a book if it can be read as one.
func holder(kind Kind, file string, parts []string) (entry Entry, waits string) {
	if len(parts) > 2 { // books/<author - title>/<file>
		person, title := split(parts[1])

		return Entry{Key: parts[0] + "/" + parts[1], Kind: kind, Title: title, Person: person}, ""
	}

	fileKind := KindOf(file)

	switch {
	case fileKind == Other:
		return Entry{}, ""
	case kind == Book && (fileKind == Ebook || strings.EqualFold(path.Ext(file), ".pdf")):
		person, title := split(withoutEnding(parts[1]))

		return Entry{Key: file, Kind: Book, Title: title, Person: person}, ""
	default:
		return Entry{}, file
	}
}

// split takes "person - title" apart at the first dash between blanks. Without one, all of the name is the title.
func split(name string) (person, title string) {
	name = strings.TrimSpace(name)

	if before, after, found := strings.Cut(name, " - "); found {
		return strings.TrimSpace(before), strings.TrimSpace(after)
	}

	return "", name
}

// withoutEnding is the name of a file without its ending, unless nothing would be left.
func withoutEnding(name string) string {
	if title := strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name))); title != "" {
		return title
	}

	return name
}
