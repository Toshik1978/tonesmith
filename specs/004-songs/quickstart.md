# Quickstart: Songs

How to see that the feature works. The rules are in the [contracts](./contracts/README.md) and the
[data model](./data-model.md).

## Before

Run `task dev`. Make a folder with made-up files below a root of `TONESMITH_LIBRARY_ROOTS` that the service may write to:

```text
Songs/The Placeholders/Blue Door.gp
Songs/The Placeholders/Long Road/lead.gp
Songs/The Placeholders/Long Road/without guitar.mp3
Exercises/Warm-up.gp
```

Connect it for your user under **Settings**, **Libraries**.

## By hand

1. **Songs are there.** The start page lists "Blue Door" and "Long Road", and no "Warm-up". "Long Road" has a tab and a
   track; the page says that a lesson is missing. The track plays, the tab downloads.
2. **Search.** "lnog road" finds "Long Road". "warm" finds the exercise below, with "Make it a song".
3. **The web.** Type a title that is nowhere. Each of the three buttons opens its site with the title searched. Try all
   three in a browser: their addresses are not ours and can change.
4. **A link.** Make the song, add the address of a tab. The song has a tab, and one tap opens it.
5. **Allow adding.** Under **Libraries**, allow it for the folder. Then take the right to write away on the server, and
   allow it for another one: the app says that it cannot.
6. **Add a file** from a phone on the page of "Long Road", twice the same. On the server both are there, the second as
   `(2)`, the first with its old time. No file `.tonesmith-*` is left. You can delete them as the owner of the folder.
7. **Add a file on the start page**, one that names its title and artist: both are filled in.
8. **Rename** the folder `Long Road` on the server and read the library: the song has the new name and its link.
9. **Delete a song**, read the library: it stays away, its files are in the Library.
10. **As another user**, open the address of a song: not found.

## Checks

`go test -race ./internal/songs/... ./internal/library/... ./internal/httpapi/...`, the Vitest files of the pages, then
`web/e2e/songs.spec.ts`. The [quality gate](../../CONTRIBUTING.md) runs at the end.

SC-005 is measured with 2,000 songs and 10,000 files made by a test, as for the Library.
