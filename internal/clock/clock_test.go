package clock_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestRealClockReturnsCurrentUTCTime(t *testing.T) {
	t.Parallel()

	before := time.Now()
	got := clock.RealClock{}.Now()
	after := time.Now()

	if got.Location() != time.UTC {
		t.Errorf("location = %v, want UTC", got.Location())
	}

	if got.Before(before) || got.After(after) {
		t.Errorf("Now() = %v, want between %v and %v", got, before, after)
	}
}

func TestFakeClockSetAndAdvance(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	fake := clock.NewFakeClock(start)

	if got := fake.Now(); !got.Equal(start) {
		t.Fatalf("Now() = %v, want %v", got, start)
	}

	fake.Advance(90 * time.Minute)

	if got, want := fake.Now(), start.Add(90*time.Minute); !got.Equal(want) {
		t.Errorf("after Advance Now() = %v, want %v", got, want)
	}

	later := start.Add(48 * time.Hour)
	fake.Set(later)

	if got := fake.Now(); !got.Equal(later) {
		t.Errorf("after Set Now() = %v, want %v", got, later)
	}

	// The clock does not move on its own.
	if first, second := fake.Now(), fake.Now(); !first.Equal(second) {
		t.Errorf("fake clock moved between reads: %v then %v", first, second)
	}
}

func TestFakeClockIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	fake := clock.NewFakeClock(start)

	const workers = 50

	var wg sync.WaitGroup

	for range workers {
		wg.Go(func() {
			fake.Advance(time.Second)
			_ = fake.Now()
		})
	}

	wg.Wait()

	if got, want := fake.Now(), start.Add(workers*time.Second); !got.Equal(want) {
		t.Errorf("Now() = %v, want %v", got, want)
	}
}

func TestRealRandomReturnsRequestedLength(t *testing.T) {
	t.Parallel()

	for _, n := range []int{0, 1, 16, 32} {
		got, err := clock.RealRandom{}.Bytes(n)
		if err != nil {
			t.Fatalf("Bytes(%d) error: %v", n, err)
		}

		if len(got) != n {
			t.Errorf("Bytes(%d) returned %d bytes", n, len(got))
		}
	}
}

func TestRealRandomDiffersBetweenCalls(t *testing.T) {
	t.Parallel()

	first, err := clock.RealRandom{}.Bytes(clock.TokenBytes)
	if err != nil {
		t.Fatal(err)
	}

	second, err := clock.RealRandom{}.Bytes(clock.TokenBytes)
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Equal(first, second) {
		t.Error("two 32-byte reads were identical")
	}
}

func TestRandomRejectsNegativeLength(t *testing.T) {
	t.Parallel()

	if _, err := (clock.RealRandom{}).Bytes(-1); !errors.Is(err, clock.ErrNegativeLength) {
		t.Errorf("RealRandom error = %v, want ErrNegativeLength", err)
	}

	if _, err := clock.NewFakeRandom().Bytes(-1); !errors.Is(err, clock.ErrNegativeLength) {
		t.Errorf("FakeRandom error = %v, want ErrNegativeLength", err)
	}
}

func TestFakeRandomIsDeterministicSequence(t *testing.T) {
	t.Parallel()

	first := clock.NewFakeRandom()
	second := clock.NewFakeRandom()

	a1, err := first.Bytes(4)
	if err != nil {
		t.Fatal(err)
	}

	a2, err := first.Bytes(4)
	if err != nil {
		t.Fatal(err)
	}

	if want := []byte{0, 1, 2, 3}; !bytes.Equal(a1, want) {
		t.Errorf("first read = %v, want %v", a1, want)
	}

	if want := []byte{4, 5, 6, 7}; !bytes.Equal(a2, want) {
		t.Errorf("second read = %v, want continuing sequence %v", a2, want)
	}

	b1, err := second.Bytes(4)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(a1, b1) {
		t.Errorf("independent fakes disagree: %v vs %v", a1, b1)
	}
}

func TestFakeRandomIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	fake := clock.NewFakeRandom()

	var wg sync.WaitGroup

	for range 50 {
		wg.Go(func() {
			if _, err := fake.Bytes(8); err != nil {
				t.Error(err)
			}
		})
	}

	wg.Wait()

	// 50 reads of 8 bytes consumed 400 bytes of the sequence.
	got, err := fake.Bytes(1)
	if err != nil {
		t.Fatal(err)
	}

	if want := byte(400 % 256); got[0] != want {
		t.Errorf("next byte = %d, want %d", got[0], want)
	}
}

func TestNewTokenIsBase64URLOf32RandomBytes(t *testing.T) {
	t.Parallel()

	token, err := clock.NewToken(clock.NewFakeRandom())
	if err != nil {
		t.Fatal(err)
	}

	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatalf("token %q is not unpadded base64url: %v", token, err)
	}

	want := make([]byte, clock.TokenBytes)
	for i := range want {
		want[i] = byte(i)
	}

	if !bytes.Equal(raw, want) {
		t.Errorf("token bytes = %v, want %v", raw, want)
	}
}

func TestNewTokenWithRealRandomIsUnique(t *testing.T) {
	t.Parallel()

	first, err := clock.NewToken(clock.RealRandom{})
	if err != nil {
		t.Fatal(err)
	}

	second, err := clock.NewToken(clock.RealRandom{})
	if err != nil {
		t.Fatal(err)
	}

	if first == second {
		t.Error("two tokens were identical")
	}
}

func TestNewTokenPropagatesRandomError(t *testing.T) {
	t.Parallel()

	token, err := clock.NewToken(testutil.FailingRandom{})
	if !errors.Is(err, testutil.ErrNoEntropy) {
		t.Errorf("error = %v, want %v", err, testutil.ErrNoEntropy)
	}

	if token != "" {
		t.Errorf("token = %q, want empty on error", token)
	}
}
