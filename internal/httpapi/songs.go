package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/songs"
)

// noSuchSong is what a user is told of an ID that names no song, or one that they may not reach.
const noSuchSong = "No song has this ID."

// ListSongs searches the songs of the signed-in user, or without a query lists them all, a page at a time. A cursor the
// server did not issue gets a 400 problem. What the user typed is not logged.
func (a *songsAPI) ListSongs(
	ctx context.Context,
	request gen.ListSongsRequestObject,
) (gen.ListSongsResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	query := songs.Query{}
	query.Cursor, query.Size = pageAsked(request.Params.Cursor, request.Params.Limit)

	if request.Params.Q != nil {
		query.Text = *request.Params.Q
	}

	addTo, err := a.songs.AddTo(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the songs: %w", err)
	}

	page, err := a.songs.Find(ctx, p.User.ID, query)
	if errors.Is(err, library.ErrInvalidCursor) {
		return gen.ListSongsdefaultApplicationProblemPlusJSONResponse{
			Body: invalidCursor(ctx), StatusCode: http.StatusBadRequest,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("searching the songs: %w", err)
	}

	return gen.ListSongs200JSONResponse{
		Songs: songSummariesOf(page.Songs), NextCursor: nextCursor(page.NextCursor), AddTo: libraryNamesOf(addTo),
	}, nil
}

// ListRecentSongs lists the songs that the signed-in user opened last.
func (a *songsAPI) ListRecentSongs(
	ctx context.Context,
	_ gen.ListRecentSongsRequestObject,
) (gen.ListRecentSongsResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	recent, err := a.songs.Recent(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the recent songs: %w", err)
	}

	return gen.ListRecentSongs200JSONResponse{Songs: songSummariesOf(recent)}, nil
}

// GetSong opens a song. One that is not the signed-in user's gets the same 404 problem as an ID that names none.
func (a *songsAPI) GetSong(ctx context.Context, request gen.GetSongRequestObject) (gen.GetSongResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	song, err := a.songs.Open(ctx, p.User.ID, request.Id)
	if errors.Is(err, songs.ErrSongNotFound) {
		return gen.GetSong404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx, noSuchSong),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("opening a song: %w", err)
	}

	return gen.GetSong200JSONResponse(songOf(&song)), nil
}

// CreateSong makes a song of the signed-in user, or answers 200 with the one that has this name. A text that cannot be
// stored gets a 422 invalid_song problem that names its field.
func (a *songsAPI) CreateSong(
	ctx context.Context,
	request gen.CreateSongRequestObject,
) (gen.CreateSongResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	artist := ""
	if request.Body.Artist != nil {
		artist = *request.Body.Artist
	}

	song, created, err := a.songs.Create(ctx, p.User.ID, request.Body.Title, artist)
	if invalid, ok := errors.AsType[songs.InvalidError](err); ok {
		return gen.CreateSong422ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				invalidTexts(ctx, codeInvalidSong, invalid),
			),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("making a song: %w", err)
	}

	if !created {
		return gen.CreateSong200JSONResponse(songOf(&song)), nil
	}

	return gen.CreateSong201JSONResponse(songOf(&song)), nil
}

// CreateSongLink adds a link to a song and answers with the song. A text that cannot be stored gets a 422 invalid_link
// problem that names its field, a song with the most links allowed a 409 too_many, and one that is not the signed-in
// user's the 404 problem of [songsAPI.GetSong].
func (a *songsAPI) CreateSongLink(
	ctx context.Context,
	request gen.CreateSongLinkRequestObject,
) (gen.CreateSongLinkResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	link := songs.NewLink{URL: request.Body.Url, Kind: string(request.Body.Kind)}
	if request.Body.Name != nil {
		link.Name = *request.Body.Name
	}

	song, err := a.songs.AddLink(ctx, p.User.ID, request.Id, link)
	if invalid, ok := errors.AsType[songs.InvalidError](err); ok {
		return gen.CreateSongLink422ApplicationProblemPlusJSONResponse(invalidTexts(ctx, codeInvalidLink, invalid)), nil
	}

	switch {
	case errors.Is(err, songs.ErrSongNotFound):
		return gen.CreateSongLink404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx, noSuchSong),
		}, nil
	case errors.Is(err, songs.ErrTooManyLinks):
		return gen.CreateSongLink409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, codeTooMany,
				"This song has the most links allowed. Delete one first."),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("adding a link: %w", err)
	}

	return gen.CreateSongLink201JSONResponse(songOf(&song)), nil
}

// UpdateSongLink changes the given fields of a link and answers with the song. The refusals are those of
// [songsAPI.CreateSongLink], and a 404 for a link that the song does not have.
func (a *songsAPI) UpdateSongLink(
	ctx context.Context,
	request gen.UpdateSongLinkRequestObject,
) (gen.UpdateSongLinkResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	song, err := a.songs.ChangeLink(ctx, p.User.ID, request.Id, request.LinkId, songs.LinkChange{
		URL: request.Body.Url, Kind: (*string)(request.Body.Kind), Name: request.Body.Name,
	})
	if invalid, ok := errors.AsType[songs.InvalidError](err); ok {
		return gen.UpdateSongLink422ApplicationProblemPlusJSONResponse(invalidTexts(ctx, codeInvalidLink, invalid)), nil
	}

	if problem, ok := linkNotFound(ctx, err); ok {
		return gen.UpdateSongLink404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: problem,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("changing a link: %w", err)
	}

	return gen.UpdateSongLink200JSONResponse(songOf(&song)), nil
}

// DeleteSongLink deletes a link and answers with the song. What is not found is as in [songsAPI.UpdateSongLink].
func (a *songsAPI) DeleteSongLink(
	ctx context.Context,
	request gen.DeleteSongLinkRequestObject,
) (gen.DeleteSongLinkResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	song, err := a.songs.DeleteLink(ctx, p.User.ID, request.Id, request.LinkId)
	if problem, ok := linkNotFound(ctx, err); ok {
		return gen.DeleteSongLink404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: problem,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("deleting a link: %w", err)
	}

	return gen.DeleteSongLink200JSONResponse(songOf(&song)), nil
}

// linkNotFound returns the problem for err when it says that the song or its link is not there.
func linkNotFound(ctx context.Context, err error) (gen.ProblemApplicationProblemPlusJSONResponse, bool) {
	switch {
	case errors.Is(err, songs.ErrSongNotFound):
		return notFoundProblem(ctx, noSuchSong), true
	case errors.Is(err, songs.ErrLinkNotFound):
		return notFoundProblem(ctx, "This song has no link with this ID."), true
	default:
		return gen.ProblemApplicationProblemPlusJSONResponse{}, false
	}
}

// songSummariesOf describes songs of a list as the contract does.
func songSummariesOf(found []songs.Song) []gen.SongSummary {
	described := make([]gen.SongSummary, len(found))
	for i, song := range found {
		described[i] = gen.SongSummary{
			Id: song.ID, Title: song.Title, Artist: song.Artist, Has: make([]gen.SongHas, len(song.Has)),
		}

		for j, kind := range song.Has {
			described[i].Has[j] = gen.SongHas(kind)
		}
	}

	return described
}

// songOf describes a song with everything it has as the contract does.
func songOf(song *songs.Details) gen.Song {
	described := gen.Song{
		Id: song.ID, Title: song.Title, Artist: song.Artist, Entries: make([]gen.SongEntry, len(song.Entries)),
		Links: make([]gen.SongLink, len(song.Links)), Missing: make([]gen.SongMissing, len(song.Missing)),
		AddTo: libraryNamesOf(song.AddTo), UnreachableLibraries: unreachableLibrariesOf(song.Unreachable),
	}

	for i := range song.Entries {
		entry := &song.Entries[i]
		result := libraryResultOf(&entry.SearchResult)
		described.Entries[i] = gen.SongEntry{
			EntryId: result.EntryId, Kind: gen.SongEntryKind(result.Kind), Title: result.Title, Person: result.Person,
			Guessed: result.Guessed, Shared: result.Shared, Missing: result.Missing, SingleFile: result.SingleFile,
			FileName: entry.FileName, Tuning: entry.Tuning, Note: entry.Note, Automatic: entry.Automatic,
			// Nothing was searched for, so there is no reason and no file that matched.
			Reason: nil, File: nil,
		}
	}

	for i, link := range song.Links {
		described.Links[i] = gen.SongLink{
			Id:   link.ID,
			Url:  link.URL,
			Kind: gen.SongLinkKind(link.Kind),
			Name: link.Name,
		}
	}

	for i, kind := range song.Missing {
		described.Missing[i] = gen.SongMissing(kind)
	}

	return described
}
