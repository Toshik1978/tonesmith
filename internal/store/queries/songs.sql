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
-- ListFilesOfSongs returns, in no order, the files below the folder Songs, however that is written, and below each folder
-- that is sorted as songs or as one song, whose entry is shown as a tab, track, video or document. Missing ones are
-- included. With them, as the rows that have a choice and no entry, come all decisions, as the nearest one can take a
-- file out of the songs. Both are of the libraries of the given user and the shared ones, and of one moment: a reading
-- moves decisions together with their files, and between the two a song would seem to have lost its files.
WITH decisions AS MATERIALIZED (
    SELECT placements.library_id, placements.path, placements.choice
    FROM placements JOIN libraries ON libraries.id = placements.library_id
    WHERE libraries.owner_id = @user_id::uuid OR libraries.owner_id IS NULL
), folders AS MATERIALIZED (
    SELECT decisions.library_id, decisions.path || '/' AS beginning
    FROM decisions WHERE decisions.choice IN ('songs', 'song')
)
SELECT entries.id AS entry_id, files.library_id, files.path, files.title, files.person, ''::text AS choice
FROM files JOIN libraries ON libraries.id = files.library_id
    JOIN entries ON entries.id = files.entry_id
WHERE (libraries.owner_id = @user_id::uuid OR libraries.owner_id IS NULL)
    AND (files.path ILIKE 'songs/%' OR EXISTS (
        SELECT 1 FROM folders
        WHERE folders.library_id = files.library_id AND starts_with(files.path, folders.beginning)
    ))
    AND coalesce(entries.own_kind, entries.kind) IN ('tab', 'track', 'video', 'document')
UNION ALL
SELECT '00000000-0000-0000-0000-000000000000'::uuid, decisions.library_id, decisions.path, '', '', decisions.choice
FROM decisions;

-- name: LockSongs :exec
-- LockSongs is taken by each transaction that changes the songs of a user or what belongs to them, before it reads what
-- it decides by, so that the changes of one user run one after another. No row is locked: whoever only refers to the
-- user, or reads the songs, does not wait. OpenSong alone needs no lock.
--
-- The order of the locks, for whoever needs several: the row of the library (LockLibraryOfAnyOwner), then this one, then
-- rows of entries, then those of song_entries. A reading takes the first and the third, Follow the second and those after
-- it, and the adding of a file all of them. That one also names entries after it attached the file, which is out of this
-- order. Nothing is known to wait for it then, and a transaction that the database ends for a deadlock is repeated.
SELECT pg_advisory_xact_lock(hashtextextended('songs.' || (@user_id::uuid)::text, 0));

-- name: PlanForGivenLists :exec
-- PlanForGivenLists has the rest of the transaction planned for the lists that each statement is given. Without it the
-- database may keep, after some runs in a connection, one plan made for a list of ten, which takes seconds for thousands.
SELECT set_config('plan_cache_mode', 'force_custom_plan', true);

-- name: ListNameKeys :many
-- ListNameKeys returns of each given name what songs.name_key makes of it, by which two names are the same.
SELECT name::text AS name, lower(normalize(name, NFC))::text AS key FROM unnest(@names::text[]) AS name;

-- name: NameSongToFollow :exec
-- NameSongToFollow stores the names that a song of the given user shows, and its place.
UPDATE songs
SET title = @title, artist = @artist, place_title = @place_title, place_artist = @place_artist
WHERE id = @id AND user_id = @user_id::uuid;

-- name: CreateSongsToFollow :exec
-- CreateSongsToFollow stores new songs of the given user with their places: the first title for the first ID, and so on.
INSERT INTO songs (id, created_at, user_id, title, artist, place_title, place_artist)
SELECT made.id, @created_at::timestamptz, @user_id::uuid, made.title, made.artist, made.place_title, made.place_artist
FROM (
    SELECT unnest(@ids::uuid[]) AS id, unnest(@titles::text[]) AS title, unnest(@artists::text[]) AS artist,
        unnest(@place_titles::text[]) AS place_title, unnest(@place_artists::text[]) AS place_artist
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

-- name: FindSongs :many
-- FindSongs returns the songs of the given user, without deleted ones, by artist and title, those without an artist
-- last. With beginnings, a tsquery, it returns those that match it, and first those that match whole, the same words
-- as a whole; the others are partial. The songs begin after a position in that order; one with an empty list as the name
-- is before the first.
SELECT id, title, artist, name_key, partial::boolean AS partial
FROM (
    SELECT songs.*, coalesce(NOT search @@ sqlc.narg(whole)::text::tsquery, false) AS partial
    FROM songs
    WHERE user_id = @user_id::uuid AND NOT deleted
        AND (sqlc.narg(beginnings)::text IS NULL OR search @@ sqlc.narg(beginnings)::text::tsquery)
) AS found
WHERE (partial, artist = '', name_key) > (@after_partial::boolean, @after_no_artist::boolean, @after_name::text[])
ORDER BY partial, artist = '', name_key
LIMIT @page_size;

-- name: ListSongsOpenedLast :many
-- ListSongsOpenedLast returns the songs of the given user that were opened, without deleted ones, the last first.
SELECT id, title, artist
FROM songs
WHERE user_id = @user_id::uuid AND NOT deleted AND opened_at IS NOT NULL
ORDER BY opened_at DESC, id
LIMIT @max_songs;

-- name: OpenSong :one
-- OpenSong notes when a song of the given user was opened and returns it; no row for one of another user or a deleted
-- one. It needs no LockSongs: it changes one row, decides by nothing but that row, and nothing is decided by the time.
UPDATE songs SET opened_at = @opened_at::timestamptz
WHERE id = @id AND user_id = @user_id::uuid AND NOT deleted
RETURNING id, title, artist;

-- name: GetSong :one
-- GetSong returns the names of a song of the given user and those of its place, which are empty without one; no row for a
-- song of another user or a deleted one.
SELECT id, title, artist, place_title, place_artist FROM songs WHERE id = @id AND user_id = @user_id::uuid AND NOT deleted;

-- name: FindSongByName :one
-- FindSongByName returns the song of the given user that has this name by the rule of name_key, a deleted one included,
-- with the names of its place, which are empty without one. A song that the user did not name has two: the one that it
-- shows and that of its place, which it shows again once its tabs say no other. So no other song may take that one, and
-- Follow has no song show the place of another. by_place says that the name is that of the place.
SELECT id, title, artist, place_title, place_artist, deleted, (place_key = wanted)::boolean AS by_place
FROM (
    SELECT songs.*, ARRAY[lower(normalize(place_artist, NFC)), lower(normalize(place_title, NFC))] AS place_key,
        ARRAY[lower(normalize(@artist::text, NFC)), lower(normalize(@title::text, NFC))] AS wanted
    FROM songs WHERE user_id = @user_id::uuid
) AS named
WHERE name_key = wanted OR place_key = wanted AND NOT corrected;

-- name: CreateSong :exec
-- CreateSong stores a song that the given user made and named, without a place.
INSERT INTO songs (id, created_at, user_id, title, artist, corrected)
VALUES (@id, @created_at::timestamptz, @user_id::uuid, @title, @artist, true);

-- name: NameSong :exec
-- NameSong makes a song of the given user one that they named. A deleted one comes back. Its place stays.
UPDATE songs SET deleted = false, corrected = true, title = @title, artist = @artist
WHERE id = @id AND user_id = @user_id::uuid;

-- name: MarkSongDeleted :exec
-- MarkSongDeleted keeps a song of the given user, which has a place, as a deleted one.
UPDATE songs SET deleted = true WHERE id = @id AND user_id = @user_id::uuid;

-- name: MoveSongEntries :exec
-- MoveSongEntries gives the attachments of a song of the given user to another one of theirs, as they are. Those of
-- entries that the other one has, or that were taken off it, stay.
UPDATE song_entries SET song_id = receiver.id
FROM songs AS giver, songs AS receiver
WHERE giver.id = @from_id AND receiver.id = @to_id AND giver.user_id = @user_id::uuid
    AND receiver.user_id = @user_id::uuid AND song_entries.song_id = giver.id
    AND NOT EXISTS (
        SELECT 1 FROM song_entries AS there
        WHERE there.song_id = receiver.id AND there.entry_id = song_entries.entry_id
    );

-- name: DeleteSongEntriesOfUser :exec
-- DeleteSongEntriesOfUser deletes what the given user attached to a song of theirs, but for the given entries. What they
-- took off it stays so.
DELETE FROM song_entries
USING songs
WHERE song_entries.song_id = @song_id AND songs.id = song_entries.song_id AND songs.user_id = @user_id::uuid
    AND NOT song_entries.automatic AND NOT song_entries.detached
    AND song_entries.entry_id <> ALL(coalesce(@kept_ids::uuid[], '{}'));

-- name: LeaveSongEntriesToPlaces :exec
-- LeaveSongEntriesToPlaces makes all attachments of a song of the given user such as their places brought, without notes.
UPDATE song_entries SET automatic = true, note = ''
FROM songs
WHERE song_entries.song_id = @song_id AND songs.id = song_entries.song_id AND songs.user_id = @user_id::uuid;

-- name: FindEntryForSong :one
-- FindEntryForSong tells of an entry that the given user may see now, as in GetEntry, whether it is attached to a song of
-- theirs; no row for any other entry. Until the transaction ends nobody deletes the entry.
SELECT EXISTS (
    SELECT 1 FROM song_entries_shown AS shown JOIN songs ON songs.id = shown.song_id
    WHERE songs.id = @song_id AND songs.user_id = @user_id::uuid AND shown.entry_id = entries.id AND NOT shown.detached
) AS attached
FROM entries
WHERE entries.id = @entry_id AND (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL)
    AND entries.id NOT IN (SELECT entries_set_aside.id FROM entries_set_aside)
FOR KEY SHARE OF entries;

-- name: CountSongEntriesOfUser :one
-- CountSongEntriesOfUser returns how many entries the given user attached to a song of theirs, without those that they
-- took off it and those that places brought.
SELECT count(DISTINCT shown.entry_id)
FROM song_entries_shown AS shown JOIN songs ON songs.id = shown.song_id
WHERE shown.song_id = @song_id AND songs.user_id = @user_id::uuid AND NOT shown.automatic AND NOT shown.detached;

-- name: AttachEntryToSong :exec
-- AttachEntryToSong attaches an entry to a song of the given user, as the user does it: also when they had taken it off,
-- with everything that is shown at it, so that all of it is back when a join is taken back.
INSERT INTO song_entries (song_id, entry_id, note)
SELECT songs.id, attached.id, @note::text
FROM songs, (
    SELECT @entry_id::uuid AS id
    UNION
    SELECT shown.attached_id FROM song_entries_shown AS shown
    WHERE shown.song_id = @song_id AND shown.entry_id = @entry_id::uuid
) AS attached
WHERE songs.id = @song_id AND songs.user_id = @user_id::uuid
ON CONFLICT (song_id, entry_id) DO UPDATE SET automatic = false, detached = false, note = excluded.note;

-- name: NoteSongEntry :exec
-- NoteSongEntry stores the note of an entry of a song of the given user, for all attachments that are shown at it.
UPDATE song_entries SET note = @note
FROM songs, song_entries_shown AS shown
WHERE shown.song_id = @song_id AND shown.entry_id = @entry_id AND NOT shown.detached
    AND song_entries.song_id = shown.song_id AND song_entries.entry_id = shown.attached_id
    AND songs.id = song_entries.song_id AND songs.user_id = @user_id::uuid;

-- name: DetachSongEntry :exec
-- DetachSongEntry notes that the given user took an entry off a song of theirs, with all attachments that are shown at
-- it, and drops the notes.
UPDATE song_entries SET detached = true, note = ''
FROM songs, song_entries_shown AS shown
WHERE shown.song_id = @song_id AND shown.entry_id = @entry_id
    AND song_entries.song_id = shown.song_id AND song_entries.entry_id = shown.attached_id
    AND songs.id = song_entries.song_id AND songs.user_id = @user_id::uuid;

-- name: ListEntriesOfSongs :many
-- ListEntriesOfSongs returns the entries that those of the given songs have that belong to the given user, with their
-- kinds and how they were attached: without what was detached, and only what the user may see now, as in GetEntry. Those
-- whose files are missing are included. Of several attachments that are shown at one entry its own note counts, else the
-- one of another.
SELECT DISTINCT ON (shown.song_id, shown.entry_id)
    shown.song_id, shown.entry_id, coalesce(entries.own_kind, entries.kind)::text AS kind, shown.automatic, shown.note
FROM song_entries_shown AS shown JOIN songs ON songs.id = shown.song_id
    JOIN entries ON entries.id = shown.entry_id
WHERE shown.song_id = ANY(@song_ids::uuid[]) AND songs.user_id = @user_id::uuid AND NOT shown.detached
    AND (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL)
ORDER BY shown.song_id, shown.entry_id, shown.note = '', shown.attached_id <> shown.entry_id, shown.attached_id;

-- name: ListSongsOfEntries :many
-- ListSongsOfEntries returns the songs of the given user that have one of the given entries, once for each entry, by
-- artist and title, those without an artist last: without deleted songs and without what was detached.
SELECT attached.entry_id, songs.id, songs.title, songs.artist
FROM songs JOIN (
    SELECT DISTINCT shown.song_id, shown.entry_id FROM song_entries_shown AS shown
    WHERE shown.entry_id = ANY(@entry_ids::uuid[]) AND NOT shown.detached
) AS attached ON attached.song_id = songs.id
WHERE songs.user_id = @user_id::uuid AND NOT songs.deleted
ORDER BY songs.artist = '', songs.name_key;

-- name: ListKindsOfSongLinks :many
-- ListKindsOfSongLinks returns the kinds of the links that those of the given songs have that belong to the given user,
-- each once for a song. That of a link to a page is link.
SELECT DISTINCT song_links.song_id,
    (CASE song_links.kind WHEN 'page' THEN 'link' ELSE song_links.kind END)::text AS kind
FROM song_links JOIN songs ON songs.id = song_links.song_id
WHERE song_links.song_id = ANY(@song_ids::uuid[]) AND songs.user_id = @user_id::uuid;

-- name: ListLinksOfSong :many
-- ListLinksOfSong returns the links of a song of the given user, by kind and then in the order in which they were added.
SELECT song_links.id, song_links.url, song_links.kind, song_links.name
FROM song_links JOIN songs ON songs.id = song_links.song_id
WHERE song_links.song_id = @song_id AND songs.user_id = @user_id::uuid
ORDER BY array_position(ARRAY['tab', 'track', 'lesson', 'page'], song_links.kind), song_links.created_at, song_links.id;

-- name: CountLinksOfSong :one
-- CountLinksOfSong returns how many links a song of the given user has.
SELECT count(*)
FROM song_links JOIN songs ON songs.id = song_links.song_id
WHERE song_links.song_id = @song_id AND songs.user_id = @user_id::uuid;

-- name: CreateSongLink :exec
-- CreateSongLink adds a link to a song of the given user.
INSERT INTO song_links (id, song_id, created_at, url, kind, name)
SELECT @id::uuid, songs.id, @created_at::timestamptz, @url::text, @kind::text, @name::text
FROM songs
WHERE songs.id = @song_id AND songs.user_id = @user_id::uuid;

-- name: ChangeSongLink :execrows
-- ChangeSongLink changes what is given of a link of a song of the given user; what is null stays.
UPDATE song_links
SET url = coalesce(sqlc.narg(url), song_links.url), kind = coalesce(sqlc.narg(kind), song_links.kind),
    name = coalesce(sqlc.narg(name), song_links.name)
FROM songs
WHERE song_links.id = @id AND song_links.song_id = @song_id
    AND songs.id = song_links.song_id AND songs.user_id = @user_id::uuid;

-- name: DeleteSongLink :execrows
-- DeleteSongLink deletes a link of a song of the given user.
DELETE FROM song_links
USING songs
WHERE song_links.id = @id AND song_links.song_id = @song_id
    AND songs.id = song_links.song_id AND songs.user_id = @user_id::uuid;

-- name: DeleteLinksOfSong :exec
-- DeleteLinksOfSong deletes all links of a song of the given user.
DELETE FROM song_links
USING songs
WHERE song_links.song_id = @song_id AND songs.id = song_links.song_id AND songs.user_id = @user_id::uuid;

-- name: GetSearchSites :one
-- GetSearchSites returns the list of search sites of the given user. There is no row while theirs is that of the start.
SELECT sites FROM search_site_lists WHERE user_id = @user_id::uuid;

-- name: PutSearchSites :exec
-- PutSearchSites stores the whole list of search sites of the given user.
INSERT INTO search_site_lists (user_id, sites)
VALUES (@user_id::uuid, @sites)
ON CONFLICT (user_id) DO UPDATE SET sites = excluded.sites;

-- name: DeleteSearchSites :exec
-- DeleteSearchSites makes the list of search sites of the given user that of the start again.
DELETE FROM search_site_lists WHERE user_id = @user_id::uuid;

-- name: AttachFileToSong :execrows
-- AttachFileToSong attaches the entry of a file in a library of the given user to a song of theirs, as the user does it:
-- also when its place brought it before, or the user had taken it off. It returns 0 for a song that is not theirs or was
-- deleted, and for a file without an entry.
INSERT INTO song_entries (song_id, entry_id)
SELECT songs.id, files.entry_id
FROM songs, files JOIN libraries ON libraries.id = files.library_id
WHERE songs.id = @song_id AND songs.user_id = @user_id::uuid AND NOT songs.deleted
    AND files.id = @file_id AND files.entry_id IS NOT NULL AND libraries.owner_id = @user_id::uuid
ON CONFLICT (song_id, entry_id) DO UPDATE SET automatic = false, detached = false;

-- name: GivePlaceToSong :exec
-- GivePlaceToSong gives a song of the given user that has no place the one where its first file was put, or that of a
-- deleted song that made way for it, unless that is the place of another song of theirs or the name that they gave to
-- one: a name from a tab makes way for a place. The folder can be called otherwise than the song, as not every character
-- can be in its name, and would make a song of its own then.
UPDATE songs SET place_title = @place_title::text, place_artist = @place_artist::text
WHERE songs.id = @id AND songs.user_id = @user_id::uuid AND songs.place_title = '' AND NOT EXISTS (
    SELECT 1 FROM songs AS others
    WHERE others.user_id = @user_id::uuid AND others.id <> songs.id
        AND ARRAY[lower(normalize(@place_artist::text, NFC)), lower(normalize(@place_title::text, NFC))] IN (
            CASE WHEN others.corrected THEN others.name_key END,
            ARRAY[lower(normalize(others.place_artist, NFC)), lower(normalize(others.place_title, NFC))]
        )
);

-- name: KeepNameOfLooseSong :exec
-- KeepNameOfLooseSong makes the name that a song of the given user shows the one that they gave it, if its place has no
-- artist. No folder for its files is that place, so they are found by the name alone.
UPDATE songs SET corrected = true
WHERE id = @id AND user_id = @user_id::uuid AND place_title <> '' AND place_artist = '';

-- name: ListSongsToExport :many
-- ListSongsToExport returns the songs of the given user, deleted ones included, in the order in which they were made.
SELECT id, created_at, title, artist, place_title, place_artist, corrected, opened_at, deleted
FROM songs
WHERE user_id = @user_id::uuid
ORDER BY created_at, id;

-- name: ListSongEntriesToExport :many
-- ListSongEntriesToExport returns the attachments of the songs of the given user, detached ones included, with what is
-- shown of the entry: only of entries that the user may see now, as in GetEntry. shared says that nobody owns the entry.
-- Several attachments that are shown at one entry are one, as in ListEntriesOfSongs, which is detached when all are.
SELECT DISTINCT ON (shown.song_id, shown.entry_id)
    shown.song_id, shown.entry_id, coalesce(entries.own_kind, entries.kind)::text AS kind,
    coalesce(entries.own_title, entries.title)::text AS title, (entries.owner_id IS NULL)::boolean AS shared,
    shown.automatic, shown.detached, shown.note
FROM song_entries_shown AS shown JOIN songs ON songs.id = shown.song_id
    JOIN entries ON entries.id = shown.entry_id
WHERE songs.user_id = @user_id::uuid AND (entries.owner_id = @user_id::uuid OR entries.owner_id IS NULL)
ORDER BY shown.song_id, shown.entry_id, shown.detached, shown.note = '', shown.attached_id <> shown.entry_id,
    shown.attached_id;

-- name: ListSongLinksToExport :many
-- ListSongLinksToExport returns the links of the songs of the given user, in the order in which they were added.
SELECT song_links.song_id, song_links.id, song_links.url, song_links.kind, song_links.name, song_links.created_at
FROM song_links JOIN songs ON songs.id = song_links.song_id
WHERE songs.user_id = @user_id::uuid
ORDER BY song_links.created_at, song_links.id;
