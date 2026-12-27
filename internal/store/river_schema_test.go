package store_test

import (
	"context"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// River's own tools judge the schema by this table: a step that is missing there would be run a second time.
func TestMigrateRecordsTheVendoredStepsOfTheJobQueue(t *testing.T) {
	t.Parallel()

	pool := openPool(t, testutil.MigratedDatabase(t), 2)

	var recorded string

	err := pool.QueryRow(context.Background(),
		`SELECT string_agg(line || ':' || version, ' ' ORDER BY line, version) FROM river_migration`).Scan(&recorded)
	if err != nil {
		t.Fatalf("reading river_migration: %v", err)
	}

	const want = "main:1 main:2 main:3 main:4 main:5 main:6 main:7 main:8"
	if recorded != want {
		t.Errorf("recorded steps = %q, want %q", recorded, want)
	}
}
