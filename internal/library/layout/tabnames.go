package layout

import (
	"cmp"
	"strings"
)

// TabNames finds what the tabs of songs call them. The place of a song tells which files are of it, and a tab only how
// it is called.
type TabNames struct {
	key   func(name string) string
	songs map[SongPlace]*saidOfSong // by their places, as these are compared
}

// NewTabNames returns a TabNames that knows no song yet and compares names by key, such as [NameKey].
func NewTabNames(key func(name string) string) *TabNames {
	return &TabNames{key: key, songs: make(map[SongPlace]*saidOfSong)}
}

// Add takes a file of the song at place, and what the file says of title and artist, each empty when it does not count.
// The files can come in any order.
func (n *TabNames) Add(path string, place, said SongPlace) {
	at := n.keyOf(place)

	song := n.songs[at]
	if song == nil {
		song = &saidOfSong{path: path, place: place}
		n.songs[at] = song
	}

	if path < song.path {
		song.path, song.place = path, place
	}

	song.title.add(path, said.Title, n.key)
	song.artist.add(path, said.Artist, n.key)
}

// ByTabs returns the names of the songs that are called otherwise than their places are written, by the places as they
// are compared. Title and artist count each by itself: as the first tab by path writes it, or as in the place when no
// tab says one or two say different ones. A song whose name would be that of another one, by its tabs or its place, has
// none here, so tabs never give two songs one name.
func (n *TabNames) ByTabs() map[SongPlace]SongPlace {
	names := make(map[SongPlace]SongPlace)
	having := make(map[SongPlace][]SongPlace) // the songs, by their places, whose name is not that of their place

	for at, song := range n.songs {
		name := SongPlace{Artist: song.artist.or(song.place.Artist), Title: song.title.or(song.place.Title)}
		if name == song.place {
			continue
		}

		names[at] = name

		if key := n.keyOf(name); key != at {
			having[key] = append(having[key], at)
		}
	}

	for key, places := range having {
		if len(places) > 1 || n.songs[key] != nil {
			for _, at := range places {
				delete(names, at)
			}
		}
	}

	return names
}

func (n *TabNames) keyOf(name SongPlace) SongPlace {
	return SongPlace{Artist: n.key(name.Artist), Title: n.key(name.Title)}
}

// saidOfSong is what the files of a song say.
type saidOfSong struct {
	path          string    // the first
	place         SongPlace // as in that path
	title, artist saidName
}

// saidName is a name that tabs say.
type saidName struct {
	path, name string // of the first tab that says one; empty without any
	isDisputed bool   // Another tab says another one.
}

// add takes what the tab at path says, which can be nothing.
func (s *saidName) add(path, name string, key func(name string) string) {
	if name == "" {
		return
	}

	if s.name != "" && key(name) != key(s.name) {
		s.isDisputed = true
	}

	if s.name == "" || cmp.Or(strings.Compare(path, s.path), strings.Compare(name, s.name)) < 0 {
		s.path, s.name = path, name
	}
}

// or returns the name on which the tabs agree, or else other.
func (s *saidName) or(other string) string {
	if s.name == "" || s.isDisputed {
		return other
	}

	return s.name
}
