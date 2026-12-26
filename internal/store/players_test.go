package store_test

import (
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The tests of transactions and of error codes need tables of their own, not those of a feature: createPlayers makes
// them in the database of the test.
const (
	insertPlayerSQL = `INSERT INTO players (id, name) VALUES ($1, $2)`
	playersNameKey  = "players_name_key"
)

// createPlayers creates the tables players, whose names are unique, and guitars, each of a player.
func createPlayers(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()

	_, err := pool.Exec(t.Context(), `
		CREATE TABLE players (id uuid PRIMARY KEY, name text NOT NULL UNIQUE);
		CREATE TABLE guitars (player_id uuid NOT NULL REFERENCES players (id));`)
	if err != nil {
		t.Fatalf("creating the tables of the test: %v", err)
	}
}

// insertPlayer stores a player called name and returns its ID.
func insertPlayer(t *testing.T, pool *pgxpool.Pool, name string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	if _, err := pool.Exec(t.Context(), insertPlayerSQL, id, name); err != nil {
		t.Fatalf("inserting the player %q: %v", name, err)
	}

	return id
}

// countPlayers returns the number of players that the clause where, with args, selects.
func countPlayers(t *testing.T, pool *pgxpool.Pool, where string, args ...any) int {
	t.Helper()

	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM players "+where, args...).Scan(&n); err != nil {
		t.Fatalf("counting the players: %v", err)
	}

	return n
}
