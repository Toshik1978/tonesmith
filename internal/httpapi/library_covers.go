package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
)

// shownImageType returns the media type of an image that the browser may show, by its first bytes and never by a name
// or by what a book says. For anything else it returns "". SVG must never be here, as it can run script.
func shownImageType(image []byte) string {
	mediaType := http.DetectContentType(image)
	if slices.Contains([]string{"image/jpeg", "image/png", "image/gif", "image/webp"}, mediaType) {
		return mediaType
	}

	return ""
}

// GetLibraryEntryCover delivers the cover of a book. A client that has it already is told so before a file is read.
// Whatever the reason is that there is none, the answer is the same 404 problem.
func (a *libraryAPI) GetLibraryEntryCover(
	ctx context.Context,
	request gen.GetLibraryEntryCoverRequestObject,
) (gen.GetLibraryEntryCoverResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	cover, err := a.covers.Find(ctx, p.User.ID, request.Id)
	if err != nil {
		return noCover(ctx, err)
	}

	if known := request.Params.IfNoneMatch; known != nil && matchesETag(*known, cover.ETag) {
		return coverImage{etag: cover.ETag}, nil
	}

	image, err := a.covers.Read(ctx, cover)
	if err != nil {
		return noCover(ctx, err)
	}

	mediaType := shownImageType(image)
	if mediaType == "" {
		return noCover(ctx, library.ErrCoverNotFound)
	}

	return coverImage{etag: cover.ETag, mediaType: mediaType, image: image}, nil
}

// noCover answers with the problem that there is no cover, or returns any other error as a failure.
func noCover(ctx context.Context, err error) (gen.GetLibraryEntryCoverResponseObject, error) {
	if !errors.Is(err, library.ErrCoverNotFound) {
		return nil, fmt.Errorf("delivering a cover: %w", err)
	}

	return gen.GetLibraryEntryCover404ApplicationProblemPlusJSONResponse{
		ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx, "No book with this ID has a cover."),
	}, nil
}

// matchesETag reports whether the If-None-Match header known names the ETag etag.
func matchesETag(known, etag string) bool {
	for one := range strings.SplitSeq(known, ",") {
		if one = strings.TrimSpace(one); one == "*" || strings.TrimPrefix(one, "W/") == etag {
			return true
		}
	}

	return false
}

// coverImage is the response that delivers a cover, or tells that it has not changed when it has no image.
type coverImage struct {
	etag, mediaType string
	image           []byte
}

// VisitGetLibraryEntryCoverResponse sends the image.
func (c coverImage) VisitGetLibraryEntryCoverResponse(w http.ResponseWriter) error {
	header := w.Header()
	header.Set("Content-Security-Policy", fileSecurityPolicy)
	header.Set("Cache-Control", "private, no-cache")
	header.Set("ETag", c.etag)

	if c.image == nil {
		w.WriteHeader(http.StatusNotModified)

		return nil
	}

	header.Set("Content-Type", c.mediaType)
	header.Set("Content-Length", strconv.Itoa(len(c.image)))

	if _, err := w.Write(c.image); err != nil {
		return fmt.Errorf("sending a cover: %w", err)
	}

	return nil
}
