# Data Model: Songs

Migration `00005_songs.sql`. IDs are UUIDs, times `timestamptz`. Everything is deleted with its user. The migration also
adds the kinds of [security events](./contracts/README.md#security-events) to the check of `security_events`.

## libraries

| Field | Notes |
|---|---|
| `accepts_files` | whether its user may add files; false by default. A check allows it only for a `folder` with an owner. Another audience sets it to false, unless the same change allows it for the new user |

## songs

| Field | Notes |
|---|---|
| `id`, `created_at` | |
| `user_id` | the only one who sees the song |
| `title`, `artist` | 1 to 300 and 0 to 300 characters, as shown; an empty artist is none |
| `place_title`, `place_artist` | the names of the place that the song was made of or follows; empty for a song without one |
| `corrected` | whether the user gave title and artist; else they are [those of the tabs or of the place](#the-name-of-a-song) |
| `opened_at` | when its page was last opened; empty before the first time |
| `deleted` | the user deleted a song that has a place: it is in no answer, and stays so that it does not come again. A check allows it only for a song with a place |
| `name_key` | generated, the list of `artist` and `title`: lower case, NFC; unique for each user, deleted songs included |
| `search` | generated from `title` and `artist`, as for entries |

A song is **untouched** when it is not corrected, has no link, and all its attachments are automatic and without a note.

## song_entries

| Field | Notes |
|---|---|
| `song_id`, `entry_id` | together the key; the row goes with either |
| `automatic` | the place of its file brought it, not the user |
| `detached` | the user took it off this song; the row stays so that the place does not bring it again |
| `note` | at most 200 characters, such as "page 42" |

An entry that the user may not see any more is in no answer. One that is set aside in the Library is in none either, but
what was attached is not lost with it. When a reading or a decision joined its files to another entry, such as a book to
an equal one, the attachment is **shown at the entry that has the files now**: on the page of the song, in what a song
has, in the songs of an entry, in the limit of 200 and in the export. The row stays as it is, so the attachment is back
at its own entry when the join is taken back. The view `song_entries_shown` holds this rule, and every answer reads it.

- A song that has both entries shows the one that is left once, with its own note, else with that of the other.
- Files that went to several entries, or to none, show nothing: no entry is the one that was attached.
- Attaching, a note and detaching at the entry that is shown count for all attachments that are shown there. Those of
  other entries stay as `detached`, so that they do not come back when the join is taken back.
- The entry that is shown decides whether the user may see it.
- Following the files looks at the rows as they are stored: an entry that is set aside has no place.

## song_links

| Field | Notes |
|---|---|
| `id`, `song_id`, `created_at` | |
| `url` | `http` or `https` with a host and without a user name, at most 2,000 characters |
| `kind` | `tab`, `track`, `lesson` or `page` |
| `name` | at most 200 characters; empty shows the host of the address |

A song has at most 100 links.

## search_site_lists

| Field | Notes |
|---|---|
| `user_id` | the key; no row means the [list of the start](./research.md#8-search-sites) |
| `sites` | JSON: at most 20, each with `name` (1 to 40 characters) and `url`, as for a link, with `{query}` after the host |

An empty list is a list: the user wants no sites.

## Following the files

Input, for one user: each file that they may see, that is of a song and whose entry is a tab, track, video or
document, with its entry and [its place](./research.md#2-which-song-a-place-belongs-to). The nearest decision about the
file (`placements` of the [Library](../003-library/data-model.md#placements)) tells the place, and only without one the
layout:

| Nearest decision | Place |
|---|---|
| none, below `Songs` | artist and title by the folders; a file directly in `Songs` has no artist |
| `songs` | the same, with the decided folder in place of `Songs` |
| `song` | the title is the name of the decided folder. The artist, for all of its files, is that of the first tab by path that says one, missing tabs included; without such a tab there is none |
| any other | none, also below `Songs` |

So the place of a folder that is one song changes when its tab is read and says an artist, or another one. The song then
follows as it follows a renamed folder. Which decisions there are is read in one statement with the files.

And their songs with all attachments. Files that wait, are left out or are part of a book or course have no place here. A
missing file keeps its last place.

What must hold afterwards, in this order:

1. **A song follows its folder.** When all automatic entries of a song now have one and the same other place, and no
   other song has that place or is found by its name, the song takes that place. While an attached entry is still in the
   song's own place, the song keeps it. In a song without automatic entries those count that the user attached, as files
   added in the app are. In a song with neither, the detached ones count: it stays while one is in its own place and
   else follows them, so that what the user deleted or detached does not come back as a song. What the user attached or
   detached does not count when it lies in the place of another song. An entry that is here only because its place has
   the name that the song shows counts last, when no other does, so that a corrected song keeps its own folder.
2. **An entry is where its place is.** An automatic attachment whose place belongs to another song moves there. One that a
   user made, or detached, stays as it is. That an entry is detached is not carried over to another song: when a folder
   that is one song becomes the place of a song that is there, as its tab says the artist later, the entry is attached
   there.
3. **Each place has a song.** Of several spellings of one place, the first by path is stored. An entry without an
   attachment to the song of its place gets an automatic one. A deleted song gets it, too, and stays deleted.
4. **Nothing empty is left.** A song with a place, which the user neither corrected nor gave a link, is deleted for good
   when it has no attachment, or only detached ones of which none is in its place any more, as after a decision is
   undone. A deleted song goes only without any attachment, detached ones included. A note goes with its attachment, so
   one on an automatic attachment does not keep a song whose file left.

An entry with files in several places, as equal files are one entry, belongs to the song of each of them; an automatic
attachment stays while one of these places belongs to its song, and goes when none does. A song is found by its place,
and by the name that it shows only when it is corrected or has no place: a folder that is called like the name that
another song has from its tab makes a song of its own. A song without a place that shows the name of a place takes that
place as its own, so that it follows a renamed folder later; a song with another place keeps its own and only gets the
entry, unless rule 1 then holds for it.

### The name of a song

A song that is not corrected shows the name that the tabs of its place say. Title and artist are each what these say,
missing ones included, spelled as in the first by path. When no tab says one, or two say different ones, that of the
place counts. The tabs of a folder that is one song do not count: it has their artist in its place. The song shows the
title and the artist of its place when the name by its tabs is one of these:

- the place of another song, or of files that go to one,
- what the tabs of another place say; both then show their places,
- the name of a song that is corrected, made by hand or deleted.

So does a song whose place has no file any more. When the folder that was called so goes, with its song, the first song
shows the name of its tabs again. No other song can ever have the name of the place, so it is always free.

No two songs show one name at any moment while the names are stored. A song that still shows a name that another one
gets has its ID as the title until its own name is stored, or until it is deleted.

Applied to its own result, the function changes nothing.

## Changes by the user

- **New song**: title and artist, trimmed. If a song of the user shows this name, or is not corrected and has a place of
  this name, that one is the answer; a deleted one comes back, with its files and without links, and with the name as it
  is typed now. A new song and one that comes back are `corrected`, as title and artist are the user's: neither goes
  when its files go, nor gets the name of a renamed folder.
- **Correcting** sets `corrected`, also when the name stays. A name that another song has, as for a new song, is refused
  with that song; its own name in another spelling is none of another. A deleted song makes way: what it has goes to the
  corrected song, and so does its place if that song has none. A song with a place keeps it and has the files of the
  other place by its name. When the place of the deleted song has another name, because that one was corrected, too, or
  shows the name of its tabs, the deleted song takes the name of its place and stays, or its files would make a new
  song.
- **Attaching** sets `automatic` and `detached` to false. An entry that is attached and not detached only gets the note,
  and stays `automatic` if it was. A song has at most 200 entries that a user attached: rows that are neither `automatic`
  nor `detached`, so an added file counts. That is checked before the file is read; two files at the same moment can be
  one more.
- **Detaching** deletes a row that the user made, unless its place would bring the entry again; else it sets `detached`
  and drops the note.
- **Deleting** deletes the links, the notes and the attachments of the user. A song with a place stays as `deleted`, any
  other goes. What the user attached and the place would bring as well becomes `automatic` instead, so that the deleted
  song follows a renamed folder. Detached rows stay detached.

## Adding a file

The library belongs to the user, accepts files and is reachable; the song has an artist. The folder is the first of
these:

1. The folder that the place of the song has in this library, also when its tabs or its user name it otherwise: the
   decided folder for the decision `song`, else `<artist>/<title>` below `Songs` or below a folder that is decided as
   `songs`.
2. `<title>` in a folder of the artist, below `Songs` or a folder that is decided as `songs`: first in the one where the
   song is a single file.
3. `Songs/<artist>/<title>`.

Of several, one with files that are there comes before one with only missing files, then the first by path. The folder of
a song that only missing files tell of also comes after a single file of the song that is there. A folder is made only
where, by the nearest decision, the file is of a song with that artist and title; a folder of the artist where it is not
is passed over. Decisions count here in any spelling, upper and lower case and Unicode form aside, as the disk is
searched so. If none is left, the file is refused.

A folder is made from the names of the place, and from those shown for a song without a place, or with one that has no
artist. The names of a place are used as they are, also when they end in a dot, as in `Songs/The Examples Jr./`: another
name would be another place, and so a second song. An artist that a tab says can be no name of a folder, as one with a
`/`. In the folder of that song this does not matter; in a library without it the file is refused.

A name that is shown is always made safe: `/`, `\`, control characters and bytes that are not UTF-8 become a blank, dots,
underscores and blanks at the beginning and dots and blanks at the end are dropped, and it is cut to 200 bytes at a
character. An empty result is refused. A folder of the artist is one that is called as shown, or else one whose name made
safe is the same. A name of a file is treated alike and keeps its ending, which decides the kind: tab, track, video or
document. The 200 bytes count the whole name, with the ending and the number that a taken name gets.

Steps are in [research](./research.md#4-writing-a-file) and [there](./research.md#5-an-added-file-in-the-database). The
entry of the file is attached as by the user, so that it stays with this song whatever its place says. A song without a
place gets that of its first added file, by the decisions of that moment, unless another song has it or shows its name:
the folder can be called otherwise than the song, and would make a second song then.
