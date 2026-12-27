package jobs

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/observability"
)

// metadataKey is the key in a job's metadata that holds its correlation ID.
const metadataKey = "correlation_id"

// correlation carries correlation IDs across the queue. Before a job is inserted it stores the ID found in the
// enqueuing context in the job's metadata, and before the job runs it restores that ID into the worker's context.
// Jobs enqueued without an ID, such as periodic jobs, get a new one, so every job has its own correlation ID.
type correlation struct {
	river.HookDefaults
	river.MiddlewareDefaults

	random clock.Random
}

func newCorrelation(random clock.Random) *correlation {
	return &correlation{random: random}
}

// IsPlugin lets one value act as both a hook and a middleware.
func (*correlation) IsPlugin() bool { return true }

// InsertBegin stores the correlation ID in params.Metadata, keeping every other key the caller set.
func (c *correlation) InsertBegin(ctx context.Context, params *rivertype.JobInsertParams) error {
	metadata := map[string]json.RawMessage{}

	if len(params.Metadata) > 0 {
		if err := json.Unmarshal(params.Metadata, &metadata); err != nil {
			return fmt.Errorf("reading the metadata of a %s job: %w", params.Kind, err)
		}
	}

	id := observability.CorrelationID(ctx)

	if id == "" {
		if _, ok := metadata[metadataKey]; ok {
			// Metadata the caller set by hand stays as it is.
			return nil
		}

		id = observability.NewCorrelationID(c.random)
	}

	encoded, err := json.Marshal(id)
	if err != nil {
		return fmt.Errorf("encoding the correlation ID: %w", err)
	}

	metadata[metadataKey] = encoded

	if params.Metadata, err = json.Marshal(metadata); err != nil {
		return fmt.Errorf("encoding the metadata of a %s job: %w", params.Kind, err)
	}

	return nil
}

// Work restores the job's correlation ID into the context the worker runs with. A job that has none, because it
// was inserted by something other than this client, gets a new one.
func (c *correlation) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	id := storedCorrelationID(job)
	if id == "" {
		id = observability.NewCorrelationID(c.random)
	}

	return doInner(observability.WithCorrelationID(ctx, id))
}

// storedCorrelationID returns the correlation ID in the job's metadata, or an empty string when there is none. A
// metadata value that cannot be read counts as missing: the job still runs, correlated by a new ID.
func storedCorrelationID(job *rivertype.JobRow) string {
	var metadata struct {
		CorrelationID string `json:"correlation_id"`
	}

	_ = json.Unmarshal(job.Metadata, &metadata)

	return metadata.CorrelationID
}
