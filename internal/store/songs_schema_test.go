package store_test

import (
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file pin the constraints, the cascades and the generated columns of the tables of songs
// (00005_songs.sql) with plain SQL, so they hold whatever the query layer does.

// songRow is a song of the user with a title of its own, which was made by hand.
func songRow(userID uuid.UUID) row {
	id := uuid.NewV7()

	return row{
		"id": id, "created_at": schemaNow(), "user_id": userID, "title": "Song " + id.String(),
		"artist": "The Placeholders", "corrected": true,
	}
}

// songLinkRow is a link of the song.
func songLinkRow(songID uuid.UUID) row {
	return row{
		"id": uuid.NewV7(), "song_id": songID, "created_at": schemaNow(), "url": "https://example.com/tab",
		"kind": "tab",
	}
}

// filledSong stores a song of the user with an attached entry of theirs and a link.
func filledSong(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID) (songID, entryID uuid.UUID) {
	t.Helper()

	songID = stored(t, pool, "songs", songRow(userID))
	entryID = stored(t, pool, "entries", entryRow(userID).with(row{"kind": "tab"}))

	mustInsert(t, pool, "song_entries", row{"song_id": songID, "entry_id": entryID})
	mustInsert(t, pool, "song_links", songLinkRow(songID))

	return songID, entryID
}

func TestSongsAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID, other := newUser(t, pool), newUser(t, pool)

	// The accents are one character each here, and two in the case below.
	named := row{"title": "\u00c9t\u00e9", "artist": "Les D\u00e9mos"}
	sameName := func(set row) violation { return violation{set, uniqueViolation, "songs_user_id_name_key_key"} }

	mustInsert(t, pool, "songs", songRow(userID).with(named))
	mustInsert(t, pool, "songs", songRow(userID).with(row{
		"title": "Deleted", "place_title": "Deleted", "place_artist": "The Placeholders", "deleted": true,
	}))

	fresh := func() row { return songRow(userID) }

	requireAccepted(t, pool, "songs", fresh, map[string]row{
		"one of a place":              {"place_title": "Long Road", "place_artist": "Nobody", "corrected": false},
		"one that was opened":         {"opened_at": schemaNow()},
		"one that was deleted":        {"place_title": "Short Road", "deleted": true},
		"the title by another artist": {"title": named["title"]},
		"the title without an artist": {"title": named["title"], "artist": ""},
		"the name for another user":   named.with(row{"user_id": other}),
		// What separates artist and title is no part of either.
		"a slash in the artist": {"artist": "AC/DC", "title": "Warm-up"},
		"a slash in the title":  {"artist": "AC", "title": "DC/Warm-up"},
	})
	requireRefused(t, pool, "songs", fresh, map[string]violation{
		"the same name":         sameName(named),
		"in upper case":         sameName(row{"title": "\u00c9T\u00c9", "artist": "LES D\u00c9MOS"}),
		"in lower case":         sameName(row{"title": "\u00e9t\u00e9", "artist": "les d\u00e9mos"}),
		"with accents apart":    sameName(row{"title": "E\u0301te\u0301", "artist": "Les De\u0301mos"}),
		"apart, in upper case":  sameName(row{"title": "E\u0301TE\u0301", "artist": "LES DE\u0301MOS"}),
		"name of a deleted one": sameName(row{"title": "deleted"}),
		"deleted without a place": check("songs_deleted_check",
			row{"deleted": true}),
		"user that is not there": {row{"user_id": uuid.NewV7()}, foreignKeyError, "songs_user_id_fkey"},
	})
}

func TestSongEntriesAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	songID, takenEntry := filledSong(t, pool, userID)
	anotherSong := stored(t, pool, "songs", songRow(userID))

	fresh := func() row {
		return row{"song_id": songID, "entry_id": stored(t, pool, "entries", entryRow(userID))}
	}

	requireAccepted(t, pool, "song_entries", fresh, map[string]row{
		"one of a place":            {"automatic": true},
		"one that was taken off":    {"automatic": true, "detached": true},
		"one with a note":           {"note": "page 42"},
		"the entry of another song": {"song_id": anotherSong, "entry_id": takenEntry},
	})
	requireRefused(t, pool, "song_entries", fresh, map[string]violation{
		"the entry once more":     {row{"entry_id": takenEntry}, uniqueViolation, "song_entries_pkey"},
		"song that is not there":  {row{"song_id": uuid.NewV7()}, foreignKeyError, "song_entries_song_id_fkey"},
		"entry that is not there": {row{"entry_id": uuid.NewV7()}, foreignKeyError, "song_entries_entry_id_fkey"},
	})
}

func TestSongLinksAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	songID := stored(t, pool, "songs", songRow(newUser(t, pool)))
	fresh := func() row { return songLinkRow(songID) }

	requireAccepted(t, pool, "song_links", fresh, map[string]row{
		"a tab":    {"kind": "tab"},
		"a track":  {"kind": "track"},
		"a lesson": {"kind": "lesson"},
		"a page":   {"kind": "page", "name": "About it"},
	})
	requireRefused(t, pool, "song_links", fresh, map[string]violation{
		"an unknown kind":        check("song_links_kind_check", row{"kind": "video"}),
		"song that is not there": {row{"song_id": uuid.NewV7()}, foreignKeyError, "song_links_song_id_fkey"},
	})
}

// A user has one list of search sites. An empty one is a list, too.
func TestSearchSiteListsAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	taken := newUser(t, pool)

	mustInsert(t, pool, "search_site_lists", row{"user_id": taken, "sites": `[]`})

	fresh := func() row { return row{"user_id": newUser(t, pool), "sites": `[]`} }

	requireAccepted(t, pool, "search_site_lists", fresh, map[string]row{
		"with a site": {"sites": `[{"name": "Example", "url": "https://example.com/?q={query}"}]`},
	})
	requireRefused(t, pool, "search_site_lists", fresh, map[string]violation{
		"a second list": {row{"user_id": taken}, uniqueViolation, "search_site_lists_pkey"},
		"user that is not there": {
			row{"user_id": uuid.NewV7()}, foreignKeyError, "search_site_lists_user_id_fkey",
		},
	})
}

// Deleting a user deletes their songs with all that belongs to them, and nothing of another user.
func TestDeletingAUserDeletesTheirSongs(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	gone, kept := newUser(t, pool), newUser(t, pool)

	for _, userID := range []uuid.UUID{gone, kept} {
		filledSong(t, pool, userID)
		mustInsert(t, pool, "search_site_lists", row{"user_id": userID, "sites": `[]`})
	}

	mustExec(t, pool, `DELETE FROM users WHERE id = $1`, gone)

	for _, table := range []string{"songs", "song_entries", "song_links", "search_site_lists"} {
		requireEqual(t, table+" left", count(t, pool, `SELECT count(*) FROM `+table), 1)
	}

	requireEqual(t, "songs of the other user", count(t, pool,
		`SELECT count(*) FROM songs WHERE user_id = $1`, kept), 1)
}

// An attachment goes with its song and with its entry; the other one of the two stays.
func TestAnAttachmentGoesWithItsSongAndItsEntry(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	goneSong, _ := filledSong(t, pool, userID)
	keptSong, goneEntry := filledSong(t, pool, userID)

	mustExec(t, pool, `DELETE FROM songs WHERE id = $1`, goneSong)
	requireEqual(t, "attachments without the song", count(t, pool, `SELECT count(*) FROM song_entries`), 1)
	requireEqual(t, "links without the song", count(t, pool, `SELECT count(*) FROM song_links`), 1)
	requireEqual(t, "entries without the song", count(t, pool, `SELECT count(*) FROM entries`), 2)

	mustExec(t, pool, `DELETE FROM entries WHERE id = $1`, goneEntry)
	requireEqual(t, "attachments without the entry", count(t, pool, `SELECT count(*) FROM song_entries`), 0)
	requireEqual(t, "the song without the entry", count(t, pool,
		`SELECT count(*) FROM songs WHERE id = $1`, keptSong), 1)
}

// A song is found by the words of its title and artist, whatever separates them and however an accent is written.
func TestTheWordsOfASongAreSearched(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	songID := stored(t, pool, "songs", songRow(newUser(t, pool)).with(row{
		"title": "Long_Road <take two>", "artist": "AC/DC U\u0308bung", "place_title": "Elsewhere",
	}))

	requireFound := func(want int, queries ...string) {
		t.Helper()

		for _, query := range queries {
			requireEqual(t, "songs found by "+query, count(t, pool,
				`SELECT count(*) FROM songs WHERE search @@ to_tsquery('simple', $1)`, query), want)
		}
	}

	requireFound(1, "long:A", "road:A", "take", "two", "ac", "dc:A", "\u00fcbung", "lon:* & dc")
	requireFound(0, "elsewhere", "short")

	mustExec(t, pool, `UPDATE songs SET title = 'Short Road' WHERE id = $1`, songID)
	requireFound(1, "short", "road")
	requireFound(0, "long")
}
