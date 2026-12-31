package store_test

import (
	"errors"
	"fmt"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestIsUniqueViolation(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	createPlayers(t, pool)
	insertPlayer(t, pool, "Ada")

	_, err := pool.Exec(t.Context(), insertPlayerSQL, uuid.NewV7(), "Ada")

	tests := map[string]struct {
		err        error
		constraint string
		want       bool
	}{
		"the constraint":     {err, playersNameKey, true},
		"wrapped":            {fmt.Errorf("storing the player: %w", err), playersNameKey, true},
		"another constraint": {err, "players_pkey", false},
		"another error":      {errors.New(playersNameKey), playersNameKey, false},
		"no error":           {nil, playersNameKey, false},
	}

	for name, tc := range tests {
		if got := store.IsUniqueViolation(tc.err, tc.constraint); got != tc.want {
			t.Errorf("%s: %t, want %t", name, got, tc.want)
		}
	}
}

func TestIsForeignKeyViolation(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	createPlayers(t, pool)

	_, err := pool.Exec(t.Context(), `INSERT INTO guitars (player_id) VALUES ($1)`, uuid.NewV7())

	tests := map[string]struct {
		err        error
		constraint string
		want       bool
	}{
		"the constraint":     {err, "guitars_player_id_fkey", true},
		"wrapped":            {fmt.Errorf("storing the guitar: %w", err), "guitars_player_id_fkey", true},
		"another constraint": {err, "amps_player_id_fkey", false},
		"another error":      {errors.New("guitars_player_id_fkey"), "guitars_player_id_fkey", false},
		"no error":           {nil, "guitars_player_id_fkey", false},
	}

	for name, tc := range tests {
		if got := store.IsForeignKeyViolation(tc.err, tc.constraint); got != tc.want {
			t.Errorf("%s: %t, want %t", name, got, tc.want)
		}
	}
}

func TestIsCheckViolation(t *testing.T) {
	t.Parallel()

	_, err := testutil.MigratedPool(t).Exec(t.Context(),
		`INSERT INTO libraries (id, created_at, name, kind, path, state, accepts_files)
		VALUES (gen_random_uuid(), now(), 'Guitar', 'folder', '/music', 'new', true)`)

	tests := map[string]struct {
		err        error
		constraint string
		want       bool
	}{
		"the constraint":     {fmt.Errorf("storing: %w", err), "libraries_accepts_files_check", true},
		"another constraint": {err, "libraries_kind_check", false},
		"another error":      {errors.New("libraries_accepts_files_check"), "libraries_accepts_files_check", false},
	}

	for name, tc := range tests {
		if got := store.IsCheckViolation(tc.err, tc.constraint); got != tc.want {
			t.Errorf("%s: %t, want %t (%v)", name, got, tc.want, tc.err)
		}
	}
}

func TestIsSchemaMissing(t *testing.T) {
	t.Parallel()

	pool := openPool(t, testutil.ScratchDatabase(t), 1)

	_, missingTable := pool.Exec(t.Context(), "SELECT 1 FROM users")
	_, unknownColumn := pool.Exec(t.Context(), "SELECT nothing")

	tests := map[string]struct {
		err  error
		want bool
	}{
		"a missing table":         {missingTable, true},
		"a wrapped missing table": {fmt.Errorf("reading the users: %w", missingTable), true},
		"an unknown column":       {unknownColumn, false},
		"another error":           {errors.New("relation \"users\" does not exist"), false},
		"no error":                {nil, false},
	}

	for name, tc := range tests {
		if got := store.IsSchemaMissing(tc.err); got != tc.want {
			t.Errorf("%s: %t, want %t", name, got, tc.want)
		}
	}
}
