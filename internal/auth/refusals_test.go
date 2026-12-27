package auth_test

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// A refusal that anybody can repeat is recorded once per subject, source and quarter of an hour (001/FR-043).
func TestRecordRefusalOnce(t *testing.T) {
	t.Parallel()

	db := store.NewDB(testutil.MigratedPool(t))
	start := time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)

	for _, step := range []struct {
		name    string
		after   time.Duration
		subject string
		ip      string
		want    bool
	}{
		{"the first", 0, "one", "2001:db8:1:2::1", true},
		{"the same network", 14 * time.Minute, "one", "2001:db8:1:2:ffff::9", false},
		{"another network", 0, "one", "2001:db8:1:3::1", true},
		{"another subject", 0, "two", "2001:db8:1:2::1", true},
		{"an unknown address", 0, "one", "", true},
		{"another unknown address", 0, "one", "", false},
		{"the next quarter", 15 * time.Minute, "one", "2001:db8:1:2::1", true},
		// An instance whose clock is behind does not open the period that is over again.
		{"a clock behind", 14 * time.Minute, "one", "2001:db8:1:2::1", false},
		{"the next quarter again", 16 * time.Minute, "one", "2001:db8:1:2::1", false},
	} {
		var ip netip.Addr
		if step.ip != "" {
			ip = netip.MustParseAddr(step.ip)
		}

		recorded := false

		err := auth.RecordRefusalOnce(context.Background(), db, start.Add(step.after), step.subject, ip,
			func(context.Context, store.Tx) error {
				recorded = true

				return nil
			})
		if err != nil {
			t.Fatalf("%s: RecordRefusalOnce: %v", step.name, err)
		}

		if recorded != step.want {
			t.Errorf("%s: recorded = %v, want %v", step.name, recorded, step.want)
		}
	}
}

// Whoever is refused cannot keep the refusal off the record by hanging up.
func TestRecordRefusalOnceGoesOnWhenTheRequestIsGone(t *testing.T) {
	t.Parallel()

	db := store.NewDB(testutil.MigratedPool(t))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	recorded := false

	err := auth.RecordRefusalOnce(ctx, db, time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC), "one",
		netip.MustParseAddr("192.0.2.7"), func(ctx context.Context, _ store.Tx) error {
			recorded = true

			return ctx.Err() // what record writes with must not have ended either
		})
	if err != nil || !recorded {
		t.Errorf("RecordRefusalOnce = %v, recorded = %v, want the refusal recorded", err, recorded)
	}
}
