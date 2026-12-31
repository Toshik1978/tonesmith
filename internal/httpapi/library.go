package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/songs"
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
		return gen.ListLibraryEntriesdefaultApplicationProblemPlusJSONResponse{
			Body: invalidCursor(ctx), StatusCode: http.StatusBadRequest,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("searching the library: %w", err)
	}

	songsOf, err := a.namesOfSongs.OfEntries(ctx, p.User.ID, entriesOf(page.Results))
	if err != nil {
		return nil, fmt.Errorf("searching the library: %w", err)
	}

	hasLibraries, err := a.search.HasLibraries(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("searching the library: %w", err)
	}

	unreachable, err := a.search.Unreachable(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("searching the library: %w", err)
	}

	response := gen.ListLibraryEntries200JSONResponse{
		Results: make([]gen.LibrarySearchResult, len(page.Results)), HasLibraries: hasLibraries,
		NextCursor: nextCursor(page.NextCursor), UnreachableLibraries: unreachableLibrariesOf(unreachable),
	}

	for i := range page.Results {
		response.Results[i] = librarySearchResultOf(&page.Results[i], songsOf[page.Results[i].EntryID])
	}

	return response, nil
}

// GetLibraryEntry shows an entry with its files. One that the signed-in user may not reach gets the same 404 problem as
// an ID that names none.
func (a *libraryAPI) GetLibraryEntry(
	ctx context.Context,
	request gen.GetLibraryEntryRequestObject,
) (gen.GetLibraryEntryResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	entry, err := a.entries.Entry(ctx, p.User.ID, request.Id)
	if errors.Is(err, library.ErrEntryNotFound) {
		return gen.GetLibraryEntry404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: entryNotFound(ctx),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("showing an entry: %w", err)
	}

	having, err := a.namesOfSongs.OfEntry(ctx, p.User.ID, entry.ID)
	if err != nil {
		return nil, fmt.Errorf("showing an entry: %w", err)
	}

	return gen.GetLibraryEntry200JSONResponse(libraryEntryOf(&entry, having)), nil
}

// CreateLibraryEntry adds a paper book for the signed-in user. A text that cannot be stored gets a 422 invalid_entry
// problem that names its field.
func (a *libraryAPI) CreateLibraryEntry(
	ctx context.Context,
	request gen.CreateLibraryEntryRequestObject,
) (gen.CreateLibraryEntryResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	book := library.PaperBook{Title: request.Body.Title}
	if request.Body.Person != nil {
		book.Person = *request.Body.Person
	}

	if request.Body.Description != nil {
		book.Description = *request.Body.Description
	}

	entry, err := a.entries.AddPaperBook(ctx, p.User.ID, book)
	if invalid, ok := errors.AsType[library.InvalidEntryError](err); ok {
		return gen.CreateLibraryEntry422ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				invalidEntry(ctx, invalid),
			),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("adding a paper book: %w", err)
	}

	return gen.CreateLibraryEntry201JSONResponse(libraryEntryOf(&entry, nil)), nil
}

// UpdateLibraryEntry changes the given fields of an entry, or takes corrections back. One that the signed-in user may
// not reach gets a 404 problem, a shared one a 403 unless the user is an administrator, and one that cannot be changed
// like this a 409 entry_not_changeable.
func (a *libraryAPI) UpdateLibraryEntry(
	ctx context.Context,
	request gen.UpdateLibraryEntryRequestObject,
) (gen.UpdateLibraryEntryResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	change, err := entryChangeOf(request.Body)
	if err != nil {
		return nil, err
	}

	entry, err := a.entries.Change(ctx, p.User.ID, p.IsAdmin, request.Id, change)

	if invalid, ok := errors.AsType[library.InvalidEntryError](err); ok {
		return gen.UpdateLibraryEntry422ApplicationProblemPlusJSONResponse(invalidEntry(ctx, invalid)), nil
	}

	switch {
	case errors.Is(err, library.ErrEntryNotFound):
		return gen.UpdateLibraryEntry404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: entryNotFound(ctx),
		}, nil
	case errors.Is(err, library.ErrEntryShared):
		return gen.UpdateLibraryEntry403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: entryShared(ctx),
		}, nil
	case errors.Is(err, library.ErrEntryNotChangeable):
		return gen.UpdateLibraryEntry409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(
				ctx,
				codeEntryNotChangeable,
				"An entry with several files is a book or a course, only a book can be owned on paper, and the kind "+
					"of a book that was added by hand stays.",
			),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("changing an entry: %w", err)
	}

	having, err := a.namesOfSongs.OfEntry(ctx, p.User.ID, entry.ID)
	if err != nil {
		return nil, fmt.Errorf("changing an entry: %w", err)
	}

	return gen.UpdateLibraryEntry200JSONResponse(libraryEntryOf(&entry, having)), nil
}

// DeleteLibraryEntry deletes a book that was added by hand, or an entry whose files are all missing. The refusals are
// those of [libraryAPI.UpdateLibraryEntry].
func (a *libraryAPI) DeleteLibraryEntry(
	ctx context.Context,
	request gen.DeleteLibraryEntryRequestObject,
) (gen.DeleteLibraryEntryResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = a.entries.Delete(ctx, p.User.ID, p.IsAdmin, request.Id)

	switch {
	case errors.Is(err, library.ErrEntryNotFound):
		return gen.DeleteLibraryEntry404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: entryNotFound(ctx),
		}, nil
	case errors.Is(err, library.ErrEntryShared):
		return gen.DeleteLibraryEntry403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: entryShared(ctx),
		}, nil
	case errors.Is(err, library.ErrEntryNotChangeable):
		return gen.DeleteLibraryEntry409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, codeEntryNotChangeable,
				"Only a book that was added by hand, or an entry whose files are all missing, can be deleted."),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("deleting an entry: %w", err)
	}

	return gen.DeleteLibraryEntry204Response{}, nil
}

// entryNotFound is the problem for an ID that names no entry, or one that the user may not reach.
func entryNotFound(ctx context.Context) gen.ProblemApplicationProblemPlusJSONResponse {
	return notFoundProblem(ctx, "No entry has this ID.")
}

// entryShared is the problem for a user who is no administrator and asks to change what everyone sees.
func entryShared(ctx context.Context) gen.ForbiddenApplicationProblemPlusJSONResponse {
	return gen.ForbiddenApplicationProblemPlusJSONResponse(newProblem(ctx, http.StatusForbidden, codeForbidden,
		"This entry is shared with everyone. Only an administrator can change it."))
}

// invalidEntry is the problem for texts of an entry that cannot be stored.
func invalidEntry(ctx context.Context, invalid library.InvalidEntryError) gen.Problem {
	return invalidTexts(ctx, codeInvalidEntry, invalid)
}

// entryChangeOf is what the body of a request changes: null takes a correction back.
func entryChangeOf(body *gen.LibraryEntryUpdate) (library.EntryChange, error) {
	change := library.EntryChange{OwnPaper: body.OwnPaper}

	for _, field := range []struct {
		name  string
		given json.RawMessage // nil for a field that is left out
		value **string
	}{
		{library.FieldKind, body.Kind, &change.Kind},
		{library.FieldTitle, body.Title, &change.Title},
		{library.FieldPerson, body.Person, &change.Person},
		{library.FieldDescription, body.Description, &change.Description},
	} {
		if field.given == nil {
			continue
		}

		// The contract was checked before, so this is a string or null.
		if err := json.Unmarshal(field.given, field.value); err != nil {
			return library.EntryChange{}, fmt.Errorf("decoding the %s of an entry: %w", field.name, err)
		}

		if *field.value == nil {
			change.TakeBack = append(change.TakeBack, field.name)
		}
	}

	return change, nil
}

// libraryEntryOf describes an entry and the songs that have it as the contract does.
func libraryEntryOf(entry *library.Entry, having []songs.Name) gen.LibraryEntry {
	described := gen.LibraryEntry{
		Id: entry.ID, Kind: gen.LibraryEntryKind(entry.Kind), Title: entry.Title, Person: entry.Person,
		Description: entry.Description, Guessed: entry.Guessed, Shared: entry.Shared, ByHand: entry.ByHand,
		Paper: entry.Paper, OwnPaper: entry.OwnPaper, Folders: make([]gen.LibraryEntryFolder, len(entry.Folders)),
		Read: gen.LibraryEntryRead{
			Kind: gen.LibraryEntryKind(entry.Read.Kind), Title: entry.Read.Title, Person: entry.Read.Person,
			Description: entry.Read.Description,
		},
		Corrected:            make([]gen.LibraryEntryCorrected, len(entry.Corrected)),
		UnreachableLibraries: unreachableLibrariesOf(entry.Unreachable),
		Songs:                songNamesOf(having),
	}

	for i, field := range entry.Corrected {
		described.Corrected[i] = gen.LibraryEntryCorrected(field)
	}

	for i, folder := range entry.Folders {
		files := make([]gen.LibraryEntryFile, len(folder.Files))
		for j, file := range folder.Files {
			files[j] = gen.LibraryEntryFile{
				Id:           file.ID,
				Name:         file.Name,
				Kind:         gen.LibraryEntryFileKind(file.Kind),
				Size:         file.Size,
				Title:        file.Title,
				Tuning:       file.Tuning,
				Missing:      file.MissingSince != nil,
				MissingSince: file.MissingSince,
				ReadsBook:    file.ReadsBook,
				OpensAs:      opensAs(file.Name),
			}
		}

		described.Folders[i] = gen.LibraryEntryFolder{
			LibraryId: folder.LibraryID, Library: folder.Library, PathInLibrary: folder.PathInLibrary,
			Path: folder.Path, Files: files, Places: make([]gen.LibraryEntryPlace, len(folder.Places)),
		}

		for j, place := range folder.Places {
			described.Folders[i].Places[j] = libraryEntryPlaceOf(place)
		}
	}

	return described
}

// unreachableLibrariesOf describes libraries that cannot be reached as the contract does.
func unreachableLibrariesOf(libraries []library.UnreachableLibrary) []gen.LibraryUnreachable {
	described := make([]gen.LibraryUnreachable, len(libraries))
	for i, one := range libraries {
		described[i] = gen.LibraryUnreachable{Name: one.Name, LastReadAt: one.LastReadAt}
	}

	return described
}

// libraryEntryPlaceOf describes what of an entry can be sorted as the contract does.
func libraryEntryPlaceOf(place library.EntryPlace) gen.LibraryEntryPlace {
	described := gen.LibraryEntryPlace{Path: place.Path, MakesEntry: place.MakesEntry}

	if place.FileKind != "" {
		described.FileKind = new(gen.LibraryEntryPlaceFileKind(place.FileKind))
	}

	if place.Decision != "" {
		described.Decision = &gen.LibraryEntryPlaceDecision{Path: place.Decision, Automatic: place.Automatic}
	}

	return described
}

// libraryResultOf describes a result as the contract does.
func libraryResultOf(result *library.SearchResult) gen.LibraryResult {
	described := gen.LibraryResult{
		Kind: gen.LibraryResultKind(result.Kind), Title: result.Title, Person: result.Person,
		Guessed: result.Guessed, Shared: result.Shared, Missing: result.Missing,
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

	if file := result.Single; file != nil {
		name := path.Base(file.Path)
		described.SingleFile = &gen.LibrarySingleFile{Id: file.ID, Name: name, OpensAs: opensAs(name)}
	}

	return described
}

// entriesOf returns the IDs of the entries among results.
func entriesOf(results []library.SearchResult) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(results))

	for i := range results {
		if id := results[i].EntryID; id != uuid.Nil() {
			ids = append(ids, id)
		}
	}

	return ids
}

// librarySearchResultOf describes a result and the songs that have it as the contract does.
func librarySearchResultOf(result *library.SearchResult, having []songs.Name) gen.LibrarySearchResult {
	described := libraryResultOf(result)

	return gen.LibrarySearchResult{
		EntryId: described.EntryId, Kind: gen.LibrarySearchResultKind(described.Kind), Title: described.Title,
		Person: described.Person, Guessed: described.Guessed, Shared: described.Shared, Missing: described.Missing,
		Reason: (*gen.LibrarySearchResultReason)(described.Reason), File: described.File,
		SingleFile: described.SingleFile, Songs: songNamesOf(having),
	}
}

// songNamesOf describes the names of songs as the contract does.
func songNamesOf(having []songs.Name) []gen.SongName {
	names := make([]gen.SongName, len(having))
	for i, song := range having {
		names[i] = gen.SongName{Id: song.ID, Title: song.Title, Artist: song.Artist}
	}

	return names
}

// searchQueryOf is what the parameters of a request ask for.
func searchQueryOf(params gen.ListLibraryEntriesParams) library.SearchQuery {
	query := library.SearchQuery{}
	query.Cursor, query.Size = pageAsked(params.Cursor, params.Limit)

	if params.Q != nil {
		query.Text = *params.Q
	}

	query.Shared = params.Shared

	if params.Kind != nil {
		query.Kind = string(*params.Kind)
	}

	return query
}
