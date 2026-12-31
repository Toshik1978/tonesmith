# Library

How the Library works: how to lay out your folders, connect them, sort what ToneSmith could not place, and share a
folder with everyone on the instance.

The Library makes your tabs, books, courses, backing tracks and videos searchable, and plays or opens them in the
browser. The files stay where they are, in folders of the server. **ToneSmith never changes, renames, moves or deletes
one of your files.** It makes new ones only when you [add a file to a song](SONGS.md#add-a-file), in a folder for which
an administrator [allowed it](#allow-adding-files). What you change in the app is kept in its database.

What lies in the folder `Songs`, or in a folder that you [sort as songs](#a-folder-with-songs), also becomes a song with
a page of its own: [Songs](SONGS.md) says how that works.

The search looks in titles, persons, descriptions and names of files and folders, and the beginning of a word is enough.
When no word begins with what you typed, it forgives a typing error in a whole word of a title, a person or the name of
a file or folder, though not in a word with a digit or of fewer than three letters. The titles and artists of your own
[songs](SONGS.md) count as known words, too. A word that only a description has must be typed as it is written.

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

An example, with what becomes of each folder and file on the right when the files say nothing about themselves:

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
  ToneSmith should not see. Links to other files or folders are ignored too. In a [Calibre
  library](#connect-a-calibre-library) such names count, as Calibre makes them itself.

### What files say about themselves

Tabs in the format `.gp` and `.mp3` tracks can hold a title and an artist, and PDFs and the e-books `.epub`, `.azw3`,
`.fb2` and `.mobi` a title, authors and a description. What a file says wins over the names of the file and its folders,
and what it does not say comes from these. The app marks an entry of which it took something from names with "Guessed
from the name".

- **A file that is an entry by itself** is named by what it says. A PDF in `Songs` keeps the names of its song, as its
  author is not the artist.
- **A book in a folder** is named by its e-book. Of several, the first that says a title counts, in the order above. A
  book without such an e-book is named by the PDF directly in its folder if there is exactly one; with several, it keeps
  the name of the folder.
- **A course** keeps the name of its folder.
- Titles that a program wrote, such as "Untitled", "Microsoft Word - ..." or the name of a file, do not count, and nor
  does the author beside them.
- Descriptions are kept as plain text of at most 5,000 characters, and the search finds a book by them.

If a file says something wrong, [correct the entry](#sort-and-correct): the file itself is never changed.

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
  `Books` is a book, as is an e-book; directly in `Courses` both wait. If such a folder holds songs, you need not rename
  it: [say so](#a-folder-with-songs).
- **It is found by its name only.** An e-book in `Songs`, `Tracks` or `Exercises`, and any other file in the five
  folders that is not part of a book or course, such as an archive, gets no entry and does not ask to be sorted.

## Connect a folder

First the operator opens folders to ToneSmith: they are mounted into the container, read-only unless files are to be
[added](#allow-adding-files), and listed in `TONESMITH_LIBRARY_ROOTS` ([Folders for the
Library](DEPLOYMENT.md#folders-for-the-library)). Only these folders and those below them can be connected.

Then an administrator opens **Settings**, **Libraries**, and there **Connect a folder**:

1. Go through the folders with **Open** and take one with **Choose**. Choose the folder that holds `Songs`, `Books` and
   the others, not one of these.
2. Give it a name, and say under **Who sees it** whose library it is: one user's, or that of
   [everyone](#share-a-library).
3. **Connect folder**. The first reading starts by itself.

A folder can be connected only once, and not inside or around another connected one. A user can have several libraries.
For several users, make a folder for each, side by side, and connect each for its user.

### Allow adding files

With **Allow adding files** on the page of the libraries, an administrator lets ToneSmith make new files and folders in
one folder of one user, for that user only. This cannot be allowed for a Calibre library or a shared one, and it ends
when somebody else gets to see the library. ToneSmith first tries whether it can make a file there: it needs the right to
write, and a file system with hard links. **Stop adding files** ends it; what was added stays.

The user then has **Add a file** on the start page and on the page of each song that has an artist. [Add a
file](SONGS.md#add-a-file) says how that goes, what ToneSmith writes into the folder and what a program that copies the
folder should skip.

### Connect a Calibre library

If you keep your e-books with [Calibre](https://calibre-ebook.com), ToneSmith can take the guitar books from there,
with their titles, authors and descriptions. Give these books a tag of their own in Calibre, such as "Guitar". Then
connect the folder of the Calibre library, the one that holds `metadata.db`, as above. The list of folders marks it
with "Calibre library", and the form asks for the **Tag of the books**. The administrator sees all tags of that
library there, and how many books have each. A Calibre library in which no book has a tag cannot be connected.

**Connect a Calibre library only if you trust everyone who can write to its folder.** ToneSmith opens its database, and
one that was made to do harm can use up the memory of the server and crash the service.

- **Each book with the tag is one book in the Library**, with its formats as files. The layout above does not matter,
  and nothing of a Calibre library waits under To sort. A book without any format is shown as a paper book.
- **Titles, authors and descriptions come from Calibre** at each reading, not from the files. Your corrections in the
  app stay on top of them. ToneSmith changes nothing in Calibre.
- **You sort in Calibre.** The app does not offer "Sort differently" for these files. You can still join folders and
  files of another library to such a book, like the disc that came with it.
- **You move or rename a book, or delete it in Calibre and add the same file again**: its entry keeps its corrections
  and what was joined to it.
- **You delete a book in Calibre**: it is shown as "Missing" until you remove it, as in a folder. One that had no
  files is gone at once.
- **You take the tag from a book in Calibre**: it leaves the Library with its corrections. If files of another library
  were joined to it, the entry stays with these and without the files and the description from Calibre. A shared one is
  then named after what it has left.
- **You rename the tag in Calibre**, if only from "Guitar" to "guitar": no book has the tag any more, and ToneSmith
  keeps everything as it was. The administrator sees **No book has the tag** at the library, and takes the new name
  with **Change tag**. All books are then found again, with their corrections. The same state protects them when the
  folder holds an empty Calibre library, or another one without a book with this tag. It also means that the last book
  with the tag stays when you take the tag from it.
- **Change tag** on the page of the libraries takes another tag. The same happens to all books that do not have the new
  one. This cannot be undone.
- Of two books in Calibre with the same internal ID (UUID) only the first is taken. The other one counts under
  **Could not be read**, and so does a format whose file is not there.

ToneSmith reads the library while Calibre is open. It is **Not reachable** when Calibre is writing to it at that
moment, or when `metadata.db` is not there or is a link; the next reading tries again. If the last reading failed,
**open the library once in Calibre and close it**: that repairs what an interrupted program can leave behind, which
ToneSmith cannot do, as it never writes there. Nothing that was found is lost meanwhile.

### What the administrator sees

The page shows of each library who sees it, its folder, the tag of a Calibre library, for any other of one user whether
files may be added, when it was last read, how many files it has and how many files or folders could not be read. It
shows no name of a file. While choosing a folder to connect, though, the administrator sees the names of the folders in
it, which can be those of artists and books. The state is one of these:

| State | What it means |
|---|---|
| Waiting to be read | It was connected a moment ago, or is a Calibre library that got another tag or audience. |
| Being read | A reading is running. |
| Ready | The last reading was complete. |
| Not reachable | The folder could not be opened, or was empty although it had files before. For a Calibre library, its database was not there or in use. |
| No book has the tag | No book in the Calibre library has the chosen tag, as after it was renamed there. Everything that was found is kept. |
| The last reading failed | Something else went wrong; the log of the service says more. The next reading tries again. |

When **Could not be read** is not zero, ToneSmith has no right to read those files, or they are tabs, PDFs or e-books
that are damaged or locked, such as a PDF that needs a password. **Refresh** loads the page anew; it does not read the
folder.

### When it is read

Each library is read when the service starts and then every hour. **Read now** asks for a reading at once: use it after
you have added files. A reading looks only into files that are new or have changed. A Calibre library is passed over
while its database is unchanged and nothing that it names was missing.

- **You rename or move files or folders** within the library: their entries keep their corrections, and what you sorted
  stays sorted. ToneSmith recognises a file by its content, so do not change a file and its name between two readings.
  Several files with the same content it can tell apart only by their names, as when their folder was renamed.
- **You remove files**: they are shown as "Missing", with their last place. When all files of an entry are gone, the
  entry stays with its corrections and comes back by itself when the files do. **Remove from the Library** on its page
  removes it for good: files that come back later are read as new ones. Before the next reading the app still offers
  such a file; when you play, open or download it, it says that the file is missing.
- **The folder cannot be reached**, because its disk is not mounted for example: nothing is taken for missing. Entries
  stay and can be searched, the app says that the library cannot be reached, and its files do not open until the folder
  is back.

### Disconnect a folder

**Disconnect** removes a library with its entries, all corrections made to them and everything that was sorted by hand.
This cannot be undone. Its files also leave the [songs](SONGS.md#when-files-change) of the users. The files in the
folder stay as they are, and so do paper books added by hand and entries that also have files of another library; a book
of Calibre loses its description with them. If the library was shared, such an entry is no longer named after a folder
or file of it, but after what it has left; corrections stay. **Rename** changes nothing but the name of the library.

## Sort and correct

**To sort** in the navigation shows how many folders and files wait. **Sort** asks what the folder or file is; the app
offers what fits:

| Choice | What happens |
|---|---|
| Songs by artist | For a folder that holds folders of artists: it is read as if it were called `Songs`. |
| One song | For a folder: everything in it is one song, named after the folder. |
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

### Open a folder

One folder can hold different things: tabs that are single entries, and among them a folder with songs by artist.
**Open**, at each folder under To sort and What was decided, shows what is directly in it: how many files each part has
and what it counts as now, such as "Single entries, as the folder Tabs" when you decided about a folder further up.
Below its title the folder says the same of itself. A book or course is called what the Library shows, also after you
corrected its kind.

**Sort** says something else about one part alone, or, below the title, about the whole folder, and can be used again to
change it. What a folder or file is already is not offered. **Open** goes on to a folder in it, and the path above the
title leads back.

For each file the nearest decision counts: that about itself, or about the closest folder above it. "Sorted in parts"
marks a folder in which something was sorted differently from the folder itself. To take a decision back, follow **What
was decided** to the list on the page To sort, where each has **Undo**. Files that are missing are not shown.

### A folder with songs

Your songs can lie in a folder with another name than `Songs`. Two choices make [songs](SONGS.md) of it, and no file is
moved:

- **Songs by artist** takes the folders in it as artists. In each, a file, or a folder with all that is in it, is a song.
  Its tabs name it, if they say a title or an artist; [Songs](SONGS.md#songs-that-come-by-themselves) has the rule.
- **One song** is for a folder with everything for one song. The artist is the one that its tabs say, if one does; of
  several, the first by folder and name counts.

Before you save, the app says how many songs by how many artists the files in the folder make, or how many of the songs
have no artist, and names up to five. A song that you have already counts, too, as the files join it, and so does one
that you deleted, which does not come back. Look at the names: when they are not songs and artists, or many songs have
no artist, the folder is arranged in another way, and another choice fits better. E-books and other files, such as
archives, make no song.

When the tabs of at least two songs name as their artist what would be the title, the folder is probably one level too
high: with `Tabs/Bands/The Placeholders/Blue Door.gp`, that is `Tabs` in place of `Bands`. The app then asks whether the
artists are one folder further down. **Open** in that question leads to what is in the folder, where you sort the right
one. You can still save.

What you decided about a folder or file further down stays, and counts there: a folder that you keep as single entries
makes no songs. **Undo** takes away the songs that came of it, but not one that you corrected, or that
has a link or something that you attached or added.

### One book in two libraries

You may keep your e-books in one library and the discs that came with them in another. ToneSmith makes one book of the
two by itself **when title and author are the same**: upper and lower case, accents and punctuation do not matter, the
words and their order do. The e-book then shows the tracks under "What came with it", and "Where it comes from" says
"Joined by itself, as title and author are equal". Such a join is listed under **What was decided**, too.

The book from Calibre takes the other one, else the one with an e-book, else the one with a PDF. ToneSmith does this at
the end of a reading, and only when there is no doubt. Two books stay two when:

- one library belongs to somebody else, or one is shared and the other is not;
- one has no author, or is a course or a paper book that you added by hand;
- you corrected something in the one that would be taken, said that you own it on paper, joined something to it
  yourself, or sorted its folder or something in it;
- neither has a file to read, or both are equally good, such as two books with an e-book each;
- one library has two books with that title and author;
- the files of one are all missing, or have not been read yet.

When one of the books is the best and has a file to read, it does not matter which library is read first: when the PDF
has the tracks already and the e-book comes later, the e-book takes both. Otherwise it can matter: of two equally good
books, the first keeps the tracks that it took before the second came, and takes none when both were there before. You
can still join books yourself, with **Sort differently**.

- **Separate** on the page of the book makes two of it again, and they stay two. **Undo** of that, under **What was
  decided**, lets the next reading join them again.
- **You correct a title later**, or rename a folder: what was joined stays joined.
- **The e-book goes**, as when you delete it, take its tag or disconnect its library: what was joined to it becomes a book of
  its own again at the next reading. **When the e-book comes back**, the next reading joins them again, unless something
  of the list above now holds, such as a correction that you made meanwhile. If you corrected the book with the e-book or
  own it on paper, nothing is separated, so that your changes stay with what is left.

### Covers

The page of a book shows its cover: the image that Calibre has for it, or else the one in its e-book, or in its PDF if
there is just one. ToneSmith reads it from the file each time and stores no copy. A book without a cover shows none, and
you cannot add one. Covers in JPEG, PNG, GIF and WebP up to 10 MiB are shown.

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
| Removed | All corrections of its entries, "I own a paper copy" among them, everything that was sorted by hand, what was known of missing files, and what was attached to [songs](SONGS.md#when-files-change) by hand, with the notes. |
| Stays with its owner | Paper books added by hand, and entries that also have files of another library. They keep their corrections and lose the files of this library. After **Stop sharing**, an entry that everyone still sees is no longer named after a folder or file of this library, but after what it has left. Your corrections of it stay. |
| Unchanged | The files in the folder. |

So share a library before you put work into correcting it. If you removed files from the folder, use **Read now** and
wait for the reading before you share: until then their names are still listed.

A Calibre library is read from the start for those who see it now. Until that reading is done, a moment later, its books
are not in the Library.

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

- Files get into the Library through the folder. Only to a song can a file be added in the app, where that is
  [allowed](#allow-adding-files).
- The text of PDFs and e-books is not searched, only what they say about themselves.
- E-books in the format `.djvu`, tabs other than `.gp` and tracks other than `.mp3` go by their names.
- A PDF or e-book that takes longer than a minute to read goes by its name, too.
- The player has no change of speed and no loop.
- One reading may take 30 minutes. If a very large folder on a slow disk needs longer, the library shows "The last
  reading failed", and the next reading tries again.
- A file whose name has characters that ToneSmith cannot read, as on files from very old systems, is not listed, only
  counted as one that could not be read. Rename it.

The [export of your data](DATA-EXPORT.md) holds your entries, corrections and decisions, and the names of the files, but
not the files. Back up the folders yourself: a backup of the database does not hold them.
