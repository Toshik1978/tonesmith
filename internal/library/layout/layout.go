// Package layout says what the files of a connected folder are by where they lie in it and what they are called. It
// knows only paths: it opens no file and no database.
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

// Filing is what became of the files of a library. A file that is in neither list lies in the layout but is nothing
// that a user would open by itself, such as an archive between songs. It has no entry, is found by its name and is not
// a question to the user.
type Filing struct {
	Entries []Entry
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

// File files the paths of a library, which are relative to its folder and have forward slashes. Each path is judged by
// itself, so what is decided about one never depends on the others.
func File(paths []string) Filing {
	var filing Filing

	at := make(map[string]int) // the place of each entry by its key

	for _, file := range paths {
		entry, waits := place(file)

		switch i, known := at[entry.Key]; {
		case waits != "":
			if !slices.Contains(filing.Waiting, waits) {
				filing.Waiting = append(filing.Waiting, waits)
			}
		case entry.Key == "":
		case known:
			filing.Entries[i].Files = append(filing.Entries[i].Files, file)
		default:
			at[entry.Key] = len(filing.Entries)
			entry.Files = []string{file}
			filing.Entries = append(filing.Entries, entry)
		}
	}

	return filing
}

// place finds the entry that a file belongs to, still without its files, or else the path that waits for the user. A
// file that is nothing by itself has neither.
func place(file string) (entry Entry, waits string) {
	parts := strings.Split(file, "/")
	if len(parts) == 1 {
		return Entry{}, file
	}

	switch strings.ToLower(parts[0]) {
	case "songs":
		return song(file, parts), ""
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

// song is a single file below songs/<artist>, named after the folder of its song if it has one.
func song(file string, parts []string) Entry {
	entry := single(file)
	if entry.Key == "" {
		return entry
	}

	if len(parts) > 2 { // songs/<artist>/<file>
		entry.Person = parts[1]
	}

	if len(parts) > 3 { // songs/<artist>/<title>/<file>
		entry.Title = parts[2]
	}

	return entry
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
