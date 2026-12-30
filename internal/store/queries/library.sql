-- name: CreateLibrary :one
-- CreateLibrary connects a folder, for the administration. The unique constraint on the path refuses one that is
-- connected already.
INSERT INTO libraries (id, created_at, owner_id, name, kind, path, tag, state, shared_by, shared_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'new', $8, $9)
RETURNING *;

-- name: GetLibraryOfAnyOwner :one
-- GetLibraryOfAnyOwner returns a library, whoever owns it: for the administration and the reading, never for the request
-- of a user who is not an administrator.
SELECT * FROM libraries WHERE id = $1;

-- name: LockLibraryOfAnyOwner :one
-- LockLibraryOfAnyOwner returns a library, whoever owns it, and locks its row until the transaction ends, for a change
-- by the administration and for the filing by a reading, so that neither happens during the other.
SELECT * FROM libraries WHERE id = $1 FOR UPDATE;

-- name: LockLibraryPaths :exec
-- LockLibraryPaths is taken by each transaction that connects a folder, so that of two that connect folders inside each
-- other the later one sees what the earlier one stored.
SELECT pg_advisory_xact_lock(hashtextextended('library.paths', 0));

-- name: ListLibraryPathsOfAnyOwner :many
-- ListLibraryPathsOfAnyOwner returns the folders of all libraries, for the administration.
SELECT path FROM libraries ORDER BY path;

-- name: ListLibraryIDsForReading :many
-- ListLibraryIDsForReading returns the ids of all libraries, whoever owns them, each of which is to be read.
SELECT id FROM libraries ORDER BY id;

-- name: ListLibrariesOfAnyOwner :many
-- ListLibrariesOfAnyOwner returns every library by name, for the administration, with the number of its files that are
-- there and of what could not be read: those among them whose facts could not, and what the last complete reading had to
-- skip. It tells no names of files.
SELECT sqlc.embed(libraries),
    (SELECT count(*) FROM files WHERE files.library_id = libraries.id AND files.missing_since IS NULL) AS files,
    (libraries.skipped_files + (SELECT count(*) FROM files WHERE files.library_id = libraries.id
        AND files.missing_since IS NULL AND files.facts_state = 'unreadable'))::bigint AS unreadable_files
FROM libraries
ORDER BY libraries.name, libraries.id;

-- name: UpdateLibraryOfAnyOwner :one
-- UpdateLibraryOfAnyOwner changes the name and the tag of a library, for the administration; no row when it is gone.
-- Another tag empties the fingerprint, so that the next reading does not skip the library as unchanged.
UPDATE libraries
SET name = @name, tag = @tag, fingerprint = CASE WHEN tag = @tag THEN fingerprint ELSE '' END
WHERE id = @id
RETURNING *;

-- name: DeleteLibraryOfAnyOwner :execrows
-- DeleteLibraryOfAnyOwner disconnects a library, for the administration. Its files and placements go with it, its
-- entries stay: the caller deletes those that would have no file left before it, in the same transaction.
DELETE FROM libraries WHERE id = $1;

-- name: DeleteEntriesOnlyInLibrary :exec
-- DeleteEntriesOnlyInLibrary deletes the entries of a library that is about to be disconnected, corrections included,
-- except those that also have a file of another library or were made by hand. It comes before the deletion of the
-- library, which would take away what tells its entries.
DELETE FROM entries
WHERE NOT by_hand
    AND (calibre_library_id = @library_id::uuid
        OR EXISTS (SELECT 1 FROM files WHERE files.entry_id = entries.id AND files.library_id = @library_id::uuid))
    AND NOT EXISTS (SELECT 1 FROM files WHERE files.entry_id = entries.id AND files.library_id <> @library_id::uuid);

-- name: SetLibraryStateForReading :exec
-- SetLibraryStateForReading records that a reading started or failed; CompleteLibraryReading records its success.
UPDATE libraries SET state = @state WHERE id = @id;

-- name: CompleteLibraryReading :exec
-- CompleteLibraryReading records a complete reading, after which the library is ready.
UPDATE libraries SET state = 'ready', last_read_at = @last_read_at::timestamptz, fingerprint = @fingerprint,
    skipped_files = @skipped_files
WHERE id = @id;

-- name: ListFilesForReading :many
-- ListFilesForReading returns the files of a library, missing ones included, to compare them with the folder.
SELECT id, path, size, modified_at, identity, kind, facts_state, facts_version, missing_since, entry_id
FROM files
WHERE library_id = $1
ORDER BY path;

-- name: UpsertFileForReading :one
-- UpsertFileForReading stores a file that is new, has changed or is there again, and returns its ID, which is the given
-- one only for a new file. Its facts wait to be read; until then it keeps those of before, and it keeps its entry.
INSERT INTO files (id, library_id, path, size, modified_at, identity, kind, facts_state)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'waiting')
ON CONFLICT (library_id, path) DO UPDATE
SET size = EXCLUDED.size, modified_at = EXCLUDED.modified_at, identity = EXCLUDED.identity, kind = EXCLUDED.kind,
    facts_state = EXCLUDED.facts_state, facts_version = 0, missing_since = NULL
RETURNING id;

-- name: MarkFilesMissingForReading :execrows
-- MarkFilesMissingForReading marks files of a library as missing and returns how many are newly so: one that was
-- missing before keeps its time.
UPDATE files SET missing_since = @now::timestamptz
WHERE library_id = @library_id AND id = ANY(@ids::uuid[]) AND missing_since IS NULL;

-- name: MarkFilesFoundForReading :exec
-- MarkFilesFoundForReading takes back that files of a library are missing: they are there again as they were, so what is
-- known about them stays.
UPDATE files SET missing_since = NULL
WHERE library_id = @library_id AND id = ANY(@ids::uuid[]) AND missing_since IS NOT NULL;

-- name: SetEntryOfFilesForReading :exec
-- SetEntryOfFilesForReading makes files of a library part of an entry. The caller has locked the row of the library, so
-- that it is not disconnected meanwhile, which would leave the entry without files.
UPDATE files SET entry_id = @entry_id::uuid WHERE library_id = @library_id AND id = ANY(@ids::uuid[]);

-- name: CreateEntry :exec
-- CreateEntry stores an entry of the given owner, without one a shared entry. The caller takes the owner from the
-- library that is read, or from the session for a book that is added by hand.
INSERT INTO entries (
    id, owner_id, kind, title, person, description, guessed, by_hand, calibre_library_id, calibre_uuid
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: GetEntry :one
-- GetEntry returns an entry of the given user or a shared one; no row for one of another user.
SELECT id, owner_id, kind, title, person, description, guessed, own_kind, own_title, own_person, own_description, paper,
    by_hand, cover_file_id
FROM entries
WHERE id = @id AND (owner_id = @user_id::uuid OR owner_id IS NULL);

-- name: UpdateEntryForReading :exec
-- UpdateEntryForReading stores what was read about an entry. The corrections stay.
UPDATE entries SET kind = @kind, title = @title, person = @person, description = @description, guessed = @guessed
WHERE id = @id;

-- name: DeleteEmptyEntriesForReading :exec
-- DeleteEmptyEntriesForReading deletes the entries of an owner, without one the shared entries, that have no file, not
-- even a missing one, and about which the user said nothing. A book made by hand or known from Calibre needs no file.
DELETE FROM entries
WHERE owner_id IS NOT DISTINCT FROM sqlc.narg(owner_id)::uuid
    AND NOT by_hand AND calibre_library_id IS NULL AND NOT paper
    AND own_kind IS NULL AND own_title IS NULL AND own_person IS NULL AND own_description IS NULL
    AND NOT EXISTS (SELECT 1 FROM files WHERE files.entry_id = entries.id);

-- name: SetEntryCorrections :execrows
-- SetEntryCorrections replaces all corrections of an entry, NULL for none, and whether there is a paper copy. It changes
-- an entry of the given user, or a shared one for an administrator, and returns how many rows changed.
UPDATE entries
SET own_kind = sqlc.narg(own_kind), own_title = sqlc.narg(own_title), own_person = sqlc.narg(own_person),
    own_description = sqlc.narg(own_description), paper = @paper
WHERE id = @id AND (owner_id = @user_id::uuid OR (owner_id IS NULL AND @is_admin::boolean));

-- name: DeleteEntry :execrows
-- DeleteEntry deletes an entry of the given user, or a shared one for an administrator, and returns how many rows were
-- deleted. The caller judges whether it may go, and deletes its missing files first: files that are left stay without an
-- entry.
DELETE FROM entries
WHERE id = @id AND (owner_id = @user_id::uuid OR (owner_id IS NULL AND @is_admin::boolean));

-- name: PutPlacement :execrows
-- PutPlacement stores the decision about a folder or a file, in place of an earlier one, and returns how many rows it
-- stored: 0 unless the library is the given user's, or shared and the user an administrator, and the entry, if there is
-- one, has the same owner as the library.
INSERT INTO placements (library_id, path, choice, entry_id)
SELECT libraries.id, @path::text, @choice::text, sqlc.narg(entry_id)::uuid
FROM libraries
WHERE libraries.id = @library_id
    AND (libraries.owner_id = @user_id::uuid OR (libraries.owner_id IS NULL AND @is_admin::boolean))
    AND (sqlc.narg(entry_id)::uuid IS NULL OR EXISTS (
        SELECT 1 FROM entries
        WHERE entries.id = sqlc.narg(entry_id)::uuid AND entries.owner_id IS NOT DISTINCT FROM libraries.owner_id
    ))
ON CONFLICT (library_id, path) DO UPDATE SET choice = EXCLUDED.choice, entry_id = EXCLUDED.entry_id;

-- name: ListPlacementsForReading :many
-- ListPlacementsForReading returns what was decided about the folders and files of a library, by path.
SELECT path, choice, entry_id FROM placements WHERE library_id = $1 ORDER BY path;

-- name: DeletePlacement :execrows
-- DeletePlacement takes back the decision about a folder or a file of a library of the given user, or of a shared one
-- for an administrator, and returns how many rows were deleted.
DELETE FROM placements
USING libraries
WHERE placements.library_id = @library_id AND placements.path = @path AND libraries.id = placements.library_id
    AND (libraries.owner_id = @user_id::uuid OR (libraries.owner_id IS NULL AND @is_admin::boolean));
