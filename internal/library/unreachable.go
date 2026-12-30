package library

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// UnreachableLibrary is a library whose folder could not be reached at the last reading, as the users see it who see
// its entries. It does not tell where the folder is.
type UnreachableLibrary struct {
	ID   uuid.UUID
	Name string
	// LastReadAt is when the last complete reading ended, in UTC; nil before the first.
	LastReadAt *time.Time
}

// Unreachable returns the libraries that user may see, their own and the shared ones, and that could not be reached, by
// name.
func (s *Search) Unreachable(ctx context.Context, user uuid.UUID) ([]UnreachableLibrary, error) {
	return unreachableLibraries(ctx, s.queries, user)
}

func unreachableLibraries(ctx context.Context, queries *dbq.Queries, user uuid.UUID) ([]UnreachableLibrary, error) {
	rows, err := queries.ListUnreachableLibraries(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("listing the libraries that cannot be reached: %w", err)
	}

	var libraries []UnreachableLibrary
	for _, row := range rows {
		libraries = append(libraries, UnreachableLibrary{ID: row.ID, Name: row.Name, LastReadAt: inUTC(row.LastReadAt)})
	}

	return libraries, nil
}

// inUTC returns a time of the database in UTC, or nil for none.
func inUTC(at *time.Time) *time.Time {
	if at == nil {
		return nil
	}

	return new(at.UTC())
}
