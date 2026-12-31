# Songs

How Songs works: how songs come to be, how to find one, keep links with it, put it together, and add a file to it from
any device.

ToneSmith opens on **Songs**. The page of a song has everything that you have for it in one place: its tabs, tracks,
videos, sheets, books, courses and links. It also says what is missing, and where you can look for that. Your songs are
yours alone: no other user sees them, also when they come from a shared library.

## Songs that come by themselves

A tab, track, video or document that lies in the folder `Songs` of a [library](LIBRARY.md#prepare-the-folders) becomes a
song, without a question. The folders tell which song it is of, and name the songs whose tabs say nothing:

```text
Songs/
  The Placeholders/
    Blue Door.gp                      Song: Blue Door (The Placeholders), with a tab
    Long Road/                        Song: Long Road (The Placeholders), with a tab, a track and a document
      lead.gp
      without guitar.mp3
      sheet.pdf
  Old Riff.gp                         Song: Old Riff, without an artist
```

- **The tabs name their song**, if they say a title or an artist; only the format `.gp` can. A file
  `The-Placeholders-Long-Road-Extract.gp` that says "Long Road" is the song "Long Road". Title and artist count each by
  itself, and what the tabs do not say comes from the names of the folder or file. So it does when two tabs of one song
  say different things. Tracks, videos and documents never name a song.
- **Two folders stay two songs**, whatever their tabs say, as for two versions of a song. A name is shown only once:
  when the tabs of two folders say the same one, each song has the title and artist of its folder. So has a song whose
  tabs say what another folder is called, or what you called another song, also one that you deleted.
- A folder that you sort as "One song" keeps its name as the title, and has only the artist from its tabs.
- What you [correct](#put-songs-together) wins over both. No file or folder is renamed.
- Folders of the same artist and title are one song, in whichever of your libraries they lie. Upper and lower case do
  not matter. Titles are shown as the tab writes them, and "The Placeholders" and "Placeholders" are two artists:
  correct a song that should be called otherwise, or see [Two songs that are one](#two-songs-that-are-one).
- A folder with another name makes songs, too, once you [sort it](LIBRARY.md#a-folder-with-songs) as "Songs by artist" or
  as "One song". Nothing else becomes a song by itself, but you can [make it one](#put-songs-together).
- A folder in one of these makes no song when you [sort it otherwise](LIBRARY.md#sort-and-correct), such as one that you
  keep as single entries.
- New files count after the next [reading](LIBRARY.md#when-it-is-read) of the library.
- Everybody who sees a shared library gets songs of their own from it.

## Find a song

Before you type, the page lists the songs that you **Opened last**, at most five, and **All songs** by artist. Each says
what it has, such as a tab or a track. Type a part of the title or the artist:

1. **Matching songs** come first. The beginning of a word is enough, and a typing error is forgiven as in the
   [Library](LIBRARY.md).
2. **In the Library** lists what else matches and is not in one of these songs. It names the song that something belongs
   to, or offers **Make it a song**.
3. **Not what you want?** has a button for each of your [search sites](#search-sites), which opens the site in a new tab
   with your words filled in, and **New song**.

On the page of a song, tabs are downloaded, tracks and videos play and PDFs open, [as in the
Library](LIBRARY.md#play-open-download). A tab shows its tuning where the file says it.

### What is missing

A song without a tab, a track or a lesson says so under **What is missing**, with your search sites and **Add a link**
beside it. A video, a book and a course count as a lesson, and a link counts as what you said it is. A file that is
"Missing" does not count.

### Add a song that has no files

**New song** needs only a title. If you have a song with this title and artist already, the app leads you to that one.
That is also so when its folder is called like this and only its tab says another name.

## Links

**Add a link** keeps an address with the song, such as a tab on a site where you have a subscription. Say under **Kind**
whether it is a tab, a track, a lesson or a page about the song. Without a name the link is shown by its site.

Only addresses that begin with `http://` or `https://` are taken. A link opens in a new tab, and the other site is not
told from which page you came. ToneSmith itself never contacts it: it does not check the address, sign in or copy a tab.

## Search sites

Each user has a list of their own under **Settings**, **Search sites**. It starts with Ultimate Guitar, Songsterr and
Google. You can add, change, order and remove sites, and **Restore the original list** brings back the three.

To add one, search for anything on the site, copy the address of the results, and put `{query}` in place of your words:

```text
https://example.com/search?q={query}+{kind}
```

`{query}` becomes the artist and title of the song, or what you typed. `{kind}` is for a search of the whole web, which
has to know what you look for: it becomes "guitar tab", "backing track" or "guitar lesson".

## Put songs together

| You want to | How |
|---|---|
| Make a song of a tab, track, video or document that lies elsewhere | **Make it a song** on its page in the Library or at the result of a search. It goes to your song of the same title and artist if there is one. For a video or document, give the artist with **Correct**: its person is the teacher or author. |
| Attach anything of the Library to a song, also a book or a course | **Add to a song** on its page in the Library, or **Add from the Library** on the page of the song. One thing can be in any number of songs, such as a tab that holds several. |
| Say where the song is in it | A note, such as "page 42", while you attach it, or later with **Add a note** and **Change note**. |
| Take something off a song | **Detach**. It stays in the Library. **Undo** brings it back with its note, until you change something else or leave the page. |
| Change title or artist | **Correct**, at the end of the page. |
| Delete a song | **Delete song**. Its links and notes are deleted, too. All files stay in their folders and in the Library. |

**No reading of a library undoes any of this.** What you attached stays, what you detached does not come back by itself,
and neither does a song that you deleted. A song that you corrected keeps your title and artist. None of it changes a
file or the name of a folder.

If you want a deleted song back, use **New song** with its title and artist. The files of its folder are there again, but
for those that you had detached. Its links, its notes and what you had attached from elsewhere are not.

### Two songs that are one

When an artist is written in two ways, there are two songs. Attach the things of one to the other with **Add from the
Library**, copy its links, and delete the first. It does not come back, although its folder stays.

## Add a file

You bought or downloaded a tab, on your phone or a computer. **Add a file** puts it into your own folder on the server,
where the rest of your files is. There are two ways:

- **On the page of a song.** The song needs an artist.
- **On the start page.** The app proposes title and artist: from what a `.gp` or `.mp3` file of up to 20 MB says about
  itself, else the title from the name of the file. Check both. The file goes to your song of this title and artist, or
  to a new one.

You add one tab, track, video or document at a time, of at most 500 MB ([which endings that
are](LIBRARY.md#kinds-of-files)). It is on the page of the song at once, and it stays with this song after every
reading.

When the connection breaks, the app tries again by itself, and waits while your device is offline. After some attempts it
says so, and **Try again** goes on where it stopped. That works as long as the dialog is open and for 15 minutes; after
that, and when the page was loaded again, the file is sent from the beginning.

If you do not see **Add a file**, you have no folder for which it is allowed.

### Who may allow it

| Who | What they do |
|---|---|
| The operator | Gives ToneSmith the right to write to the folder ([Folders to which files are added](DEPLOYMENT.md#folders-to-which-files-are-added)). |
| An administrator | Chooses **Allow adding files** at the library, under **Settings**, **Libraries**. It is off until then ([Allow adding files](LIBRARY.md#allow-adding-files)). |
| The user of that library | Adds files. Nobody else can, administrators included. With several such libraries they choose one. |

### What ToneSmith writes

```text
<folder of the song>/                       such as Songs/<artist>/<title>, made when there is none
<folder of the song>/.tonesmith-<id>.part   while the file comes in, then gone
<folder of the song>/lead.gp                the file, byte for byte
.tonesmith-<id>.part                        for a moment, when adding is allowed, to try it
```

- **The file goes to the folder of the song**, also when its tab or you call the song otherwise, and also when that is a
  folder outside of `Songs` that is sorted as songs. If the song has several folders in the library, the first by name
  gets the file. A song without a folder gets one with its artist and title, inside the folder of the artist if there is
  one, and else in `Songs`. For a song that is a single file, such as `The Placeholders/Blue Door.gp`, the new folder
  lies beside the file and is called like it. A file directly in `Songs`, such as `Old Riff.gp`, has no artist in its
  path: once its tab or you gave the song one, the new folder is `<artist>/<title>`. The song keeps this name from then
  on, as if you had corrected it, as only the name leads from the one to the other.
- **A tab that you add can name the song, too**, unless you corrected that. When it says another title than the tabs
  that are there, the song shows the name of the folder. It stays the same song.
- **A name that is taken gets a number**: beside `lead.gp` the new file becomes `lead (2).gp`.
- **What a new name should not hold is replaced or left out**: a slash becomes a blank, dots and underscores at the
  beginning and dots at the end go, and a very long name is cut. The song keeps its own title and artist. A folder that
  is there already, such as `The Examples Jr.`, keeps its name and is used.
- **A folder that you sorted as something else is not used**, such as one that you keep as single entries. When a library
  can have no folder for the song, the app says so and adds nothing. That is also so for a song that is a folder of
  another library, when its tab names an artist with a slash: a folder of another name would make a second song.
- **A file has its name only when it is complete.** When you choose **Stop sending** or close the
  dialog, when nothing came for 15 minutes, and when the service is stopped, the part is deleted. If the service crashed
  meanwhile, a later reading deletes the part once it is a day old, while adding is allowed.

**What it never does**: change, rename, replace, move or delete a file that is there, or a folder that it did not make
for the file that is being added.

If a program keeps the folder the same on several computers or copies it elsewhere, tell it to skip the names
`.tonesmith-*`. Otherwise it may copy a file that is not complete.

## When files change

| What happens in the folder | What becomes of the song |
|---|---|
| You rename the folder of a song or an artist | The song follows with its links, notes and everything attached, and shows the new name, unless its tabs name it, or you made or corrected the song yourself. |
| A tab says another title or artist, or a new tab does | The song shows the new name and keeps all that it has. |
| You move a file to the folder of another song | It goes to that song. One that you attached or added yourself is then in both. |
| You delete a file | The song shows it as "Missing", as the Library does. |
| A book that you attached is joined to [an equal one](LIBRARY.md#one-book-in-two-libraries) of another library | The song shows the book that has both now, with your note. When the join is taken back, it shows the one that you attached again. |
| You remove the last missing file with **Remove from the Library** | A song that came by itself and that you never changed goes, too. Any other stays. |
| You put a new file into the folder of a song that you deleted | The song stays deleted. The file is in the Library. |
| A disk is not mounted | The song stays as it is. Its page says that the library cannot be reached. |

The app sees such changes at the next reading. If you add a file in the app after you renamed the folder of a song and
before that reading, the file goes to a new folder of the old name, and the renamed one becomes a second song.

When an administrator disconnects a library or changes who sees it, its files leave the songs, with your notes on them.
Songs with links, and those that you made or corrected, stay. One that you did not name shows the name of its folder
again, not that of its tab. If you still see the library, the files in `Songs` come back to their songs by themselves,
also those that you had detached; anything else you attach again. What was decided under To sort goes as well: once a
folder is sorted as songs again, its files come back, too. A folder that is disconnected and connected again can also
bring back songs that you had deleted.

## Limits

- A song has at most 200 things that you attached or added, and 100 links. What its folder brings does not count.
- A list has at most 20 search sites.
- A note has at most 200 characters.
- One tab that holds several songs is not split. Attach it to each of them.

The [export of your data](DATA-EXPORT.md) holds your songs, notes, links and search sites. When your account is deleted,
they go with it, and the files that you added stay in the folder.
