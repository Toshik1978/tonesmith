# Contracts: Library

## API

`api/openapi.yaml` gets these operations before their handlers. Lists are read page by page with a
cursor, but for those of administrators, which are short and come whole.

| Operation | Class | Effect |
|---|---|---|
| `GET /api/v1/library/entries` | User | search (`q`), narrowed by `kind` and by `shared`: with `true` only shared entries, with `false` only those of the user, both without files that have no entry; without `q` all entries by title; pages by `cursor` and `limit`. Each result has its entry (none for a file without one), kind, title, person, guessed, shared, whether it is [missing](#missing-and-out-of-reach), why it matched, the matching file and, when it is one file, that [file](#files). `has_libraries` tells whether the user sees any library, and `unreachable_libraries` which of them are [out of reach](#missing-and-out-of-reach) |
| `POST /api/v1/library/entries` | User | adds a paper book by hand, with `title`, `person` and `description`; answers it as `GET` does |
| `GET /api/v1/library/entries/{id}` | User | the entry as it is shown, corrections in place of what was read, with its [files by folder](#entry) |
| `PATCH /api/v1/library/entries/{id}` | User | corrects `kind`, `title`, `person` and `description`, and `null` takes a correction back; for a book added by hand it changes the texts in place, and `kind` and `null` are refused. Sets `own_paper` of a book. What is left out stays; answers the entry |
| `DELETE /api/v1/library/entries/{id}` | User | removes a book added by hand, or an entry whose files are all missing, with its missing files |
| `GET /api/v1/library/entries/{id}/cover` | User | the [cover](#covers) of a book |
| `GET /api/v1/library/files/{id}/content` | User | the [file](#files), also one without an entry, with ranges; `download=true` always as an attachment |
| `GET /api/v1/library/unsorted` | User | what [waits in To sort](#sorting), with the total; pages by `cursor` and `limit` |
| `GET /api/v1/library/placements` | User | the decisions, each with library, whether that is shared, path, whether it is a folder, choice, entry and whether it is `automatic`, to take them back; pages alike |
| `PUT /api/v1/library/placements` | User | [decides](#sorting) about a folder or file by `library_id`, `path` and `choice`: `book`, `course`, `entry` with `entry_id`, `single`, `songs`, `song` or `left_out`; answers the decision |
| `GET /api/v1/library/folder` | User | what is directly in a [folder](#sorting) (`library_id`, `path`), each with the number of its files by kind, and of these and the folder itself what it counts as and by which decision; pages by `cursor` and `limit` |
| `GET /api/v1/library/song-preview` | User | the [songs](#sorting) that `PUT placements` would make of a folder (`library_id`, `path`) with `choice` `songs` or `song`: how many, by how many artists, how many without one, at most five of them, and `artist_as_title` |
| `DELETE /api/v1/library/placements` | User | takes the decision about `library_id` and `path`, both in the query, back |
| `GET /api/v1/admin/library-folders` | Administrator | the folders that can be connected, one level at a time |
| `GET /api/v1/admin/library-tags` | Administrator | the tags of the Calibre library in a folder (`path`), each with the number of its books |
| `GET`, `POST /api/v1/admin/libraries` | Administrator | lists libraries with state and counts; connects one |
| `PATCH`, `DELETE /api/v1/admin/libraries/{id}` | Administrator | changes name, tag or audience; disconnects |
| `POST /api/v1/admin/libraries/{id}/read` | Administrator | starts a reading |

- An entry or file that the user may not reach is `404`, as one that does not exist.
- A user who is not an administrator and changes a shared entry gets `403`.
- An entry that may be reached but not changed or deleted like this gets `409` `entry_not_changeable`, and nothing of the
  request is done.
- Texts are trimmed: a title of 1 to 300 characters, a person of at most 300, a description of at most 5,000 with line
  breaks and tabs. Other control characters are refused with `422` `invalid_entry`, by field, as is a blank title; what
  breaks the limits of the document gets the `400` of every operation.
- `owner_id` of a library is its user, and `null` shares it with everyone, in `POST` as in `PATCH`. Sharing without
  `confirm_right_to_share: true` is `400` `sharing_unconfirmed`. Administrators see who confirmed it and when in
  `shared_by`, `null` once that account is gone, and `shared_at`.
- An administrator changes the audience of their own libraries and of shared ones. That of another user's library is `403`
  `library_of_other_user`, whoever would get it. The audience that a library has already changes nothing and needs no
  confirmation. A change forgets the files that are missing; what else it does is in the [data model](../data-model.md#libraries).
- `GET /admin/library-folders` returns names of folders, never of files, and none below a connected folder. `calibre` tells
  which of them hold a Calibre library: a file `metadata.db` that is no link.
- `GET /admin/library-tags` is for a folder that can be connected or for the folder of a connected Calibre library,
  whoever it belongs to; any other is `404`. A tag is compared exactly. Such a folder is connected as a Calibre library
  and only with a tag that one of its books has, and any other folder only without one; else it is `422`
  `invalid_library` at `tag`. So is `tag` in `PATCH`. The `state` of a library whose tag no book has any more is
  `no_tagged_books`; everything in it is kept, and `PATCH` with another tag takes it on. A database that is in use,
  damaged or not there is `422` `calibre_unreadable`. `tag` of a library is `null` for a plain folder.

## Search

- A result is an entry, or a file that has no entry. Such a file has its own kind, an e-book that of a book; it is shown
  by the title that it says or else by its name, comes only for a query, and not while it is missing.
- PostgreSQL splits the query into words as it does the stored texts. No character is an operator. Only the first 200
  characters and 12 words count. A blank query browses the entries by title; one of signs alone finds nothing.
- Each word must match in the entry or in one of its files; different words may match in different places. A word matches
  every word that begins with it.
- A word that matches nothing the user may see, in any kind, is replaced by the closest words
  ([research](../research.md#4-search)), which then match as if they had been typed. Words with a digit or shorter than 3
  letters are not replaced.
- Why it matched: `name` when title and person have all words, else `file` when the files have the rest, else
  `description`. For `file` the result names the file that has the most of the words.
- The order: `name`, `file`, `description`; in each the results that have the words whole first; then by title without
  regard to case. A cursor is the position of the last result in that order; one that the server did not issue is refused.

## Sorting

- A user decides about their own libraries, and an administrator about the shared ones as well. Both lists have only
  these. For a shared library any other user gets `403`. A library, path or entry that is not there or belongs to another
  user is `404`, in the same words. So are an entry that is no book or course of the owner of the library, a new book
  or course that would get no file, and a file for `songs` or `song`.
- `song-preview` puts the choice in the place of the decision about the folder, with all others as they are, and stores
  nothing. Its numbers are those of the songs that the files below the folder are of after such a decision, also of songs
  that the user has already. It is refused as the decision is, but does not tell of `corrections_lost`.
  `artist_as_title` is a hint that the artists are one folder further down: the first by path of the folders that would
  be songs and that a tab in them names as its artist, compared as names of songs are. It is empty for `song`, for fewer
  than two such songs, and for a folder that is called like the one above it. Files that a nearer decision is about do
  not count.
- `folder` lists folders first, then files, by name, numbers counted as numbers, without missing files. The folder
  itself has `counts_as`, `in_parts`, `decided` and `made` as each item has, the same on every page. It is refused as a
  decision about a folder is.
  - `counts_as` is `waiting` or a choice, by the nearest decision, whose path is `decided`, and else by the layout. A
    file that is nothing by itself, such as an archive, is `songs` below `Songs` and else `single`.
  - A book or course is what its entry is shown as: a corrected kind counts before the decision that made the entry, and
    before the layout, also when the entry was moved to where the layout has something else. Of a folder without a
    decision the entry counts only when nothing in it waits and all its files with an entry are of that one.
  - `counts_as` is missing when nothing can be said of a folder as a whole: of `Books` and `Courses`, and of a folder
    outside the layout without a decision in which nothing waits, as all in it was decided further down or belongs to
    several entries with a book or course among them. Several others that were moved there are `single`.
  - `in_parts` says that a nearer decision makes something else of a part of a folder.
  - `made` has the kinds, shown and read, of the book or course that was made of just this folder or file: by its own
    decision or, without any, by the layout. It is empty for anything else, such as a folder that waits with a book in
    it, or a book that was moved out of `Books`. Another such decision would make a new entry without its corrections, so
    the app does not offer it.
- An item that waits has its library, path, whether it is a folder, the number of its files by kind and the names of the
  first three; only the files that wait count. Items and decisions are ordered by library, in the order of connecting, then
  by path.
- Taking a decision back brings back the entry that its files had before, with its corrections. Until then an entry that has
  no other file is in no answer, and its address is `404`.
- A decision, or taking one back, that would delete an entry on which something was corrected or a paper copy noted
  is `409` `corrections_lost`, and nothing changes. With `lose_corrections: true`, in the body of `PUT` or the query of
  `DELETE`, it is done. An entry without corrections is deleted unasked, as it can be made again.
- A decision goes along when its folder or file is renamed on the disk, and is listed with the new path after the next
  reading ([data model](../data-model.md#renamed-and-moved-files)).
- Taking back a join that a reading made leaves the decision `new` in its place, so that the next reading does not make it
  again; the answer is the same. Taking that one back leaves none.
- Nothing is decided about a Calibre library: `409` `calibre_library`, after the refusals for who may not decide about it.
  Nothing of it waits, and the `places` of its folders are empty. Folders and files of other libraries can be joined to its
  books.
- The path is compared with the known files and never opened. What a decision does is in the
  [data model](../data-model.md#placements).

## Entry

- `read` has what was read, and `corrected` the names of the fields that show a correction instead.
- `paper` tells that a book is shown as a paper book: it has no file to read it with
  ([data model](../data-model.md#entries)), or the user owns a paper copy, which is `own_paper`. `reads_book` marks the
  files it is read with. In an entry of another kind `paper` and `reads_book` are false.
- `folders` has each folder that holds files directly, with the ID and the name of its library, its path there
  (`path_in_library`, which `PUT placements` takes) and its path below the
  [folder of the entry](../data-model.md#entries), which itself has an empty path. A book whose files all lie in `CD`
  shows the folder `CD`. The path on the server is not told.
- `places` of a folder has what a decision can be about without touching another entry: the folder itself, or each file
  when the folder holds files of others, too, such as one that was moved there on the disk. `decision` is the one that put it there, `null` when the layout did; it is `automatic` when a
  [reading joined](../data-model.md#equal-books) it. The
  folder of a book or course, or one that was joined, is there also when all its files lie in subfolders, unless files of
  others lie below it: it comes before them, with the first of them.
- Folders are ordered by library, then by path, and files by name: without regard to case, numbers as numbers. Missing
  files are in the list and marked.

## Missing and out of reach

- A file of an entry has `missing` and `missing_since`, when a reading first did not find it; its last place is the folder
  and name that are shown anyway. A result is `missing` when it is an entry with files of which none is there, but not
  when it is a book that its user added by hand or owns on paper: the book is there. It is found like any other and has
  no `single_file`.
- `unreachable_libraries` has the name of each library that could not be reached at the last reading, and `last_read_at`,
  the end of the last complete one, `null` before the first. With the results these are all that the user sees, their own
  and the shared ones; with an entry those of them that hold files of it. The path on the server is not told, and nothing
  of a private library of somebody else. Their files are not missing by that.

## Files

- `opens_as` tells what the browser does with a file, from the list below: `audio`, `video`, `pdf` or `download`. It is on
  each file of an entry and on `single_file` of a result: the file of a tab, track, video or document of which exactly one
  file is there, or the file without an entry. It is null for any other result.
- Shown in the browser, by the ending of the name without regard to case: `pdf`; `mp3`, `m4a`, `aac`, `ogg`, `opus`,
  `flac`, `wav`; `mp4`, `m4v`, `webm`, `mov`. Any other file is an attachment of the type `application/octet-stream`.
- `Content-Disposition` has the name of the file, whole and in any script, as `filename*` alone.
- `Cache-Control` is `private, no-cache`. `Last-Modified` is the time of the file on the disk, for `If-Modified-Since`
  and `If-Range`. Several ranges at once are answered with the whole file, a range outside it with `416` in plain text.
- A file that the user may see but that cannot be opened now, or whose library cannot be reached, is `404`
  `file_missing`. One that the last reading missed but that is there again is delivered.
- `HEAD` is refused with `405`, as for every operation.

## Covers

- The [source](../data-model.md#covers) is chosen from the files of the entry before anything is read. If that has no
  cover, no other file is asked.
- The type goes by the first bytes: JPEG, PNG, GIF or WebP, of at most 10 MiB. Anything else is `404` `not_found`, and so
  are a book without a cover, an entry that is no book or that the user may not reach, and a file that is damaged or cannot
  be opened.
- `ETag` stands for the state of the file, and `Cache-Control` is `private, no-cache`. `If-None-Match` with it is answered
  with `304` before a file is read. The policy is that of a [file](#files).

## Configuration

`TONESMITH_LIBRARY_ROOTS`: absolute paths, separated by commas; empty by default, and then no folder can be connected. The
service needs the right to read them; a read-only mount is recommended. A path that is missing at start is logged, by its
position in the list, and does not stop the service.

## Layout of a folder

```text
Songs/<artist>/<title>.gp            one tab or track
Songs/<artist>/<title>/...           tab, sheets and tracks of one song, each an entry of its own
Books/<author> - <title>/...         a book with everything that came with it
Courses/<teacher> - <title>/...      a course
Tracks/...                           backing tracks, each an entry
Exercises/...                        tabs, sheets and tracks, each an entry
_<anything>, .<anything>             ignored
```

A Calibre library has no such layout: its books are those of Calibre with the tag
([data model](../data-model.md#a-calibre-library)).

The names of the top folders are matched without regard to case. Anything else at the top waits in To sort: a folder as one
item, a file as itself.

- These names count where the files do not say theirs ([data model](../data-model.md#names)).
- The name of a book or course is split into person and title at its first " - ". Without one, all of it is the title. Any
  other entry has the name of its file as its title.
- Files at any depth below `Songs/<artist>/<title>/` have that title and artist. A file directly in `Songs` is an entry
  without an artist.
- A PDF or e-book directly in `Books` is a book of one file, named like a folder there. Any other tab, track, video or
  document directly in `Books`, and any of them or an e-book directly in `Courses`, waits in To sort.
- An e-book in `Songs`, `Tracks` or `Exercises`, and a file of kind `other` in any of the five that is not part of a book
  or course, gets no entry and does not wait. It is found by its name.

## Pages

| Address | Page |
|---|---|
| `/` | the start page, which is that of the [songs](../../004-songs/contracts/README.md#pages) |
| `/library` | search, kinds, results, "Add a paper book" |
| `/library/entries/:id` | the entry; for a book how to read it and what came with it, for a book or course its files by folder, and the player; not found alike for no entry and for one of another user |
| `/library/to-sort` | what waits, with its number in the navigation, and what the user decided, with undo |
| `/settings/admin/libraries` | connecting, state, sharing |

## Jobs

`read_libraries` (at start and hourly) enqueues one `read_library` for each library; at most one per library waits or runs.
Connecting a library enqueues its first reading in the same transaction, and so does another tag or audience of a Calibre
library. A `read_library` may take 30 minutes.

## Security events

`library_connected`, `library_shared`, `library_unshared`, `library_disconnected`, with the actor and, for a user's
library, the user; never the path. Connecting a library as shared records `library_connected` and `library_shared`; one
that goes from the administrator straight to another user records `library_disconnected` and `library_connected`.
