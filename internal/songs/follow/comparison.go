package follow

import (
	"cmp"
	"slices"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
)

// The groups of the entries of a song, in the order in which they tell where its folder is.
const (
	automatic = iota
	byUser
	detached
)

// nameKey is artist and title in the form in which they are compared. Without a title it is no name.
type nameKey struct{ artist, title string }

// place is a place of files.
type place struct {
	key     nameKey
	spelled layout.SongPlace // as in the first path
	entries []uuid.UUID
}

// song is a song while it is compared.
type song struct {
	Song

	before *Song   // nil for a new one
	place  nameKey // of its place
	moved  int     // when it took its place, counted from 1, or 0
}

type comparison struct {
	key      func(name string) string
	places   []*place               // in the order of their first paths
	placesOf map[uuid.UUID][]*place // of an entry, in that order
	songs    []*song                // in the order of their IDs, then the new ones
	byPlace  map[nameKey]*song
	byName   map[nameKey]*song
	moves    int
}

func newComparison(files []File, songs []Song, key func(name string) string) *comparison {
	c := &comparison{
		key:      key,
		placesOf: map[uuid.UUID][]*place{},
		byPlace:  map[nameKey]*song{},
		byName:   map[nameKey]*song{},
	}
	c.readFiles(files)

	for _, one := range slices.SortedFunc(slices.Values(songs), func(a, b Song) int { return a.ID.Compare(b.ID) }) {
		one.Attachments = slices.SortedFunc(slices.Values(one.Attachments), func(a, b Attachment) int {
			return a.Entry.Compare(b.Entry)
		})
		before := one
		one.Attachments = slices.Clone(one.Attachments)
		c.addSong(&song{Song: one, before: &before, place: c.keyOf(one.Place)})
	}

	return c
}

func (c *comparison) readFiles(files []File) {
	byKey := map[nameKey]*place{}

	for _, file := range slices.SortedFunc(slices.Values(files), func(a, b File) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), a.Entry.Compare(b.Entry))
	}) {
		spelled, ok := layout.PlaceOfSong(file.Path)
		if !ok {
			continue
		}

		key := c.keyOf(spelled)

		at := byKey[key]
		if at == nil {
			at = &place{key: key, spelled: spelled}
			byKey[key] = at
			c.places = append(c.places, at)
		}

		if !slices.Contains(c.placesOf[file.Entry], at) {
			at.entries = append(at.entries, file.Entry)
			c.placesOf[file.Entry] = append(c.placesOf[file.Entry], at)
		}
	}
}

func (c *comparison) keyOf(name layout.SongPlace) nameKey {
	return nameKey{artist: c.key(name.Artist), title: c.key(name.Title)}
}

func (c *comparison) addSong(one *song) {
	c.songs = append(c.songs, one)

	if one.hasPlace() && c.byPlace[one.place] == nil {
		c.byPlace[one.place] = one
	}

	if name := c.keyOf(one.Shown); c.byName[name] == nil {
		c.byName[name] = one
	}
}

// songOf is the song that a place belongs to: the one that was made of it or follows it, else the one that shows its
// name, or nil.
func (c *comparison) songOf(at *place) *song {
	if one := c.byPlace[at.key]; one != nil {
		return one
	}

	return c.byName[at.key]
}

// adoptPlaces gives a song without a place the one whose name it shows, so that it follows that folder from now on.
func (c *comparison) adoptPlaces() {
	for _, at := range c.places {
		if one := c.songOf(at); one != nil && !one.hasPlace() {
			c.take(one, at)
		}
	}
}

// followFolders lets songs take the place to which their folder was renamed, and tells whether one did. It repeats
// that, as a song can leave the place that another one waits for. It ends, as a song with an attached entry in its
// place
// stays, and one with detached entries only moves to where they all are.
func (c *comparison) followFolders() bool {
	before := c.moves

	for again := true; again; {
		again = false

		// What the user attached or detached can have come from the folder of another song, which goes first.
		for _, group := range []int{automatic, byUser, detached} {
			for _, one := range c.songs {
				if at := c.newPlace(one, group); at != nil {
					c.take(one, at)

					again = true
				}
			}
		}
	}

	return c.moves > before
}

// newPlace is the place that all entries of the given group of a song now have, unless it belongs to another song. Only
// the first group of the song that has a place counts: files that were added in the app are attached as by the user,
// and what the user detached must not make a new song when its folder is renamed. A song stays while an attached entry
// is in
// its own place, or a detached one if it has no others.
func (c *comparison) newPlace(one *song, group int) *place {
	groups := c.placesOfEntries(one)

	first := slices.IndexFunc(groups[:], func(entries [][]*place) bool { return len(entries) > 0 })
	if !one.hasPlace() || first != group {
		return nil
	}

	inOwn := func(places []*place) bool {
		return slices.ContainsFunc(places, func(at *place) bool { return at.key == one.place })
	}
	if slices.ContainsFunc(groups[group], inOwn) || group == automatic && slices.ContainsFunc(groups[byUser], inOwn) {
		return nil
	}

	for _, at := range groups[group][0] {
		elsewhere := func(places []*place) bool { return !slices.Contains(places, at) }
		if owner := c.songOf(at); (owner == nil || owner == one) && !slices.ContainsFunc(groups[group], elsewhere) {
			return at
		}
	}

	return nil
}

// placesOfEntries are the places of each entry of a song, by groups, without the entries that have none.
func (c *comparison) placesOfEntries(one *song) [3][][]*place {
	var groups [3][][]*place

	for _, attached := range one.Attachments {
		group := byUser

		switch {
		case attached.Detached:
			group = detached
		case attached.Automatic:
			group = automatic
		}

		if places := c.placesOf[attached.Entry]; len(places) > 0 {
			groups[group] = append(groups[group], places)
		}
	}

	return groups
}

// take gives a song a place that belongs to no other, and its name unless the user corrected that.
func (c *comparison) take(one *song, at *place) {
	if c.byPlace[one.place] == one {
		delete(c.byPlace, one.place)
	}

	c.byPlace[at.key] = one
	one.Place, one.place = at.spelled, at.key

	if !one.Corrected {
		if name := c.keyOf(one.Shown); c.byName[name] == one {
			delete(c.byName, name)
		}

		c.byName[at.key] = one
		one.Shown = at.spelled
	}

	c.moves++
	one.moved = c.moves
}

func (c *comparison) makeSongs() {
	for _, at := range c.places {
		if c.songOf(at) == nil {
			made := &song{place: at.key}
			made.Shown, made.Place = at.spelled, at.spelled
			c.addSong(made)
		}
	}
}

// moveEntries takes automatic entries off the songs in whose places they are not any more, and attaches each entry to
// the songs of its places. What the user attached or detached stays.
func (c *comparison) moveEntries() {
	notes := map[uuid.UUID]string{} // of the entries that were taken off, to go with them

	for _, one := range c.songs {
		one.Attachments = slices.DeleteFunc(one.Attachments, func(attached Attachment) bool {
			stays := !attached.Automatic || attached.Detached ||
				slices.ContainsFunc(c.placesOf[attached.Entry], func(at *place) bool { return c.songOf(at) == one })
			if !stays && notes[attached.Entry] == "" {
				notes[attached.Entry] = attached.Note
			}

			return !stays
		})
	}

	for _, at := range c.places {
		one := c.songOf(at)

		for _, entry := range at.entries {
			if !one.has(entry) {
				one.Attachments = append(one.Attachments, Attachment{Entry: entry, Automatic: true, Note: notes[entry]})
			}
		}
	}
}

// spellPlaces writes the places, and the names that come from them, as the first path does.
func (c *comparison) spellPlaces() {
	for _, at := range c.places {
		one := c.byPlace[at.key]
		if one == nil {
			continue
		}

		one.Place = at.spelled
		if !one.Corrected {
			one.Shown = at.spelled
		}
	}
}

// changes is the difference between the songs before and now. Songs that took a place come in the order in which they
// did, as one can have the name that another one had.
func (c *comparison) changes() Changes {
	var (
		result  Changes
		changed []*song
	)

	for _, one := range c.songs {
		switch {
		case one.before == nil:
			result.Made = append(result.Made, one.Song)
		case one.isEmpty():
			result.Gone = append(result.Gone, one.ID)
		default:
			if one.Shown != one.before.Shown || one.Place != one.before.Place {
				changed = append(changed, one)
			}

			one.compareAttachments(&result)
		}
	}

	slices.SortStableFunc(changed, func(a, b *song) int { return cmp.Compare(a.moved, b.moved) })

	for _, one := range changed {
		result.Changed = append(result.Changed, one.Song)
	}

	return result
}

func (s *song) hasPlace() bool { return s.Place.Title != "" }

func (s *song) has(entry uuid.UUID) bool {
	return slices.ContainsFunc(s.Attachments, func(attached Attachment) bool { return attached.Entry == entry })
}

// isEmpty tells that nothing is left of a song that came by itself, or that is deleted.
func (s *song) isEmpty() bool {
	untouched := s.hasPlace() && !s.Corrected && !s.HasLinks

	return len(s.Attachments) == 0 && (s.Deleted || untouched)
}

func (s *song) compareAttachments(result *Changes) {
	before := &song{Song: *s.before}

	for _, attached := range s.before.Attachments {
		if !s.has(attached.Entry) {
			result.Removed = append(result.Removed, SongEntry{Song: s.ID, Attachment: attached})
		}
	}

	for _, attached := range s.Attachments {
		if !before.has(attached.Entry) {
			result.Added = append(result.Added, SongEntry{Song: s.ID, Attachment: attached})
		}
	}
}
