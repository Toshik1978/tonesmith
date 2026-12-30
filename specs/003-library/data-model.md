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
| `shared_by`, `shared_at` | who confirmed the right to share, and when; empty for the library of a user; a check asks for the time when there is no owner |

States: `new` → `reading` → `ready`; from any state a reading that cannot open the folder leads to `unreachable`, another
failure to `failed`. A folder is unreachable, too, when its path no longer leads to itself below a root, or when it holds no
file although files of it were there, as an unmounted disk leaves it; a Calibre library when its database is gone or busy.
Neither changes files or entries. A reading that is stopped puts the state back. No state keeps the next reading from
running.

- A change of audience files the library anew: its entries, those that are set aside included, their corrections and its
  placements are deleted, in the same transaction, with the row of the library locked. So nothing private that was joined
  to one of its books or written about it becomes visible to others. An entry that stays when the library is disconnected
  (next point) stays here, too, with its owner and without the files of this library. The rows of
  missing files are deleted, whoever gets the library, so that nobody learns the names of what was removed before; one
  that comes back is a new file. All others, also those of a library that cannot be reached, keep their rows and what
  they say, and are filed for the new owner by the layout, without the disk.
- Disconnecting deletes the files and placements of the library, and every entry that has files of it, or is a book of
  its Calibre, and has no file of another library, corrections included. An entry stays when it also has files of another
  library, when files of another library can go back to it once a decision about them is taken back, or when it was added
  by hand. The database deletes the files and placements; the entries are deleted by the code, in the same transaction.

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
| `entry_id` | the entry that holds the file; empty while it waits in To sort, when it is left out, and for a file that is nothing by itself ([layout](./contracts/README.md#layout-of-a-folder)) |
| `left_out` | a decision leaves the file out: it has no entry, does not wait and is not found by the search. Stored for the search; the decision is in `placements` |
| `former_entry_id` | the entry that the file had when a first decision about it took it out; empty while no decision is about it |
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
  that the [layout](./contracts/README.md#layout-of-a-folder) gives a book or course, or that a decision is about.
- A book is read with its e-book files and with the PDFs directly in its folder, not in a subfolder; missing ones count.
  Its folder is here the one that the layout or a `new` decision made the book. A PDF that was joined to the book, by its
  folder or by itself, came with it and is not the book. A book without any file to read is a paper book; `paper` matters
  only when there is one.
- An entry with more than one file, missing ones included, can only be corrected to a book or a course; one with a single
  file may be any kind.
- An entry that has no files, and to which none can [go back](#placements), is deleted by the reading with its
  corrections, unless it was made by hand or is a book of Calibre. One with missing files stays until the user removes it,
  or until the library gets another audience, which forgets its missing files.
- A user deletes a book that they added by hand, or an entry of which no file is there. Deleting an entry deletes its
  missing files with it, so that they do not wait in To sort; this is done by the code. The database leaves its other files
  without an entry and deletes the placements that name it; the code files these files anew in the same transaction, with
  the rows of the libraries locked in the order of their IDs.

## placements

What the user decided about a folder or a file: `library_id`, `path` (both the key), `choice` (`new`, `entry`, `single` or
`left_out`), `entry_id` (for `new` and `entry`). It is stronger than the layout. Undoing deletes it.

| `choice` | Effect on the files that it counts for |
|---|---|
| `new` | they are a new book or course; which of the two is the `kind` of its entry. It is named after the folder or file like one in the layout, and `guessed` |
| `entry` | they are joined to a book or course, as it is shown, of the same owner |
| `single` | each stands for itself and is titled by its own name, not by its folder; a tab or track by what it says itself. E-books and files of kind `other` get no entry and are found by name |
| `left_out` | they have no entry, do not wait and are not found; their rows stay |

- For a file the decision about itself or about the nearest folder above it counts, and without one the layout. Any folder
  or file with known files can be decided about.
- A decision, and undoing it, files the files that it is or was about anew, in one transaction with the row of the library
  locked and without the disk. Those that a nearer decision is about stay as they are. Missing files go along when they had
  an entry; others stay without one.
- The first decision about a file keeps the entry that the file had in `former_entry_id`, and further ones do not change
  that. When no decision is about the file any more, it goes back there, and the field is emptied. So the entry has its
  corrections, its paper copy and what was joined to it as before.
- An entry without files that is the former entry of one is set aside: it is in no answer (search, words for misspelt
  queries, entry, joining) but the [export](#export) until a file comes to it. Only a decision that joins files to it
  still names it. It is deleted when its last such file goes: with its library, with a deleted entry, or by the next
  reading. The view `entries_set_aside` lists these entries.
- Any other entry that a decision leaves without files is deleted with its corrections, unless it was made by hand or is
  a book of Calibre. A decision that names it goes too: a new book whose files all got decisions of their own is no
  more. With corrections or a paper copy on it, the decision is refused and nothing changes, until the user says that
  they want it.
- A file that is an entry by itself before and after a decision keeps that entry with its corrections; only what was read is
  said anew.
- Deciding `new` again about the same path keeps the entry, and changes its kind if the other one is chosen.
- A placement goes with its folder or file when that is renamed or moved ([below](#renamed-and-moved-files)).
- What waits in To sort is not stored: it is each topmost folder outside the layout that has files without an entry and
  without a decision that counts for them, and each such file for which the layout has no place. Missing files do not wait.

## Reading

1. Walk the folder and compare. Changed files get a new identity; gone files are
   [matched with new ones](#renamed-and-moved-files), else they get `missing_since`.
2. Move the placements of what was renamed, then file everything by placements and layout, then delete empty entries, all
   in one transaction. From here on it can be found.
3. Read the facts of files that are `waiting` or were read by an older version of the reader, each stored by itself, so
   that a stop loses nothing. A file of a kind without a reader is `read` and says nothing.
4. Join books of equal author and title, store the time and the fingerprint.

Steps 1 and 2 store nothing until all is compared, and then in one transaction with the row of the library locked, which
also deletes empty entries. A file or folder that is there but cannot be read, such as one without the right to it, is
neither new nor missing. A book or course is found again by its known files, the missing ones included. Of several whose
files lie in its folder it is the one with the name of the folder. A single tab or track there is none of them, nor is a
book that still has files in a folder of its own name.

A file that is damaged or locked is `unreadable` until it changes or the version of the reader rises. One that cannot be
opened or read in step 3, as when a disk goes away, stays `waiting` for the next reading and counts into `skipped_files`.

A tab or track that is one file and nothing else takes title and person from it, each by itself, and what the file does not
say from its place. An entry that is made later, by a decision, takes them from what is stored of the file. `guessed` is false only when the file says all that is shown: the title, and the person if there is one.
Every other entry keeps its names; what its files say stays with the files.

### Renamed and moved files

- A gone file and a new one are the same when their identity occurs once on each side
  ([research](./research.md#3-recognising-a-renamed-file)). Gone are the files that are not at their path, also those missing
  since an earlier reading, and those at whose path there is another content now; that content counts as new. So files can
  exchange their names. A file with new content that matches nothing, at a path whose own file did not move, has changed
  in its place and keeps its row and entry.
- A matched file keeps its row with `id`, facts, entry and former entry; path, size, time and kind change. Its facts are
  read only if they are older than the reader, or when no reader could read it under its old ending.
- When it takes the path of a file that is gone, the row of that file is deleted, with a placement about it. Its entry is
  deleted, too, when it is left empty and no file can go back to it.
- A placement about a file goes with the file. One about a folder goes along when no file is there any more and
  those of its files that were found again, at least one, are all below one other folder, at the same paths. Files that
  were deleted meanwhile do not hold it back; they are missing. It stays when that folder has files that were known before, as these were not decided about, or a placement of its own that
  stays.
- For a matched file a move is like making or undoing a decision, and so it is for a missing one that comes back after a
  placement moved. Into the folder of another placement: its entry becomes the former one, unless there is one, and the
  placement files it. Out of a placement, with no other: it goes back to its
  former entry; without one it keeps the entry that it has, and one that was left out is filed by the layout. So a file that
  is moved alone out of a joined folder can leave the book. Files that move with their placement keep everything.
- Such a move never leaves an entry with corrections or a paper copy without files, if it would be deleted then. Its files
  remember that entry in place of an earlier former one, which is lost if nothing else has it. Without a placement they so
  stay in it. A book made by hand or of Calibre needs no file: files that leave it go back to their former entries.
- After a reading a file that is there is `left_out` exactly when a `left_out` placement counts for it, and it has the entry
  of a `new` or `entry` placement that counts for it.
- Without a placement before and after, it keeps its entry wherever it is. Only when the layout has it in a book or course
  that other files have, and all files of its own entry go so and nothing was corrected or noted on that, it goes there, and
  its old entry is deleted.
- An entry that is one file is named anew from the new path and what the file says. A book or course is named anew when all
  of its folder went to one other folder without a book of its own, or when its `new` placement moved, if it is a book or
  course with the title and person of the old name: it gets kind, title and person of the new one. This holds for one that is set aside, too. Corrections stay.
- A missing file goes back to its former entry only once it is there again.

## What each user may reach

Every query takes the user and reaches rows with that owner or none. Changes need the owner, or an administrator when
there is none. An administrator reaches a library of another user only through its row in `libraries` and counts of its
files.

## Export

`library.json` in the archive has the libraries of the user, their entries and their placements; `docs/DATA-EXPORT.md`
describes every field. Nothing of a shared library is in it, for administrators either.

- Entries are as they are shown, with which fields are corrected. One that is set aside is among them, so that no
  correction is missing. Each has the files that would go back to it: those whose `former_entry_id` names it while they
  are not in it. A decision also remembers the entry of a file that it leaves there; that file is only one of its files.
- Files are named by library and path, with size and `missing_since`; those without an entry are listed with their library.
- Not in it: the contents of files, their `identity`, what they say about themselves, and where a library is on the server.
