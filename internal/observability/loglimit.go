package observability

import (
	"sync"
	"time"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

// LogLimitInterval is how long a [LogLimiter] holds back the entries that repeat one it let through.
const LogLimitInterval = time.Minute

// LogLimiter keeps an entry that anybody can cause again and again from flooding the log: of the entries with the same
// key it lets one through per [LogLimitInterval]. The first one after a quiet interval always goes through at once, so
// a failure is in the log as soon as it happens. Each instance of the service has its own.
//
// The readiness entries and the warning about a missing trusted proxy need no limiter: they are written on a change
// and once. It is for failures that come and go without a change that the service could notice.
//
// Keys must not hold anything a client chooses: each takes memory until its interval has passed. It is safe for
// concurrent use.
type LogLimiter struct {
	clock clock.Clock

	mu sync.Mutex
	// quietUntil is when the next entry of each key may go through.
	quietUntil map[string]time.Time
}

// NewLogLimiter returns a limiter that has let nothing through yet and reads the time from clk.
func NewLogLimiter(clk clock.Clock) *LogLimiter {
	return &LogLimiter{clock: clk, quietUntil: make(map[string]time.Time)}
}

// Allow reports whether an entry with key may be logged now and, if so, holds back those that follow within the
// interval.
func (l *LogLimiter) Allow(key string) bool {
	now := l.clock.Now()

	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Before(l.quietUntil[key]) {
		return false
	}

	// Entries are let through rarely, which makes this the place to forget the keys that are quiet again.
	for other, until := range l.quietUntil {
		if !now.Before(until) {
			delete(l.quietUntil, other)
		}
	}

	l.quietUntil[key] = now.Add(LogLimitInterval)

	return true
}
