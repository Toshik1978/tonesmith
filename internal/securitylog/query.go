package securitylog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/keyset"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// ErrInvalidCursor is returned by [Reader.List] for a cursor that this package did not issue.
var ErrInvalidCursor = errors.New("securitylog: invalid cursor")

// Entry is a stored security event as admins read it.
type Entry struct {
	ID         uuid.UUID
	OccurredAt time.Time
	Kind       Kind
	// Actor is the email of the user who did it; nil when no user did or the user has been deleted.
	Actor *string
	// ActorID is the ID of the user who did it, also of one who has been deleted; nil when no user did.
	ActorID *uuid.UUID
	// Target is the email of the user it was done to, or of the person an invite or a failed sign-in was about;
	// nil when there is none or the user has been deleted.
	Target *string
	// TargetID is the ID of the user it was done to, also of one who has been deleted; nil when it was no user.
	TargetID *uuid.UUID
	// IP is the address the action came from; nil when unknown.
	IP            *netip.Addr
	CorrelationID string
	// Detail holds the non-sensitive extras of the event; an empty map when there are none.
	Detail map[string]any
}

// Page is one page of events, newest first.
type Page struct {
	Events []Entry
	// NextCursor, passed to [Reader.List], returns the events after this page; empty when this is the last page.
	NextCursor string
}

// Reader lists the stored security events. It is safe for concurrent use.
type Reader struct {
	queries *dbq.Queries
}

// NewReader returns a Reader on db, a pool, connection or transaction.
func NewReader(db dbq.DBTX) *Reader {
	return &Reader{queries: dbq.New(db)}
}

// List returns up to limit events, newest first; events of the same instant are ordered by ID, newest first.
// cursor is empty for the first page, or the NextCursor of the page before. The cursor is a keyset position, not an
// offset, so events recorded between two requests never shift the pages. List returns [ErrInvalidCursor] for a
// cursor it did not issue.
func (r *Reader) List(ctx context.Context, cursor string, limit int) (Page, error) {
	var (
		rows []eventRow
		err  error
	)

	// One more row than the page says whether there is a next page without a second query.
	fetch := int32(limit + 1) //nolint:gosec // limit is capped by the API contract, far below int32.

	if cursor == "" {
		rows, err = r.first(ctx, fetch)
	} else {
		var after keyset.Position

		if after, err = keyset.Parse(cursor); err != nil {
			return Page{}, ErrInvalidCursor
		}

		rows, err = r.after(ctx, after, fetch)
	}

	if err != nil {
		return Page{}, fmt.Errorf("listing security events: %w", err)
	}

	page := Page{Events: make([]Entry, 0, min(len(rows), limit))}

	for i := range min(len(rows), limit) {
		entry, entryErr := entryOf(&rows[i])
		if entryErr != nil {
			return Page{}, entryErr
		}

		page.Events = append(page.Events, entry)
	}

	if len(rows) > limit {
		last := page.Events[len(page.Events)-1]
		page.NextCursor = keyset.Position{At: last.OccurredAt, ID: last.ID}.Cursor()
	}

	return page, nil
}

// eventRow is a listed row, whichever query returned it.
type eventRow = dbq.ListSecurityEventsRow

func (r *Reader) first(ctx context.Context, limit int32) ([]eventRow, error) {
	rows, err := r.queries.ListSecurityEvents(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("querying the first page: %w", err)
	}

	return rows, nil
}

func (r *Reader) after(ctx context.Context, after keyset.Position, limit int32) ([]eventRow, error) {
	rows, err := r.queries.ListSecurityEventsAfter(ctx, dbq.ListSecurityEventsAfterParams{
		AfterOccurredAt: after.At, AfterID: after.ID, PageSize: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("querying the page after a cursor: %w", err)
	}

	next := make([]eventRow, len(rows))
	for i := range rows {
		next[i] = eventRow(rows[i])
	}

	return next, nil
}

func entryOf(row *eventRow) (Entry, error) {
	detail := map[string]any{}
	if err := json.Unmarshal(row.Detail, &detail); err != nil {
		return Entry{}, fmt.Errorf("decoding the detail of event %s: %w", row.ID, err)
	}

	target := row.TargetUserEmail
	if target == nil {
		target = row.TargetEmail
	}

	return Entry{
		ID:            row.ID,
		OccurredAt:    row.OccurredAt,
		Kind:          Kind(row.Kind),
		Actor:         row.ActorEmail,
		ActorID:       row.ActorUserID,
		Target:        target,
		TargetID:      row.TargetUserID,
		IP:            row.Ip,
		CorrelationID: row.CorrelationID,
		Detail:        detail,
	}, nil
}
