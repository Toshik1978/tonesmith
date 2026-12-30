package library_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that a library is shared only by an administrator who confirms the right to do so, which
// is recorded (003/FR-026), and that nothing private comes to others with a change of who sees it, nor the library of
// another user (003/FR-025).

// setAudience makes the library id that of owner, without one that of everyone, as the administrator f.admin asks for.
func (f *fixture) setAudience(id, owner uuid.UUID, confirmed bool) error {
	err := f.libraries.Change(
		context.Background(),
		f.admin,
		id,
		library.ChangeInput{OwnerID: &owner, ConfirmRight: confirmed},
		adminClient(),
	)
	if err != nil {
		return fmt.Errorf("Change: %w", err)
	}

	return nil
}

func (f *fixture) share(t *testing.T, id uuid.UUID) {
	t.Helper()

	if err := f.setAudience(id, uuid.Nil(), true); err != nil {
		t.Fatalf("sharing: %v", err)
	}
}

// ownRead returns a fixture whose administrator has a library of their own, read with these files, which say nothing
// about themselves.
func ownRead(t *testing.T, files ...string) (*fixture, uuid.UUID) {
	t.Helper()

	f := newFixture(t, "Ada")
	f.owner = f.admin

	for _, file := range files {
		f.write(t, file, file)
	}

	id := f.connect(t, f.path("Ada")).ID
	f.read(t, id, "ready")

	return f, id
}

// audience returns whose the library id is and who shared it when.
func (f *fixture) audience(t *testing.T, id uuid.UUID) string {
	t.Helper()

	list := f.list(t)
	index := slices.IndexFunc(list, func(one library.Library) bool { return one.ID == id })
	if index < 0 {
		return "none"
	}

	return audienceOf(list[index])
}

func audienceOf(one library.Library) string {
	return fmt.Sprint(one.OwnerID, one.SharedBy, one.SharedAt)
}

func TestAFolderIsConnectedForEveryoneOnceTheRightIsConfirmed(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	input := library.ConnectInput{Name: "Guitar", Kind: library.KindFolder, Path: f.path("Ada"), ConfirmRight: true}

	connected, err := f.libraries.Connect(t.Context(), f.admin, input, adminClient())
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}

	at := connectedAt()

	want := fmt.Sprint(uuid.Nil(), f.admin, &at)
	if got, listed := audienceOf(connected), f.audience(t, connected.ID); got != want || listed != want {
		t.Errorf("audience = %s, listed as %s, want %s", got, listed, want)
	}

	who := f.admin.String() + " 192.0.2.7 {}"
	requireNames(t, "events", f.events(t), "library_connected "+who, "library_shared "+who)
}

func TestALibraryIsSharedOnceTheRightIsConfirmed(t *testing.T) {
	t.Parallel()

	f, id := ownRead(t, songFile)
	before, versions := f.audience(t, id), f.versions(t)
	other := "Other"

	err := f.libraries.Change(t.Context(), f.admin, id, library.ChangeInput{Name: &other, OwnerID: new(uuid.UUID)},
		adminClient())
	if !errors.Is(err, library.ErrSharingUnconfirmed) {
		t.Errorf("sharing without a confirmation = %v, want ErrSharingUnconfirmed", err)
	}

	if got := f.audience(t, id); got != before || f.list(t)[0].Name != "Guitar" || len(f.events(t)) != 1 {
		t.Errorf("refused, but the library is %s with the events %q", got, f.events(t))
	}

	requireNames(t, "files and entries", f.versions(t), versions...)

	f.clock.Advance(time.Hour)
	f.share(t, id)

	at := connectedAt().Add(time.Hour)

	want := fmt.Sprint(uuid.Nil(), f.admin, &at)
	if got := f.audience(t, id); got != want {
		t.Errorf("audience = %s, want %s", got, want)
	}

	requireNames(t, "events", f.events(t)[1:], "library_shared "+f.admin.String()+" 192.0.2.7 {}")

	f.exec(t, `DELETE FROM users WHERE id = $1`, f.admin)

	if got, want := f.audience(t, id), fmt.Sprint(uuid.Nil(), uuid.Nil(), &at); got != want {
		t.Errorf("audience without the account = %s, want %s", got, want)
	}
}

// What it is already is no change: nothing is filed anew, and who confirmed the right first stays.
func TestTheAudienceThatALibraryHasChangesNothing(t *testing.T) {
	t.Parallel()

	f, id := ownRead(t, songFile, "Old/riff.gp")
	f.decide(t, id, "Old", library.ChoiceLeftOut)

	first := f.admin

	for name, owner := range map[string]uuid.UUID{"its user": first, "everyone": uuid.Nil()} {
		if owner == uuid.Nil() {
			f.share(t, id)
			f.admin = f.newUser(t) // Another administrator asks for it.
		}

		audience, versions, events := f.audience(t, id), f.versions(t), f.events(t)

		f.clock.Advance(time.Hour)

		if err := f.setAudience(id, owner, false); err != nil {
			t.Errorf("%s: Change = %v, want none", name, err)
		}

		if got := f.audience(t, id); got != audience {
			t.Errorf("%s: audience = %s, want %s", name, got, audience)
		}

		requireNames(t, name+": files and entries", f.versions(t), versions...)
		requireNames(t, name+": events", f.events(t), events...)

		if owner == uuid.Nil() {
			break
		}
	}
}

// Nothing that was joined to a book of the library, or written about it, is shared with it.
func TestNothingPrivateIsSharedWithALibrary(t *testing.T) {
	t.Parallel()

	const lost = "Songs/The Placeholders/Lost.gp"

	f, id := ownRead(t, bookFile, audioFile, "Old/riff.gp", "Left/out.gp", lost)
	f.write(t, songFile, gp(t, "Said Song", "Said Artist"))
	f.move(t, lost, "_lost.gp")
	f.read(t, id, "ready")

	private := f.addPrivate(t, "Diary/secret.pdf")
	book := f.entryID(t, "Chords")
	f.decide(t, private, "Diary", library.ChoiceEntry, book)
	f.decide(t, id, "Old", library.ChoiceEntry, book)
	f.decide(t, id, "Left", library.ChoiceLeftOut)
	f.exec(t, `UPDATE entries SET own_title = 'Hidden ' || title, own_description = 'whispered', paper = true`)
	f.exec(t, `INSERT INTO entries (id, owner_id, kind, title, guessed, by_hand, paper)
		VALUES ($1, $2, 'book', 'Penned', false, true, true)`, uuid.NewV7(), f.owner)
	f.decide(t, id, songFile, library.ChoiceEntry, f.entryID(t, "Penned"))

	before := snapshot(t, f.path("Ada"))
	known := f.rows(t, `SELECT id::text FROM files WHERE missing_since IS NULL`)

	f.share(t, id)

	line := `SELECT concat_ws('|', kind, person, title, own_title, guessed::text::char(1), (SELECT string_agg(path, ', '
		ORDER BY path) FROM files WHERE entry_id = entries.id)) FROM entries WHERE owner_id `
	shared := []string{
		"book|Grace Example|Chords|t|" + audioFile + ", " + bookFile,
		"tab|Said Artist|Said Song|f|" + songFile,
	}
	requireNames(t, "shared entries", f.rows(t, line+`IS NULL`), shared...)
	requireNames(t, "entries that stay", f.rows(t, line+`IS NOT NULL`),
		"book|Grace Example|Chords|Hidden Chords|t|Diary/secret.pdf", "book||Penned|f")
	requireNames(t, "files", f.rows(t, `SELECT id::text FROM files`), known...)
	requireNames(t, "decisions", f.decisions(t), "Diary: entry Hidden Chords")
	requireNames(t, "left out or set aside",
		f.rows(t, `SELECT path FROM files WHERE left_out OR former_entry_id IS NOT NULL`))

	// Another user finds the book, and neither the private file nor what was written.
	owner := f.owner
	f.owner = f.newUser(t)
	requireNames(t, "found by another user", f.found(t, "chords"), "Chords: name")

	for _, word := range []string{"secret", "diary", "hidden", "whispered", "penned"} {
		requireNames(t, "found by another user with "+word, f.found(t, word))
	}

	entries := library.NewEntries(store.NewDB(f.pool))
	if _, err := entries.Entry(t.Context(), f.owner, book); !errors.Is(err, library.ErrEntryNotFound) {
		t.Errorf("the entry of before, for another user = %v, want ErrEntryNotFound", err)
	}

	// The next reading of either library leaves it so.
	f.owner = owner
	f.read(t, id, "ready")
	requireNames(t, "shared entries after a reading", f.rows(t, line+`IS NULL`), shared...)

	if got := snapshot(t, f.path("Ada")); len(got) != len(before) {
		t.Error("sharing changed the folder")
	}

	f.requireNoNamesInTheLog(t)
}

// addPrivate connects a second folder of f.owner with one file, and returns its library.
func (f *fixture) addPrivate(t *testing.T, path string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO libraries (id, created_at, owner_id, name, kind, path, state)
		VALUES ($1::uuid, now(), $2, 'Private', 'folder', '/srv/' || $1::text, 'ready')`, id, f.owner)
	f.exec(t, `INSERT INTO files (id, library_id, path, size, modified_at, identity, kind, facts_state)
		VALUES ($1, $2, $3, 1, now(), sha256(''), 'document', 'read')`, uuid.NewV7(), id, path)

	return id
}

// An entry that was set aside is forgotten, or undoing a decision would put a shared file into it.
func TestAnEntryThatIsSetAsideIsNotSharedWithItsLibrary(t *testing.T) {
	t.Parallel()

	f, id := ownRead(t, bookFile, audioFile)
	f.exec(t, `UPDATE entries SET own_title = 'Hidden'`)
	f.decide(t, id, "Books", library.ChoiceLeftOut)

	f.share(t, id)

	book := "book|Grace Example|Chords|" + audioFile + ", " + bookFile
	requireNames(t, "entries", f.entries(t), book)
	requireNames(t, "private entries", f.rows(t, `SELECT title FROM entries WHERE owner_id IS NOT NULL`))

	placements := f.placements()
	decision := library.Decision{Library: id, Path: "Books", Choice: library.ChoiceLeftOut}

	if _, err := placements.Decide(t.Context(), f.admin, true, decision); err != nil {
		t.Fatalf("Decide: %v", err)
	}

	if err := placements.Undo(t.Context(), f.admin, true, id, "Books", false); err != nil {
		t.Fatalf("Undo: %v", err)
	}

	requireNames(t, "entries, decided and undone", f.entries(t), book)
	requireNames(t, "entries of a user or corrected",
		f.rows(t, `SELECT title FROM entries WHERE owner_id IS NOT NULL OR own_title IS NOT NULL`))
}

// Whoever removes a private file before sharing the folder does not show others that it was there.
func TestAFileThatIsGoneIsNotSharedByItsName(t *testing.T) {
	t.Parallel()

	const removed = "Songs/The Placeholders/Private.gp"

	f, id := ownRead(t, bookFile, removed)
	before, entry := f.fileID(t, removed), f.entryID(t, "Private")
	f.remove(t, removed)
	f.read(t, id, "ready")
	requireNames(t, "missing", f.missing(t), removed)

	f.share(t, id)

	f.owner = f.newUser(t)
	for _, text := range []string{"private", "private.gp", "placeholders"} {
		requireNames(t, "found by another user with "+text, f.found(t, text))
	}

	entries := library.NewEntries(store.NewDB(f.pool))
	if _, err := entries.Entry(t.Context(), f.owner, entry); !errors.Is(err, library.ErrEntryNotFound) {
		t.Errorf("the entry of the file, for another user = %v, want ErrEntryNotFound", err)
	}

	book := "book|Grace Example|Chords|" + bookFile
	requireNames(t, "entries", f.entries(t), book)
	requireNames(t, "files", f.rows(t, `SELECT path FROM files`), bookFile)

	// Should it come back, it is a new file.
	f.write(t, removed, removed)
	f.read(t, id, "ready")
	requireNames(t, "entries, once it is back", f.entries(t), book, "tab|The Placeholders|Private|"+removed)

	if f.fileID(t, removed) == before {
		t.Error("the file that came back is the one from before")
	}
}

func TestALibraryOutOfReachKeepsItsFilesWhenItIsShared(t *testing.T) {
	t.Parallel()

	f, id := ownRead(t, bookFile, songFile)
	files, entries := f.rows(t, `SELECT id::text FROM files`), f.entries(t)

	if err := os.Rename(f.path("Ada"), f.path("Away")); err != nil {
		t.Fatalf("taking the folder away: %v", err)
	}

	f.read(t, id, "unreachable")
	f.share(t, id)

	requireNames(t, "files", f.rows(t, `SELECT id::text FROM files`), files...)
	requireNames(t, "entries", f.entries(t), entries...)
	requireNames(t, "missing", f.missing(t))
}

func TestALibraryThatIsNoLongerSharedIsGoneForOthers(t *testing.T) {
	t.Parallel()

	const lost = "Songs/The Placeholders/Lost.gp"

	f, id := ownRead(t, bookFile, lost)
	f.share(t, id)
	f.move(t, lost, "_lost.gp")
	f.read(t, id, "ready")
	f.exec(t, `UPDATE entries SET own_title = 'Said to all' WHERE title = 'Chords'`)
	// Its folder is out of reach, and it is filed from what is known.
	f.exec(t, `UPDATE libraries SET state = 'unreachable', path = '/srv/unmounted'`)

	file := f.fileID(t, bookFile)
	files := library.NewFiles(store.NewDB(f.pool), []string{f.root})
	other, admin := f.owner, f.admin
	f.owner = f.newUser(t) // the one who gets it

	if err := f.setAudience(id, f.owner, false); err != nil {
		t.Fatalf("Change: %v", err)
	}

	if got, want := f.audience(t, id), fmt.Sprint(f.owner, uuid.Nil(), (*time.Time)(nil)); got != want {
		t.Errorf("audience = %s, want %s", got, want)
	}

	events := f.events(t)
	requireNames(t, "last event", events[len(events)-1:],
		"library_unshared "+admin.String()+" "+f.owner.String()+" 192.0.2.7 {}")
	requireNames(t, "entries", f.entries(t), "book|Grace Example|Chords|"+bookFile)
	requireNames(t, "found by its user", f.found(t, "chords"), "Chords: name")
	requireNames(t, "missing", f.missing(t))

	f.owner = other
	requireNames(t, "found by the administrator", f.found(t, "chords"))
	requireNotOpened(t, files, other, file, library.ErrFileNotFound)
}

func TestTheLibraryOfAnotherUserIsShownToNobody(t *testing.T) {
	t.Parallel()

	f, id := sorted(t, songFile)
	third := f.newUser(t)
	before, versions := f.audience(t, id), f.versions(t)

	for name, owner := range map[string]uuid.UUID{
		"everyone": uuid.Nil(), "the administrator": f.admin, "a third user": third,
	} {
		if err := f.setAudience(id, owner, true); !errors.Is(err, library.ErrLibraryOfOther) {
			t.Errorf("to %s: Change = %v, want ErrLibraryOfOther", name, err)
		}
	}

	f.admin = f.owner

	if err := f.setAudience(uuid.NewV7(), uuid.Nil(), true); !errors.Is(err, library.ErrLibraryNotFound) {
		t.Errorf("an unknown library: Change = %v, want ErrLibraryNotFound", err)
	}

	if err := f.setAudience(id, uuid.NewV7(), false); !errors.Is(err, library.ErrOwnerNotFound) {
		t.Errorf("to an unknown user: Change = %v, want ErrOwnerNotFound", err)
	}

	if got := f.audience(t, id); got != before || len(f.events(t)) != 1 {
		t.Errorf("audience = %s with the events %q, want %s and one", got, f.events(t), before)
	}

	requireNames(t, "files and entries", f.versions(t), versions...)

	// To a third user it is no longer the library of the first, and the event of each says so.
	if err := f.setAudience(id, third, false); err != nil {
		t.Fatalf("to a third user: %v", err)
	}

	requireNames(t, "events", f.events(t)[1:],
		"library_disconnected "+f.admin.String()+" "+f.admin.String()+" 192.0.2.7 {}",
		"library_connected "+f.admin.String()+" "+third.String()+" 192.0.2.7 {}")
	requireNames(t, "owners", f.rows(t, `SELECT DISTINCT owner_id::text FROM entries`), third.String())
}

// Whichever of the two comes first, a reading that has looked at the folder before files for the new audience.
func TestALibraryIsSharedWhileItIsRead(t *testing.T) {
	t.Parallel()

	for name, readingFirst := range map[string]bool{"before the reading stores": false, "after it": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := ownRead(t, bookFile, audioFile)
			f.exec(t, `UPDATE entries SET own_title = 'Hidden'`)
			f.write(t, songFile, gp(t, "Said Song", "Said Artist"))

			files, err := f.pool.Begin(t.Context())
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}
			defer func() { _ = files.Rollback(t.Context()) }()

			row, err := f.pool.Begin(t.Context())
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}
			defer func() { _ = row.Rollback(t.Context()) }()

			// The reading has begun and waits for the files. Both then wait for the library, in this order.
			if _, err = files.Exec(t.Context(), `LOCK TABLE files IN ACCESS EXCLUSIVE MODE`); err != nil {
				t.Fatalf("locking the files: %v", err)
			}

			read, shared := make(chan error, 1), make(chan error, 1)
			go func() { read <- f.readings.Read(t.Context(), id) }()

			testutil.AwaitLockWaiters(t, f.pool, 1)

			if _, err = dbq.New(row).LockLibraryOfAnyOwner(t.Context(), id); err != nil {
				t.Fatalf("locking the library: %v", err)
			}

			waiting := 1
			if !readingFirst {
				waiting++

				go func() { shared <- f.setAudience(id, uuid.Nil(), true) }()
				testutil.AwaitLockWaiters(t, f.pool, waiting)
			}

			if err = files.Rollback(t.Context()); err != nil {
				t.Fatalf("Rollback: %v", err)
			}

			f.awaitWaitersForTheLibrary(t, waiting)

			if readingFirst {
				go func() { shared <- f.setAudience(id, uuid.Nil(), true) }()
				f.awaitWaitersForTheLibrary(t, waiting+1)
			}

			if err = errors.Join(row.Rollback(t.Context()), <-read, <-shared); err != nil {
				t.Fatalf("reading and sharing: %v", err)
			}

			requireNames(t, "entries", f.entries(t),
				"book|Grace Example|Chords|"+audioFile+", "+bookFile, "tab|Said Artist|Said Song|"+songFile)
			requireNames(t, "entries of a user or corrected",
				f.rows(t, `SELECT title FROM entries WHERE owner_id IS NOT NULL OR own_title IS NOT NULL`))
			f.requireState(t, "ready")
		})
	}
}

// awaitWaitersForTheLibrary waits until n transactions wait for the row of a library, with none that waits for a table.
func (f *fixture) awaitWaitersForTheLibrary(t *testing.T, n int) {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		waiting := f.rows(t, `SELECT pid::text FROM pg_stat_activity WHERE datname = current_database()
			AND wait_event_type = 'Lock' AND wait_event IN ('transactionid', 'tuple')
			AND query LIKE '%FROM libraries WHERE id = $1 FOR UPDATE%'`)
		if len(waiting) == n {
			return
		}
	}

	t.Fatalf("%d transactions never waited for the library together", n)
}

// Who deletes their account takes everything about their library along but not one file (003/FR-003), and leaves what
// they shared to the others, without a name on it (003/FR-026).
func TestADeletedAccountLeavesTheFolderAndWhatWasShared(t *testing.T) {
	t.Parallel()

	f, own := ownRead(t, bookFile, audioFile, songFile, "Old/riff.gp")
	f.decide(t, own, "Old", library.ChoiceSingle)
	f.exec(t, `UPDATE entries SET own_title = 'Mine'`)

	f.write(t, "../Everyone/"+songFile, songFile)

	shared := f.connect(t, f.path("Everyone")).ID
	if err := f.readings.Read(t.Context(), shared); err != nil {
		t.Fatalf("Read: %v", err)
	}

	f.share(t, shared)

	before, at := snapshot(t, f.root), connectedAt()
	deletion := accounts.NewAccountDeletion(accounts.AccountDeletionConfig{
		DB: store.NewDB(f.pool), Admins: accounts.NewAdmins(nil), Clock: f.clock, WithoutReconfirmation: true,
	})

	err := deletion.Delete(t.Context(), accounts.DeleteAccountInput{
		UserID: f.admin, Confirmation: accounts.DeletionConfirmation,
	})
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if after := snapshot(t, f.root); !maps.Equal(after, before) {
		t.Errorf("the folders are %v, want them as before: %v", after, before)
	}

	// The administration shows a sharing without a user as that of a deleted one.
	if got, want := f.audience(t, shared), fmt.Sprint(uuid.Nil(), uuid.Nil(), &at); got != want {
		t.Errorf("audience of the shared library = %s, want %s", got, want)
	}

	requireNames(t, "libraries", f.rows(t, `SELECT id::text FROM libraries`), shared.String())
	requireNames(t, "files", f.rows(t, `SELECT path FROM files`), songFile)
	requireNames(t, "entries", f.entries(t), "tab|The Placeholders|Long Road|"+songFile)
	requireNames(t, "decisions", f.rows(t, `SELECT path FROM placements`))
}
