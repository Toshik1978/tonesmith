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
