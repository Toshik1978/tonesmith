# Research: Library

Trials ran on 2026-12-29 against PostgreSQL 19 and a real collection of a few thousand files and e-books, multiplied
to 12,500 entries for the search. No name or content of that collection is in this repository.

## 1. Reading in place

- **Decision**: the operator names folders in `TONESMITH_LIBRARY_ROOTS`; an administrator connects a folder below one of
  them. Files are opened through `os.Root` for reading only, and links that lead out of a library are not followed.
  Reading a folder lists no link at all, also none that stays inside: what it leads to is listed where it lies, or is
  outside or ignored on purpose.
- **Rationale**: the owner's files already lie on the server and are maintained there. `os.Root` refuses to leave the
  folder, also when a link changes between the check and the opening. The documented mount is read-only.
- **Alternatives considered**: uploading in the browser gives a second copy and has to be repeated after each change. A
  helper program on the user's computer is one more program to build and to maintain. Both are on the roadmap for users
  without a folder on the server.

## 2. Noticing changes

- **Decision**: a job per library, once an hour, at start and on request. It walks the folder and compares path, size and
  time of change with what is stored. A Calibre library is skipped while `calibre.Fingerprint` is the same. The
  fingerprint is not stored when a file that Calibre names was missing or could not be read, as nothing in the database
  tells when it arrives.
- **Rationale**: walking a few thousand files took about a second. Watching the file system does not work on network disks and
  needs the walk as well.

## 3. Recognising a renamed file

- **Decision**: the identity of a file is the SHA-256 of its size and its first and last 64 KiB (up to 128 KiB,
  of the whole file). A file that is gone and a new one are taken for the same only when that identity is unique on
  both sides. Of several with one identity those are taken whose name is unique among them on both sides: a file that
  was added twice to a [song](../004-songs/spec.md) lies in one folder as `lead.gp` and `lead (2).gp`, and a new name of
  that folder would else leave both missing and make a second song.
- **Rationale**: a few thousand files took 1.2 s, against reading several gigabytes. The trial found one pair of different files with the
  same identity, so uniqueness is required; without it the old file is missing and the new one is new, which the user
  sees and can put right.
- **Alternatives considered**: a hash of the whole file reads every byte of every video. The inode changes on copying and
  on some network disks.

## 4. Search

- **Decision**: PostgreSQL full-text search with the configuration `simple` and prefix matching; every word of the query
  must match. A word that matches nothing is replaced by the closest words of the titles, persons and file names that the
  user may see. The distance is counted in Go, a swap of neighbours as one error: up to 1 for words of 3 and 4 letters, 2
  for 5 to 7, 3 from 8 on, and only the smallest distance found is used. Names rank first, then files,
  then descriptions, and in each the words that match whole before beginnings. An exact match cannot rank below a close
  one, as a close word is looked for only when the typed one matches nothing.
- **Rationale**: with 12,500 entries an exact search took under 1 ms, collecting the words 17 ms, and comparing eight
  misspelt words with them 26 ms; what the finished search takes is in [section 10](#10-measured-speed). No extension
  of PostgreSQL and no table of words is needed. `simple` treats all languages alike; prefixes find most plurals.
- **Alternatives considered**: trigrams (`pg_trgm`), the first idea, miss two swapped letters in a short word and missed a
  misspelt name with three wrong letters, which the distance found. A separate search engine is a second service, which
  the constitution excludes. A search by meaning needs an AI model for every text; the roadmap keeps it for the search
  inside books.

## 5. Facts from files

- **Decision**:
  - E-books, PDFs and Calibre: `github.com/Toshik1978/ebook` v0.1 (`ReadMetadata`, `ReadCover`, `calibre.List`). Its error
    kinds are matched; the texts of its errors can hold names and are never logged.
    - A failure of the disk is tried again by the next reading. Every other failure, a crash of the reader and a limit of
      one minute for a file included, means that the file is damaged or locked.
    - By estimate of the module a crafted file can take about 2.3 GB for one call. At most one is read at a time in the
      process, which `docs/SECURITY.md` names under what is not covered. A process of its own for each reading would bound
      it, and is more than an instance for a few trusted people needs.
    - Descriptions can hold HTML. `golang.org/x/net/html`, whose module is in the module graph anyway, takes it apart as
      a browser does; patterns of our own would let some of it through.
  - Tabs: `.gp` (Guitar Pro 7 and 8) is a ZIP with an XML file; title, artist and tuning come from there with the standard
    library, under a limit of size. The older `.gp3` to `.gpx` and files locked by their author are filed by name.
  - Tracks: title and artist from ID3v2 tags in MP3 files, with a small reader of our own. Other audio is filed by name.
- **Rationale**: in the collection more than nine of ten tabs are `.gp`, and few of these are locked. Nearly all tagged audio is MP3.
- **Alternatives considered**: `dhowden/tag` reads more formats but has no release and no change since April 2024.
  `go-taglib` carries a WebAssembly runtime for two text fields.
- The version of the readers is one number of our own version and that of the module, so that a new release of the module
  that reads more has the files read again.
- The version of the module is pinned; it needs no cgo, and its SQLite driver comes only with its package for Calibre. That
  driver makes the program about 6 MB larger, by 15 percent.
- The package for Calibre takes a path, not an open folder, and follows a link at `metadata.db`. So a link there counts as
  no library, looked at through `os.Root` before each call. An exchange in the moment between is left to the rule that
  everyone who can write to the folder is trusted; a crafted database could do worse
  ([security](../../docs/SECURITY.md#what-is-not-covered)).

## 6. Delivering files

- **Decision**: one operation returns a file, with ranges, by `http.ServeContent`. A short list of types is shown in the
  browser (common audio and video, PDF); anything else is an attachment of the type `application/octet-stream`. The type
  comes from the list, never from the file. The answer has the policy
  `default-src 'none'; media-src 'self'; frame-ancestors 'none'` and keeps `nosniff`. The write deadline of the server is
  extended while the file is being read.
- **Rationale**: in a trial, Chromium showed a PDF with the other headers of the service, already without `media-src`. It
  needs `media-src 'self'` to play audio and video that are opened at their own address: without it a WAV was blocked,
  with it it played. HTML and SVG are never shown, and the policy allows no script, so a file cannot run script in the
  app's origin. Firefox and Safari were not tried with a PDF; the quickstart has them.
- **Alternatives considered**: a PDF viewer inside the app is a large dependency for what every browser has.

- **Covers**: read from the file at each request, with an `ETag` of its stored identity. A stored copy would need room,
  clearing and a rule for each change of the files; a cover is asked for only on the page of one book.

## 7. Playing

- **Decision**: the `audio` and `video` elements of the browser with their own controls. One player in the app at a time.
- **Rationale**: play, pause and jumping, the keyboard and the lock screen of a phone come with them. The policy of the app
  allows media from its own origin already.

## 8. Filing by layout

- **Decision**: rules in code, a pure function from paths to entries, for the layout in [contracts](./contracts/README.md).
  An e-book and its companions in different libraries of one owner become one entry when author and title are equal
  without regard to case, accents and punctuation.
- Case and accents are taken away with `golang.org/x/text`, which was compiled in already through other modules. Marks are
  dropped only on Latin, Greek and Cyrillic letters, as elsewhere they are vowels or make another letter. The sharp in
  "C#" stays, and the flat in "B♭" counts as the letter in "Bb".
- The join is a placement like one of the user, marked `automatic`. So filing, moving, the audience and the export need no
  rules of their own, and separating is taking it back. An own table of joins would need all of them again.
- Books are compared in memory after one query. With 2,000 books and 10,000 files in two libraries that takes about 15 ms
  when none are equal, 80 ms when 1,000 pairs are joined already, and 3 s for the reading that joins these.
- **Alternatives considered**: guessing the meaning of any folder tree gives wrong answers that must be found first. An AI
  that files is on the roadmap.

## 9. Constitution

The feature needs amendment 1.2.0 before its first code. MINOR: what complied before still complies.

- Principle II, first point, gains: "An administrator may share a connected folder with every user of the instance after
  confirming that they have the right to share all of it; ToneSmith warns, records who confirmed it, and never claims to
  have checked it."
- Principle III, first two points: ToneSmith is the master copy of what users write and upload. "The files of a connected
  folder belong to that folder, which is their master copy: ToneSmith MUST NOT write to it, and keeps what the user adds
  about them apart."

## 10. Measured speed

Measured on 2026-12-30 with the finished feature. Both criteria are met on this machine with a wide margin. Of the
second that SC-003 allows, the slowest search for one or two words took 184 ms, while a library was being read, and the
worst case tried, twelve single letters, 494 ms. Of the 10 minutes of SC-004, the first reading of 3,000 files took
9.51 s. Times in seconds are rounded up.

**Machine**: a desktop processor of 2017 with 6 cores and 12 threads at 3.2 GHz, 64 GB of memory, NVMe disk, with
other programs running (load 1.1 to 3.3 at the start of a run). PostgreSQL 19 in a container with its default memory
settings, but `fsync=off`, as for all tests. The service ran as it does in production, with 10 connections, on a
database of its own.

**Files**: 10,000 made-up ones: half MP3 (7 of 10 with tags), a third `.gp`, and videos, PDFs, EPUBs and others; 1 in
50 tabs damaged. They make 5,003 entries: books and courses with up to 57 files, songs, single tracks, exercises, and
5 % outside the layout. Their names have 3,150 different words. Tracks and videos have the size of real ones but are
empty behind the tag, and all files lay in a file system in memory.

### Search (SC-003)

From the request to the last byte of a page of 50, over HTTP on the same machine, signed in; in ms, 30 requests after 11
to warm up. The statistics of the tables were fresh.

| Query | Own library: median | slowest | Shared, as a second user: median | slowest |
|---|---|---|---|---|
| No text, first page | 7.0 | 13.0 | 6.9 | 8.8 |
| No text, last page | 3.4 | 4.9 | 3.4 | 4.2 |
| No text, only books | 2.5 | 3.7 | 2.7 | 4.0 |
| A word with one hit | 15.1 | 18.7 | 17.8 | 26.9 |
| A word with more than 50 hits | 17.9 | 18.9 | 20.8 | 25.4 |
| The same with a typing error | 102.7 | 111.5 | 104.1 | 109.7 |
| Two words | 29.1 | 31.7 | 38.7 | 70.5 |
| Two words, both with an error | 113.5 | 139.7 | 121.5 | 134.5 |
| A common word | 22.4 | 26.4 | 27.7 | 30.4 |
| The same, only tracks | 21.5 | 31.5 | 26.8 | 30.8 |
| A word with 1,268 hits, first page | 25.6 | 27.9 | 29.9 | 34.9 |
| The same, last page | 23.6 | 26.1 | 27.3 | 43.3 |
| A word without a hit | 84.8 | 95.3 | 83.7 | 88.7 |
| One letter | 36.7 | 44.5 | 33.4 | 38.3 |
| Twelve single letters, the worst case tried | 406.6 | 493.6 | 404.8 | 435.6 |

- The very first requests after a new start of the service took 10.1 ms without a text, 51.4 ms with a word and
  113.3 ms with a typing error. The database had the tables in memory; after a start of its own it reads them from the
  disk first, which was not measured.
- Right after a first reading, in a run during which PostgreSQL came to analyse the tables, the median of a search was
  up to twice as long: 31.1 ms for the word with more than 50 hits (slowest 47.2), 123.9 ms with the typing error
  (slowest 133.4), and 145.2 ms for two misspelt words (slowest 167.9).
- A typing error costs 76 to 79 ms for collecting the known words, whatever the word is. The query that finds the file
  of a result that is one file (`ListSingleFiles`) takes 0.42 to 0.49 ms a page.

### Reading (SC-004)

A first reading is timed from connecting the folder to the state "ready", a later one from asking for it. Both include
the wait for the job.

| Reading | Time |
|---|---|
| First, 3,000 files | 9.51 s in both runs; the first entries were found after 2.4 and 2.5 s |
| First, 10,000 files | 29.7 to 31.5 s in nine runs; the first entries were found after 7.6 and 7.7 s in the two watched |
| 10,000 files without a change | 0.48 to 0.56 s in eight readings |
| 10,000 files after 10 new, 5 changed and 5 removed ones and a renamed book folder | 0.74 s, once |

What has been read is found while the reading runs, in two steps. First all files are listed and identified, and stored
at once with the names of their places: before that, nothing is found. Then each file is asked what it says, by path,
and that is found at once: of three words that only the tags of one file each have, the search found them after 8.2,
21.8 and 29.7 s of the 29.9 s of one run. The slowest of these searches took 184 ms.

### Large shapes

The limit of a reading is 30 minutes, that of a request one minute.

| Shape | Time |
|---|---|
| First reading of 10,000 tracks in one folder outside the layout | 27.5 s |
| Keeping these as single entries (a request) | 5.9 s; taking it back 1.1 s |
| First reading of one book folder with 1,000 tracks | 8.0 s |
| First reading of one book folder with 2,000 tracks | 25.9 and 26.1 s |
| Sharing a library of 10,000 files (a request) | 4.3 to 7.0 s |
| Taking it back (a request) | 4.2 to 5.1 s; 11.1 and 11.2 s for the first time in the two runs that did it right after sharing |

That the first time takes so much longer is presumably due to statistics of the tables that are out of date: it took
4.2 s in the run that had them renewed, and searches made, between the two. The plans of the queries were not looked at.

A book folder costs the square of its files, as each file that is read names the book anew from all of them. By this a
folder of more than 15,000 files would, by estimate, reach the limit; real books and courses have some hundreds at
most, so it stays.

### What this does not say

- The files were small in what is read of them and lay in memory. A slow or network disk was not measured. The margin is
  a little less than 0.2 s for each file: with 3,000 files, 10 minutes are reached only when opening and reading one
  takes that long. On such a disk the first step takes longer, too, and with it the time until anything is found.
- Large PDFs and e-books take longer to read than the made-up ones; at most a minute each.
- With `fsync` on, as in production, each file with a reader waits for the disk once more. Such a write took a
  median of 0.93 ms on the NVMe disk, which by estimate adds 3 s to 3,000 files and 9 s to 10,000.
- The way to the browser, the drawing of the page and the 0.3 s that the page waits after the last letter typed come on
  top of the times of the search.

### Repeating it

The measuring code is not kept. It was a throwaway test beside those of `internal/app`, which start the whole service on
a database from `testutil.MigratedDatabase`: it writes the files, connects the folder through the API, asks
`GET /admin/libraries` for the state and `GET /library/entries` for the results, and times each request to its last
byte. Run it without the race detector and with nothing else beside it.

## 11. Time to find and to play

SC-001 and SC-002 hold by this estimate. **No person was timed**: the steps were counted and the time of the app was
measured on 2026-12-30, in Chromium with a script, five times each. The allowance for the person is 2 s to find and press
a control, 0.5 s for each letter and 3 s to read a list or page.

| From the start of the app, signed in | Steps | App | With the allowance |
|---|---|---|---|
| SC-001, on a computer: an e-book by its topic ("setup", only in the description) or by its author with two letters swapped ("Smaple") | press the search, type, press the book, press the file | 0.6 s | 16 s |
| SC-002, on an emulated phone of 360 px: track 25 of 40, in the second folder of a paper book | tap the search, type "evenings", tap the book, tap the folder, tap the track | 0.8 s | 22 s |

- Of the time of the app, 0.3 s are the pause that the page waits after the last letter.
- The service ran on the same computer, with 58 made-up files. With 10,000 such a search takes up to 0.2 s longer
  ([above](#search-sc-003)). A slow connection was not measured, nor was a real phone.
- By a topic, a book is found only when its title, its person, its description or the name of a file or folder has the
  word.
- In a folder with hundreds of tracks scrolling takes longer. The search finds a track by the name of its file, too.
