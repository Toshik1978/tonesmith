# Library

How the Library works: how to lay out your folders, connect them, sort what ToneSmith could not place, and share a
folder with everyone on the instance.

The Library makes your tabs, books, courses, backing tracks and videos searchable, and plays or opens them in the
browser. The files stay where they are, in folders of the server. ToneSmith only reads them: **it never writes, renames,
moves or deletes anything in a connected folder.** What you change in the app is kept in its database.

The search looks in titles, persons, descriptions and names of files and folders, and the beginning of a word is enough.
When no word begins with what you typed, it forgives a typing error in a whole word of a title, a person or the name of
a file or folder, though not in a word with a digit or of fewer than three letters. A word that only a description has
must be typed as it is written.

## Prepare the folders

ToneSmith tells what a file is by where it lies and what it is called. A folder with this layout needs no sorting by
hand:

| Folder | What belongs there | What it becomes |
|---|---|---|
| `Songs/<artist>/<title>` | The tabs, sheets, tracks and videos of a song: one file, or a folder with several | Each file is an entry with the title and the artist of the song. |
| `Books/<author> - <title>` | A folder for each book with everything that came with it, or a single PDF or e-book | One book, with all files in its folder, at any depth. |
| `Courses/<teacher> - <title>` | A folder for each course | One course, with all files in its folder, at any depth. |
| `Tracks` | Backing tracks, in folders as you like | Each file is an entry. |
| `Exercises` | Tabs, sheets and tracks to practise with, in folders as you like | Each file is an entry. |

An example, with what becomes of each folder and file on the right:

```text
Songs/
  The Placeholders/
    Blue Door.gp                      Tab: Blue Door (The Placeholders)
    Long Road/
      lead.gp                         Tab: Long Road (The Placeholders)
      without guitar.mp3              Track: Long Road (The Placeholders)
      sheet.pdf                       Document: Long Road (The Placeholders)
Books/
  Ann Example - Evening Chords/       Book: Evening Chords (Ann Example)
    Evening Chords.pdf
    CD/
      01 Slow.mp3
      02 Fast.mp3
  Ann Example - Scales.pdf            Book: Scales (Ann Example)
Courses/
  Bob Sample - Rhythm/                Course: Rhythm (Bob Sample)
    exercises.pdf
    Week 1/
      1 Counting.mp4
Tracks/
  Blues/
    Shuffle in A.mp3                  Track: Shuffle in A
Exercises/
  Warm-up.gp                          Tab: Warm-up
  sounds.zip                          found by its name only
From the old laptop/                  To sort
  riff.gp
_ideas.txt                            ignored
```

- The five folders at the top have these English names; upper and lower case do not matter. You need only those that you
  use.
- The name of a book or course is split at the first ` - `, a hyphen with a space on each side. Without one, all of it
  is the title.
- A file or folder whose name begins with an underscore or a dot is ignored, with everything in it. Use that for what
  ToneSmith should not see. Links to other files or folders are ignored too.
- Tabs in the format `.gp` and `.mp3` tracks can hold a title and an artist of their own. For a file that is an entry by
  itself, those win over the names of the file and its folders. The app marks what it took from names alone with
  "Guessed from the name".

### Kinds of files

The ending of the name decides, in upper or lower case:

| Kind | Endings |
|---|---|
| Tab | `.gp`, `.gpx`, `.gp5`, `.gp4`, `.gp3`, `.gtp`, `.ptb`, `.tg` |
| Track | `.mp3`, `.wav`, `.flac`, `.ogg`, `.opus`, `.m4a`, `.aac`, `.wma`, `.aif`, `.aiff` |
| Video | `.mp4`, `.m4v`, `.mov`, `.webm`, `.mkv`, `.avi`, `.wmv`, `.mpg` |
| Document | `.pdf`, `.txt`, `.doc`, `.docx`, `.png`, `.jpg`, `.jpeg`, `.musicxml`, `.mxl` |
| E-book | `.epub`, `.mobi`, `.azw3`, `.fb2`, `.djvu` |
| Other file | Everything else |

### What does not fit

Nothing gets lost: every file that is not ignored and that ToneSmith can read is found by its name, unless you leave it
out yourself.

- **It waits under To sort.** This happens to any other folder at the top, as one item however much is in it, to a file
  at the top, and to a tab, track, video or document that lies directly in `Books` or `Courses`. A PDF directly in
  `Books` is a book, as is an e-book; directly in `Courses` both wait.
- **It is found by its name only.** An e-book in `Songs`, `Tracks` or `Exercises`, and any other file in the five
  folders that is not part of a book or course, such as an archive, gets no entry and does not ask to be sorted.

## Connect a folder

First the operator opens folders to ToneSmith: they are mounted into the container, read-only, and listed in
`TONESMITH_LIBRARY_ROOTS` ([Folders for the Library](DEPLOYMENT.md#folders-for-the-library)). Only these folders and
those below them can be connected.

Then an administrator opens **Settings**, **Libraries**, and there **Connect a folder**:

1. Go through the folders with **Open** and take one with **Choose**. Choose the folder that holds `Songs`, `Books` and
   the others, not one of these.
2. Give it a name, and say under **Who sees it** whose library it is: one user's, or that of
   [everyone](#share-a-library).
3. **Connect folder**. The first reading starts by itself.

A folder can be connected only once, and not inside or around another connected one. A user can have several libraries.
For several users, make a folder for each, side by side, and connect each for its user.

### What the administrator sees

The page shows of each library who sees it, its folder, when it was last read, how many files it has and how many files
or folders could not be read. It shows no name of a file. While choosing a folder to connect, though, the administrator
sees the names of the folders in it, which can be those of artists and books. The state is one of these:

| State | What it means |
|---|---|
| Waiting for its first reading | It was connected a moment ago. |
| Being read | A reading is running. |
| Ready | The last reading was complete. |
| Not reachable | The folder could not be opened, or was empty although it had files before. |
| The last reading failed | Something else went wrong; the log of the service says more. The next reading tries again. |

When **Could not be read** is not zero, ToneSmith most often has no right to read those files; a damaged or locked tab
counts too. **Refresh** loads the page anew; it does not read the folder.

### When it is read

Each library is read when the service starts and then every hour. **Read now** asks for a reading at once: use it after
you have added files. A reading looks only into files that are new or have changed.

- **You rename or move files or folders** within the library: their entries keep their corrections, and what you sorted
  stays sorted. ToneSmith recognises a file by its content, so do not change a file and its name between two readings.
  Of several files with the same content it cannot tell which one moved.
- **You remove files**: they are shown as "Missing", with their last place. When all files of an entry are gone, the
  entry stays with its corrections and comes back by itself when the files do. **Remove from the Library** on its page
  removes it for good: files that come back later are read as new ones. Before the next reading the app still offers
  such a file; when you play, open or download it, it says that the file is missing.
- **The folder cannot be reached**, because its disk is not mounted for example: nothing is taken for missing. Entries
  stay and can be searched, the app says that the library cannot be reached, and its files do not open until the folder
  is back.

### Disconnect a folder

**Disconnect** removes a library with its entries, all corrections made to them and everything that was sorted by hand.
This cannot be undone. The files in the folder stay as they are, and so do paper books added by hand and entries that
also have files of another library. **Rename** changes nothing but the name of the library.

## Sort and correct

**To sort** in the navigation shows how many folders and files wait. **Sort** asks what the folder or file is; the app
offers what fits:

| Choice | What happens |
|---|---|
| A new book, A new course | One entry, named after the folder or file, with everything in it. A single file can be a book when it is a document or an e-book, but not a course. |
| Belongs to a book or course | It is added to an entry that is there already, such as the tracks of a book you have on paper. |
| Keep the files as single entries | Each tab, track, video and document is found by itself. For a single file the choice says "Keep the file as a single entry". |
| Leave it out | Neither the Library nor the search shows it. |

New files in a folder that you sorted follow the same decision. **What was decided**, on the same page, lists your
decisions, each with **Undo**. The app asks before a decision or its undoing costs you a correction. If something was
filed by itself but not as you like, open its entry: **Sort differently** is under **Where it comes from**.

**Change** on the page of an entry corrects its kind, title, person and description. The correction stays when the files
are read again, and the form still shows what the files say, with **Use this** to go back to it.

A book needs no file: **Add a paper book** in the Library adds one that stands on your shelf. For a book that you have
as a file as well, tick **I own a paper copy** on its page.

## Share a library

A library belongs to one user, and no other user finds or opens anything in it. An administrator can share one with
every user of the instance: with **Everyone on this instance** when connecting it, or later with **Share with
everyone**.

**Whoever shares a library is responsible for having the right to share everything in it.** Most books, tabs and
recordings are protected by copyright, and owning a copy does not include the right to pass it on. ToneSmith asks the
administrator to confirm the right and cannot check it. Who confirmed it, and when, is shown with the library and
recorded in the security events.

- **Every user** finds, opens, plays and downloads everything in a shared library, and sees the names of its files and
  folders. Its entries carry the badge "Shared".
- **Only administrators** sort and correct what is shared. Everyone sees the result.
- **Of your own library** an administrator is shown only what [the page](#what-the-administrator-sees) has. But one who
  wants to can see everything in it, by connecting its folder anew for themselves or by signing in as you with a reset
  link, so put a private folder here only if you trust the administrators of your instance
  ([Security](SECURITY.md#what-an-administrator-can-reach)).

### What is lost when the audience changes

**Share with everyone** and **Stop sharing** read the library as if it were new to those who see it now, so that nothing
private goes along. This cannot be undone:

| | |
|---|---|
| Removed | All corrections of its entries, "I own a paper copy" among them, everything that was sorted by hand, and what was known of missing files. |
| Stays with its owner | Paper books added by hand, and entries that also have files of another library. They keep their corrections and lose the files of this library. |
| Unchanged | The files in the folder. |

So share a library before you put work into correcting it. If you removed files from the folder, use **Read now** and
wait for the reading before you share: until then their names are still listed.

**Stop sharing** asks whose library it becomes. Nobody else can open it from then on, but what somebody has downloaded
stays with them.

## Play, open, download

| In the browser | Endings |
|---|---|
| Plays in the app | `.mp3`, `.m4a`, `.aac`, `.ogg`, `.opus`, `.flac`, `.wav`, and the videos `.mp4`, `.m4v`, `.webm`, `.mov` |
| Opens in a new tab | `.pdf` |
| Is downloaded | Everything else, such as tabs and e-books |

**Download** gives you any file exactly as it is on the server. ToneSmith does not convert anything, so whether a track
or video plays also depends on your browser. If it does not, the player says so; download the file then.

## Limits

- Files get into the Library through the folder only. There is no upload.
- PDFs and e-books go by their names. ToneSmith does not read the title or the author in them, and does not search their
  text.
- So do tabs other than `.gp` and tracks other than `.mp3`.
- The player has no change of speed and no loop.
- One reading may take 30 minutes. If a very large folder on a slow disk needs longer, the library shows "The last
  reading failed", and the next reading tries again.
- A file whose name has characters that ToneSmith cannot read, as on files from very old systems, is not listed, only
  counted as one that could not be read. Rename it.

The [export of your data](DATA-EXPORT.md) holds your entries, corrections and decisions, and the names of the files, but
not the files. Back up the folders yourself: a backup of the database does not hold them.
