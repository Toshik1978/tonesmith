# Research: Songs

## 1. How songs follow the files

- **Decision**: before songs of a user are read, their songs and attachments are compared with the places of the files
  that they may see, by a pure function. When nothing differs, which is nearly always, nothing is written. Else the
  comparison is repeated under a lock for that user, and the difference is stored.
- **Rationale**: the places change by a reading, a decision in To sort, a move, another audience, a disconnected library
  and a new account that sees a shared library. One comparison where songs are read covers all of them and cannot be
  forgotten in one. It reads one short row for each file of a song, and one for each decision.
- **Alternatives considered**: doing it in each of those places, for every user who sees the library, is more code in
  the most delicate part of the Library. A job leaves a time in which a file is there and its song is not. Deriving songs
  by a query without storing them gives no address to a song and no place for its links.

## 2. Which song a place belongs to

- **Decision**: the place gives artist and title: `Songs/<artist>/<title>`, a folder or a file without its ending. Names
  are compared without regard to upper and lower case and to how accents are encoded. In a folder that its user sorts as
  one song, the folder gives the title and its first tab the artist. A place belongs to the song that was made of it, or
  else to the song that the user gave this name. Elsewhere the tabs only name the song of their place: they say what it
  shows, as long as no other song has that name.
- **Rationale**: a tab, a track and a sheet of one song often say different titles in themselves; the names of the
  folders are what the user gave on purpose, and are the same for all of them. A tab mostly says title and artist better
  than the name of a downloaded file does, and a wrong one spoils only a name that way: whatever tabs say, no file, note
  or link goes to another song.
- **Alternatives considered**: grouping by what the files say makes two songs of one folder, makes songs of exercises,
  and loses tracks that say nothing. A place that is made of what its tabs say moves files between songs whenever a name
  is also that of another song. Comparing names loosely ("The Placeholders", "Placeholders") joins songs that are
  different, without a question.

## 3. Search

- **Decision**: songs get a search column like that of entries. The words of a query are split, and mistyped words
  replaced, by the code that the Library has, whose known words now include those of songs. Songs and entries are two
  requests of the page. An entry in the results names the songs of the user that have it, and the page leaves out those
  of the songs that it shows.
- **Rationale**: both parts treat a word alike, and the Library keeps its paging and its rules.
- **Alternatives considered**: one query over both needs one order for different things, and a second cursor.

## 4. Writing a file

- **Decision**: through `os.Root`: create `.tonesmith-<uuid>.part` in the folder of the song, write, sync, give it the
  rights of the folder without the right to execute, then `Root.Link` to the final name and remove the first name. When
  the name is taken, `Link` fails, and the next name is tried: `lead (2).gp`. A new folder gets the rights of the one that
  it lies in. Folders that are there are used, compared as in section 2; a link in the place of a folder is refused.
- **Rationale**: a hard link appears whole and never replaces a file, also when another program makes the same name at
  that moment; a rename would replace it. A name with a dot at its beginning is ignored by every reading. Without the
  rights of the folder, the owner of the folder could not change or delete what was added. Tried on 2026-12-31 with
  Go 1.27: a taken name is `fs.ErrExist` and its file stays as it was.
- **Alternatives considered**: creating the final name at once shows a half-written file to a program that syncs the
  folder. `renameat2` with `RENAME_NOREPLACE` is not in the standard library and leaves `os.Root`.
- **Several disks**: both names are in the same folder, so the link never leads from one file system to another, however
  many disks and mounts the server has. The first name is gone a moment later; no file stays linked.
- **Limit**: a file system without hard links, such as exFAT and some network shares, cannot be used for this. That is
  tried when an administrator allows adding, and said then.
- **Left over**: a stopped service can leave a `.part` file. A reading of a library that accepts files removes those
  that are older than a day.

## 5. An added file in the database

- **Decision**: after it has its name, the file is stored, filed, asked for its facts and attached to its song in one
  transaction under the lock of the library, with the functions of a reading. When that fails, the file stays, and the
  next reading finds it.
- **Rationale**: a reading that runs at the same time compares with what it listed before and neither loses the file nor
  stores it twice, as the path is unique.
- **Alternatives considered**: starting a reading and waiting for it takes seconds, and the attachment to a song with a
  corrected title needs its own step anyway.

## 6. Uploading

- **Decision**: a file is sent in parts of at most 20 MB. A first request says library, name and size as JSON and is
  refused when the file could not be added; then each part is the body of a request (`application/octet-stream`), with its
  offset in the query. The parts are written into the unfinished file as they come, and what is known of an upload is in
  the memory of the service. The operation of a part is left out of the rule that bodies are JSON and of the validation
  of the body, and has a limit of its own. The deadline for reading moves on with each read, as it does for sending.
- **Rationale**: a proxy can limit the size of a request, some to 100 MB, and nobody can raise that there; 20 MB is what
  the operation of section 7 takes, so a proxy needs one limit. A connection that breaks costs a part of the file and not
  all of it. Nothing is held in memory or written elsewhere first. The checks against requests from other sites do not
  depend on the type of the body. The validator would read the whole body into memory.
- **Limit**: after a stop of the service the file is sent from the beginning, and behind a balancer with several instances
  a client has to stay with one.
- **Alternatives considered**: one request for the whole file, which such a proxy refuses. The progress in the database,
  or the tus protocol, goes on after a stop, too, at the price of a table or a dependency; a file of 500 MB can be sent
  again. A file for each part, put together at the end, takes twice the space. `multipart/form-data` needs a parser with
  limits of its own and gives nothing for one file.

## 7. Title and artist before a file is stored

- **Decision**: the page sends a `.gp` or `.mp3` file of at most 20 MB to an operation that answers what the file says
  and keeps nothing. For any other file the title is proposed from the name.
- **Rationale**: only these two say the artist of a song reliably, and their readers are ToneSmith's own and bounded.
  Reading them in the browser would be the same reader a second time in another language.
- **Alternatives considered**: storing the file first and asking then writes into the folder before the user confirmed
  the name of the place. PDFs are not read here: their author is not the artist, and their reader needs much memory.

## 8. Search sites

- **Decision**: a user's list is one value, stored whole; without it the three of the start count. An address holds
  `{query}`, for artist and title, and may hold `{kind}`, for what is missing: "guitar tab", "backing track" or "guitar
  lesson", by default "guitar tab". The browser puts them in, encoded.
- **Rationale**: a general search needs to be told what is looked for, a site for tabs does not. The list is short and is
  always shown and changed as a whole.
- **Start**: Ultimate Guitar `https://www.ultimate-guitar.com/search.php?search_type=title&value={query}`, Songsterr
  `https://www.songsterr.com/?pattern={query}`, Google `https://www.google.com/search?q={query}+{kind}`. The first and
  the last were opened on 2026-12-31 and gave results; Songsterr refuses a request without a browser, and
  was opened in one.

## 9. Constitution

Amendment 1.3.0, a widening of principle III. "ToneSmith MUST NOT write to it" becomes: "ToneSmith MUST NOT change, rename,
replace or delete anything that is in it, but for its own unfinished files and folders that it made for them and that are
still empty. It MAY add a new file there, with the folders that the file needs, when a user adds one, and only to a folder
of that user for which an administrator allowed it." Reason: the folder is where the user wants every file of theirs, from
whatever device it comes; a second store would split what they own. The first bullet, by which ToneSmith is the master copy
of what users upload, got the exception that follows from it: "but for a file they add to a connected folder".

## 10. Measured speed

Measured on 2026-12-31 with the finished feature. SC-005 is met on this machine with a margin: of the second that it
allows, the start page took at most 160 ms in the browser, and the results at most 523 ms after the last key, of which
300 ms are the pause that the page waits.

**Machine**: that of the [Library](../003-library/research.md#10-measured-speed), with PostgreSQL 19 and the service set
up as there, and other programs running (load 1.4 to 4.0).

**Data**: 10,000 made-up files in two libraries, 7,047 of the user and 2,953 shared. 4,261 of them are 2,000 songs of
377 artists, with one to 40 songs each and one to four files a song; the others are exercises, tracks, books and
courses. Then what a user does: 300 songs made by hand, 500 links, 200 entries attached, 300 notes, 100 songs corrected,
40 deleted, and 60 entries detached.

### On the server

From the request to the last byte of a page of 50, over HTTP on the same machine, signed in; in ms, 30 requests after 11
to warm up (after 5 for several at once, timed to the end of the last). The statistics of the tables were fresh.

| Request | Median | Slowest |
|---|---|---|
| Songs: first page | 41.1 | 45.3 |
| Songs: second page | 42.6 | 47.7 |
| Songs: last page | 41.4 | 48.7 |
| Songs opened last | 39.0 | 44.9 |
| One song | 40.9 | 45.2 |
| One entry of the Library | 38.5 | 43.1 |
| Start page: songs and those opened last at once | 46.7 | 50.5 |
| Five start pages at once | 92.2 | 100.2 |
| Five different searches at once, songs and Library each | 174.0 | 225.8 |

| Search | Songs: median | slowest | Library: median | slowest | Both at once: median | slowest |
|---|---|---|---|---|---|---|
| A common word, 130 songs | 42.5 | 50.1 | 11.0 | 11.7 | 44.4 | 56.5 |
| A word of one song | 41.3 | 48.5 | 5.1 | 6.7 | 43.0 | 58.4 |
| Two words | 41.2 | 48.6 | 18.0 | 23.4 | | |
| One letter | 42.9 | 47.9 | 24.7 | 28.2 | | |
| A common word with a typing error, 139 songs | 125.4 | 149.8 | 92.6 | 100.4 | 130.5 | 201.0 |
| Two words, both with an error | 123.8 | 169.6 | 99.6 | 120.5 | | |
| A word without a hit | 120.7 | 130.1 | 88.5 | 110.5 | 123.8 | 141.2 |

### Following the files

| What changed | Median | Slowest |
|---|---|---|
| Nothing, the comparison alone, 30 times | 40.5 ms | 61.0 ms |
| All 2,000 songs are new, the comparison and storing alone, 12 times | 284 ms | 301 ms |
| The same as the first request for songs after the reading, once, before the correction below | 287 ms | |
| The folder of an artist with 38 to 40 songs was renamed, the first request for songs, 6 times | 107 ms | 116 ms |

- Nearly all of the time of a request for songs is the comparison, which reads each file below `Songs`.
- With folders that are sorted as songs, a library of 20,000 files with 200 decisions, 50 of them for one song each: the
  query took 125 ms and the whole comparison of its 12,600 files of songs 210 ms, on a development computer.
- With 20,000 tabs below `Songs`, five for each of 4,000 songs and all with names, a comparison that finds nothing new
  took about 250 ms on a busy development computer, against 200 ms when the folders alone gave the names.
- **Found and corrected**: when some small additions had been followed over one connection, the database kept a plan
  made for a list of ten. After six times 40 files, all others at once took 9.5 s, and 0.7 s with fresh statistics.
  Now each list is planned for its length, and both take 0.24 s.

### In the browser

The built app in Chromium with a script, five times each, in ms: from opening the address, or from the last key, to the
frame in which the lists are drawn.

| What | Computer: median | slowest | Phone, 360 px: median | slowest |
|---|---|---|---|---|
| Start page, nothing cached | 147 | 160 | 148 | 153 |
| Start page, opened again | 96 | 100 | 100 | 105 |
| A common word | 398 | 433 | 402 | 442 |
| A word of one song | 360 | 377 | 357 | 398 |
| An artist, 46 songs | 372 | 406 | 401 | 411 |
| A common word with a typing error, 139 songs | 493 | 517 | 482 | 523 |
| A word without a hit | 453 | 474 | 441 | 442 |

The songs are shown together with the results of the Library. As that costs little, it stays.

### What this does not say

- No slow connection and no real phone was measured: the phone is a narrow window on the same computer.
- The database had its tables in memory and `fsync` off, and the files lay in a file system in memory.
- One user worked at a time. Adding a file was not measured.
- Nothing was measured while a library was being read, nor right after a start of the service.

The generator and the scripts are not kept. To repeat it, write such files, connect the two folders through the API and
time the requests named here, with nothing else beside it.

## 11. Time to the tab, to a site and to add a file

SC-001 to SC-003 hold by this estimate. As for the [Library](../003-library/research.md#11-time-to-find-and-to-play),
**no person was timed**: the steps were counted, and the time of the app was measured on 2026-12-31, in Chromium with a
script, five times each, on an emulated phone of 360 px. The allowance is the same: 2 s to find and press a control,
0.5 s for each letter and 3 s to read a list or page.

| Signed in, from the start page | Steps | App, slowest | With the allowance |
|---|---|---|---|
| SC-001: the tab of a song is downloaded | tap the search, type "long", tap the song, tap the tab | 1.1 s | 16 s of 20 |
| SC-002: the results of a site for a title that is not there | type, tap the site: one tap of the two allowed | 1.0 s | no limit |
| SC-003: a tab is in the folder and on the page of its song | tap the search, type "long", tap the song, tap "Add a file", tap the field, choose the file, tap "Add file" | 1.3 s | 25 s of 30 |

- 0.3 s of each are the pause that the page waits after the last letter. The sites were answered by the script.
- The service ran on the same computer, with a few songs and files of 0.2 MB. A slow connection, a real phone and its
  own choice of a file were not measured.
