package songs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that a file goes to the folder of its song (004/FR-019), by its user only and to a
// library that accepts files (004/FR-018), only when it is of a kind that belongs to a song (004/FR-023), that it is at
// once with its song and stays there (004/FR-022), and that what is refused leaves nothing, while what was there stays
// as it was (004/FR-020, 004/FR-021, 004/SC-006).

const content = "six strings"

// accepting connects the folder Ada with these files for f.user, who may add files to it.
func (f *fixture) accepting(t *testing.T, files ...string) uuid.UUID {
	t.Helper()
	requireNoError(t, "making the folder", os.MkdirAll(filepath.Join(f.root, "Ada"), 0o750))

	id := f.connect(t, "Ada", f.user, files...)
	f.accept(t, id, true)

	return id
}

func (f *fixture) accept(t *testing.T, id uuid.UUID, accepts bool) {
	t.Helper()
	requireNoError(t, "Change",
		f.libraries.Change(t.Context(), f.admin, id, library.ChangeInput{AcceptsFiles: &accepts}, client()))
}

// disk returns what is in the folder of the test: the content of each file, and "/" for a folder.
func (f *fixture) disk(t *testing.T) map[string]string {
	t.Helper()

	found := map[string]string{}
	root := os.DirFS(f.root)

	requireNoError(
		t,
		"walking the folder",
		fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				found[path] = "/"

				return err
			}

			read, err := fs.ReadFile(root, path)
			found[path] = string(read)

			return err //nolint:wrapcheck // The test prints it as it is.
		}),
	)

	return found
}

// song returns the ID of a song of f.user with this name, which it makes when there is none.
func (f *fixture) song(t *testing.T, artist, title string) uuid.UUID {
	t.Helper()

	song, _, err := f.songs.Create(t.Context(), f.user, title, artist)
	requireNoError(t, "Create", err)

	return song.ID
}

func newFile(to uuid.UUID, name string, from io.Reader) songs.NewFile {
	return songs.NewFile{Library: to, Name: name, Content: from}
}

func (f *fixture) add(t *testing.T, song, to uuid.UUID, name string) songs.Details {
	t.Helper()

	added, err := f.songs.AddFile(t.Context(), f.user, song, newFile(to, name, strings.NewReader(content)))
	requireNoError(t, "AddFile", err)

	return added
}

// during is the content of a file, before whose first part something happens.
type during struct {
	io.Reader

	happens func()
	once    sync.Once
}

func (d *during) Read(into []byte) (int, error) {
	d.once.Do(d.happens)

	return d.Reader.Read(into) //nolint:wrapcheck // The error of a reader has to stay as it is.
}

func TestAnAddedFileIsWithItsSongAtOnceAndStaysThere(t *testing.T) {
	t.Parallel()

	const folder = "Ada/Songs/ANN example/Old Tune"

	f := newFixture(t)
	id := f.accepting(t, "Songs/ANN example/Old Tune/tab.gp", "Tracks/Drums.mp3")
	f.follow(t, f.user)

	song := f.ids(t, f.user)["Old Tune"]
	f.exec(t, `UPDATE songs SET title = 'New Name', corrected = true WHERE id = $1`, song)

	want := f.disk(t)
	want[folder+"/solo.gp"], want[folder+"/tab (2).gp"] = content, content

	added := f.add(t, song, id, "../solo.gp")
	if len(added.Entries) != 2 || added.Entries[0].FileName != "solo.gp" || added.Entries[0].Automatic ||
		added.Title != "New Name" {
		t.Errorf("song = %+v, want one with solo.gp by the user, too", added)
	}

	f.add(t, song, id, "tab.gp")

	if got := f.disk(t); !maps.Equal(got, want) {
		t.Errorf("the disk has %q, want %q", got, want)
	}

	var facts int

	requireNoError(t, "counting the facts", f.pool.QueryRow(t.Context(),
		`SELECT count(*) FROM files WHERE facts_state = 'waiting'`).Scan(&facts))

	if facts != 0 {
		t.Errorf("%d files wait to be asked for their facts, want none", facts)
	}

	all := "ANN example|New Name|Songs/ANN example/Old Tune/solo.gp Songs/ANN example/Old Tune/tab (2).gp " +
		"Songs/ANN example/Old Tune/tab.gp"
	f.requireSongs(t, "at once", f.user, all)
	f.read(t, id)
	f.requireSongs(t, "after a reading", f.user, all)
}

func TestWhereAnAddedFileGoes(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	other := f.connect(t, "Bea", f.user, "Songs/BOB sample/Far Away/tab.gp")
	id := f.accepting(t, longRoad)
	f.follow(t, f.user)

	for _, tc := range []struct{ what, artist, title, want string }{
		{"a song that is one file", "Ann Example", "Long Road", "Songs/Ann Example/Long Road/new.mp3"},
		{"a song of another library", "Bob Sample", "Far Away", "Songs/BOB sample/Far Away/new.mp3"},
		{"a song without a place", "Cat/Dog", "What?..", "Songs/Cat Dog/What?/new.mp3"},
	} {
		song := f.song(t, tc.artist, tc.title)
		f.add(t, song, id, "new.mp3")

		if got := f.disk(t)["Ada/"+tc.want]; got != content {
			t.Errorf("%s: there is no %s", tc.what, tc.want)
		}

		f.read(t, id)
		f.follow(t, f.user)

		var attached int

		requireNoError(t, tc.what, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM song_entries
			JOIN files USING (entry_id) WHERE song_id = $1 AND path = $2 AND NOT automatic`, song, tc.want).Scan(&attached))

		if attached != 1 {
			t.Errorf("%s: the file is not with the song", tc.what)
		}
	}

	if got := f.ids(t, f.user); len(got) != 3 || got["What?.."] == uuid.Nil() {
		t.Errorf("songs = %v, want no other one, and each by its name", got)
	}

	refused := newFile(other, "new.mp3", strings.NewReader(content))
	if _, err := f.songs.AddFile(t.Context(), f.user, f.song(t, "Bob Sample", "Far Away"), refused); !errors.Is(
		err, library.ErrLibraryNotFound,
	) {
		t.Errorf("a library that does not accept files: %v, want ErrLibraryNotFound", err)
	}
}

// A folder is found again by the name that it has, though ToneSmith would not make one whose name ends in a dot.
func TestAnAddedFileGoesToAFolderWhoseNameEndsInADot(t *testing.T) {
	t.Parallel()

	const byJunior, numbered = "Songs/The Examples Jr./Blue Door.gp", "Songs/Ann Example/Blue Door No..gp"

	for what, tc := range map[string]struct{ there, artist, title, want string }{
		"an artist with a dot":     {byJunior, "The Examples Jr.", "Blue Door", "Songs/The Examples Jr./Blue Door"},
		"a title with a dot":       {numbered, "Ann Example", "Blue Door No.", "Songs/Ann Example/Blue Door No."},
		"a new song of the artist": {byJunior, "The Examples Jr.", "New Tune", "Songs/The Examples Jr./New Tune"},
		"the artist typed without": {byJunior, "the examples jr", "New Tune", "Songs/The Examples Jr./New Tune"},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			id := f.accepting(t, tc.there)
			song := f.song(t, tc.artist, tc.title)
			before := f.ids(t, f.user)

			want := f.disk(t)
			want["Ada/"+tc.want], want["Ada/"+tc.want+"/solo.gp"] = "/", content

			f.add(t, song, id, "solo.gp")

			if got := f.disk(t); !maps.Equal(got, want) {
				t.Errorf("the disk has %q, want %q", got, want)
			}

			f.read(t, id)
			f.follow(t, f.user)

			if got := f.ids(t, f.user); !maps.Equal(got, before) {
				t.Errorf("songs = %v, want no other than %v", got, before)
			}
		})
	}
}

// The folder that has exactly the name of the artist goes first.
func TestAnAddedFileGoesToTheFolderOfItsOwnArtist(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.accepting(t, "Songs/The Examples/One.gp", "Songs/The Examples./Two.gp")
	f.follow(t, f.user)
	f.add(t, f.song(t, "The Examples.", "New Tune"), id, "solo.gp")

	if got := f.disk(t); got["Ada/Songs/The Examples./New Tune/solo.gp"] != content {
		t.Errorf("the disk has %q, want the file with the artist whose name has the dot", got)
	}
}

// A song keeps its place when the user corrects its title, so a file goes there, and no folder makes a second song when
// the title is corrected again.
func TestAnAddedFileGoesToThePlaceOfACorrectedSong(t *testing.T) {
	t.Parallel()

	for what, tc := range map[string]struct{ title, want string }{
		"a song that is one file":   {"Long Road", "Songs/Ann Example/Long Road/new.mp3"},
		"a song of another library": {"Far Away", "Songs/BOB sample/Far Away/new.mp3"},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.connect(t, "Bea", f.user, "Songs/BOB sample/Far Away/tab.gp")
			id := f.accepting(t, longRoad)
			f.follow(t, f.user)

			song := f.ids(t, f.user)[tc.title]
			correct := func(title string) {
				f.exec(t, `UPDATE songs SET title = $2, corrected = true WHERE id = $1`, song, title)
			}

			correct("New Name")
			f.add(t, song, id, "new.mp3")

			if got := f.disk(t); got["Ada/"+tc.want] != content {
				t.Errorf("the disk has %q, want %s", got, tc.want)
			}

			correct("Newer Name")
			f.read(t, id)
			f.follow(t, f.user)

			if got := f.ids(t, f.user); len(got) != 2 || got["Newer Name"] != song {
				t.Errorf("songs = %v, want the corrected one and the other one", got)
			}
		})
	}
}

// A song can have its folder below one that was sorted, too. The file is of the same song after the next reading, and
// makes no other one.
func TestAnAddedFileGoesToTheFolderThatTheSongHas(t *testing.T) {
	t.Parallel()

	const (
		bands, band      = "Tabs/Bands", "Tabs/Bands/The Placeholders"
		inSongs, inBands = "Songs/The Placeholders/Long Road/lead.gp", bandLead
	)

	for what, tc := range map[string]struct {
		files   []string
		tabs    map[string]string // which say these artists
		choices map[string]string
		gone    string // what is not there any more
		// The song, which is made when there is none.
		artist, title, want string
	}{
		"a song that is one file": {
			files: []string{bandDoor, "Songs/The Placeholders/Other.gp"}, choices: map[string]string{bands: "songs"},
			artist: "The Placeholders", title: "Blue Door", want: band + "/Blue Door",
		},
		"a folder by artist": {
			files: []string{bandDrums}, choices: map[string]string{bands: "songs"},
			artist: "The Placeholders", title: "Long Road", want: band + "/Long Road",
		},
		"a folder that is one song": {
			files: []string{packDrums}, tabs: map[string]string{packFirst: "The Placeholders"},
			choices: map[string]string{pack: "song"},
			artist:  "The Placeholders", title: "Long Road", want: pack,
		},
		"one song, whose artist is no name of a folder": {
			tabs: map[string]string{packFirst: "The/Placeholders"}, choices: map[string]string{pack: "song"},
			artist: "The/Placeholders", title: "Long Road", want: pack,
		},
		"another song in a folder that is one": {
			files: []string{packDrums}, choices: map[string]string{pack: "song", pack + "/Live": "song"},
			tabs:   map[string]string{packFirst: "The Placeholders", pack + "/Live/a.gp": "The Examples"},
			artist: "The Examples", title: "Live", want: pack + "/Live",
		},
		"folders in both, the first by path": {
			files: []string{inBands, inSongs}, choices: map[string]string{bands: "songs"},
			artist: "The Placeholders", title: "Long Road", want: "Songs/The Placeholders/Long Road",
		},
		"folders in both, the one that is there": {
			files: []string{inBands, inSongs}, choices: map[string]string{bands: "songs"}, gone: "Songs",
			artist: "The Placeholders", title: "Long Road", want: band + "/Long Road",
		},
		"a folder before a single file": {
			files:   []string{"Songs/The Placeholders/Long Road.gp", inBands},
			choices: map[string]string{bands: "songs"},
			artist:  "The Placeholders", title: "Long Road", want: band + "/Long Road",
		},
		"a file that is there before a folder that is gone": {
			files:   []string{inSongs, band + "/Long Road.gp"},
			choices: map[string]string{bands: "songs"}, gone: "Songs",
			artist: "The Placeholders", title: "Long Road", want: band + "/Long Road",
		},
		"only a folder that is gone": {
			files: []string{bandDrums}, choices: map[string]string{bands: "songs"}, gone: "Tabs",
			artist: "The Placeholders", title: "Long Road", want: band + "/Long Road",
		},
		"a new song of an artist with a folder": {
			files: []string{bandDoor}, choices: map[string]string{bands: "songs"},
			artist: "the placeholders", title: "New Tune", want: band + "/New Tune",
		},
		"a new song of another artist": {
			files: []string{bandDoor}, choices: map[string]string{bands: "songs"},
			artist: "The Examples", title: "New Tune", want: "Songs/The Examples/New Tune",
		},
		"an artist whose folder is sorted as single entries": {
			files: []string{bandDoor}, choices: map[string]string{bands: "songs", band: "single"},
			artist: "The Placeholders", title: "New Tune", want: "Songs/The Placeholders/New Tune",
		},
		"a folder beside the file that is sorted as single entries": {
			files:   []string{bandDoor, band + "/Blue Door/a.gp"},
			choices: map[string]string{bands: "songs", band + "/Blue Door": "single"},
			artist:  "The Placeholders", title: "Blue Door", want: "Songs/The Placeholders/Blue Door",
		},
		"a folder that was not sorted": {
			files:  []string{bandLead},
			artist: "The Placeholders", title: "Long Road", want: "Songs/The Placeholders/Long Road",
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			for file, artist := range tc.tabs {
				f.writeTab(t, file, artist)
			}

			id := f.accepting(t, tc.files...)
			for path, choice := range tc.choices {
				f.decide(t, id, path, choice)
			}

			if tc.gone != "" {
				// A name that no reading looks into.
				f.move(t, tc.gone, "."+tc.gone)
				f.read(t, id)
			}

			f.follow(t, f.user)
			song := f.song(t, tc.artist, tc.title)
			f.requireAddedTo(t, id, song, tc.want)
		})
	}
}

// requireAddedTo adds a file to the song and requires it in this folder, with the song also after a reading, and no
// other songs than before.
func (f *fixture) requireAddedTo(t *testing.T, id, song uuid.UUID, folder string) {
	t.Helper()

	before := f.countSongs(t)
	f.add(t, song, id, "new.mp3")

	if got := f.disk(t); got["Ada/"+folder+"/new.mp3"] != content {
		t.Errorf("the disk has %q, want the file in %s", slices.Sorted(maps.Keys(got)), folder)
	}

	f.read(t, id)
	f.follow(t, f.user)

	var with []uuid.UUID

	requireNoError(t, "looking for the song of the file", f.pool.QueryRow(t.Context(),
		`SELECT coalesce(array_agg(song_id), '{}') FROM song_entries JOIN files USING (entry_id)
		WHERE path = $1 AND NOT detached`, folder+"/new.mp3").Scan(&with))

	if !slices.Equal(with, []uuid.UUID{song}) {
		t.Errorf("the file is with the songs %v, want only %s", with, song)
	}

	if after := f.countSongs(t); after != before {
		t.Errorf("%d songs, want %d as before", after, before)
	}
}

func (f *fixture) countSongs(t *testing.T) int {
	t.Helper()

	rows, err := dbq.New(f.pool).ListSongsToFollow(t.Context(), f.user)
	requireNoError(t, "ListSongsToFollow", err)

	return len(rows)
}

// The folder has another name than the song shows, and no artist while no tab says one.
func TestAnAddedFileGoesToTheSortedFolderOfACorrectedSong(t *testing.T) {
	t.Parallel()

	for what, tc := range map[string]struct{ said, folder, choice, title, want string }{
		"one song without an artist": {"", pack, "song", "Long Road", pack},
		"one song":                   {"The Examples", pack, "song", "Long Road", pack},
		"songs by artist":            {"", "Packs", "songs", "Said by " + packFirst, "Packs/Long Road/a"},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.writeTab(t, packFirst, tc.said)
			id := f.accepting(t)
			f.decide(t, id, tc.folder, tc.choice)
			f.follow(t, f.user)

			song := f.ids(t, f.user)[tc.title]
			f.correct(t, song, new("New Name"), new("Ann/Example"))
			f.requireAddedTo(t, id, song, tc.want)

			f.correct(t, song, new("Newer Name"), nil)
			f.read(t, id)
			f.follow(t, f.user)

			if got := f.ids(t, f.user); len(got) != 1 || got["Newer Name"] != song {
				t.Errorf("songs = %v, want only the corrected one", got)
			}
		})
	}
}

// The name in the folder is that of the song from now on, also when it is in a sorted folder.
func TestASongTakesThePlaceOfItsFirstFileInASortedFolder(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.accepting(t, bandDoor)
	f.decide(t, id, "Tabs/Bands", library.ChoiceSongs)
	f.follow(t, f.user)

	song := f.song(t, "The Placeholders", "What?/..")
	f.requireAddedTo(t, id, song, "Tabs/Bands/The Placeholders/What?")
	f.requireAddedTo(t, id, f.song(t, "Ann/Example", "One"), "Songs/Ann Example/One")
}

// The new tab is the first of the folder now, so its artist is that of the song.
func TestAnAddedTabCanSayAnotherArtistForItsFolder(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.writeTab(t, packFirst, "The Placeholders")
	f.writeTab(t, "Other/0.gp", "The Examples")
	id := f.accepting(t)
	f.decide(t, id, pack, library.ChoiceSong)
	f.follow(t, f.user)

	song := f.ids(t, f.user)["Long Road"]
	_, err := f.songs.AddFile(t.Context(), f.user, song,
		newFile(id, "0.gp", strings.NewReader(f.disk(t)["Ada/Other/0.gp"]+" ")))
	requireNoError(t, "AddFile", err)
	f.read(t, id)
	f.requireSongs(t, "after a reading", f.user, "The Examples|Long Road|"+pack+"/0.gp "+packFirst)

	if f.ids(t, f.user)["Long Road"] != song {
		t.Error("the song is another one")
	}
}

// The folder that a song has counts, whatever its tab calls it. In a library without one, the new folder is called like
// that of the other library.
func TestAnAddedFileGoesToTheFolderOfASongThatItsTabNames(t *testing.T) {
	t.Parallel()

	const (
		inSongs = "Songs/Placeholders/Long Road"
		inBands = "Tabs/Bands/Placeholders/Long Road"
	)

	for what, tc := range map[string]struct {
		tab    string // with its library
		artist string
		want   string
	}{
		"a single file":                    {"Ada/" + inSongs + ".gp", "The/Placeholders", inSongs},
		"a folder":                         {"Ada/" + inSongs + "/lead.gp", "The/Placeholders", inSongs},
		"a single file in a sorted folder": {"Ada/" + inBands + ".gp", "The/Placeholders", inBands},
		"a folder in a sorted one":         {"Ada/" + inBands + "/lead.gp", "The/Placeholders", inBands},
		"a single file of another library": {"Bea/" + inSongs + ".gp", "The/Placeholders", inSongs},
		"a folder of another library":      {"Bea/" + inSongs + "/lead.gp", "The/Placeholders", inSongs},
		// No folder is the same place as this one, so the names of the tab count.
		"a file directly in Songs": {"Ada/Songs/x1.gp", "The Placeholders", "Tabs/Bands/The Placeholders/Road No. 1"},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.writeAs(t, tc.tab, tc.artist, "Road No. 1")
			f.connect(t, "Bea", f.user, "Tracks/1.mp3")

			// The folder of an artist that is called as the tab says is not that of the song.
			id := f.accepting(t, "Tracks/2.mp3", "Tabs/Bands/The Placeholders/Other.gp")
			f.decide(t, id, "Tabs/Bands", library.ChoiceSongs)
			f.follow(t, f.user)

			song := f.ids(t, f.user)["Road No. 1"]
			f.requireAddedTo(t, id, song, tc.want)

			if got := f.ids(t, f.user)["Road No. 1"]; got != song {
				t.Errorf("the song is %s, want %s as before", got, song)
			}
		})
	}
}

// The new tab can say other names than the ones before it. Then the folder names the song, which stays the same one.
func TestAnAddedTabThatDisagreesMakesNoSecondSong(t *testing.T) {
	t.Parallel()

	for what, there := range map[string]string{
		"a single file":            "Ada/Songs/Placeholders/LR.gp",
		"a folder":                 "Ada/" + leadOfTab,
		"a folder of another one":  "Bea/" + leadOfTab,
		"a file of another folder": "Bea/Songs/Placeholders/LR.gp",
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.writeAs(t, there, "The Placeholders", "Long Road")
			f.connect(t, "Bea", f.user, "Tracks/1.mp3")
			id := f.accepting(t, "Tracks/2.mp3")
			f.follow(t, f.user)

			song := f.ids(t, f.user)["Long Road"]
			f.link(t, song, "tab")

			_, err := f.songs.AddFile(t.Context(), f.user, song,
				newFile(id, "new.gp", bytes.NewReader(tab(t, "The Examples", "Old Tune"))))
			requireNoError(t, "AddFile", err)

			_, path, _ := strings.Cut(there, "/")
			for _, when := range []string{"at once", "after a reading"} {
				f.requireSongs(t, when, f.user, "Placeholders|LR|"+path+" "+folderOfTab+"/new.gp")
				f.requireKept(t, when, song, 1, 0)
				f.read(t, id)
			}
		})
	}
}

// 004/FR-019, 004/FR-022: a user tells two versions apart by the title, though their tabs say the same one.
func TestAddedTabsThatSayOneNameStayWithTheirSongs(t *testing.T) {
	t.Parallel()

	const byArtist = "Songs/The Placeholders/"

	for what, tc := range map[string]struct {
		there  string // a tab that says the name, too
		byHand bool   // whether the user made a song of the name
		titles []string
	}{
		"beside a song of that name": {byArtist + "Long Road/lead.gp", false, []string{"Long Road (Acoustic)"}},
		"beside a song made by hand": {"", true, []string{"Long Road (Acoustic)"}},
		"two new songs":              {"", false, []string{"One", "Two"}},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)

			var want []string

			if tc.there != "" {
				f.writeAs(t, "Ada/"+tc.there, "The Placeholders", "Long Road")
				want = append(want, "The Placeholders|Long Road|"+tc.there)
			}

			id := f.accepting(t, "Tracks/1.mp3")

			if tc.byHand {
				f.song(t, "The Placeholders", "Long Road")

				want = append(want, "The Placeholders|Long Road")
			}

			for _, title := range tc.titles {
				song := f.song(t, "The Placeholders", title)

				for name, content := range map[string][]byte{
					"a.gp": tab(t, "The Placeholders", "Long Road"), "b.mp3": []byte(title),
				} {
					_, err := f.songs.AddFile(t.Context(), f.user, song, newFile(id, name, bytes.NewReader(content)))
					requireNoError(t, title+", "+name, err)
				}

				folder := byArtist + title
				want = append(want, "The Placeholders|"+title+"|"+folder+"/a.gp "+folder+"/b.mp3")
			}

			f.requireSongs(t, "at once", f.user, want...)
			f.read(t, id)
			f.requireSongs(t, "after a reading", f.user, want...)
		})
	}
}

// The folder made for the song of a file directly in Songs is only its by its name, and that of a folder of another
// library that is one song has the names of that one. Neither makes a second song, whatever the new tab says.
func TestAnAddedTabMakesNoSecondSongWithoutAFolderInTheLayout(t *testing.T) {
	t.Parallel()

	const loose = "Songs/x1.gp"

	for what, tc := range map[string]struct{ there, sorted, title, want string }{
		"a file directly in Songs": {
			"Ada/" + loose, "", "Long Road",
			"The Placeholders|Long Road|Songs/The Placeholders/Long Road/new.gp " + loose,
		},
		"one song of another library": {
			"Bea/" + packFirst, pack, "Long Road",
			"The Examples|Old Tune|" + packFirst + " Songs/The Placeholders/Long Road/new.gp",
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.writeAs(t, tc.there, "The Placeholders", "Long Road")
			theirs := f.connect(t, "Bea", f.user, "Tracks/1.mp3")
			id := f.accepting(t, "Tracks/2.mp3")

			if tc.sorted != "" {
				f.decide(t, theirs, tc.sorted, library.ChoiceSong)
			}

			f.follow(t, f.user)

			song := f.ids(t, f.user)[tc.title]
			f.link(t, song, "tab")

			_, err := f.songs.AddFile(t.Context(), f.user, song,
				newFile(id, "new.gp", bytes.NewReader(tab(t, "The Examples", "Old Tune"))))
			requireNoError(t, "AddFile", err)

			for _, when := range []string{"at once", "after a reading"} {
				f.requireSongs(t, when, f.user, tc.want)
				f.requireKept(t, when, song, 1, 0)
				f.read(t, id)
			}
		})
	}
}

// The folder of the song is called as the tab of another one says, which then has the name of its own folder.
func TestTheFolderOfAnAddedFileCanHaveTheNameOfAnotherTab(t *testing.T) {
	t.Parallel()

	const lead = "Songs/The Placeholders/LR/lead.gp"

	f := newFixture(t)
	f.writeAs(t, "Ada/"+lead, "The Placeholders", "What")
	id := f.accepting(t)
	f.follow(t, f.user)

	song := f.song(t, "The Placeholders", "What/..") // no name for a folder
	f.requireAddedTo(t, id, song, "Songs/The Placeholders/What")
	f.requireSongs(t, "after it", f.user, "The Placeholders|LR|"+lead,
		"The Placeholders|What/..|Songs/The Placeholders/What/new.mp3")
}

// Nowhere in the library would the file be of this song.
func TestAFileWithoutAFolderForItsSongIsRefused(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.writeTab(t, packFirst, "The/Placeholders")
	shared := f.connect(t, "Ada", uuid.Nil())
	_, err := f.placements.Decide(t.Context(), f.admin, true,
		library.Decision{Library: shared, Path: pack, Choice: library.ChoiceSong})
	requireNoError(t, "Decide", err)

	id := f.connect(t, "Bea", f.user, longRoad, oldTune)
	f.accept(t, id, true)
	f.follow(t, f.user)

	song := f.ids(t, f.user)["Old Tune"]
	f.correct(t, song, new("My Tune"), nil)
	f.decide(t, id, "Songs/Ann Example/Old Tune", library.ChoiceSingle)

	before := f.disk(t)

	for want, song := range map[error]uuid.UUID{
		library.ErrNoFolderName: f.song(t, "The/Placeholders", "Long Road"),
		library.ErrNoFolder:     song,
	} {
		_, err = f.songs.AddFile(t.Context(), f.user, song, newFile(id, "new.gp", strings.NewReader(content)))
		if !errors.Is(err, want) {
			t.Errorf("AddFile = %v, want %v", err, want)
		}
	}

	if got := f.disk(t); !maps.Equal(got, before) {
		t.Errorf("the disk has %q, want %q", got, before)
	}
}

// The disk is searched without regard to upper and lower case and to how an accent is written, so a decision about the
// folder that would be found counts in any spelling.
func TestAFolderThatIsSortedIsNotUsedInAnotherSpelling(t *testing.T) {
	t.Parallel()

	for what, tc := range map[string]struct{ there, sorted, choice, artist string }{
		"the artist below songs in lower case": {
			"songs/The Placeholders/Other.gp", "songs/The Placeholders", "single", "The Placeholders",
		},
		"songs in lower case": {"songs/The Placeholders/Other.gp", "songs", "single", "The Placeholders"},
		"the artist": {
			"Songs/the placeholders/Other.gp", "Songs/the placeholders", "single", "The Placeholders",
		},
		"the title": {
			"Songs/The Placeholders/new/a.gp", "Songs/The Placeholders/new", "single", "The Placeholders",
		},
		"the artist as one song": {
			"songs/The Placeholders/Other.gp", "songs/The Placeholders", "song", "The Placeholders",
		},
		"an accent of its own": {
			"Songs/Rene\u0301 Example/Other.gp", "Songs/Rene\u0301 Example", "single", "Ren\u00e9 Example",
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			id := f.accepting(t, tc.there)
			f.decide(t, id, tc.sorted, tc.choice)

			song, before := f.song(t, tc.artist, "New"), f.disk(t)

			_, err := f.songs.AddFile(t.Context(), f.user, song, newFile(id, "new.gp", strings.NewReader(content)))
			if !errors.Is(err, library.ErrNoFolder) {
				t.Errorf("AddFile = %v, want ErrNoFolder", err)
			}

			if got := f.disk(t); !maps.Equal(got, before) {
				t.Errorf("the disk has %q, want %q", got, before)
			}
		})
	}
}

// Nobody who is refused has sent the file in vain, and nothing is made.
func TestWhatIsRefusedBeforeTheContentIsRead(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.accepting(t, oldTune)
	theirs := f.connect(t, "Bea", f.admin, "Tracks/Drums.mp3")
	f.accept(t, theirs, true)
	shared := f.connect(t, "Cid", uuid.Nil(), "Tracks/Drums.mp3")

	song, noArtist, unsafe := f.song(t, "Ann Example", "Old Tune"), f.song(t, "", "Old Tune"), f.song(t, "...", "Dots")
	deleted := f.song(t, "Ann Example", "Gone")
	f.exec(t, `UPDATE songs SET deleted = true, place_title = title WHERE id = $1`, deleted)

	nowhere := f.song(t, "Ann Example", "Nowhere")
	f.exec(t, `UPDATE songs SET place_artist = '..', place_title = 'Nowhere' WHERE id = $1`, nowhere)

	before := f.disk(t)

	for what, tc := range map[string]struct {
		user, song, library uuid.UUID
		name                string
		want                error
	}{
		"the song of another user":    {f.admin, song, theirs, "new.gp", songs.ErrSongNotFound},
		"an unknown song":             {f.user, uuid.NewV7(), id, "new.gp", songs.ErrSongNotFound},
		"a deleted song":              {f.user, deleted, id, "new.gp", songs.ErrSongNotFound},
		"no artist":                   {f.user, noArtist, id, "new.gp", songs.ErrSongWithoutArtist},
		"no artist nor a library":     {f.user, noArtist, theirs, "new.gp", songs.ErrSongWithoutArtist},
		"the library of another user": {f.user, song, theirs, "new.gp", library.ErrLibraryNotFound},
		"a shared library":            {f.user, song, shared, "new.gp", library.ErrLibraryNotFound},
		"no library and no kind":      {f.user, song, uuid.NewV7(), "new.exe", library.ErrLibraryNotFound},
		"an e-book":                   {f.user, song, id, "new.epub", library.ErrFileKind},
		"no kind":                     {f.user, song, id, "gp", library.ErrFileKind},
		"nothing but an ending":       {f.user, song, id, "...gp", library.ErrFileName},
		"no name for a folder":        {f.user, unsafe, id, "new.gp", library.ErrFileName},
		"a place that is no folder":   {f.user, nowhere, id, "new.gp", library.ErrFileName},
	} {
		body := &during{strings.NewReader(content), func() { t.Errorf("%s: the content was read", what) }, sync.Once{}}

		_, err := f.songs.AddFile(t.Context(), tc.user, tc.song, newFile(tc.library, tc.name, body))
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", what, err, tc.want)
		}
	}

	if got := f.disk(t); !maps.Equal(got, before) {
		t.Errorf("the disk has %q, want %q", got, before)
	}
}

func TestAFileThatDoesNotArriveLeavesNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.accepting(t, oldTune)
	song := f.song(t, "Bob Sample", "New")
	before := f.disk(t)
	broken := errors.New("the client is gone")

	for what, tc := range map[string]struct {
		content io.Reader
		want    error
	}{
		"empty":       {strings.NewReader(""), library.ErrFileEmpty},
		"interrupted": {io.MultiReader(strings.NewReader(content), &during{happens: func() {}, Reader: failing{broken}}), broken},
	} {
		_, err := f.songs.AddFile(t.Context(), f.user, song, newFile(id, "new.gp", tc.content))
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", what, err, tc.want)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	body := &during{strings.NewReader(content), cancel, sync.Once{}}

	if _, err := f.songs.AddFile(ctx, f.user, song, newFile(id, "new.gp", body)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v, want context.Canceled", err)
	}

	if got := f.disk(t); !maps.Equal(got, before) {
		t.Errorf("the disk has %q, want %q", got, before)
	}
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

// uploads returns uploads over the songs of f, and one of size bytes that was started for the song.
func (f *fixture) uploads(t *testing.T, song, to uuid.UUID, size int) (*songs.Uploads, uuid.UUID) {
	t.Helper()

	uploads := songs.NewUploads(f.songs.AddFile, testutil.NewLogCapture(t).Logger())
	t.Cleanup(uploads.Close)

	started, err := uploads.Start(t.Context(), f.user, song,
		songs.UploadedFile{Library: to, Name: "new.gp", Size: int64(size)})
	requireNoError(t, "Start", err)

	return uploads, started.ID
}

func TestAFileInPiecesIsInItsFolder(t *testing.T) {
	t.Parallel()

	// More than is copied at once.
	whole := strings.Repeat(content, 20_000)
	first, second := len(whole)/3, len(whole)/2

	f := newFixture(t)
	id := f.accepting(t, oldTune)
	song := f.song(t, "Bob Sample", "New")

	want := f.disk(t)
	want["Ada/Songs/Bob Sample"], want["Ada/Songs/Bob Sample/New"] = "/", "/"
	want["Ada/Songs/Bob Sample/New/new.gp"] = whole

	uploads, upload := f.uploads(t, song, id, len(whole))
	broken := errors.New("the client is gone")

	_, err := uploads.Receive(t.Context(), f.user, upload, 0, strings.NewReader(whole[:first]))
	requireNoError(t, "the first piece", err)

	_, err = uploads.Receive(t.Context(), f.user, upload, int64(first),
		io.MultiReader(strings.NewReader(whole[first:second]), iotest.ErrReader(broken)))
	if !errors.Is(err, broken) {
		t.Fatalf("the piece that breaks off: %v, want its error", err)
	}

	there, err := uploads.Get(f.user, upload)
	if err != nil || there.Received != int64(second) || there.Song != nil {
		t.Fatalf("Get = %+v, %v, want %d bytes without a song", there, err, second)
	}

	done, err := uploads.Receive(t.Context(), f.user, upload, there.Received, strings.NewReader(whole[second:]))
	requireNoError(t, "the last piece", err)

	if done.Song == nil || done.Song.ID != song || len(done.Song.Entries) != 1 {
		t.Errorf("song = %+v, want it with the file", done.Song)
	}

	// Compared as a whole, so nothing unfinished is left.
	if got := f.disk(t); !maps.Equal(got, want) {
		t.Errorf("the disk has %d entries, want %d, the file with all its bytes among them", len(got), len(want))
	}
}

func TestAStoppedUploadLeavesNothing(t *testing.T) {
	t.Parallel()

	for what, end := range map[string]func(uploads *songs.Uploads, user, id uuid.UUID) error{
		"stopped": (*songs.Uploads).Stop,
		"closed": func(uploads *songs.Uploads, _, _ uuid.UUID) error {
			uploads.Close()

			return nil
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			id := f.accepting(t, oldTune)
			song := f.song(t, "Bob Sample", "New")
			before := f.disk(t)

			uploads, upload := f.uploads(t, song, id, 2*len(content))
			_, err := uploads.Receive(t.Context(), f.user, upload, 0, strings.NewReader(content))
			requireNoError(t, "Receive", err)

			if got := f.disk(t); len(got) != len(before)+3 {
				t.Errorf("the disk has %q, want two new folders and the unfinished file, too", got)
			}

			requireNoError(t, what, end(uploads, f.user, upload))

			if got := f.disk(t); !maps.Equal(got, before) {
				t.Errorf("the disk has %q, want %q", got, before)
			}
		})
	}
}

func TestAFolderThatCannotBeWrittenToIsToldWithoutItsName(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root may write to every folder")
	}

	f := newFixture(t)
	id := f.accepting(t, oldTune, "Songs/Bob Sample/New") // a file in the place of a folder
	old, taken := f.song(t, "Ann Example", "Old Tune"), f.song(t, "Bob Sample", "New")
	folder := filepath.Join(f.root, "Ada", "Songs", "Ann Example", "Old Tune")

	refused := func(what string, song uuid.UUID) {
		t.Helper()

		_, err := f.songs.AddFile(t.Context(), f.user, song, newFile(id, "new.gp", strings.NewReader(content)))
		if !errors.Is(err, library.ErrLibraryNotWritable) || strings.Contains(err.Error(), "Tune") {
			t.Errorf("%s: %v, want ErrLibraryNotWritable without a name", what, err)
		}
	}

	refused("a file in the place of the folder", taken)
	requireNoError(t, "taking the right to write away", os.Chmod(folder, 0o500))
	refused("without the right to write", old)
	requireNoError(t, "giving the right back", os.Chmod(folder, 0o700))
	requireNoError(t, "moving the library", os.Rename(filepath.Join(f.root, "Ada"), filepath.Join(f.root, "Away")))
	refused("out of reach", old)

	// It is offered all the same: whether it can be reached shows only when a file is added.
	f.read(t, id)

	if got, err := f.songs.AddTo(t.Context(), f.user); err != nil || len(got) != 1 || got[0].ID != id {
		t.Errorf("AddTo = %v, %v, want the library", got, err)
	}
}

// What changes while the content comes in does not take back that the file is there.
func TestWhatHappensWhileAFileComesIn(t *testing.T) {
	t.Parallel()

	const added = "Ada/Songs/Ann Example/Old Tune/new.gp"

	for what, tc := range map[string]struct {
		happens func(t *testing.T, f *fixture, id, song uuid.UUID)
		want    error
		moved   bool
	}{
		"adding ended": {happens: func(t *testing.T, f *fixture, id, _ uuid.UUID) {
			t.Helper()
			f.accept(t, id, false)
		}},
		"the song was deleted": {happens: func(t *testing.T, f *fixture, _, song uuid.UUID) {
			t.Helper()
			f.exec(t, `UPDATE songs SET deleted = true WHERE id = $1`, song)
		}, want: library.ErrFileKept},
		"the library got another user": {happens: func(t *testing.T, f *fixture, id, _ uuid.UUID) {
			t.Helper()
			f.exec(t, `UPDATE libraries SET owner_id = $2 WHERE id = $1`, id, f.admin)
		}, want: library.ErrFileKept},
		"the library was disconnected": {happens: func(t *testing.T, f *fixture, id, _ uuid.UUID) {
			t.Helper()
			requireNoError(t, "Disconnect", f.libraries.Disconnect(t.Context(), f.admin, id, client()))
		}, want: library.ErrFileKept},
		"the folder was moved": {happens: func(t *testing.T, f *fixture, _, _ uuid.UUID) {
			t.Helper()
			f.move(t, "Songs/Ann Example", "Songs/Away")
		}, want: library.ErrFileKept, moved: true},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			id := f.accepting(t, oldTune)
			song := f.song(t, "Ann Example", "Old Tune")

			body := &during{Reader: strings.NewReader(content), happens: func() {
				if held := f.pool.Stat().AcquiredConns(); held != 0 {
					t.Errorf("%d connections are held while the content comes in", held)
				}

				tc.happens(t, f, id, song)
			}}

			details, err := f.songs.AddFile(t.Context(), f.user, song, newFile(id, "new.gp", body))
			if !errors.Is(err, tc.want) || err != nil && strings.Contains(err.Error(), "Example") {
				t.Fatalf("AddFile = %v, want %v without a name", err, tc.want)
			}

			if tc.want == nil && len(details.Entries) != 2 {
				t.Errorf("entries = %+v, want the new one, too", details.Entries)
			}

			path := added
			if tc.moved {
				path = "Ada/Songs/Away/Old Tune/new.gp"
			}

			if got := f.disk(t); got[path] != content {
				t.Errorf("the disk has %q, want %s", got, path)
			}
		})
	}
}

// whileOthersWork runs work while the library is read, and the songs of f.user follow it, again and again.
func (f *fixture) whileOthersWork(t *testing.T, id uuid.UUID, work func()) {
	t.Helper()

	var (
		done   atomic.Bool
		others sync.WaitGroup
	)

	for _, again := range []func() error{
		func() error { return f.readings.Read(t.Context(), id) },
		func() error { return f.songs.Follow(t.Context(), f.user) },
	} {
		others.Go(func() {
			for !done.Load() {
				if err := again(); err != nil {
					t.Errorf("at the same time: %v", err)

					return
				}
			}
		})
	}

	work()
	done.Store(true)
	others.Wait()
}

// A reading that lists the folder at any moment of the adding, and songs that follow it, neither lose a file nor have
// it twice.
func TestAFileIsAddedDuringAReading(t *testing.T) {
	t.Parallel()

	const adding = 12

	f := newFixture(t)
	id := f.accepting(t, oldTune)
	song := f.song(t, "Ann Example", "Old Tune")

	// The first comes in while a whole reading runs.
	_, err := f.songs.AddFile(t.Context(), f.user, song, newFile(id, "0.gp",
		&during{Reader: strings.NewReader(content), happens: func() { f.read(t, id) }}))
	requireNoError(t, "AddFile", err)

	f.whileOthersWork(t, id, func() {
		var adders sync.WaitGroup

		for i := range adding {
			adders.Go(func() { f.add(t, song, id, fmt.Sprintf("%d.gp", i+1)) })
		}

		adders.Wait()
	})
	f.read(t, id)
	f.follow(t, f.user)

	rows, err := dbq.New(f.pool).ListFilesForReading(t.Context(), id)
	requireNoError(t, "ListFilesForReading", err)

	if len(rows) != adding+2 || slices.ContainsFunc(rows, func(row dbq.ListFilesForReadingRow) bool {
		return row.MissingSince != nil || row.EntryID == nil
	}) {
		t.Errorf("files = %+v, want %d that are there and filed", rows, adding+2)
	}

	var attached int

	requireNoError(t, "counting", f.pool.QueryRow(t.Context(),
		`SELECT count(*) FROM song_entries WHERE song_id = $1 AND NOT automatic`, song).Scan(&attached))

	if attached != adding+1 {
		t.Errorf("%d files are with the song by the user, want %d", attached, adding+1)
	}
}
