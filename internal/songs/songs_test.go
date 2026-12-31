package songs_test

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that the songs of a user are those of the files that they may see, whatever changed that
// (004/FR-002), that one name is one song (004/FR-003), that what the user did to a song stays (004/FR-006), and that
// songs are nobody else's (004/FR-001).

const (
	oldTune  = "Songs/Ann Example/Old Tune/tab.gp"
	solo     = "Songs/Ann Example/Old Tune/solo.gp"
	longRoad = "Songs/Ann Example/Long Road.gp"

	oldTuneSong  = "Ann Example|Old Tune|" + oldTune
	longRoadSong = "Ann Example|Long Road|" + longRoad
)

func madeAt() time.Time { return time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC) }

type fixture struct {
	pool       *pgxpool.Pool
	songs      *songs.Songs
	libraries  *library.Libraries
	readings   *library.Readings
	placements *library.Placements
	root       string
	admin      uuid.UUID
	user       uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	return newFixtureOn(t, testutil.MigratedPool(t))
}

func newFixtureOn(t *testing.T, pool *pgxpool.Pool) *fixture {
	t.Helper()

	root, err := filepath.EvalSymlinks(t.TempDir())
	requireNoError(t, "resolving the folder of the test", err)

	db, clk, roots := store.NewDB(pool), clock.NewFakeClock(madeAt()), []string{root}
	reading := library.ReadingsConfig{
		DB: db, Roots: roots, Clock: clk, Facts: facts.NewReaders(), Logger: testutil.NewLogCapture(t).Logger(),
	}
	f := &fixture{
		pool:  pool,
		songs: songs.NewSongs(db, clk, library.NewAdditions(reading)),
		libraries: library.NewLibraries(library.Config{
			DB: db, Roots: roots, Clock: clk,
			EnqueueReading: func(context.Context, store.Tx, uuid.UUID) error { return nil },
		}),
		readings:   library.NewReadings(reading),
		placements: library.NewPlacements(db),
		root:       root,
	}
	f.admin, f.user = f.newUser(t), f.newUser(t)

	return f
}

func requireNoError(t *testing.T, what string, err error) {
	t.Helper()

	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func (f *fixture) newUser(t *testing.T) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	requireNoError(t, "CreateUser", dbq.New(f.pool).CreateUser(t.Context(), dbq.CreateUserParams{
		ID: id, Email: id.String() + "@example.com", DisplayName: "Ada", CreatedAt: madeAt(),
	}))

	return id
}

// connect connects a folder with these files for owner, without one for everyone, and reads it.
func (f *fixture) connect(t *testing.T, folder string, owner uuid.UUID, files ...string) uuid.UUID {
	t.Helper()

	for _, file := range files {
		f.write(t, folder, file)
	}

	connected, err := f.libraries.Connect(t.Context(), f.admin, library.ConnectInput{
		OwnerID: owner, ConfirmRight: true, Name: "Guitar", Path: filepath.Join(f.root, folder),
	}, client())
	requireNoError(t, "Connect", err)
	f.read(t, connected.ID)

	return connected.ID
}

func (f *fixture) write(t *testing.T, folder, file string) {
	t.Helper()

	path := filepath.Join(f.root, folder, file)
	requireNoError(t, "making a folder", os.MkdirAll(filepath.Dir(path), 0o750))
	requireNoError(t, "writing a file", os.WriteFile(path, []byte(folder+file), 0o600))
}

// move moves a file or folder of the folder "Ada".
func (f *fixture) move(t *testing.T, from, to string) {
	t.Helper()

	requireNoError(t, "moving a file", os.Rename(filepath.Join(f.root, "Ada", from), filepath.Join(f.root, "Ada", to)))
}

func client() auth.ClientInfo { return auth.ClientInfo{IP: netip.MustParseAddr("192.0.2.7")} }

func (f *fixture) read(t *testing.T, id uuid.UUID) {
	t.Helper()

	requireNoError(t, "Read", f.readings.Read(t.Context(), id))
}

func (f *fixture) follow(t *testing.T, user uuid.UUID) {
	t.Helper()

	requireNoError(t, "Follow", f.songs.Follow(t.Context(), user))
}

func (f *fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), query, args...)
	requireNoError(t, query, err)
}

// requireSongs follows the files and requires these songs of user, each as artist, title and the paths of its files.
func (f *fixture) requireSongs(t *testing.T, when string, user uuid.UUID, want ...string) {
	t.Helper()
	f.follow(t, user)
	f.requireStored(t, when, user, want...)
}

func (f *fixture) requireStored(t *testing.T, when string, user uuid.UUID, want ...string) {
	t.Helper()

	var got []string

	err := f.pool.QueryRow(t.Context(), `SELECT coalesce(array_agg(line ORDER BY line COLLATE "C"), '{}') FROM (
		SELECT concat_ws('|', artist, title, (
			SELECT string_agg(path, ' ' ORDER BY path COLLATE "C")
			FROM song_entries JOIN files USING (entry_id) WHERE song_id = songs.id
		)) AS line FROM songs WHERE user_id = $1) AS lines`, user).Scan(&got)
	requireNoError(t, "reading the songs", err)

	slices.Sort(want)

	if !slices.Equal(got, want) {
		t.Errorf("%s: songs = %q, want %q", when, got, want)
	}
}

// ids returns the ID of each song of user by its title.
func (f *fixture) ids(t *testing.T, user uuid.UUID) map[string]uuid.UUID {
	t.Helper()

	rows, err := dbq.New(f.pool).ListSongsToFollow(t.Context(), user)
	requireNoError(t, "ListSongsToFollow", err)

	ids := map[string]uuid.UUID{}
	for _, row := range rows {
		ids[row.Title] = row.ID
	}

	return ids
}

// TestFollowIsPlannedForItsFiles holds the plan of the query, as time says nothing on another machine. After five runs
// the database may keep one plan for any number of files, and with one made for a few the first look at a big library
// took 9.5 seconds (004/SC-005).
func TestFollowIsPlannedForItsFiles(t *testing.T) {
	const followings, songsEach = 7, 20

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, longRoad)

	// A plan belongs to a connection, so there is only one.
	pool, err := store.Open(t.Context(), f.pool.Config().ConnString(), 1)
	requireNoError(t, "Open", err)
	t.Cleanup(pool.Close)

	f.songs = songs.NewSongs(store.NewDB(pool), clock.NewFakeClock(madeAt()), nil)

	for i := range followings {
		for j := range songsEach {
			f.write(t, "Ada", fmt.Sprintf("Songs/Ann Example/Tune %d-%d.mp3", i, j))
		}

		f.read(t, id)
		f.follow(t, f.user)
	}

	var forFiles, forAny int

	requireNoError(t, "asking for the plans", pool.QueryRow(t.Context(), `SELECT custom_plans, generic_plans
		FROM pg_prepared_statements WHERE statement LIKE '-- name: CreateSongEntriesToFollow %'`).Scan(&forFiles, &forAny))

	if forFiles != followings || forAny != 0 {
		t.Errorf("%d attachings were planned for their files and %d for any number, want all %d for their files",
			forFiles, forAny, followings)
	}
}

func TestSongsFollowAReading(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, longRoad, "Tracks/Drums.mp3")
	f.requireSongs(t, "after the first reading", f.user, oldTuneSong, longRoadSong)

	before := f.ids(t, f.user)

	// The user keeps something with one of the attachments, which stays with the song when its folder is renamed.
	f.exec(t, `UPDATE song_entries SET note = 'page 42' WHERE song_id = $1`, before["Old Tune"])
	f.move(t, "Songs/Ann Example/Old Tune", "Songs/Ann Example/New Tune")
	f.read(t, id)
	f.requireSongs(t, "after a folder was renamed", f.user,
		longRoadSong, "Ann Example|New Tune|Songs/Ann Example/New Tune/tab.gp")

	if after := f.ids(t, f.user); after["New Tune"] != before["Old Tune"] {
		t.Error("the song of the renamed folder is another one")
	}

	var kept int

	requireNoError(t, "counting the notes", f.pool.QueryRow(t.Context(),
		`SELECT count(*) FROM song_entries WHERE note = 'page 42' AND automatic`).Scan(&kept))

	if kept != 1 {
		t.Errorf("%d attachments with the note, want 1", kept)
	}
}

// One file of a folder that moves takes its note to the new song, and the old song stays with the other file.
func TestAnAttachmentMovesWithItsNote(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, solo)
	f.follow(t, f.user)
	f.exec(t, `UPDATE song_entries SET note = 'page 42' FROM files
		WHERE files.entry_id = song_entries.entry_id AND files.path = $1`, oldTune)
	f.move(t, oldTune, longRoad)
	f.read(t, id)
	f.requireSongs(t, "after a file moved", f.user,
		"Ann Example|Old Tune|"+solo, longRoadSong)

	var note string

	requireNoError(t, "reading the note", f.pool.QueryRow(t.Context(),
		`SELECT note FROM song_entries WHERE song_id = $1`, f.ids(t, f.user)["Long Road"]).Scan(&note))

	if note != "page 42" {
		t.Errorf("note = %q, want that of before", note)
	}
}

// requireAttachments follows the files and requires these attachments of the songs of f.user, each as the title of the
// song, whether that is deleted, the path of the file, whether its place brought it, whether it is detached and the
// note.
func (f *fixture) requireAttachments(t *testing.T, when string, want ...string) {
	t.Helper()
	f.follow(t, f.user)

	var got []string

	err := f.pool.QueryRow(t.Context(), `SELECT coalesce(array_agg(line ORDER BY line COLLATE "C"), '{}') FROM (
		SELECT concat_ws('|', songs.title, CASE WHEN deleted THEN 'deleted' ELSE 'shown' END, path,
			CASE WHEN automatic THEN 'automatic' ELSE 'by the user' END,
			CASE WHEN detached THEN 'detached' ELSE 'attached' END, note) AS line
		FROM songs LEFT JOIN song_entries ON song_id = songs.id LEFT JOIN files USING (entry_id)
		WHERE user_id = $1) AS lines`, f.user).Scan(&got)
	requireNoError(t, "reading the attachments", err)

	want = slices.Sorted(slices.Values(want))
	if !slices.Equal(got, want) {
		t.Errorf("%s: attachments = %q, want %q", when, got, want)
	}
}

func TestWhatTheUserDidStaysThroughReadings(t *testing.T) {
	t.Parallel()

	const (
		drums, movedSolo = "Tracks/Drums.mp3", "Songs/Ann Example/Solo.gp"
		laterFile        = "Songs/Ann Example/Long Road.mp3"
	)

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, solo, longRoad, drums)
	f.follow(t, f.user)

	ids := f.ids(t, f.user)
	f.exec(t, `UPDATE songs SET title = 'My Tune', corrected = true WHERE id = $1`, ids["Old Tune"])
	f.exec(t, `UPDATE songs SET title = 'Far Road', corrected = true, deleted = true WHERE id = $1`, ids["Long Road"])
	f.exec(t, `UPDATE song_entries SET detached = true FROM files
		WHERE files.entry_id = song_entries.entry_id AND files.path = $1`, solo)
	f.exec(t, `INSERT INTO song_entries (song_id, entry_id, note)
		SELECT $1, entry_id, 'page 42' FROM files WHERE path = $2`, ids["Old Tune"], drums)

	kept := []string{
		"My Tune|shown|" + oldTune + "|automatic|attached|",
		"My Tune|shown|" + drums + "|by the user|attached|page 42",
		"Far Road|deleted|" + longRoad + "|automatic|attached|",
	}
	f.requireAttachments(t, "before a reading", append(kept, "My Tune|shown|"+solo+"|automatic|detached|")...)

	// The detached file goes to a place of its own, and a file comes to the place of the deleted song.
	f.move(t, solo, movedSolo)
	f.write(t, "Ada", laterFile)
	f.read(t, id)

	kept = append(kept, "Far Road|deleted|"+laterFile+"|automatic|attached|")
	f.requireAttachments(t, "after a reading", append(kept,
		"My Tune|shown|"+movedSolo+"|automatic|detached|", "Solo|shown|"+movedSolo+"|automatic|attached|")...)

	f.move(t, movedSolo, solo)
	f.read(t, id)

	kept = append(kept, "My Tune|shown|"+solo+"|automatic|detached|")
	f.requireAttachments(t, "after the file came back", kept...)

	// Of a deleted song nothing is left once it has no file, though the user had corrected it.
	for _, path := range []string{longRoad, laterFile} {
		_, err := f.placements.Decide(t.Context(), f.user, false, library.Decision{
			Library: id, Path: path, Choice: library.ChoiceLeftOut,
		})
		requireNoError(t, "Decide", err)
	}

	f.requireAttachments(t, "without the files of the deleted song",
		slices.DeleteFunc(kept, func(line string) bool { return strings.HasPrefix(line, "Far Road") })...)
}

// While the songs are compared, the first follows its detached file, leaves its name to the second, and takes that of
// the
// second then. The database refuses two songs of one name at any moment.
func TestASongThatMovesTwiceIsStored(t *testing.T) {
	t.Parallel()

	const (
		first, second = "Songs/Ann Example/First", "Songs/Ann Example/Second"
		away          = "Songs/Ann Example/Third.gp"
	)

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, first+"/one.gp", second+"/two.gp", second+"/three.gp")
	f.follow(t, f.user)

	ids, one, two := f.ids(t, f.user), f.entry(t, first+"/one.gp"), f.entry(t, second+"/two.gp")
	f.detach(t, ids["First"], one)
	f.attach(t, ids["First"], two, nil)
	f.detach(t, ids["Second"], two)

	f.move(t, first+"/one.gp", away)
	f.move(t, second+"/three.gp", first+"/three.gp")
	f.read(t, id)
	f.requireAttachments(t, "after both files moved", "Second|shown|"+away+"|automatic|detached|",
		"Second|shown|"+second+"/two.gp|by the user|attached|", "First|shown|"+second+"/two.gp|automatic|detached|",
		"First|shown|"+first+"/three.gp|automatic|attached|", "Third|shown|"+away+"|automatic|attached|")
}

func TestOneNameInTwoLibrariesIsOneSong(t *testing.T) {
	t.Parallel()

	const shared = "songs/ann example/OLD TUNE.mp3"

	f := newFixture(t)
	f.connect(t, "Shared", uuid.Nil(), shared)
	f.requireSongs(t, "of the shared library", f.user, "ann example|OLD TUNE|"+shared)

	f.connect(t, "Ada", f.user, oldTune)
	f.requireSongs(t, "of both libraries", f.user, oldTuneSong+" "+shared)
}

func TestSongsFollowADecision(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, longRoad)
	f.follow(t, f.user)

	const folder = "Songs/Ann Example/Old Tune"

	_, err := f.placements.Decide(t.Context(), f.user, false, library.Decision{
		Library: id, Path: folder, Choice: library.ChoiceLeftOut,
	})
	requireNoError(t, "Decide", err)
	f.requireSongs(t, "after a folder was left out", f.user, longRoadSong)

	requireNoError(t, "Undo", f.placements.Undo(t.Context(), f.user, false, id, folder, false))
	f.requireSongs(t, "after that was undone", f.user, oldTuneSong, longRoadSong)
}

func TestSongsFollowADisconnectedLibrary(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, longRoad)
	f.follow(t, f.user)
	f.exec(t, `INSERT INTO song_links (id, song_id, created_at, url, kind)
		VALUES ($1, $2, $3, 'https://example.com/tab', 'tab')`, uuid.NewV7(), f.ids(t, f.user)["Old Tune"], madeAt())

	requireNoError(t, "Disconnect", f.libraries.Disconnect(t.Context(), f.admin, id, client()))
	f.requireSongs(t, "after the library went", f.user, "Ann Example|Old Tune")
}

func TestSongsFollowTheAudienceOfALibrary(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	other := f.newUser(t)
	id := f.connect(t, "Shared", uuid.Nil(), oldTune)
	f.requireSongs(t, "of a shared library", f.user, oldTuneSong)
	f.requireSongs(t, "of a shared library, for another", other, oldTuneSong)

	requireNoError(t, "Change", f.libraries.Change(
		t.Context(), f.admin, id, library.ChangeInput{OwnerID: &f.admin, ConfirmRight: true}, client(),
	))
	f.requireSongs(t, "after it was not shared any more", f.user)
	f.requireSongs(t, "for the one whose it is now", f.admin, oldTuneSong)
	f.requireStored(t, "of another user who has not come back", other, "Ann Example|Old Tune")
}

func TestANewUserHasTheSongsOfASharedLibrary(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Shared", uuid.Nil(), oldTune, longRoad)
	f.follow(t, f.user)

	joined := f.newUser(t)
	f.requireSongs(t, "of a new user", joined, oldTuneSong, longRoadSong)

	if f.ids(t, joined)["Old Tune"] == f.ids(t, f.user)["Old Tune"] {
		t.Error("two users have one song")
	}
}

func TestNobodyElsesSongsOrFilesAreTouched(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	other := f.newUser(t)
	f.connect(t, "Other", other, oldTune)
	f.requireSongs(t, "of a user without a library", f.user)
	f.requireStored(t, "of the other, who has not come yet", other)

	f.follow(t, other)
	theirs := f.ids(t, other)
	id := f.connect(t, "Ada", f.user, oldTune, longRoad)
	f.requireSongs(t, "of both files", f.user, oldTuneSong, longRoadSong)
	requireNoError(t, "Disconnect", f.libraries.Disconnect(t.Context(), f.admin, id, client()))
	f.requireSongs(t, "of no file", f.user)
	f.requireStored(t, "of the other", other, oldTuneSong)

	if f.ids(t, other)["Old Tune"] != theirs["Old Tune"] {
		t.Error("the song of the other is another one")
	}
}

// lockSongs keeps everybody from changing the songs of user until the returned function is called.
func (f *fixture) lockSongs(t *testing.T, user uuid.UUID) (letGo func()) {
	t.Helper()

	tx, err := f.pool.Begin(t.Context())
	requireNoError(t, "Begin", err)
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	requireNoError(t, "LockSongs", dbq.New(tx).LockSongs(t.Context(), user))

	return func() { requireNoError(t, "Commit", tx.Commit(t.Context())) }
}

// awaitWaiting returns when this many calls wait for a lock.
func (f *fixture) awaitWaiting(t *testing.T, calls int) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	for waiting := 0; waiting < calls; time.Sleep(2 * time.Millisecond) {
		requireNoError(t, "counting who waits", f.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting))
	}
}

func TestNothingIsLockedOrWrittenWithoutADifference(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, oldTune, longRoad)
	f.follow(t, f.user)
	f.lockSongs(t, f.user)

	// A difference would wait for the lock.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	requireNoError(t, "Follow", f.songs.Follow(ctx, f.user))
}

func TestCallsAtOnceMakeNoSongTwice(t *testing.T) {
	t.Parallel()

	const calls = 3

	f := newFixture(t)
	f.connect(t, "Ada", f.user, oldTune, longRoad)

	letGo, results := f.lockSongs(t, f.user), make(chan error, calls)
	for range calls {
		go func() { results <- f.songs.Follow(t.Context(), f.user) }()
	}

	// All of them have seen the difference then.
	f.awaitWaiting(t, calls)
	letGo()

	for range calls {
		requireNoError(t, "Follow", <-results)
	}

	f.requireStored(t, "after all", f.user, oldTuneSong, longRoadSong)
}

// An entry that a reading or a decision deletes between the comparison and the storing is left out.
func TestAnEntryThatGoesMeanwhileIsNotAttached(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, oldTune, longRoad)

	tx, err := f.pool.Begin(t.Context())
	requireNoError(t, "Begin", err)
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })

	_, err = tx.Exec(t.Context(),
		`DELETE FROM entries WHERE id = (SELECT entry_id FROM files WHERE path = $1)`, oldTune)
	requireNoError(t, "deleting the entry", err)

	result := make(chan error, 1)
	go func() { result <- f.songs.Follow(t.Context(), f.user) }()

	testutil.WaitForLockWait(t, f.pool)
	requireNoError(t, "Commit", tx.Commit(t.Context()))
	requireNoError(t, "Follow", <-result)
	f.requireSongs(t, "with the next look", f.user, longRoadSong)
}

// Whoever deletes an entry has its row and then waits for its attachments. Were one of these taken before the row of
// the
// entry, both would wait for each other.
func TestAMovedEntryIsDeletedWithoutADeadlock(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, solo)
	f.follow(t, f.user)
	f.move(t, oldTune, longRoad)
	f.read(t, id)

	tx, err := f.pool.Begin(t.Context())
	requireNoError(t, "Begin", err)
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })

	// Shorter than the time after which PostgreSQL looks for a deadlock and would end one of the two.
	_, err = tx.Exec(t.Context(), `SET LOCAL lock_timeout = '200ms'`)
	requireNoError(t, "limiting the wait", err)

	_, err = tx.Exec(t.Context(),
		`SELECT 1 FROM entries WHERE id = (SELECT entry_id FROM files WHERE path = $1) FOR UPDATE`, longRoad)
	requireNoError(t, "locking the entry", err)

	result := make(chan error, 1)
	go func() { result <- f.songs.Follow(t.Context(), f.user) }()

	testutil.WaitForLockWait(t, f.pool)

	_, err = tx.Exec(t.Context(),
		`DELETE FROM entries WHERE id = (SELECT entry_id FROM files WHERE path = $1)`, longRoad)
	requireNoError(t, "deleting the entry, for which nobody may have to be waited", err)
	requireNoError(t, "Commit", tx.Commit(t.Context()))
	requireNoError(t, "Follow", <-result)
	f.requireSongs(t, "with the next look", f.user, "Ann Example|Old Tune|"+solo)
}

// The database of an operator can know more letters as equal than the application does, here the two forms of the Greek
// sigma. What it takes for one name is one song, and songs can be read.
func TestNamesAreTheSameWhenTheDatabaseSaysSo(t *testing.T) {
	t.Parallel()

	const upper, lower = "Songs/ΟΔΟΣ/One.gp", "Songs/οδος/One.mp3"

	f := newFixtureOn(t, icuPool(t))
	f.connect(t, "Ada", f.user, upper, lower)
	f.requireSongs(t, "of two spellings", f.user, "ΟΔΟΣ|One|"+upper+" "+lower)

	before := f.ids(t, f.user)["One"]
	f.requireSongs(t, "with another look", f.user, "ΟΔΟΣ|One|"+upper+" "+lower)

	if f.ids(t, f.user)["One"] != before {
		t.Error("the song is another one")
	}
}

// icuPool returns a pool on a migrated database that compares letters by the rules of ICU.
func icuPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	address, err := url.Parse(testutil.ScratchDatabase(t))
	requireNoError(t, "reading the address", err)

	server, err := store.Open(t.Context(), address.String(), 1)
	requireNoError(t, "opening the server", err)
	t.Cleanup(server.Close)

	name := address.Path[1:] + "_icu"
	_, err = server.Exec(t.Context(),
		"CREATE DATABASE "+name+" TEMPLATE template0 ENCODING 'UTF8' LOCALE_PROVIDER icu ICU_LOCALE 'und'")
	requireNoError(t, "creating the database", err)
	t.Cleanup(func() {
		if _, dropErr := server.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)"); dropErr != nil {
			t.Errorf("dropping the database: %v", dropErr)
		}
	})

	address.Path += "_icu"
	testutil.RegisterSecret(t, address.String())

	pool, err := store.Open(t.Context(), address.String(), 4)
	requireNoError(t, "opening the database", err)
	t.Cleanup(pool.Close)
	requireNoError(t, "Migrate", store.Migrate(t.Context(), pool, testutil.NewLogCapture(t).Logger()))

	return pool
}
