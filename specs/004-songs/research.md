# Research: Songs

## 1. How songs follow the files

- **Decision**: before songs of a user are read, their songs and attachments are compared with the places of the files
  that they may see, by a pure function. When nothing differs, which is nearly always, nothing is written. Else the
  comparison is repeated under a lock for that user, and the difference is stored.
- **Rationale**: the places change by a reading, a decision in To sort, a move, another audience, a disconnected library
  and a new account that sees a shared library. One comparison where songs are read covers all of them and cannot be
  forgotten in one. It reads one short row for each file below `Songs`.
- **Alternatives considered**: doing it in each of those places, for every user who sees the library, is more code in
  the most delicate part of the Library. A job leaves a time in which a file is there and its song is not. Deriving songs
  by a query without storing them gives no address to a song and no place for its links.

## 2. Which song a place belongs to

- **Decision**: the place gives artist and title: `Songs/<artist>/<title>`, a folder or a file without its ending. Names
  are compared without regard to upper and lower case and to how accents are encoded. A place belongs to the song that
  was made of it, or else to the song that shows this name.
- **Rationale**: a tab, a track and a sheet of one song often say different titles in themselves; the names of the
  folders are what the user gave on purpose, and are the same for all of them.
- **Alternatives considered**: grouping by what the files say makes two songs of one folder. Comparing names loosely
  ("The Placeholders", "Placeholders") joins songs that are different, without a question.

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

- **Decision**: the body of the request is the file (`application/octet-stream`), its name is in the query. The operation
  is left out of the limit of bodies, of the rule that bodies are JSON and of the validation of the body, and has a limit
  of 500 MB of its own. The deadline for reading moves on with each part, as it does for sending.
- **Rationale**: nothing is held in memory or written elsewhere first. The checks against requests from other sites do
  not depend on the type of the body. The validator would read the whole body into memory.
- **Alternatives considered**: `multipart/form-data` needs a parser with limits of its own and gives nothing for one file.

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
whatever device it comes; a second store would split what they own.
