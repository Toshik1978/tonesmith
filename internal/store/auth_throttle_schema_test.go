package store_test

import (
	"context"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file pin the constraints of the sign-in throttle (00003_accounts.sql) with plain SQL, so they hold
// whatever the query layer does.

const (
	throttleBucketCheck   = "auth_throttle_bucket_check"
	throttleFailuresCheck = "auth_throttle_failures_check"
)

func TestAuthThrottleConstraints(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	insert := func(bucket string, failures int) error {
		_, err := pool.Exec(context.Background(),
			`INSERT INTO auth_throttle (bucket, failures, window_started_at) VALUES ($1, $2, $3)`,
			bucket, failures, schemaNow())

		return err //nolint:wrapcheck // compared by constraint
	}

	for _, bucket := range []string{"email:ada@example.com", "ip:198.51.100.9", "ip:2001:db8::/64", "browser:0"} {
		if err := insert(bucket, 1); err != nil {
			t.Errorf("inserting bucket %q: %v", bucket, err)
		}
	}

	requireViolation(t, insert("user:ada@example.com", 1), checkViolation, throttleBucketCheck)
	requireViolation(t, insert("email:grace@example.com", 0), checkViolation, throttleFailuresCheck)
	requireViolation(t, insert("email:ada@example.com", 1), uniqueViolation, "auth_throttle_pkey")
}
