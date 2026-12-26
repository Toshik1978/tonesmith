package store_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/store"
)

// A server that is too old is named with its version and the oldest one that works. Without it, a
// migration would fail with an error about its SQL, which tells an operator nothing.
func TestAServerThatIsTooOldIsRefused(t *testing.T) {
	t.Parallel()

	for version, refused := range map[string]bool{
		"150013": true,
		"160009": true,
		"170000": false,
		"180002": false,
		"190000": false,
	} {
		err := store.CheckServerVersion(version)
		if got := errors.Is(err, store.ErrServerTooOld); got != refused {
			t.Errorf("version %s: refused = %t (%v), want %t", version, got, err, refused)
		}
	}

	err := store.CheckServerVersion("160009")
	for _, want := range []string{"PostgreSQL 16.9", "PostgreSQL 17 or newer"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error %q does not say %q", err, want)
		}
	}

	if err = store.CheckServerVersion("new"); err == nil || errors.Is(err, store.ErrServerTooOld) {
		t.Errorf("a version that is no number: %v, want an error of its own", err)
	}
}
