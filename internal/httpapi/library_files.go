package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
)

// fileSecurityPolicy replaces [contentSecurityPolicy] for the files of the libraries: whatever a file holds, it runs
// no script, and no page can frame it. Media of the own origin are allowed, because a browser that opens audio or video
// at its own address plays it in a page of its own making, under this policy.
const fileSecurityPolicy = "default-src 'none'; media-src 'self'; frame-ancestors 'none'"

// shownType returns the media type of a file that the browser may show, by the ending of its name: PDF, and the audio
// and video that browsers commonly play. Any other file, for which it returns "", is only downloaded. HTML, SVG and XML
// must never be here, as they can run script in the origin of the app, nor may the type ever come from the content.
func shownType(name string) string {
	return map[string]string{
		".pdf":  "application/pdf",
		".mp3":  "audio/mpeg",
		".m4a":  "audio/mp4",
		".aac":  "audio/aac",
		".ogg":  "audio/ogg",
		".opus": "audio/ogg",
		".flac": "audio/flac",
		".wav":  "audio/wav",
		".mp4":  "video/mp4",
		".m4v":  "video/mp4",
		".webm": "video/webm",
		".mov":  "video/quicktime",
	}[strings.ToLower(path.Ext(name))]
}

// opensAs tells the app what the browser does with a file of this name, which [shownType] decides.
func opensAs(name string) gen.LibraryOpensAs {
	mediaType := shownType(name)

	switch {
	case mediaType == "":
		return gen.LibraryOpensAsDownload
	case strings.HasPrefix(mediaType, "audio/"):
		return gen.LibraryOpensAsAudio
	case strings.HasPrefix(mediaType, "video/"):
		return gen.LibraryOpensAsVideo
	default:
		return gen.LibraryOpensAsPdf
	}
}

// GetLibraryFileContent delivers a file, with ranges. One that the signed-in user may not reach gets the same 404
// problem as an ID that names none, and one that cannot be opened now a 404 file_missing.
func (a *libraryAPI) GetLibraryFileContent(
	ctx context.Context,
	request gen.GetLibraryFileContentRequestObject,
) (gen.GetLibraryFileContentResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	file, err := a.files.Open(ctx, p.User.ID, request.Id)

	switch {
	case errors.Is(err, library.ErrFileNotFound):
		return gen.GetLibraryFileContent404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx, "No file has this ID."),
		}, nil
	case errors.Is(err, library.ErrFileMissing):
		return gen.GetLibraryFileContent404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				newProblem(ctx, http.StatusNotFound, codeFileMissing,
					"The file is not in its folder any more, or the folder cannot be reached right now."),
			),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("opening a file: %w", err)
	}

	return fileContent{file: file, download: request.Params.Download != nil && *request.Params.Download}, nil
}

// fileContent is the response that delivers a file. Sending it closes the file.
type fileContent struct {
	file library.OpenFile
	// download makes any file an attachment.
	download bool
	// request is what [tellFileRequest] adds: which part of the file is asked for, and which one the client has.
	request *http.Request
}

// tellFileRequest is the [gen.StrictMiddlewareFunc] that hands the request to a [fileContent], as an operation does not
// see it.
func tellFileRequest(next gen.StrictHandlerFunc, _ string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		response, err := next(ctx, w, r, request)
		if content, ok := response.(fileContent); ok {
			content.request = r

			return content, err
		}

		return response, err
	}
}

// VisitGetLibraryFileContentResponse sends the file, or the part of it that the request asks for. A client that goes
// away or stops reading is no error; the server closes the connection of an answer that is not whole.
func (c fileContent) VisitGetLibraryFileContentResponse(w http.ResponseWriter) error {
	defer c.file.Content.Close()

	disposition, mediaType := "inline", shownType(c.file.Name)
	if mediaType == "" || c.download {
		disposition, mediaType = "attachment", "application/octet-stream"
	}

	header := w.Header()
	header.Set("Content-Type", mediaType)
	header.Set("Content-Disposition", disposition+"; filename*=UTF-8''"+encodedFileName(c.file.Name))
	header.Set("Content-Security-Policy", fileSecurityPolicy)
	header.Set("Cache-Control", "private, no-cache")

	// No player asks for several ranges at once, which would be answered in a format of its own. A server may ignore
	// them, and then sends the whole file.
	if strings.Contains(c.request.Header.Get("Range"), ",") {
		c.request.Header.Del("Range")
	}

	content := &sentContent{ReadSeeker: c.file.Content, extendDeadline: writeDeadlineOf(w, c.request)}
	http.ServeContent(w, c.request, "", c.file.ModTime, content)

	return content.failure
}

// encodedFileName encodes name for the parameter filename* of a Content-Disposition (RFC 6266, RFC 8187). It is sent
// without a plain filename next to it, in which browsers read percent signs and backslashes differently.
func encodedFileName(name string) string {
	return strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
}

// sentContent is the content of a file while it is sent.
type sentContent struct {
	io.ReadSeeker

	// extendDeadline is called after each part that was read, before it is sent.
	extendDeadline func()
	// failure is why the file could not be read to its end. It does not name the file.
	failure error
}

func (c *sentContent) Read(p []byte) (int, error) {
	n, err := c.ReadSeeker.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		cause := err
		if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
			cause = pathErr.Err
		}

		c.failure = fmt.Errorf("reading a file of a library: %w", cause)
	}

	c.extendDeadline()

	return n, err //nolint:wrapcheck // a decorator passes the reader's error through unchanged
}

// writeDeadlineOf returns a function that gives the client of r the whole write timeout of the server again, from now
// on. Called for each part, it lets a long file take as long as it needs, while a client that stopped reading is still
// dropped.
func writeDeadlineOf(w http.ResponseWriter, r *http.Request) func() {
	server, ok := r.Context().Value(http.ServerContextKey).(*http.Server)
	if !ok || server.WriteTimeout <= 0 {
		return func() { /* Without a write timeout there is no deadline to move. */ }
	}

	controller := http.NewResponseController(w)

	return func() {
		// The system's time, as the deadline is one of the network. When this fails, the connection is gone, and
		// sending the part fails too.
		_ = controller.SetWriteDeadline(time.Now().Add(server.WriteTimeout))
	}
}
