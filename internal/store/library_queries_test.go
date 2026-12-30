package store_test

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestALibraryIsCreatedChangedAndDeleted(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	queries, ctx := dbq.New(pool), t.Context()
	userID := newUser(t, pool)

	created, err := queries.CreateLibrary(ctx, dbq.CreateLibraryParams{
		ID: uuid.NewV7(), CreatedAt: schemaNow(), OwnerID: &userID, Name: "Books", Kind: "calibre",
		Path: "/srv/library/books", Tag: "Guitar",
	})
	requireNoError(t, "CreateLibrary", err)
	requireEqual(t, "state of a new library", created.State, "new")

	_, err = queries.UpdateLibraryOfAnyOwner(
		ctx,
		dbq.UpdateLibraryOfAnyOwnerParams{ID: created.ID, Name: "E-books", Tag: "Music"},
	)
	requireNoError(t, "UpdateLibraryOfAnyOwner", err)
	requireNoError(t, "SetLibraryStateForReading", queries.SetLibraryStateForReading(ctx,
		dbq.SetLibraryStateForReadingParams{ID: created.ID, State: "reading"}))

	completed, err := queries.CompleteLibraryReading(ctx,
		dbq.CompleteLibraryReadingParams{ID: created.ID, LastReadAt: schemaNow(), Fingerprint: "f1"})
	requireNoError(t, "CompleteLibraryReading", err)
	requireEqual(t, "libraries completed", completed, 1)

	got, err := queries.GetLibraryOfAnyOwner(ctx, created.ID)
	requireNoError(t, "GetLibraryOfAnyOwner", err)
	requireEqual(t, "name", got.Name, "E-books")
	requireEqual(t, "tag", got.Tag, "Music")
	requireEqual(t, "state after a reading", got.State, "ready")
	requireEqual(t, "fingerprint", got.Fingerprint, "f1")
	requireEqual(t, "the time of the reading is stored",
		got.LastReadAt != nil && got.LastReadAt.Equal(schemaNow()), true)

	deleted, err := queries.DeleteLibraryOfAnyOwner(ctx, created.ID)
	requireNoError(t, "DeleteLibraryOfAnyOwner", err)
	requireEqual(t, "libraries deleted", deleted, 1)
}

// The fingerprint says that nothing changed since the last reading, which is not so for a new tag. A new name keeps it.
func TestANewTagEmptiesTheFingerprintOfALibrary(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	queries, ctx := dbq.New(pool), t.Context()
	id := stored(t, pool, "libraries", libraryRow(newUser(t, pool)).with(row{
		"kind": "calibre", "tag": "Guitar", "fingerprint": "f1",
	}))

	got, err := queries.UpdateLibraryOfAnyOwner(
		ctx,
		dbq.UpdateLibraryOfAnyOwnerParams{ID: id, Name: "New", Tag: "Guitar"},
	)
	requireNoError(t, "a new name", err)
	requireEqual(t, "fingerprint after a new name", got.Fingerprint, "f1")

	got, err = queries.UpdateLibraryOfAnyOwner(
		ctx,
		dbq.UpdateLibraryOfAnyOwnerParams{ID: id, Name: "New", Tag: "Music"},
	)
	requireNoError(t, "a new tag", err)
	requireEqual(t, "fingerprint after a new tag", got.Fingerprint, "")
}

// 003/FR-006: the list for administrators has every library, with counts of the files that are there.
func TestLibrariesAreListedWithTheCountsOfTheirFiles(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	full := stored(t, pool, "libraries", libraryRow(userID).with(row{"name": "A"}))
	mustInsert(t, pool, "libraries", sharedLibraryRow().with(row{"name": "B"}))

	for _, set := range []row{
		{},
		{"facts_state": "read"},
		{"facts_state": "unreadable"},
		{"facts_state": "unreadable", "missing_since": schemaNow()},
	} {
		mustInsert(t, pool, "files", fileRow(full).with(set))
	}

	got, err := dbq.New(pool).ListLibrariesOfAnyOwner(t.Context())
	requireNoError(t, "ListLibrariesOfAnyOwner", err)

	if len(got) != 2 {
		t.Fatalf("%d libraries, want 2", len(got))
	}

	requireEqual(t, "first library", got[0].Library.ID, full)
	requireEqual(t, "files", got[0].Files, 3)
	requireEqual(t, "unreadable files", got[0].UnreadableFiles, 1)
	requireEqual(t, "files of the empty library", got[1].Files, 0)
}

// A file that changed or came back keeps its entry and what was read from it, and waits to be read again.
func TestAFileIsStoredMarkedMissingAndFoundAgain(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	queries, ctx := dbq.New(pool), t.Context()
	libraryID, entryID, fileID := filledLibrary(t, pool, libraryRow(newUser(t, pool)))
	_, _, elsewhere := filledLibrary(t, pool, libraryRow(newUser(t, pool)))

	mustExec(t, pool, `UPDATE files SET title = 'Intro', facts_state = 'read', facts_version = 1`)

	missing := dbq.MarkFilesMissingForReadingParams{
		LibraryID: libraryID, Ids: []uuid.UUID{fileID, elsewhere}, Now: schemaNow(),
	}
	marked, err := queries.MarkFilesMissingForReading(ctx, missing)
	requireNoError(t, "MarkFilesMissingForReading", err)
	requireEqual(t, "files marked, only of the library", marked, 1)

	missing.Now = schemaNow().Add(time.Hour)
	marked, err = queries.MarkFilesMissingForReading(ctx, missing)
	requireNoError(t, "MarkFilesMissingForReading again", err)
	requireEqual(t, "files marked again", marked, 0)

	before := onlyFile(t, queries, libraryID)
	requireEqual(t, "missing since the first time",
		before.MissingSince != nil && before.MissingSince.Equal(schemaNow()), true)

	storedID, err := queries.UpsertFileForReading(ctx, dbq.UpsertFileForReadingParams{
		ID: uuid.NewV7(), LibraryID: libraryID, Path: before.Path, Size: 20,
		ModifiedAt: schemaNow().Add(time.Hour), Identity: hashOf(2, 32), Kind: "track",
	})
	requireNoError(t, "UpsertFileForReading", err)
	requireEqual(t, "id of the stored file", storedID, fileID)

	after := onlyFile(t, queries, libraryID)
	requireEqual(t, "size", after.Size, 20)
	requireEqual(t, "identity", after.Identity[0], 2)
	requireEqual(t, "facts state", after.FactsState, "waiting")
	requireEqual(t, "facts version", after.FactsVersion, 0)
	requireEqual(t, "the file is there", after.MissingSince == nil, true)
	requireEqual(t, "the entry is kept", after.EntryID != nil && *after.EntryID == entryID, true)
	requireEqual(t, "the title is kept", count(t, pool,
		`SELECT count(*) FROM files WHERE id = $1 AND title = 'Intro'`, fileID), 1)
}

// onlyFile returns the one file of the library.
func onlyFile(t *testing.T, queries *dbq.Queries, libraryID uuid.UUID) dbq.ListFilesForReadingRow {
	t.Helper()

	files, err := queries.ListFilesForReading(t.Context(), libraryID)
	requireNoError(t, "ListFilesForReading", err)

	if len(files) != 1 {
		t.Fatalf("%d files, want 1", len(files))
	}

	return files[0]
}

// createEntry stores a book of the owner, or a shared one, through its query.
func createEntry(t *testing.T, pool *pgxpool.Pool, ownerID *uuid.UUID) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	requireNoError(t, "CreateEntry", dbq.New(pool).CreateEntry(t.Context(), dbq.CreateEntryParams{
		ID: id, OwnerID: ownerID, Kind: "book", Title: "Setup", Person: "Jane Example", Guessed: true,
	}))

	return id
}

// 003/FR-025: an entry of another user is not read, changed or deleted. A shared one is read by everyone, and changed
// and deleted by administrators, who have no such right to the entry of a user.
func TestEntriesAreScopedToTheUser(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	queries, ctx := dbq.New(pool), t.Context()
	owner, other := newUser(t, pool), newUser(t, pool)

	for name, tc := range map[string]struct {
		ownerID          *uuid.UUID
		userID           uuid.UUID
		isAdmin          bool
		reads, changesIt bool
	}{
		"the owner":                        {&owner, owner, false, true, true},
		"another user":                     {&owner, other, false, false, false},
		"another administrator":            {&owner, other, true, false, false},
		"a user, a shared entry":           {nil, other, false, true, false},
		"an administrator, a shared entry": {nil, other, true, true, true},
	} {
		id := createEntry(t, pool, tc.ownerID)

		_, err := queries.GetEntry(ctx, dbq.GetEntryParams{ID: id, UserID: tc.userID})
		if tc.reads {
			requireNoError(t, name+": GetEntry", err)
		} else {
			requireEqual(t, name+": GetEntry finds nothing", errors.Is(err, pgx.ErrNoRows), true)
		}

		want := int64(0)
		if tc.changesIt {
			want = 1
		}

		changed, err := queries.SetEntryCorrections(ctx, dbq.SetEntryCorrectionsParams{
			ID: id, UserID: tc.userID, IsAdmin: tc.isAdmin, OwnTitle: new("Mine"),
		})
		requireNoError(t, name+": SetEntryCorrections", err)
		requireEqual(t, name+": entries changed", changed, want)

		changed, err = queries.ChangeEntry(ctx, dbq.ChangeEntryParams{
			ID: id, UserID: tc.userID, IsAdmin: tc.isAdmin, Title: new("Mine"),
		})
		requireNoError(t, name+": ChangeEntry", err)
		requireEqual(t, name+": entries changed in place", changed, want)

		deleted, err := queries.DeleteEntry(ctx, dbq.DeleteEntryParams{
			ID: id, UserID: tc.userID, IsAdmin: tc.isAdmin,
		})
		requireNoError(t, name+": DeleteEntry", err)
		requireEqual(t, name+": entries deleted", deleted, want)
	}
}

// 003/FR-016: a reading changes what was read and leaves the corrections, and a correction can be taken back.
func TestAReadingKeepsTheCorrectionsOfAnEntry(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	queries, ctx := dbq.New(pool), t.Context()
	userID := newUser(t, pool)
	id := stored(t, pool, "entries", entryRow(userID).with(row{"kind": "tab", "description": "Frets", "guessed": true}))
	libraryID := stored(t, pool, "libraries", libraryRow(userID))
	fileID := stored(t, pool, "files", fileRow(libraryID).with(row{"entry_id": id}))

	corrections := dbq.SetEntryCorrectionsParams{
		ID: id, UserID: userID, OwnKind: new("course"), OwnTitle: new("Mine"), OwnPerson: new(""), Paper: true,
	}
	_, err := queries.SetEntryCorrections(ctx, corrections)
	requireNoError(t, "SetEntryCorrections", err)
	requireNoError(t, "NameEntryOfFileForReading", queries.NameEntryOfFileForReading(ctx,
		dbq.NameEntryOfFileForReadingParams{
			LibraryID: libraryID, FileID: fileID, Title: "Guitar Setup", Person: "Jane Example",
		}))

	got, err := queries.GetEntry(ctx, dbq.GetEntryParams{ID: id, UserID: userID})
	requireNoError(t, "GetEntry", err)
	requireEqual(t, "title", got.Title, "Guitar Setup")
	requireEqual(t, "description", got.Description, "Frets")
	requireEqual(t, "guessed", got.Guessed, false)
	requireEqual(t, "corrected kind", got.OwnKind != nil && *got.OwnKind == "course", true)
	requireEqual(t, "corrected title", got.OwnTitle != nil && *got.OwnTitle == "Mine", true)
	requireEqual(t, "a person corrected to nobody", got.OwnPerson != nil && *got.OwnPerson == "", true)
	requireEqual(t, "paper", got.Paper, true)

	corrections.OwnTitle = nil
	_, err = queries.SetEntryCorrections(ctx, corrections)
	requireNoError(t, "SetEntryCorrections back", err)

	got, err = queries.GetEntry(ctx, dbq.GetEntryParams{ID: id, UserID: userID})
	requireNoError(t, "GetEntry", err)
	requireEqual(t, "the corrected title is taken back", got.OwnTitle == nil, true)
}

// An entry is named by its file only while it is a tab or a track with no other file, not even a missing one.
func TestOnlyTheEntryOfASingleFileIsNamedByIt(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	queries, ctx := dbq.New(pool), t.Context()
	userID := newUser(t, pool)
	libraryID, elsewhere := stored(t, pool, "libraries", libraryRow(userID)), uuid.NewV7()

	for name, tc := range map[string]struct {
		kind      string
		libraryID uuid.UUID
		others    []row
		want      string
	}{
		"a tab":                     {"tab", libraryID, nil, "Said"},
		"a track":                   {"track", libraryID, nil, "Said"},
		"a video":                   {"video", libraryID, nil, "Setup"},
		"a book":                    {"book", libraryID, nil, "Setup"},
		"a track with another file": {"track", libraryID, []row{{}}, "Setup"},
		"a track with a missing file": {
			"track", libraryID, []row{{"missing_since": schemaNow()}}, "Setup",
		},
		"a file of another library": {"track", elsewhere, nil, "Setup"},
	} {
		id := stored(t, pool, "entries", entryRow(userID).with(row{"kind": tc.kind}))
		fileID := stored(t, pool, "files", fileRow(libraryID).with(row{"entry_id": id}))

		for _, other := range tc.others {
			mustInsert(t, pool, "files", fileRow(libraryID).with(row{"entry_id": id}).with(other))
		}

		requireNoError(t, name, queries.NameEntryOfFileForReading(ctx, dbq.NameEntryOfFileForReadingParams{
			LibraryID: tc.libraryID, FileID: fileID, Title: "Said",
		}))

		got, err := queries.GetEntry(ctx, dbq.GetEntryParams{ID: id, UserID: userID})
		requireNoError(t, name+": GetEntry", err)
		requireEqual(t, name+": title", got.Title, tc.want)
	}
}

// A placement is made, replaced and deleted only by who may change the library, and never names an entry of another
// owner.
func TestPlacementsAreScopedToTheUser(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	queries, ctx := dbq.New(pool), t.Context()
	owner, other := newUser(t, pool), newUser(t, pool)
	library := stored(t, pool, "libraries", libraryRow(owner))
	shared := stored(t, pool, "libraries", sharedLibraryRow())
	ofOwner, ofOther, ofAll := createEntry(t, pool, &owner), createEntry(t, pool, &other), createEntry(t, pool, nil)

	for name, tc := range map[string]struct {
		libraryID, userID uuid.UUID
		isAdmin           bool
		entryID           *uuid.UUID
		want              int64
	}{
		"the owner":                           {library, owner, false, nil, 1},
		"the owner, with an entry":            {library, owner, false, &ofOwner, 1},
		"the owner, with an entry of another": {library, owner, false, &ofOther, 0},
		"the owner, with a shared entry":      {library, owner, false, &ofAll, 0},
		"another user":                        {library, other, false, nil, 0},
		"another administrator":               {library, other, true, nil, 0},
		"a user, a shared library":            {shared, other, false, nil, 0},
		"an administrator, a shared library":  {shared, other, true, &ofAll, 1},
		"an administrator, with an own entry": {shared, other, true, &ofOther, 0},
	} {
		put := dbq.PutPlacementParams{
			LibraryID: tc.libraryID, Path: "Old", Choice: "single", EntryID: tc.entryID,
			UserID: tc.userID, IsAdmin: tc.isAdmin,
		}
		if tc.entryID != nil {
			put.Choice = "entry"
		}

		stored, err := queries.PutPlacement(ctx, put)
		requireNoError(t, name+": PutPlacement", err)
		requireEqual(t, name+": placements stored", stored, tc.want)
	}

	placements, err := queries.ListPlacementsForReading(ctx, shared)
	requireNoError(t, "ListPlacementsForReading", err)
	requireEqual(t, "placements of the shared library", len(placements), 1)

	// Those who may not come first, while there is a placement to delete.
	for _, tc := range []struct {
		name              string
		libraryID, userID uuid.UUID
		isAdmin           bool
		want              int64
	}{
		{"another administrator", library, other, true, 0},
		{"the owner", library, owner, false, 1},
		{"a user, a shared library", shared, other, false, 0},
		{"an administrator, a shared library", shared, other, true, 1},
	} {
		deleted, err := queries.DeletePlacement(ctx, dbq.DeletePlacementParams{
			LibraryID: tc.libraryID, Path: "Old", UserID: tc.userID, IsAdmin: tc.isAdmin,
		})
		requireNoError(t, tc.name+": DeletePlacement", err)
		requireEqual(t, tc.name+": placements deleted", deleted, tc.want)
	}
}

// A decision about a folder replaces the earlier one.
func TestAPlacementReplacesTheEarlierOne(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	queries, ctx := dbq.New(pool), t.Context()
	owner := newUser(t, pool)
	library, entryID, _ := filledLibrary(t, pool, libraryRow(owner))

	_, err := queries.PutPlacement(ctx, dbq.PutPlacementParams{
		LibraryID: library, Path: "Old", Choice: "left_out", UserID: owner,
	})
	requireNoError(t, "PutPlacement", err)

	placements, err := queries.ListPlacementsForReading(ctx, library)
	requireNoError(t, "ListPlacementsForReading", err)

	if len(placements) != 1 {
		t.Fatalf("%d placements, want 1", len(placements))
	}

	requireEqual(t, "choice", placements[0].Choice, "left_out")
	requireEqual(t, "the entry "+entryID.String()+" is no longer named", placements[0].EntryID == nil, true)
}
