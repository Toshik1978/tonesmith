package songs_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/songs"
)

// The tests in this file prove that a folder that its user sorts as songs by artist, or as one song, makes the songs of
// everybody who sees it (004/FR-002), with one song for one name (004/FR-003), and that an undone decision leaves only
// what the user did to a song (004/FR-006).

const (
	bandDoor   = "Tabs/Bands/The Placeholders/Blue Door.gp"
	bandLead   = "Tabs/Bands/The Placeholders/Long Road/lead.gp"
	bandDrums  = "Tabs/Bands/The Placeholders/Long Road/CD/drums.mp3"
	bandRiff   = "Tabs/Bands/Old Riff.gp"
	pack       = "Packs/Long Road"
	packDrums  = pack + "/CD/drums.mp3"
	packFirst  = pack + "/a.gp"
	packSecond = pack + "/b.gp"
)

// writeTab writes a tab into the folder "Ada" that says this artist, and a title that is not that of the folder.
func (f *fixture) writeTab(t *testing.T, file, artist string) {
	t.Helper()
	f.writeAs(t, "Ada/"+file, artist, "Said by "+file)
}

// writeAs writes a tab that says these names.
func (f *fixture) writeAs(t *testing.T, file, artist, title string) {
	t.Helper()

	path := filepath.Join(f.root, file)
	requireNoError(t, "making a folder", os.MkdirAll(filepath.Dir(path), 0o750))
	requireNoError(t, "writing a tab", os.WriteFile(path, tab(t, artist, title), 0o600))
}

// tab returns a tab that says these names.
func tab(t *testing.T, artist, title string) []byte {
	t.Helper()

	var made bytes.Buffer

	archive := zip.NewWriter(&made)
	score, err := archive.Create("Content/score.gpif")
	requireNoError(t, "making a tab", err)

	_, err = fmt.Fprintf(score, `<GPIF><Score><Title>%s</Title><Artist>%s</Artist></Score></GPIF>`, title, artist)
	requireNoError(t, "making a tab", errors.Join(err, archive.Close()))

	return made.Bytes()
}

func (f *fixture) decide(t *testing.T, id uuid.UUID, path, choice string) {
	t.Helper()

	_, err := f.placements.Decide(t.Context(), f.user, true, library.Decision{Library: id, Path: path, Choice: choice})
	requireNoError(t, "Decide", err)
}

func (f *fixture) undo(t *testing.T, id uuid.UUID, path string) {
	t.Helper()

	requireNoError(t, "Undo", f.placements.Undo(t.Context(), f.user, true, id, path, false))
}

func TestAFolderOfSongsMakesThemForEverybodyWhoSeesIt(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	other := f.newUser(t)
	id := f.connect(t, "Shared", uuid.Nil(), bandDoor, bandLead, bandDrums, bandRiff, "Tabs/Loose.gp")
	f.requireSongs(t, "before", f.user)

	f.decide(t, id, "Tabs/Bands", library.ChoiceSongs)

	want := []string{
		"The Placeholders|Blue Door|" + bandDoor, "The Placeholders|Long Road|" + bandDrums + " " + bandLead,
		"|Old Riff|" + bandRiff,
	}
	f.requireSongs(t, "of the one who decided", f.user, want...)
	f.requireSongs(t, "of another", other, want...)

	f.undo(t, id, "Tabs/Bands")
	f.requireSongs(t, "undone", f.user)
	f.requireSongs(t, "undone, of another", other)
}

func TestAFolderThatIsOneSongHasTheArtistOfItsFirstTab(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.writeTab(t, packFirst, "")
	id := f.connect(t, "Ada", f.user, packDrums)
	f.decide(t, id, pack, library.ChoiceSong)
	f.requireSongs(t, "without an artist", f.user, "|Long Road|"+packDrums+" "+packFirst)

	song := f.ids(t, f.user)["Long Road"]
	f.exec(t, `UPDATE song_entries SET note = 'page 42'`)

	// Each reading brings another artist, and the song stays the same one.
	same := func(when, artist, files string) {
		t.Helper()
		f.read(t, id)
		f.requireSongs(t, when, f.user, artist+"|Long Road|"+files)

		if f.ids(t, f.user)["Long Road"] != song {
			t.Errorf("%s: the song is another one", when)
		}
	}

	all := packDrums + " " + packFirst + " " + packSecond

	f.writeTab(t, packSecond, "The Examples")
	same("said by the second tab", "The Examples", all)
	f.writeTab(t, packFirst, "The Placeholders")
	same("said by the first tab, too", "The Placeholders", all)
	f.move(t, pack+"/a.gp", pack+"/z.gp")
	same("when the other tab is first", "The Examples", packDrums+" "+packSecond+" "+pack+"/z.gp")

	var notes int

	requireNoError(t, "counting the notes", f.pool.QueryRow(t.Context(),
		`SELECT count(*) FROM song_entries WHERE note = 'page 42'`).Scan(&notes))

	if notes != 2 {
		t.Errorf("%d notes, want both", notes)
	}

	// A tab that is sorted otherwise is not of this song, and says nothing about it.
	f.decide(t, id, packSecond, library.ChoiceSingle)
	same("without the tab that said it", "The Placeholders", packDrums+" "+pack+"/z.gp")
}

func TestOneNameInASortedFolderAndBelowSongsIsOneSong(t *testing.T) {
	t.Parallel()

	const inSongs = "Songs/The Placeholders/Long Road/lead.gp"

	f := newFixture(t)
	f.writeTab(t, packFirst, "the placeholders")
	id := f.connect(t, "Ada", f.user, inSongs, bandLead)
	f.requireSongs(t, "before", f.user, "The Placeholders|Long Road|"+inSongs)

	before := f.ids(t, f.user)["Long Road"]

	f.decide(t, id, pack, library.ChoiceSong)
	f.decide(t, id, "Tabs/Bands", library.ChoiceSongs)
	f.requireSongs(t, "of three folders", f.user, "the placeholders|Long Road|"+packFirst+" "+inSongs+" "+bandLead)

	if f.ids(t, f.user)["Long Road"] != before {
		t.Error("the song is another one")
	}

	f.undo(t, id, pack)
	f.undo(t, id, "Tabs/Bands")
	f.requireSongs(t, "undone", f.user, "The Placeholders|Long Road|"+inSongs)
}

func TestUndoLeavesWhatTheUserDidToASong(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, bandDoor, bandLead, bandRiff)
	f.decide(t, id, "Tabs/Bands", library.ChoiceSongs)
	f.follow(t, f.user)

	ids := f.ids(t, f.user)
	_, err := f.songs.Correct(t.Context(), f.user, ids["Blue Door"], songs.Correction{Title: new("My Door")})
	requireNoError(t, "Correct", err)
	f.exec(t, `INSERT INTO song_links (id, song_id, created_at, url, kind)
		VALUES ($1, $2, $3, 'https://example.com/tab', 'tab')`, uuid.NewV7(), ids["Long Road"], madeAt())

	f.undo(t, id, "Tabs/Bands")
	f.requireSongs(t, "undone", f.user, "The Placeholders|My Door", "The Placeholders|Long Road")
}

// 003/FR-016: the nearest decision counts, also below Songs.
func TestANearerDecisionTakesFilesOutOfTheSongs(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, longRoad, bandDoor, bandLead)
	f.decide(t, id, "Tabs/Bands", library.ChoiceSongs)
	f.decide(t, id, "Songs/Ann Example/Old Tune", library.ChoiceSingle)
	f.decide(t, id, "Tabs/Bands/The Placeholders/Long Road", library.ChoiceSingle)
	f.requireSongs(t, "decided", f.user, longRoadSong, "The Placeholders|Blue Door|"+bandDoor)
}

// The entries outlive the decision, as the one around it still counts. A song that nobody corrected or gave a link goes
// all the same, though the user had detached one of them.
func TestADetachedEntryKeepsNoSongWithoutItsPlace(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]func(f *fixture, id uuid.UUID){
		"undone":         func(f *fixture, id uuid.UUID) { f.undo(t, id, pack) },
		"single entries": func(f *fixture, id uuid.UUID) { f.decide(t, id, pack, library.ChoiceSingle) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.writeTab(t, packFirst, "")
			id := f.connect(t, "Ada", f.user, packDrums)
			f.decide(t, id, "Packs", library.ChoiceSingle)
			f.decide(t, id, pack, library.ChoiceSong)
			f.follow(t, f.user)
			f.detach(t, f.ids(t, f.user)["Long Road"], f.entry(t, packDrums))

			end(f, id)
			f.requireSongs(t, name, f.user)
		})
	}
}

func TestATabThatSaysItsArtistLaterLeavesNoEmptySong(t *testing.T) {
	t.Parallel()

	const inSongs = "Songs/The Placeholders/Long Road/lead.gp"

	f := newFixture(t)
	f.writeTab(t, packFirst, "")
	id := f.connect(t, "Ada", f.user, inSongs, packDrums)
	f.decide(t, id, pack, library.ChoiceSong)
	f.requireSongs(t, "before", f.user, "The Placeholders|Long Road|"+inSongs, "|Long Road|"+packDrums+" "+packFirst)

	var song uuid.UUID

	requireNoError(t, "looking the song up", f.pool.QueryRow(t.Context(),
		`SELECT id FROM songs WHERE artist = ''`).Scan(&song))
	f.detach(t, song, f.entry(t, packDrums))

	f.writeTab(t, packFirst, "The Placeholders")
	f.read(t, id)
	f.requireSongs(t, "with the artist", f.user,
		"The Placeholders|Long Road|"+packDrums+" "+packFirst+" "+inSongs)
}

// What the user did to the songs of a sorted folder stays while the decision counts, whatever artist its tab says, and
// after Undo only what they attached themselves is left.
func TestWhatTheUserDidStaysInASortedFolder(t *testing.T) {
	t.Parallel()

	const deletedTab, loose = "Packs/Old Tune/tab.gp", "Tracks/Drums.mp3"

	f := newFixture(t)
	f.writeTab(t, packFirst, "")
	f.writeTab(t, deletedTab, "")
	id := f.connect(t, "Ada", f.user, packDrums, loose)

	// The entries stay when the inner decisions go.
	f.decide(t, id, "Packs", library.ChoiceSingle)
	f.decide(t, id, pack, library.ChoiceSong)
	f.decide(t, id, "Packs/Old Tune", library.ChoiceSong)
	f.follow(t, f.user)

	ids := f.ids(t, f.user)
	f.attach(t, ids["Long Road"], f.entry(t, loose), new("page 42"))
	f.detach(t, ids["Long Road"], f.entry(t, packDrums))
	requireNoError(t, "Delete", f.songs.Delete(t.Context(), f.user, ids["Old Tune"]))

	attached := "Long Road|shown|" + loose + "|by the user|attached|page 42"
	detached := "Long Road|shown|" + packDrums + "|automatic|detached|"
	all := []string{
		attached, detached, "Long Road|shown|" + packFirst + "|automatic|attached|",
		"Old Tune|deleted|" + deletedTab + "|automatic|attached|",
	}
	f.requireAttachments(t, "decided", all...)

	f.writeTab(t, packFirst, "The Placeholders")
	f.writeTab(t, deletedTab, "The Examples")
	f.read(t, id)
	f.requireAttachments(t, "with the artists", all...)

	if after := f.ids(t, f.user); after["Long Road"] != ids["Long Road"] || after["Old Tune"] != ids["Old Tune"] {
		t.Error("the songs are others")
	}

	f.undo(t, id, pack)
	f.undo(t, id, "Packs/Old Tune")
	f.requireAttachments(t, "undone", attached, detached)
}

const (
	folderOfTab = "Songs/Placeholders/LR"
	leadOfTab   = folderOfTab + "/lead.gp"
	soloOfTab   = folderOfTab + "/solo.gp"
	drumsOfTab  = folderOfTab + "/drums.mp3"
)

// requireKept requires the song to be there under its ID, with this many links and notes.
func (f *fixture) requireKept(t *testing.T, when string, song uuid.UUID, links, notes int) {
	t.Helper()

	var got [3]int

	requireNoError(t, when, f.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM songs WHERE id = $1),
		(SELECT count(*) FROM song_links WHERE song_id = $1),
		(SELECT count(*) FROM song_entries WHERE song_id = $1 AND note <> '')`, song).Scan(&got[0], &got[1], &got[2]))

	if want := [3]int{1, links, notes}; got != want {
		t.Errorf("%s: songs with the ID, links and notes = %v, want %v", when, got, want)
	}
}

// 004/FR-002: the tabs name a song that was there by its folder, and it stays the same one whatever they say later.
func TestASongFollowsWhatItsTabsSay(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.writeAs(t, "Ada/"+leadOfTab, "", "")
	id := f.connect(t, "Ada", f.user, drumsOfTab)
	f.requireSongs(t, "by the folder", f.user, "Placeholders|LR|"+drumsOfTab+" "+leadOfTab)

	song := f.ids(t, f.user)["LR"]
	f.link(t, song, "tab")
	f.exec(t, `UPDATE song_entries SET note = 'page 42'`)

	same := func(when, want string) {
		t.Helper()
		f.requireSongs(t, when, f.user, want)
		f.requireKept(t, when, song, 1, 2)
	}

	f.writeAs(t, "Ada/"+leadOfTab, "The Placeholders", "Long Road")
	f.read(t, id)
	same("by the tab", "The Placeholders|Long Road|"+drumsOfTab+" "+leadOfTab)

	f.writeAs(t, "Ada/"+soloOfTab, "the placeholders", "Long Road (Live)")
	f.read(t, id)
	same("with a second tab that says another title", "The Placeholders|LR|"+drumsOfTab+" "+leadOfTab+" "+soloOfTab)

	f.writeAs(t, "Ada/"+soloOfTab, "", "long road")
	f.read(t, id)
	same("when both agree", "The Placeholders|Long Road|"+drumsOfTab+" "+leadOfTab+" "+soloOfTab)

	f.move(t, leadOfTab, "Songs/Placeholders/_lead.gp")
	f.read(t, id)
	same("when the first is missing", "The Placeholders|Long Road|"+drumsOfTab+" "+leadOfTab+" "+soloOfTab)

	f.exec(t, `DELETE FROM entries WHERE id = (SELECT entry_id FROM files WHERE path = $1)`, leadOfTab)
	f.exec(t, `DELETE FROM files WHERE path = $1`, leadOfTab)
	f.requireSongs(t, "when it was removed", f.user, "Placeholders|long road|"+drumsOfTab+" "+soloOfTab)
	f.requireKept(t, "when it was removed", song, 1, 1)
}

// 004/FR-006: what the user corrected wins over the tab.
func TestACorrectedSongKeepsItsNamesWhateverTheTabSays(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.writeAs(t, "Ada/"+leadOfTab, "", "")
	id := f.connect(t, "Ada", f.user)
	f.follow(t, f.user)

	song := f.ids(t, f.user)["LR"]
	f.correct(t, song, new("My Road"), nil)
	f.writeAs(t, "Ada/"+leadOfTab, "The Placeholders", "Long Road")
	f.read(t, id)
	f.requireSongs(t, "with the names of the tab", f.user, "Placeholders|My Road|"+leadOfTab)
	f.requireKept(t, "with the names of the tab", song, 0, 0)
}

// Tabs never join two folders. A song keeps what it has when a second folder with its name comes, and when it goes.
func TestTwoFoldersWhoseTabsSayOneNameStayTwoSongs(t *testing.T) {
	t.Parallel()

	const first, second = "Songs/Placeholders/LR/a.gp", "Songs/Placeholders/Road/b.gp"

	f := newFixture(t)
	f.writeAs(t, "Ada/"+first, "The Placeholders", "Long Road")
	id := f.connect(t, "Ada", f.user)
	f.requireSongs(t, "alone", f.user, "The Placeholders|Long Road|"+first)

	song := f.ids(t, f.user)["Long Road"]
	f.link(t, song, "tab")
	f.exec(t, `UPDATE song_entries SET note = 'page 42'`)

	f.writeAs(t, "Ada/"+second, "the placeholders", "LONG ROAD")
	f.read(t, id)
	f.requireSongs(t, "with a second one", f.user, "Placeholders|LR|"+first, "Placeholders|Road|"+second)
	f.requireKept(t, "with a second one", song, 1, 1)

	f.decide(t, id, "Songs/Placeholders/Road", library.ChoiceSingle)
	f.requireSongs(t, "alone again", f.user, "The Placeholders|Long Road|"+first)
	f.requireKept(t, "alone again", song, 1, 1)
}

// A folder that is called as the tab of another one says is a song of its own while it is there.
func TestAFolderCalledAsATabSaysComesAndGoes(t *testing.T) {
	t.Parallel()

	const folder = "Songs/The Placeholders/Long Road"

	for what, isLinked := range map[string]bool{"with a link": true, "without one": false} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.writeAs(t, "Ada/"+leadOfTab, "The Placeholders", "Long Road")
			id := f.connect(t, "Ada", f.user)
			f.follow(t, f.user)

			song, links := f.ids(t, f.user)["Long Road"], 0
			if isLinked {
				f.link(t, song, "tab")

				links = 1
			}

			f.exec(t, `UPDATE song_entries SET note = 'page 42'`)
			f.write(t, "Ada", folder+"/b.mp3")
			f.read(t, id)
			f.requireSongs(t, "with the folder", f.user,
				"Placeholders|LR|"+leadOfTab, "The Placeholders|Long Road|"+folder+"/b.mp3")
			f.requireKept(t, "with the folder", song, links, 1)

			second := f.ids(t, f.user)["Long Road"]
			f.link(t, second, "tab")
			f.decide(t, id, folder, library.ChoiceSingle)
			f.requireSongs(t, "without its files", f.user,
				"Placeholders|LR|"+leadOfTab, "The Placeholders|Long Road")
			f.requireKept(t, "without its files, the second", second, 1, 0)

			f.exec(t, `DELETE FROM song_links WHERE song_id = $1`, second)
			f.requireSongs(t, "alone again", f.user, "The Placeholders|Long Road|"+leadOfTab)
			f.requireKept(t, "alone again", song, links, 1)
		})
	}
}

// A name that the user gave to a song is not taken by a tab, and no file goes to that song.
func TestATabDoesNotTakeTheNameOfASongOfTheUser(t *testing.T) {
	t.Parallel()

	const other = "Songs/The Placeholders/Other/x.mp3"

	for what, tc := range map[string]struct {
		give func(t *testing.T, f *fixture) // the name to a song
		want []string
	}{
		"made by hand": {
			func(t *testing.T, f *fixture) {
				t.Helper()
				f.link(t, f.song(t, "The Placeholders", "Long Road"), "lesson")
			},
			[]string{"The Placeholders|Long Road", "The Placeholders|Other|" + other},
		},
		"corrected": {
			func(t *testing.T, f *fixture) {
				t.Helper()
				f.correct(t, f.ids(t, f.user)["Other"], new("Long Road"), nil)
			},
			[]string{"The Placeholders|Long Road|" + other},
		},
		"corrected and deleted": {
			func(t *testing.T, f *fixture) {
				t.Helper()

				id := f.ids(t, f.user)["Other"]
				f.correct(t, id, new("Long Road"), nil)
				f.deleteSong(t, id)
			},
			[]string{"The Placeholders|Long Road|" + other}, // stored as a deleted one
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.writeAs(t, "Ada/"+leadOfTab, "", "")
			id := f.connect(t, "Ada", f.user, other)
			f.follow(t, f.user)

			song := f.ids(t, f.user)["LR"]
			f.exec(t, `UPDATE song_entries SET note = 'page 42'`)
			tc.give(t, f)

			f.writeAs(t, "Ada/"+leadOfTab, "The Placeholders", "Long Road")
			f.read(t, id)
			f.requireSongs(t, what, f.user, append([]string{"Placeholders|LR|" + leadOfTab}, tc.want...)...)
			f.requireKept(t, what, song, 0, 1)
		})
	}
}

// The key of the names is unique at each moment, also while two songs change theirs (004/FR-003).
func TestTwoTabsSwapTheirNames(t *testing.T) {
	t.Parallel()

	const one, two = "Songs/Band/A/a.gp", "Songs/Band/B/b.gp"

	f := newFixture(t)
	f.writeAs(t, "Ada/"+one, "", "One")
	f.writeAs(t, "Ada/"+two, "", "Two")
	id := f.connect(t, "Ada", f.user)
	f.requireSongs(t, "before", f.user, "Band|One|"+one, "Band|Two|"+two)

	before := f.ids(t, f.user)

	f.writeAs(t, "Ada/"+one, "", "Two")
	f.writeAs(t, "Ada/"+two, "", "One")
	f.read(t, id)
	f.requireSongs(t, "swapped", f.user, "Band|Two|"+one, "Band|One|"+two)

	if after := f.ids(t, f.user); after["One"] != before["Two"] || after["Two"] != before["One"] {
		t.Errorf("songs = %v, want each with its files, before %v", after, before)
	}
}

// 004/FR-001: a tab that only another user sees names nothing.
func TestAPrivateTabNamesNoSongOfAnotherUser(t *testing.T) {
	t.Parallel()

	const sheet = folderOfTab + "/sheet.pdf"

	f := newFixture(t)
	other := f.newUser(t)
	f.writeAs(t, "Bea/"+leadOfTab, "The Placeholders", "Long Road")
	f.connect(t, "Bea", other)
	f.connect(t, "Ada", f.user, drumsOfTab)
	f.connect(t, "Shared", uuid.Nil(), sheet)
	f.requireSongs(t, "of the user", f.user, "Placeholders|LR|"+drumsOfTab+" "+sheet)
	f.requireSongs(t, "of the other one", other, "The Placeholders|Long Road|"+leadOfTab+" "+sheet)
}

func TestATabNamesItsFolderInAnotherLibrary(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Bea", f.user, drumsOfTab)
	f.follow(t, f.user)

	song := f.ids(t, f.user)["LR"]

	f.writeAs(t, "Ada/"+leadOfTab, "The Placeholders", "Long Road")
	f.connect(t, "Ada", f.user)
	f.requireSongs(t, "of two libraries", f.user, "The Placeholders|Long Road|"+drumsOfTab+" "+leadOfTab)
	f.requireKept(t, "of two libraries", song, 0, 0)
}

func TestUndoTakesAwayTheSongsThatTabsNamed(t *testing.T) {
	t.Parallel()

	const inBands = "Tabs/Bands/Placeholders/LR.gp"

	f := newFixture(t)
	f.writeAs(t, "Ada/"+inBands, "The Placeholders", "Long Road")
	id := f.connect(t, "Ada", f.user)
	f.decide(t, id, "Tabs/Bands", library.ChoiceSongs)
	f.requireSongs(t, "sorted", f.user, "The Placeholders|Long Road|"+inBands)
	f.undo(t, id, "Tabs/Bands")
	f.requireSongs(t, "undone", f.user)
}
