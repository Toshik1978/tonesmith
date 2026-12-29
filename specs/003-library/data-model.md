# Data Model: Library

Migration `00004_library.sql`. IDs are UUIDs, times `timestamptz`. "Owner" is the user whose deletion deletes the row; an
empty owner means shared with everyone.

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
| `last_read_at`, `fingerprint` | of the last complete reading |
| `shared_by`, `shared_at` | who confirmed the right to share, and when; a check asks for the time when there is no owner |

States: `new` → `reading` → `ready`; from any state a reading that cannot open the folder leads to `unreachable`, another
failure to `failed`. A Calibre library is unreachable, too, when its database is gone or busy. Neither changes files or
entries.

- A change of audience files the library anew: its entries, corrections and placements are deleted, in the same transaction.
  So nothing private that was joined to one of its books or written about it becomes visible to others.
- Disconnecting deletes the files and placements of the library, and every entry that has no file left, corrections
  included. A book that also has files of another library, or was added by hand, stays with the rest.

## files

| Field | Notes |
|---|---|
| `id`, `library_id` | goes with the library |
| `path` | relative, forward slashes; unique in the library; a check keeps it inside |
| `size`, `modified_at` | as at the last reading |
| `identity` | 32 bytes, [research](./research.md#3-recognising-a-renamed-file) |
| `kind` | `tab`, `track`, `video`, `document`, `ebook` or `other` |
| `title`, `person`, `tuning` | what the file itself says; empty when it does not |
| `facts_state` | `waiting`, `read` or `unreadable` |
| `missing_since` | empty while the file is there |
| `entry_id` | the entry that holds the file; empty while its folder waits in To sort |
| `search` | generated from path, title and person |

## entries

| Field | Notes |
|---|---|
| `id`, `owner_id` | the owner of its libraries; empty for a shared one |
| `kind` | `book`, `course`, `tab`, `track`, `video` or `document` |
| `title`, `person`, `description` | what was read or taken from names |
| `guessed` | whether title and person come from a name and not from a file |
| `own_kind`, `own_title`, `own_person`, `own_description` | the corrections; empty: none. What is shown is the correction, or else what was read |
| `paper` | the user says that they own a paper copy |
| `by_hand` | a paper book added without a file; always has an owner |
| `calibre_uuid` | the book in Calibre, unique with its library |
| `cover_file_id` | where the cover is read from |
| `search` | generated from title, person and description, shown and read |

- A book without an e-book file is a paper book; `paper` matters only when there is one.
- An entry that was not made by hand and has neither files nor corrections is deleted by the reading. One with missing
  files stays until the user removes it.

## placements

What the user decided about a folder or a file: `library_id`, `path` (both the key), `choice` (`entry`, `single` or
`left_out`), `entry_id` (for `entry`). It is stronger than the layout. Undoing deletes it.

- When a placed folder is gone and its known files were all found again below one other folder, the placement moves there.
- What waits in To sort is not stored: it is each topmost folder outside the layout that has files without an entry and no
  placement.

## Reading

1. Walk the folder and compare. Changed files get a new identity; gone files are matched with new ones, else they get
   `missing_since`.
2. File everything by placements and layout, in one transaction. From here on it can be found.
3. Read the facts of files that are `waiting`, each stored by itself, so that a stop loses nothing.
4. Join books of equal author and title, delete empty entries, store the time and the fingerprint.

A file whose reading fails is `unreadable` until it changes or the version of the reader rises.

## What each user may reach

Every query takes the user and reaches rows with that owner or none. Changes need the owner, or an administrator when
there is none. An administrator reaches a library of another user only through its row in `libraries` and counts of its
files.

## Export

`library.json` in the archive: the libraries of the user, their entries with corrections, files as paths, and placements.
Shared libraries are not in it.
