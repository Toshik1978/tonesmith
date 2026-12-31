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

// SongPlace is the artist and title that the place of a file below songs gives, spelled as the names there are. A file
// directly in songs gives no artist.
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

// IsOfSong reports whether the layout has file as one of a song, so that its place names the song and the artist.
func IsOfSong(file string, choices map[string]Choice) bool {
	top, _, isIn := strings.Cut(file, "/")

	return isIn && strings.EqualFold(top, songs) && DecidedBy(file, choices) == ""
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
		return song(file), ""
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

// song is a single file below songs, named by its place.
func song(file string) Entry {
	entry := single(file)
	if entry.Key == "" {
		return entry
	}

	if at, ok := PlaceOfSong(file); ok {
		entry.Title, entry.Person = at.Title, at.Artist
	}

	return entry
}

// PlaceOfSong tells which song a path names, if it lies below songs: songs/<artist>/<title>, where the title is a
// folder with all below it or a file without its ending. It knows nothing of kinds or decisions.
func PlaceOfSong(file string) (SongPlace, bool) {
	parts := strings.Split(file, "/")
	if len(parts) < 2 || !strings.EqualFold(parts[0], songs) {
		return SongPlace{}, false
	}

	switch len(parts) {
	case 2: // songs/<title>.gp
		return SongPlace{Title: withoutEnding(parts[1])}, true
	case 3: // songs/<artist>/<title>.gp
		return SongPlace{Artist: parts[1], Title: withoutEnding(parts[2])}, true
	default: // songs/<artist>/<title>/<anything>
		return SongPlace{Artist: parts[1], Title: parts[2]}, true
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
