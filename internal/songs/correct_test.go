package songs_test

import (
	"errors"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/songs"
)

// The tests in this file prove that a user corrects and deletes songs (004/FR-004), that one name stays one song
// (004/FR-003), that both stay whatever is read later (004/FR-006), and that nobody does it to a song of another user
// (004/FR-001, 004/SC-007).

func (f *fixture) correct(t *testing.T, id uuid.UUID, title, artist *string) songs.Details {
	t.Helper()

	song, err := f.songs.Correct(t.Context(), f.user, id, songs.Correction{Title: title, Artist: artist})
	requireNoError(t, "Correct", err)

	return song
}

func (f *fixture) deleteSong(t *testing.T, id uuid.UUID) {
	t.Helper()
	requireNoError(t, "Delete", f.songs.Delete(t.Context(), f.user, id))
}

func (f *fixture) countLinks(t *testing.T) int {
	t.Helper()

	var count int

	requireNoError(t, "counting the links",
		f.pool.QueryRow(t.Context(), `SELECT count(*) FROM song_links`).Scan(&count))

	return count
}

func TestAUserCorrectsASong(t *testing.T) {
	t.Parallel()

	const renamed = "Songs/Ann Example/New Tune"

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune)
	f.follow(t, f.user)

	song := f.ids(t, f.user)["Old Tune"]

	requireName(t, f.correct(t, song, new(" My Tune "), nil), "My Tune", "Ann Example")
	requireName(t, f.correct(t, song, nil, new("Bob Sample")), "My Tune", "Bob Sample")
	requireName(t, f.correct(t, song, nil, new(" ")), "My Tune", "")

	// Its own name in another spelling is no other song's.
	details := f.correct(t, song, new("MY tune"), new("Zoe"))
	requireName(t, f.correct(t, song, nil, new("ZOE")), "MY tune", "ZOE")
	requireTexts(t, "entries", entryLines(details), "tab|"+oldTune)

	if at := f.openedAt(t, song); at != nil {
		t.Errorf("the song is noted as opened at %v", at)
	}

	f.requireSongs(t, "at once", f.user, "ZOE|MY tune|"+oldTune)
	f.move(t, "Songs/Ann Example/Old Tune", renamed)
	f.read(t, id)
	f.requireSongs(t, "after its folder was renamed", f.user, "ZOE|MY tune|"+renamed+"/tab.gp")

	if got := f.ids(t, f.user)["MY tune"]; got != song {
		t.Error("the song is another one")
	}
}

// The name that a song has already is the user's once they gave it.
func TestANameThatIsConfirmedStays(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, longRoad)
	f.follow(t, f.user)
	f.correct(t, f.ids(t, f.user)["Long Road"], new("Long Road"), nil)
	f.move(t, longRoad, "Songs/Ann Example/Far Road.gp")
	f.read(t, id)
	f.requireSongs(t, "after the file was renamed", f.user, "Ann Example|Long Road|Songs/Ann Example/Far Road.gp")
}

func TestANameOfAnotherSongIsRefusedWithThatSong(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, oldTune)
	song := f.made(t, f.user, "Zoe", "Tune")
	f.made(t, f.admin, "Bob Sample", "Tune")

	// Nobody has asked for the songs since the file was read.
	_, err := f.songs.Correct(t.Context(), f.user, song,
		songs.Correction{Title: new("OLD tune"), Artist: new("ann example")})

	exists, ok := errors.AsType[songs.SongExistsError](err)
	f.follow(t, f.user)

	if !ok || exists.ID != f.ids(t, f.user)["Old Tune"] || strings.Contains(strings.ToLower(err.Error()), "tune") {
		t.Errorf("Correct = %v, want a SongExistsError with the other song and without its name", err)
	}

	f.requireSongs(t, "after the refusal", f.user, oldTuneSong, "Zoe|Tune")

	// That another user has a song of a name is nobody's business.
	requireName(t, f.correct(t, song, nil, new("Bob Sample")), "Tune", "Bob Sample")
}

func TestADeletedSongGivesItsPlaceToOneWithout(t *testing.T) {
	t.Parallel()

	const renamed = "Songs/Ann Example/New Tune"

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, solo, drums)
	f.follow(t, f.user)

	old := f.ids(t, f.user)["Old Tune"]
	f.detach(t, old, f.entry(t, solo))
	f.deleteSong(t, old)

	song := f.made(t, f.user, "Zoe", "Tune")
	f.attach(t, song, f.entry(t, drums), new("page 42"))
	details := f.correct(t, song, new("old tune"), new("ann example"))
	requireName(t, details, "old tune", "ann example")

	want := []string{
		"old tune|shown|" + oldTune + "|automatic|attached|", "old tune|shown|" + solo + "|automatic|detached|",
		"old tune|shown|" + drums + "|by the user|attached|page 42",
	}
	requireTexts(t, "paths in the answer", shownEntries(details), oldTune, drums)
	f.requireAttachments(t, "at once", want...)

	// It has the place, not only the name.
	f.correct(t, song, new("My Tune"), nil)
	f.move(t, "Songs/Ann Example/Old Tune", renamed)
	f.read(t, id)
	f.requireAttachments(t, "after another correction and a renamed folder",
		"My Tune|shown|"+renamed+"/tab.gp|automatic|attached|", "My Tune|shown|"+renamed+"/solo.gp|automatic|detached|",
		"My Tune|shown|"+drums+"|by the user|attached|page 42")
}

func TestASongWithAPlaceKeepsItWhenADeletedOneMakesWay(t *testing.T) {
	t.Parallel()

	const renamed = "Songs/Ann Example/New Tune"

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, longRoad)
	f.follow(t, f.user)

	ids := f.ids(t, f.user)
	f.deleteSong(t, ids["Long Road"])
	details := f.correct(t, ids["Old Tune"], new("LONG Road"), nil)
	requireTexts(t, "paths in the answer", shownEntries(details), longRoad, oldTune)

	f.move(t, "Songs/Ann Example/Old Tune", renamed)
	f.read(t, id)
	f.requireAttachments(t, "after its folder was renamed", "LONG Road|shown|"+longRoad+"|automatic|attached|",
		"LONG Road|shown|"+renamed+"/tab.gp|automatic|attached|")
}

// The user had corrected the deleted song, too: its files, which lie in a place of another name, stay deleted.
func TestADeletedSongThatWasCorrectedMakesWayAndStaysDeleted(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, longRoad)
	f.follow(t, f.user)

	ids := f.ids(t, f.user)
	f.correct(t, ids["Long Road"], new("My Tune"), nil)
	f.deleteSong(t, ids["Long Road"])
	requireName(t, f.correct(t, ids["Old Tune"], new("My Tune"), nil), "My Tune", "Ann Example")
	f.read(t, id)
	f.requireAttachments(t, "after a reading", "My Tune|shown|"+oldTune+"|automatic|attached|",
		"Long Road|deleted|"+longRoad+"|automatic|attached|")
}

func TestADeletedSongDoesNotComeAgain(t *testing.T) {
	t.Parallel()

	const renamed, later = "Songs/Ann Example/New Tune", "Songs/Ann Example/New Tune/later.gp"

	f := newFixture(t)
	id := f.connect(t, "Ada", f.user, oldTune, solo, longRoad, drums)
	f.follow(t, f.user)

	song := f.ids(t, f.user)["Old Tune"]
	f.exec(t, `UPDATE song_entries SET automatic = false WHERE entry_id = $1`, f.entry(t, solo))

	for _, path := range []string{oldTune, solo, longRoad, drums} {
		f.attach(t, song, f.entry(t, path), new("page 42"))
	}

	f.link(t, song, "tab")

	before := f.disk(t)
	f.deleteSong(t, song)

	if links := f.countLinks(t); links != 0 {
		t.Errorf("%d links are left", links)
	}

	if after := f.disk(t); len(after) != len(before) {
		t.Errorf("the disk has %q, want %q", after, before)
	}

	if _, err := f.songs.Open(t.Context(), f.user, song); !errors.Is(err, songs.ErrSongNotFound) {
		t.Errorf("Open = %v, want ErrSongNotFound", err)
	}

	// Nobody has asked for the songs between the deletion and the reading but the lines above, and those change
	// nothing.
	f.move(t, "Songs/Ann Example/Old Tune", renamed)
	f.write(t, "Ada", later)
	f.read(t, id)
	f.requireAttachments(
		t,
		"after a reading",
		"New Tune|deleted|"+renamed+"/tab.gp|automatic|attached|",
		"New Tune|deleted|"+renamed+"/solo.gp|automatic|attached|",
		"New Tune|deleted|"+later+"|automatic|attached|",
		"Long Road|shown|"+longRoad+"|automatic|attached|",
	)

	// The entries are still in the Library.
	f.attach(t, f.made(t, f.user, "Zoe", "Tune"), f.entry(t, drums), nil)
}

// All files of the song were added in the app, and its folder is renamed before anybody asks for the songs.
func TestADeletedSongOfAddedFilesDoesNotComeAgain(t *testing.T) {
	t.Parallel()

	const renamed = "Songs/Ann Example/New Tune"

	f := newFixture(t)
	id := f.accepting(t)
	song := f.song(t, "Ann Example", "Old Tune")
	f.add(t, song, id, "tab.gp")
	f.deleteSong(t, song)
	f.move(t, "Songs/Ann Example/Old Tune", renamed)
	f.read(t, id)
	f.requireAttachments(t, "after a reading", "Old Tune|deleted|"+renamed+"/tab.gp|automatic|attached|")
}

func TestASongWithoutFilesOfItsOwnIsDeletedForGood(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	song := f.made(t, f.user, "Zoe", "Tune")
	f.attached(t, song, f.user, "book", "Book", "page 42")
	f.link(t, song, "tab")
	f.deleteSong(t, song)
	f.requireStored(t, "after that", f.user)

	if err := f.songs.Delete(t.Context(), f.user, song); !errors.Is(err, songs.ErrSongNotFound) {
		t.Errorf("Delete once more = %v, want ErrSongNotFound", err)
	}
}

func TestASongThatIsNotTheirsIsNeitherCorrectedNorDeleted(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, oldTune)
	f.follow(t, f.user)

	deleted, theirs := f.ids(t, f.user)["Old Tune"], f.made(t, f.admin, "Zoe", "Hidden")
	f.deleteSong(t, deleted)

	for what, id := range map[string]uuid.UUID{"another user's": theirs, "a deleted": deleted, "no": uuid.NewV7()} {
		_, err := f.songs.Correct(t.Context(), f.user, id, songs.Correction{Title: new("Mine")})
		if !errors.Is(err, songs.ErrSongNotFound) {
			t.Errorf("Correct of %s song = %v, want ErrSongNotFound", what, err)
		}

		if err = f.songs.Delete(t.Context(), f.user, id); !errors.Is(err, songs.ErrSongNotFound) {
			t.Errorf("Delete of %s song = %v, want ErrSongNotFound", what, err)
		}
	}

	f.requireSongs(t, "of the other", f.admin, "Zoe|Hidden")
}

func TestACorrectionThatCannotBeStoredIsRefusedByItsField(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	song := f.made(t, f.user, "Zoe", "Tune")

	_, err := f.songs.Correct(t.Context(), f.user, song, songs.Correction{Title: new(" ")})
	requireInvalid(t, "no title", err, "title")

	_, err = f.songs.Correct(t.Context(), f.user, song,
		songs.Correction{Title: new("a\x00"), Artist: new(strings.Repeat("e", 301))})
	requireInvalid(t, "both", err, "artist", "title")
	f.requireStored(t, "after the refusals", f.user, "Zoe|Tune")
}
