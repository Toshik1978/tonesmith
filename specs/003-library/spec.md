# Feature Specification: Library

**Feature Branch**: `003-library`

**Created**: 2026-12-29

**Status**: Draft

**Input**: User description: "Find everything I own. ToneSmith reads the folders on the server where my books, courses,
tabs, tracks and videos already lie, shows each book and course with everything that belongs to it, and finds any of it
by a search."

## User Scenarios & Testing *(mandatory)*

Roles: a **user** is anybody with an account, administrators included. An **administrator** manages the instance. The
**operator** installs it and decides which folders of the server it can see.

A player has paid for more material than they can keep in their head, and it lies in several places. Two real cases
lead this feature. Somebody sets up their guitar and does not find the two books about it that they own: the e-books lie
in one place, the disc that came with one of them in another. And somebody practises from a paper book and does not find
the tracks and videos that belong to it.

This feature builds the section Library. Pages for songs came after it, with [Songs](../004-songs/spec.md).

### User Story 1 - I find what I own (Priority: P1)

An administrator connects a folder of the server to a user's account. The user opens the Library, types what they
remember, and finds the book, course, tab, track or video.

**Why this priority**: It is the reason for the feature. Even with nothing sorted, one search over all folders is better
than looking through them.

**Independent Test**: Connect a folder with made-up books, tabs and tracks, and search for each by title, by person, by
a word of its description and with a typing error.

**Acceptance Scenarios**:

1. **Given** a connected folder, **When** its first reading has ended, **Then** every file that is not ignored can be
   found by its name.
2. **Given** an e-book whose title does not hold the word "setup" but whose description does, **When** the user searches
   for "setup", **Then** the book is among the results, and the result says that the description matched.
3. **Given** a book by "Jane Example", **When** the user searches for "Exmaple", **Then** the book is found.
4. **Given** results of several kinds, **When** the user picks one kind, **Then** only entries of that kind are listed.
5. **Given** a library of another user, **When** the user searches or opens an address of one of its entries, **Then**
   they learn nothing about it, not even that it exists.
6. **Given** a user without any library, **When** they open the Library, **Then** the page says that an administrator
   connects folders and offers to add a paper book, and an administrator is led to where folders are connected.

---

### User Story 2 - A book has everything that belongs to it (Priority: P1)

A user opens a book and sees on one page how they can read it, on paper or as files, and what came with it: tracks,
videos, sheets, a disc. A course has the same kind of page.

**Why this priority**: Both cases that lead this feature fail because nothing connects a book with its parts.

**Independent Test**: Connect an e-book library and a folder with the companion files of one of its books and of a paper
book, and open both books.

**Acceptance Scenarios**:

1. **Given** a folder in the documented layout for a book, **When** it is read, **Then** there is one entry for the book,
   with its author and title, that holds all files of the folder in the order of their names, numbers counted as numbers.
2. **Given** an e-book in one library and its companion files in another library of the same user, **When** author and
   title are the same, **Then** they are one book without a question.
3. **Given** the same with a slightly different title, **When** the user joins the two, **Then** they are one book from
   then on, also after the next reading.
4. **Given** a book without a file to read it, **When** its page opens, **Then** it is shown as a paper book, with its
   companion files.
5. **Given** a book with hundreds of tracks in subfolders, **When** its page opens, **Then** the tracks are grouped by
   subfolder, and the user reaches a given one without paging through all of them.
6. **Given** a paper book without any file, **When** the user adds it by hand with a title, an author and a
   description, **Then** the search finds it by each of them, and files can be joined to it later.

---

### User Story 3 - I listen and look without leaving (Priority: P1)

With the paper book open on the desk, the user taps the track of the exercise on their phone and hears it. A video plays
and a PDF opens in the same way. Anything else is downloaded for the program that opens it.

**Why this priority**: A track of twenty seconds that must first be downloaded and opened elsewhere will not be used.

**Independent Test**: On a phone and on a computer, play a track and a video, jump within both, open a PDF, download a
tab file.

**Acceptance Scenarios**:

1. **Given** a book with tracks, **When** the user taps one, **Then** it plays, and they can pause it and jump within it.
2. **Given** a playing track, **When** it ends, **Then** nothing else starts by itself, and the next track is one tap
   away.
3. **Given** a long video, **When** the user jumps to its middle, **Then** it goes on from there without being loaded
   as a whole first.
4. **Given** a tab file, an e-book or a disc image, **When** the user picks it, **Then** it is downloaded under its own
   name, byte for byte.
5. **Given** a track or video in a format that the browser cannot play, **When** the user picks it, **Then** the page
   says so and offers the download.

---

### User Story 4 - I correct what was filed wrongly (Priority: P2)

What does not follow the layout waits in the section To sort. The user says what a folder is, joins it to a book, or
leaves it out. They also correct a title or a person anywhere in the Library. Their files stay as they are.

**Why this priority**: Search works without it, but old folders never follow one layout completely.

**Independent Test**: Connect a folder that does not follow the layout, sort it, change files on the disk, and check that
every correction still holds.

**Acceptance Scenarios**:

1. **Given** a folder outside the layout, **When** the user opens To sort, **Then** it is one item, not one for each of
   its files, with what lies in it.
2. **Given** such an item, **When** the user makes it a book or a course, joins it to an existing one, keeps its files
   as single entries, or leaves it out, **Then** it no longer waits, and the choice can be undone.
3. **Given** a corrected title, **When** the folder is read again, **Then** the correction stays, and the user can go
   back to what the files say.
4. **Given** any correction, **When** the folder on the server is compared before and after, **Then** nothing in it has
   changed.
5. **Given** a folder that holds different things, **When** the user opens it, **Then** they see what it and
   each part of it count as, and can sort each part by itself, also when the folder was sorted before.

---

### User Story 5 - The Library follows my folders (Priority: P2)

A user copies a new pack into their folder, or tidies it up. The Library follows by itself.

**Why this priority**: A catalogue that has to be told about each change is soon wrong.

**Independent Test**: Add, change, rename, move and delete files, and watch the Library.

**Acceptance Scenarios**:

1. **Given** a new file, **When** at most an hour has passed, **Then** it is in the Library without an action.
2. **Given** an administrator who does not want to wait, **When** they ask for a reading, **Then** it starts at once.
3. **Given** a file or folder that was renamed or moved within a library, **When** it is read again, **Then** its
   entry, its corrections and what it was joined to are kept.
4. **Given** a deleted file, **When** the folder is read again, **Then** the entry is shown as missing, with its last
   place, until the user removes the entry or the file comes back.
5. **Given** a folder that cannot be reached, such as a disk that is not mounted, **When** a reading is due, **Then**
   nothing becomes missing; the library is shown as not reachable, with the time of the last good reading.

---

### User Story 6 - Everybody on the instance gets a shared library (Priority: P3)

An administrator keeps openly licensed tabs in a folder of their own and connects it as shared. Every user finds them
next to their own material.

**Why this priority**: It gives new users something to find on the first day, but the feature is complete without it.

**Independent Test**: Share a library, look at it as two other users, stop sharing it.

**Acceptance Scenarios**:

1. **Given** an administrator who chooses to share a library, **When** they do so, **Then** a warning says that every
   user will be able to open and download everything in it and that they are responsible for having the right to share
   it, and nothing is shared before they confirm that.
2. **Given** a shared library, **When** any user searches, **Then** its entries are among the results, marked as shared.
3. **Given** a shared library, **When** a user who is not an administrator opens an entry, **Then** they can play and
   download but not correct it.
4. **Given** a library that is no longer shared, **When** another user searches, **Then** its entries are gone at once.

### Edge Cases

- A tab, PDF or e-book that is damaged or claims to be something else is still listed by its name, and the reading of
  the rest goes on.
- The same file lies in two places: both places are kept, and nothing is deleted or merged by itself.
- One tab file that holds many songs is one entry. Splitting it is left to the songs.
- A track whose tags name the publisher as the artist: the user corrects it; the name of the file is searched anyway.
- A link inside a connected folder that leads out of it is not followed.
- Two people edit the same shared entry: the later change wins.
- A file name in any script or with unusual characters is shown and downloaded unchanged.
- A file is being copied while the folder is read: it is complete in the Library after the next reading.
- A file is deleted and another one gets its name, as when tracks are numbered anew: the renamed one keeps its entry. The
  deleted one is not shown as missing, and its entry goes with it when it has no other file.
- A file disappears between the search and the tap: the page says that it is missing.
- A user's account is deleted: their libraries, entries and corrections go from ToneSmith; the files on the server stay.
- A library changes from one user to everyone, or back: it is filed anew, and the corrections in it are gone, so that
  nothing private is shared with it. The warning says so.
- A folder inside another connected one is refused, so that no file has two owners.

## Requirements *(mandatory)*

### Functional Requirements

**Connected folders**

- **FR-001**: An administrator MUST be able to connect a folder of the server as a library, with a name and its
  audience: one user, or everyone on the instance.
- **FR-002**: Only folders inside those that the operator has opened to ToneSmith MUST be offered and accepted.
- **FR-003**: ToneSmith MUST NOT change, move or delete anything in a connected folder, and MUST work when it has no
  right to write there. It adds a file only as [Songs](../004-songs/spec.md) allows (FR-017 to FR-024 there).
- **FR-004**: An administrator MUST be able to connect the library of the e-book program Calibre and to choose the tag of
  the books to take. Titles, authors, descriptions and formats come from there.
- **FR-005**: An administrator MUST be able to disconnect a library, after a warning that its entries and corrections go
  and the files stay.
- **FR-006**: Administrators MUST see for each library its state, the time of the last reading, the number of files,
  and how many could not be read. This view MUST NOT show names of files of another user's library.

**Reading**

- **FR-007**: Each library MUST be read by itself at least once an hour, and at once when an administrator asks.
- **FR-008**: A renamed or moved file or folder MUST keep its entry, corrections and joins as long as its content is the
  same. A file whose content changed in the same place MUST keep them too.
- **FR-009**: A file that is gone MUST be shown as missing until the user removes the entry, or until the library gets
  another audience, which forgets it. A library that cannot be reached MUST NOT make its files missing.
- **FR-010**: Files and folders whose names begin with an underscore or a dot MUST be ignored in a plain folder. In a
  Calibre library they count, as Calibre makes such names itself.

**Filing**

- **FR-011**: The kinds of entries MUST be book, course, tab, track, video and document. A book and a course hold files;
  each of the others is a file.
- **FR-012**: ToneSmith MUST file by a documented layout of folders: one place each for songs by artist and title, books
  by author and title, courses by teacher and title, tracks, and exercises. The recommended layout MUST be in the public
  documentation, with an example.
- **FR-013**: Title, artist and tuning of a tab, title and artist of a track, and title and author of an e-book or PDF
  MUST be taken from the file where it has them, and else from the folder and the name of the file. A PDF in the place of
  a song keeps the title and artist of the song, as its author is not the artist.
- **FR-014**: What is only guessed from a name MUST be told apart from what a file says.
- **FR-015**: A folder that does not follow the layout MUST wait in the section To sort, whose number of waiting items
  stands beside its name. Its files MUST be found by the search meanwhile.
- **FR-016**: The user of a library, and administrators for a shared one, MUST be able to correct title, person and kind,
  to join a folder or file to a book or course and separate it again, and to leave a folder out. Every correction MUST
  survive later readings and MUST be reversible.
- **FR-017**: A book MUST be shown as a paper book when it has no file to read it with. The user MUST be able to say that
  they own a paper copy as well.
- **FR-030**: A user MUST be able to add a paper book by hand, with a title and, if they like, an author and a
  description, and to change and delete it. It belongs to that user alone and needs no library.

**Finding**

- **FR-018**: One search MUST cover titles, authors, artists, teachers, descriptions, names of files and names of
  folders, in all libraries that the user may see and in the books that they added by hand.
- **FR-019**: The search MUST find a word with one typing error in it, two swapped letters included, and more errors in
  a long word. It MUST rank an exact match above it. This holds for a whole word of three letters or more, without a
  digit, in a title, a person or a name of a file or folder, when no word that the user may see begins with what was
  typed; a word that only a description has is found as it is written. The words in titles and artists of the user's own
  [songs](../004-songs/spec.md) count among those that the user may see.
- **FR-020**: Results MUST show the kind, the title, the person and why they matched, and MUST show a book or course
  once, with the matching file named, rather than each of its files.
- **FR-021**: The user MUST be able to narrow results by kind, and to browse without a search.

**Opening**

- **FR-022**: Tracks and videos MUST play in ToneSmith with play, pause and jumping. There is no change of speed, no loop
  and no display of tabs.
- **FR-023**: PDFs MUST open in the browser. Every file MUST be downloadable byte for byte.
- **FR-024**: No file from a library may run script in ToneSmith or reach the user's session.

**Privacy and responsibility**

- **FR-025**: The library of one user MUST NOT be visible to any other user. Administrators connect it, and
  the app shows them its contents only if it is theirs. What they can still reach by managing accounts and folders MUST
  be documented.
- **FR-026**: Before a library is shared, the administrator MUST confirm that they have the right to share everything in
  it. ToneSmith MUST NOT claim to have checked that. Who confirmed it and when MUST be recorded.
- **FR-027**: Names and contents of files MUST NOT appear in the log of the service.
- **FR-028**: The export of a user's data MUST include their entries and corrections, and name the files without
  including them.

**App**

- **FR-029**: Library and To sort MUST appear in the navigation. Until the songs are built, the app MUST open on the
  Library, and Songs MUST NOT be listed.

### Key Entities *(include if feature involves data)*

- **Library**: a connected folder, with a name, a type (plain folder or Calibre), an audience and the state of its last
  reading.
- **File**: something that lies in a library, with its place, size, identity by content, and whether it is missing.
- **Entry**: what the user finds: a book, course, tab, track, video or document, with title, person and description. A
  book or course has files, possibly from several libraries of the same user, and may exist on paper.
- **Correction**: what a user changed about an entry or the filing, kept apart from what was read.

## Clarifications

### Session 2026-12-29

- Q: Can a paper book without any files be added? → A: Yes, by hand (FR-030).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A user finds a book they own and opens or downloads it within 30 seconds, knowing only its topic or its
  author's name with a typing error.
- **SC-002**: From the start of the app, a user plays a given companion track of a paper book within 30 seconds, on a
  phone.
- **SC-003**: Results appear within one second in libraries of 10,000 files.
- **SC-004**: The first reading of 3,000 files is done within 10 minutes, and what has been read can be found meanwhile.
- **SC-005**: In a folder that follows the layout, at least 95 % of the files are filed without a correction.
- **SC-006**: After any use of ToneSmith, a connected folder is byte for byte what it was, but for files that its user
  added to [songs](../004-songs/spec.md).
- **SC-007**: After a folder has been reorganised, every correction is still in place.
- **SC-008**: No user can see, find or open anything of another user's library.

## Assumptions

- The user's files lie on the server that runs ToneSmith, or on a disk that it reaches. Users without that wait for
  storing files on the server, which is on the roadmap.
- The rearranging of an existing folder into the layout is done by its owner, outside of ToneSmith.
- An e-book is read in the reading program of the user; ToneSmith offers the download.
- A disc image is one file: it can be downloaded, and what is inside is neither listed nor played.
- Title and artist of a tab are read from files of Guitar Pro 7 and later. Older ones, and those that their author
  locked, are filed by name.
- What is inside a book is not searched yet; its description is.
- Several users can each have several libraries. One folder belongs to one library.
- Two principles of the constitution change with this feature: a connected folder, not ToneSmith, holds the master copy
  of its files, and an administrator may share a library with the instance.
