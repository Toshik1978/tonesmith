package export_test

import (
	"context"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/export"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// The tests in this file prove that the archive has the user's own library, with their corrections and decisions and
// the names of the files (003/FR-028), and that of nobody else (003/FR-025).

// library stores a library; one without an owner is shared with everyone, by sharedBy.
func (f *fixture) library(t *testing.T, owner, sharedBy *uuid.UUID, name, kind string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO libraries (id, created_at, owner_id, name, kind, path, state, shared_by, shared_at)
		VALUES ($1::uuid, $2, $3, $4, $5, '/srv/made-up-root/' || $1::text, 'new', $6, $2)`,
		id, f.clock.Now(), owner, name, kind, sharedBy)
	f.clock.Advance(time.Minute)

	return id
}

// entry stores an entry with what was read of it.
func (f *fixture) entry(t *testing.T, owner *uuid.UUID, kind, title, person, description string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO entries (id, owner_id, kind, title, person, description, guessed)
		VALUES ($1, $2, $3, $4, $5, $6, true)`, id, owner, kind, title, person, description)

	return id
}

// file stores a file that says something about itself, in an entry or, for nil, in none.
func (f *fixture) file(t *testing.T, of uuid.UUID, entry *uuid.UUID, path string, size int) {
	t.Helper()

	f.exec(t, `INSERT INTO files (id, library_id, path, size, modified_at, identity, kind, title, facts_state, entry_id)
		VALUES ($1, $2, $3, $4, now(), sha256('made-up'), 'document', 'Said By The File', 'read', $5)`,
		uuid.NewV7(), of, path, size, entry)
}

func (f *fixture) place(t *testing.T, of uuid.UUID, path, choice string, entry *uuid.UUID) {
	t.Helper()

	f.exec(t, `INSERT INTO placements (library_id, path, choice, entry_id) VALUES ($1, $2, $3, $4)`,
		of, path, choice, entry)
}

// exportOf returns the files of the archive of a user.
func (f *fixture) exportOf(t *testing.T, user uuid.UUID) map[string][]byte {
	t.Helper()

	archive, err := f.builder.Build(context.Background(), export.Request{UserID: user})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	files, _ := unzip(t, archive.Content)

	return files
}

func TestTheArchiveHoldsTheLibraryOfTheUser(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ada := f.user(t, adaEmail, "Ada Lovelace", exportedAt())
	read, missing := exportedAt().Add(time.Hour), exportedAt().Add(2*time.Hour)

	guitar := f.library(t, &ada, nil, "Guitar", "folder")
	f.exec(t, `UPDATE libraries SET last_read_at = $2, accepts_files = true WHERE id = $1`, guitar, read)
	// The later one, though its name comes first.
	books := f.library(t, &ada, nil, "Books", "calibre")

	// Title, person and paper copy are the user's, the person taken away; kind and description are as they were read.
	corrected := f.entry(t, &ada, "book", "chords_v2", "Wrong Person", "About chords.")
	f.exec(t, `UPDATE entries SET own_title = 'Chords', own_person = '', paper = true WHERE id = $1`, corrected)
	f.file(t, books, &corrected, "Chords/chords.epub", 10)
	f.file(t, guitar, &corrected, "Old/chords.pdf", 20)
	f.exec(t, `UPDATE files SET missing_since = $1 WHERE path = 'Old/chords.pdf'`, missing)

	byHand := f.entry(t, &ada, "book", "On The Shelf", "Grace Example", "")
	f.exec(t, `UPDATE entries SET by_hand = true, paper = true WHERE id = $1`, byHand)

	// A decision took its only file out of it, which goes back there when the decision is taken back.
	setAside := f.entry(t, &ada, "tab", "riff", "", "")
	f.exec(t, `UPDATE entries SET own_kind = 'document', own_description = 'My first riff' WHERE id = $1`, setAside)
	f.file(t, guitar, nil, "Left/riff.gp", 30)
	f.exec(t, `UPDATE files SET left_out = true, former_entry_id = $1 WHERE path = 'Left/riff.gp'`, setAside)

	course := f.entry(t, &ada, "course", "Lessons", "", "")
	f.file(t, guitar, &course, "Lessons/1.mp4", 40)
	f.file(t, guitar, nil, "waits.gp", 50)

	// Calibre has this one without a file.
	noFile := f.entry(t, &ada, "book", "Scales", "Bob Sample", "")
	f.exec(t, `UPDATE entries SET calibre_library_id = $2, calibre_uuid = 'made-up' WHERE id = $1`, noFile, books)

	f.place(t, guitar, "Left", "left_out", nil)
	f.place(t, guitar, "Lessons", "new", &course)
	f.place(t, guitar, "Old", "entry", &corrected)
	f.exec(t, `UPDATE placements SET automatic = true WHERE path = 'Old'`)
	f.place(t, books, "Single", "single", nil)

	requireEqualJSON(t, "library.json", f.exportOf(t, ada)["library.json"], map[string]any{
		"libraries": []map[string]any{
			{
				"id": guitar, "name": "Guitar", "kind": "folder", "connected_at": ts(exportedAt()),
				"last_read_at": ts(read), "accepts_files": true,
				"files_without_entry": []map[string]any{
					{"path": "Left/riff.gp", "size": 30, "missing_since": nil, "left_out": true},
					{"path": "waits.gp", "size": 50, "missing_since": nil, "left_out": false},
				},
			},
			{
				"id": books, "name": "Books", "kind": "calibre", "connected_at": ts(exportedAt().Add(time.Minute)),
				"last_read_at": nil, "accepts_files": false, "files_without_entry": []any{},
			},
		},
		"entries": []map[string]any{
			{
				"id": corrected, "kind": "book", "title": "Chords", "person": "", "description": "About chords.",
				"corrected": []string{"title", "person"}, "own_paper": true, "by_hand": false,
				"files": []map[string]any{
					{"library_id": guitar, "path": "Old/chords.pdf", "size": 20, "missing_since": ts(missing)},
					{"library_id": books, "path": "Chords/chords.epub", "size": 10, "missing_since": nil},
				},
				"returning_files": []any{},
			},
			{
				"id":              byHand,
				"kind":            "book",
				"title":           "On The Shelf",
				"person":          "Grace Example",
				"description":     "",
				"corrected":       []string{},
				"own_paper":       true,
				"by_hand":         true,
				"files":           []any{},
				"returning_files": []any{},
			},
			{
				"id": setAside, "kind": "document", "title": "riff", "person": "", "description": "My first riff",
				"corrected": []string{"kind", "description"}, "own_paper": false, "by_hand": false, "files": []any{},
				"returning_files": []map[string]any{{"library_id": guitar, "path": "Left/riff.gp"}},
			},
			{
				"id": course, "kind": "course", "title": "Lessons", "person": "", "description": "",
				"corrected": []string{}, "own_paper": false, "by_hand": false,
				"files": []map[string]any{
					{"library_id": guitar, "path": "Lessons/1.mp4", "size": 40, "missing_since": nil},
				},
				"returning_files": []any{},
			},
			{
				"id": noFile, "kind": "book", "title": "Scales", "person": "Bob Sample", "description": "",
				"corrected": []string{}, "own_paper": false, "by_hand": false, "files": []any{},
				"returning_files": []any{},
			},
		},
		"placements": []map[string]any{
			{"library_id": guitar, "path": "Left", "choice": "left_out", "entry_id": nil, "automatic": false},
			{"library_id": guitar, "path": "Lessons", "choice": "course", "entry_id": course, "automatic": false},
			{"library_id": guitar, "path": "Old", "choice": "entry", "entry_id": corrected, "automatic": true},
			{"library_id": books, "path": "Single", "choice": "single", "entry_id": nil, "automatic": false},
		},
	})
}

// A decision remembers the entry of each file that it is about, also of one that it leaves there.
func TestAFileThatADecisionLeavesInItsEntryDoesNotReturnToIt(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ada := f.user(t, adaEmail, "Ada Lovelace", exportedAt())
	guitar := f.library(t, &ada, nil, "Guitar", "folder")
	song := f.entry(t, &ada, "tab", "Long Road", "", "")

	const path = "Songs/The Placeholders/Long Road.gp"

	f.file(t, guitar, &song, path, 10)
	f.exec(t, `UPDATE files SET kind = 'tab', title = ''`)

	_, err := library.NewPlacements(store.NewDB(f.pool)).Decide(t.Context(), ada, false, library.Decision{
		Library: guitar, Path: path, Choice: library.ChoiceSingle,
	})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}

	requireEqualJSON(t, "library.json", f.exportOf(t, ada)["library.json"], map[string]any{
		"libraries": []map[string]any{{
			"id": guitar, "name": "Guitar", "kind": "folder", "connected_at": ts(exportedAt()), "last_read_at": nil,
			"files_without_entry": []any{}, "accepts_files": false,
		}},
		"entries": []map[string]any{
			{
				"id":              song,
				"kind":            "tab",
				"title":           "Long Road",
				"person":          "",
				"description":     "",
				"corrected":       []any{},
				"own_paper":       false,
				"by_hand":         false,
				"returning_files": []any{},
				"files": []map[string]any{
					{"library_id": guitar, "path": path, "size": 10, "missing_since": nil},
				},
			},
		},
		"placements": []map[string]any{
			{"library_id": guitar, "path": path, "choice": "single", "entry_id": nil, "automatic": false},
		},
	})
}

// Ada is an administrator who shared a library: that, and what others have, is not her data. Of her own library the
// archive does not say where it is on the server.
func TestTheArchiveHoldsNothingOfASharedLibraryOrOfAnotherUser(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ada, bob := f.user(t, adminEmail, "Ada Lovelace", exportedAt()), f.user(t, bobEmail, "Bob Builder", exportedAt())
	own := f.library(t, &ada, nil, "Own", "folder")
	f.file(t, own, nil, "own.gp", 1)

	for _, owner := range []*uuid.UUID{nil, &bob} {
		theirs := f.library(t, owner, &ada, "Foreign Library", "folder")
		entry := f.entry(t, owner, "book", "Foreign Book", "", "")
		f.file(t, theirs, &entry, "Foreign/book.pdf", 1)
		f.file(t, theirs, nil, "Foreign loose.gp", 1)
		f.place(t, theirs, "Foreign", "new", &entry)
	}

	files := f.exportOf(t, ada)
	if !strings.Contains(string(files["library.json"]), "own.gp") {
		t.Errorf("library.json = %s, want the file of the user's own library", files["library.json"])
	}

	for name, content := range files {
		for _, hidden := range []string{"Foreign", "made-up-root", bob.String()} {
			if strings.Contains(string(content), hidden) {
				t.Errorf("%s contains %q", name, hidden)
			}
		}
	}
}
