package library

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
	"uuid"
)

// ErrInvalidCursor is returned by [Search.Find] and [ParsePosition] for a cursor that was not issued.
var ErrInvalidCursor = errors.New("library: invalid cursor")

// OneMore is what to ask for to get a page of size: one more row tells whether there is a next page.
func OneMore(size int) int32 {
	return int32(size + 1) //nolint:gosec // size is capped by the API contract, far below int32.
}

// PageOf makes a page of size from rows, of which there is one more when there is a next page, and returns it with the
// cursor of the next page, which is empty on the last one. describe returns the result and the position of a row.
func PageOf[Row, Result any](rows []Row, size int, describe func(*Row) (Result, Position)) ([]Result, string) {
	results := make([]Result, min(len(rows), size))

	var last Position
	for i := range results {
		results[i], last = describe(&rows[i])
	}

	if len(rows) > size {
		return results, last.Cursor()
	}

	return results, ""
}

// Position is where a page ends and the next begins: what the results are ordered by, of its last result. The zero one
// is before the first result. A list that is not ordered by all of it leaves the rest empty.
type Position struct {
	Place   int32
	Partial bool
	Title   string
	ID      uuid.UUID
}

// Cursor encodes p as an opaque string.
func (p Position) Cursor() string {
	return base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, "%d.%t.%s.%s", p.Place, p.Partial, p.ID, p.Title))
}

// ParsePosition decodes a cursor made by [Position.Cursor], or an empty one.
func ParsePosition(cursor string) (Position, error) {
	if cursor == "" {
		return Position{}, nil
	}

	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || !utf8.Valid(raw) || slices.Contains(raw, 0) { // which the database would refuse
		return Position{}, ErrInvalidCursor
	}

	const fields = 4

	parts := strings.SplitN(string(raw), ".", fields)
	if len(parts) != fields {
		return Position{}, ErrInvalidCursor
	}

	place, placeErr := strconv.ParseInt(parts[0], 10, 32)
	partial, partialErr := strconv.ParseBool(parts[1])
	id, idErr := uuid.Parse(parts[2])

	// These readers take more spellings than Cursor writes; only its own is one of ours.
	p := Position{Place: int32(place), Partial: partial, Title: parts[3], ID: id}
	if errors.Join(placeErr, partialErr, idErr) != nil || p.Cursor() != cursor {
		return Position{}, ErrInvalidCursor
	}

	return p, nil
}
