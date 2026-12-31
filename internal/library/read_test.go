package library_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the reading of a connected folder: that it finds new, changed, gone and returned files
// and files them (003/FR-009, 003/FR-012), names them by what they say (003/FR-013, 003/FR-014), writes nothing into
// the folder (003/FR-003), and logs no name (003/FR-027).

const (
	songFile  = "Songs/The Placeholders/Long Road.gp"
	bookFile  = "Books/Grace Example - Chords/Chords.pdf"
	audioFile = "Books/Grace Example - Chords/Audio/01.mp3"
	looseFile = "Old stuff/riff.gp"
)

// gp returns a tab that says this about itself.
func gp(t *testing.T, title, artist string) string {
	t.Helper()

	var tab bytes.Buffer

	archive := zip.NewWriter(&tab)

	score, err := archive.Create("Content/score.gpif")
	if err != nil {
		t.Fatalf("making a tab: %v", err)
	}

	_, err = fmt.Fprintf(score, `<GPIF><Score><Title>%s</Title><Artist>%s</Artist></Score><Tracks><Track><Properties>`+
		`<Property name="Tuning"><Pitches>40 45 50 55 59 64</Pitches></Property></Properties></Track></Tracks></GPIF>`,
		title, artist)
	if err = errors.Join(err, archive.Close()); err != nil {
		t.Fatalf("making a tab: %v", err)
	}

	return tab.String()
}

// mp3 returns the start of a track that says this about itself, in less than 100 characters each.
func mp3(title, artist string) string {
	frame := func(id, text string) string {
		return id + "\x00\x00\x00" + string(rune(len(text)+1)) + "\x00\x00\x03" + text
	}
	frames := frame("TIT2", title) + frame("TPE1", artist)

	return "ID3\x04\x00\x00\x00\x00" + string([]byte{byte(len(frames) >> 7), byte(len(frames) & 0x7f)}) + frames
}

// newReadFixture returns a fixture with a connected folder "Ada" that holds the four files above, which say nothing
// about their names.
func newReadFixture(t *testing.T) (*fixture, uuid.UUID) {
	t.Helper()

	f := newFixture(t, "Ada")
	for file, content := range map[string]string{
		songFile: gp(t, "", ""), looseFile: gp(t, "", ""), bookFile: testutil.PDF(testutil.Book{}),
		audioFile: audioFile,
	} {
		f.write(t, file, content)
	}

	return f, f.connect(t, f.path("Ada")).ID
}

// file returns the place of a file of the connected folder on the disk.
func (f *fixture) file(name string) string { return filepath.Join(f.path("Ada"), name) }

func (f *fixture) write(t *testing.T, name, content string) {
	t.Helper()
	mkdir(t, filepath.Dir(f.file(name)))

	if err := os.WriteFile(f.file(name), []byte(content), 0o600); err != nil {
		t.Fatalf("writing a file: %v", err)
	}
}

func (f *fixture) move(t *testing.T, from, to string) {
	t.Helper()

	if err := os.Rename(f.file(from), f.file(to)); err != nil {
		t.Fatalf("moving a file: %v", err)
	}
}

// read reads the library and requires that it is in the given state afterwards.
func (f *fixture) read(t *testing.T, id uuid.UUID, state string) {
	t.Helper()

	if err := f.readings.Read(t.Context(), id); err != nil {
		t.Fatalf("Read: %v", err)
	}

	f.requireState(t, state)
}

func (f *fixture) requireState(t *testing.T, want string) {
	t.Helper()

	if got := f.list(t)[0].State; got != want {
		t.Errorf("state = %q, want %q", got, want)
	}
}

// rows returns the one text column of the rows that query selects.
func (f *fixture) rows(t *testing.T, query string) []string {
	t.Helper()

	rows := []string{}

	err := f.pool.QueryRow(t.Context(),
		`SELECT coalesce(array_agg(line ORDER BY line), '{}') FROM (`+query+`) AS selected (line)`).Scan(&rows)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return rows
}

// missing returns the paths of the files that are marked as missing.
func (f *fixture) missing(t *testing.T) []string {
	t.Helper()

	return f.rows(t, `SELECT path FROM files WHERE missing_since IS NOT NULL`)
}

// entries returns each entry with its files, without those that are set aside.
func (f *fixture) entries(t *testing.T) []string {
	t.Helper()

	return f.rows(t, `SELECT concat_ws('|', kind, person, title, (SELECT string_agg(path, ', ' ORDER BY path)
		FROM files WHERE entry_id = entries.id)) FROM entries WHERE id NOT IN (SELECT id FROM entries_set_aside)`)
}

// versions returns all files and entries with the transaction that wrote each last.
func (f *fixture) versions(t *testing.T) []string {
	t.Helper()

	return f.rows(t, `SELECT id::text || ' ' || xmin::text FROM files
		UNION ALL SELECT id::text || ' ' || xmin::text FROM entries`)
}

// logged returns the log entries with that message.
func (f *fixture) logged(msg string) []map[string]any {
	return slices.DeleteFunc(f.capture.Entries(), func(entry map[string]any) bool { return entry["msg"] != msg })
}

// snapshot returns everything below the folder with its times, rights and contents.
func snapshot(t *testing.T, folder string) map[string]string {
	t.Helper()

	found := map[string]string{}

	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat: %w", err)
		}

		var content []byte
		if !entry.IsDir() {
			if content, err = os.ReadFile(path); err != nil {
				return fmt.Errorf("read: %w", err)
			}
		}

		found[path] = fmt.Sprint(info.Mode(), info.ModTime(), string(content))

		return nil
	})
	if err != nil {
		t.Fatalf("walking the folder: %v", err)
	}

	return found
}

func TestTheFirstReadingFilesWhatItFinds(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	before := snapshot(t, f.path("Ada"))

	f.read(t, id, "ready")

	requireNames(t, "entries", f.entries(t),
		"book|Grace Example|Chords|"+audioFile+", "+bookFile,
		"tab|The Placeholders|Long Road|"+songFile)
	requireNames(t, "files without an entry", f.rows(t, `SELECT path FROM files WHERE entry_id IS NULL`), looseFile)
	requireNames(t, "owners and guesses",
		f.rows(t, `SELECT DISTINCT owner_id::text || ' ' || guessed FROM entries`), f.owner.String()+" true")
	requireNames(t, "kinds and facts", f.rows(t, `SELECT kind || ' ' || facts_state FROM files`),
		"document read", "tab read", "tab read", "track read")

	if got := f.list(t)[0]; got.LastReadAt == nil || !got.LastReadAt.Equal(connectedAt()) || got.Files != 4 {
		t.Errorf("library = %+v, want 4 files read at %v", got, connectedAt())
	}

	if !maps.Equal(before, snapshot(t, f.path("Ada"))) {
		t.Error("the reading changed the folder")
	}

	entries := f.logged("library read")
	if len(entries) != 1 {
		t.Fatalf("%d log entries about the reading, want 1:\n%s", len(entries), f.capture.String())
	}

	for key, want := range map[string]any{
		"library_id": id.String(), "files": 4.0, "new": 4.0, "changed": 0.0, "missing": 0.0, "returned": 0.0,
		"skipped": 0.0, "facts_read": 4.0, "facts_unreadable": 0.0,
	} {
		if entries[0][key] != want {
			t.Errorf("log %s = %v, want %v", key, entries[0][key], want)
		}
	}

	if _, ok := entries[0]["duration"]; !ok {
		t.Error("the log entry has no duration")
	}

	f.requireNoNamesInTheLog(t)
}

func (f *fixture) requireNoNamesInTheLog(t *testing.T) {
	t.Helper()

	for _, name := range []string{f.root, "Ada", "Songs", "Placeholders", "Long Road", "Chords", "01.mp3", "riff"} {
		if f.capture.Contains(name) {
			t.Errorf("the log holds %q:\n%s", name, f.capture.String())
		}
	}
}

func TestAReadingWithoutAChangeWritesNoFileAndNoEntry(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.read(t, id, "ready")
	before := f.versions(t)
	f.clock.Advance(time.Hour)

	f.read(t, id, "ready")

	requireNames(t, "files and entries", f.versions(t), before...)

	if got := f.list(t)[0].LastReadAt; got == nil || !got.Equal(connectedAt().Add(time.Hour)) {
		t.Errorf("last read at %v, want the time of the second reading", got)
	}
}

func TestNewChangedGoneAndReturnedFiles(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.read(t, id, "ready")

	ids := f.rows(t, `SELECT id::text FROM entries`)
	identity := `SELECT encode(identity, 'hex') FROM files WHERE path = '` + songFile + `'`
	oldIdentity := f.rows(t, identity)

	f.exec(t, `UPDATE files SET tuning = 'of before'`)
	f.write(t, songFile, "another content")
	f.write(t, "Tracks/Slow Blues.mp3", "new")
	f.move(t, "Books", "_hidden")
	f.read(t, id, "ready")

	requireNames(t, "missing", f.missing(t), audioFile, bookFile)
	requireNames(t, "files whose facts were read", f.rows(t, `SELECT path FROM files WHERE tuning <> 'of before'`),
		songFile, "Tracks/Slow Blues.mp3")
	requireNames(t, "entries", f.entries(t),
		"book|Grace Example|Chords|"+audioFile+", "+bookFile,
		"tab|The Placeholders|Long Road|"+songFile,
		"track||Slow Blues|Tracks/Slow Blues.mp3")

	if slices.Equal(f.rows(t, identity), oldIdentity) {
		t.Error("the changed file kept its identity")
	}

	// One of the two comes back as it was, beside a new file of the same book, whose entry is found by its known files.
	f.write(t, "Books/Grace Example - Chords/Cover.jpg", "new")
	f.move(t, "_hidden/Grace Example - Chords/Chords.pdf", bookFile)
	f.read(t, id, "ready")

	requireNames(t, "still missing", f.missing(t), audioFile)
	requireNames(t, "facts of the returned file",
		f.rows(t, `SELECT tuning FROM files WHERE path = '`+bookFile+`'`), "of before")
	requireNames(t, "files of the book", f.rows(t, `SELECT path FROM files
		WHERE entry_id = (SELECT id FROM entries WHERE kind = 'book')`),
		audioFile, bookFile, "Books/Grace Example - Chords/Cover.jpg")

	for _, entryID := range ids {
		if !slices.Contains(f.rows(t, `SELECT id::text FROM entries`), entryID) {
			t.Error("an entry lost its ID")
		}
	}

	last := f.logged("library read")[2]
	if last["new"] != 1.0 || last["returned"] != 1.0 || last["files"] != 5.0 || last["missing"] != 0.0 {
		t.Errorf("log = %v, want 5 files, 1 new, 1 returned and none missing", last)
	}
}

// What cannot be read now is neither gone nor new: a folder that cannot be listed and files that cannot be opened.
func TestWhatCannotBeReadStaysAsItIs(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.read(t, id, "ready")
	before := f.versions(t)

	f.write(t, songFile, gp(t, "Another", ""))
	f.write(t, "Tracks/Slow Blues.mp3", "new")
	lock(t, f.file(songFile))
	lock(t, f.file("Tracks/Slow Blues.mp3"))
	lock(t, f.file("Books/Grace Example - Chords"))
	f.read(t, id, "ready")

	requireNames(t, "files and entries", f.versions(t), before...)

	if got := f.logged("library read")[1]["skipped"]; got != 3.0 {
		t.Errorf("skipped = %v, want the folder and the two files", got)
	}

	if got := f.list(t)[0].UnreadableFiles; got != 3 {
		t.Errorf("unreadable files = %d, want the folder and the two files", got)
	}

	for _, name := range []string{songFile, "Tracks/Slow Blues.mp3", "Books/Grace Example - Chords"} {
		if err := os.Chmod(f.file(name), 0o700); err != nil {
			t.Fatalf("giving the rights back: %v", err)
		}
	}

	f.read(t, id, "ready")

	if got := f.list(t)[0].UnreadableFiles; got != 0 {
		t.Errorf("unreadable files = %d after the rights are there, want 0", got)
	}

	f.requireNoNamesInTheLog(t)
}

// Corrections, entries made by hand, what was read from a file and files joined to another entry outlast a reading.
// Only an entry without a file goes, corrected or not: it is one that was set aside and that no file can go back to.
func TestAReadingTouchesOnlyWhatIsItsOwn(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.write(t, "Tracks/One.mp3", "1")
	f.write(t, "Tracks/Two.mp3", "2")
	f.write(t, "Tracks/Three.mp3", "3")
	f.read(t, id, "ready")

	f.exec(t, `UPDATE entries SET own_title = 'Mine' WHERE title = 'One'`)
	f.exec(t, `UPDATE files SET description = 'Kept' WHERE path = 'Tracks/One.mp3'`)
	f.exec(t, `UPDATE files SET title = 'From the file' WHERE path = 'Tracks/Two.mp3'`)
	f.exec(t, `UPDATE entries SET title = 'By hand', by_hand = true WHERE title = 'Three'`)

	// A track that was joined to the book does not make a track of the book.
	f.write(t, "Tracks/Zed.mp3", "4")
	f.read(t, id, "ready")
	f.exec(
		t,
		`UPDATE files SET entry_id = (SELECT id FROM entries WHERE title = 'Chords') WHERE path = 'Tracks/Zed.mp3'`,
	)

	other := f.newUser(t)
	for title, set := range map[string]string{
		"empty": "paper = false", "corrected": "own_person = 'Me'", "on paper": "paper = true", "made": "by_hand = true",
	} {
		f.exec(t, `INSERT INTO entries (id, owner_id, kind, title, guessed) VALUES ($1, $2, 'book', $3, true)`,
			uuid.NewV7(), f.owner, title)
		f.exec(t, `UPDATE entries SET `+set+` WHERE title = $1`, title)
	}

	f.exec(t, `INSERT INTO entries (id, owner_id, kind, title, guessed) VALUES ($1, $2, 'book', 'of another', true)`,
		uuid.NewV7(), other)
	f.read(t, id, "ready")

	requireNames(
		t,
		"titles",
		f.rows(t, `SELECT concat_ws('|', title, own_title, nullif(description, ''))
		COLLATE "C" FROM entries`),
		"By hand",
		"Chords",
		"From the file",
		"Long Road",
		"One|Mine|Kept",
		"made",
		"of another",
	)
	requireNames(t, "the book", f.rows(t, `SELECT kind || '|' || title FROM entries
		WHERE id = (SELECT entry_id FROM files WHERE path = 'Tracks/Zed.mp3')`), "book|Chords")
}

// A folder that cannot be reached changes nothing but the state, and is logged when it becomes so, not in each reading.
func TestAnUnreachableFolderKeepsItsFiles(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(t *testing.T, f *fixture){
		"gone": func(t *testing.T, f *fixture) { t.Helper(); f.move(t, "", "../elsewhere") },
		"locked": func(t *testing.T, f *fixture) {
			t.Helper()
			f.move(t, "", "../elsewhere")
			mkdir(t, f.path("Ada"))
			lock(t, f.path("Ada"))
		},
		"an empty mount point": func(t *testing.T, f *fixture) {
			t.Helper()
			f.move(t, "", "../elsewhere")
			mkdir(t, f.path("Ada"))
		},
		"a link to elsewhere": func(t *testing.T, f *fixture) {
			t.Helper()
			f.move(t, "", "../elsewhere")
			symlink(t, f.path("elsewhere"), f.path("Ada"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := newReadFixture(t)
			f.read(t, id, "ready")
			before, readAt := f.versions(t), f.clock.Now()
			change(t, f)
			f.clock.Advance(time.Hour)

			f.read(t, id, "unreachable")
			f.read(t, id, "unreachable")

			requireNames(t, "files and entries", f.versions(t), before...)

			if got := f.list(t)[0].LastReadAt; got == nil || !got.Equal(readAt) {
				t.Errorf("last read at %v, want still %v", got, readAt)
			}

			if got := len(f.logged("library unreachable")); got != 1 {
				t.Errorf("%d log entries about the unreachable library, want 1:\n%s", got, f.capture.String())
			}

			f.requireNoNamesInTheLog(t)
		})
	}
}

func TestAnUnreachableFolderComesBack(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.move(t, "", "../elsewhere")
	f.read(t, id, "unreachable")
	f.move(t, "../elsewhere", "")
	f.read(t, id, "ready")
}

// An empty folder is a mistake only where files were.
func TestANewEmptyFolderIsReady(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	f.read(t, f.connect(t, f.path("Ada")).ID, "ready")
}

func TestAReadingEndsQuietlyWhenTheLibraryIsDisconnected(t *testing.T) {
	t.Parallel()

	for name, moment := range map[string]string{
		"before anything is stored": `UPDATE ON libraries FOR EACH ROW WHEN (NEW.state = 'reading')`,
		"while the facts are read":  `UPDATE ON files FOR EACH ROW WHEN (NEW.facts_state = 'read')`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := newReadFixture(t)
			f.exec(t, `CREATE FUNCTION disconnect() RETURNS trigger LANGUAGE plpgsql AS
				$$ BEGIN DELETE FROM entries; DELETE FROM libraries; RETURN NULL; END $$`)
			f.exec(t, `CREATE TRIGGER disconnect AFTER `+moment+` EXECUTE FUNCTION disconnect()`)

			for range 2 { // the second time it is gone from the start
				if err := f.readings.Read(t.Context(), id); err != nil {
					t.Errorf("Read = %v, want none", err)
				}
			}

			if list, entries := f.list(t), f.entries(t); len(list) != 0 || len(entries) != 0 {
				t.Errorf("libraries %+v and entries %q, want none", list, entries)
			}

			if log := f.capture.String(); log != "" {
				t.Errorf("log = %s, want nothing", log)
			}
		})
	}
}

func TestAFailedReadingStoresNothingAndTheNextOneDoesItAll(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.exec(t, `ALTER TABLE entries RENAME TO hidden_entries`)

	err := f.readings.Read(t.Context(), id)
	if err == nil {
		t.Fatal("Read succeeded without the table of entries")
	}

	// The job runner logs the error.
	for _, name := range []string{f.root, "Placeholders", "Chords", "riff"} {
		if strings.Contains(err.Error(), name) {
			t.Errorf("the error holds %q: %v", name, err)
		}
	}

	f.requireState(t, "failed")
	requireNames(t, "files", f.rows(t, `SELECT path FROM files`))

	f.exec(t, `ALTER TABLE hidden_entries RENAME TO entries`)
	f.read(t, id, "ready")

	if got := len(f.entries(t)); got != 2 {
		t.Errorf("%d entries, want 2", got)
	}
}

func TestAStoppedReadingPutsTheStateBackAndTheNextOneDoesItAll(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)

	// The reading cannot store its files, so it is stopped in the middle.
	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	if _, err = tx.Exec(t.Context(), `LOCK TABLE files IN SHARE MODE`); err != nil {
		t.Fatalf("locking the files: %v", err)
	}

	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	done := make(chan error, 1)
	go func() { done <- f.readings.Read(ctx, id) }()

	for deadline := time.Now().Add(10 * time.Second); f.list(t)[0].State != "reading"; {
		if time.Now().After(deadline) {
			t.Fatal("the reading did not begin")
		}

		time.Sleep(5 * time.Millisecond)
	}

	stop()

	if err = <-done; err == nil {
		t.Error("the stopped reading reports success, so it would not be done again")
	}

	f.requireState(t, "new")

	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	// After a crash nobody puts the state back.
	f.exec(t, `UPDATE libraries SET state = 'reading'`)
	f.read(t, id, "ready")
}

func TestALibraryWhoseReadingCannotBeEnqueuedIsNotConnected(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	libraries := library.NewLibraries(library.Config{
		DB: store.NewDB(f.pool), Roots: []string{f.root}, Clock: f.clock,
		EnqueueReading: func(context.Context, store.Tx, uuid.UUID) error { return errors.New("no queue") },
	})

	_, err := libraries.Connect(t.Context(), f.admin, library.ConnectInput{
		OwnerID: f.owner, Name: "Guitar", Path: f.path("Ada"),
	}, adminClient())
	if err == nil || len(f.list(t)) != 0 {
		t.Errorf("Connect = %v with %d libraries, want an error and none", err, len(f.list(t)))
	}
}

// named returns the entries with what names them and whether that is a guess.
func (f *fixture) named(t *testing.T) []string {
	t.Helper()

	return f.rows(t, `SELECT concat_ws('|', kind, person, title, guessed) FROM entries
		WHERE id NOT IN (SELECT id FROM entries_set_aside)`)
}

func TestWhatAFileSaysIsStrongerThanItsName(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.write(t, "Songs/Folder/Both.gp", gp(t, "Said Both", "Said Artist"))
	f.write(t, "Songs/Folder/Half.gp", gp(t, "Said Half", "")) // the folder names the artist
	f.write(t, "Songs/Folder/Other half.mp3", mp3("", "Said Artist"))
	f.write(t, "Tracks/Alone.MP3", mp3("Said Alone", "")) // nothing names an artist
	f.write(t, "Songs/Folder/Damaged.gp", "damaged")
	f.write(t, "Songs/Folder/Old.gp5", "no reader")
	f.write(t, looseFile, gp(t, "Said Loose", ""))
	f.write(t, audioFile, mp3("Said Audio", "Said Artist"))

	f.read(t, id, "ready")

	requireNames(t, "entries", f.named(t),
		"book|Grace Example|Chords|t",
		"tab|Folder|Damaged|t",
		"tab|Folder|Old|t",
		"tab|Folder|Said Half|t",
		"tab|Said Artist|Said Both|f",
		"tab|The Placeholders|Long Road|t",
		"track|Said Artist|Other half|t",
		"track||Said Alone|f")

	const tuning = "E A D G B E"

	requireNames(t, "facts of the files", f.rows(t, `SELECT concat_ws('|', path, title, person, tuning, facts_state,
		facts_version) FROM files`),
		audioFile+"|Said Audio|Said Artist||read|2003",
		bookFile+"||||read|2003",
		looseFile+"|Said Loose||"+tuning+"|read|2003",
		"Songs/Folder/Both.gp|Said Both|Said Artist|"+tuning+"|read|2003",
		"Songs/Folder/Damaged.gp||||unreadable|2003",
		"Songs/Folder/Half.gp|Said Half||"+tuning+"|read|2003",
		"Songs/Folder/Old.gp5||||read|2003",
		"Songs/Folder/Other half.mp3||Said Artist||read|2003",
		songFile+"|||"+tuning+"|read|2003",
		"Tracks/Alone.MP3|Said Alone|||read|2003")

	log := f.logged("library read")[0]
	if log["facts_read"] != 8.0 || log["facts_unreadable"] != 1.0 || log["skipped"] != 0.0 {
		t.Errorf("log = %v, want the facts of 8 files read, 1 unreadable and none skipped", log)
	}

	if got := f.list(t)[0].UnreadableFiles; got != 1 {
		t.Errorf("unreadable files = %d, want 1", got)
	}

	f.requireNoNamesInTheLog(t)

	for _, name := range []string{"Said", "Folder", "Damaged"} {
		if f.capture.Contains(name) {
			t.Errorf("the log holds %q:\n%s", name, f.capture.String())
		}
	}
}

// Files are read again when they change or a newer reader is there, and then named anew. Corrections stay.
func TestTheFactsOfAFileAreReadAgain(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.write(t, songFile, gp(t, "Said", "Said Artist"))
	f.write(t, "Tracks/Damaged.gp", "damaged")
	f.read(t, id, "ready")
	f.exec(t, `UPDATE entries SET own_title = 'Mine' WHERE title = 'Said'`)

	// It no longer says anything.
	f.write(t, songFile, gp(t, "", ""))
	f.read(t, id, "ready")

	song := `SELECT concat_ws('|', person, title, guessed, own_title) FROM entries WHERE kind = 'tab' AND own_title <> ''`
	requireNames(t, "the song", f.rows(t, song), "The Placeholders|Long Road|t|Mine")

	if log := f.logged("library read")[1]; log["facts_read"] != 1.0 || log["facts_unreadable"] != 0.0 {
		t.Errorf("log = %v, want only the changed file read, and the damaged one left alone", log)
	}

	f.exec(t, `UPDATE files SET facts_version = 0`)
	f.read(t, id, "ready")

	if log := f.logged("library read")[2]; log["facts_read"] != 4.0 || log["facts_unreadable"] != 1.0 {
		t.Errorf("log = %v, want all files read by the newer reader", log)
	}
}

// A file names only an entry that is this file and nothing else.
func TestAFileDoesNotNameAnEntryWithOtherFiles(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.write(t, "Tracks/One.mp3", "1")
	f.write(t, "Tracks/Two.mp3", "2")
	f.read(t, id, "ready")
	f.exec(t, `UPDATE files SET entry_id = (SELECT id FROM entries WHERE title = 'One') WHERE path = 'Tracks/Two.mp3'`)

	f.write(t, "Tracks/Two.mp3", mp3("Said", "Said Artist"))
	f.read(t, id, "ready")

	requireNames(t, "tracks", f.rows(t, `SELECT title FROM entries WHERE kind = 'track'`), "One")
	requireNames(t, "the file", f.rows(t, `SELECT title FROM files WHERE path = 'Tracks/Two.mp3'`), "Said")
}

// A disk that fails is no damage of the file, so the next reading tries again.
func TestAFileThatCannotBeOpenedForItsFactsWaits(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.read(t, id, "ready")
	f.exec(t, `UPDATE files SET facts_state = 'waiting', facts_version = 0`)
	lock(t, f.file(songFile))

	f.read(t, id, "ready")

	waiting := `SELECT path FROM files WHERE facts_state = 'waiting'`
	requireNames(t, "waiting", f.rows(t, waiting), songFile)

	if log := f.logged("library read")[1]; log["skipped"] != 1.0 || log["facts_read"] != 3.0 {
		t.Errorf("log = %v, want 1 skipped and the facts of 3 files read", log)
	}

	if got := f.list(t)[0].UnreadableFiles; got != 1 {
		t.Errorf("unreadable files = %d, want 1", got)
	}

	if err := os.Chmod(f.file(songFile), 0o600); err != nil {
		t.Fatalf("giving the rights back: %v", err)
	}

	f.read(t, id, "ready")
	requireNames(t, "waiting after the rights are there", f.rows(t, waiting))
	f.requireNoNamesInTheLog(t)
}

func TestAReadingThatIsStoppedBetweenFactsGoesOnNextTime(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.read(t, id, "ready")
	f.exec(t, `UPDATE files SET facts_state = 'waiting', facts_version = 0`)
	f.clock.Advance(time.Hour)

	// The facts of the last file by path cannot be stored, so the reading is stopped there.
	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	defer func() { _ = tx.Rollback(t.Context()) }() // for a test that ends early

	if _, err = tx.Exec(t.Context(), `SELECT FROM files WHERE path = $1 FOR UPDATE`, songFile); err != nil {
		t.Fatalf("locking a file: %v", err)
	}

	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	done := make(chan error, 1)
	go func() { done <- f.readings.Read(ctx, id) }()

	waiting := `SELECT path FROM files WHERE facts_state = 'waiting'`

	for deadline := time.Now().Add(10 * time.Second); len(f.rows(t, waiting)) != 1; {
		if time.Now().After(deadline) {
			t.Fatal("the facts of the other files were not stored")
		}

		time.Sleep(5 * time.Millisecond)
	}

	f.requireState(t, "reading")
	stop()

	if err = <-done; err == nil {
		t.Error("the stopped reading reports success, so it would not be done again")
	}

	f.requireState(t, "ready")

	if got := f.list(t)[0].LastReadAt; got == nil || !got.Equal(connectedAt()) {
		t.Errorf("last read at %v, want still the time of the complete reading", got)
	}

	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	f.read(t, id, "ready")
	requireNames(t, "waiting", f.rows(t, waiting))

	if log := f.logged("library read")[1]; log["facts_read"] != 1.0 {
		t.Errorf("log = %v, want only the facts of the last file read", log)
	}
}

// 004/FR-021: only a folder that accepts files is written to, and only by removing what ToneSmith left there itself.
func TestAReadingRemovesLeftOverFilesWhereFilesAreAccepted(t *testing.T) {
	t.Parallel()

	const leftOver = "Songs/The Placeholders/.tonesmith-0198c0de-0000-7000-8000-000000000001.part"

	f, id := newReadFixture(t)
	f.write(t, leftOver, "half a file")

	longAgo := connectedAt().Add(-25 * time.Hour)
	if err := os.Chtimes(f.file(leftOver), longAgo, longAgo); err != nil {
		t.Fatalf("setting the time of a file: %v", err)
	}

	before := snapshot(t, f.path("Ada"))

	f.read(t, id, "ready")

	if !maps.Equal(before, snapshot(t, f.path("Ada"))) {
		t.Error("the reading changed a folder that accepts no files")
	}

	f.exec(t, `UPDATE libraries SET accepts_files = true WHERE id = $1`, id)
	f.read(t, id, "ready")

	after := snapshot(t, f.path("Ada"))
	if _, ok := after[f.file(leftOver)]; ok {
		t.Error("the left-over file is still there")
	}

	folder := filepath.Dir(f.file(leftOver)) // whose time is another now
	for _, name := range []string{folder, f.file(leftOver)} {
		delete(before, name)
		delete(after, name)
	}

	if !maps.Equal(before, after) {
		t.Error("the reading changed more than the left-over file")
	}

	f.requireNoNamesInTheLog(t)
}
