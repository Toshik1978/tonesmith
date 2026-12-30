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
  both sides.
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
  misspelt words with them 26 ms. No extension of PostgreSQL and no table of words is needed. `simple` treats all
  languages alike; prefixes find most plurals.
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
