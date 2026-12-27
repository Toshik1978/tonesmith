package keyset_test

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/keyset"
)

func TestACursorGivesBackItsPosition(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 17, 9, 30, 15, 123456000, time.UTC)
	want := keyset.Position{At: at, ID: uuid.New()}

	got, err := keyset.Parse(want.Cursor())
	if err != nil || !got.At.Equal(want.At) || got.ID != want.ID {
		t.Errorf("Parse(Cursor()) = %+v, %v; want %+v", got, err, want)
	}

	if got.At.Location() != time.UTC {
		t.Errorf("the time of a parsed cursor is in %v, want UTC", got.At.Location())
	}
}

func TestATimeIsKeptToTheMicrosecond(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 1, 2, 3, 4, 5, 6789, time.UTC)

	got, err := keyset.Parse(keyset.Position{At: at, ID: uuid.New()}.Cursor())
	if want := at.Truncate(time.Microsecond); err != nil || !got.At.Equal(want) {
		t.Errorf("Parse = %v, %v; want %v", got.At, err, want)
	}
}

func TestACursorThatWasNotIssuedIsRefused(t *testing.T) {
	t.Parallel()

	encode := func(raw string) string { return base64.RawURLEncoding.EncodeToString([]byte(raw)) }
	cursors := map[string]string{
		"not base64":         "!!!",
		"empty parts":        encode("."),
		"no separator":       encode("12345"),
		"time not number":    encode("abc." + uuid.New().String()),
		"id not a UUID":      encode("12345.xyz"),
		"padded":             base64.URLEncoding.EncodeToString([]byte("1.x")),
		"before 2000":        encode("0." + uuid.New().String()),
		"after 9999":         encode("9223372036854775807." + uuid.New().String()),
		"far before the era": encode("-9223372036854775808." + uuid.New().String()),
	}

	for name, cursor := range cursors {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, err := keyset.Parse(cursor); !errors.Is(err, keyset.ErrInvalidCursor) {
				t.Errorf("Parse(%q) error = %v, want ErrInvalidCursor", cursor, err)
			}
		})
	}
}

// A cursor has one spelling: another that would decode to a position was not made here.
func TestAnotherSpellingOfAPositionIsRefused(t *testing.T) {
	t.Parallel()

	const id = "0198c5a1-7b2e-7c3a-9d4f-1a2b3c4d5e6f"

	encode := func(raw string) string { return base64.RawURLEncoding.EncodeToString([]byte(raw)) }
	micros := "1797499815123456"
	issued := encode(micros + "." + id)

	if _, err := keyset.Parse(issued); err != nil {
		t.Fatalf("Parse of the issued spelling = %v, want no error", err)
	}

	cursors := map[string]string{
		"signed time":        encode("+" + micros + "." + id),
		"leading zero":       encode("0" + micros + "." + id),
		"upper case ID":      encode(micros + "." + strings.ToUpper(id)),
		"ID without hyphens": encode(micros + "." + strings.ReplaceAll(id, "-", "")),
		"braced ID":          encode(micros + ".{" + id + "}"),
		"line break":         issued[:8] + "\n" + issued[8:],
	}

	for name, cursor := range cursors {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, err := keyset.Parse(cursor); !errors.Is(err, keyset.ErrInvalidCursor) {
				t.Errorf("Parse(%q) error = %v, want ErrInvalidCursor", cursor, err)
			}
		})
	}
}

func TestTheYearsOfTheDatabaseAreAccepted(t *testing.T) {
	t.Parallel()

	for _, at := range []time.Time{
		time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(9999, 12, 31, 23, 59, 59, 999999000, time.UTC),
	} {
		if _, err := keyset.Parse(keyset.Position{At: at, ID: uuid.New()}.Cursor()); err != nil {
			t.Errorf("Parse of a cursor at %v = %v, want no error", at, err)
		}
	}
}
