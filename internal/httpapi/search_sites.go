package httpapi

import (
	"context"
	"errors"
	"fmt"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/songs"
)

// GetMySearchSites lists the sites where the signed-in user searches for a song.
func (a *songsAPI) GetMySearchSites(
	ctx context.Context,
	_ gen.GetMySearchSitesRequestObject,
) (gen.GetMySearchSitesResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	sites, err := a.songs.SearchSites(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the search sites: %w", err)
	}

	return gen.GetMySearchSites200JSONResponse(searchSitesOf(sites)), nil
}

// PutMySearchSites stores the signed-in user's whole list of search sites, or with null goes back to that of the start,
// and answers with the list. A text that cannot be stored gets a 422 invalid_search_site problem that names its field,
// a list that is too long a 409 too_many. Names and addresses are not logged.
func (a *songsAPI) PutMySearchSites(
	ctx context.Context,
	request gen.PutMySearchSitesRequestObject,
) (gen.PutMySearchSitesResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	var sites []songs.SearchSite

	if request.Body.Sites == nil {
		sites, err = a.songs.ResetSearchSites(ctx, p.User.ID)
	} else {
		written := make([]songs.SearchSite, len(*request.Body.Sites))
		for i, site := range *request.Body.Sites {
			written[i] = songs.SearchSite{Name: site.Name, URL: site.Url}
		}

		sites, err = a.songs.SetSearchSites(ctx, p.User.ID, written)
	}

	if invalid, ok := errors.AsType[songs.InvalidError](err); ok {
		return gen.PutMySearchSites422ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				invalidTexts(ctx, codeInvalidSearchSite, invalid),
			),
		}, nil
	}

	if errors.Is(err, songs.ErrTooManySites) {
		return gen.PutMySearchSites409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, codeTooMany,
				"The list has more search sites than allowed. Remove some."),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("storing the search sites: %w", err)
	}

	return gen.PutMySearchSites200JSONResponse(searchSitesOf(sites)), nil
}

// searchSitesOf describes a list of search sites as the contract does.
func searchSitesOf(sites []songs.SearchSite) gen.SearchSites {
	described := gen.SearchSites{Sites: make([]gen.SearchSite, len(sites))}
	for i, site := range sites {
		described.Sites[i] = gen.SearchSite{Name: site.Name, Url: site.URL}
	}

	return described
}
