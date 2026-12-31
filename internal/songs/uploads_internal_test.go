package songs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that a file that comes in pieces is complete before it is added, that what is not
// completed ends (004/FR-021), and that an upload is that of its user (004/FR-018). Each runs in a bubble, which fails
// the test when a goroutine is left behind.

var errBroken = errors.New("the client is gone")

// adder is an [AddFile] for one upload that reads the whole content and notes it.
type adder struct {
	works time.Duration // after the content was read, unless ctx ends

	content  string
	readErr  error // nil when the content came to its end
	ctxErr   error // of ctx, when add returned
	returned bool
}

func (a *adder) add(ctx context.Context, _, song uuid.UUID, file NewFile) (Details, error) {
	content, err := io.ReadAll(file.Content)
	a.content, a.readErr = string(content), err

	if err == nil {
		select {
		case <-time.After(a.works):
		case <-ctx.Done():
			err = ctx.Err()
		}
	}

	a.ctxErr, a.returned = ctx.Err(), true

	return Details{ID: song}, err //nolint:wrapcheck // The test looks at it as it is.
}

// bubble is what a test of uploads works with. The time in it is fake.
type bubble struct {
	*testing.T

	uploads    *Uploads
	user, song uuid.UUID
	logs       *testutil.LogCapture
}

func inBubble(t *testing.T, add AddFile, test func(b *bubble)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		logs := testutil.NewLogCapture(t, observability.WithCorrelation)
		b := &bubble{
			T: t, uploads: NewUploads(add, logs.Logger()), user: uuid.NewV7(), song: uuid.NewV7(), logs: logs,
		}
		defer b.uploads.Close()

		test(b)
	})
}

// requireLogged checks that the log has count entries, each an error about the upload id with the correlation ID of its
// start, and that none names the file or the song.
func (b *bubble) requireLogged(id uuid.UUID, count int) {
	b.Helper()

	entries := b.logs.Entries()
	if len(entries) != count {
		b.Fatalf("%d log entries, want %d:\n%s", len(entries), count, b.logs.String())
	}

	for _, entry := range entries {
		if entry["level"] != "ERROR" || entry["upload_id"] != id.String() || entry["correlation_id"] != "started" {
			b.Errorf("logged %v, want an error about the upload with the correlation ID of its start", entry)
		}
	}

	if b.logs.Contains("tab.gp") || b.logs.Contains("Old Tune") {
		b.Errorf("a name is in the log:\n%s", b.logs.String())
	}
}

func (b *bubble) start(size int64) uuid.UUID {
	b.Helper()

	ctx := observability.WithCorrelationID(b.Context(), "started")

	started, err := b.uploads.Start(ctx, b.user, b.song, UploadedFile{Name: "tab.gp", Size: size})
	if err != nil || started.Size != size || started.Received != 0 || started.Song != nil {
		b.Fatalf("Start = %+v, %v, want an upload of %d bytes", started, err, size)
	}

	return started.ID
}

// send sends piece, which is taken unless want is an error, after which received bytes are there.
func (b *bubble) send(id uuid.UUID, offset int64, piece string, received int64, want error) Upload {
	b.Helper()

	got, err := b.uploads.Receive(b.Context(), b.user, id, offset, strings.NewReader(piece))
	if !errors.Is(err, want) || got.Received != received {
		b.Fatalf("Receive(%d, %q) = %+v, %v, want %d bytes and %v", offset, piece, got, err, received, want)
	}

	return got
}

func (b *bubble) get(id uuid.UUID, received int64, want error) Upload {
	b.Helper()

	got, err := b.uploads.Get(b.user, id)
	if !errors.Is(err, want) || got.Received != received {
		b.Fatalf("Get = %+v, %v, want %d bytes and %v", got, err, received, want)
	}

	return got
}

// receiving sends piece in the background and returns where its error arrives.
func (b *bubble) receiving(ctx context.Context, id uuid.UUID, offset int64, piece io.Reader) <-chan error {
	done := make(chan error, 1)

	go func() {
		_, err := b.uploads.Receive(ctx, b.user, id, offset, piece)
		done <- err
	}()

	synctest.Wait()

	return done
}

func TestAFileComesInPieces(t *testing.T) {
	t.Parallel()

	a := &adder{}
	inBubble(t, a.add, func(b *bubble) {
		id := b.start(10)

		if got := b.send(id, 0, "01234", 5, nil); got.Song != nil {
			b.Errorf("the song is there after the first piece: %+v", got)
		}

		if got := b.send(id, 5, "56789", 10, nil); got.Song == nil || got.Song.ID != b.song || got.ID != id {
			b.Errorf("after the last piece: %+v, want the song", got)
		}

		if a.content != "0123456789" || a.readErr != nil {
			b.Errorf("added %q, %v, want all and the end", a.content, a.readErr)
		}

		b.send(id, 10, "", 0, ErrUploadOffset)
	})
}

func TestAPieceThatBreaksOffKeepsWhatArrived(t *testing.T) {
	t.Parallel()

	a := &adder{}
	inBubble(t, a.add, func(b *bubble) {
		id := b.start(5)
		broken := func(offset int64, arrives string) {
			b.Helper()

			piece := io.MultiReader(strings.NewReader(arrives), iotest.ErrReader(errBroken))
			if _, err := b.uploads.Receive(b.Context(), b.user, id, offset, piece); !errors.Is(err, errBroken) {
				b.Errorf("Receive = %v, want the error of the piece", err)
			}
		}

		broken(0, "012")
		b.get(id, 3, nil)

		// All is there, but whether more would have come is open: a piece without content says that this was all.
		broken(3, "34")
		synctest.Wait()

		if got := b.get(id, 5, nil); got.Song != nil || a.returned {
			b.Errorf("the file was added before its end: %+v", got)
		}

		if got := b.send(id, 5, "", 5, nil); got.Song == nil || a.content != "01234" {
			b.Errorf("after the end: %+v with %q, want the song", got, a.content)
		}
	})
}

func TestAPieceAtAnotherOffsetIsRefused(t *testing.T) {
	t.Parallel()

	inBubble(t, (&adder{}).add, func(b *bubble) {
		id := b.start(10)
		b.send(id, 0, "01234", 5, nil)

		refused := func(offset int64) {
			b.Helper()

			unread := strings.NewReader("56789")
			_, err := b.uploads.Receive(b.Context(), b.user, id, offset, unread)

			if !errors.Is(err, ErrUploadOffset) || unread.Len() != 5 {
				b.Errorf("at %d: %v with %d bytes left, want ErrUploadOffset and all", offset, err, unread.Len())
			}
		}

		refused(0)
		refused(9)

		piece, client := io.Pipe()
		running := b.receiving(b.Context(), id, 5, piece)

		refused(5)
		_, _ = client.Write([]byte("5"))
		synctest.Wait()
		refused(6)
		_ = client.Close()

		if err := <-running; err != nil {
			b.Errorf("the piece that was first: %v", err)
		}

		b.send(id, 6, "6789", 10, nil)
	})
}

func TestWhatIsRefusedAtOnceStartsNoUpload(t *testing.T) {
	t.Parallel()

	refuse := func(context.Context, uuid.UUID, uuid.UUID, NewFile) (Details, error) {
		return Details{}, ErrSongNotFound
	}
	inBubble(t, refuse, func(b *bubble) {
		for size, want := range map[int64]error{5: ErrSongNotFound, 0: library.ErrFileEmpty, -1: library.ErrFileEmpty} {
			got, err := b.uploads.Start(b.Context(), b.user, b.song, UploadedFile{Name: "tab.gp", Size: size})
			if !errors.Is(err, want) || got != (Upload{}) {
				b.Errorf("Start with %d bytes = %+v, %v, want %v", size, got, err, want)
			}
		}

		if left := len(b.uploads.uploads); left != 0 {
			b.Errorf("%d uploads are kept, want none", left)
		}
	})
}

// The one who starts an upload can leave while it is being checked, and an upload goes on after its request.
func TestAnUploadAndTheRequestThatStartsIt(t *testing.T) {
	t.Parallel()

	a := &adder{}
	inBubble(t, a.add, func(b *bubble) {
		ctx, cancel := context.WithCancel(b.Context())
		started, err := b.uploads.Start(ctx, b.user, b.song, UploadedFile{Name: "tab.gp", Size: 5})
		if err != nil {
			b.Fatalf("Start: %v", err)
		}

		cancel()
		synctest.Wait()
		b.send(started.ID, 0, "01234", 5, nil)
	})

	checking := func(ctx context.Context, _, _ uuid.UUID, _ NewFile) (Details, error) {
		<-ctx.Done()

		return Details{}, ctx.Err()
	}
	inBubble(t, checking, func(b *bubble) {
		ctx, cancel := context.WithTimeout(b.Context(), time.Second)
		defer cancel()

		_, err := b.uploads.Start(ctx, b.user, b.song, UploadedFile{Name: "tab.gp", Size: 5})
		if !errors.Is(err, context.DeadlineExceeded) || len(b.uploads.uploads) != 0 {
			b.Errorf(
				"Start = %v with %d uploads left, want the end of its context and none",
				err,
				len(b.uploads.uploads),
			)
		}
	})
}

func TestAFailureInTheMiddleIsToldWithThePiece(t *testing.T) {
	t.Parallel()

	full := func(_ context.Context, _, _ uuid.UUID, file NewFile) (Details, error) {
		_, err := io.ReadFull(file.Content, make([]byte, 3))

		return Details{}, errors.Join(library.ErrLibraryNotWritable, err)
	}
	inBubble(t, full, func(b *bubble) {
		id := b.start(10)

		b.send(id, 0, "01234", 0, library.ErrLibraryNotWritable)
		b.send(id, 3, "34567", 0, library.ErrLibraryNotWritable)
		b.get(id, 0, library.ErrLibraryNotWritable)

		// Nothing is left of it, so it can be stopped as any other.
		if err := b.uploads.Stop(b.user, id); err != nil {
			b.Errorf("Stop: %v", err)
		}

		b.get(id, 0, ErrUploadNotFound)
	})
}

// A crash in adding must not take the service down, as it does not in a request.
func TestACrashIsAFailureOfTheUpload(t *testing.T) {
	t.Parallel()

	crash := func(_ context.Context, _, _ uuid.UUID, file NewFile) (Details, error) {
		_, _ = io.ReadAll(file.Content)

		panic("Old Tune")
	}
	inBubble(t, crash, func(b *bubble) {
		id := b.start(5)
		_, err := b.uploads.Receive(b.Context(), b.user, id, 0, strings.NewReader("01234"))

		if !errors.Is(err, errAddingCrashed) || strings.Contains(err.Error(), "Old Tune") {
			b.Errorf("Receive = %v, want errAddingCrashed without a name", err)
		}

		b.get(id, 0, ErrNotAdded)
		b.requireLogged(id, 1)
	})
}

// Whoever asks for the result cannot know whether anybody was told, and nobody may ask at all.
func TestAFailureOfTheServiceIsLoggedOnce(t *testing.T) {
	t.Parallel()

	for what, failure := range map[string]struct{ of, told error }{
		"the file is kept": {fmt.Errorf("%w: %w", library.ErrFileKept, ErrSongNotFound), library.ErrFileKept},
		"unexpected":       {errors.New("the database is gone"), ErrNotAdded},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			fails := func(_ context.Context, _, _ uuid.UUID, file NewFile) (Details, error) {
				_, _ = io.ReadAll(file.Content)

				time.Sleep(time.Minute)

				return Details{}, failure.of
			}
			inBubble(t, fails, func(b *bubble) {
				id := b.start(5)
				ctx, leave := context.WithCancel(b.Context())
				last := b.receiving(ctx, id, 0, strings.NewReader("01234"))

				leave()

				if err := <-last; !errors.Is(err, context.Canceled) {
					b.Errorf("the last piece: %v, want context.Canceled", err)
				}

				b.requireLogged(id, 0)
				time.Sleep(time.Minute)
				synctest.Wait()
				b.requireLogged(id, 1)

				b.get(id, 0, failure.told)
				b.get(id, 0, failure.told)
				b.requireLogged(id, 1)
			})

			// The stop of the service does not keep it from being logged that a file was added in part.
			inBubble(t, fails, func(b *bubble) {
				id := b.start(5)
				last := b.receiving(b.Context(), id, 0, strings.NewReader("01234"))
				b.uploads.Close()
				<-last

				if errors.Is(failure.of, library.ErrFileKept) {
					b.requireLogged(id, 1)
				} else {
					b.requireLogged(id, 0)
				}
			})
		})
	}
}

func TestWhatAUserCausesIsNotLogged(t *testing.T) {
	t.Parallel()

	for _, refusal := range []error{
		ErrSongNotFound, ErrSongWithoutArtist, ErrTooManyEntries, store.ErrUserGone, library.ErrLibraryNotFound,
		library.ErrFileKind, library.ErrFileName, library.ErrFileEmpty, library.ErrLibraryNotWritable,
		library.ErrNoHardLinks,
	} {
		refuse := func(context.Context, uuid.UUID, uuid.UUID, NewFile) (Details, error) {
			return Details{}, fmt.Errorf("adding: %w", refusal)
		}
		inBubble(t, refuse, func(b *bubble) {
			_, err := b.uploads.Start(b.Context(), b.user, b.song, UploadedFile{Name: "tab.gp", Size: 5})
			if !errors.Is(err, refusal) || errors.Is(err, ErrNotAdded) {
				b.Errorf("Start = %v, want %v alone", err, refusal)
			}

			b.requireLogged(uuid.Nil(), 0)
		})
	}

	for what, end := range map[string]func(b *bubble, id uuid.UUID){
		"stopped":        func(b *bubble, id uuid.UUID) { _ = b.uploads.Stop(b.user, id) },
		"without data":   func(*bubble, uuid.UUID) { time.Sleep(15 * time.Minute) },
		"too many bytes": func(b *bubble, id uuid.UUID) { b.send(id, 1, "123456", 0, ErrUploadSize) },
		"a piece that broke off": func(b *bubble, id uuid.UUID) {
			_, _ = b.uploads.Receive(b.Context(), b.user, id, 1, iotest.ErrReader(errBroken))
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			inBubble(t, (&adder{}).add, func(b *bubble) {
				id := b.start(5)
				b.send(id, 0, "0", 1, nil)
				end(b, id)
				synctest.Wait()
				b.requireLogged(id, 0)
			})
		})
	}
}

func TestTheResultStaysForAWhile(t *testing.T) {
	t.Parallel()

	// It works for longer than an upload without data lives.
	a := &adder{works: 20 * time.Minute}
	inBubble(t, a.add, func(b *bubble) {
		id := b.start(5)
		ctx, cancel := context.WithCancel(b.Context())
		last := b.receiving(ctx, id, 0, strings.NewReader("01234"))

		cancel()

		if err := <-last; !errors.Is(err, context.Canceled) {
			b.Errorf("the last piece: %v, want context.Canceled", err)
		}

		if got := b.get(id, 5, nil); got.Song != nil {
			b.Errorf("the song is there while the file is stored: %+v", got)
		}

		if err := b.uploads.Stop(b.user, id); !errors.Is(err, ErrUploadFinished) {
			b.Errorf("Stop while the file is stored = %v, want ErrUploadFinished", err)
		}

		time.Sleep(20 * time.Minute)
		synctest.Wait()

		if a.ctxErr != nil {
			b.Errorf("the context of adding ended: %v", a.ctxErr)
		}

		time.Sleep(15*time.Minute - time.Second)

		if got := b.get(id, 5, nil); got.Song == nil {
			b.Errorf("got %+v, want the song", got)
		}

		time.Sleep(time.Second)
		synctest.Wait()
		b.get(id, 0, ErrUploadNotFound)
	})
}

func TestMoreThanWasNamedIsNoFile(t *testing.T) {
	t.Parallel()

	a := &adder{}
	inBubble(t, a.add, func(b *bubble) {
		id := b.start(5)
		b.send(id, 0, "012345", 0, ErrUploadSize)
		synctest.Wait()

		if a.readErr == nil || !a.returned {
			b.Errorf("adding saw %q and %v, want an error", a.content, a.readErr)
		}

		b.get(id, 0, ErrUploadSize)
		time.Sleep(15 * time.Minute)
		synctest.Wait()
		b.get(id, 0, ErrUploadNotFound)
	})
}

func TestAnUploadEnds(t *testing.T) {
	t.Parallel()

	for what, end := range map[string]func(b *bubble, id uuid.UUID){
		"stopped": func(b *bubble, id uuid.UUID) {
			if err := b.uploads.Stop(b.user, id); err != nil {
				b.Errorf("Stop: %v", err)
			}
		},
		"without data": func(b *bubble, id uuid.UUID) {
			time.Sleep(14 * time.Minute)
			synctest.Wait()
			b.send(id, 1, "1", 2, nil)
			time.Sleep(14 * time.Minute)
			synctest.Wait()
			b.get(id, 2, nil)
			time.Sleep(time.Minute)
			synctest.Wait()
		},
		"closed": func(b *bubble, _ uuid.UUID) {
			b.uploads.Close()

			if _, err := b.uploads.Start(b.Context(), b.user, b.song, UploadedFile{Name: "a.gp", Size: 1}); err == nil {
				b.Error("Start after Close: no error")
			}
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			a := &adder{}
			inBubble(t, a.add, func(b *bubble) {
				id := b.start(5)
				b.send(id, 0, "0", 1, nil)
				end(b, id)

				// Without waiting: Stop and Close return when adding did.
				if !a.returned || a.ctxErr == nil || a.readErr == nil {
					b.Errorf("adding: %+v, want it returned, with its context and content broken off", a)
				}

				b.get(id, 0, ErrUploadNotFound)
				b.send(id, 1, "1", 0, ErrUploadNotFound)
			})
		})
	}

	inBubble(t, (&adder{}).add, func(b *bubble) {
		id := b.start(1)
		b.send(id, 0, "0", 1, nil)

		if err := b.uploads.Stop(b.user, id); !errors.Is(err, ErrUploadFinished) {
			b.Errorf("Stop after the last byte = %v, want ErrUploadFinished", err)
		}

		b.get(id, 1, nil)
	})
}

// Whatever a running piece waits for, it returns when its upload ends.
func TestAPieceReturnsWhenItsUploadEnds(t *testing.T) {
	t.Parallel()

	// It takes one byte and then nothing more, as a disk that hangs.
	hangs := func(ctx context.Context, _, _ uuid.UUID, file NewFile) (Details, error) {
		_, _ = io.ReadFull(file.Content, make([]byte, 1))
		<-ctx.Done()

		return Details{}, ctx.Err()
	}

	for what, end := range map[string]func(b *bubble, id uuid.UUID){
		"stopped":      func(b *bubble, id uuid.UUID) { _ = b.uploads.Stop(b.user, id) },
		"without data": func(*bubble, uuid.UUID) { time.Sleep(15 * time.Minute) },
		"closed":       func(b *bubble, _ uuid.UUID) { b.uploads.Close() },
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			inBubble(t, hangs, func(b *bubble) {
				id := b.start(5)
				running := b.receiving(b.Context(), id, 0, strings.NewReader("01234"))
				end(b, id)

				if err := <-running; !errors.Is(err, ErrUploadNotFound) {
					b.Errorf("the running piece: %v, want ErrUploadNotFound", err)
				}
			})
		})
	}

	inBubble(t, (&adder{works: time.Hour}).add, func(b *bubble) {
		last := b.receiving(b.Context(), b.start(1), 0, strings.NewReader("0"))
		b.uploads.Close()

		if err := <-last; !errors.Is(err, ErrUploadNotFound) {
			b.Errorf("the last piece when all is closed: %v, want ErrUploadNotFound", err)
		}
	})
}

// It is for the race detector, and for the bubble, which finds what waits for ever.
func TestAllThatEndsAnUploadMeets(t *testing.T) {
	t.Parallel()

	add := func(ctx context.Context, user, song uuid.UUID, file NewFile) (Details, error) {
		return (&adder{}).add(ctx, user, song, file)
	}

	for range 200 {
		inBubble(t, add, func(b *bubble) {
			id := b.start(5)

			var all sync.WaitGroup

			for _, one := range []func(){
				func() { _, _ = b.uploads.Receive(b.Context(), b.user, id, 0, strings.NewReader("01234")) },
				func() { _, _ = b.uploads.Receive(b.Context(), b.user, id, 0, strings.NewReader("012")) },
				func() { _ = b.uploads.Stop(b.user, id) },
				func() { _ = b.uploads.Stop(b.user, id) },
				func() { _, _ = b.uploads.Get(b.user, id) },
				func() { b.uploads.Close() },
				func() {
					_, _ = b.uploads.Start(b.Context(), b.user, b.song, UploadedFile{Name: "tab.gp", Size: 5})
				},
			} {
				all.Go(one)
			}

			all.Wait()

			if left := len(b.uploads.uploads); left != 0 {
				b.Errorf("%d uploads are left after Close", left)
			}
		})
	}
}

func TestAnUploadIsThatOfItsUser(t *testing.T) {
	t.Parallel()

	inBubble(t, (&adder{}).add, func(b *bubble) {
		id, other := b.start(5), uuid.NewV7()
		_, getErr := b.uploads.Get(other, id)
		_, receiveErr := b.uploads.Receive(b.Context(), other, id, 0, strings.NewReader("01234"))

		for what, err := range map[string]error{
			"Get": getErr, "Receive": receiveErr, "Stop": b.uploads.Stop(other, id),
		} {
			if !errors.Is(err, ErrUploadNotFound) {
				b.Errorf("%s of another user = %v, want ErrUploadNotFound", what, err)
			}
		}

		b.send(id, 0, "01234", 5, nil)
	})
}

func TestTooManyUploads(t *testing.T) {
	t.Parallel()

	add := func(ctx context.Context, user, song uuid.UUID, file NewFile) (Details, error) {
		return (&adder{}).add(ctx, user, song, file)
	}
	inBubble(t, add, func(b *bubble) {
		first := b.start(1)
		for range 9 {
			b.start(1)
		}

		file := UploadedFile{Name: "tab.gp", Size: 1}
		if _, err := b.uploads.Start(b.Context(), b.user, b.song, file); !errors.Is(err, ErrTooManyUploads) {
			b.Errorf("the 11th = %v, want ErrTooManyUploads", err)
		}

		if _, err := b.uploads.Start(b.Context(), uuid.NewV7(), b.song, file); err != nil {
			b.Errorf("the first of another user: %v", err)
		}

		b.send(first, 0, "0", 1, nil)
		b.start(1)
	})
}
