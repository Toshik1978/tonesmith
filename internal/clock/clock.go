// Package clock provides the time and randomness sources that the rest of ToneSmith receives by injection.
//
// Code that needs the current time or random bytes (session and link expiry, throttling windows, tokens, salts,
// background jobs) takes a [Clock] or [Random] instead of calling time.Now or crypto/rand directly, so tests can
// control both. The real implementations are used in production; the fakes are deterministic and safe for
// concurrent use.
package clock

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"time"
)

// TokenBytes is the amount of randomness in a token produced by [NewToken].
const TokenBytes = 32

// ErrNegativeLength is returned when a negative number of random bytes is requested.
var ErrNegativeLength = errors.New("clock: negative random length")

// Clock reports the current time.
//
//nolint:iface // Other packages take a Clock and this package only supplies implementations, so nothing here uses it.
type Clock interface {
	// Now returns the current time. Implementations return it in UTC.
	Now() time.Time
}

// Random produces random bytes.
type Random interface {
	// Bytes returns n random bytes, or ErrNegativeLength when n is negative.
	Bytes(n int) ([]byte, error)
}

// RealClock is the production [Clock]: the system time in UTC.
type RealClock struct{}

// Now returns the current system time in UTC.
func (RealClock) Now() time.Time {
	return time.Now().UTC()
}

// FakeClock is a [Clock] for tests. It stays at the time it was given until [FakeClock.Set] or
// [FakeClock.Advance] moves it, and is safe for concurrent use.
type FakeClock struct {
	mu  sync.Mutex
	now time.Time
}

// NewFakeClock returns a FakeClock that reads start until moved.
func NewFakeClock(start time.Time) *FakeClock {
	return &FakeClock{now: start}
}

// Now returns the fake time.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

// Set moves the fake time to t.
func (c *FakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = t
}

// Advance moves the fake time forward by d.
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}

// RealRandom is the production [Random]: cryptographically secure bytes from crypto/rand.
type RealRandom struct{}

// Bytes returns n bytes from the operating system's secure random source.
func (RealRandom) Bytes(n int) ([]byte, error) {
	if n < 0 {
		return nil, ErrNegativeLength
	}

	b := make([]byte, n)
	// Since Go 1.24 rand.Read never returns an error: a failing source crashes the program instead.
	_, _ = rand.Read(b)

	return b, nil
}

// FakeRandom is a [Random] for tests. It yields the repeating sequence 0, 1, ..., 255, 0, 1, ... across
// successive reads, so every instance produces the same bytes in the same order. It is safe for concurrent use
// and must never be used outside tests.
type FakeRandom struct {
	mu   sync.Mutex
	next byte
}

// NewFakeRandom returns a FakeRandom positioned at the start of its sequence.
func NewFakeRandom() *FakeRandom {
	return &FakeRandom{}
}

// Bytes returns the next n bytes of the sequence.
func (r *FakeRandom) Bytes(n int) ([]byte, error) {
	if n < 0 {
		return nil, ErrNegativeLength
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	b := make([]byte, n)
	for i := range b {
		b[i] = r.next
		r.next++
	}

	return b, nil
}

// NewToken returns a token made of [TokenBytes] bytes from r, encoded as unpadded base64url.
func NewToken(r Random) (string, error) {
	b, err := r.Bytes(TokenBytes)
	if err != nil {
		return "", fmt.Errorf("read token bytes: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}
