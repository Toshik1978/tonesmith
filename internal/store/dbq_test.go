package store_test

import (
	"context"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// TestGeneratedQueriesRunAgainstMigratedDatabase proves that the sqlc output works end to end: the generated
// Ping query, reached through the Querier interface, runs on a pool over a migrated database.
func TestGeneratedQueriesRunAgainstMigratedDatabase(t *testing.T) {
	t.Parallel()

	var queries dbq.Querier = dbq.New(testutil.MigratedPool(t))

	ok, err := queries.Ping(context.Background())
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}

	if ok != 1 {
		t.Errorf("Ping = %d, want 1", ok)
	}
}
