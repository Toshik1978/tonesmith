package export

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// songData is songs.json: the songs of the user, with what they keep for them, and their search sites.
type songData struct {
	Songs []userSong `json:"songs"`
	// SearchSites is null while the user has no list of their own, and empty when they want no sites.
	SearchSites []songs.SearchSite `json:"search_sites"`
}

type userSong struct {
	ID        uuid.UUID  `json:"id"`
	Title     string     `json:"title"`
	Artist    string     `json:"artist"`
	Corrected bool       `json:"corrected"`
	Deleted   bool       `json:"deleted"`
	CreatedAt time.Time  `json:"created_at"`
	OpenedAt  *time.Time `json:"opened_at"`
	// Place is null for a song that follows no folder.
	Place   *songPlace  `json:"place"`
	Entries []songEntry `json:"entries"`
	Links   []songLink  `json:"links"`
}

type songPlace struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
}

// songEntry is an entry of the Library that is attached to a song, or was taken off it.
type songEntry struct {
	EntryID uuid.UUID `json:"entry_id"`
	Kind    string    `json:"kind"`
	Title   string    `json:"title"`
	// Shared says that the entry is one of a shared library, which library.json does not have.
	Shared    bool   `json:"shared"`
	Automatic bool   `json:"automatic"`
	Detached  bool   `json:"detached"`
	Note      string `json:"note"`
}

type songLink struct {
	ID        uuid.UUID `json:"id"`
	URL       string    `json:"url"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// readSongs returns the user's songs, the first made first, and their search sites.
func readSongs(ctx context.Context, queries *dbq.Queries, userID uuid.UUID) (songData, error) {
	rows, err := queries.ListSongsToExport(ctx, userID)
	if err != nil {
		return songData{}, fmt.Errorf("reading the songs: %w", err)
	}

	entries, err := readSongEntries(ctx, queries, userID)
	if err != nil {
		return songData{}, err
	}

	links, err := readSongLinks(ctx, queries, userID)
	if err != nil {
		return songData{}, err
	}

	sites, err := readSearchSites(ctx, queries, userID)
	if err != nil {
		return songData{}, err
	}

	list := make([]userSong, len(rows))
	for i := range rows {
		row := &rows[i]

		list[i] = userSong{
			ID: row.ID, Title: row.Title, Artist: row.Artist, Corrected: row.Corrected, Deleted: row.Deleted,
			CreatedAt: row.CreatedAt.UTC(), OpenedAt: utc(row.OpenedAt),
			Entries: orEmpty(entries[row.ID]), Links: orEmpty(links[row.ID]),
		}
		if row.PlaceTitle != "" {
			list[i].Place = &songPlace{Title: row.PlaceTitle, Artist: row.PlaceArtist}
		}
	}

	return songData{Songs: list, SearchSites: sites}, nil
}

// readSongEntries returns what is attached to the user's songs, by song.
func readSongEntries(ctx context.Context, queries *dbq.Queries, userID uuid.UUID) (map[uuid.UUID][]songEntry, error) {
	rows, err := queries.ListSongEntriesToExport(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("reading what is attached to the songs: %w", err)
	}

	entries := make(map[uuid.UUID][]songEntry)
	for i := range rows {
		row := &rows[i]
		entries[row.SongID] = append(entries[row.SongID], songEntry{
			EntryID: row.EntryID, Kind: row.Kind, Title: row.Title, Shared: row.Shared,
			Automatic: row.Automatic, Detached: row.Detached, Note: row.Note,
		})
	}

	return entries, nil
}

// readSongLinks returns the links of the user's songs, by song.
func readSongLinks(ctx context.Context, queries *dbq.Queries, userID uuid.UUID) (map[uuid.UUID][]songLink, error) {
	rows, err := queries.ListSongLinksToExport(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("reading the links of the songs: %w", err)
	}

	links := make(map[uuid.UUID][]songLink)
	for i := range rows {
		row := &rows[i]
		links[row.SongID] = append(links[row.SongID], songLink{
			ID: row.ID, URL: row.Url, Kind: row.Kind, Name: row.Name, CreatedAt: row.CreatedAt.UTC(),
		})
	}

	return links, nil
}

// readSearchSites returns the user's own list of search sites, nil when they have none.
func readSearchSites(ctx context.Context, queries *dbq.Queries, userID uuid.UUID) ([]songs.SearchSite, error) {
	stored, err := queries.GetSearchSites(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("reading the search sites: %w", err)
	}

	var sites []songs.SearchSite
	if err := json.Unmarshal(stored, &sites); err != nil {
		return nil, fmt.Errorf("decoding the search sites: %w", err)
	}

	return orEmpty(sites), nil
}
