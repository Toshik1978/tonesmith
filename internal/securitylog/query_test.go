package securitylog_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// insertEventAt stores a bare event of kind at the given time with the given ID, for tests that need exact keys.
func insertEventAt(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, at time.Time, kind string) {
	t.Helper()

	_, err := pool.Exec(context.Background(),
		`INSERT INTO security_events (id, occurred_at, kind) VALUES ($1, $2, $3)`, id, at, kind)
	if err != nil {
		t.Fatalf("inserting event %v: %v", id, err)
	}
}

// ids returns the IDs of entries, in order.
func ids(entries []securitylog.Entry) []uuid.UUID {
	out := make([]uuid.UUID, len(entries))
	for i, e := range entries {
		out[i] = e.ID
	}

	return out
}

func TestListReturnsNewestFirstWithoutACursorWhenItFits(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	older, newer := uuid.NewV7(), uuid.NewV7()
	insertEventAt(t, pool, older, recordedAt(), "signed_out")
	insertEventAt(t, pool, newer, recordedAt().Add(time.Minute), "sign_in_succeeded")

	page, err := securitylog.NewReader(pool).List(context.Background(), "", 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	if want := []uuid.UUID{newer, older}; !slices.Equal(ids(page.Events), want) {
		t.Errorf("events = %v, want %v (newest first)", ids(page.Events), want)
	}

	if page.NextCursor != "" {
		t.Errorf("next cursor = %q, want none: everything fits", page.NextCursor)
	}
}

func TestListPagesThroughEventsWithEqualTimestamps(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	// Seven events share one instant, so only the ID orders them; two more are older.
	want := make([]uuid.UUID, 0, 9)

	for range 7 {
		id := uuid.NewV7()
		insertEventAt(t, pool, id, recordedAt(), "signed_out")

		want = append(want, id)
	}

	slices.Reverse(want) // newest first: the larger ID first

	for i := range 2 {
		id := uuid.NewV7()
		insertEventAt(t, pool, id, recordedAt().Add(-time.Duration(i+1)*time.Hour), "signed_out")

		want = append(want, id)
	}

	reader := securitylog.NewReader(pool)

	var got []uuid.UUID

	cursor, pages := "", 0

	for {
		page, err := reader.List(context.Background(), cursor, 4)
		if err != nil {
			t.Fatalf("List(%q): %v", cursor, err)
		}

		got = append(got, ids(page.Events)...)
		pages++

		if page.NextCursor == "" {
			break
		}

		if len(page.Events) != 4 {
			t.Fatalf("page %d has %d events but a next cursor, want a full page", pages, len(page.Events))
		}

		cursor = page.NextCursor
	}

	if pages != 3 {
		t.Errorf("pages = %d, want 3 (4+4+1)", pages)
	}

	if !slices.Equal(got, want) {
		t.Errorf("paged events = %v, want %v: none missing, none repeated", got, want)
	}
}

func TestListResolvesActorAndTargetAndNullsDeletedUsers(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := context.Background()
	actor := insertUser(t, pool, "admin@example.com")
	target := insertUser(t, pool, "member@example.com")
	recorder := newRecorder(pool)

	for _, event := range []securitylog.Event{
		{Kind: securitylog.UserDisabled, ActorUserID: actor, TargetUserID: target, IP: netip.MustParseAddr("192.0.2.7")},
		{Kind: securitylog.InviteIssued, ActorUserID: actor, TargetEmail: "new@example.com"},
		{Kind: securitylog.SignInFailed, TargetEmail: "nobody@example.com"},
	} {
		if err := recorder.Record(ctx, event); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}

	reader := securitylog.NewReader(pool)

	list := func() map[securitylog.Kind]securitylog.Entry {
		page, err := reader.List(ctx, "", 50)
		if err != nil {
			t.Fatalf("List: %v", err)
		}

		byKind := map[securitylog.Kind]securitylog.Entry{}
		for _, e := range page.Events {
			byKind[e.Kind] = e
		}

		return byKind
	}

	before := list()
	requireParties(t, before[securitylog.UserDisabled], new("admin@example.com"), new("member@example.com"))
	requireParties(t, before[securitylog.InviteIssued], new("admin@example.com"), new("new@example.com"))
	requireParties(t, before[securitylog.SignInFailed], nil, new("nobody@example.com"))

	if ip := before[securitylog.UserDisabled].IP; ip == nil || ip.String() != "192.0.2.7" {
		t.Errorf("user_disabled address = %v, want 192.0.2.7", ip)
	}

	for _, id := range []uuid.UUID{actor, target} {
		if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id); err != nil {
			t.Fatalf("deleting user: %v", err)
		}
	}

	// Deleted users are no longer named; an email that never had an account stays.
	after := list()
	requireParties(t, after[securitylog.UserDisabled], nil, nil)
	requireParties(t, after[securitylog.InviteIssued], nil, new("new@example.com"))
	requireParties(t, after[securitylog.SignInFailed], nil, new("nobody@example.com"))
}

// requireParties checks the actor and target of an entry; nil means none.
func requireParties(t *testing.T, got securitylog.Entry, actor, target *string) {
	t.Helper()

	if !reflect.DeepEqual(got.Actor, actor) || !reflect.DeepEqual(got.Target, target) {
		t.Errorf("%s actor/target = %v/%v, want %v/%v", got.Kind, deref(got.Actor), deref(got.Target), deref(actor),
			deref(target))
	}
}

func deref(s *string) string {
	if s == nil {
		return "none"
	}

	return *s
}

func TestListReturnsDetailAndCorrelationID(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := context.Background()

	err := newRecorder(pool).Record(ctx, securitylog.Event{
		Kind: securitylog.InstanceSettingChanged, Detail: map[string]string{"key": "invite_ttl"},
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	page, err := securitylog.NewReader(pool).List(ctx, "", 1)
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("List = %+v, %v, want one event", page, err)
	}

	if got := page.Events[0].Detail; !reflect.DeepEqual(got, map[string]any{"key": "invite_ttl"}) {
		t.Errorf("detail = %v, want the setting key", got)
	}

	plain := insertedPlain(t, pool)
	if plain.Detail == nil || len(plain.Detail) != 0 {
		t.Errorf("detail of an event without one = %#v, want an empty object", plain.Detail)
	}
}

// insertedPlain stores an event without extras and returns it as listed.
func insertedPlain(t *testing.T, pool *pgxpool.Pool) securitylog.Entry {
	t.Helper()

	id := uuid.NewV7()
	insertEventAt(t, pool, id, recordedAt().Add(24*time.Hour), "signed_out")

	page, err := securitylog.NewReader(pool).List(context.Background(), "", 1)
	if err != nil || len(page.Events) != 1 || page.Events[0].ID != id {
		t.Fatalf("List = %+v, %v, want the new event", page, err)
	}

	return page.Events[0]
}

func TestListRefusesAMalformedCursor(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	reader := securitylog.NewReader(pool)

	cursors := map[string]string{
		"not base64":      "!!!",
		"empty parts":     base64.RawURLEncoding.EncodeToString([]byte(".")),
		"no separator":    base64.RawURLEncoding.EncodeToString([]byte("12345")),
		"time not number": base64.RawURLEncoding.EncodeToString([]byte("abc." + uuid.New().String())),
		"id not a UUID":   base64.RawURLEncoding.EncodeToString([]byte("12345.xyz")),
		"padded":          base64.URLEncoding.EncodeToString([]byte("1.x")),
	}

	for name, cursor := range cursors {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := reader.List(context.Background(), cursor, 10)
			if !errors.Is(err, securitylog.ErrInvalidCursor) {
				t.Errorf("List(%q) error = %v, want ErrInvalidCursor", cursor, err)
			}
		})
	}
}

func TestListRefusesACursorWithATimeOutsideTheDatabaseRange(t *testing.T) {
	t.Parallel()

	reader := securitylog.NewReader(testutil.MigratedPool(t))
	cursor := base64.RawURLEncoding.EncodeToString([]byte("9223372036854775807." + uuid.New().String()))

	if _, err := reader.List(context.Background(), cursor, 10); !errors.Is(err, securitylog.ErrInvalidCursor) {
		t.Errorf("List error = %v, want ErrInvalidCursor", err)
	}
}
