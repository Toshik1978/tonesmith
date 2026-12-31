package export_test

import (
	"context"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/export"
)

// The tests in this file prove that the archive has the user's songs with what is attached to them, their notes, links
// and search sites (004/FR-025), as the files are now, and those of nobody else (004/FR-001).

// song stores a song; with a place when placeTitle is not empty.
func (f *fixture) song(t *testing.T, user uuid.UUID, at time.Time, title, artist, placeTitle string) uuid.UUID {
	t.Helper()

	id, placeArtist := uuid.NewV7(), ""
	if placeTitle != "" {
		placeArtist = artist
	}

	f.exec(t, `INSERT INTO songs (id, created_at, user_id, title, artist, place_title, place_artist)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, at, user, title, artist, placeTitle, placeArtist)

	return id
}

func (f *fixture) attach(t *testing.T, song, entry uuid.UUID, note string) {
	t.Helper()

	f.exec(t, `INSERT INTO song_entries (song_id, entry_id, note) VALUES ($1, $2, $3)`, song, entry, note)
}

func (f *fixture) link(t *testing.T, song uuid.UUID, at time.Time, url, kind, name string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO song_links (id, song_id, created_at, url, kind, name) VALUES ($1, $2, $3, $4, $5, $6)`,
		id, song, at, url, kind, name)

	return id
}

func (f *fixture) sites(t *testing.T, user uuid.UUID, sites string) {
	t.Helper()

	f.exec(t, `INSERT INTO search_site_lists (user_id, sites) VALUES ($1, $2)`, user, sites)
}

func attached(entry uuid.UUID, kind, title string, shared, automatic, detached bool, note string) map[string]any {
	return map[string]any{
		"entry_id": entry, "kind": kind, "title": title, "shared": shared, "automatic": automatic,
		"detached": detached, "note": note,
	}
}

func TestTheArchiveHoldsTheSongsOfTheUser(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ada, bob := f.user(t, adaEmail, "Ada Lovelace", exportedAt()), f.user(t, bobEmail, "Bob Builder", exportedAt())
	own := f.library(t, &ada, nil, "Own", "folder")
	shared := f.library(t, nil, &bob, "Everyone", "folder")
	theirs := f.library(t, &bob, nil, "Theirs", "folder")

	// Nothing has read the songs since these files are there.
	road := f.entry(t, &ada, "tab", "Long Road", "", "")
	f.file(t, own, &road, "Songs/Ann Example/Long Road.gp", 1)
	gone := f.entry(t, &ada, "tab", "Old Tune", "", "")
	f.file(t, own, &gone, "Songs/Ann Example/Old Tune.gp", 1)

	common := f.entry(t, nil, "book", "Common Book", "", "")
	f.file(t, shared, &common, "Common/book.pdf", 1)
	renamed := f.entry(t, &ada, "document", "scan_1", "", "")
	f.exec(t, `UPDATE entries SET own_title = 'Lead Sheet', own_kind = 'tab' WHERE id = $1`, renamed)
	takenOff := f.entry(t, &ada, "track", "Backing", "", "")
	hidden := f.entry(t, &bob, "tab", "Unshared Since", "", "")
	f.file(t, theirs, &hidden, "Hidden.gp", 1)
	setAside := f.entry(t, &ada, "tab", "Set Aside", "", "")
	f.file(t, own, nil, "Left/aside.gp", 1)
	f.exec(t, `UPDATE files SET left_out = true, former_entry_id = $1 WHERE path = 'Left/aside.gp'`, setAside)
	joinedTo := f.entry(t, &ada, "book", "Joined Book", "", "")
	joined := f.entry(t, &ada, "book", "Equal Book", "", "")
	f.file(t, own, &joinedTo, "Books/Equal.pdf", 1)
	f.exec(t, `UPDATE files SET former_entry_id = $1 WHERE path = 'Books/Equal.pdf'`, joined)

	earlier, later := exportedAt().Add(-2*time.Hour), exportedAt().Add(-time.Hour)
	// The one made later has the smaller ID.
	deleted := f.song(t, ada, later, "Old Tune", "Ann Example", "Old Tune")
	f.exec(t, `UPDATE songs SET deleted = true WHERE id = $1`, deleted)

	mine := f.song(t, ada, earlier, "My Tune", "", "")
	f.exec(t, `UPDATE songs SET corrected = true, opened_at = $2 WHERE id = $1`, mine, later)
	f.attach(t, mine, common, "page 42")
	f.attach(t, mine, renamed, "")
	f.attach(t, mine, takenOff, "")
	f.exec(t, `UPDATE song_entries SET detached = true WHERE entry_id = $1`, takenOff)
	f.attach(t, mine, hidden, "Note On Hidden")
	f.attach(t, mine, setAside, "Note On Set Aside")
	f.attach(t, mine, joined, "page 7")
	f.attach(t, mine, joinedTo, "")
	f.exec(t, `UPDATE song_entries SET detached = true WHERE entry_id = $1`, joinedTo)
	second := f.link(t, mine, later, "https://example.com/b", "page", "")
	first := f.link(t, mine, earlier, "https://example.com/a", "tab", "Solo")

	theirSong := f.song(t, bob, earlier, "Bob Tune", "Bob Band", "")
	f.attach(t, theirSong, common, "Bob Note")
	f.link(t, theirSong, earlier, "https://bob.example.com", "tab", "Bob Link")
	f.sites(t, bob, `[{"name":"Bob Site","url":"https://bob.example.com/?q={query}"}]`)
	f.sites(t, ada, `[{"name":"Second","url":"https://example.com/2?q={query}"},`+
		`{"name":"First","url":"https://example.com/1?q={query}"}]`)

	files := f.exportOf(t, ada)

	var followed uuid.UUID
	err := f.pool.QueryRow(context.Background(),
		`SELECT id FROM songs WHERE user_id = $1 AND title = 'Long Road'`, ada).Scan(&followed)
	if err != nil {
		t.Fatalf("the song of the new file: %v", err)
	}

	requireEqualJSON(t, "songs.json", files["songs.json"], map[string]any{
		"songs": []map[string]any{
			{
				"id": mine, "title": "My Tune", "artist": "", "corrected": true, "deleted": false,
				"created_at": ts(earlier), "opened_at": ts(later), "place": nil,
				"entries": []map[string]any{
					attached(common, "book", "Common Book", true, false, false, "page 42"),
					attached(renamed, "tab", "Lead Sheet", false, false, false, ""),
					attached(takenOff, "track", "Backing", false, false, true, ""),
					attached(joinedTo, "book", "Joined Book", false, false, false, "page 7"),
				},
				"links": []map[string]any{
					{
						"id": first, "url": "https://example.com/a", "kind": "tab", "name": "Solo",
						"created_at": ts(earlier),
					},
					{
						"id": second, "url": "https://example.com/b", "kind": "page", "name": "",
						"created_at": ts(later),
					},
				},
			},
			{
				"id": deleted, "title": "Old Tune", "artist": "Ann Example", "corrected": false, "deleted": true,
				"created_at": ts(later), "opened_at": nil,
				"place":   map[string]any{"title": "Old Tune", "artist": "Ann Example"},
				"entries": []map[string]any{attached(gone, "tab", "Old Tune", false, true, false, "")},
				"links":   []any{},
			},
			{
				"id": followed, "title": "Long Road", "artist": "Ann Example", "corrected": false, "deleted": false,
				"created_at": ts(f.clock.Now()), "opened_at": nil,
				"place":   map[string]any{"title": "Long Road", "artist": "Ann Example"},
				"entries": []map[string]any{attached(road, "tab", "Long Road", false, true, false, "")},
				"links":   []any{},
			},
		},
		"search_sites": []map[string]any{
			{"name": "Second", "url": "https://example.com/2?q={query}"},
			{"name": "First", "url": "https://example.com/1?q={query}"},
		},
	})

	if strings.Contains(string(files["library.json"]), "Common") {
		t.Errorf("library.json = %s, want nothing of the shared library", files["library.json"])
	}

	for name, content := range files {
		for _, other := range []string{"Bob Tune", "Bob Note", "Bob Link", "Bob Site", "bob.example.com", "Unshared"} {
			if strings.Contains(string(content), other) {
				t.Errorf("%s contains %q", name, other)
			}
		}
	}
}

// No list of one's own is not the same as an empty one, with which a user wants no sites.
func TestAnEmptyListOfSearchSitesIsAnEmptyList(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ada := f.user(t, adaEmail, "Ada Lovelace", exportedAt())

	requireEqualJSON(t, "songs.json", f.exportOf(t, ada)["songs.json"], emptySongs())

	f.sites(t, ada, `[]`)
	requireEqualJSON(t, "songs.json", f.exportOf(t, ada)["songs.json"],
		map[string]any{"songs": []any{}, "search_sites": []any{}})
}

func TestAnExportFailsWhenTheSongsCannotFollowTheFiles(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ada := f.user(t, adaEmail, "Ada Lovelace", exportedAt())
	own := f.library(t, &ada, nil, "Own", "folder")
	road := f.entry(t, &ada, "tab", "Long Road", "", "")
	f.file(t, own, &road, "Songs/Ann Example/Long Road.gp", 1)
	f.exec(t, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE ''refused''; END'`)
	f.exec(t, `CREATE TRIGGER refuse BEFORE INSERT ON songs FOR EACH ROW EXECUTE FUNCTION refuse()`)

	if _, err := f.builder.Build(context.Background(), export.Request{UserID: ada}); err == nil {
		t.Fatal("Build succeeded, want an error")
	}

	var events int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM security_events").Scan(&events); err != nil {
		t.Fatalf("counting events: %v", err)
	}

	if events != 0 {
		t.Errorf("security events = %d, want none", events)
	}
}
