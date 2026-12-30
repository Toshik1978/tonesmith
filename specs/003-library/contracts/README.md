# Contracts: Library

## API

`api/openapi.yaml` gets these operations before their handlers. Lists are read page by page with a
cursor, but for those of administrators, which are short and come whole.

| Operation | Class | Effect |
|---|---|---|
| `GET /api/v1/library/entries` | User | search (`q`), narrowed by `kind`; without `q` all entries by title; pages by `cursor` and `limit`. Each result has its entry (none for a file without one), kind, title, person, guessed, shared, why it matched, the matching file and, when it is one file, that [file](#files). `has_libraries` tells whether the user sees any library |
| `POST /api/v1/library/entries` | User | adds a paper book by hand, with `title`, `person` and `description`; answers it as `GET` does |
| `GET /api/v1/library/entries/{id}` | User | the entry as it is shown, corrections in place of what was read, with its [files by folder](#entry) |
| `PATCH /api/v1/library/entries/{id}` | User | changes `title`, `person` and `description` of a book added by hand in place, and `own_paper` of any book; what is left out stays; answers the entry. Corrections of kind, title, person and description of other entries, which `null` takes back, are refused until they are built |
| `DELETE /api/v1/library/entries/{id}` | User | removes a book added by hand; an entry whose files are all missing is refused until that is built |
| `GET /api/v1/library/entries/{id}/cover` | User | the cover; JPEG, PNG, GIF or WebP only |
| `GET /api/v1/library/files/{id}/content` | User | the [file](#files), also one without an entry, with ranges; `download=true` always as an attachment |
| `GET /api/v1/library/unsorted` | User | what waits in To sort, with the total |
| `PUT /api/v1/library/placements` | User | decides about a folder or file: new book, new course, join an entry, single entries, leave out |
| `DELETE /api/v1/library/placements` | User | takes a decision back |
| `GET /api/v1/admin/library-folders` | Administrator | the folders that can be connected, one level at a time |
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
- Sharing without `confirm_right_to_share: true` is refused with a code of its own.
- `GET /admin/library-folders` returns names of folders, never of files, and none below a connected folder.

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

## Entry

- `paper` tells that a book is shown as a paper book: it has no file to read it with
  ([data model](../data-model.md#entries)), or the user owns a paper copy, which is `own_paper`. `reads_book` marks the
  files it is read with. In an entry of another kind `paper` and `reads_book` are false.
- `folders` has each folder that holds files directly, with the name of its library and its path below the
  [folder of the entry](../data-model.md#entries) there, which itself has an empty path. A book whose files all lie in
  `CD` shows the folder `CD`. The path on the server is not told.
- Folders are ordered by library, then by path, and files by name: without regard to case, numbers as numbers. Missing
  files are in the list and marked.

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

The names of the top folders are matched without regard to case. Anything else at the top waits in To sort: a folder as one
item, a file as itself.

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
| `/` | leads to `/library` until the songs are built |
| `/library` | search, kinds, results, "Add a paper book" |
| `/library/entries/:id` | the entry; for a book how to read it and what came with it, for a book or course its files by folder, and the player; not found alike for no entry and for one of another user |
| `/to-sort` | the folders that wait, with their number in the navigation |
| `/settings/admin/libraries` | connecting, state, sharing |

## Jobs

`read_libraries` (at start and hourly) enqueues one `read_library` for each library; at most one per library waits or runs.
Connecting a library enqueues its first reading in the same transaction. A `read_library` may take 30 minutes.

## Security events

`library_connected`, `library_shared`, `library_unshared`, `library_disconnected`, with the actor and, for a user's
library, the user; never the path.
