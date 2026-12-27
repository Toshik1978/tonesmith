package auth

import (
	"context"
	"fmt"
	"net/netip"
	"time"

	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// unknownSource stands for the source of every attempt without a client address.
const unknownSource = "unknown"

// refusalPeriods are the periods that the refusal of an attempt is recorded once for.
type refusalPeriods struct {
	// ends are the subjects the refusal is recorded for, each with the end of its period.
	ends map[string]time.Time
	// onlyLater says that a period is new only when it ends later than the one recorded last, which the periods that
	// each instance reckons from its own clock need. Otherwise any other end makes it new: a block may end earlier than
	// the one recorded last, when a successful sign-in cleared that one.
	onlyLater bool
}

// RecordRefusalOnce runs record, which writes the security event of a refusal in the transaction it is given, unless a
// refusal of the same subject from the same source as ip, which [SourceNetwork] names, is recorded already for the
// quarter of an hour that now is in; the refusals without a client address share one source. It is for the refusals
// that anybody can repeat and that the throttle does not bound: the events must not grow with the attempts. Subject
// becomes part of a key in the database, so it must not hold anything the client chose. The error is the one that kept
// the refusal from being recorded; the next one is recorded then. The writing does not end with ctx, as [Settling]
// says, so record writes with the context it is given.
func RecordRefusalOnce(
	ctx context.Context,
	db *store.DB,
	now time.Time,
	subject string,
	ip netip.Addr,
	record func(ctx context.Context, tx store.Tx) error,
) error {
	ctx, cancel := Settling(ctx)
	defer cancel()

	source, known := SourceNetwork(ip)
	if !known {
		source = unknownSource
	}

	periodEnd := now.UTC().Truncate(ThrottleWindow).Add(ThrottleWindow)

	return recordOnce(ctx, db, refusalPeriods{
		ends: map[string]time.Time{subject + ":" + source: periodEnd}, onlyLater: true,
	}, func(tx store.Tx) error { return record(ctx, tx) })
}

// recordOnce runs record only when any of periods is new, that is, has no refusal recorded yet. The periods are marked
// in the database, in the transaction that record writes the event in: all instances share the marks, and an event that
// could not be written leaves none, so that the next refusal writes it.
func recordOnce(ctx context.Context, db *store.DB, periods refusalPeriods, record func(tx store.Tx) error) error {
	marks := dbq.MarkRefusalsRecordedParams{OnlyLater: periods.onlyLater}

	for subject, end := range periods.ends {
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
