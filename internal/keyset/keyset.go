// Package keyset makes and reads the cursors of the lists that are read page by page: a cursor is the position of the
// last row of a page, its time and its ID, so that rows added between two requests shift no page.
package keyset

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
	"uuid"
)

// The years a cursor may name: those of a stored row, within what the database can compare with.
const (
	minYear = 2000
	maxYear = 9999
)

// ErrInvalidCursor is returned by [Parse] for a cursor that [Position.Cursor] did not make.
var ErrInvalidCursor = errors.New("keyset: invalid cursor")

// Position is where a page ends and the next begins: the time and the ID of its last row, in the order of the list.
type Position struct {
	At time.Time
	ID uuid.UUID
}

// Cursor encodes p as an opaque string. The time is in microseconds, the precision of the database, so the position
// is exact.
func (p Position) Cursor() string {
	raw := strconv.FormatInt(p.At.UnixMicro(), 10) + "." + p.ID.String()

	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// Parse decodes a cursor made by [Position.Cursor]; the time is in UTC.
func Parse(cursor string) (Position, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return Position{}, ErrInvalidCursor
	}

	micros, id, found := strings.Cut(string(raw), ".")
	if !found {
		return Position{}, ErrInvalidCursor
	}

	m, err := strconv.ParseInt(micros, 10, 64)
	if err != nil {
		return Position{}, ErrInvalidCursor
	}

	u, err := uuid.Parse(id)
	if err != nil {
		return Position{}, ErrInvalidCursor
	}

	at := time.UnixMicro(m).UTC()
	if at.Year() < minYear || at.Year() > maxYear {
		return Position{}, ErrInvalidCursor // a time the database cannot compare with
	}

	// The readers above take more spellings of a position than Cursor writes; only its own is one of ours.
	p := Position{At: at, ID: u}
	if p.Cursor() != cursor {
		return Position{}, ErrInvalidCursor
	}

	return p, nil
}
