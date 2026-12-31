// Package follow tells what has to change in the songs of a user so that they follow the files that are of songs.
// The place of a file, which whoever reads the files says, tells which song it is of. What tabs say is only the name
// that a song shows. The package reads and stores nothing.
package follow

import (
	"slices"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
)

// File is a file that the user may see and whose entry can be of a song.
type File struct {
	Path  string
	Entry uuid.UUID
	// Place names the song that the file is of. It has a title.
	Place layout.SongPlace
	// Said is how the file calls the song, title and artist each empty when it does not say it.
	Said layout.SongPlace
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
	Changed []Song      // new Shown and Place; only these and ID are set. One whose name is needed first has two
	Made    []Song      // new songs with their attachments, still without an ID
	Removed []SongEntry // attachments that go
	Added   []SongEntry // new attachments of songs that are there already
	Gone    []uuid.UUID // songs to be deleted for good, with what is attached
}

// Empty tells that nothing has to be stored.
func (c Changes) Empty() bool {
	return len(c.Changed)+len(c.Made)+len(c.Removed)+len(c.Added)+len(c.Gone) == 0
}

// Follow compares the songs of a user with the places of the files of songs that they may see, and tells what
// has to change. The order of files and songs does not matter. Once the changes are stored, it finds nothing more.
//
// A song is found by its place. Only one that the user named, or that has no place, is also found by the name that it
// shows. Any other shows the name that its tabs say, or that of its place while another song has that one.
//
// The key of a name is that of the function key: [layout.NameKey], or what the database makes of the name. With the
// latter the changes never give two songs a name that the database takes for one, whatever it knows of rare letters.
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
	c.nameSongs()

	return c.changes()
}

// Brought returns the entries that the places of files bring to the song with this ID, whether they are attached to it,
// detached or neither: those that [Follow] attaches when they are not there. The songs are as Follow left them.
func Brought(files []File, songs []Song, key func(name string) string, id uuid.UUID) []uuid.UUID {
	c := newComparison(files, songs, key)

	at := slices.IndexFunc(c.songs, func(one *song) bool { return one.ID == id })
	if at < 0 {
		return nil
	}

	var entries []uuid.UUID

	for entry := range c.placesOf {
		if c.brings(c.songs[at], entry) {
			entries = append(entries, entry)
		}
	}

	slices.SortFunc(entries, uuid.UUID.Compare)

	return entries
}
