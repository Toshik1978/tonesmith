# Quickstart: checking the Library by hand

Needs a development database (`task db:up`) and a folder of made-up files in the
[layout](./contracts/README.md#layout-of-a-folder), one folder outside it, and a small Calibre library with a tagged book.

1. Start the service with `TONESMITH_LIBRARY_ROOTS` set to the parent folder (`task dev`), sign in as an administrator, and
   connect both for yourself. **Expected**: the state goes to ready; the counts are right.
2. Search a book by title, by a word of its description, and with two letters of the author swapped. **Expected**: it is
   found each time, and the result says why.
3. Open the book whose companions lie in the other library. **Expected**: one page with formats and companions.
4. On a phone and a computer, play a track and jump in a video. Open a PDF in Chrome, Firefox and Safari. Download a tab.
   **Expected**: it plays and opens, and the download equals the file (`cmp`).
5. In To sort, join the folder to a book and undo it; make it a course; correct its title.
6. Rename that folder on the disk, delete one file, add one, and ask for a reading. **Expected**: the correction and the
   choice are still there, the deleted file is missing, the new one is found.
7. Take away the whole folder for a while (rename its parent) and ask for a reading. **Expected**: "not reachable", and
   nothing is missing. Put it back.
8. Share a library. **Expected**: the warning comes first. As a second user, find an entry of it, play it, and see no
   way to correct it; find nothing of the first user's.
9. Add a paper book by hand and find it by its description.
10. Compare the folder with a copy made before step 1. **Expected**: apart from your own changes it is the same.

Automated: `task check`, `task test:e2e`. SC-003 and SC-004 were measured once on generated
files ([research](./research.md#10-measured-speed)), and for SC-001 and SC-002 the steps were counted and
the times estimated ([research](./research.md#11-time-to-find-and-to-play)).
