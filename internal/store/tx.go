package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// Tx is a transaction. It is an alias of the driver's, so that a library that inserts in a transaction accepts it.
type Tx = pgx.Tx

// DB is the database the services work on: queries run on it directly, or in a transaction.
type DB struct {
	dbq.DBTX

	pool *pgxpool.Pool
}

// NewDB returns the database that works on pool. The caller keeps the pool and closes it.
func NewDB(pool *pgxpool.Pool) *DB {
	return &DB{DBTX: pool, pool: pool}
}

// maxAttempts is how often a transaction runs at most when others that run at the same time end it.
const maxAttempts = 3

// InTx runs fn in a transaction: it commits when fn returns nil and rolls back otherwise.
//
// fn may run more than once. PostgreSQL ends one of two transactions that wait for each other, and that one is rolled
// back and repeated. Such a deadlock cannot be ruled out by an order in which every transaction takes its locks: the
// deletion of a user locks the user first and then, by the foreign keys, whatever refers to the user, while others
// change such a row first and refer to the user afterwards. So fn must do nothing outside tx that it may not do twice,
// and must set whatever it hands out anew each time.
//
// It returns an [ErrUserGone] when fn stored a reference to a user who was deleted meanwhile.
func (d *DB) InTx(ctx context.Context, fn func(tx Tx) error) error {
	return d.run(ctx, pgx.TxOptions{}, fn)
}

// InSnapshot is InTx at the repeatable read isolation level: every read in fn sees the database as it was at fn's
// first statement, because PostgreSQL takes the snapshot there and not at BEGIN, so the reads agree with each
// other. The transaction can write. Like InTx it repeats fn when another transaction ended it, here also because that
// one changed a row that fn locks or writes after the snapshot was taken, and it returns an [ErrUserGone] as InTx does.
func (d *DB) InSnapshot(ctx context.Context, fn func(tx Tx) error) error {
	return d.run(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, fn)
}

// run runs fn in a transaction with options, again when a conflict with another transaction ended it, at most
// maxAttempts times.
func (d *DB) run(ctx context.Context, options pgx.TxOptions, fn func(tx Tx) error) error {
	var err error

	for range maxAttempts {
		if err = pgx.BeginTxFunc(ctx, d.pool, options, fn); !isConflict(err) {
			break
		}
	}

	return withUserGone(err)
}
