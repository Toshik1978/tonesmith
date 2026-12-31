package songs

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
)

// held is a file whose content comes in only when it is released.
type held struct {
	reading chan<- struct{}
	release <-chan struct{}
}

func (h held) Read([]byte) (int, error) {
	h.reading <- struct{}{}
	<-h.release

	return 0, io.EOF
}

// A file that is read is held in memory, so only so many are at once.
func TestOnlySoManyFilesAreReadAtOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		s := NewSongs(nil, nil, nil)
		reading := make(chan struct{}, factsAtOnce+1)
		release := make(chan struct{})
		done := make(chan error, factsAtOnce)

		for range factsAtOnce {
			go func() {
				_, _, err := s.FileFacts(t.Context(), "a.gp", held{reading, release})
				done <- err
			}()
		}

		synctest.Wait()

		ctx, cancel := context.WithCancel(t.Context())
		waited := make(chan error, 1)

		go func() {
			_, _, err := s.FileFacts(ctx, "a.gp", held{reading, release})
			waited <- err
		}()

		synctest.Wait()

		if len(reading) != factsAtOnce {
			t.Errorf("%d files are read, want %d", len(reading), factsAtOnce)
		}

		cancel()

		if err := <-waited; !errors.Is(err, context.Canceled) {
			t.Errorf("waiting with a context that ended: %v", err)
		}

		close(release)

		for range factsAtOnce {
			if err := <-done; err != nil {
				t.Errorf("reading a file: %v", err)
			}
		}
	})
}
