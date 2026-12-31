// Package follow tells what has to change in the songs of a user so that they follow the files in the folder Songs. It
// reads and stores nothing.
package follow

import (
	"strings"
	"uuid"

	"golang.org/x/text/unicode/norm"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
)

// File is a file that the user may see and whose entry can be of a song.
type File struct {
	Path  string
	Entry uuid.UUID
}

// Song is a song of the user as it is stored, a deleted one included.
type Song struct {
	ID          uuid.UUID
	Shown       layout.SongPlace // title and artist
	Place       layout.SongPlace // without a title for a song that has no place
	Corrected   bool
	Deleted     bool
	HasLinks    bool
	Attachments []Attachment
}

// Attachment is an entry of a song.
type Attachment struct {
	Entry     uuid.UUID
	Automatic bool
	Detached  bool
	Note      string
}

// SongEntry is an entry with the song that it is attached to.
type SongEntry struct {
	Song       uuid.UUID
	Attachment Attachment
}

// Changes is the difference between the songs as they are and as the files want them. The parts with songs are stored
// in the order of the fields, and each in the order that it has: then no two songs show the same name at any moment. No
// entry is both removed from a song and added to it, so these two parts can be stored in either order.
type Changes struct {
	Changed []Song      // songs whose Shown or Place is another now; what became of their entries is below
	Made    []Song      // new songs with their attachments, still without an ID
	Removed []SongEntry // attachments that go
	Added   []SongEntry // new attachments of songs that are there already
	Gone    []uuid.UUID // songs to be deleted for good, with what is attached
}

// Empty tells that nothing has to be stored.
func (c Changes) Empty() bool {
	return len(c.Changed)+len(c.Made)+len(c.Removed)+len(c.Added)+len(c.Gone) == 0
}

// Key is the form of a name in which two spellings of it are the same: upper and lower case do not count, nor whether a
// letter and its accent are one character or two. The database that ToneSmith comes with finds no two names equal that
// differ here.
func Key(name string) string { return strings.ToLower(norm.NFC.String(name)) }

// Follow compares the songs of a user with the places of the files that they may see, below the folder Songs, and tells
// what has to change. The order of files and songs does not matter. Once the changes are stored, it finds nothing more.
//
// The key of a name is that of the function key: Key, or what the database makes of the name. With the latter the
// changes never give two songs a name that the database takes for one, whatever it knows of rare letters.
func Follow(files []File, songs []Song, key func(name string) string) Changes {
	c := newComparison(files, songs, key)
	c.adoptPlaces()
	c.followFolders()

	// A song that shows the name of a place gets its entries here, and can only then be seen to have followed there.
	for again := true; again; again = c.followFolders() {
		c.makeSongs()
		c.moveEntries()
	}

	c.spellPlaces()

	return c.changes()
}
