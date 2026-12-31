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

// writeTab writes a tab into the folder "Ada" that says this artist.
func (f *fixture) writeTab(t *testing.T, file, artist string) {
	t.Helper()

	var tab bytes.Buffer

	archive := zip.NewWriter(&tab)
	score, err := archive.Create("Content/score.gpif")
	requireNoError(t, "making a tab", err)

	// The title is not that of the folder.
	_, err = fmt.Fprintf(
		score,
		`<GPIF><Score><Title>Said by %s</Title><Artist>%s</Artist></Score></GPIF>`,
		file,
		artist,
	)
	requireNoError(t, "making a tab", errors.Join(err, archive.Close()))

	path := filepath.Join(f.root, "Ada", file)
	requireNoError(t, "making a folder", os.MkdirAll(filepath.Dir(path), 0o750))
	requireNoError(t, "writing a tab", os.WriteFile(path, tab.Bytes(), 0o600))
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
