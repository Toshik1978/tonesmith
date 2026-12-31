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
	byName // whatever the kind, only as the name of the song is that of their place
)

// nameKey is artist and title in the form in which they are compared. Without a title it is no name.
type nameKey layout.SongPlace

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
	isGone bool    // It is to be deleted for good.
}

type comparison struct {
	key      func(name string) string
	places   []*place               // in the order of their first paths
	placesOf map[uuid.UUID][]*place // of an entry, in that order
	songs    []*song                // in the order of their IDs, then the new ones
	byPlace  map[nameKey]*song
	byName   map[nameKey]*song // only those whose name is not made of their place and its tabs
	tabs     *layout.TabNames
	changed  []Song // in the order in which they are to be stored
}

func newComparison(files []File, songs []Song, key func(name string) string) *comparison {
	c := &comparison{
		key:      key,
		placesOf: map[uuid.UUID][]*place{},
		byPlace:  map[nameKey]*song{},
		byName:   map[nameKey]*song{},
		tabs:     layout.NewTabNames(key),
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
		return cmp.Or(
			cmp.Compare(a.Path, b.Path), a.Entry.Compare(b.Entry),
			cmp.Compare(a.Place.Artist, b.Place.Artist), cmp.Compare(a.Place.Title, b.Place.Title),
		)
	}) {
		c.tabs.Add(file.Path, file.Place, file.Said)

		key := c.keyOf(file.Place)

		at := byKey[key]
		if at == nil {
			at = &place{key: key, spelled: file.Place}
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
	return nameKey{Artist: c.key(name.Artist), Title: c.key(name.Title)}
}

func (c *comparison) addSong(one *song) {
	c.songs = append(c.songs, one)

	if one.hasPlace() && c.byPlace[one.place] == nil {
		c.byPlace[one.place] = one
	}

	if name := c.keyOf(one.Shown); (one.Corrected || !one.hasPlace()) && c.byName[name] == nil {
		c.byName[name] = one
	}
}

// songOf is the song that a place belongs to: the one that was made of it or follows it, else the one that the user
// gave its name, or nil. A name from a tab does not count: a folder that is called so is another song.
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
// that, as a song can leave the place that another one waits for. It ends, as a song stays where the entries are that
// brought it there.
func (c *comparison) followFolders() bool {
	follows := false

	for again := true; again; {
		again = false

		// What the user attached or detached can have come from the folder of another song, which goes first.
		for _, group := range []int{automatic, byUser, detached, byName} {
			for _, one := range c.songs {
				if at := c.newPlace(one, group); at != nil {
					c.take(one, at)

					again, follows = true, true
				}
			}
		}
	}

	return follows
}

// newPlace is the place that all entries of the given group of a song now have, unless it belongs to another song. Only
// the first group of the song that has a place counts: files that were added in the app are attached as by the user,
// and what the user detached must not make a new song when its folder is renamed. The files of its name come last, as
// they tell nothing of its folder while there is anything else. A song stays while an attached entry is in its own
// place, or a detached one if no other entry tells where its folder is.
func (c *comparison) newPlace(one *song, group int) *place {
	groups := c.placesOfEntries(one)

	first := slices.IndexFunc(groups[:], func(entries [][]*place) bool { return len(entries) > 0 })
	if !one.hasPlace() || first != group {
		return nil
	}

	inOwn := func(places []*place) bool { return isIn(one.place, places) }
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

// placesOfEntries are the places of each entry of a song, by groups, without the entries that tell nothing of its
// folder: those that have no place, and those in the folders of other songs that the user attached or detached.
func (c *comparison) placesOfEntries(one *song) [4][][]*place {
	var groups [4][][]*place

	for _, attached := range one.Attachments {
		places := c.placesOf[attached.Entry]
		group := byUser

		switch {
		case !isIn(one.place, places) && c.brings(one, attached.Entry):
			group = byName
		case attached.Detached:
			group = detached
		case attached.Automatic:
			group = automatic
		}

		if len(places) > 0 && (group == automatic || !c.areOfOthers(one, places)) {
			groups[group] = append(groups[group], places)
		}
	}

	return groups
}

// areOfOthers tells whether each of the places belongs to another song than the given one.
func (c *comparison) areOfOthers(one *song, places []*place) bool {
	return !slices.ContainsFunc(places, func(at *place) bool {
		owner := c.songOf(at)

		return owner == nil || owner == one || at.key == one.place
	})
}

func isIn(key nameKey, places []*place) bool {
	return slices.ContainsFunc(places, func(at *place) bool { return at.key == key })
}

// take gives a song a place that belongs to no other.
func (c *comparison) take(one *song, at *place) {
	if c.byPlace[one.place] == one {
		delete(c.byPlace, one.place)
	}

	c.byPlace[at.key] = one
	one.place, one.Place = at.key, at.spelled
}

func (c *comparison) makeSongs() {
	for _, at := range c.places {
		if c.songOf(at) == nil {
			made := &song{place: at.key}
			made.Place = at.spelled
			c.addSong(made)
		}
	}
}

// brings tells whether one of the places of an entry belongs to a song.
func (c *comparison) brings(one *song, entry uuid.UUID) bool {
	return slices.ContainsFunc(c.placesOf[entry], func(at *place) bool { return c.songOf(at) == one })
}

// moveEntries takes automatic entries off the songs in whose places they are not any more, and attaches each entry to
// the songs of its places. What the user attached or detached stays.
func (c *comparison) moveEntries() {
	notes := map[uuid.UUID]string{} // of the entries that were taken off, to go with them

	for _, one := range c.songs {
		one.Attachments = slices.DeleteFunc(one.Attachments, func(attached Attachment) bool {
			stays := !attached.Automatic || attached.Detached || c.brings(one, attached.Entry)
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

// spellPlaces writes the places of songs as the first path does.
func (c *comparison) spellPlaces() {
	for _, at := range c.places {
		if one := c.byPlace[at.key]; one != nil {
			one.Place = at.spelled
		}
	}
}

// nameSongs names the songs that the user did not name.
func (c *comparison) nameSongs() {
	for _, one := range c.songs {
		one.isGone = one.before != nil && c.isEmpty(one)
	}

	byTabs := c.tabs.ByTabs()

	for _, one := range c.songs {
		if one.Corrected || !one.hasPlace() || one.isGone {
			continue
		}

		// No other song shows this name: a tab cannot give it to one, and neither can the user while this song has the
		// place. The files of a place whose name they gave to a song before are of that one.
		one.Shown = one.Place

		if name, isNamed := byTabs[layout.SongPlace(one.place)]; isNamed && !c.isOfAnother(name, one) {
			one.Shown = name
		}
	}
}

// isOfAnother tells whether a name is that of the place of another song than the given one, or what its user called it.
func (c *comparison) isOfAnother(name layout.SongPlace, one *song) bool {
	key := c.keyOf(name)

	return slices.ContainsFunc([]*song{c.byPlace[key], c.byName[key]}, func(other *song) bool {
		return other != nil && other != one && !other.isGone
	})
}

// changes is the difference between the songs before and now.
func (c *comparison) changes() Changes {
	// Nearly always nobody has another name, and then nobody has to make way.
	if slices.ContainsFunc(c.songs, (*song).isRenamed) {
		c.renameSongs()
	}

	result := Changes{Changed: c.changed}

	for _, one := range c.songs {
		switch {
		case one.before == nil:
			result.Made = append(result.Made, one.Song)
		case one.isGone:
			result.Gone = append(result.Gone, one.ID)
		default:
			one.compareAttachments(&result)
		}
	}

	return result
}

// renameSongs records the new names and places. A song that still shows a name that another one gets makes way first,
// with its ID as a name, which no other song has: it is to be deleted, or its own turn comes later.
func (c *comparison) renameSongs() {
	showing := make(map[nameKey]*song, len(c.songs))

	for _, one := range c.songs {
		if one.before != nil {
			showing[c.keyOf(one.before.Shown)] = one
		}
	}

	for _, one := range c.songs {
		if !one.isRenamed() {
			continue
		}

		if other := showing[c.keyOf(one.Shown)]; other != nil && other != one {
			c.show(other, layout.SongPlace{Title: other.ID.String()})
		}

		if one.before != nil {
			c.show(one, one.Shown)

			if before := c.keyOf(one.before.Shown); showing[before] == one {
				delete(showing, before)
			}
		}

		showing[c.keyOf(one.Shown)] = one
	}
}

func (c *comparison) show(one *song, name layout.SongPlace) {
	c.changed = append(c.changed, Song{ID: one.ID, Shown: name, Place: one.Place})
}

// isEmpty tells that nothing is left of a song that came by itself, or that is deleted. What the user detached keeps
// the first only while it is in the place of the song, where it would be attached again, but keeps a deleted song
// always.
func (c *comparison) isEmpty(one *song) bool {
	if one.Deleted {
		return len(one.Attachments) == 0
	}

	return one.hasPlace() && !one.Corrected && !one.HasLinks &&
		!slices.ContainsFunc(one.Attachments, func(attached Attachment) bool {
			return !attached.Detached || c.brings(one, attached.Entry)
		})
}

// isRenamed tells whether the name or the place of a song is new.
func (s *song) isRenamed() bool {
	return s.before == nil || s.Shown != s.before.Shown || s.Place != s.before.Place
}

func (s *song) hasPlace() bool { return s.Place.Title != "" }

func (s *song) has(entry uuid.UUID) bool {
	return slices.ContainsFunc(s.Attachments, func(attached Attachment) bool { return attached.Entry == entry })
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
