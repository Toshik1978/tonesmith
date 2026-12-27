package securitylog_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// recordedAt is the fake clock time at which the events in these tests are recorded.
func recordedAt() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

// storedEvent is a security_events row as the tests read it back.
type storedEvent struct {
	ID            uuid.UUID
	OccurredAt    time.Time
	Kind          string
	ActorUserID   *uuid.UUID
	TargetUserID  *uuid.UUID
	TargetEmail   *string
	IP            *netip.Addr
	CorrelationID string
	Detail        string
}

// storedEvents returns every security event in the database, oldest first.
func storedEvents(t *testing.T, db interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
},
) []storedEvent {
	t.Helper()

	rows, err := db.Query(context.Background(), `
		SELECT id, occurred_at, kind, actor_user_id, target_user_id, target_email, ip, correlation_id, detail::text
		FROM security_events
		ORDER BY occurred_at, id`)
	if err != nil {
		t.Fatalf("reading security events: %v", err)
	}
	defer rows.Close()

	var events []storedEvent

	for rows.Next() {
		var e storedEvent

		err := rows.Scan(&e.ID, &e.OccurredAt, &e.Kind, &e.ActorUserID, &e.TargetUserID, &e.TargetEmail, &e.IP,
			&e.CorrelationID, &e.Detail)
		if err != nil {
			t.Fatalf("scanning a security event: %v", err)
		}

		events = append(events, e)
	}

	if err := rows.Err(); err != nil {
		t.Fatalf("reading security events: %v", err)
	}

	return events
}

func newRecorder(db *pgxpool.Pool) *securitylog.Recorder {
	return securitylog.NewRecorder(db, clock.NewFakeClock(recordedAt()))
}

// insertUser adds an active user and returns their ID.
func insertUser(t *testing.T, pool *pgxpool.Pool, email string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()

	_, err := pool.Exec(t.Context(),
		`INSERT INTO users (id, email, display_name, status, created_at) VALUES ($1, $2, 'Member', 'active', $3)`,
		id, email, recordedAt())
	if err != nil {
		t.Fatalf("inserting the user %s: %v", email, err)
	}

	return id
}

// 001/FR-042: an event says what happened, when, by whom, to whom and from where.
func TestRecordStoresEveryField(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	actor := insertUser(t, pool, "admin@example.com")
	target := insertUser(t, pool, "member@example.com")
	ctx := observability.WithCorrelationID(context.Background(), "req-123")

	err := newRecorder(pool).Record(ctx, securitylog.Event{
		Kind:         securitylog.SignInFailed,
		ActorUserID:  actor,
		TargetUserID: target,
		TargetEmail:  "someone@example.com",
		IP:           netip.MustParseAddr("2001:db8::1"),
		Detail:       map[string]string{"reason": "bad_password", "method": "password"},
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	events := storedEvents(t, pool)
	if len(events) != 1 {
		t.Fatalf("stored %d events, want 1", len(events))
	}

	got := events[0]

	if version := got.ID[6] >> 4; version != 7 {
		t.Errorf("id %v is version %d, want a time-ordered version 7", got.ID, version)
	}

	if !got.OccurredAt.Equal(recordedAt()) {
		t.Errorf("occurred_at = %v, want the clock time %v", got.OccurredAt, recordedAt())
	}

	wantEmail, wantIP := "someone@example.com", netip.MustParseAddr("2001:db8::1")

	want := storedEvent{
		ID:            got.ID,
		OccurredAt:    got.OccurredAt,
		Kind:          "sign_in_failed",
		ActorUserID:   &actor,
		TargetUserID:  &target,
		TargetEmail:   &wantEmail,
		IP:            &wantIP,
		CorrelationID: "req-123",
		Detail:        got.Detail,
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("stored event = %+v, want %+v", got, want)
	}

	var detail map[string]string
	if err := json.Unmarshal([]byte(got.Detail), &detail); err != nil {
		t.Fatalf("detail %q is not JSON: %v", got.Detail, err)
	}

	if !reflect.DeepEqual(detail, map[string]string{"reason": "bad_password", "method": "password"}) {
		t.Errorf("detail = %v, want reason and method as recorded", detail)
	}
}

func TestRecordLeavesAbsentFieldsNull(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	err := newRecorder(pool).Record(context.Background(), securitylog.Event{Kind: securitylog.SessionsEnded})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	events := storedEvents(t, pool)
	if len(events) != 1 {
		t.Fatalf("stored %d events, want 1", len(events))
	}

	got := events[0]

	if got.ActorUserID != nil || got.TargetUserID != nil || got.TargetEmail != nil || got.IP != nil {
		t.Errorf("absent actor, target, email and ip were stored as %+v, want NULL", got)
	}

	if got.CorrelationID != "" {
		t.Errorf("correlation_id = %q, want empty without one in the context", got.CorrelationID)
	}

	if got.Detail != "{}" {
		t.Errorf("detail = %q, want an empty object", got.Detail)
	}
}

// The deletion of a user leaves their ID in the events, so an event that comes just after it is stored in the same way.
func TestRecordNamesAUserWhoIsGone(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	member := insertUser(t, pool, "member@example.com")

	gone := uuid.NewV7()

	err := newRecorder(pool).Record(context.Background(), securitylog.Event{
		Kind: securitylog.SessionsEnded, ActorUserID: gone, TargetUserID: member,
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	events := storedEvents(t, pool)
	if len(events) != 1 || events[0].ActorUserID == nil || *events[0].ActorUserID != gone ||
		events[0].TargetUserID == nil {
		t.Errorf("stored %+v, want one event with its actor and its target", events)
	}
}

// An action and its event are stored together or not at all.
func TestRecordRunsInTheCallersTransaction(t *testing.T) {
	t.Parallel()

	errAbort := errors.New("the change failed")

	for name, test := range map[string]struct {
		result error
		stored int
	}{
		"commit":   {result: nil, stored: 1},
		"rollback": {result: errAbort, stored: 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			pool := testutil.MigratedPool(t)

			err := store.NewDB(pool).InTx(t.Context(), func(tx store.Tx) error {
				recorder := securitylog.NewRecorder(tx, clock.NewFakeClock(recordedAt()))
				if err := recorder.Record(t.Context(), securitylog.Event{Kind: securitylog.UserDisabled}); err != nil {
					t.Errorf("Record in a transaction: %v", err)
				}

				if outside := storedEvents(t, pool); len(outside) != 0 {
					t.Errorf("another connection sees %d events before the end, want 0", len(outside))
				}

				return test.result
			})
			if !errors.Is(err, test.result) {
				t.Fatalf("InTx: %v, want %v", err, test.result)
			}

			if events := storedEvents(t, pool); len(events) != test.stored {
				t.Errorf("%d events are stored, want %d", len(events), test.stored)
			}
		})
	}
}

func TestRecordRejectsUnknownKind(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	for _, kind := range []securitylog.Kind{"", "sign_in", "SIGN_IN_FAILED"} {
		err := newRecorder(pool).Record(context.Background(), securitylog.Event{Kind: kind})
		if !errors.Is(err, securitylog.ErrUnknownKind) {
			t.Errorf("Record(kind %q) error = %v, want ErrUnknownKind", kind, err)
		}
	}

	if events := storedEvents(t, pool); len(events) != 0 {
		t.Errorf("stored %d events for unknown kinds, want 0", len(events))
	}
}

// A user is named by ID. Only a link to, or a failed sign-in of, somebody without an account needs an address.
func TestRecordKeepsTargetEmailOnlyWherePeopleMayHaveNoAccount(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	recorder := newRecorder(pool)

	allowed := map[securitylog.Kind]bool{
		securitylog.SetupLinkIssued: true,
		securitylog.InviteIssued:    true,
		securitylog.InviteRevoked:   true,
		securitylog.InviteUsed:      true,
		securitylog.SignInFailed:    true,
	}

	for _, kind := range securitylog.Kinds() {
		err := recorder.Record(context.Background(), securitylog.Event{Kind: kind, TargetEmail: "x@example.com"})

		switch {
		case allowed[kind] && err != nil:
			t.Errorf("Record(%s with an email) = %v, want it stored", kind, err)
		case !allowed[kind] && !errors.Is(err, securitylog.ErrTargetEmailNotAllowed):
			t.Errorf("Record(%s with an email) = %v, want ErrTargetEmailNotAllowed", kind, err)
		}
	}
}

// The detail is readable by every administrator and outlives the account, so it must not name anybody by address.
func TestRecordRefusesAnAddressInTheDetail(t *testing.T) {
	t.Parallel()

	for name, detail := range map[string]map[string]string{
		"as a value":         {"source": "cli", "user": "member@example.com"},
		"as a key":           {"member@example.com": "cli"},
		"as a key and value": {"member@example.com": "member@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			pool := testutil.MigratedPool(t)

			event := securitylog.Event{Kind: securitylog.UserDeleted, Detail: detail}

			err := newRecorder(pool).Record(t.Context(), event)
			if !errors.Is(err, securitylog.ErrAddressInDetail) {
				t.Fatalf("Record = %v, want ErrAddressInDetail", err)
			}

			if strings.Contains(err.Error(), "member@example.com") {
				t.Errorf("the error %q repeats the address, which would put it in the logs", err)
			}

			if events := storedEvents(t, pool); len(events) != 0 {
				t.Errorf("stored %d events, want 0", len(events))
			}
		})
	}
}

// The kinds of the code and those the table accepts are the same list.
func TestKindsAreThoseOfTheSchema(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	var definition string

	err := pool.QueryRow(t.Context(),
		`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'security_events_kind_check'`).
		Scan(&definition)
	if err != nil {
		t.Fatalf("reading the constraint: %v", err)
	}

	matches := regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(definition, -1)
	accepted := make([]string, 0, len(matches))

	for _, match := range matches {
		accepted = append(accepted, match[1])
	}

	known := make([]string, 0, len(securitylog.Kinds()))
	for _, kind := range securitylog.Kinds() {
		known = append(known, string(kind))
	}

	for _, kind := range known {
		if !slices.Contains(accepted, kind) {
			t.Errorf("the schema does not accept the kind %q", kind)
		}
	}

	for _, kind := range accepted {
		if !slices.Contains(known, kind) {
			t.Errorf("the schema accepts %q, which is no kind of the code", kind)
		}
	}
}
