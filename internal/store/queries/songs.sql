-- name: ListSongsToFollow :many
-- ListSongsToFollow returns the songs of the given user, deleted ones included, in the order in which they were made, to
-- compare them with the places of the files.
SELECT id, title, artist, place_title, place_artist, corrected, deleted,
    EXISTS (SELECT 1 FROM song_links WHERE song_links.song_id = songs.id) AS has_links
FROM songs
WHERE user_id = @user_id::uuid
ORDER BY id;

-- name: ListSongEntriesToFollow :many
-- ListSongEntriesToFollow returns the attachments of the songs that ListSongsToFollow has, detached ones included. The
-- user may not see all of the entries any more, so they are for the comparison and not for an answer.
SELECT song_entries.*
FROM song_entries JOIN songs ON songs.id = song_entries.song_id
WHERE songs.user_id = @user_id::uuid
ORDER BY song_entries.song_id, song_entries.entry_id;

-- name: ListFilesOfSongs :many
-- ListFilesOfSongs returns the files below the folder Songs, however that is written, of the libraries of the given user
-- and the shared ones, whose entry is shown as a tab, track, video or document. Missing ones are included. They are in
-- the order of the bytes of their paths, whatever the database sorts by.
SELECT entries.id AS entry_id, files.path
FROM files JOIN libraries ON libraries.id = files.library_id
    JOIN entries ON entries.id = files.entry_id
WHERE (libraries.owner_id = @user_id::uuid OR libraries.owner_id IS NULL)
    AND files.path ILIKE 'songs/%'
    AND coalesce(entries.own_kind, entries.kind) IN ('tab', 'track', 'video', 'document')
ORDER BY files.path COLLATE "C", files.library_id;

-- name: LockSongs :exec
-- LockSongs is taken by each transaction that changes the songs of a user or what belongs to them, before it reads what
-- it decides by, so that the changes of one user run one after another. No row is locked: whoever only refers to the
-- user, or reads the songs, does not wait.
SELECT pg_advisory_xact_lock(hashtextextended('songs.' || (@user_id::uuid)::text, 0));

-- name: ListNameKeys :many
-- ListNameKeys returns of each given name what songs.name_key makes of it, by which two names are the same.
SELECT name::text AS name, lower(normalize(name, NFC))::text AS key FROM unnest(@names::text[]) AS name;

-- name: NameSongToFollow :exec
-- NameSongToFollow stores the names that a song of the given user has from its place, and the place.
UPDATE songs
SET title = @title, artist = @artist, place_title = @place_title, place_artist = @place_artist
WHERE id = @id AND user_id = @user_id::uuid;

-- name: CreateSongsToFollow :exec
-- CreateSongsToFollow stores new songs of the given user that show the names of their places.
INSERT INTO songs (id, created_at, user_id, title, artist, place_title, place_artist)
SELECT made.id, @created_at::timestamptz, @user_id::uuid, made.title, made.artist, made.title, made.artist
FROM (
    SELECT unnest(@ids::uuid[]) AS id, unnest(@titles::text[]) AS title, unnest(@artists::text[]) AS artist
) AS made;

-- name: DeleteSongEntriesToFollow :exec
-- DeleteSongEntriesToFollow takes entries off songs of the given user: the first entry off the first song, and so on.
DELETE FROM song_entries
USING songs, (SELECT unnest(@song_ids::uuid[]) AS song_id, unnest(@entry_ids::uuid[]) AS entry_id) AS removed
WHERE song_entries.song_id = removed.song_id AND song_entries.entry_id = removed.entry_id
    AND songs.id = song_entries.song_id AND songs.user_id = @user_id::uuid;

-- name: CreateSongEntriesToFollow :exec
-- CreateSongEntriesToFollow attaches entries to songs of the given user, as brought by the places of their files: the
-- first entry to the first song, and so on. It waits for others that are deleting one of the entries, as a reading may,
-- and leaves out those that are gone then.
INSERT INTO song_entries (song_id, entry_id, automatic, note)
SELECT added.song_id, added.entry_id, true, added.note
FROM (
    SELECT unnest(@song_ids::uuid[]) AS song_id, unnest(@entry_ids::uuid[]) AS entry_id, unnest(@notes::text[]) AS note
) AS added
    JOIN songs ON songs.id = added.song_id AND songs.user_id = @user_id::uuid
    JOIN (
        SELECT entries.id FROM entries WHERE entries.id = ANY(@entry_ids::uuid[]) ORDER BY entries.id FOR KEY SHARE
    ) AS still_there ON still_there.id = added.entry_id;

-- name: DeleteSongsToFollow :exec
-- DeleteSongsToFollow deletes songs of the given user for good, with what is attached to them.
DELETE FROM songs WHERE user_id = @user_id::uuid AND id = ANY(@ids::uuid[]);
