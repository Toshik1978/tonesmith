package store_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestTransactionsCommitOrRollBack(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	createPlayers(t, pool)

	db := store.NewDB(pool)
	refused := errors.New("refused")

	runners := map[string]func(context.Context, func(store.Tx) error) error{
		"InTx": db.InTx, "InSnapshot": db.InSnapshot,
	}

	for name, run := range runners {
		for _, want := range []error{nil, refused} {
			id := uuid.NewV7()

			err := run(t.Context(), func(tx store.Tx) error {
				_, err := tx.Exec(t.Context(), insertPlayerSQL, id, name+id.String())
				if err != nil {
					return fmt.Errorf("inserting the player: %w", err)
				}

				return want
			})

			stored := countPlayers(t, pool, "WHERE id = $1", id) == 1
			if !errors.Is(err, want) || stored != (want == nil) {
				t.Errorf("%s returning %v: error %v, then stored = %t", name, want, err, stored)
			}
		}
	}
}

func TestSnapshotReadsAgree(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	createPlayers(t, pool)

	db := store.NewDB(pool)

	runners := map[string]struct {
		run  func(context.Context, func(store.Tx) error) error
		want int
	}{
		"InSnapshot": {db.InSnapshot, 0},
		"InTx":       {db.InTx, 1},
	}

	for name, runner := range runners {
		counts := func(tx store.Tx) (int, error) {
			var n int

			if err := tx.QueryRow(t.Context(), `SELECT count(*) FROM players`).Scan(&n); err != nil {
				return 0, fmt.Errorf("counting the players: %w", err)
			}

			return n, nil
		}

		var first, second int

		err := runner.run(t.Context(), func(tx store.Tx) error {
			var err error

			if first, err = counts(tx); err != nil {
				return err
			}

			insertPlayer(t, pool, name)

			second, err = counts(tx)

			return err
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		// The players of earlier runners stay, so the count of the second run starts one higher.
		if second-first != runner.want {
			t.Errorf("%s: counted %d, then %d after a commit on the pool; want a difference of %d",
				name, first, second, runner.want)
		}
	}
}

// A crossing is one of two transactions that rename the same two players in opposite orders.
type crossing struct {
	order  [2]uuid.UUID
	locked chan struct{} // closed when the first run has locked its first player
	ended  chan struct{} // closed when InTx has returned
	other  *crossing
	runs   int
	err    error
}

// waitFor waits until one of the channels is closed or ctx ends; a nil channel is never closed.
func waitFor(ctx context.Context, what string, either, or <-chan struct{}) error {
	select {
	case <-either:
		return nil
	case <-or:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for %s: %w", what, ctx.Err())
	}
}

// rename runs the transaction. Its first run waits after the first player until the other transaction holds its first
// player as well, or has ended without holding it. A repeated run waits first until the other transaction has ended.
func (c *crossing) rename(ctx context.Context, db *store.DB) {
	defer close(c.ended)

	c.err = db.InTx(ctx, func(tx store.Tx) error {
		c.runs++

		if c.runs > 1 {
			if err := waitFor(ctx, "the other transaction to end", c.other.ended, nil); err != nil {
				return err
			}
		}

		for n, id := range c.order {
			_, err := tx.Exec(ctx, "UPDATE players SET name = name || '!' WHERE id = $1", id)
			if err != nil {
				return fmt.Errorf("renaming the player: %w", err)
			}

			if n == 0 && c.runs == 1 {
				close(c.locked)

				if err := waitFor(ctx, "the other transaction to lock", c.other.locked, c.other.ended); err != nil {
					return err
				}
			}
		}

		return nil
	})
}

// Two transactions that change the same two players in opposite orders wait for each other: PostgreSQL ends one of
// them,
// and that one is repeated.
//
// The repeated run takes its locks only after the other transaction has ended. Otherwise it could lock its first player
// before the other one, which waits for that player, woke up, and the two would wait for each other a second time and
// use up runs: InTx promises a repetition, not how many of them it takes. Every wait ends with the context of the
// test, so that a transaction that is not repeated or ends early fails the test and does not hang it.
func TestATransactionThatADeadlockEndedIsRepeated(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	createPlayers(t, pool)

	ada := insertPlayer(t, pool, "Ada")
	grace := insertPlayer(t, pool, "Grace")

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	newCrossing := func(order [2]uuid.UUID) *crossing {
		return &crossing{order: order, locked: make(chan struct{}), ended: make(chan struct{})}
	}
	first, second := newCrossing([2]uuid.UUID{ada, grace}), newCrossing([2]uuid.UUID{grace, ada})
	first.other, second.other = second, first

	var finished sync.WaitGroup

	for _, c := range []*crossing{first, second} {
		finished.Go(func() { c.rename(ctx, store.NewDB(pool)) })
	}

	finished.Wait()

	// One of the two was ended by the deadlock and ran twice; the other ran once.
	if first.err != nil || second.err != nil || first.runs+second.runs != 3 {
		t.Errorf("errors [%v %v] after %d and %d runs, want none, and three runs in all",
			first.err, second.err, first.runs, second.runs)
	}

	if n := countPlayers(t, pool, "WHERE name LIKE '%!!'"); n != 2 {
		t.Errorf("%d players were renamed by both transactions, want 2", n)
	}
}

// A snapshot cannot lock or change a row that was changed after it was taken; a new one can.
func TestASnapshotThatAnotherTransactionOvertookIsRepeated(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	createPlayers(t, pool)

	id := insertPlayer(t, pool, "Ada")
	rename := "UPDATE players SET name = name || '!' WHERE id = $1"
	runs := 0

	err := store.NewDB(pool).InSnapshot(t.Context(), func(tx store.Tx) error {
		runs++

		var name string
		if err := tx.QueryRow(t.Context(), "SELECT name FROM players WHERE id = $1", id).Scan(&name); err != nil {
			return fmt.Errorf("reading the player: %w", err)
		}

		if runs == 1 {
			if _, err := pool.Exec(t.Context(), rename, id); err != nil {
				return fmt.Errorf("renaming the player meanwhile: %w", err)
			}
		}

		if _, err := tx.Exec(t.Context(), rename, id); err != nil {
			return fmt.Errorf("renaming the player: %w", err)
		}

		return nil
	})
	if err != nil || runs != 2 {
		t.Errorf("error %v after %d runs, want none after 2", err, runs)
	}
}

func TestATransactionIsRepeatedForAConflictOnlyAndNotForever(t *testing.T) {
	t.Parallel()

	db := store.NewDB(testutil.MigratedPool(t))

	tests := map[string]struct {
		err  error
		want int
	}{
		"a deadlock each time":              {&pgconn.PgError{Code: "40P01"}, 3},
		"a serialization failure each time": {&pgconn.PgError{Code: "40001"}, 3},
		"another database error":            {&pgconn.PgError{Code: "23505"}, 1},
		"another error":                     {errors.New("refused"), 1},
	}

	for name, tc := range tests {
		runs := 0

		err := db.InTx(t.Context(), func(store.Tx) error {
			runs++

			return fmt.Errorf("working: %w", tc.err)
		})
		if !errors.Is(err, tc.err) || runs != tc.want {
			t.Errorf("%s: %v after %d runs, want the error after %d", name, err, runs, tc.want)
		}
	}
}

// Every run is overtaken by a real change, so the conflict never goes away: after the last attempt it is reported.
func TestARealConflictThatStaysIsReportedAfterTheLastAttempt(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	createPlayers(t, pool)

	id := insertPlayer(t, pool, "Ada")
	rename := "UPDATE players SET name = name || '!' WHERE id = $1"
	runs := 0

	err := store.NewDB(pool).InSnapshot(t.Context(), func(tx store.Tx) error {
		runs++

		var name string
		if err := tx.QueryRow(t.Context(), "SELECT name FROM players WHERE id = $1", id).Scan(&name); err != nil {
			return fmt.Errorf("reading the player: %w", err)
		}

		if _, err := pool.Exec(t.Context(), rename, id); err != nil {
			return fmt.Errorf("renaming the player meanwhile: %w", err)
		}

		if _, err := tx.Exec(t.Context(), rename, id); err != nil {
			return fmt.Errorf("renaming the player: %w", err)
		}

		return nil
	})

	if got := store.SQLState(err); got != "40001" || runs != 3 {
		t.Errorf("error %v after %d runs, want a serialization failure after 3", err, runs)
	}
}

// What a transaction stores of a user who was deleted meanwhile is refused, and the error says why.
func TestStoringSomethingOfADeletedUserSaysThatTheUserIsGone(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	db := store.NewDB(pool)

	runners := map[string]func(context.Context, func(store.Tx) error) error{
		"InTx": db.InTx, "InSnapshot": db.InSnapshot,
	}

	for name, run := range runners {
		user := newUser(t, pool)
		if _, err := pool.Exec(t.Context(), "DELETE FROM users WHERE id = $1", user); err != nil {
			t.Fatalf("deleting the user: %v", err)
		}

		err := run(t.Context(), func(tx store.Tx) error {
			_, err := tx.Exec(t.Context(),
				`INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, 'hash', $2)`,
				user, schemaNow())
			if err != nil {
				return fmt.Errorf("storing the password: %w", err)
			}

			return nil
		})

		// The violation stays readable beneath the new error.
		if !errors.Is(err, store.ErrUserGone) ||
			!store.IsForeignKeyViolation(err, "password_credentials_user_id_fkey") {
			t.Errorf("%s: %v, want that the user is gone, and the violation", name, err)
		}
	}
}

// Every foreign key that refers to a user says that the user is gone; no other one does. The names are read from the
// schema, so a reference that a later migration adds cannot be forgotten.
func TestAReferenceToAUserWhoIsGoneIsReportedAsSuch(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	db := store.NewDB(pool)

	rows, err := pool.Query(t.Context(), `SELECT conname, confrelid = 'users'::regclass FROM pg_constraint
		WHERE contype = 'f' ORDER BY conname`)
	if err != nil {
		t.Fatalf("reading the foreign keys: %v", err)
	}

	refersToUser := map[string]bool{}

	var (
		name   string
		toUser bool
	)

	_, err = pgx.ForEachRow(rows, []any{&name, &toUser}, func() error {
		refersToUser[name] = toUser

		return nil
	})
	if err != nil || len(refersToUser) == 0 {
		t.Fatalf("reading the foreign keys: %d found, %v", len(refersToUser), err)
	}

	for constraint, want := range refersToUser {
		err := db.InTx(t.Context(), func(store.Tx) error {
			return &pgconn.PgError{Code: "23503", ConstraintName: constraint}
		})
		if got := errors.Is(err, store.ErrUserGone); got != want {
			t.Errorf("%s: user gone = %t, want %t", constraint, got, want)
		}
	}
}
