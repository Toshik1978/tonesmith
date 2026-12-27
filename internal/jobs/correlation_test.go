package jobs

import (
	"testing"

	"github.com/riverqueue/river/rivertype"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

// River finds the methods of a hook and of a middleware by a type assertion at run time, so a River release that
// changed a signature would still compile, and jobs would silently lose their correlation IDs. This test asserts
// the two interfaces at run time, where River does.
func TestCorrelationIsRiversHookAndMiddleware(t *testing.T) {
	t.Parallel()

	var c any = newCorrelation(clock.NewFakeRandom())

	if _, ok := c.(rivertype.HookInsertBegin); !ok {
		t.Errorf("%T is not a rivertype.HookInsertBegin: River would not call it before a job is inserted", c)
	}

	if _, ok := c.(rivertype.WorkerMiddleware); !ok {
		t.Errorf("%T is not a rivertype.WorkerMiddleware: River would not call it around a job's work", c)
	}
}
