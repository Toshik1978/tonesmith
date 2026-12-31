package songs_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/songs"
)

// The tests in this file prove that each user has a list of search sites that they change (004/FR-015), that it takes
// only addresses of the web with a place for the search words (004/FR-014), and that nobody else reads or changes it
// (004/FR-001, 004/SC-007).

const maxSites = 20

func siteLines(sites []songs.SearchSite) []string {
	described := make([]string, len(sites))
	for i, site := range sites {
		described[i] = site.Name + "|" + site.URL
	}

	return described
}

func startSites() []string {
	return []string{
		"Ultimate Guitar|https://www.ultimate-guitar.com/search.php?search_type=title&value={query}",
		"Songsterr|https://www.songsterr.com/?pattern={query}",
		"Google|https://www.google.com/search?q={query}+{kind}",
	}
}

func (f *fixture) sites(t *testing.T, user uuid.UUID) []songs.SearchSite {
	t.Helper()

	sites, err := f.songs.SearchSites(t.Context(), user)
	requireNoError(t, "SearchSites", err)

	return sites
}

func TestAUserChangesTheirSearchSites(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	requireTexts(t, "sites of the start", siteLines(f.sites(t, f.user)), startSites()...)

	set := func(sites ...songs.SearchSite) []songs.SearchSite {
		stored, err := f.songs.SetSearchSites(t.Context(), f.user, sites)
		requireNoError(t, "SetSearchSites", err)
		requireTexts(t, "sites read again", siteLines(f.sites(t, f.user)), siteLines(stored)...)

		return stored
	}

	stored := set(
		songs.SearchSite{Name: " Path\t", URL: " https://example.com/tabs/{query} "},
		songs.SearchSite{Name: strings.Repeat("n", 40), URL: "http://example.com:8080/?k={kind}&q={query}"},
		songs.SearchSite{Name: "Fragment", URL: "HTTPS://example.com#{query}"},
	)
	requireTexts(t, "sites as stored", siteLines(stored),
		"Path|https://example.com/tabs/{query}",
		strings.Repeat("n", 40)+"|http://example.com:8080/?k={kind}&q={query}",
		"Fragment|HTTPS://example.com#{query}")

	// The order is the user's.
	slices.Reverse(stored)
	requireTexts(t, "sites in another order", siteLines(set(stored...)), siteLines(stored)...)

	// An empty list is a list.
	requireTexts(t, "no sites", siteLines(set()))

	reset, err := f.songs.ResetSearchSites(t.Context(), f.user)
	requireNoError(t, "ResetSearchSites", err)
	requireTexts(t, "sites after going back", siteLines(reset), startSites()...)
	requireTexts(t, "sites read after going back", siteLines(f.sites(t, f.user)), startSites()...)
}

func TestSearchSitesThatCannotBeStoredAreRefused(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	good := songs.SearchSite{Name: "Good", URL: "https://example.com/?q={query}"}

	for _, address := range []string{
		"", "example.com/?q={query}", "javascript:alert({query})", "ftp://example.com/{query}",
		"https://ann@example.com/{query}", "https://{query}@example.com/", "https:///{query}",
		"https://example.com/", "https://example.com/?q={kind}", "https://example.com/?q={Query}",
		"{query}://example.com/?q={query}", "https://{query}", "https://{query}.example.com/?q={query}",
		"https://{kind}.example.com/?q={query}", "https://example.com:{query}/?q={query}",
		"https://example.com{query}", "https://example.com/" + strings.Repeat("a", 2000) + "{query}",
	} {
		_, err := f.songs.SetSearchSites(t.Context(), f.user,
			[]songs.SearchSite{good, {Name: "Bad", URL: address}})

		var invalid songs.InvalidError
		if !errors.As(err, &invalid) {
			t.Errorf("address %q: error %v, want an InvalidError", address, err)

			continue
		}

		requireTexts(t, fmt.Sprintf("fields of %q", address), invalid.Fields(), "sites.1.url")
	}

	_, err := f.songs.SetSearchSites(t.Context(), f.user, []songs.SearchSite{
		{Name: " ", URL: good.URL},
		good,
		{Name: strings.Repeat("n", 41), URL: "https://example.com"},
		{Name: "a\x1bb", URL: good.URL},
	})

	var invalid songs.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("error %v, want an InvalidError", err)
	}

	requireTexts(t, "fields", invalid.Fields(), "sites.0.name", "sites.2.name", "sites.2.url", "sites.3.name")
	requireTexts(t, "sites after the refusals", siteLines(f.sites(t, f.user)), startSites()...)

	full := slices.Repeat([]songs.SearchSite{good}, maxSites)

	_, err = f.songs.SetSearchSites(t.Context(), f.user, full)
	requireNoError(t, "SetSearchSites with the most sites", err)

	_, err = f.songs.SetSearchSites(t.Context(), f.user, append(full, good))
	if !errors.Is(err, songs.ErrTooManySites) {
		t.Errorf("with one site more the error is %v, want ErrTooManySites", err)
	}

	if got := len(f.sites(t, f.user)); got != maxSites {
		t.Errorf("there are %d sites, want the %d of before", got, maxSites)
	}
}

func TestNobodyReadsOrChangesTheSearchSitesOfAnotherUser(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	mine := []songs.SearchSite{{Name: "Mine", URL: "https://example.com/{query}"}}

	_, err := f.songs.SetSearchSites(t.Context(), f.user, mine)
	requireNoError(t, "SetSearchSites", err)
	requireTexts(t, "sites of another user", siteLines(f.sites(t, f.admin)), startSites()...)

	_, err = f.songs.SetSearchSites(t.Context(), f.admin, nil)
	requireNoError(t, "SetSearchSites of another user", err)
	_, err = f.songs.ResetSearchSites(t.Context(), f.admin)
	requireNoError(t, "ResetSearchSites of another user", err)

	requireTexts(t, "sites afterwards", siteLines(f.sites(t, f.user)), siteLines(mine)...)
}
