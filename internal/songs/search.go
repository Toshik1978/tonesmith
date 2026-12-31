package songs

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// maxRecent is how many of the songs that a user opened last are shown.
const maxRecent = 5

// What [Song.Has] says of links that are no tab or track.
const (
	// KindLesson is a link to a lesson.
	KindLesson = "lesson"
	// KindLink is a link to a page about the song.
	KindLink = "link"
)

// kindsInOrder are the kinds of [Song.Has] in their order.
func kindsInOrder() []string {
	return []string{
		string(layout.Tab), string(layout.Track), string(layout.Video), string(layout.Document), string(layout.Book),
		string(layout.Course), KindLesson, KindLink,
	}
}

// Query is what a user looks for among their songs.
type Query struct {
	// Text is what the user typed, taken as in [library.SearchQuery]. An empty or blank one returns all songs.
	Text string
	// Cursor is empty for the first page, or the NextCursor of the page before.
	Cursor string
	// Size is the largest number of songs of the page, which is at least 1.
	Size int
}

// Page is one page of songs.
type Page struct {
	Songs []Song
	// NextCursor returns the songs after this page; empty when this is the last page.
	NextCursor string
}

// Song is a song as a list shows it.
type Song struct {
	ID    uuid.UUID
	Title string
	// Artist is empty when there is none.
	Artist string
	// Has are the kinds of what the user can reach of the song, each once: those of its entries and links. A
	// link counts as its kind, and an entry of which all files are missing does not count.
	Has []string
}

// Find returns a page of the songs of user that have every word of the query in title and artist, where a word is what
// it is in the search of the Library, see [library.Search.Find]. Whole words come before beginnings, then the songs are
// ordered by artist and title, those without an artist last. It returns [library.ErrInvalidCursor] for a cursor it did
// not issue.
func (s *Songs) Find(ctx context.Context, user uuid.UUID, query Query) (Page, error) {
	if err := s.Follow(ctx, user); err != nil {
		return Page{}, err
	}

	params, err := startAfter(query.Cursor)
	if err != nil {
		return Page{}, err
	}

	if strings.TrimSpace(query.Text) != "" {
		var words [][]string

		words, err = s.library.Words(ctx, user, query.Text)
		if err != nil {
			return Page{}, fmt.Errorf("looking up the words: %w", err)
		}

		if len(words) == 0 {
			return Page{}, nil
		}

		params.Beginnings, params.Whole = new(allOf(words, ":*")), new(allOf(words, ""))
	}

	params.UserID, params.PageSize = user, library.OneMore(query.Size)
	queries := dbq.New(s.db)

	rows, err := queries.FindSongs(ctx, params)
	if err != nil {
		return Page{}, fmt.Errorf("listing the songs: %w", err)
	}

	var page Page

	page.Songs, page.NextCursor = library.PageOf(
		rows,
		query.Size,
		func(row *dbq.FindSongsRow) (Song, library.Position) {
			return Song{ID: row.ID, Title: row.Title, Artist: row.Artist}, positionOf(row)
		},
	)

	return page, addKinds(ctx, queries, user, page.Songs)
}

// Recent returns the songs of user that were opened last, at most five, the last first.
func (s *Songs) Recent(ctx context.Context, user uuid.UUID) ([]Song, error) {
	if err := s.Follow(ctx, user); err != nil {
		return nil, err
	}

	queries := dbq.New(s.db)

	rows, err := queries.ListSongsOpenedLast(ctx, dbq.ListSongsOpenedLastParams{UserID: user, MaxSongs: maxRecent})
	if err != nil {
		return nil, fmt.Errorf("listing the songs opened last: %w", err)
	}

	songs := make([]Song, len(rows))
	for i, row := range rows {
		songs[i] = Song{ID: row.ID, Title: row.Title, Artist: row.Artist}
	}

	return songs, addKinds(ctx, queries, user, songs)
}

// Name is what names a song where something else is shown.
type Name struct {
	ID    uuid.UUID
	Title string
	// Artist is empty when there is none.
	Artist string
}

// OfEntries returns, for each of the entries of the Library that belongs to songs of user, the names of these songs, by
// artist and title, those without an artist last. It does not call Follow: the page that shows entries with their songs
// asks for the songs, too, which does. An entry whose song is new at that moment comes without it, once.
func (s *Songs) OfEntries(ctx context.Context, user uuid.UUID, entries []uuid.UUID) (map[uuid.UUID][]Name, error) {
	rows, err := dbq.New(s.db).ListSongsOfEntries(ctx, dbq.ListSongsOfEntriesParams{EntryIds: entries, UserID: user})
	if err != nil {
		return nil, fmt.Errorf("listing the songs of the entries: %w", err)
	}

	names := make(map[uuid.UUID][]Name, len(rows))
	for _, row := range rows {
		names[row.EntryID] = append(names[row.EntryID], Name{ID: row.ID, Title: row.Title, Artist: row.Artist})
	}

	return names, nil
}

// OfEntry returns the names of the songs of user that have an entry of the Library, in the order of OfEntries. It calls
// Follow, so that a song that a reading just made is among them.
func (s *Songs) OfEntry(ctx context.Context, user, entry uuid.UUID) ([]Name, error) {
	if err := s.Follow(ctx, user); err != nil {
		return nil, err
	}

	names, err := s.OfEntries(ctx, user, []uuid.UUID{entry})

	return names[entry], err
}

// addKinds adds to songs the kinds of their entries and links, in order.
func addKinds(ctx context.Context, queries *dbq.Queries, user uuid.UUID, songs []Song) error {
	at := make(map[uuid.UUID]*Song, len(songs))
	ids := make([]uuid.UUID, len(songs))

	for i := range songs {
		ids[i] = songs[i].ID
		at[ids[i]] = &songs[i]
	}

	attached, err := queries.ListEntriesOfSongs(ctx, dbq.ListEntriesOfSongsParams{SongIds: ids, UserID: user})
	if err != nil {
		return fmt.Errorf("listing the entries of the songs: %w", err)
	}

	entries := make([]uuid.UUID, len(attached))
	for i, row := range attached {
		entries[i] = row.EntryID
	}

	missing, err := queries.ListMissingEntries(ctx, dbq.ListMissingEntriesParams{Ids: entries, UserID: user})
	if err != nil {
		return fmt.Errorf("looking up which entries are missing: %w", err)
	}

	for _, row := range attached {
		if !slices.Contains(missing, row.EntryID) {
			at[row.SongID].Has = append(at[row.SongID].Has, row.Kind)
		}
	}

	links, err := queries.ListKindsOfSongLinks(ctx, dbq.ListKindsOfSongLinksParams{SongIds: ids, UserID: user})
	if err != nil {
		return fmt.Errorf("listing the links of the songs: %w", err)
	}

	for _, row := range links {
		at[row.SongID].Has = append(at[row.SongID].Has, row.Kind)
	}

	for i := range songs {
		has := songs[i].Has
		songs[i].Has = slices.DeleteFunc(kindsInOrder(), func(kind string) bool { return !slices.Contains(has, kind) })
	}

	return nil
}

// allOf returns the tsquery for all words, as [library.Search.Words] returns them, each followed by suffix.
func allOf(words [][]string, suffix string) string {
	all := make([]string, len(words))
	for i, alternatives := range words {
		all[i] = "(" + strings.Join(alternatives, suffix+"|") + suffix + ")"
	}

	return strings.Join(all, "&")
}

// positionOf is the position of a song in the order of FindSongs. Its title holds artist and title as a JSON list, as
// any character that could separate them can be in them.
func positionOf(row *dbq.FindSongsRow) library.Position {
	names, _ := json.Marshal(row.NameKey) //nolint:errchkjson // A list of texts can always be encoded.

	return library.Position{Partial: row.Partial, Title: string(names), ID: row.ID}
}

// startAfter returns what asks for the songs after the position of cursor, or for the first ones when it is empty.
func startAfter(cursor string) (dbq.FindSongsParams, error) {
	if cursor == "" {
		return dbq.FindSongsParams{AfterName: []string{}}, nil
	}

	after, err := library.ParsePosition(cursor)
	if err != nil {
		return dbq.FindSongsParams{}, err //nolint:wrapcheck // The error that Find promises.
	}

	var names []string

	const artistAndTitle = 2

	// The database refuses a zero byte.
	if json.Unmarshal([]byte(after.Title), &names) != nil || len(names) != artistAndTitle ||
		strings.Contains(names[0]+names[1], "\x00") {
		return dbq.FindSongsParams{}, library.ErrInvalidCursor
	}

	return dbq.FindSongsParams{AfterPartial: after.Partial, AfterNoArtist: names[0] == "", AfterName: names}, nil
}
