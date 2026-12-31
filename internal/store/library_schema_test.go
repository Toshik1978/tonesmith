package store_test

import (
	"context"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file pin the constraints, the cascades and the search columns of the tables of the library
// (00004_library.sql) with plain SQL, so they hold whatever the query layer does.

// libraryRow is a library of the owner with a folder of its own.
func libraryRow(ownerID uuid.UUID) row {
	id := uuid.NewV7()

	return row{
		"id": id, "created_at": schemaNow(), "owner_id": ownerID, "name": "Books", "kind": "folder",
		"path": "/srv/library/" + id.String(), "state": "new",
	}
}

// sharedLibraryRow is a library of everyone, which nobody is named to have confirmed.
func sharedLibraryRow() row {
	return libraryRow(uuid.UUID{}).with(row{"owner_id": nil, "shared_at": schemaNow()})
}

// fileRow is a file of the library with a path of its own.
func fileRow(libraryID uuid.UUID) row {
	id := uuid.NewV7()

	return row{
		"id": id, "library_id": libraryID, "path": "Tracks/" + id.String() + ".mp3", "size": 10,
		"modified_at": schemaNow(), "identity": hashOf(1, 32), "kind": "track", "facts_state": "waiting",
	}
}

// entryRow is a book of the owner.
func entryRow(ownerID uuid.UUID) row {
	return row{"id": uuid.NewV7(), "owner_id": ownerID, "kind": "book", "title": "Setup", "guessed": false}
}

// stored inserts r into table and returns its id.
func stored(t *testing.T, pool *pgxpool.Pool, table string, r row) uuid.UUID {
	t.Helper()

	mustInsert(t, pool, table, r)

	id, ok := r["id"].(uuid.UUID)
	requireEqual(t, "the row of "+table+" has an id", ok, true)

	return id
}

func mustExec(t *testing.T, pool *pgxpool.Pool, query string, args ...any) {
	t.Helper()

	_, err := pool.Exec(context.Background(), query, args...)
	requireNoError(t, query, err)
}

func TestLibrariesAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	taken := libraryRow(userID)

	mustInsert(t, pool, "libraries", taken)

	fresh := func() row { return libraryRow(userID) }

	requireAccepted(t, pool, "libraries", fresh, map[string]row{
		"a library of Calibre":           {"kind": "calibre", "tag": "Guitar"},
		"one that is being read":         {"state": "reading"},
		"one that is ready":              {"state": "ready", "last_read_at": schemaNow(), "fingerprint": "f1"},
		"one that is unreachable":        {"state": "unreachable"},
		"one that failed":                {"state": "failed"},
		"one without tagged books":       {"state": "no_tagged_books"},
		"a shared one":                   {"owner_id": nil, "shared_by": userID, "shared_at": schemaNow()},
		"a folder with dots in its name": {"path": "/srv/..library/a..b/.c"},
		"a folder that accepts files":    {"accepts_files": true},
	})
	requireRefused(t, pool, "libraries", fresh, map[string]violation{
		"an unknown kind":           check("libraries_kind_check", row{"kind": "itunes"}),
		"an unknown state":          check("libraries_state_check", row{"state": "paused"}),
		"a relative folder":         check("libraries_path_check", row{"path": "srv/library"}),
		"a folder with a step up":   check("libraries_path_check", row{"path": "/srv/../etc"}),
		"another spelling, a dot":   check("libraries_path_check", row{"path": "/srv/./library"}),
		"another spelling, a slash": check("libraries_path_check", row{"path": "/srv/library/"}),
		"another spelling, slashes": check("libraries_path_check", row{"path": "/srv//library"}),
		"shared without a time":     check("libraries_shared_at_check", row{"owner_id": nil, "shared_by": userID}),
		"a library of Calibre that accepts files": check("libraries_accepts_files_check",
			row{"kind": "calibre", "accepts_files": true}),
		"a shared folder that accepts files": check("libraries_accepts_files_check",
			row{"owner_id": nil, "shared_at": schemaNow(), "accepts_files": true}),
		"a folder that is connected": {row{"path": taken["path"]}, uniqueViolation, "libraries_path_key"},
		"owner that is not there":    {row{"owner_id": uuid.NewV7()}, foreignKeyError, "libraries_owner_id_fkey"},
	})
}

func TestFilesAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	libraryID := stored(t, pool, "libraries", libraryRow(userID))
	taken := fileRow(libraryID)

	mustInsert(t, pool, "files", taken)

	fresh := func() row { return fileRow(libraryID) }
	inAnother := row{"library_id": stored(t, pool, "libraries", libraryRow(userID)), "path": taken["path"]}

	requireAccepted(t, pool, "files", fresh, map[string]row{
		"a tab":                         {"kind": "tab", "tuning": "E A D G B E"},
		"a video":                       {"kind": "video"},
		"a document":                    {"kind": "document"},
		"an e-book":                     {"kind": "ebook"},
		"another kind":                  {"kind": "other"},
		"one that was read":             {"facts_state": "read", "facts_version": 1},
		"one that cannot be read":       {"facts_state": "unreadable", "facts_version": 1},
		"one that is missing":           {"missing_since": schemaNow()},
		"dots within names":             {"path": "a..b/..c/d../...mp3"},
		"the same path elsewhere":       inAnother,
		"the same content once more":    {"identity": taken["identity"]},
		"a name with a line break":      {"path": "Tracks/one\ntwo.mp3"},
		"a name in another script":      {"path": "Треки/Вступление.mp3"},
		"a file at the top of a folder": {"path": "notes.txt"},
	})
	requireRefused(t, pool, "files", fresh, map[string]violation{
		"an empty path":          check("files_path_check", row{"path": ""}),
		"an absolute path":       check("files_path_check", row{"path": "/etc/passwd"}),
		"a step up":              check("files_path_check", row{"path": "../secret"}),
		"a step up in between":   check("files_path_check", row{"path": "Tracks/../../secret"}),
		"a step up at the end":   check("files_path_check", row{"path": "Tracks/.."}),
		"another spelling":       check("files_path_check", row{"path": "Tracks/./a.mp3"}),
		"two slashes":            check("files_path_check", row{"path": "Tracks//a.mp3"}),
		"a slash at the end":     check("files_path_check", row{"path": "Tracks/"}),
		"an identity too short":  check("files_identity_check", row{"identity": hashOf(1, 31)}),
		"an identity too long":   check("files_identity_check", row{"identity": hashOf(1, 33)}),
		"an unknown kind":        check("files_kind_check", row{"kind": "song"}),
		"an unknown facts state": check("files_facts_state_check", row{"facts_state": "locked"}),
		"a path that is taken":   {row{"path": taken["path"]}, uniqueViolation, "files_library_id_path_key"},
		"library that is not there": {
			row{"library_id": uuid.NewV7()}, foreignKeyError, "files_library_id_fkey",
		},
		"entry that is not there": {row{"entry_id": uuid.NewV7()}, foreignKeyError, "files_entry_id_fkey"},
	})
}

func TestEntriesAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	calibre := stored(t, pool, "libraries", libraryRow(userID).with(row{"kind": "calibre"}))
	another := stored(t, pool, "libraries", libraryRow(userID).with(row{"kind": "calibre"}))

	mustInsert(t, pool, "entries", entryRow(userID).with(row{"calibre_library_id": calibre, "calibre_uuid": "b1"}))

	fresh := func() row { return entryRow(userID) }

	requireAccepted(t, pool, "entries", fresh, map[string]row{
		"a course":                         {"kind": "course"},
		"a tab":                            {"kind": "tab"},
		"a track":                          {"kind": "track"},
		"a video":                          {"kind": "video"},
		"a document corrected to a book":   {"kind": "document", "own_kind": "book"},
		"a shared one":                     {"owner_id": nil},
		"a paper book by hand":             {"by_hand": true},
		"another book of the library":      {"calibre_library_id": calibre, "calibre_uuid": "b2"},
		"the same book of another library": {"calibre_library_id": another, "calibre_uuid": "b1"},
	})
	requireRefused(t, pool, "entries", fresh, map[string]violation{
		"an unknown kind":           check("entries_kind_check", row{"kind": "ebook"}),
		"an unknown corrected kind": check("entries_own_kind_check", row{"own_kind": "song"}),
		"by hand without an owner":  check("entries_by_hand_check", row{"by_hand": true, "owner_id": nil}),
		"a library without a book":  check("entries_calibre_uuid_check", row{"calibre_library_id": calibre}),
		"a book that is stored": {
			row{"calibre_library_id": calibre, "calibre_uuid": "b1"},
			uniqueViolation,
			"entries_calibre_library_id_calibre_uuid_key",
		},
		"owner that is not there": {row{"owner_id": uuid.NewV7()}, foreignKeyError, "entries_owner_id_fkey"},
		"place in a library that is not there": {
			row{"place_library_id": uuid.NewV7()}, foreignKeyError, "entries_place_library_id_fkey",
		},
	})
}

// A file that a user left out is part of nothing.
func TestAFileThatIsLeftOutHasNoEntry(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	libraryID := stored(t, pool, "libraries", libraryRow(userID))
	entryID := stored(t, pool, "entries", entryRow(userID))
	file := func() row { return fileRow(libraryID) }

	requireAccepted(t, pool, "files", file, map[string]row{"left out": {"left_out": true}})
	requireRefused(t, pool, "files", file, map[string]violation{
		"left out, but with an entry": check("files_left_out_check", row{"left_out": true, "entry_id": entryID}),
		"a former entry that is not there": {
			row{"former_entry_id": uuid.NewV7()}, foreignKeyError, "files_former_entry_id_fkey",
		},
	})
}

func TestPlacementsAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	libraryID := stored(t, pool, "libraries", libraryRow(userID))
	entryID := stored(t, pool, "entries", entryRow(userID))

	placement := func() row {
		return row{"library_id": libraryID, "path": uuid.NewV7().String(), "choice": "single"}
	}
	taken := placement()

	mustInsert(t, pool, "placements", taken)

	requireAccepted(t, pool, "placements", placement, map[string]row{
		"part of an entry": {"choice": "entry", "entry_id": entryID},
		"joined itself":    {"choice": "entry", "entry_id": entryID, "automatic": true},
		"a new book":       {"choice": "new", "entry_id": entryID},
		"left out":         {"choice": "left_out"},
		"songs by artist":  {"choice": "songs"},
		"one song":         {"choice": "song"},
	})
	requireRefused(t, pool, "placements", placement, map[string]violation{
		"an unknown choice":       check("placements_choice_check", row{"choice": "later"}),
		"part of no entry":        check("placements_entry_id_check", row{"choice": "entry"}),
		"a new book that is none": check("placements_entry_id_check", row{"choice": "new"}),
		"a new book by itself": check("placements_automatic_check",
			row{"choice": "new", "entry_id": entryID, "automatic": true}),
		"single, but with an entry": check("placements_entry_id_check", row{"entry_id": entryID}),
		"left out, but with an entry": check("placements_entry_id_check",
			row{"choice": "left_out", "entry_id": entryID}),
		"a step up":                check("placements_path_check", row{"path": "../x"}),
		"another spelling":         check("placements_path_check", row{"path": "Old/"}),
		"a second one of a folder": {row{"path": taken["path"]}, uniqueViolation, "placements_pkey"},
		"library that is not there": {
			row{"library_id": uuid.NewV7()}, foreignKeyError, "placements_library_id_fkey",
		},
		"entry that is not there": {
			row{"choice": "entry", "entry_id": uuid.NewV7()}, foreignKeyError, "placements_entry_id_fkey",
		},
	})
}

// filledLibrary stores the library with one entry that holds one file, and the placement that put it there.
func filledLibrary(t *testing.T, pool *pgxpool.Pool, library row) (libraryID, entryID, fileID uuid.UUID) {
	t.Helper()

	libraryID = stored(t, pool, "libraries", library)
	entryID = stored(t, pool, "entries", entryRow(uuid.UUID{}).with(row{
		"owner_id": library["owner_id"], "calibre_library_id": libraryID, "calibre_uuid": "b1",
	}))
	fileID = stored(t, pool, "files", fileRow(libraryID).with(row{"entry_id": entryID}))

	mustInsert(t, pool, "placements", row{
		"library_id": libraryID, "path": "Old", "choice": "entry", "entry_id": entryID,
	})

	return libraryID, entryID, fileID
}

// Deleting a user deletes all of their library, and nothing of another user or of a shared library.
func TestDeletingAUserEmptiesTheirLibrary(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	gone, kept := newUser(t, pool), newUser(t, pool)

	filledLibrary(t, pool, libraryRow(gone))
	mustInsert(t, pool, "entries", entryRow(gone).with(row{"by_hand": true}))

	keptLibrary, _, _ := filledLibrary(t, pool, libraryRow(kept))
	sharedLibrary, _, _ := filledLibrary(t, pool, sharedLibraryRow().with(row{"shared_by": gone}))

	mustExec(t, pool, `DELETE FROM users WHERE id = $1`, gone)

	for _, table := range []string{"libraries", "files", "entries", "placements"} {
		requireEqual(t, table+" left", count(t, pool, `SELECT count(*) FROM `+table), 2)
	}

	requireEqual(t, "libraries of others", count(t, pool,
		`SELECT count(*) FROM libraries WHERE id IN ($1, $2)`, keptLibrary, sharedLibrary), 2)
	requireEqual(t, "the shared library keeps the time of the confirmation", count(t, pool,
		`SELECT count(*) FROM libraries WHERE id = $1 AND shared_by IS NULL AND shared_at IS NOT NULL`,
		sharedLibrary), 1)
}

// Deleting a library deletes its files and placements. Its entries stay, for they may hold files of another library,
// and lose what pointed into the library.
func TestDeletingALibraryDeletesItsFilesAndPlacements(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	gone, entryID, _ := filledLibrary(t, pool, libraryRow(userID))
	_, _, keptFile := filledLibrary(t, pool, libraryRow(userID))

	mustExec(t, pool, `UPDATE files SET entry_id = $1 WHERE id = $2`, entryID, keptFile)
	mustExec(t, pool, `DELETE FROM libraries WHERE id = $1`, gone)

	requireEqual(t, "files left", count(t, pool, `SELECT count(*) FROM files`), 1)
	requireEqual(t, "placements left", count(t, pool, `SELECT count(*) FROM placements`), 1)
	requireEqual(t, "the entry stays with the file of the other library", count(t, pool, `
		SELECT count(*) FROM entries JOIN files ON files.entry_id = entries.id
		WHERE entries.id = $1 AND files.id = $2
			AND entries.calibre_library_id IS NULL`, entryID, keptFile), 1)
}

// Deleting an entry takes back the decision that put a folder there; the files stay and can be filed again.
func TestDeletingAnEntryKeepsItsFiles(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	_, entryID, fileID := filledLibrary(t, pool, libraryRow(newUser(t, pool)))

	mustExec(t, pool, `DELETE FROM entries WHERE id = $1`, entryID)

	requireEqual(t, "the file without an entry", count(t, pool,
		`SELECT count(*) FROM files WHERE id = $1 AND entry_id IS NULL`, fileID), 1)
	requireEqual(t, "placements left", count(t, pool, `SELECT count(*) FROM placements`), 0)
}

// 003/FR-018: every word of a path, a title or a person can be found by itself, whatever separates it in the path.
func TestTheWordsOfAFileAreSearched(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	libraryID := stored(t, pool, "libraries", libraryRow(newUser(t, pool)))

	mustInsert(t, pool, "files", fileRow(libraryID).with(row{
		"path":  "Books/Jane Example - Setup/CD 1/01_intro-track.mp3",
		"title": "AC/DC warm-up", "person": "Sam Sample",
	}))
	mustInsert(t, pool, "files", fileRow(libraryID).with(row{"path": "Уроки/Первый_шаг.pdf"}))

	for _, query := range []string{
		"books", "jane", "example", "setup", "cd", "1", "01", "intro", "track", "mp3", "exam:*", "ac", "dc", "warm",
		"up", "sample", "jane & setup & intro & sample", "уроки", "перв:* & шаг",
	} {
		requireEqual(t, "files found by "+query, count(t, pool,
			`SELECT count(*) FROM files WHERE search @@ to_tsquery('simple', $1)`, query), 1)
	}

	requireEqual(t, "files found by a word that is not there", count(t, pool,
		`SELECT count(*) FROM files WHERE search @@ to_tsquery('simple', 'outro')`), 0)
}

// A Mac writes an accented letter as two characters, the letter and its mark, and a keyboard writes one. What stands
// between angle brackets is a name, not markup.
func TestNamesAreSearchedHoweverTheyAreWritten(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	libraryID := stored(t, pool, "libraries", libraryRow(userID))

	const decomposed = "\u0422\u0438\u0445\u0438\u0438\u0306 U\u0308bung <take two>"

	file := fileRow(libraryID).with(row{"path": decomposed + ".mp3"})
	mustInsert(t, pool, "files", file)
	mustInsert(t, pool, "entries", entryRow(userID).with(row{"title": decomposed}))
	mustInsert(t, pool, "entries", entryRow(userID).with(row{"title": "Other", "description": decomposed}))

	for _, query := range []string{"\u0442\u0438\u0445\u0438\u0439", "\u00fcbung", "take", "two"} {
		requireEqual(t, "files found by "+query, count(t, pool,
			`SELECT count(*) FROM files WHERE search @@ to_tsquery('simple', $1)`, query), 1)
		requireEqual(t, "entries found by "+query, count(t, pool,
			`SELECT count(*) FROM entries WHERE search @@ to_tsquery('simple', $1)`, query), 2)
	}

	requireEqual(t, "the path is kept as it is on the disk", count(t, pool,
		`SELECT count(*) FROM files WHERE path = $1`, file["path"]), 1)
}

// An entry is found by what was read and by its corrections. Names weigh A and descriptions C.
func TestTheWordsOfAnEntryAreSearched(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	entry := entryRow(newUser(t, pool)).with(row{
		"title": "Guitar_Care", "person": "Jane Example", "description": "Strings and frets",
	})
	entryID := stored(t, pool, "entries", entry)

	requireFound := func(want int, queries ...string) {
		t.Helper()

		for _, query := range queries {
			requireEqual(t, "entries found by "+query, count(t, pool,
				`SELECT count(*) FROM entries WHERE search @@ to_tsquery('simple', $1)`, query), want)
		}
	}

	requireFound(1, "guitar:A", "care:A", "jane:A", "strings:C")
	requireFound(0, "strings:A", "guitar:C", "setup")

	mustExec(
		t,
		pool,
		`UPDATE entries SET own_title = 'Setup', own_person = 'Sam Sample', own_description = 'Neck relief'
		WHERE id = $1`,
		entryID,
	)

	requireFound(1, "setup:A", "sample:A", "relief:C", "guitar:A", "jane:A", "strings:C")
	requireFound(0, "relief:A")
}
