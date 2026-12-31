package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/songs"
)

// MaxFileBytes is the largest file that can be added to a song, 500 MB. It is stored as it comes in, so it needs no
// memory.
const MaxFileBytes = 500_000_000

// MaxFactsFileBytes is the largest file of which an operation tells what it says, 20 MB. It is held in memory while it
// is read.
const MaxFactsFileBytes = 20_000_000

// The generated names of the operations that take a file, and their routes, as the mux names them.
const (
	operationAddFile   = "CreateSongFile"
	addFileRoute       = "POST /api/v1/songs/{id}/files"
	operationFileFacts = "ReadSongFileFacts"
	fileFactsRoute     = "POST /api/v1/songs/file-facts"
)

// errFileNotReceived is returned for a file whose client went away, or sent nothing for the read timeout of the server.
var errFileNotReceived = errors.New("httpapi: the file did not come in whole")

// fileKeptDetail tells the user of [library.ErrFileKept].
const fileKeptDetail = "The file is in the folder of the library, but something went wrong after that. Do not add it " +
	"again. If the song does not show it, it appears in the Library after the next reading."

// CreateSongFile adds the file in the body to a song and answers with the song. Another user's song and library get the
// same 404 problems as IDs that name none.
func (a *songsAPI) CreateSongFile(
	ctx context.Context,
	request gen.CreateSongFileRequestObject,
) (gen.CreateSongFileResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	song, err := a.songs.AddFile(ctx, p.User.ID, request.Id, songs.NewFile{
		Library: request.Params.LibraryId, Name: request.Params.Name, Content: request.Body,
	})
	if err != nil {
		return a.fileNotAdded(ctx, err)
	}

	return gen.CreateSongFile201JSONResponse(songOf(&song)), nil
}

// ReadSongFileFacts answers with the title and the artist that the file in the body says, and keeps nothing. No answer
// and no log entry repeats the name or what the file says.
func (a *songsAPI) ReadSongFileFacts(
	ctx context.Context,
	request gen.ReadSongFileFactsRequestObject,
) (gen.ReadSongFileFactsResponseObject, error) {
	title, artist, err := a.songs.FileFacts(ctx, request.Params.Name, request.Body)

	switch tooLarge := new(http.MaxBytesError); {
	case err == nil:
		return gen.ReadSongFileFacts200JSONResponse{Title: title, Artist: artist}, nil
	case errors.Is(err, songs.ErrFileNotRead):
		return gen.ReadSongFileFacts422ApplicationProblemPlusJSONResponse(newProblem(ctx,
			http.StatusUnprocessableEntity, codeInvalidFile,
			"Only what a .gp or .mp3 file says is read. The ending of the name tells which one a file is.",
		)), nil
	case errors.As(err, &tooLarge):
		return gen.ReadSongFileFacts413ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				newProblem(ctx, http.StatusRequestEntityTooLarge, codeRequestTooLarge, ""),
			),
		}, nil
	case errors.Is(err, errFileNotReceived):
		return gen.ReadSongFileFactsdefaultApplicationProblemPlusJSONResponse{
			StatusCode: http.StatusBadRequest, Body: fileNotReceivedProblem(ctx),
		}, nil
	default:
		return nil, fmt.Errorf("reading what a file says: %w", err)
	}
}

// fileNotAdded returns the answer for err, or err itself when it is an unexpected failure. No answer repeats a name.
func (a *songsAPI) fileNotAdded(ctx context.Context, err error) (gen.CreateSongFileResponseObject, error) {
	// This comes first: such an error can hold one of the others, after which nothing would have been added.
	if errors.Is(err, library.ErrFileKept) {
		a.filesLog.ErrorContext(ctx, operationFailed, slog.String("error", err.Error()))

		return gen.CreateSongFiledefaultApplicationProblemPlusJSONResponse{
			StatusCode: http.StatusInternalServerError,
			Body:       newProblem(ctx, http.StatusInternalServerError, codeInternalError, fileKeptDetail),
		}, nil
	}

	if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
		return gen.CreateSongFile413ApplicationProblemPlusJSONResponse(
			newProblem(ctx, http.StatusRequestEntityTooLarge, codeRequestTooLarge, ""),
		), nil
	}

	if detail := invalidFile(err); detail != "" {
		return gen.CreateSongFile422ApplicationProblemPlusJSONResponse(
			newProblem(ctx, http.StatusUnprocessableEntity, codeInvalidFile, detail),
		), nil
	}

	if code, detail := addingRefused(err); code != "" {
		return gen.CreateSongFile409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, code, detail),
		}, nil
	}

	if refused, ok := fileRefusedBySong(ctx, err); ok {
		return gen.CreateSongFile409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: refused,
		}, nil
	}

	switch {
	case errors.Is(err, songs.ErrSongNotFound):
		return gen.CreateSongFile404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx, noSuchSong),
		}, nil
	case errors.Is(err, library.ErrLibraryNotFound):
		return gen.CreateSongFile404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx,
				"You have no library with this ID that accepts files."),
		}, nil
	case errors.Is(err, errFileNotReceived):
		return gen.CreateSongFiledefaultApplicationProblemPlusJSONResponse{
			StatusCode: http.StatusBadRequest,
			Body:       fileNotReceivedProblem(ctx),
		}, nil
	default:
		return nil, fmt.Errorf("adding a file to a song: %w", err)
	}
}

// fileRefusedBySong returns the problem for err when it says that the song takes no file, or not one more.
func fileRefusedBySong(ctx context.Context, err error) (gen.ConflictApplicationProblemPlusJSONResponse, bool) {
	switch {
	case errors.Is(err, songs.ErrSongWithoutArtist):
		return conflict(ctx, codeSongWithoutArtist,
			"The folder of a song lies in that of its artist. Give the song an artist first."), true
	case errors.Is(err, songs.ErrTooManyEntries):
		return tooManyEntries(ctx), true
	default:
		return gen.ConflictApplicationProblemPlusJSONResponse{}, false
	}
}

// fileNotReceivedProblem tells the user of [errFileNotReceived].
func fileNotReceivedProblem(ctx context.Context) gen.Problem {
	return newProblem(ctx, http.StatusBadRequest, codeInvalidRequest, "The file did not arrive completely.")
}

// maxFileOf returns the largest file that the operation of route takes as its body, or 0 for one that takes none.
// addFile is the limit of a file that is added to a song.
func maxFileOf(route string, addFile int64) int64 {
	switch route {
	case addFileRoute:
		return addFile
	case fileFactsRoute:
		return MaxFactsFileBytes
	default:
		return 0
	}
}

// invalidFile says what is wrong with the file when err is about that, and else nothing.
func invalidFile(err error) string {
	switch {
	case errors.Is(err, library.ErrFileKind):
		return "Only tabs, tracks, videos and documents can be added to a song. The ending of the name tells " +
			"which one a file is."
	case errors.Is(err, library.ErrFileName):
		return "Nothing is left of the name of the file, or of the title or the artist of the song, without the " +
			"characters that cannot be in the name of a file or folder."
	case errors.Is(err, library.ErrFileEmpty):
		return "The file is empty."
	default:
		return ""
	}
}

func libraryNamesOf(libraries []library.AcceptingLibrary) []gen.LibraryName {
	named := make([]gen.LibraryName, len(libraries))
	for i, one := range libraries {
		named[i] = gen.LibraryName{Id: one.ID, Name: one.Name}
	}

	return named
}

// receiveFile is the [gen.StrictMiddlewareFunc] that lets a file take as long to come in as it needs. The timeouts of
// the server are for whole requests and answers. Here the read timeout is for each part, so that a client that stopped
// sending is still dropped, and the write timeout begins when the operation is done.
func receiveFile(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	if operationID != operationAddFile && operationID != operationFileFacts {
		return next
	}

	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		// The deadlines are of the network, so they need the system's time. When setting one fails, the connection is
		// gone, and reading fails, too.
		controller := http.NewResponseController(w)
		body := &receivedFile{ReadCloser: r.Body, ctx: ctx, setDeadline: func(at time.Time) {
			_ = controller.SetReadDeadline(at)
		}}

		if server, ok := ctx.Value(http.ServerContextKey).(*http.Server); ok {
			body.timeout = server.ReadTimeout
		}

		stop := context.AfterFunc(ctx, func() { body.setDeadline(time.Now()) })
		defer stop()

		received, err := withBody(request, body)
		if err != nil {
			return nil, err
		}

		response, err := next(ctx, w, r, received)

		writeDeadlineOf(w, r)()

		return response, err
	}
}

// withBody returns request, one of an operation that takes a file, with body as that file.
func withBody(request any, body io.Reader) (any, error) {
	switch file := request.(type) {
	case gen.CreateSongFileRequestObject:
		file.Body = body

		return file, nil
	case gen.ReadSongFileFactsRequestObject:
		file.Body = body

		return file, nil
	default:
		return nil, fmt.Errorf("receiving a file: the request is a %T", request)
	}
}

// receivedFile is the content of a file while it comes in.
type receivedFile struct {
	io.ReadCloser

	ctx         context.Context //nolint:containedctx // It is that of the request, and so is the body.
	timeout     time.Duration   // for each part; none when it is 0
	setDeadline func(at time.Time)
}

// Read returns [errFileNotReceived] without the cause, which is of the network or of the client, and an
// [http.MaxBytesError] as it is.
func (f *receivedFile) Read(p []byte) (int, error) {
	if f.ctx.Err() == nil && f.timeout > 0 {
		f.setDeadline(time.Now().Add(f.timeout))
	}

	n, err := f.ReadCloser.Read(p)

	switch tooLarge := new(http.MaxBytesError); {
	case errors.Is(err, io.EOF):
		// From now on the server reads ahead to learn when the client leaves. It would take a deadline for that, and
		// end the context while the file is being stored.
		f.setDeadline(time.Time{})
	case err != nil && !errors.As(err, &tooLarge):
		return n, errFileNotReceived
	}

	return n, err //nolint:wrapcheck // a decorator passes the reader's error through unchanged
}
