# Contracts: Library

## API

`api/openapi.yaml` gets these operations before their handlers. Lists are read page by page with a cursor.

| Operation | Class | Effect |
|---|---|---|
| `GET /api/v1/library/entries` | User | search (`q`), narrowed by `kind`; without `q` all entries by title. Each result has kind, title, person, shared, why it matched and the matching file |
| `POST /api/v1/library/entries` | User | adds a paper book by hand |
| `GET /api/v1/library/entries/{id}` | User | the entry with its files, grouped by folder |
| `PATCH /api/v1/library/entries/{id}` | User | corrects kind, title, person, description, paper; `null` takes a correction back |
| `DELETE /api/v1/library/entries/{id}` | User | removes a book added by hand, or an entry whose files are all missing |
| `GET /api/v1/library/entries/{id}/cover` | User | the cover; JPEG, PNG, GIF or WebP only |
| `GET /api/v1/library/files/{id}/content` | User | the file, with ranges; `download=true` always as an attachment |
| `GET /api/v1/library/unsorted` | User | what waits in To sort, with the total |
| `PUT /api/v1/library/placements` | User | decides about a folder or file: new book, new course, join an entry, single entries, leave out |
| `DELETE /api/v1/library/placements` | User | takes a decision back |
| `GET /api/v1/admin/library-folders` | Administrator | the folders that can be connected, one level at a time |
| `GET`, `POST /api/v1/admin/libraries` | Administrator | lists libraries with state and counts; connects one |
| `PATCH`, `DELETE /api/v1/admin/libraries/{id}` | Administrator | changes name, tag or audience; disconnects |
| `POST /api/v1/admin/libraries/{id}/read` | Administrator | starts a reading |

- An entry or file that the user may not reach is `404`, as one that does not exist.
- A user who is not an administrator and changes a shared entry gets `403`.
- Sharing without `confirm_right_to_share: true` is refused with a code of its own.
- `GET /admin/library-folders` returns names of folders, never of files, and none below a connected folder.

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

The names of the top folders are matched without regard to case. Anything else at the top waits in To sort.

## Pages

| Address | Page |
|---|---|
| `/` | leads to `/library` until the songs are built |
| `/library` | search, kinds, results, "Add a paper book" |
| `/library/entries/:id` | the entry; for a book or course its files by folder, and the player |
| `/to-sort` | the folders that wait, with their number in the navigation |
| `/settings/admin/libraries` | connecting, state, sharing |

## Jobs

`read_libraries` (at start and hourly) enqueues one `read_library` for each library; at most one per library waits or runs.

## Security events

`library_connected`, `library_shared`, `library_unshared`, `library_disconnected`, with the actor and, for a user's
library, the user; never the path.
