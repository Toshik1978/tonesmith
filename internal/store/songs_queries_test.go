package store_test

import (
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// 004/FR-001: the songs of a user, with their attachments, are those of that user alone, deleted songs and detached
// attachments included.
func TestSongsAreListedWithTheirAttachments(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	queries, ctx := dbq.New(pool), t.Context()
	userID, other := newUser(t, pool), newUser(t, pool)

	linked, entryID := filledSong(t, pool, userID)
	deleted := stored(t, pool, "songs", songRow(userID).with(row{
		"title": "Long Road", "artist": "Nobody", "place_title": "long road", "place_artist": "nobody",
		"corrected": false, "deleted": true,
	}))

	mustInsert(t, pool, "song_entries", row{
		"song_id": deleted, "entry_id": entryID, "automatic": true, "detached": true, "note": "page 42",
	})
	filledSong(t, pool, other)

	songs, err := queries.ListSongsToFollow(ctx, userID)
	requireNoError(t, "ListSongsToFollow", err)

	if len(songs) != 2 {
		t.Fatalf("%d songs, want 2", len(songs))
	}

	requireEqual(t, "first song", songs[0].ID, linked)
	requireEqual(t, "the first song has a link", songs[0].HasLinks, true)
	requireEqual(t, "second song", songs[1], dbq.ListSongsToFollowRow{
		ID:          deleted,
		Title:       "Long Road",
		Artist:      "Nobody",
		PlaceTitle:  "long road",
		PlaceArtist: "nobody",
		Deleted:     true,
	})

	attachments, err := queries.ListSongEntriesToFollow(ctx, userID)
	requireNoError(t, "ListSongEntriesToFollow", err)

	if len(attachments) != 2 {
		t.Fatalf("%d attachments, want 2", len(attachments))
	}

	requireEqual(t, "first attachment", attachments[0], dbq.SongEntry{SongID: linked, EntryID: entryID})
	requireEqual(t, "second attachment", attachments[1], dbq.SongEntry{
		SongID: deleted, EntryID: entryID, Automatic: true, Detached: true, Note: "page 42",
	})
}

// placedFile stores a file at the path in the library, whose entry is of the kind, and returns the ID of the entry.
func placedFile(t *testing.T, pool *pgxpool.Pool, library row, path string, entry row) uuid.UUID {
	t.Helper()

	entryID := stored(t, pool, "entries", entryRow(uuid.UUID{}).with(row{"owner_id": library["owner_id"]}).with(entry))

	mustInsert(t, pool, "files", fileRow(uuid.UUID{}).with(row{
		"library_id": library["id"], "path": path, "entry_id": entryID,
	}))

	return entryID
}

// The files that give songs are those below Songs, in the libraries of the user and the shared ones, that stand for
// themselves. They come in the order of their paths.
func TestFilesOfSongsAreListed(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID, other := newUser(t, pool), newUser(t, pool)
	mine, shared, foreign := libraryRow(userID), sharedLibraryRow(), libraryRow(other)

	for _, library := range []row{mine, shared, foreign} {
		mustInsert(t, pool, "libraries", library)
	}

	tab, book := row{"kind": "tab"}, row{"kind": "book"}

	want := []dbq.ListFilesOfSongsRow{
		{EntryID: placedFile(t, pool, mine, "Songs/A/One.gp", tab), Path: "Songs/A/One.gp"},
		{EntryID: placedFile(t, pool, shared, "Songs/B/Two/a.mp3", row{"kind": "track"}), Path: "Songs/B/Two/a.mp3"},
		{EntryID: placedFile(t, pool, mine, "Songs/Three.mp4", row{"kind": "video"}), Path: "Songs/Three.mp4"},
		{
			EntryID: placedFile(t, pool, mine, "Songs/a/Four.pdf", row{"kind": "book", "own_kind": "document"}),
			Path:    "Songs/a/Four.pdf",
		},
		{EntryID: placedFile(t, pool, mine, "songs/A/Five.gp", tab), Path: "songs/A/Five.gp"},
	}

	mustExec(t, pool, `UPDATE files SET missing_since = $1 WHERE path = 'Songs/A/One.gp'`, schemaNow())

	placedFile(t, pool, foreign, "Songs/A/Foreign.gp", tab)
	placedFile(t, pool, mine, "Songs/A/Book.pdf", book)
	placedFile(t, pool, mine, "Songs/A/Corrected.gp", row{"kind": "tab", "own_kind": "book"})
	placedFile(t, pool, mine, "Songs/A/Course.mp4", row{"kind": "course"})
	placedFile(t, pool, mine, "Tracks/Songs/One.gp", tab)
	placedFile(t, pool, mine, "Songs too/A/One.gp", tab)
	mustInsert(t, pool, "files", fileRow(uuid.UUID{}).with(row{"library_id": mine["id"], "path": "Songs/A/Waits.gp"}))
	mustInsert(t, pool, "files", fileRow(uuid.UUID{}).with(row{
		"library_id": mine["id"], "path": "Songs/A/Left out.gp", "left_out": true,
	}))

	got, err := dbq.New(pool).ListFilesOfSongs(t.Context(), userID)
	requireNoError(t, "ListFilesOfSongs", err)

	if len(got) != len(want) {
		t.Fatalf("files = %+v, want %+v", got, want)
	}

	for i := range want {
		requireEqual(t, "file", got[i], want[i])
	}
}
