package auth_test

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
)

// Each hash takes 64 MiB in production, so only so many may run at once, or a burst of sign-ins takes all the memory of
// the service. Those that find no place wait for one (001/FR-010).
func TestHasherLetsAPasswordWaitForItsTurn(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		hasher := auth.NewHasher(clock.NewFakeRandom(), fastParams(), 2)

		encoded, err := hasher.Hash(t.Context(), "a long enough password")
		if err != nil {
			t.Fatalf("Hash: %v", err)
		}

		giveBack := auth.TakeEveryPlace(hasher)
		done := make(chan error, 2)

		go func() {
			_, hashErr := hasher.Hash(t.Context(), "a long enough password")
			done <- hashErr
		}()
		go func() {
			ok, verifyErr := hasher.Verify(t.Context(), "a long enough password", encoded)
			if verifyErr == nil && !ok {
				verifyErr = errors.New("the password was not accepted")
			}

			done <- verifyErr
		}()

		time.Sleep(auth.CheckWait - time.Second)
		synctest.Wait()

		if len(done) != 0 {
			t.Fatalf("%d passwords did not wait for a place", len(done))
		}

		giveBack()

		for range 2 {
			if err := <-done; err != nil {
				t.Errorf("a password that got its turn: %v", err)
			}
		}

		// Every place was given back: as many as before can be taken without waiting.
		auth.TakeEveryPlace(hasher)()
	})
}

func TestHasherRefusesAPasswordThatGetsNoTurn(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		hasher := auth.NewHasher(clock.NewFakeRandom(), fastParams(), 1)

		encoded, err := hasher.Hash(t.Context(), "a long enough password")
		if err != nil {
			t.Fatalf("Hash: %v", err)
		}

		defer auth.TakeEveryPlace(hasher)()

		started := time.Now()

		if _, err = hasher.Hash(t.Context(), "a long enough password"); !errors.Is(err, auth.ErrBusy) {
			t.Errorf("Hash = %v, want ErrBusy", err)
		}

		if waited := time.Since(started); waited != auth.CheckWait {
			t.Errorf("Hash waited %s, want %s", waited, auth.CheckWait)
		}

		ok, err := hasher.Verify(t.Context(), "a long enough password", encoded)
		if ok || !errors.Is(err, auth.ErrBusy) {
			t.Errorf("Verify = %t, %v, want ErrBusy", ok, err)
		}
	})
}

// A visitor who closes the page leaves the queue, so that nobody waits behind a password that no one asks for.
func TestHasherStopsWaitingWhenTheRequestEnds(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		hasher := auth.NewHasher(clock.NewFakeRandom(), fastParams(), 1)
		defer auth.TakeEveryPlace(hasher)()

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		_, err := hasher.Hash(ctx, "a long enough password")
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, auth.ErrBusy) {
			t.Errorf("Hash = %v, want the end of the request", err)
		}
	})
}

// The memory of a password that is done must be free before the next one gets its turn. Otherwise what is left of the
// earlier ones is held beside those that run, and the limit does not bound the memory.
//
//nolint:paralleltest // It reads the memory of the whole process, so no other test may run beside it.
func TestHasherFreesItsMemoryBeforeTheNextPassword(t *testing.T) {
	hasher := auth.NewHasher(clock.NewFakeRandom(), auth.DefaultHashParams(), 1)

	encoded, err := hasher.Hash(t.Context(), "a long enough password")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	requireFreed(t, "Hash")

	if _, err = hasher.Verify(t.Context(), "a long enough password", encoded); err != nil {
		t.Fatalf("Verify: %v", err)
	}

	requireFreed(t, "Verify")
}

// requireFreed fails when the process still holds the memory of a password after what.
func requireFreed(t *testing.T, what string) {
	t.Helper()

	var stats runtime.MemStats

	runtime.ReadMemStats(&stats)

	if ofOne := uint64(auth.DefaultHashParams().Memory) * 1024; stats.HeapAlloc >= ofOne {
		t.Errorf("%d MiB are held after %s, want less than the %d MiB of one password",
			stats.HeapAlloc>>20, what, ofOne>>20)
	}
}
