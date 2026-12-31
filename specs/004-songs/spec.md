# Feature Specification: Songs

**Feature Branch**: `004-songs`

**Created**: 2026-12-31

**Status**: Draft

**Input**: User description: "I remember a song and want to play it. ToneSmith shows me the tab that I have or helps me to
find one, and keeps what I found with the song."

## User Scenarios & Testing *(mandatory)*

Roles are those of the [Library](../003-library/spec.md): a **user** has an account, an **administrator** manages the
instance, the **operator** installs it and decides which folders of the server it can see.

A player remembers a song and wants to play it. They look for it by name in their own tabs, then on two sites for tabs,
then with a general search. The best find is a file for their tab program, downloaded or bought; otherwise they play
from the tab on the site. A new file reaches their folder only by a detour over the computer, so it is easily lost
between the downloads, and the next time the search on the web begins again.

This feature builds the section Songs, which becomes the start page. The Library stays as it is, with one addition: a
file can be added to a folder from the app, when its administrator allows it.

### User Story 1 - I get from a title to my tab (Priority: P1)

The user opens the app, types a part of the title, and opens the song. Its page shows everything that they have for it.
Songs that lie in the documented layout are there without any work.

**Why this priority**: It is the reason for the feature, and it helps on the first day with the files that are there.

**Independent Test**: Connect a folder with made-up songs in the documented layout, type the title of one, and download
its tab and play its track from the page of the song.

**Acceptance Scenarios**:

1. **Given** a folder in which "Long Road" by "The Placeholders" has a tab, a track and a sheet, **When** it has been
   read, **Then** there is one song with these three, without a question.
2. **Given** songs, **When** the user opens the app, **Then** they see the songs that they opened last and, below them,
   all songs by artist.
3. **Given** songs, **When** the user types a part of a title or an artist, or mistypes a letter, **Then** the song is
   found.
4. **Given** the page of a song, **When** the user picks something on it, **Then** a tab is downloaded, a track or video
   plays, and a PDF opens, as in the Library.
5. **Given** a tab that lies among exercises, **When** the folder is read, **Then** it does not become a song.
6. **Given** a song of another user, **When** the user searches or opens its address, **Then** they learn nothing about
   it, not even that it exists.

---

### User Story 2 - What I do not have is one tap away (Priority: P1)

The song is not there, or it has no tab or no track. The app offers the sites where the user searches, with title and
artist filled in. What they find there and want to use in place, they keep as a link.

**Why this priority**: The user often starts on the web today. Without this, the start page helps only with what they own.

**Independent Test**: Type a title that nobody has, open a search site from there, create the song, add a link to it, and
open the link from the page of the song on a phone.

**Acceptance Scenarios**:

1. **Given** a title without a match, **When** the user has typed it, **Then** buttons for their search sites are shown
   and a tap opens the site with that title searched.
2. **Given** a title without a match, **When** the user picks "New song", **Then** there is a song with that title, to
   which an artist can be given.
3. **Given** a song without a track, **When** its page opens, **Then** it says that a track is missing and shows the
   search sites beside it, with title and artist filled in.
4. **Given** the address of a tab on a site, **When** the user adds it to the song as a tab, **Then** the song has a tab,
   and one tap opens it at the site.
5. **Given** the settings, **When** the user adds, changes, orders or removes a search site, **Then** the buttons follow.
6. **Given** an address that is not one of the web, such as one that would run a script, **When** the user enters it as
   a link or a search site, **Then** it is refused.

---

### User Story 3 - A new file goes straight to its song (Priority: P1)

The user has downloaded or bought a tab, on the phone or the computer. They add it on the page of the song, and it lies
in their own folder on the server, where everything else of theirs is.

**Why this priority**: The file is the best find, and the detour it takes today is where it gets lost.

**Independent Test**: Allow adding for a folder, add a tab to a song from a phone, and look at the folder on the server.

**Acceptance Scenarios**:

1. **Given** a folder for which adding is allowed, **When** the user adds a file to "Long Road" by "The Placeholders",
   **Then** it lies in the place that the layout has for this song, byte for byte, and is on the page of the song at once.
2. **Given** a file of the same name in that place, **When** the user adds another one, **Then** the first is unchanged
   and the second gets a name of its own.
3. **Given** a folder that a program copies elsewhere while a file is being added, **When** the adding is interrupted,
   **Then** no part of the file is ever there under a name that looks finished.
4. **Given** a folder for which adding is not allowed, **When** the user opens a song, **Then** "Add a file" is not
   offered, and links can still be added.
5. **Given** an administrator, **When** they allow adding for a folder of one user, **Then** the app says first what
   ToneSmith will and will not do there, and tells them at once when it has no right to write there.
6. **Given** a tab that names its title and artist, **When** the user adds it on the start page, **Then** both are filled
   in for them to check, and with one confirmation there is a song with the file in it.
7. **Given** a shared folder or a Calibre library, **When** the administrator looks at it, **Then** adding is not offered.

---

### User Story 4 - I put songs together myself (Priority: P2)

Some real songs lie among packs of exercises, one tab holds several songs, and a course or a book has a lesson about a
song. The user makes a song of the first, and attaches the others to the songs that they belong to.

**Why this priority**: The layout finds most songs. This is for the rest, and for what is wrong.

**Independent Test**: Make a song of a tab from a pack, attach one tab to two songs and a book to one of them, correct a
title, and read the folder again.

**Acceptance Scenarios**:

1. **Given** a tab, track, video or document in the Library, **When** the user picks "Make it a song", **Then** there is
   a song with its title and artist that has it, or it is added to the song of the same title and artist.
2. **Given** a tab with several songs, **When** the user attaches it to each of them, **Then** it is on all their pages
   and once in the Library.
3. **Given** a book or course in the Library, **When** the user attaches it to a song, with a note such as "page 42",
   **Then** the page of the song leads to it and shows the note.
4. **Given** a song whose title or artist was corrected, **When** the folder is read again, **Then** the correction and
   everything attached are kept.
5. **Given** something that was attached to a song, **When** the user detaches it, **Then** it stays in the Library and
   does not come back to the song by itself.
6. **Given** a song, **When** the user deletes it, **Then** its links are gone, its files are untouched and still in the
   Library, and it does not come back by itself.

### Edge Cases

- Two songs have the same title and different artists: they are two songs, and lists always show the artist.
- The same song lies in two folders of a user, or its artist is written in other upper and lower case: it is one song.
- An artist is written in two ways ("The Placeholders", "Placeholders"): there are two songs. The user attaches the
  things of one to the other and deletes the first.
- A song has several tabs: all are listed under the names of their files, with the tuning where it is known.
- A file of a song is moved or renamed: it stays with its song. When the folder of a song is renamed, the song follows,
  with its links, and shows the new name unless its tabs name it or the user corrected it.
- A tab names its song otherwise than before, or a second one disagrees with it: the song stays, and shows another name.
- The tabs of two folders say the same title and artist: they stay two songs, each with the names of its folder.
- The files of a song are deleted: they are shown as missing, as in the Library. When the user removes the last of them
  there, a song that was made of a place and that the user never changed goes, too; any other stays.
- A song has no artist: it is listed under "No artist". A file cannot be added before it has one, as the place needs it.
- Title or artist hold characters that a name of a folder cannot have, or that would lead to another folder: the place
  gets a safe name, and the song keeps its own.
- A file that is added on the start page says nothing of its title or artist: the title is proposed from its name, and
  the user types the artist.
- The added file is of a kind that a song cannot have, empty, or larger than the limit: it is refused with the reason.
- The disk is full or not mounted, or the right to write is gone: the user is told that nothing was added.
- A library is disconnected or no longer shared: its files leave the songs. Links and the songs that the user made stay.
- A search site is without a place for the title in its address: it is refused, with an example of a right one.
- A user's account is deleted: their songs, links and search sites go; files that they added stay in the folder.

## Requirements *(mandatory)*

### Functional Requirements

**Songs**

- **FR-001**: A song MUST have a title and MAY have an artist. It belongs to one user and MUST NOT be visible to any
  other, administrators included.
- **FR-002**: What lies in the place of the documented layout for songs MUST become a song of each user who may see it,
  without an action. So MUST what is in a folder that its user sorts as songs by artist, which is read like that place,
  or as one song, which is named after the folder and has the artist that its first tab says. The place alone tells
  which song a file is of. The tabs of a place only name its song, unless it is one song or the user named it: title and
  artist are those that they say, each by itself. What no tab says, or two say differently, comes from the names of the
  place, and so do both when another song has the name that the tabs say. Before a folder is sorted, the app MUST ask
  whether the artists are one folder further down when the tabs of at least two songs name as their artist what would be
  the title. The nearest decision counts, also in the place for songs: what is sorted otherwise there is no song.
  Nothing else becomes a song by itself.
- **FR-003**: There MUST be one song for the same artist and title, regardless of upper and lower case, in all libraries
  of the user.
- **FR-004**: A user MUST be able to add a song by its title, correct title and artist, and delete a song. Neither
  changes a file.
- **FR-005**: Entries of the Library of every kind MUST be attachable to songs, one entry to any number of songs, and
  detachable again. An attached entry MAY have a short note.
- **FR-006**: What the user corrected, attached, detached or deleted MUST survive every later reading.

**Finding**

- **FR-007**: The app MUST open on Songs, which MUST come first in the navigation.
- **FR-008**: Before a search, the page MUST show the songs that the user opened last, at most five, and all songs in
  the order of artist and title.
- **FR-009**: A search MUST find songs by title and artist, by the beginning of a word and with a typing error, by the
  rules of the Library. It MUST show below them the entries of the Library that match and belong to none of the songs
  shown: with the name of its song when it has one, else with "Make it a song" when it is of a kind that can become one.
  Below these stand the search sites and "New song".
- **FR-010**: Lists of songs MUST say which kinds of things each song has.

**The page of a song**

- **FR-011**: The page MUST show everything that the song has, by kind: tab, track, video, document, book, course and
  link, and open, play or download it as the Library does. A missing file MUST be shown as missing.
- **FR-012**: The page MUST say when the song has no tab, no track or no lesson, and show the search sites there. A video,
  a book and a course count as a lesson.

**Links**

- **FR-013**: A user MUST be able to add, change and delete links of a song. A link has an address, a kind (tab, track,
  lesson or page) and MAY have a name. It counts as a thing of its kind.
- **FR-014**: Only addresses of the web MUST be accepted for links and search sites. They MUST open outside of ToneSmith,
  without telling the other site from which page the user came.

**Search sites**

- **FR-015**: Each user MUST have a list of search sites in their settings, each with a name and an address with a place
  for the search words. It MUST start with Ultimate Guitar, Songsterr and Google, and the user MUST be able to add,
  change, order and remove sites.
- **FR-016**: ToneSmith MUST NOT itself contact a search site or the site of a link: it does not sign in, read results
  or copy a tab.

**Adding files**

- **FR-017**: Adding files MUST be off for every library until an administrator allows it for that one. It MUST be
  possible only for a plain folder of one user, and end when the folder gets another audience.
- **FR-018**: Only the user of the folder MUST be able to add files to it, and only to a song with a title and an artist.
  With several such folders, they choose one.
- **FR-028**: A user MUST be able to add one file from the start page, too. Title and artist are proposed from what the
  file says, else from its name; the user confirms or corrects them before anything is stored. The file goes to the song
  of that title and artist, which is created when there is none.
- **FR-019**: An added file MUST be stored byte for byte in the folder that the song has, below `Songs` or where a
  folder is sorted as songs, and else in the place that the layout has for it, under its own name. When that name is
  taken, it gets another one. It MUST NOT go where it would be of another song. One case is left: the place of a song
  can have no artist, as that of a file directly in `Songs`. The folder is then made from the names that the song shows,
  which count as given by the user from then on. It makes a second song when it cannot be called exactly so, or when
  these names are corrected again.
- **FR-020**: ToneSmith MUST NOT change, rename, replace or delete any file or folder in a connected folder, but for
  the unfinished files that it made itself and folders that it made for them and that are still empty. This holds
  against a program that writes to the folder at the same time, too.
- **FR-021**: A file that is not complete MUST NOT be there under its final name or any name that the Library takes for a
  file. What an interrupted adding leaves behind MUST be cleaned up.
- **FR-022**: An added file MUST be on the page of its song and in the Library at once, and MUST belong to that song
  after every later reading, even if the song has a corrected title.
- **FR-023**: Only files of the kinds tab, track, video and document MUST be accepted, up to 500 MB each. Their content
  is as untrusted as that of any other file in a library.
- **FR-024**: Allowing adding, and ending it, MUST be recorded with who did it and when, as other changes of libraries
  are. A library for which adding is not allowed MUST still work when ToneSmith has no right to write there.

**Everything else**

- **FR-025**: The export of a user's data MUST include their songs, what is attached, the notes, links and search sites.
- **FR-026**: Titles, artists, addresses and names of files MUST NOT appear in the log of the service.
- **FR-027**: The public documentation MUST say how songs come to be, how to allow adding, what the operator must change
  for it, and what ToneSmith does and does not do in such a folder.

### Key Entities *(include if feature involves data)*

- **Song**: a title and an artist of one user, whether it came from a place in a library, and when it was last opened.
- **Attachment**: that an entry of the Library belongs to a song, with a note, or that the user detached it.
- **Link**: an address with a kind and a name, of one song.
- **Search site**: a name and an address with a place for the search words, in the order that the user gave.
- **Library** (from before): gets whether files may be added to it.

## Clarifications

### Session 2026-12-31

- Q: How is a downloaded file added for a song that is not there yet? → A: Also from the start page: title and artist are
  read from the file, the user checks them, and the song is created with the file in it (FR-028).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: From the start of the app, a user has the tab of a song that they own on their phone within 20 seconds.
- **SC-002**: From a title that they do not have, a user is at the results of a search site with two taps after typing.
- **SC-003**: A user adds a tab from their phone to a song within 30 seconds, and it is in their folder on the server.
- **SC-004**: In a folder that follows the layout, every song in its place is a song in the app without an action, and
  nothing from another place is.
- **SC-005**: The start page and results appear within one second with 2,000 songs and libraries of 10,000 files.
- **SC-006**: After any use of ToneSmith, every file that was in a connected folder before is byte for byte what it was,
  and the folder holds nothing new but the files that the user added and their folders.
- **SC-007**: No user can see, find or change a song, link or search site of another user.

## Assumptions

- The user opens a downloaded tab in the tab program of their phone or computer. Handing it to the cloud of an amplifier
  stays a step by hand.
- A folder may be kept the same on several computers by a program that copies in both directions. That program, not
  ToneSmith, carries an added file further.
- The operator gives ToneSmith the right to write to a folder outside of the app; read-only stays what the documentation
  recommends for all other folders.
- Users without a folder on the server have songs and links, but cannot add files. Storing their files is on the
  [roadmap](../../docs/ROADMAP.md), as are the catalogue of courses, rigs and notes.
- A bought tab is the user's own to keep; ToneSmith does not check licences.
- One principle of the constitution changes with this feature: ToneSmith may add new files to a connected folder for
  which an administrator allowed it, and still changes and deletes nothing there.
