# Contracts: Songs

## API

`api/openapi.yaml` gets these operations before their handlers. All are of the class User but the last, and answer `404`
for a song, link, entry or library that is not there or belongs to somebody else, in the same words.

| Operation | Effect |
|---|---|
| `GET /api/v1/songs` | the songs by artist, then title, those without an artist last; with `q` those that match, best first; pages by `cursor` and `limit`. Each has id, title, artist and `has`: the kinds of its entries, less those that are missing, and of its links, each once: `tab`, `track`, `video`, `document`, `book`, `course`, `lesson`, `link`. A link counts as its kind, one of the kind `page` is `link` |
| `GET /api/v1/songs/recent` | the at most five that were opened last, in the same form |
| `POST /api/v1/songs` | `title` and, if known, `artist`; `201` with the new [song](#a-song), also for one that was deleted and comes back, or `200` with the one that has this name |
| `GET /api/v1/songs/{id}` | the [song](#a-song); notes that it was opened |
| `PATCH /api/v1/songs/{id}` | corrects `title`, `artist` or both, an empty artist is none; `200` with the song, `409` `song_exists` with the ID of the other song in `song_id` |
| `DELETE /api/v1/songs/{id}` | deletes it; no file changes; `204` |
| `PUT /api/v1/songs/{id}/entries/{entry_id}` | attaches an entry, if given with a `note`, or changes the note of one that is attached; `200` with the song |
| `DELETE /api/v1/songs/{id}/entries/{entry_id}` | detaches it; `200` with the song, `404` when the song does not have it |
| `POST /api/v1/songs/{id}/links` | adds `url`, `kind` and, if given, `name`; `201` with the song |
| `PATCH`, `DELETE /api/v1/songs/{id}/links/{link_id}` | changes what is given of it, or deletes it; `200` with the song |
| `POST /api/v1/songs/{id}/files` | [adds a file](#adding-a-file) |
| `POST /api/v1/songs/file-facts` | what a [file says](#what-a-file-says) of its title and artist; keeps nothing |
| `GET`, `PUT /api/v1/me/search-sites` | the list, whole and in its order; `PUT` with `null` for `sites` goes back to that of the start |
| `PATCH /api/v1/admin/libraries/{id}` | takes `accepts_files`, too; the library shows it |

- Texts are trimmed and checked as those of the Library: `422` `invalid_song`, `invalid_link` or `invalid_search_site`,
  by field. A limit of [the number of things](../data-model.md) is `409` `too_many`.
- `{ "sites": [{ "name": …, "url": … }] }` is what `GET` and `PUT` of the search sites take and answer. `url` has
  `{query}` after the host, and no brace in the host or port. The field of an error names the site by its place in the
  list, counted from 0: `sites.0.name`, `sites.0.url`. A list that is that of the start is not marked as such.
- The operations on links and entries and the correction answer with the whole [song](#a-song), as they change what is
  missing, too: the page needs no other request. They do not note that the song was opened.
- An entry that the user may not see is `404` in the same words as one that does not exist.
- `GET /api/v1/songs` also has `add_to`: ID and name of each library to which the user may add files.
- An entry in `GET /api/v1/library/entries`, and in `GET /api/v1/library/entries/{id}`, has `songs`: ID, title and artist
  of each song of the user that has it. The single entry follows the files first, so that a song that a reading just made
  is among them; so does the answer to a change of an entry.

## A song

- `entries`: each with the fields of a result of the Library's search, so that the same parts of the app show it, and
  `file_name`, `tuning`, `note` and `automatic`. By kind (tab, track, video, document, book, course), then by the name of
  the file, a book or course by its title, numbers as numbers.
- `file_name`: the name of the file by which the entry is sorted, never its path: of several equal files the first that is
  there, else the first that is missing. Empty for a book, a course and an entry without a file.
- `links`: by kind, then in the order in which they were added.
- `missing`: those of `tab`, `track` and `lesson` that it does not have. A link counts as its kind. A video, a course and
  a book are lessons. A file that is missing does not count.
- `add_to` as in the list, also while the song has no artist, so that the page can say that it needs one before a file
  can be added.
- `unreachable_libraries` as in an entry of the Library.

## Adding a file

- `library_id` and `name` in the query, the file as the body, `application/octet-stream`. Answers `201` with the song.
- `422` `invalid_file`: the kind is none of tab, track, video and document, the file is empty, or no safe name is left.
  `413` above 500 MB. `409` `song_without_artist`, and `too_many` for a song to which the user attached 200 entries, added
  files included, before the file is read. `404` for a library that does not accept files, too.
- `409` `library_not_writable`: the library cannot be reached or written to, or the disk is full. Nothing was added.
- When the file lies in the folder but could not be stored in the database or attached, as when the song was deleted
  meanwhile, the answer is `500` `internal_error` with a `detail` that says so, and the next reading finds the file.

What is written into a folder, and nothing else:

```text
Songs/<artist>/<title>/                          folders, when they are not there
Songs/<artist>/<title>/.tonesmith-<uuid>.part    while the file comes in; then gone
Songs/<artist>/<title>/<name>                    the file; "lead (2).gp" when "lead.gp" is taken
.tonesmith-<uuid>.part                           for a moment, to try whether files can be added
```

## What a file says

`name` in the query, the file as the body, at most 20 MB. Answers `title` and `artist`, each empty when the file does not
say it. Only `.gp` and `.mp3` are read; any other name is `422` `invalid_file`. A damaged file answers with both empty.

## Allowing files to be added

`accepts_files: true` tries the folder first: `409` `library_not_writable` when no file can be made and named there. For a
Calibre library or a shared one it is `409` `library_not_eligible`, also when it got another user meanwhile. A change of
the audience sets it to false, unless the same request allows it for the new user.

## Pages

| Address | Page |
|---|---|
| `/` | Songs: search, the last opened, all by artist; "New song", "Add a file" |
| `/songs/:id` | the song |
| `/settings/search-sites` | the list of sites |

`?q=` keeps the search in the address. Songs is the first section of the navigation. The page of an entry in the Library
names its songs and offers "Make it a song" and "Add to a song". "Make it a song", also at a result on the start page, is
for a tab, track, video or document without a song. It takes the title of the entry, and the person of a tab or track as
the artist; the person of a video is its teacher and that of a document its author, so the song has no artist then until
the user corrects it. The page "Rig settings" of a song comes with the rigs; until then a song has no navigation of its
own.

Links and search sites open in a new tab, with `noopener` and `noreferrer`.

## Security events

`library_adding_allowed` and `library_adding_ended`, with the actor and the user of the library; never the path. The end
by a change of the audience is recorded with that change alone.

## Log

`file added`, with the ID of the library and the size. No name, title or address.
