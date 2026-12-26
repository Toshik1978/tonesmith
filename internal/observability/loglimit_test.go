package observability_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/observability"
)

func TestLogLimiterLetsOneEntryPerKeyAndIntervalThrough(t *testing.T) {
	t.Parallel()

	clk := clock.NewFakeClock(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	limiter := observability.NewLogLimiter(clk)

	steps := []struct {
		after time.Duration
		key   string
		want  bool
	}{
		{0, "corp", true},
		{0, "corp", false},
		{0, "other", true},
		{observability.LogLimitInterval - time.Second, "corp", false},
		// The interval is counted from the entry that went through, so one that keeps coming is still logged.
		{time.Second, "corp", true},
		{time.Second, "corp", false},
		{time.Hour, "corp", true},
	}

	for i, step := range steps {
		clk.Advance(step.after)

		if got := limiter.Allow(step.key); got != step.want {
			t.Errorf("step %d: Allow(%q) = %t, want %t", i, step.key, got, step.want)
		}
	}
}

func TestLogLimiterLetsOneOfConcurrentEntriesThrough(t *testing.T) {
	t.Parallel()

	limiter := observability.NewLogLimiter(clock.NewFakeClock(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)))

	var (
		wg      sync.WaitGroup
		allowed atomic.Int32
	)

	for range 32 {
		wg.Go(func() {
			if limiter.Allow("corp") {
				allowed.Add(1)
			}
		})
	}

	wg.Wait()

	if got := allowed.Load(); got != 1 {
		t.Errorf("%d of 32 concurrent entries went through, want 1", got)
	}
}
