package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// ReadLibrariesKind is the kind of the periodic job that enqueues a reading of each library.
	ReadLibrariesKind = "read_libraries"

	// ReadLibraryKind is the kind of the job that reads one library.
	ReadLibraryKind = "read_library"

	// ReadLibrariesInterval is how often every library is read, and once when the client starts.
	ReadLibrariesInterval = time.Hour

	// readLibraryTimeout is how long a reading may take: enough for the first one of a big folder on a slow network
	// disk. River takes a job for abandoned after an hour, so it must stay below that.
	readLibraryTimeout = 30 * time.Minute

	// readAttempts bounds the retries of a failing job. The schedule is the lasting retry.
	readAttempts = 3
)

// ReadLibrariesArgs are the arguments of the job that enqueues the readings: none.
type ReadLibrariesArgs struct{}

// Kind returns [ReadLibrariesKind].
func (ReadLibrariesArgs) Kind() string { return ReadLibrariesKind }

// InsertOpts keeps the job from being enqueued while another is unfinished.
func (ReadLibrariesArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: readAttempts, UniqueOpts: river.UniqueOpts{ByState: unfinishedStates()}}
}

// ReadLibraryArgs are the arguments of the job that reads one library.
type ReadLibraryArgs struct {
	// LibraryID is the library to read.
	LibraryID uuid.UUID `json:"library_id" river:"unique"`
}

// Kind returns [ReadLibraryKind].
func (ReadLibraryArgs) Kind() string { return ReadLibraryKind }

// InsertOpts keeps the job from being enqueued while another for the same library is unfinished, whoever enqueues it.
func (ReadLibraryArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: readAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: unfinishedStates()},
	}
}

// ReadLibrariesWorker enqueues a reading of each library.
type ReadLibrariesWorker struct {
	river.WorkerDefaults[ReadLibrariesArgs]

	db *store.DB
}

// Work enqueues the readings with the client that runs it.
func (w *ReadLibrariesWorker) Work(ctx context.Context, _ *river.Job[ReadLibrariesArgs]) error {
	ids, err := dbq.New(w.db).ListLibraryIDsForReading(ctx)
	if err != nil {
		return fmt.Errorf("listing the libraries to read: %w", err)
	}

	client := river.ClientFromContext[pgx.Tx](ctx)

	for _, id := range ids {
		if _, err = client.Insert(ctx, ReadLibraryArgs{LibraryID: id}, nil); err != nil {
			return fmt.Errorf("enqueuing the reading of library %s: %w", id, err)
		}
	}

	return nil
}

// ReadLibraryWorker reads one library.
type ReadLibraryWorker struct {
	river.WorkerDefaults[ReadLibraryArgs]

	readings *library.Readings
}

// Timeout is how long one reading may take.
func (*ReadLibraryWorker) Timeout(*river.Job[ReadLibraryArgs]) time.Duration {
	return readLibraryTimeout
}

// Work reads the library. An error of it holds no name of a file.
func (w *ReadLibraryWorker) Work(ctx context.Context, job *river.Job[ReadLibraryArgs]) error {
	return w.readings.Read(ctx, job.Args.LibraryID) //nolint:wrapcheck // The error says which library was read.
}

// EnqueueReading enqueues a reading of the library id in tx, unless one waits or runs already.
func (c *Client) EnqueueReading(ctx context.Context, tx store.Tx, id uuid.UUID) error {
	if _, err := c.river.InsertTx(ctx, tx, ReadLibraryArgs{LibraryID: id}, nil); err != nil {
		return fmt.Errorf("enqueuing the reading of library %s: %w", id, err)
	}

	return nil
}

// RegisterLibraries adds to r the worker that reads a library with readings, and the periodic job that enqueues a
// reading of each library in db, hourly and when the client starts.
func RegisterLibraries(r *Registry, db *store.DB, readings *library.Readings) error {
	err := errors.Join(
		AddWorker(r, &ReadLibrariesWorker{db: db}),
		AddWorker(r, &ReadLibraryWorker{readings: readings}),
	)
	if err != nil {
		return fmt.Errorf("registering the readings of libraries: %w", err)
	}

	r.AddPeriodic(river.NewPeriodicJob(
		river.PeriodicInterval(ReadLibrariesInterval),
		func() (river.JobArgs, *river.InsertOpts) { return ReadLibrariesArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	))

	return nil
}
