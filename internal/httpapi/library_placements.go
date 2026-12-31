package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
)

// ListLibraryUnsorted lists what waits in the libraries that the signed-in user decides about, a page at a time. A
// cursor the server did not issue gets a 400 problem.
func (a *libraryAPI) ListLibraryUnsorted(
	ctx context.Context,
	request gen.ListLibraryUnsortedRequestObject,
) (gen.ListLibraryUnsortedResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	cursor, limit := pageAsked(request.Params.Cursor, request.Params.Limit)

	page, err := a.placements.Unsorted(ctx, p.User.ID, p.IsAdmin, cursor, limit)
	if errors.Is(err, library.ErrInvalidCursor) {
		return gen.ListLibraryUnsorteddefaultApplicationProblemPlusJSONResponse{
			Body: invalidCursor(ctx), StatusCode: http.StatusBadRequest,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("listing what waits to be sorted: %w", err)
	}

	response := gen.ListLibraryUnsorted200JSONResponse{
		Items: make(
			[]gen.LibraryUnsortedItem,
			len(page.Items),
		),
		Total:      page.Total,
		Libraries:  page.Libraries,
		NextCursor: nextCursor(page.NextCursor),
	}

	for i, item := range page.Items {
		response.Items[i] = gen.LibraryUnsortedItem{
			LibraryId: item.Library, Library: item.LibraryName, Shared: item.Shared, Path: item.Path,
			IsFolder: item.IsFolder, Names: item.Names,
			Files: libraryFileCountsOf(item.Files),
		}
	}

	return response, nil
}

// ListLibraryPlacements lists the decisions that the signed-in user may take back, a page at a time. A cursor the
// server did not issue gets a 400 problem.
func (a *libraryAPI) ListLibraryPlacements(
	ctx context.Context,
	request gen.ListLibraryPlacementsRequestObject,
) (gen.ListLibraryPlacementsResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	cursor, limit := pageAsked(request.Params.Cursor, request.Params.Limit)

	page, err := a.placements.List(ctx, p.User.ID, p.IsAdmin, cursor, limit)
	if errors.Is(err, library.ErrInvalidCursor) {
		return gen.ListLibraryPlacementsdefaultApplicationProblemPlusJSONResponse{
			Body: invalidCursor(ctx), StatusCode: http.StatusBadRequest,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("listing the decisions: %w", err)
	}

	response := gen.ListLibraryPlacements200JSONResponse{
		Placements: make([]gen.LibraryPlacement, len(page.Placements)), NextCursor: nextCursor(page.NextCursor),
	}
	for i, placement := range page.Placements {
		response.Placements[i] = libraryPlacementOf(placement)
	}

	return response, nil
}

// PutLibraryPlacement stores a decision and files by it. A library, a path or an entry that is not there or belongs to
// another user gets one 404 problem for all, and a shared library a 403 unless the user is an administrator. One
// that would delete an entry with corrections gets a 409 corrections_lost, unless the request says that it is wanted,
// and one about a library of Calibre a 409 calibre_library.
func (a *libraryAPI) PutLibraryPlacement(
	ctx context.Context,
	request gen.PutLibraryPlacementRequestObject,
) (gen.PutLibraryPlacementResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	decision := library.Decision{
		Library: request.Body.LibraryId, Path: request.Body.Path, Choice: string(request.Body.Choice),
		LoseCorrections: request.Body.LoseCorrections != nil && *request.Body.LoseCorrections,
	}

	entry := request.Body.EntryId
	if (entry != nil) != (decision.Choice == library.ChoiceEntry) {
		return gen.PutLibraryPlacement400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				invalidRequest(
					ctx,
					[]fieldError{{Field: "entry_id", Message: "Goes with the choice entry, and only there."}},
				),
			),
		}, nil
	}

	if entry != nil {
		decision.Entry = *entry
	}

	placement, err := a.placements.Decide(ctx, p.User.ID, p.IsAdmin, decision)

	switch {
	case errors.Is(err, library.ErrPlaceNotFound):
		return gen.PutLibraryPlacement404ApplicationProblemPlusJSONResponse(placeNotFound(ctx)), nil
	case errors.Is(err, library.ErrLibraryShared):
		return gen.PutLibraryPlacement403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: libraryShared(ctx),
		}, nil
	case errors.Is(err, library.ErrLibraryOfCalibre):
		return gen.PutLibraryPlacement409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: libraryOfCalibre(ctx),
		}, nil
	case errors.Is(err, library.ErrCorrectionsLost):
		return gen.PutLibraryPlacement409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: correctionsLost(ctx),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("deciding about a folder or file: %w", err)
	}

	return gen.PutLibraryPlacement200JSONResponse(libraryPlacementOf(placement)), nil
}

// DeleteLibraryPlacement takes a decision back. The refusals are those of [libraryAPI.PutLibraryPlacement].
func (a *libraryAPI) DeleteLibraryPlacement(
	ctx context.Context,
	request gen.DeleteLibraryPlacementRequestObject,
) (gen.DeleteLibraryPlacementResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	loseCorrections := request.Params.LoseCorrections != nil && *request.Params.LoseCorrections
	err = a.placements.Undo(
		ctx, p.User.ID, p.IsAdmin, request.Params.LibraryId, request.Params.Path, loseCorrections,
	)

	switch {
	case errors.Is(err, library.ErrPlaceNotFound):
		return gen.DeleteLibraryPlacement404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: placeNotFound(ctx),
		}, nil
	case errors.Is(err, library.ErrLibraryShared):
		return gen.DeleteLibraryPlacement403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: libraryShared(ctx),
		}, nil
	case errors.Is(err, library.ErrLibraryOfCalibre):
		return gen.DeleteLibraryPlacement409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: libraryOfCalibre(ctx),
		}, nil
	case errors.Is(err, library.ErrCorrectionsLost):
		return gen.DeleteLibraryPlacement409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: correctionsLost(ctx),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("taking a decision back: %w", err)
	}

	return gen.DeleteLibraryPlacement204Response{}, nil
}

// PreviewLibrarySongs tells which songs a folder would make. The refusals are those of
// [libraryAPI.PutLibraryPlacement].
func (a *libraryAPI) PreviewLibrarySongs(
	ctx context.Context,
	request gen.PreviewLibrarySongsRequestObject,
) (gen.PreviewLibrarySongsResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	preview, err := a.placements.PreviewSongs(
		ctx, p.User.ID, p.IsAdmin, request.Params.LibraryId, request.Params.Path, string(request.Params.Choice),
	)

	switch {
	case errors.Is(err, library.ErrPlaceNotFound):
		return gen.PreviewLibrarySongs404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: placeNotFound(ctx),
		}, nil
	case errors.Is(err, library.ErrLibraryShared):
		return gen.PreviewLibrarySongs403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: libraryShared(ctx),
		}, nil
	case errors.Is(err, library.ErrLibraryOfCalibre):
		return gen.PreviewLibrarySongs409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: libraryOfCalibre(ctx),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("previewing the songs of a folder: %w", err)
	}

	response := gen.PreviewLibrarySongs200JSONResponse{
		Songs: preview.Songs, Artists: preview.Artists, WithoutArtist: preview.WithoutArtist,
		Examples: make([]gen.LibrarySongExample, len(preview.Examples)), ArtistAsTitle: preview.ArtistAsTitle,
	}
	for i, song := range preview.Examples {
		response.Examples[i] = gen.LibrarySongExample{Title: song.Title, Artist: song.Artist}
	}

	return response, nil
}

// ListLibraryFolder lists what is directly in a folder, a page at a time. The refusals are those of
// [libraryAPI.PutLibraryPlacement], and a cursor the server did not issue gets a 400 problem.
func (a *libraryAPI) ListLibraryFolder(
	ctx context.Context,
	request gen.ListLibraryFolderRequestObject,
) (gen.ListLibraryFolderResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	cursor, limit := pageAsked(request.Params.Cursor, request.Params.Limit)

	page, err := a.placements.Folder(
		ctx, p.User.ID, p.IsAdmin, request.Params.LibraryId, request.Params.Path, cursor, limit,
	)

	switch {
	case errors.Is(err, library.ErrInvalidCursor):
		return gen.ListLibraryFolder400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				invalidCursor(ctx),
			),
		}, nil
	case errors.Is(err, library.ErrPlaceNotFound):
		return gen.ListLibraryFolder404ApplicationProblemPlusJSONResponse(placeNotFound(ctx)), nil
	case errors.Is(err, library.ErrLibraryShared):
		return gen.ListLibraryFolder403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: libraryShared(ctx),
		}, nil
	case errors.Is(err, library.ErrLibraryOfCalibre):
		return gen.ListLibraryFolder409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: libraryOfCalibre(ctx),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("listing a folder: %w", err)
	}

	response := gen.ListLibraryFolder200JSONResponse{
		Library:    page.LibraryName,
		Shared:     page.Shared,
		CountsAs:   libraryStandingOf(page.Self),
		InParts:    page.Self.InParts,
		Decided:    page.Self.Decided,
		Made:       append(gen.LibraryMade{}, page.Self.Made...),
		Items:      make([]gen.LibraryFolderItem, len(page.Items)),
		NextCursor: nextCursor(page.NextCursor),
	}

	for i, item := range page.Items {
		standing := libraryStandingOf(item)
		response.Items[i] = gen.LibraryFolderItem{
			Path:     item.Path,
			IsFolder: item.IsFolder,
			Files:    libraryFileCountsOf(item.Files),
			CountsAs: standing,
			InParts:  item.InParts,
			Decided:  item.Decided,
			Made:     append(gen.LibraryMade{}, item.Made...),
		}
	}

	return response, nil
}

// libraryStandingOf is what a folder or file counts as, or nil when nothing can be said of it as a whole.
func libraryStandingOf(item library.FolderItem) *gen.LibraryStanding {
	if item.CountsAs == "" {
		return nil
	}

	return new(gen.LibraryStanding(item.CountsAs))
}

// libraryFileCountsOf is how many files there are of each kind, as the contract has it.
func libraryFileCountsOf(files map[string]int) gen.LibraryFileCounts {
	return gen.LibraryFileCounts{
		Tab: files["tab"], Track: files["track"], Video: files["video"], Document: files["document"],
		Ebook: files["ebook"], Other: files["other"],
	}
}

// placeNotFound is the problem for a decision that names something that is not there or that the user may not reach. It
// does not tell what.
func placeNotFound(ctx context.Context) gen.ProblemApplicationProblemPlusJSONResponse {
	return notFoundProblem(ctx, "There is no such folder or file, or no such book or course to join it to.")
}

// libraryShared is the problem for a user who is no administrator and decides about what everyone sees.
func libraryShared(ctx context.Context) gen.ForbiddenApplicationProblemPlusJSONResponse {
	return gen.ForbiddenApplicationProblemPlusJSONResponse(newProblem(ctx, http.StatusForbidden, codeForbidden,
		"This library is shared with everyone. Only an administrator can sort it."))
}

// libraryOfCalibre is the problem for a decision about a library whose books are sorted in Calibre.
func libraryOfCalibre(ctx context.Context) gen.ConflictApplicationProblemPlusJSONResponse {
	return conflict(ctx, codeCalibreLibrary, "The books of a Calibre library are sorted in Calibre, not here.")
}

// correctionsLost is the problem for a decision that would delete an entry with corrections and does not say that this
// is wanted.
func correctionsLost(ctx context.Context) gen.ConflictApplicationProblemPlusJSONResponse {
	return conflict(ctx, codeCorrectionsLost,
		"This leaves an entry without files. It would be deleted with what was corrected in it.")
}

// invalidCursor is the problem for a cursor that the server did not issue.
func invalidCursor(ctx context.Context) gen.Problem {
	return invalidRequest(ctx, []fieldError{{Field: "cursor", Message: messageNotValid}})
}

// pageAsked is the page that the parameters of a list ask for.
func pageAsked(cursor *string, limit *int) (string, int) {
	after, size := "", defaultLibraryLimit
	if cursor != nil {
		after = *cursor
	}

	if limit != nil {
		size = *limit
	}

	return after, size
}

// nextCursor is a cursor as an answer has it: null on the last page.
func nextCursor(cursor string) *string {
	if cursor == "" {
		return nil
	}

	return &cursor
}

// libraryPlacementOf describes a decision as the contract does.
func libraryPlacementOf(placement library.Placement) gen.LibraryPlacement {
	described := gen.LibraryPlacement{
		LibraryId: placement.Library,
		Library:   placement.LibraryName,
		Shared:    placement.Shared,
		Path:      placement.Path,
		IsFolder:  placement.IsFolder,
		Choice:    gen.LibraryPlacementChoice(placement.Choice),
		Automatic: placement.Automatic,
	}

	if entry := placement.Entry; entry != nil {
		described.Entry = &gen.LibraryPlacedEntry{
			Id: entry.ID, Kind: gen.LibraryEntryKind(entry.Kind), Title: entry.Title,
		}
	}

	return described
}
