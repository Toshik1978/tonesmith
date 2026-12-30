package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
)

// defaultLibraryLimit is the page size when the request names none, as api/openapi.yaml declares.
const defaultLibraryLimit = 50

// ListLibraryEntries searches what the signed-in user may see, or without a query browses its entries, a page at a
// time. A cursor the server did not issue gets a 400 problem. What the user typed is not logged.
func (a *libraryAPI) ListLibraryEntries(
	ctx context.Context,
	request gen.ListLibraryEntriesRequestObject,
) (gen.ListLibraryEntriesResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	page, err := a.search.Find(ctx, p.User.ID, searchQueryOf(request.Params))
	if errors.Is(err, library.ErrInvalidCursor) {
		problem := invalidRequest(ctx, []fieldError{{Field: "cursor", Message: messageNotValid}})

		return gen.ListLibraryEntriesdefaultApplicationProblemPlusJSONResponse{
			Body: problem, StatusCode: http.StatusBadRequest,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("searching the library: %w", err)
	}

	hasLibraries, err := a.search.HasLibraries(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("searching the library: %w", err)
	}

	response := gen.ListLibraryEntries200JSONResponse{
		Results: make([]gen.LibraryResult, len(page.Results)), HasLibraries: hasLibraries,
	}

	for i := range page.Results {
		response.Results[i] = libraryResultOf(&page.Results[i])
	}

	if page.NextCursor != "" {
		response.NextCursor = &page.NextCursor
	}

	return response, nil
}

// libraryResultOf describes a result as the contract does.
func libraryResultOf(result *library.SearchResult) gen.LibraryResult {
	described := gen.LibraryResult{
		Kind: gen.LibraryResultKind(result.Kind), Title: result.Title, Person: result.Person,
		Guessed: result.Guessed, Shared: result.Shared,
	}

	if result.EntryID != uuid.Nil() {
		described.EntryId = &result.EntryID
	}

	if result.Reason != "" {
		reason := gen.LibraryResultReason(result.Reason)
		described.Reason = &reason
	}

	if file := result.File; file != nil {
		described.File = &gen.LibraryMatchedFile{
			Id: file.ID, Path: file.Path, Kind: gen.LibraryMatchedFileKind(file.Kind),
		}
	}

	return described
}

// searchQueryOf is what the parameters of a request ask for.
func searchQueryOf(params gen.ListLibraryEntriesParams) library.SearchQuery {
	query := library.SearchQuery{Size: defaultLibraryLimit}
	if params.Q != nil {
		query.Text = *params.Q
	}

	if params.Kind != nil {
		query.Kind = string(*params.Kind)
	}

	if params.Cursor != nil {
		query.Cursor = *params.Cursor
	}

	if params.Limit != nil {
		query.Size = *params.Limit
	}

	return query
}
