package songs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// maxSites is how many search sites a user can have.
	maxSites    = 20
	maxSiteName = 40
	// placeOfWords is where the browser puts what is searched for. An address may hold {kind}, too, for what is
	// missing.
	placeOfWords = "{query}"
)

// ErrTooManySites is returned for a list of more than 20 search sites.
var ErrTooManySites = errors.New("songs: more search sites than allowed")

// SearchSite is a site on which a user looks for a song. Nothing here ever asks it anything.
type SearchSite struct {
	// Name has 1 to 40 characters.
	Name string `json:"name"`
	// URL is as that of [NewLink], with {query} after the host.
	URL string `json:"url"`
}

// SearchSites returns the search sites of user in their order: those of the start until the user stores a list.
func (s *Songs) SearchSites(ctx context.Context, user uuid.UUID) ([]SearchSite, error) {
	stored, err := dbq.New(s.db).GetSearchSites(ctx, user)
	if errors.Is(err, sql.ErrNoRows) {
		return startSites(), nil
	}

	if err != nil {
		return nil, fmt.Errorf("reading the search sites: %w", err)
	}

	var sites []SearchSite
	if err := json.Unmarshal(stored, &sites); err != nil {
		return nil, fmt.Errorf("decoding the search sites: %w", err)
	}

	return sites, nil
}

// SetSearchSites makes sites, which may be empty, the whole list of user and returns it as it is stored, without the
// white space around names and addresses. It returns [ErrTooManySites], or an [InvalidError] that names a field as
// sites.0.url, counting from 0, and changes nothing then.
func (s *Songs) SetSearchSites(ctx context.Context, user uuid.UUID, sites []SearchSite) ([]SearchSite, error) {
	if len(sites) > maxSites {
		return nil, ErrTooManySites
	}

	invalid := InvalidError{}
	checked := make([]SearchSite, len(sites))

	for i, site := range sites {
		field := fmt.Sprintf("sites.%d.", i)
		checked[i] = SearchSite{
			Name: invalid.check(field+fieldName, site.Name, 1, maxSiteName),
			URL:  invalid.checkSiteAddress(field+fieldURL, site.URL),
		}
	}

	if len(invalid) > 0 {
		return nil, invalid
	}

	encoded, err := json.Marshal(checked)
	if err != nil {
		return nil, fmt.Errorf("encoding the search sites: %w", err)
	}

	err = dbq.New(s.db).PutSearchSites(ctx, dbq.PutSearchSitesParams{UserID: user, Sites: encoded})
	if err != nil {
		return nil, fmt.Errorf("storing the search sites: %w", err)
	}

	return checked, nil
}

// ResetSearchSites gives user the list of the start again, and returns it.
func (s *Songs) ResetSearchSites(ctx context.Context, user uuid.UUID) ([]SearchSite, error) {
	if err := dbq.New(s.db).DeleteSearchSites(ctx, user); err != nil {
		return nil, fmt.Errorf("removing the search sites: %w", err)
	}

	return startSites(), nil
}

// startSites is the list of a user who has not stored one.
func startSites() []SearchSite {
	return []SearchSite{
		{Name: "Ultimate Guitar", URL: "https://www.ultimate-guitar.com/search.php?search_type=title&value={query}"},
		{Name: "Songsterr", URL: "https://www.songsterr.com/?pattern={query}"},
		{Name: "Google", URL: "https://www.google.com/search?q={query}+{kind}"},
	}
}

// checkSiteAddress is checkAddress for a search site: {query} has to stand after the host, and nothing may be put into
// the scheme, the host or the port, so that what is searched for never decides which site is opened.
func (e InvalidError) checkSiteAddress(field, text string) string {
	text = e.checkAddress(field, text)
	if _, refused := e[field]; refused {
		return text
	}

	_, rest, _ := strings.Cut(text, "://")
	end := strings.IndexAny(rest, "/?#")

	if end < 0 || strings.ContainsAny(rest[:end], "{}") || !strings.Contains(rest[end:], placeOfWords) {
		e[field] = "Put {query} after the host, where the search words go, as in https://example.com/search?q={query}."
	}

	return text
}
