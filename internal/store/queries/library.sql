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

-- name: LockLibraryToDecide :one
-- LockLibraryToDecide returns a library of the given user or a shared one, which only an administrator decides about, and
-- locks its row until the transaction ends; no row for one of another user.
SELECT * FROM libraries WHERE id = @id AND (owner_id = @user_id::uuid OR owner_id IS NULL) FOR UPDATE;

-- name: GetLibraryToDecide :one
-- GetLibraryToDecide returns the library that LockLibraryToDecide does, without a lock.
SELECT * FROM libraries WHERE id = @id AND (owner_id = @user_id::uuid OR owner_id IS NULL);

-- name: LockLibrariesOfEntry :many
-- LockLibrariesOfEntry returns the libraries that have files of an entry or decisions that name it, and locks their rows
-- until the transaction ends, always in the same order. The entry is one of the given user, or a shared one for an
-- administrator; no row for another one.
SELECT * FROM libraries
WHERE id IN (
    SELECT library_id FROM files WHERE entry_id = @entry_id::uuid
    UNION
    SELECT library_id FROM placements WHERE entry_id = @entry_id::uuid
) AND EXISTS (
    SELECT 1 FROM entries WHERE entries.id = @entry_id::uuid
        AND (entries.owner_id = @user_id::uuid OR (entries.owner_id IS NULL AND @is_admin::boolean))
)
ORDER BY id
FOR UPDATE;

-- name: LockLibrariesOfOwner :many
-- LockLibrariesOfOwner returns the libraries of an owner, without one the shared ones, and locks their rows until the
-- transaction ends, always in the same order, for a reading that joins books of several. Others can refer to them
-- meanwhile, as a change of the audience of one does that gives an entry a place in another one.
SELECT * FROM libraries WHERE owner_id IS NOT DISTINCT FROM sqlc.narg(owner_id)::uuid ORDER BY id FOR NO KEY UPDATE;

-- name: LockLibraryPaths :exec
-- LockLibraryPaths is taken by each transaction that connects a folder, so that of two that connect folders inside each
-- other the later one sees what the earlier one stored.
SELECT pg_advisory_xact_lock(hashtextextended('library.paths', 0));

-- name: ListLibraryPathsOfAnyOwner :many
-- ListLibraryPathsOfAnyOwner returns the folders of all libraries, for the administration.
SELECT path FROM libraries ORDER BY path;

-- name: HasCalibreLibraryAt :one
-- HasCalibreLibraryAt tells whether the folder at a path is connected as a library of Calibre, for the administration.
SELECT EXISTS (SELECT 1 FROM libraries WHERE path = $1 AND kind = 'calibre');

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
-- Another tag empties the fingerprint, so that the next reading does not skip the library as unchanged, and what the
-- last reading said of the state no longer holds: no book had the tag of before, maybe.
UPDATE libraries
SET name = @name, tag = @tag, fingerprint = CASE WHEN tag = @tag THEN fingerprint ELSE '' END,
    state = CASE WHEN tag = @tag THEN state ELSE 'new' END
WHERE id = @id
RETURNING *;

-- name: SetLibraryAudience :one
-- SetLibraryAudience makes a library that of another user or, without one, of everyone, for the administration, with who
-- confirmed the right to share it and when. Whether its user may add files was said of the user before.
UPDATE libraries
SET owner_id = sqlc.narg(owner_id), shared_by = sqlc.narg(shared_by), shared_at = sqlc.narg(shared_at),
    accepts_files = false
WHERE id = @id
RETURNING *;

-- name: SetLibraryAcceptsFiles :one
-- SetLibraryAcceptsFiles says whether the user of a library may add files to its folder, for the administration; no row
-- when that is so already.
UPDATE libraries SET accepts_files = @accepts_files
WHERE id = @id AND accepts_files <> @accepts_files
RETURNING *;

-- name: ListLibrariesToAddTo :many
-- ListLibrariesToAddTo returns the libraries of the given user that accept files, by name.
SELECT id, name, path FROM libraries WHERE owner_id = @user_id::uuid AND accepts_files ORDER BY lower(name), id;

-- name: ListFoldersOfArtists :many
-- ListFoldersOfArtists returns the folders of artists in a library of the given user, by path: those directly in the
-- folder Songs at the top, however that is written, or in one of the given folders, that hold a file. Those of which
-- every file is missing come last.
SELECT found.folder::text AS folder
FROM (
    SELECT around.beginning || split_part(substr(files.path, length(around.beginning) + 1), '/', 1) AS folder,
        bool_and(files.missing_since IS NOT NULL) AS missing
    FROM files JOIN libraries ON libraries.id = files.library_id
        CROSS JOIN LATERAL (
            SELECT left(files.path, length('songs/')) AS beginning WHERE files.path ILIKE 'songs/%'
            UNION
            SELECT given || '/' FROM unnest(@folders::text[]) AS given WHERE starts_with(files.path, given || '/')
        ) AS around
    WHERE files.library_id = @library_id AND libraries.owner_id = @user_id::uuid
        AND strpos(substr(files.path, length(around.beginning) + 1), '/') > 0
    GROUP BY 1
) AS found
ORDER BY found.missing, found.folder COLLATE "C";

-- name: ListFilesOfSongsInFolders :many
-- ListFilesOfSongsInFolders returns the files below the given folders of a library of the given user that ListFilesOfSongs
-- would take if songs are made of them, those that are there before the missing ones.
SELECT files.path, files.person, (files.missing_since IS NOT NULL)::boolean AS missing
FROM files JOIN libraries ON libraries.id = files.library_id
    JOIN entries ON entries.id = files.entry_id
WHERE files.library_id = @library_id AND libraries.owner_id = @user_id::uuid
    AND coalesce(entries.own_kind, entries.kind) IN ('tab', 'track', 'video', 'document')
    AND EXISTS (SELECT 1 FROM unnest(@folders::text[]) AS given WHERE starts_with(files.path, given || '/'))
ORDER BY files.missing_since IS NOT NULL, files.path COLLATE "C";

-- name: ListFilesBelowFolder :many
-- ListFilesBelowFolder returns the files below a folder of a library of the given user, or of a shared one for an
-- administrator, by path, the missing ones included. Of the entry that a file has it tells the kind as it is shown and as
-- it was made, empty without an entry, and the one that a user corrected it to, empty without that.
SELECT files.path, files.title, files.person, (files.missing_since IS NOT NULL)::boolean AS missing,
    coalesce(entries.own_kind, entries.kind, '')::text AS entry_kind, coalesce(entries.own_kind, '')::text AS own_kind,
    files.entry_id, coalesce(entries.kind, '')::text AS made_kind
FROM files JOIN libraries ON libraries.id = files.library_id
    LEFT JOIN entries ON entries.id = files.entry_id
WHERE files.library_id = @library_id
    AND (libraries.owner_id = @user_id::uuid OR (libraries.owner_id IS NULL AND @is_admin::boolean))
    AND starts_with(files.path, @folder::text || '/')
ORDER BY files.path COLLATE "C";

-- name: ResetLibraryOfAnyOwner :exec
-- ResetLibraryOfAnyOwner puts a library of Calibre back to before its first reading, for the administration. The caller
-- deletes what is known of its books and files.
UPDATE libraries SET state = 'new', last_read_at = NULL, fingerprint = '', skipped_files = 0 WHERE id = $1;

-- name: ForgetFilingOfLibrary :exec
-- ForgetFilingOfLibrary takes all files of a library out of their entries, forgets the entries that are kept for them and
-- takes back that they are left out. The caller has locked the row of the library, and files them anew in the same
-- transaction.
UPDATE files SET entry_id = NULL, former_entry_id = NULL, left_out = false WHERE library_id = $1;

-- name: DeleteMissingFilesOfLibrary :exec
-- DeleteMissingFilesOfLibrary forgets the files that are gone from a library whose audience changes. The entries that only
-- they belong to are deleted before.
DELETE FROM files WHERE library_id = $1 AND missing_since IS NOT NULL;

-- name: DeletePlacementsOfLibrary :exec
-- DeletePlacementsOfLibrary forgets everything that was decided about a library whose audience changes.
DELETE FROM placements WHERE library_id = $1;

-- name: DeleteLibraryOfAnyOwner :execrows
-- DeleteLibraryOfAnyOwner disconnects a library, for the administration. Its files and placements go with it, its
-- entries stay: the caller deletes those that would have no file left before it, in the same transaction.
DELETE FROM libraries WHERE id = $1;

-- name: DeleteEntriesOnlyInLibrary :exec
-- DeleteEntriesOnlyInLibrary deletes the entries of a folder that is about to be disconnected or to get another audience,
-- corrections included, except those that also have a file of another library, were made by hand or are books of Calibre.
-- A file that can go back to an entry counts like one that it has. It comes before the files go or are filed anew, as
-- they tell which entries are of the library.
DELETE FROM entries
WHERE NOT by_hand AND calibre_library_id IS NULL
    AND (EXISTS (SELECT 1 FROM files WHERE files.entry_id = entries.id AND files.library_id = @library_id::uuid)
        OR EXISTS (SELECT 1 FROM files WHERE files.former_entry_id = entries.id AND files.library_id = @library_id::uuid))
    AND NOT EXISTS (SELECT 1 FROM files WHERE files.entry_id = entries.id AND files.library_id <> @library_id::uuid)
    AND NOT EXISTS (
        SELECT 1 FROM files WHERE files.former_entry_id = entries.id AND files.library_id <> @library_id::uuid
    );

-- name: ListCalibreEntriesForReading :many
-- ListCalibreEntriesForReading returns the books that are known of a library of Calibre, in the order in which they were
-- found.
SELECT id, calibre_uuid::text AS calibre_uuid FROM entries WHERE calibre_library_id = @library_id::uuid ORDER BY id;

-- name: NameCalibreEntryForReading :exec
-- NameCalibreEntryForReading stores what Calibre says about a book of the given library, whose ID can be another one than
-- before. The corrections stay, and an entry that has all of it already is not written.
UPDATE entries
SET calibre_uuid = @calibre_uuid::text, title = @title, person = @person, description = @description
WHERE id = @id AND calibre_library_id = @library_id::uuid
    AND (calibre_uuid, title, person, description)
        IS DISTINCT FROM (@calibre_uuid::text, @title::text, @person::text, @description::text);

-- name: ReleaseCalibreEntries :exec
-- ReleaseCalibreEntries takes entries out of a library of Calibre, with its description of them. The caller deletes those
-- that have no file then, and names the others.
UPDATE entries SET calibre_library_id = NULL, calibre_uuid = NULL, description = ''
WHERE calibre_library_id = @library_id::uuid AND id = ANY(@ids::uuid[]);

-- name: DeleteCalibreEntriesLeftEmpty :exec
-- DeleteCalibreEntriesLeftEmpty deletes those of the given entries, books that a library of Calibre has no more, that
-- have no file and to which none can go back, corrections included. The caller has locked their rows before.
DELETE FROM entries
WHERE calibre_library_id = @library_id::uuid AND id = ANY(@ids::uuid[])
    AND NOT EXISTS (SELECT 1 FROM files WHERE files.entry_id = entries.id)
    AND NOT EXISTS (SELECT 1 FROM files WHERE files.former_entry_id = entries.id);

-- name: DeleteFilesOfEntriesInLibrary :exec
-- DeleteFilesOfEntriesInLibrary forgets the files that entries have in a library of Calibre.
DELETE FROM files WHERE library_id = @library_id AND entry_id = ANY(@ids::uuid[]);

-- name: SetLibraryStateForReading :exec
-- SetLibraryStateForReading records that a reading started or failed; CompleteLibraryReading records its success.
UPDATE libraries SET state = @state WHERE id = @id;

-- name: CompleteLibraryReading :execrows
-- CompleteLibraryReading records a complete reading, after which the library is ready, and returns how many rows
-- changed: 0 when the library was disconnected meanwhile.
UPDATE libraries SET state = 'ready', last_read_at = @last_read_at::timestamptz, fingerprint = @fingerprint,
    skipped_files = @skipped_files
WHERE id = @id;

-- name: ListFilesForReading :many
-- ListFilesForReading returns the files of a library, missing ones included, to compare them with the folder.
SELECT id, path, size, modified_at, identity, kind, facts_state, facts_version, missing_since, entry_id,
    left_out, former_entry_id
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

-- name: DeleteFilesForReading :exec
-- DeleteFilesForReading forgets files of a library that are gone and whose names other files have taken.
DELETE FROM files WHERE library_id = @library_id AND id = ANY(@ids::uuid[]);

-- name: DeletePlacementsForReading :exec
-- DeletePlacementsForReading forgets what was decided about files that DeleteFilesForReading forgets.
DELETE FROM placements WHERE library_id = @library_id AND path = ANY(@paths::text[]);

-- name: ReleasePathsOfFiles :exec
-- ReleasePathsOfFiles takes the paths from files of a library that are about to get new ones with MoveFilesForReading,
-- as they can take them from each other and a path is unique at every moment. No reading finds a file at the path that
-- they have meanwhile.
UPDATE files SET path = '_moving/' || id WHERE library_id = @library_id AND id = ANY(@ids::uuid[]);

-- name: MoveFilesForReading :exec
-- MoveFilesForReading stores where files of a library are now that were renamed or moved. They keep their entries and,
-- but for those that are said to wait, their facts.
UPDATE files
SET path = moves.path, size = moves.size, modified_at = moves.modified_at, kind = moves.kind, missing_since = NULL,
    facts_state = CASE WHEN moves.waits THEN 'waiting' ELSE facts_state END
FROM (
    SELECT unnest(@ids::uuid[]) AS id, unnest(@paths::text[]) AS path, unnest(@sizes::bigint[]) AS size,
        unnest(@modified::timestamptz[]) AS modified_at, unnest(@kinds::text[]) AS kind,
        unnest(@waits::boolean[]) AS waits
) AS moves
WHERE files.library_id = @library_id::uuid AND files.id = moves.id;

-- name: ReleasePathsOfPlacements :exec
-- ReleasePathsOfPlacements does for decisions what ReleasePathsOfFiles does for files.
UPDATE placements SET path = '_moving/' || path WHERE library_id = @library_id AND path = ANY(@paths::text[]);

-- name: MovePlacementsForReading :exec
-- MovePlacementsForReading makes decisions about folders and files of a library, whose paths were released, decisions
-- about the paths that these have now.
UPDATE placements SET path = moves.new_path
FROM (SELECT unnest(@old_paths::text[]) AS old_path, unnest(@new_paths::text[]) AS new_path) AS moves
WHERE placements.library_id = @library_id AND placements.path = '_moving/' || moves.old_path;

-- name: ListEntriesForReading :many
-- ListEntriesForReading returns the entries that files of a library have or can go back to, with the number of their
-- files in all libraries, missing ones included. own says that there is more to one than its files tell: corrections, a
-- paper copy, or that it was made by hand or is a book of Calibre. Those two need no file, as in DeleteEmptyEntries.
SELECT id, kind, place_title, place_person,
    (num_nonnulls(own_kind, own_title, own_person, own_description, calibre_library_id) > 0 OR paper OR by_hand
    )::boolean AS own,
    (by_hand OR calibre_library_id IS NOT NULL)::boolean AS needs_no_file,
    (SELECT count(*) FROM files WHERE files.entry_id = entries.id) AS files
FROM entries
WHERE id IN (
    SELECT files.entry_id FROM files WHERE files.library_id = @library_id
    UNION
    SELECT files.former_entry_id FROM files WHERE files.library_id = @library_id
);

-- name: RenameEntryForReading :exec
-- RenameEntryForReading gives an entry whose folder was renamed, or whose place others may no longer know, the kind and,
-- as those of its place, the names that the layout has for the new one, which is in the given library. The caller judged
-- that the entry has the new place, and names it with NameEntriesForReading.
UPDATE entries
SET kind = @kind, place_title = @place_title, place_person = @place_person, place_library_id = @place_library_id::uuid
WHERE id = @id AND NOT by_hand AND calibre_library_id IS NULL;

-- name: SetEntryOfFilesForReading :exec
-- SetEntryOfFilesForReading makes files of a library part of an entry. The caller has locked the row of the library, so
-- that it is not disconnected meanwhile, which would leave the entry without files.
UPDATE files SET entry_id = @entry_id::uuid WHERE library_id = @library_id AND id = ANY(@ids::uuid[]);

-- name: RememberEntryOfFiles :exec
-- RememberEntryOfFiles keeps for files of a library which entry they have, before a first decision about them. The caller
-- has locked the row of the library.
UPDATE files SET former_entry_id = entry_id WHERE library_id = @library_id AND id = ANY(@ids::uuid[]);

-- name: ReturnFilesToEntry :exec
-- ReturnFilesToEntry puts files of a library back into the entry that is kept for them, which is then forgotten. The
-- caller has locked the row of the library.
UPDATE files SET entry_id = former_entry_id, left_out = false, former_entry_id = NULL
WHERE library_id = @library_id AND id = ANY(@ids::uuid[]) AND former_entry_id IS NOT NULL;

-- name: UnfileFiles :exec
-- UnfileFiles takes files of a library out of their entries, and takes back that they are left out. The caller has locked
-- the row of the library, and files them anew in the same transaction.
UPDATE files SET entry_id = NULL, left_out = false WHERE library_id = @library_id AND id = ANY(@ids::uuid[]);

-- name: LeaveOutFiles :exec
-- LeaveOutFiles marks files of a library that have no entry as left out by the user.
UPDATE files SET left_out = true WHERE library_id = @library_id AND id = ANY(@ids::uuid[]);

-- name: ListUnfiledFiles :many
-- ListUnfiledFiles returns the files that are there and have no entry, of the libraries that the given user decides
-- about: their own, and for an administrator the shared ones.
SELECT files.library_id, libraries.name AS library_name, (libraries.owner_id IS NULL)::boolean AS shared, files.path,
    files.kind
FROM files JOIN libraries ON libraries.id = files.library_id
WHERE files.entry_id IS NULL AND NOT files.left_out AND files.missing_since IS NULL
    AND (libraries.owner_id = @user_id::uuid OR (libraries.owner_id IS NULL AND @is_admin::boolean));

-- name: CountLibrariesToSort :one
-- CountLibrariesToSort counts the folders that the given user decides about: their own, and for an administrator the
-- shared ones. Nobody sorts a library of Calibre.
SELECT count(*) FROM libraries
WHERE kind = 'folder' AND (owner_id = @user_id::uuid OR (owner_id IS NULL AND @is_admin::boolean));

-- name: ListFilesToReadFacts :many
-- ListFilesToReadFacts returns the files of a library that are there and whose facts wait to be read or were read by a
-- reader older than the given version.
SELECT id, path FROM files
WHERE library_id = @library_id AND missing_since IS NULL AND (facts_state = 'waiting' OR facts_version < @version)
ORDER BY path;

-- name: SetFactsOfFilesForReading :many
-- SetFactsOfFilesForReading stores what files of a library say about themselves, which is nothing when they are
-- unreadable or of a kind without a reader, and the version of the reader. It returns the entry of each and the one that
-- is kept for it, which can have other names now.
UPDATE files
SET title = @title, person = @person, tuning = @tuning, description = @description, facts_state = @facts_state,
    facts_version = @version
WHERE library_id = @library_id AND id = ANY(@ids::uuid[])
RETURNING entry_id, former_entry_id;

-- name: CreateEntry :exec
-- CreateEntry stores an entry of the given owner, without one a shared entry. The caller takes the owner from the
-- library that is read, or from the session for a book that is added by hand.
INSERT INTO entries (
    id, owner_id, kind, title, person, description, guessed, place_title, place_person, place_library_id, paper,
    by_hand, calibre_library_id, calibre_uuid
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14);

-- name: GetEntry :one
-- GetEntry returns an entry of the given user or a shared one; no row for one of another user or that is set aside.
SELECT id, owner_id, kind, title, person, description, guessed, own_kind, own_title, own_person, own_description, paper,
    by_hand, calibre_library_id
FROM entries
WHERE entries.id = @id AND (owner_id = @user_id::uuid OR owner_id IS NULL)
    AND entries.id NOT IN (SELECT entries_set_aside.id FROM entries_set_aside);

-- name: LockEntry :one
-- LockEntry is GetEntry for a change: it locks the row until the transaction ends. After waiting for the lock it does
-- not see that the entry was set aside meanwhile, but a statement after it does.
SELECT id, owner_id, kind, title, person, description, guessed, own_kind, own_title, own_person, own_description, paper,
    by_hand, calibre_library_id
FROM entries
WHERE entries.id = @id AND (owner_id = @user_id::uuid OR owner_id IS NULL)
    AND entries.id NOT IN (SELECT entries_set_aside.id FROM entries_set_aside)
FOR UPDATE;

-- name: LockEntryToJoin :one
-- LockEntryToJoin returns the ID of an entry that files of a library with the given owner, none for a shared one, can be
-- joined to, and locks its row until the transaction ends; no row unless it has the same owner, is shown as a book or
-- course and is not set aside.
SELECT id FROM entries
WHERE entries.id = @id AND owner_id IS NOT DISTINCT FROM sqlc.narg(owner_id)::uuid
    AND coalesce(own_kind, kind) IN ('book', 'course')
    AND entries.id NOT IN (SELECT entries_set_aside.id FROM entries_set_aside)
FOR UPDATE;

-- name: CountFilesOfEntry :one
-- CountFilesOfEntry counts the files of an entry, and those of them that are there. The caller has judged who asks.
SELECT count(*) AS files, count(*) FILTER (WHERE missing_since IS NULL) AS present FROM files
WHERE entry_id = @entry_id::uuid;

-- name: ListFilesOfEntry :many
-- ListFilesOfEntry returns the files of an entry of the given user or of a shared one, missing ones included, with
-- their libraries, in no order; no row for an entry of another user.
SELECT files.id, files.library_id, libraries.name AS library_name, libraries.kind AS library_kind,
    files.path, files.kind, files.size, files.title,
    files.tuning, files.missing_since
FROM files
    JOIN entries ON entries.id = files.entry_id
    JOIN libraries ON libraries.id = files.library_id
WHERE entries.id = @id AND (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL);

-- name: ListFilesOfEntries :many
-- ListFilesOfEntries returns the files of those of the given entries that are of the given user or shared, missing ones
-- included, in no order.
SELECT entries.id AS entry_id, files.library_id, files.path, files.tuning, files.missing_since
FROM files JOIN entries ON entries.id = files.entry_id
WHERE entries.id = ANY(@ids::uuid[]) AND (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL);

-- name: ListOtherFilesBelow :many
-- ListOtherFilesBelow returns the files, missing ones included, that lie below one of the given folders, each of the
-- library at the same place in the other list, and belong to another entry than the given one. It looks only at
-- libraries of the given user and shared ones.
SELECT files.library_id, files.path
FROM files JOIN libraries ON libraries.id = files.library_id
WHERE files.entry_id <> @entry_id::uuid
    AND (libraries.owner_id = @user_id::uuid OR libraries.owner_id IS NULL)
    AND EXISTS (
        SELECT 1 FROM (SELECT unnest(@library_ids::uuid[]) AS library_id, unnest(@folders::text[]) AS folder) AS below
        WHERE below.library_id = files.library_id AND starts_with(files.path, below.folder || '/')
    );

-- name: ListSingleFiles :many
-- ListSingleFiles returns, for those of the given entries of which exactly one file is there, that file. It looks only at
-- entries of the given user and shared ones.
SELECT entries.id AS entry_id, min(files.id::text)::uuid AS file_id, min(files.path)::text AS path,
    min(files.kind)::text AS kind
FROM entries JOIN files ON files.entry_id = entries.id AND files.missing_since IS NULL
WHERE entries.id = ANY(@ids::uuid[]) AND (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL)
GROUP BY entries.id
HAVING count(*) = 1;

-- name: ListMissingEntries :many
-- ListMissingEntries returns those of the given entries that have files of which none is there, but no book that its user
-- added by hand or owns on paper, as that one is there. It looks only at entries of the given user and shared ones.
SELECT entries.id
FROM entries JOIN files ON files.entry_id = entries.id
WHERE entries.id = ANY(@ids::uuid[]) AND (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL)
    AND NOT entries.by_hand AND NOT (entries.paper AND coalesce(entries.own_kind, entries.kind) = 'book')
GROUP BY entries.id
HAVING bool_and(files.missing_since IS NOT NULL);

-- name: GetFile :one
-- GetFile returns where a file of a library of the given user or of a shared one lies, with an entry or without; no row
-- for a file of another user.
SELECT libraries.path AS library_path, files.path, files.identity
FROM files JOIN libraries ON libraries.id = files.library_id
WHERE files.id = @id AND (libraries.owner_id = @user_id::uuid OR libraries.owner_id IS NULL);

-- name: ListEntriesToName :many
-- ListEntriesToName returns those of the given entries whose names come from their files and their place. The caller took
-- the IDs from files of a library that it changes.
SELECT id, kind, place_title, place_person, place_library_id FROM entries
WHERE id = ANY(@ids::uuid[]) AND NOT by_hand AND calibre_library_id IS NULL;

-- name: ListBooksToCompare :many
-- ListBooksToCompare returns the entries of an owner, without one the shared ones, that are shown as a book with a title
-- and an author, by the names that are shown. It leaves out books that were added by hand and entries that are set aside.
-- is_plain says that nobody corrected or decided anything about the entry itself, and that it is not of Calibre. What a
-- reading joined to it does not count.
SELECT id, calibre_library_id, coalesce(own_title, title)::text AS title, coalesce(own_person, person)::text AS person,
    (num_nonnulls(own_kind, own_title, own_person, own_description, calibre_library_id) = 0 AND NOT paper
        AND NOT EXISTS (SELECT 1 FROM placements WHERE placements.entry_id = entries.id AND NOT automatic)
    )::boolean AS is_plain
FROM entries
WHERE owner_id IS NOT DISTINCT FROM sqlc.narg(owner_id)::uuid AND coalesce(own_kind, kind) = 'book' AND NOT by_hand
    AND coalesce(own_title, title) <> '' AND coalesce(own_person, person) <> ''
    AND entries.id NOT IN (SELECT entries_set_aside.id FROM entries_set_aside)
ORDER BY id;

-- name: ListAutomaticJoins :many
-- ListAutomaticJoins returns what readings joined in the libraries of an owner, without one in the shared ones, with the
-- entry that it was joined to. own says that this has corrections or a paper copy.
SELECT placements.library_id, placements.path, entries.id AS entry_id, entries.calibre_library_id,
    (num_nonnulls(own_kind, own_title, own_person, own_description) > 0 OR paper)::boolean AS own
FROM placements JOIN libraries ON libraries.id = placements.library_id
    JOIN entries ON entries.id = placements.entry_id
WHERE placements.automatic AND libraries.owner_id IS NOT DISTINCT FROM sqlc.narg(owner_id)::uuid
ORDER BY placements.library_id, placements.path;

-- name: ListSharedEntriesPlacedIn :many
-- ListSharedEntriesPlacedIn returns the entries that every user sees and whose place is in a library.
SELECT id FROM entries WHERE place_library_id = @library_id::uuid AND owner_id IS NULL;

-- name: ListFilesToName :many
-- ListFilesToName returns what can name the given entries: their files of all libraries, or for one that is set aside
-- those that can go back to it. They are in the order of library and path. The same files tell which books can be joined
-- and where the cover of a book is.
SELECT files.id, entries.id AS entry_id, false AS set_aside,
    files.library_id, files.path, files.kind, files.title, files.person, files.missing_since, files.facts_state,
    libraries.kind AS library_kind
FROM entries JOIN files ON files.entry_id = entries.id JOIN libraries ON libraries.id = files.library_id
WHERE entries.id = ANY(@ids::uuid[])
UNION ALL
SELECT files.id, entries.id, true, files.library_id, files.path, files.kind, files.title, files.person,
    files.missing_since, files.facts_state, libraries.kind
FROM entries JOIN files ON files.former_entry_id = entries.id JOIN libraries ON libraries.id = files.library_id
WHERE entries.id = ANY(@ids::uuid[]) AND NOT EXISTS (SELECT 1 FROM files AS own WHERE own.entry_id = entries.id)
ORDER BY library_id, path;

-- name: NameEntriesForReading :exec
-- NameEntriesForReading stores what was read of entries, each with the description of the file at the same place in
-- describing, if there is one with that ID. The corrections stay, and an entry that has all of it already is not written.
UPDATE entries
SET title = names.title, person = names.person, guessed = names.guessed, description = names.description
FROM (
    SELECT said.id, said.title, said.person, said.guessed, coalesce(files.description, '') AS description
    FROM (
        SELECT unnest(@ids::uuid[]) AS id, unnest(@titles::text[]) AS title, unnest(@persons::text[]) AS person,
            unnest(@guessed::boolean[]) AS guessed, unnest(@describing::uuid[]) AS file_id
    ) AS said LEFT JOIN files ON files.id = said.file_id
) AS names
WHERE entries.id = names.id AND (entries.title, entries.person, entries.guessed, entries.description)
    IS DISTINCT FROM (names.title, names.person, names.guessed, names.description);

-- name: RefileSingleEntry :execrows
-- RefileSingleEntry gives the entry that a file of a library is the kind and the names of its place, and returns 1; the
-- caller names it with NameEntriesForReading. It returns 0 for an entry that has another file, too, was made by hand or is
-- a book of Calibre.
-- The caller has locked the row of the library.
UPDATE entries
SET kind = @kind, place_title = @place_title, place_person = @place_person, place_library_id = files.library_id
FROM files
WHERE files.id = @file_id AND files.library_id = @library_id AND entries.id = files.entry_id AND NOT entries.by_hand
    AND entries.calibre_library_id IS NULL
    AND NOT EXISTS (SELECT 1 FROM files AS others WHERE others.entry_id = entries.id AND others.id <> files.id);

-- name: SetKindOfPlacedEntry :exec
-- SetKindOfPlacedEntry says which of the two a book or course is that a user made of a folder, in place of what they
-- said before. The caller took the ID from the decision.
UPDATE entries SET kind = @kind, own_kind = NULL WHERE id = @id;

-- name: LockEntries :exec
-- LockEntries locks the rows of entries until the transaction ends, so that a statement after it sees every file that
-- another transaction gave them.
SELECT 1 FROM entries WHERE id = ANY(@ids::uuid[]) ORDER BY id FOR UPDATE;

-- name: DeleteEntriesLeftEmpty :many
-- DeleteEntriesLeftEmpty deletes those of the given entries, corrections included, that a decision left without a file,
-- unless a file can go back to them. A book made by hand or known from Calibre needs none. It returns of each whether
-- the user had corrected something on it or noted a paper copy. The caller has locked their rows in a statement before.
DELETE FROM entries
WHERE id = ANY(@ids::uuid[]) AND NOT by_hand AND calibre_library_id IS NULL
    AND NOT EXISTS (SELECT 1 FROM files WHERE files.entry_id = entries.id)
    AND NOT EXISTS (SELECT 1 FROM files WHERE files.former_entry_id = entries.id)
RETURNING (num_nonnulls(own_kind, own_title, own_person, own_description) > 0 OR paper)::boolean AS corrected;

-- name: DeleteEmptyEntries :exec
-- DeleteEmptyEntries deletes the entries of an owner, without one the shared entries, that have no file, not even
-- a missing one, and to which none can go back, corrections included. A book made by hand or known from Calibre needs no
-- file.
DELETE FROM entries
WHERE owner_id IS NOT DISTINCT FROM sqlc.narg(owner_id)::uuid
    AND NOT by_hand AND calibre_library_id IS NULL
    AND NOT EXISTS (SELECT 1 FROM files WHERE files.entry_id = entries.id)
    AND NOT EXISTS (SELECT 1 FROM files WHERE files.former_entry_id = entries.id);

-- name: SetEntryCorrections :execrows
-- SetEntryCorrections replaces all corrections of an entry, NULL for none, and whether there is a paper copy. It changes
-- an entry of the given user, or a shared one for an administrator, and returns how many rows changed.
UPDATE entries
SET own_kind = sqlc.narg(own_kind), own_title = sqlc.narg(own_title), own_person = sqlc.narg(own_person),
    own_description = sqlc.narg(own_description), paper = @paper
WHERE id = @id AND (owner_id = @user_id::uuid OR (owner_id IS NULL AND @is_admin::boolean));

-- name: ChangeEntry :execrows
-- ChangeEntry changes the given fields of an entry in place, and leaves those that are NULL. It changes an entry of the
-- given user, or a shared one for an administrator, and returns how many rows changed. The caller judges what may be
-- changed: what was read from files is corrected with SetEntryCorrections instead.
UPDATE entries
SET title = coalesce(sqlc.narg(title), title), person = coalesce(sqlc.narg(person), person),
    description = coalesce(sqlc.narg(description), description), paper = coalesce(sqlc.narg(paper), paper)
WHERE id = @id AND (owner_id = @user_id::uuid OR (owner_id IS NULL AND @is_admin::boolean));

-- name: DeleteMissingFilesOfEntry :exec
-- DeleteMissingFilesOfEntry forgets the files of an entry that are gone, before the entry is deleted. The caller has
-- judged that it may go.
DELETE FROM files WHERE entry_id = @entry_id::uuid AND missing_since IS NOT NULL;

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
INSERT INTO placements (library_id, path, choice, entry_id, automatic)
SELECT libraries.id, @path::text, @choice::text, sqlc.narg(entry_id)::uuid, @automatic::boolean
FROM libraries
WHERE libraries.id = @library_id
    AND (libraries.owner_id = @user_id::uuid OR (libraries.owner_id IS NULL AND @is_admin::boolean))
    AND (sqlc.narg(entry_id)::uuid IS NULL OR EXISTS (
        SELECT 1 FROM entries
        WHERE entries.id = sqlc.narg(entry_id)::uuid AND entries.owner_id IS NOT DISTINCT FROM libraries.owner_id
    ))
ON CONFLICT (library_id, path) DO UPDATE
SET choice = EXCLUDED.choice, entry_id = EXCLUDED.entry_id, automatic = EXCLUDED.automatic;

-- name: ListPlacementsForReading :many
-- ListPlacementsForReading returns what was decided about the folders and files of a library, by path.
SELECT path, choice, entry_id, automatic FROM placements WHERE library_id = $1 ORDER BY path;

-- name: ListPlacements :many
-- ListPlacements returns the decisions about the libraries that the given user decides about, their own and for an
-- administrator the shared ones, in no order, with the entry that a decision names as it is shown. made_kind is what a
-- new one was made as. Any other than that about a file is about a folder.
SELECT placements.library_id, libraries.name AS library_name, (libraries.owner_id IS NULL)::boolean AS shared,
    placements.path, placements.choice, placements.entry_id, placements.automatic,
    EXISTS (
        SELECT 1 FROM files WHERE files.library_id = placements.library_id AND files.path = placements.path
    ) AS is_file,
    coalesce(entries.kind, '')::text AS made_kind,
    coalesce(entries.own_kind, entries.kind, '')::text AS kind,
    coalesce(entries.own_title, entries.title, '')::text AS title
FROM placements JOIN libraries ON libraries.id = placements.library_id
    LEFT JOIN entries ON entries.id = placements.entry_id
WHERE libraries.owner_id = @user_id::uuid OR (libraries.owner_id IS NULL AND @is_admin::boolean);

-- name: ListPlacementsAroundEntry :many
-- ListPlacementsAroundEntry returns what was decided in the libraries that have files of an entry of the given user or of
-- a shared one; no row for an entry of another user.
SELECT library_id, path, choice, automatic FROM placements
WHERE library_id IN (
    SELECT files.library_id FROM files JOIN entries ON entries.id = files.entry_id
    WHERE entries.id = @entry_id AND (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL)
);

-- name: DeletePlacement :execrows
-- DeletePlacement takes back the decision about a folder or a file of a library of the given user, or of a shared one
-- for an administrator, and returns how many rows were deleted.
DELETE FROM placements
USING libraries
WHERE placements.library_id = @library_id AND placements.path = @path AND libraries.id = placements.library_id
    AND (libraries.owner_id = @user_id::uuid OR (libraries.owner_id IS NULL AND @is_admin::boolean));

-- name: HasLibraries :one
-- HasLibraries tells whether there is a library that the given user may see.
SELECT EXISTS (SELECT 1 FROM libraries WHERE owner_id = @user_id::uuid OR owner_id IS NULL);

-- name: ListUnreachableLibraries :many
-- ListUnreachableLibraries returns the libraries that the given user may see and that could not be reached at the last
-- reading, by name.
SELECT id, name, last_read_at FROM libraries
WHERE state = 'unreachable' AND (owner_id = @user_id::uuid OR owner_id IS NULL)
ORDER BY lower(name), id;

-- name: SplitSearchText :many
-- SplitSearchText returns the different words of what a user typed, in their order. It splits and writes them as the
-- search columns of entries, files and songs do, so that they can be compared.
SELECT lexeme::text FROM unnest(to_tsvector('simple', translate(normalize(@query::text, NFC), '/\._-<>', '       ')))
ORDER BY positions[1]
LIMIT @max_words;

-- name: ListUnmatchedSearchWords :many
-- ListUnmatchedSearchWords returns those of the given words, each quoted as a tsquery has it, with which no word begins
-- in an entry or a file that the given user may see, or in a song of theirs. A missing file is seen only with its entry,
-- and one that the user left out not at all, like a song that they deleted.
SELECT word::text FROM unnest(@words::text[]) AS word
WHERE NOT EXISTS (
        SELECT 1 FROM entries
        WHERE entries.search @@ (word || ':*')::tsquery
            AND (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL)
            AND entries.id NOT IN (SELECT entries_set_aside.id FROM entries_set_aside)
    )
    AND NOT EXISTS (
        SELECT 1 FROM files JOIN libraries ON libraries.id = files.library_id
        WHERE files.search @@ (word || ':*')::tsquery
            AND (libraries.owner_id = @user_id::uuid OR libraries.owner_id IS NULL)
            AND (files.entry_id IS NOT NULL OR (files.missing_since IS NULL AND NOT files.left_out))
    )
    AND NOT EXISTS (
        SELECT 1 FROM songs
        WHERE songs.search @@ (word || ':*')::tsquery AND songs.user_id = @user_id::uuid AND NOT songs.deleted
    );

-- name: ListSearchVocabulary :many
-- ListSearchVocabulary returns the words of the titles, persons and names of files that the given user may see, and those
-- of their own songs, to compare a word with them that matches nothing.
SELECT words.lexeme::text FROM entries, unnest(entries.search) AS words
WHERE 'A' = ANY(words.weights) AND (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL)
    AND entries.id NOT IN (SELECT entries_set_aside.id FROM entries_set_aside)
UNION
SELECT words.lexeme::text FROM files JOIN libraries ON libraries.id = files.library_id, unnest(files.search) AS words
WHERE (libraries.owner_id = @user_id::uuid OR libraries.owner_id IS NULL)
    AND (files.entry_id IS NOT NULL OR (files.missing_since IS NULL AND NOT files.left_out))
UNION
SELECT words.lexeme::text FROM songs, unnest(songs.search) AS words
WHERE songs.user_id = @user_id::uuid AND NOT songs.deleted;

-- name: BrowseEntries :many
-- BrowseEntries returns the entries that the given user may see, by title, after a position in that order; an empty
-- title and a zero ID are before the first. With only_ids it returns those of these entries.
SELECT id, kind::text AS kind, title::text AS title, person::text AS person, guessed::boolean AS guessed,
    (owner_id IS NULL)::boolean AS shared, lower(title)::text AS sort_title
FROM (
    SELECT entries.id, entries.owner_id, coalesce(own_kind, entries.kind) AS kind,
        coalesce(own_title, entries.title) AS title, coalesce(own_person, entries.person) AS person,
        entries.guessed AND (own_title IS NULL OR (own_person IS NULL AND entries.person <> '')) AS guessed
    FROM entries
) AS shown
WHERE (owner_id = @user_id::uuid OR owner_id IS NULL)
    AND shown.id NOT IN (SELECT entries_set_aside.id FROM entries_set_aside)
    AND (sqlc.narg(only_kind)::text IS NULL OR kind = sqlc.narg(only_kind)::text)
    AND (sqlc.narg(only_shared)::boolean IS NULL OR (owner_id IS NULL) = sqlc.narg(only_shared)::boolean)
    AND (sqlc.narg(only_ids)::uuid[] IS NULL OR id = ANY(sqlc.narg(only_ids)::uuid[]))
    AND (lower(title), id) > (@after_title::text, @after_id::uuid)
ORDER BY lower(title), id
LIMIT @page_size;

-- name: SearchLibrary :many
-- SearchLibrary returns the entries, and the files without an entry that are not left out, that the given user may see
-- and that have every searched word, itself or in one of their files; a word matches what begins with it. words are the
-- words, quoted as a tsquery has them, and numbers says which of them stand for the same searched word, of which there
-- are word_count. With only_shared it returns entries alone.
--
-- place is the last place that is needed to find all words: 1 the title and person, 2 the files, 3 the description.
-- The results are ordered by it, then those that have the words as a whole there, then by title. They begin after a
-- position in that order; a zero one is before the first. The file is the one with the most of the words, for place 2.
WITH words AS MATERIALIZED (
    SELECT unnest(@numbers::integer[]) AS number, unnest(@words::text[]) AS word
), hits AS MATERIALIZED (
    SELECT words.number, 1 AS place, entries.search @@ (words.word || ':A')::tsquery AS whole,
        entries.id AS entry_id, NULL::uuid AS file_id
    FROM words JOIN entries ON entries.search @@ (words.word || ':*A')::tsquery
    WHERE (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL)
        AND entries.id NOT IN (SELECT entries_set_aside.id FROM entries_set_aside)
    UNION ALL
    SELECT words.number, 2, files.search @@ words.word::tsquery, files.entry_id, files.id
    FROM words JOIN files ON files.search @@ (words.word || ':*')::tsquery
        JOIN libraries ON libraries.id = files.library_id
    WHERE (libraries.owner_id = @user_id::uuid OR libraries.owner_id IS NULL)
        AND (files.entry_id IS NOT NULL OR (files.missing_since IS NULL AND NOT files.left_out))
    UNION ALL
    SELECT words.number, 3, entries.search @@ (words.word || ':C')::tsquery, entries.id, NULL
    FROM words JOIN entries ON entries.search @@ (words.word || ':*C')::tsquery
    WHERE (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL)
        AND entries.id NOT IN (SELECT entries_set_aside.id FROM entries_set_aside)
), found AS (
    -- The first place of each word, and the first that has it as a whole.
    SELECT entry_id, CASE WHEN entry_id IS NULL THEN file_id END AS file_id, min(place) AS place,
        coalesce(min(place) FILTER (WHERE whole), 4) AS whole_place
    FROM hits
    GROUP BY 1, 2, number
), matches AS (
    SELECT entry_id, file_id, max(place) AS place, max(whole_place) > max(place) AS partial
    FROM found
    GROUP BY 1, 2
    HAVING count(*) = @word_count::bigint
), results AS (
    SELECT matches.*, coalesce(own_kind, kind) AS kind, coalesce(own_title, title) AS title,
        coalesce(own_person, person) AS person,
        guessed AND (own_title IS NULL OR (own_person IS NULL AND person <> '')) AS guessed, owner_id IS NULL AS shared
    FROM matches JOIN entries ON entries.id = matches.entry_id
    WHERE owner_id = @user_id::uuid OR owner_id IS NULL
    UNION ALL
    -- A file without a title of its own shows its name, without the ending unless nothing would be left.
    SELECT matches.*, CASE files.kind WHEN 'ebook' THEN 'book' ELSE files.kind END,
        CASE files.title WHEN '' THEN regexp_replace(regexp_replace(files.path, '^.*/', ''), '(.)\.[^.]*$', '\1')
            ELSE files.title END,
        files.person, files.title = '', libraries.owner_id IS NULL
    FROM matches JOIN files ON files.id = matches.file_id JOIN libraries ON libraries.id = files.library_id
), page AS (
    SELECT *, coalesce(entry_id, file_id) AS id, lower(title) AS sort_title
    FROM results
    WHERE (sqlc.narg(only_kind)::text IS NULL OR kind = sqlc.narg(only_kind)::text)
        AND (sqlc.narg(only_shared)::boolean IS NULL
            OR (entry_id IS NOT NULL AND shared = sqlc.narg(only_shared)::boolean))
        AND (place, partial, lower(title), coalesce(entry_id, file_id))
            > (@after_place::integer, @after_partial::boolean, @after_title::text, @after_id::uuid)
    ORDER BY place, partial, lower(title), coalesce(entry_id, file_id)
    LIMIT @page_size
)
SELECT page.id::uuid AS id, (page.entry_id IS NULL)::boolean AS loose, page.place::integer AS place,
    page.partial::boolean AS partial, page.kind::text AS kind, page.title::text AS title, page.person::text AS person,
    page.guessed::boolean AS guessed, page.shared::boolean AS shared, page.sort_title::text AS sort_title,
    matching.id AS file_id, matching.path AS file_path, matching.kind AS file_kind
FROM page LEFT JOIN files AS matching ON matching.id = CASE page.place WHEN 2 THEN coalesce(page.file_id, (
    SELECT files.id FROM hits JOIN files ON files.id = hits.file_id
    WHERE hits.entry_id = page.entry_id
    GROUP BY files.id
    ORDER BY count(DISTINCT hits.number) DESC, count(DISTINCT hits.number) FILTER (WHERE hits.whole) DESC,
        files.missing_since IS NOT NULL, files.path, files.id
    LIMIT 1
)) END
ORDER BY page.place, page.partial, page.sort_title, page.id;

-- name: ListLibrariesToExport :many
-- ListLibrariesToExport returns the libraries of the given user, no shared one, in the order in which they were connected.
SELECT id, name, kind, created_at, last_read_at, accepts_files FROM libraries WHERE owner_id = @user_id::uuid ORDER BY id;

-- name: ListEntriesToExport :many
-- ListEntriesToExport returns the entries of the given user, no shared one, those that are set aside included, in the
-- order in which they were made.
SELECT id, kind, title, person, description, own_kind, own_title, own_person, own_description, paper, by_hand
FROM entries
WHERE owner_id = @user_id::uuid
ORDER BY id;

-- name: ListFilesToExport :many
-- ListFilesToExport returns the files of the libraries of the given user, of no shared one, missing ones included, by
-- library as ListLibrariesToExport has them and then by path, in the order of its bytes whatever the database sorts by.
SELECT files.library_id, files.path, files.size, files.missing_since, files.entry_id, files.former_entry_id,
    files.left_out
FROM files JOIN libraries ON libraries.id = files.library_id
WHERE libraries.owner_id = @user_id::uuid
ORDER BY files.library_id, files.path COLLATE "C";
