package songs_test

import (
	"errors"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/songs"
)

// The tests in this file prove that a user keeps links with a song (004/FR-013), that only addresses of the web are
// taken (004/FR-014), and that nobody changes a link of another user (004/FR-001, 004/SC-007).

const maxLinks = 100

func linkLines(song songs.Details) []string {
	described := make([]string, len(song.Links))
	for i, link := range song.Links {
		described[i] = link.Kind + "|" + link.Name + "|" + link.URL
	}

	return described
}

func (f *fixture) addLink(t *testing.T, song uuid.UUID, link songs.NewLink) songs.Details {
	t.Helper()

	details, err := f.songs.AddLink(t.Context(), f.user, song, link)
	requireNoError(t, "AddLink", err)

	return details
}

func TestAUserAddsChangesAndDeletesLinks(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id := f.made(t, f.user, "Zoe", "Tune")

	song := f.addLink(t, id, songs.NewLink{URL: " https://example.com/a ", Kind: "page"})
	requireTexts(t, "missing kinds with a page", song.Missing, "tab", "track", "lesson")

	// The clock stands still, so links of one time are in order, too.
	f.addLink(t, id, songs.NewLink{URL: "https://example.com/b", Kind: "page", Name: " Slow\t"})
	song = f.addLink(t, id, songs.NewLink{URL: "http://example.com:8080/c?d=e#f", Kind: "tab", Name: "Solo"})
	requireName(t, song, "Tune", "Zoe")
	requireTexts(t, "links", linkLines(song),
		"tab|Solo|http://example.com:8080/c?d=e#f", "page||https://example.com/a", "page|Slow|https://example.com/b")
	requireTexts(t, "missing kinds with a tab", song.Missing, "track", "lesson")

	change := func(link uuid.UUID, change songs.LinkChange) songs.Details {
		details, err := f.songs.ChangeLink(t.Context(), f.user, id, link, change)
		requireNoError(t, "ChangeLink", err)

		return details
	}
	tab, slow := song.Links[0].ID, song.Links[2].ID

	song = change(tab, songs.LinkChange{Kind: new("track")})
	requireTexts(t, "links after a change of the kind", linkLines(song),
		"track|Solo|http://example.com:8080/c?d=e#f", "page||https://example.com/a", "page|Slow|https://example.com/b")
	requireTexts(t, "missing kinds after it", song.Missing, "tab", "lesson")

	change(slow, songs.LinkChange{Name: new(" ")})
	song = change(slow, songs.LinkChange{URL: new(" https://example.com/z")})
	requireTexts(t, "links after the other changes", linkLines(song),
		"track|Solo|http://example.com:8080/c?d=e#f", "page||https://example.com/a", "page||https://example.com/z")

	song, err := f.songs.DeleteLink(t.Context(), f.user, id, tab)
	requireNoError(t, "DeleteLink", err)
	requireTexts(t, "links after one was deleted", linkLines(song),
		"page||https://example.com/a", "page||https://example.com/z")
	requireTexts(t, "missing kinds after it", song.Missing, "tab", "track", "lesson")

	if at := f.openedAt(t, id); at != nil {
		t.Errorf("the song is noted as opened at %v", at)
	}
}

// A song that the files made and that only its link kept goes with the link, after the answer.
func TestTheLastLinkOfAnUntouchedSongIsDeleted(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	library := f.connect(t, "Ada", f.user, oldTune)
	f.follow(t, f.user)

	id := f.ids(t, f.user)["Old Tune"]
	link := f.addLink(t, id, songs.NewLink{URL: "https://example.com", Kind: "tab"}).Links[0].ID
	requireNoError(t, "Disconnect", f.libraries.Disconnect(t.Context(), f.admin, library, client()))

	song, err := f.songs.DeleteLink(t.Context(), f.user, id, link)
	requireNoError(t, "DeleteLink", err)
	requireName(t, song, "Old Tune", "Ann Example")
	f.requireSongs(t, "afterwards", f.user)
}

func TestOnlyAddressesOfTheWebAreTaken(t *testing.T) {
	t.Parallel()

	const base = "https://example.com/"

	f := newFixture(t)
	id := f.made(t, f.user, "Zoe", "Tune")
	longest := base + strings.Repeat("\u00e9", 2000-len(base))
	song := f.addLink(t, id, songs.NewLink{URL: longest, Kind: "tab", Name: strings.Repeat("\u00e9", 200)})
	link := song.Links[0].ID

	for _, address := range []string{
		"HTTPS://EXAMPLE.COM", "http://192.0.2.7/a b", "https://[2001:db8::1]:8443/", base + "?q={query}&at=a@b",
		"https://b\u00fccher.example.com/\u00e9", base + "\n",
	} {
		_, err := f.songs.ChangeLink(t.Context(), f.user, id, link, songs.LinkChange{URL: &address})
		requireNoError(t, address, err)
	}

	before := linkLines(f.open(t, f.user, id))

	for _, address := range []string{
		"", " ", "example.com", "//example.com/a", "/a", "https:", "https://", "https:///a", "https://:443/a",
		"https:example.com", "javascript:alert(1)", " javascript://example.com/%0aalert(1)", "java\nscript:alert(1)",
		"data:text/html,a", "file:///a", "ftp://example.com/a", "https://ann@example.com/", "https://ann:b@example.com/",
		"https://@example.com/", `https://example.com\@example.org/`, "https://exam ple.com/", "https://example.com/\x00",
		longest + "e",
	} {
		_, err := f.songs.AddLink(t.Context(), f.user, id, songs.NewLink{URL: address, Kind: "tab"})
		requireInvalid(t, address, err, "url")

		_, err = f.songs.ChangeLink(t.Context(), f.user, id, link, songs.LinkChange{URL: &address})
		requireInvalid(t, address, err, "url")
	}

	_, err := f.songs.AddLink(t.Context(), f.user, id, songs.NewLink{Kind: "tab", Name: strings.Repeat("e", 201)})
	requireInvalid(t, "a long name without an address", err, "name", "url")

	_, err = f.songs.ChangeLink(t.Context(), f.user, id, link, songs.LinkChange{Name: new("a\x1bb")})
	requireInvalid(t, "a name with a control character", err, "name")

	requireTexts(t, "links after the refusals", linkLines(f.open(t, f.user, id)), before...)
}

func TestASongHasAtMostAHundredLinks(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	id, other := f.made(t, f.user, "Zoe", "Tune"), f.made(t, f.user, "Zoe", "Other")

	for range maxLinks - 1 {
		f.link(t, id, "tab")
	}

	link := songs.NewLink{URL: "https://example.com", Kind: "tab"}

	// Of two at once only one is the last.
	letGo, results := f.lockSongs(t, f.user), make(chan error, 2)
	for range 2 {
		go func() {
			_, err := f.songs.AddLink(t.Context(), f.user, id, link)
			results <- err
		}()
	}

	f.awaitWaiting(t, 2)
	letGo()

	one, two := <-results, <-results
	if (one == nil) == (two == nil) || !errors.Is(errors.Join(one, two), songs.ErrTooManyLinks) {
		t.Errorf("AddLink twice for one place = %v and %v, want one ErrTooManyLinks", one, two)
	}

	if got := len(f.open(t, f.user, id).Links); got != maxLinks {
		t.Errorf("%d links, want %d", got, maxLinks)
	}

	f.addLink(t, other, link)
}

// A song or link that is not there, was deleted or belongs to another user is not found, and nothing is changed.
func TestNobodyChangesALinkThatIsNotTheirs(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.connect(t, "Ada", f.user, oldTune)
	f.follow(t, f.user)

	mine, deleted := f.made(t, f.user, "Zoe", "Tune"), f.ids(t, f.user)["Old Tune"]
	theirs := f.made(t, f.admin, "Zoe", "Hidden")
	links := map[uuid.UUID]uuid.UUID{}

	for _, song := range []uuid.UUID{mine, deleted, theirs} {
		f.link(t, song, "tab")

		var link uuid.UUID

		requireNoError(t, "reading the link",
			f.pool.QueryRow(t.Context(), `SELECT id FROM song_links WHERE song_id = $1`, song).Scan(&link))

		links[song] = link
	}

	f.exec(t, `UPDATE songs SET deleted = true WHERE id = $1`, deleted)

	for _, tc := range []struct {
		what       string
		song, link uuid.UUID
		want       error
	}{
		{"another user's song", theirs, links[theirs], songs.ErrSongNotFound},
		{"a deleted song", deleted, links[deleted], songs.ErrSongNotFound},
		{"no song", uuid.NewV7(), links[mine], songs.ErrSongNotFound},
		{"no link", mine, uuid.NewV7(), songs.ErrLinkNotFound},
		{"a link of another user", mine, links[theirs], songs.ErrLinkNotFound},
		{"a link of another song", mine, links[deleted], songs.ErrLinkNotFound},
	} {
		_, err := f.songs.ChangeLink(t.Context(), f.user, tc.song, tc.link, songs.LinkChange{Kind: new("page")})
		if !errors.Is(err, tc.want) {
			t.Errorf("ChangeLink of %s = %v, want %v", tc.what, err, tc.want)
		}

		_, err = f.songs.DeleteLink(t.Context(), f.user, tc.song, tc.link)
		if !errors.Is(err, tc.want) {
			t.Errorf("DeleteLink of %s = %v, want %v", tc.what, err, tc.want)
		}

		if tc.song == mine {
			continue
		}

		_, err = f.songs.AddLink(t.Context(), f.user, tc.song, songs.NewLink{URL: "https://example.com", Kind: "tab"})
		if !errors.Is(err, tc.want) {
			t.Errorf("AddLink to %s = %v, want %v", tc.what, err, tc.want)
		}
	}

	var untouched int

	requireNoError(t, "counting the links", f.pool.QueryRow(t.Context(),
		`SELECT count(*) FROM song_links WHERE kind = 'tab' AND url = 'https://example.com'`).Scan(&untouched))

	if untouched != len(links) {
		t.Errorf("%d links are as before, want %d", untouched, len(links))
	}
}
