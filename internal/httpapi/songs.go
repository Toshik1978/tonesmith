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
		Songs: songSummariesOf(page.Songs), NextCursor: nextCursor(page.NextCursor),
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
			ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx, "No song has this ID."),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("opening a song: %w", err)
	}

	return gen.GetSong200JSONResponse(songOf(&song)), nil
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
		UnreachableLibraries: unreachableLibrariesOf(song.Unreachable),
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
