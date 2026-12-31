package songs

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// ErrSongNotFound is returned for a song that is not there, was deleted or belongs to another user.
var ErrSongNotFound = errors.New("songs: song not found")

// Details is a song with everything that its user has for it.
type Details struct {
	ID    uuid.UUID
	Title string
	// Artist is empty when there is none.
	Artist string
	// Entries are those of the Library that the user may see, by kind and then by name, missing ones included.
	Entries []Entry
	// Links are ordered by kind and then as they were added.
	Links []Link
	// Missing are those of tab, track and lesson that the song does not have, in this order. A video, a book and a
	// course are lessons, a link counts as its kind, and an entry of which all files are missing does not count.
	Missing []string
	// AddTo are the libraries to which the user may add a file for the song, by name. The song takes one
	// only once it has an artist.
	AddTo []library.AcceptingLibrary
	// Unreachable are the libraries with files of the song that could not be reached, by name.
	Unreachable []library.UnreachableLibrary
}

// Entry is an entry of the Library that is attached to a song.
type Entry struct {
	library.Description

	// Note is what the user noted, such as a page; empty when there is nothing.
	Note string
	// Automatic says that the place of its file brought it, not the user.
	Automatic bool
}

// Link is an address on the web that the user keeps with a song.
type Link struct {
	ID  uuid.UUID
	URL string
	// Kind is tab, track, lesson or page.
	Kind string
	// Name is empty when the user gave none.
	Name string
}

// kindsOfLesson are the kinds of entries from which a song can be learned.
func kindsOfLesson() []string {
	return []string{string(layout.Video), string(layout.Book), string(layout.Course)}
}

// Open returns the song id of user with everything that they have for it, and notes that it was opened now. It returns
// [ErrSongNotFound] for one that is not theirs, was deleted or is not there, which leaves no trace.
func (s *Songs) Open(ctx context.Context, user, id uuid.UUID) (Details, error) {
	if err := s.Follow(ctx, user); err != nil {
		return Details{}, err
	}

	row, err := dbq.New(s.db).OpenSong(ctx, dbq.OpenSongParams{OpenedAt: s.clock.Now(), ID: id, UserID: user})
	if errors.Is(err, sql.ErrNoRows) {
		return Details{}, ErrSongNotFound
	}

	if err != nil {
		return Details{}, fmt.Errorf("opening the song: %w", err)
	}

	return s.details(ctx, user, Details{ID: row.ID, Title: row.Title, Artist: row.Artist})
}

// details returns song, of which ID and names are known, with everything that user has for it.
func (s *Songs) details(ctx context.Context, user uuid.UUID, song Details) (Details, error) {
	queries := dbq.New(s.db)

	if err := s.addEntries(ctx, queries, user, &song); err != nil {
		return Details{}, err
	}

	links, err := queries.ListLinksOfSong(ctx, dbq.ListLinksOfSongParams{SongID: song.ID, UserID: user})
	if err != nil {
		return Details{}, fmt.Errorf("listing the links of the song: %w", err)
	}

	for _, link := range links {
		song.Links = append(song.Links, Link{ID: link.ID, URL: link.Url, Kind: link.Kind, Name: link.Name})
	}

	song.Missing = missingFrom(&song)

	song.AddTo, err = s.AddTo(ctx, user)

	return song, err
}

// addEntries adds to song its entries, as the Library describes them, and the libraries that could not be reached.
func (s *Songs) addEntries(ctx context.Context, queries *dbq.Queries, user uuid.UUID, song *Details) error {
	rows, err := queries.ListEntriesOfSongs(ctx, dbq.ListEntriesOfSongsParams{
		SongIds: []uuid.UUID{song.ID}, UserID: user,
	})
	if err != nil {
		return fmt.Errorf("listing the entries of the song: %w", err)
	}

	ids, attached := make([]uuid.UUID, len(rows)), make(map[uuid.UUID]dbq.ListEntriesOfSongsRow, len(rows))
	for i, row := range rows {
		ids[i], attached[row.EntryID] = row.EntryID, row
	}

	described, unreachable, err := s.library.Describe(ctx, user, ids)
	if err != nil {
		return fmt.Errorf("describing the entries of the song: %w", err)
	}

	song.Unreachable = unreachable

	song.Entries = make([]Entry, len(described))
	for i := range described {
		row := attached[described[i].EntryID]
		song.Entries[i] = Entry{Description: described[i], Note: row.Note, Automatic: row.Automatic}
	}

	kinds := kindsInOrder()
	slices.SortStableFunc(song.Entries, func(a, b Entry) int {
		return cmp.Compare(slices.Index(kinds, a.Kind), slices.Index(kinds, b.Kind))
	})

	return nil
}

// missingFrom returns the [Details.Missing] of song by its entries and links.
func missingFrom(song *Details) []string {
	missing := []string{string(layout.Tab), string(layout.Track), KindLesson}
	has := func(kind string) {
		missing = slices.DeleteFunc(missing, func(one string) bool { return one == kind })
	}

	for i := range song.Entries {
		entry := &song.Entries[i]

		switch {
		case entry.Missing:
		case slices.Contains(kindsOfLesson(), entry.Kind):
			has(KindLesson)
		default:
			has(entry.Kind)
		}
	}

	for _, link := range song.Links {
		has(link.Kind)
	}

	return missing
}
