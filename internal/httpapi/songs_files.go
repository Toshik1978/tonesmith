package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/songs"
)

// MaxFileBytes is the largest file that can be added to a song, 500 MB. It comes in parts and is stored as they come,
// so it needs no memory.
const MaxFileBytes = 500_000_000

// MaxPartBytes is the largest part of such a file that one request brings, 20 MB. A proxy in front of the service may
// limit the size of a request, so no operation takes a larger body.
const MaxPartBytes = 20_000_000

// MaxFactsFileBytes is the largest file of which an operation tells what it says, 20 MB. It is held in memory while it
// is read.
const MaxFactsFileBytes = 20_000_000

// The generated names of the operations that take a file or a part of one, and their routes, as the mux names them.
const (
	operationSendPart  = "SendSongUploadPart"
	sendPartRoute      = "POST /api/v1/song-uploads/{id}/parts"
	operationFileFacts = "ReadSongFileFacts"
	fileFactsRoute     = "POST /api/v1/songs/file-facts"
)

// errFileNotReceived is returned for a file whose client went away, or sent nothing for the read timeout of the server.
var errFileNotReceived = errors.New("httpapi: the file did not come in whole")

// fileKeptDetail tells the user of [library.ErrFileKept].
const fileKeptDetail = "The file is in the folder of the library, but something went wrong after that. Do not add it " +
	"again. If the song does not show it, it appears in the Library after the next reading."

// StartSongUpload starts adding a file to a song, whose content comes with [songsAPI.SendSongUploadPart]. It answers
// with what can be refused before that. Another user's song and library get the same 404 problems as IDs that name
// none.
func (a *songsAPI) StartSongUpload(
	ctx context.Context,
	request gen.StartSongUploadRequestObject,
) (gen.StartSongUploadResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	if request.Body.Size > MaxFileBytes {
		return gen.StartSongUpload413ApplicationProblemPlusJSONResponse(
			newProblem(ctx, http.StatusRequestEntityTooLarge, codeRequestTooLarge, ""),
		), nil
	}

	started, err := a.uploads.Start(ctx, p.User.ID, request.Id, songs.UploadedFile{
		Library: request.Body.LibraryId, Name: request.Body.Name, Size: request.Body.Size,
	})
	if err != nil {
		problem, failure := uploadProblem(ctx, err)
		if failure != nil {
			return nil, failure
		}

		return gen.StartSongUploaddefaultApplicationProblemPlusJSONResponse{
			StatusCode: problem.Status, Body: problem,
		}, nil
	}

	return gen.StartSongUpload201JSONResponse(uploadOf(started)), nil
}

// GetSongUpload answers how far an upload of the signed-in user is, or with the problem with which it failed. Another
// user's upload gets the same 404 problem as an ID that names none.
func (a *songsAPI) GetSongUpload(
	ctx context.Context,
	request gen.GetSongUploadRequestObject,
) (gen.GetSongUploadResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	found, err := a.uploads.Get(p.User.ID, request.Id)
	if err != nil {
		problem, failure := uploadProblem(ctx, err)
		if failure != nil {
			return nil, failure
		}

		return gen.GetSongUploaddefaultApplicationProblemPlusJSONResponse{
			StatusCode: problem.Status, Body: problem,
		}, nil
	}

	return gen.GetSongUpload200JSONResponse(uploadOf(found)), nil
}

// SendSongUploadPart takes the next part of a file and answers how far the upload is then, after the last part with the
// song. The refusals are those of [songsAPI.GetSongUpload], and those of the part itself.
func (a *songsAPI) SendSongUploadPart(
	ctx context.Context,
	request gen.SendSongUploadPartRequestObject,
) (gen.SendSongUploadPartResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	received, err := a.uploads.Receive(ctx, p.User.ID, request.Id, request.Params.Offset, request.Body)
	if err != nil {
		problem, failure := uploadProblem(ctx, err)
		if failure != nil {
			return nil, failure
		}

		return gen.SendSongUploadPartdefaultApplicationProblemPlusJSONResponse{
			StatusCode: problem.Status, Body: problem,
		}, nil
	}

	return gen.SendSongUploadPart200JSONResponse(uploadOf(received)), nil
}

// StopSongUpload ends an upload of the signed-in user and leaves nothing of its file. One whose content is complete
// gets a 409 upload_finished.
func (a *songsAPI) StopSongUpload(
	ctx context.Context,
	request gen.StopSongUploadRequestObject,
) (gen.StopSongUploadResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	if err = a.uploads.Stop(p.User.ID, request.Id); err != nil {
		problem, failure := uploadProblem(ctx, err)
		if failure != nil {
			return nil, failure
		}

		return gen.StopSongUploaddefaultApplicationProblemPlusJSONResponse{
			StatusCode: problem.Status, Body: problem,
		}, nil
	}

	return gen.StopSongUpload204Response{}, nil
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

// uploadProblem returns the problem for err, which an upload answered, or err itself when it is an unexpected failure.
// No problem repeats a name. A file that could not be added is logged by [songs.Uploads], not here.
func uploadProblem(ctx context.Context, err error) (gen.Problem, error) {
	// This comes first: such an error can hold one of the others, after which nothing would have been added.
	if errors.Is(err, library.ErrFileKept) {
		return newProblem(ctx, http.StatusInternalServerError, codeInternalError, fileKeptDetail), nil
	}

	if errors.Is(err, songs.ErrNotAdded) {
		return newProblem(ctx, http.StatusInternalServerError, codeInternalError, ""), nil
	}

	if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
		return newProblem(ctx, http.StatusRequestEntityTooLarge, codeRequestTooLarge, ""), nil
	}

	if detail := invalidFile(err); detail != "" {
		return newProblem(ctx, http.StatusUnprocessableEntity, codeInvalidFile, detail), nil
	}

	if code, detail := addingRefused(err); code != "" {
		return newProblem(ctx, http.StatusConflict, code, detail), nil
	}

	if refused, ok := fileRefusedBySong(ctx, err); ok {
		return gen.Problem(refused), nil
	}

	if code, detail := uploadRefused(err); code != "" {
		return newProblem(ctx, http.StatusConflict, code, detail), nil
	}

	if detail := notThereForUpload(err); detail != "" {
		return newProblem(ctx, http.StatusNotFound, codeNotFound, detail), nil
	}

	if errors.Is(err, errFileNotReceived) {
		return fileNotReceivedProblem(ctx), nil
	}

	return gen.Problem{}, fmt.Errorf("adding a file to a song: %w", err)
}

// notThereForUpload says what the user does not have when err is about that, and else nothing.
func notThereForUpload(err error) string {
	switch {
	case errors.Is(err, songs.ErrUploadNotFound):
		return "There is no such upload, or it has ended."
	case errors.Is(err, songs.ErrSongNotFound):
		return noSuchSong
	case errors.Is(err, library.ErrLibraryNotFound):
		return "You have no library with this ID that accepts files."
	default:
		return ""
	}
}

// uploadRefused returns the code of a conflict, and what the user is told, when err says that an upload cannot be
// started, go on or be stopped now, and else nothing.
func uploadRefused(err error) (code, detail string) {
	switch {
	case errors.Is(err, songs.ErrTooManyUploads):
		return codeTooMany, "You are adding the most files allowed at a time. Wait until one is finished, or stop one."
	case errors.Is(err, songs.ErrUploadOffset):
		return codeUploadOffset, "This part does not begin where the file is, or another part is still coming in."
	case errors.Is(err, songs.ErrUploadFinished):
		return codeUploadFinished, "The file has arrived completely, so adding it cannot be stopped any more."
	default:
		return "", ""
	}
}

// uploadOf describes an upload as the contract does.
func uploadOf(one songs.Upload) gen.SongUpload {
	described := gen.SongUpload{Id: one.ID, Size: one.Size, Received: one.Received, PartBytes: MaxPartBytes}

	if one.Song != nil {
		song := songOf(one.Song)
		described.Song = &song
	}

	return described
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

// maxFileOf returns how much of a file the operation of route takes as its body, or 0 for one that takes none.
func maxFileOf(route string) int64 {
	switch route {
	case sendPartRoute:
		return MaxPartBytes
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
	case errors.Is(err, library.ErrNoFolder):
		return "The folder that the song would get in this library is sorted as something else. Change that on " +
			"the page To sort, under What was decided, and add the file again."
	case errors.Is(err, library.ErrNoFolderName):
		return "This library has no folder for the song, and none can be made: no folder can be called like the " +
			"artist that the tab of the song names."
	case errors.Is(err, library.ErrFileEmpty):
		return "The file is empty."
	case errors.Is(err, songs.ErrUploadSize):
		return "The file is larger than it was when adding it began. Add it again."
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

// receiveFile is the [gen.StrictMiddlewareFunc] that lets a file, or a part of one, take as long to come in as it
// needs. The timeouts of the server are for whole requests and answers. Here the read timeout is for each read, so that
// a client that stopped sending is still dropped, and the write timeout begins when the operation is done.
func receiveFile(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	if operationID != operationSendPart && operationID != operationFileFacts {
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
	case gen.SendSongUploadPartRequestObject:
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
	timeout     time.Duration   // for each read; none when it is 0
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
