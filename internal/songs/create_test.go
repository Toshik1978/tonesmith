package songs_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/songs"
)

// The tests in this file prove that a user makes a song by its title (004/FR-004), that one name stays one song
// (004/FR-003), and that the songs of others neither help nor hinder that (004/FR-001).

func (f *fixture) create(t *testing.T, user uuid.UUID, title, artist string) (songs.Details, bool) {
	t.Helper()

	song, created, err := f.songs.Create(t.Context(), user, title, artist)
	requireNoError(t, "Create", err)

	return song, created
}

func requireName(t *testing.T, song songs.Details, title, artist string) {
	t.Helper()

	if song.Title != title || song.Artist != artist {
		t.Errorf("song = %q by %q, want %q by %q", song.Title, song.Artist, title, artist)
	}
}

func (f *fixture) corrected(t *testing.T, id uuid.UUID) bool {
	t.Helper()

	var corrected bool

	requireNoError(t, "reading whether the user named the song",
		f.pool.QueryRow(t.Context(), `SELECT corrected FROM songs WHERE id = $1`, id).Scan(&corrected))

	return corrected
}

func TestAUserMakesASong(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	song, created := f.create(t, f.user, " Old Tune\n", "\tAnn Example ")
	requireName(t, song, "Old Tune", "Ann Example")
	requireTexts(t, "missing kinds", song.Missing, "tab", "track", "lesson")

	if !created || !f.corrected(t, song.ID) {
		t.Errorf("created = %v, named by the user = %v, want both", created, f.corrected(t, song.ID))
	}

	if at := f.openedAt(t, song.ID); at != nil {
		t.Errorf("a song that was only made is noted as opened at %v", at)
	}

	// Another artist, or none, is another song, and so is that of another user.
	f.create(t, f.user, "Old Tune", "Zoe")
	f.create(t, f.user, "Old Tune", "")

	if theirs, created := f.create(t, f.admin, "Old Tune", "Ann Example"); !created || theirs.ID == song.ID {
		t.Error("another user got no song of their own")
	}

	f.requireSongs(t, "after a comparison with the files", f.user,
		"Ann Example|Old Tune", "Zoe|Old Tune", "|Old Tune")
}

func TestASongOfTheSameNameIsTheAnswer(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, "Songs/Ann Example/\u00c9tude/tab.gp")

	// Nobody has asked for the songs since the file was read. The accent is a character of its own here.
	song, created := f.create(t, f.user, "e\u0301TUDE", "ann example")
	requireName(t, song, "\u00c9tude", "Ann Example")
	requireTexts(t, "entries", entryLines(song), "tab|Songs/Ann Example/\u00c9tude/tab.gp")

	if created || f.corrected(t, song.ID) {
		t.Errorf("created = %v, named by the user = %v, want neither", created, f.corrected(t, song.ID))
	}
}

func TestADeletedSongComesBackWithItsFiles(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	library := f.connect(t, "Ada", f.user, oldTune)
	f.follow(t, f.user)

	id := f.ids(t, f.user)["Old Tune"]
	f.exec(t, `UPDATE songs SET deleted = true`)

	song, created := f.create(t, f.user, "OLD Tune", "Ann Example")
	requireName(t, song, "OLD Tune", "Ann Example")
	requireTexts(t, "entries", entryLines(song), "tab|"+oldTune)

	// To its user it was not there.
	if !created || song.ID != id || !f.corrected(t, id) {
		t.Errorf("created = %v, the same = %v, named by the user = %v, want all", created, song.ID == id,
			f.corrected(t, id))
	}

	// It is the user's now: it stays without its files, with the name that they gave it.
	requireNoError(t, "Disconnect", f.libraries.Disconnect(t.Context(), f.admin, library, client()))
	f.requireSongs(t, "without the files", f.user, "Ann Example|OLD Tune")
}

func TestASongThatIsMadeTwiceAtOnceIsOne(t *testing.T) {
	t.Parallel()

	const calls = 3

	type result struct {
		id      uuid.UUID
		created bool
		err     error
	}

	f := newFixture(t)
	letGo, results := f.lockSongs(t, f.user), make(chan result, calls)

	for range calls {
		go func() {
			song, created, err := f.songs.Create(t.Context(), f.user, "Old Tune", "")
			results <- result{song.ID, created, err}
		}()
	}

	f.awaitWaiting(t, calls)
	letGo()

	ids, made := map[uuid.UUID]bool{}, 0

	for range calls {
		one := <-results
		requireNoError(t, "Create", one.err)

		ids[one.id] = true

		if one.created {
			made++
		}
	}

	if len(ids) != 1 || made != 1 {
		t.Errorf("%d songs, made %d times, want one made once", len(ids), made)
	}
}

// requireInvalid requires a refusal of exactly these fields, whose text does not repeat what was typed.
func requireInvalid(t *testing.T, what string, err error, fields ...string) {
	t.Helper()

	invalid, _ := errors.AsType[songs.InvalidError](err)
	if got := invalid.Fields(); !slices.Equal(got, fields) {
		t.Errorf("%s: invalid fields = %q (%v), want %q", what, got, err, fields)
	}
}

func TestANameThatCannotBeStoredIsRefusedByItsField(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	long := strings.Repeat("\u00e9", 300)

	for _, tc := range []struct {
		what, title, artist string
		fields              []string
	}{
		{"nothing", " \n", "", []string{"title"}},
		{"too long", long + "e", long + "e", []string{"artist", "title"}},
		{"a control character", "Old\x00Tune", "Ann\x1bExample", []string{"artist", "title"}},
		{"no UTF-8", "Old\xffTune", "", []string{"title"}},
	} {
		_, _, err := f.songs.Create(t.Context(), f.user, tc.title, tc.artist)
		requireInvalid(t, tc.what, err, tc.fields...)
	}

	f.requireStored(t, "after the refusals", f.user)
	f.create(t, f.user, " "+long+" ", long)
}
