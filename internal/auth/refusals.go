package auth

import (
	"context"
	"fmt"
	"time"

	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// recordOnce runs record, which writes the security event of a refusal in the transaction it is given, only when any of
// periods is new, that is, has no refusal recorded yet. It is for refusals that anybody can repeat without being
// counted: the events must not grow with the attempts. periods maps each subject the refusal is recorded for to the end
// of its period; a subject becomes a key in the database. Any other end than the marked one makes a period new: a block
// may end earlier than the one recorded last, when a successful sign-in cleared that one. The marks are made in the
// transaction that record writes in: all instances share them, and an event that could not be written leaves none, so
// that the next refusal writes it.
func recordOnce(
	ctx context.Context,
	db *store.DB,
	periods map[string]time.Time,
	record func(tx store.Tx) error,
) error {
	var marks dbq.MarkRefusalsRecordedParams

	for subject, end := range periods {
		marks.Subjects = append(marks.Subjects, subject)
		marks.PeriodEnds = append(marks.PeriodEnds, end)
	}

	err := db.InTx(ctx, func(tx store.Tx) error {
		marked, txErr := dbq.New(tx).MarkRefusalsRecorded(ctx, marks)
		if txErr != nil {
			return fmt.Errorf("marking the refusal as recorded: %w", txErr)
		}

		if marked == 0 {
			return nil
		}

		return record(tx)
	})
	if err != nil {
		return fmt.Errorf("recording the refusal: %w", err)
	}

	return nil
}
