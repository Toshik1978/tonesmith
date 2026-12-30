# Data Model: Library

Migration `00004_library.sql`. IDs are UUIDs, times `timestamptz`. "Owner" is the user whose deletion deletes the row; an
empty owner means shared with everyone. The migration also adds the kinds of
[security events](./contracts/README.md#security-events) that are recorded to the check of `security_events`.

## libraries

| Field | Notes |
|---|---|
| `id`, `created_at` | |
| `owner_id` | the user, or empty for a shared library |
| `name` | 1 to 80 characters |
| `kind` | `folder` or `calibre` |
| `path` | absolute; unique; lies below a root of the operator, and neither inside nor around another library |
| `tag` | Calibre only: the tag of the books to take |
| `state` | `new`, `reading`, `ready`, `unreachable` or `failed` |
| `last_read_at`, `fingerprint` | of the last complete reading; another tag empties the fingerprint |
| `skipped_files` | files and folders that the last complete reading could not read; a folder counts as one. New ones are not in `files`. Administrators see it added to the files that are `unreadable` |
| `shared_by`, `shared_at` | who confirmed the right to share, and when; a check asks for the time when there is no owner |

States: `new` → `reading` → `ready`; from any state a reading that cannot open the folder leads to `unreachable`, another
failure to `failed`. A folder is unreachable, too, when its path no longer leads to itself below a root, or when it holds no
file although files of it were there, as an unmounted disk leaves it; a Calibre library when its database is gone or busy.
Neither changes files or entries. A reading that is stopped puts the state back. No state keeps the next reading from
running.

- A change of audience files the library anew: its entries, corrections and placements are deleted, in the same transaction.
  So nothing private that was joined to one of its books or written about it becomes visible to others.
- Disconnecting deletes the files and placements of the library, and every entry that has files of it, or is a book of
  its Calibre, and has no file of another library, corrections included. A book that also has files of another library, or
  was added by hand, stays with the rest. So does a corrected entry that had no file before and is no Calibre book:
  nothing says which library it came from. The database deletes the files and placements; the entries are deleted by the
  code, in the same transaction.

## files

| Field | Notes |
|---|---|
| `id`, `library_id` | goes with the library |
| `path` | relative, forward slashes; unique in the library; a check keeps it inside |
| `size`, `modified_at` | as at the last reading |
| `identity` | 32 bytes, [research](./research.md#3-recognising-a-renamed-file) |
| `kind` | by the ending of the name, in any case: `tab` (gp, gpx, gp5, gp4, gp3, gtp, ptb, tg), `track` (mp3, wav, flac, ogg, opus, m4a, aac, wma, aif, aiff), `video` (mp4, m4v, mov, webm, mkv, avi, wmv, mpg), `document` (pdf, txt, doc, docx, png, jpg, jpeg, musicxml, mxl), `ebook` (epub, mobi, azw3, fb2, djvu), or else `other` |
| `title`, `person`, `tuning` | what the file itself says; empty when it does not |
| `facts_state` | `waiting`, `read` or `unreadable` |
| `facts_version` | the version of the reader that read the facts; 0 until then |
| `missing_since` | empty while the file is there |
| `entry_id` | the entry that holds the file; empty while it waits in To sort, and for a file in the layout that is nothing by itself ([layout](./contracts/README.md#layout-of-a-folder)) |
| `search` | generated from path, title and person; the separators of a path split words, and accents are composed (NFC); a query is treated alike |

## entries

| Field | Notes |
|---|---|
| `id`, `owner_id` | the owner of its libraries; empty for a shared one |
| `kind` | `book`, `course`, `tab`, `track`, `video` or `document` |
| `title`, `person`, `description` | what was read or taken from names; for a book added by hand what the user wrote |
| `guessed` | whether title and person come from a name and not from a file |
| `own_kind`, `own_title`, `own_person`, `own_description` | the corrections; empty: none. What is shown is the correction, or else what was read. A book added by hand has none: it is changed in place, so that the search does not find it by its old texts |
| `paper` | the user says that they own a paper copy; true from the start for a book added by hand, which so stays one on paper when files are joined to it |
| `by_hand` | a paper book added without a file; always has an owner |
| `calibre_library_id`, `calibre_uuid` | the book in Calibre, unique with its library; the library is emptied when it is disconnected |
| `cover_file_id` | where the cover is read from |
| `search` | generated from title, person and description, shown and read; names weigh A, descriptions C; words as in `files` |

- The folder of an entry in a library is the deepest one that holds all its files there, but never one below the folder
  that the [layout](./contracts/README.md#layout-of-a-folder) gives a book or course.
- A book is read with its e-book files and with the PDFs directly in its folder, not in a subfolder; missing ones count. A
  book without any is a paper book; `paper` matters only when there is one.
- An entry that has neither files nor corrections nor a paper copy is deleted by the reading, unless it was made by hand or
  is a book of Calibre. One with missing files stays until the user removes it.
- Deleting an entry deletes its missing files with it, so that they do not wait in To sort; this is done by the code. The
  database leaves its other files without an entry and deletes the placements that name it.

## placements

What the user decided about a folder or a file: `library_id`, `path` (both the key), `choice` (`entry`, `single` or
`left_out`), `entry_id` (for `entry`). It is stronger than the layout. Undoing deletes it.

- When a placed folder is gone and its known files were all found again below one other folder, the placement moves there.
- What waits in To sort is not stored: it is each topmost folder outside the layout that has files without an entry and no
  placement, and each single file for which the layout has no place.

## Reading

1. Walk the folder and compare. Changed files get a new identity; gone files are matched with new ones, else they get
   `missing_since`.
2. File everything by placements and layout, in one transaction. From here on it can be found.
3. Read the facts of files that are `waiting` or were read by an older version of the reader, each stored by itself, so
   that a stop loses nothing. A file of a kind without a reader is `read` and says nothing.
4. Join books of equal author and title, store the time and the fingerprint.

Steps 1 and 2 store nothing until all is compared, and then in one transaction with the row of the library locked, which
also deletes empty entries. A file or folder that is there but cannot be read, such as one without the right to it, is
neither new nor missing. An entry is found again by its known files, the missing ones included.

A file that is damaged or locked is `unreadable` until it changes or the version of the reader rises. One that cannot be
opened or read in step 3, as when a disk goes away, stays `waiting` for the next reading and counts into `skipped_files`.

A tab or track that is one file and nothing else takes title and person from it, each by itself, and what the file does not
say from the layout. `guessed` is false only when the file says all that is shown: the title, and the person if there is one.
Every other entry keeps its names; what its files say stays with the files.

## What each user may reach

Every query takes the user and reaches rows with that owner or none. Changes need the owner, or an administrator when
there is none. An administrator reaches a library of another user only through its row in `libraries` and counts of its
files.

## Export

`library.json` in the archive: the libraries of the user, their entries with corrections, files as paths, and placements.
Shared libraries are not in it.
