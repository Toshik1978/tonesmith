package songs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
)

var (
	// ErrUploadNotFound is returned for an upload that the user does not have, or that ended without a result.
	ErrUploadNotFound = errors.New("songs: upload not found")
	// ErrUploadOffset is returned for a piece that does not begin where the content that is there ends, or that comes
	// while another one is received. [Uploads.Get] says how much is there.
	ErrUploadOffset = errors.New("songs: the piece does not begin where the upload is")
	// ErrTooManyUploads is returned for one more upload of a user who has 10 that are not finished.
	ErrTooManyUploads = errors.New("songs: the user has the most uploads allowed")
	// ErrUploadFinished is returned for an upload that cannot be stopped, as its content is complete.
	ErrUploadFinished = errors.New("songs: the upload is finished")
	// ErrUploadSize is returned when more content comes than was named at the start.
	ErrUploadSize = errors.New("songs: the file is larger than was said")
	// ErrNotAdded is returned for an upload whose file could not be added, for no fault of its user. [Uploads] has
	// logged the cause, once, so whoever is told need not.
	ErrNotAdded = errors.New("songs: the file could not be added")
)

var (
	errUploadsClosed = errors.New("songs: no more uploads are taken")
	errAddingCrashed = errors.New("songs: adding a file crashed")
)

const (
	maxUploads    = 10               // of a user, unfinished
	uploadTimeout = 15 * time.Minute // without data
	resultKept    = 15 * time.Minute
)

// AddFile adds a file to a song of user, as [Songs.AddFile] does: it refuses what it can before it reads the content,
// then reads that to its end, and returns soon when ctx ends.
type AddFile func(ctx context.Context, user, song uuid.UUID, file NewFile) (Details, error)

// UploadedFile is a file whose content is to come in pieces.
type UploadedFile struct {
	Library uuid.UUID
	Name    string
	Size    int64 // in bytes
}

// Upload says how far a file has come.
type Upload struct {
	ID             uuid.UUID
	Size, Received int64    // in bytes
	Song           *Details // once the file is with it
}

// Uploads takes files for songs in pieces. An upload is known only here, in memory, and only to the user who started
// it. It is safe for concurrent use.
//
// Each upload has one goroutine, in which add runs and reads the content from a pipe. The one [Uploads.Receive] that
// has the turn writes into that pipe. What they share is guarded by mu, which nobody holds while waiting for a pipe, a
// piece or add:
//
//   - Checking the offset and taking the turn is one step under mu, so there is one writer at a time, and only it moves
//     received and sets isComplete.
//   - An upload is open until it has a song or a failure. [Uploads.end] gives it a failure, ends the context of add and
//     breaks the pipe, in one step under mu. So add returns, and a Receive that writes does, too. Stop, Close, the
//     timer and content that is too long all go this way, and whoever comes second finds nothing to do.
//   - When add returns, its goroutine logs a failure of the service, stores the result under mu, breaks the pipe, and
//     then closes returned. That is all it does, so nothing outlives an upload but the result.
//   - The pipe is closed regularly, which lets add finish the file, only by the Receive that has the turn, in the step
//     under mu that also sets isComplete and stops the timer. From then on only Close ends the upload.
//
// A Receive that waits for its piece is not interrupted, neither by the end of its ctx nor by that of the upload: the
// reader that the caller gives ends such a Read when ctx ends or nothing comes, as that of a request does.
type Uploads struct {
	add    AddFile
	logger *slog.Logger

	mu       sync.Mutex
	uploads  map[uuid.UUID]*upload
	isClosed bool
	adding   sync.WaitGroup // the goroutines of all uploads; none is added once isClosed is set
}

// upload is one of [Uploads], whose mu guards the second part.
type upload struct {
	id, user uuid.UUID
	size     int64
	content  *io.PipeWriter
	cancel   context.CancelFunc // of the context of add
	returned chan struct{}      // closed when add returned and its result is here

	received    int64
	isReceiving bool        // a Receive has the turn
	isComplete  bool        // add got the end of the content
	timer       *time.Timer // ends the upload, later forgets its result
	song        *Details
	failure     error
}

// NewUploads returns Uploads that hand each file to add. The logger receives one entry for each file that could not be
// added for no fault of its user, or is in its folder without its song. The caller closes the Uploads.
func NewUploads(add AddFile, logger *slog.Logger) *Uploads {
	return &Uploads{add: add, logger: logger, uploads: map[uuid.UUID]*upload{}}
}

// Start begins an upload of file for the song of user. It returns when the file has passed all that is checked before
// its content is read, and else the error of that. An empty file is [library.ErrFileEmpty], and one more than a user
// can have at a time is [ErrTooManyUploads]. The upload goes on when ctx ends after Start returned.
func (u *Uploads) Start(ctx context.Context, user, song uuid.UUID, file UploadedFile) (Upload, error) {
	if file.Size <= 0 {
		return Upload{}, library.ErrFileEmpty
	}

	reader, writer := io.Pipe()
	reading := make(chan struct{})
	content := &announcedReader{Reader: reader, announce: sync.OnceFunc(func() { close(reading) })}

	adding, cancel := context.WithCancel(context.WithoutCancel(ctx))
	one := &upload{
		id: uuid.New(), user: user, size: file.Size, content: writer, cancel: cancel, returned: make(chan struct{}),
	}

	err := u.begin(one, func() {
		details, err := u.tryAdding(adding, user, song, NewFile{
			Library: file.Library, Name: file.Name, Content: content,
		})
		u.finish(one, details, u.logged(adding, one, err))
	})
	if err != nil {
		cancel()

		return Upload{}, err
	}

	select {
	case <-reading:
	case <-one.returned:
	case <-ctx.Done():
		u.drop(one)

		return Upload{}, fmt.Errorf("starting an upload: %w", ctx.Err())
	}

	started, err := u.stateOf(one)
	if err != nil {
		u.drop(one)
	}

	return started, err
}

// Receive takes the next piece of the content, which begins at offset, and returns how much is there then. With the
// last byte it waits until the file is added, and returns the song, or the error of adding it. That goes on when ctx
// ends, and [Uploads.Get] tells the result.
//
// When piece fails, Receive returns its error, and what arrived is kept. That can be all of the content: whether it was
// all is known only when the last piece ends, so then an empty piece at its end finishes the file.
//
// The error is [ErrUploadNotFound], [ErrUploadOffset], before anything of piece is read, [ErrUploadSize], after which
// the upload has failed, or that with which it failed before.
func (u *Uploads) Receive(ctx context.Context, user, id uuid.UUID, offset int64, piece io.Reader) (Upload, error) {
	one, err := u.takeTurn(user, id, offset)
	if err != nil {
		return Upload{}, err
	}

	_, err = io.Copy(countingWriter{u, one}, io.LimitReader(piece, one.size-offset))
	if err == nil {
		err = u.endOfContent(one, piece)
	}

	isComplete, err := u.returnTurn(one, err)
	if err != nil {
		return Upload{}, err
	}

	if isComplete {
		select {
		case <-one.returned:
		case <-ctx.Done():
			return Upload{}, fmt.Errorf("waiting for a file to be added: %w", ctx.Err())
		}
	}

	return u.stateOf(one)
}

// Get returns the upload id of user, for 15 minutes after its end, too. The error is [ErrUploadNotFound], or that with
// which the upload failed.
func (u *Uploads) Get(user, id uuid.UUID) (Upload, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	one, err := u.find(user, id)
	if err != nil {
		return Upload{}, err
	}

	return one.state()
}

// Stop ends the upload id of user and returns when nothing of the file is left. The error is [ErrUploadNotFound], or
// [ErrUploadFinished] once the content is complete.
func (u *Uploads) Stop(user, id uuid.UUID) error {
	one, err := u.stop(user, id)
	if err != nil {
		return err
	}

	<-one.returned

	return nil
}

// Close ends all uploads, also those whose file is being added, and returns when nothing of an unfinished file is left.
// After it no upload is known, and Start fails.
func (u *Uploads) Close() {
	u.mu.Lock()
	u.isClosed = true

	for _, one := range u.uploads {
		u.forget(one)
	}

	u.mu.Unlock()
	u.adding.Wait()
}

// begin makes one known, unless its user has too many, and runs add in the goroutine of one.
func (u *Uploads) begin(one *upload, add func()) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	if u.isClosed {
		return errUploadsClosed
	}

	open := 0

	for _, other := range u.uploads {
		if other.user == one.user && other.isOpen() {
			open++
		}
	}

	if open >= maxUploads {
		return ErrTooManyUploads
	}

	u.uploads[one.id] = one
	one.timer = time.AfterFunc(uploadTimeout, func() { u.expire(one) })
	u.adding.Go(add)

	return nil
}

// tryAdding calls add and makes a crash of it an error: outside of a request nothing else keeps it from ending the
// service. The error does not hold what the crash says, which can name a file.
func (u *Uploads) tryAdding(ctx context.Context, user, song uuid.UUID, file NewFile) (details Details, err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("%w: %s", errAddingCrashed, debug.Stack())
		}
	}()

	return u.add(ctx, user, song, file)
}

// logged returns err, with which add ended for one, and logs it when the service has to answer for it: it is an
// [ErrNotAdded] then, unless it is a [library.ErrFileKept]. That is done here and only here, as the user may have left,
// or ask for the result again and again. ctx is that of add, with the correlation ID of the request that started one.
func (u *Uploads) logged(ctx context.Context, one *upload, err error) error {
	isKept := errors.Is(err, library.ErrFileKept) // It comes first, as it can hold a refusal.

	if !isKept && !errors.Is(err, errAddingCrashed) {
		// Once the upload was ended, err only follows from that.
		if _, ended := u.stateOf(one); err == nil || ended != nil || isRefusal(err) {
			return err
		}
	}

	u.logger.ErrorContext(ctx, "adding a file failed",
		slog.String("upload_id", one.id.String()), slog.String("error", err.Error()))

	if isKept {
		return err
	}

	return fmt.Errorf("%w: %w", ErrNotAdded, err)
}

// isRefusal reports whether err, of [Songs.AddFile], says that the file cannot be added as things are, which the user
// is told. It is no failure of the service.
func isRefusal(err error) bool {
	return slices.ContainsFunc([]error{
		ErrSongNotFound, ErrSongWithoutArtist, ErrTooManyEntries, store.ErrUserGone, library.ErrLibraryNotFound,
		library.ErrFileKind, library.ErrFileName, library.ErrFileEmpty, library.ErrLibraryNotWritable,
		library.ErrNoHardLinks, library.ErrNoFolder, library.ErrNoFolderName,
	}, func(refusal error) bool { return errors.Is(err, refusal) })
}

// finish stores what add returned for one, and keeps it for a while if one is still known.
func (u *Uploads) finish(one *upload, details Details, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	defer close(one.returned)

	switch {
	case err == nil: // also when all was closed too late to keep the file from being added
		one.song, one.failure = &details, nil
	case one.failure == nil:
		one.failure = err
	}

	one.timer.Stop()
	one.cancel()
	_ = one.content.CloseWithError(ErrUploadNotFound) // never fails

	if u.uploads[one.id] == one {
		one.timer = time.AfterFunc(resultKept, func() { u.drop(one) })
	}
}

// takeTurn gives the caller the turn to write at offset into the upload id of user.
func (u *Uploads) takeTurn(user, id uuid.UUID, offset int64) (*upload, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	one, err := u.find(user, id)
	if err != nil {
		return nil, err
	}

	if one.failure != nil {
		return nil, one.failure
	}

	if offset != one.received || one.isReceiving || one.isComplete {
		return nil, ErrUploadOffset
	}

	one.isReceiving = true

	return one, nil
}

// endOfContent makes sure that nothing comes after the last byte of one, for which it reads from piece once more.
func (u *Uploads) endOfContent(one *upload, piece io.Reader) error {
	state, err := u.stateOf(one)
	if err != nil || state.Received < state.Size {
		return err
	}

	n, err := io.ReadFull(piece, make([]byte, 1))

	switch {
	case n > 0:
		return ErrUploadSize
	case errors.Is(err, io.EOF):
		return nil
	default:
		return err //nolint:wrapcheck // returnTurn wraps it
	}
}

// returnTurn ends the turn of the caller, whose piece ended with err, and tells whether the content of one is complete.
// When one failed meanwhile, the error is that of one.
func (u *Uploads) returnTurn(one *upload, err error) (isComplete bool, failure error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	one.isReceiving = false

	if errors.Is(err, ErrUploadSize) {
		one.end(ErrUploadSize)
	}

	if one.failure != nil {
		return false, one.failure
	}

	if err != nil {
		return false, fmt.Errorf("receiving a piece: %w", err)
	}

	if one.received == one.size {
		one.isComplete = true
		one.timer.Stop()
		_ = one.content.Close() // never fails
	}

	return one.isComplete, nil
}

// stop is Stop without the waiting.
func (u *Uploads) stop(user, id uuid.UUID) (*upload, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	one, err := u.find(user, id)
	if err != nil {
		return nil, err
	}

	if one.isComplete {
		return nil, ErrUploadFinished
	}

	u.forget(one)

	return one, nil
}

// expire ends one, for which nothing came for too long, unless its last byte came just before the lock was free.
func (u *Uploads) expire(one *upload) {
	u.mu.Lock()
	defer u.mu.Unlock()

	if one.isOpen() && !one.isComplete {
		u.forget(one)
	}
}

// drop is forget for a caller without the lock.
func (u *Uploads) drop(one *upload) {
	u.mu.Lock()
	defer u.mu.Unlock()

	u.forget(one)
}

// forget ends one, if it is open, and makes it unknown. The caller holds mu.
func (u *Uploads) forget(one *upload) {
	one.end(ErrUploadNotFound)
	one.timer.Stop()
	delete(u.uploads, one.id)
}

// find returns the upload id if it is one of user. The caller holds mu.
func (u *Uploads) find(user, id uuid.UUID) (*upload, error) {
	one, ok := u.uploads[id]
	if !ok || one.user != user {
		return nil, ErrUploadNotFound
	}

	return one, nil
}

// stateOf is [upload.state] for a caller without the lock.
func (u *Uploads) stateOf(one *upload) (Upload, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	return one.state()
}

// isOpen, state and end are for a caller that holds mu of [Uploads].
func (o *upload) isOpen() bool { return o.song == nil && o.failure == nil }

func (o *upload) state() (Upload, error) {
	if o.failure != nil {
		return Upload{}, o.failure
	}

	return Upload{ID: o.id, Size: o.size, Received: o.received, Song: o.song}, nil
}

// end makes add return, and gives the upload its failure, unless it has a result.
func (o *upload) end(failure error) {
	if !o.isOpen() {
		return
	}

	o.failure = failure
	o.timer.Stop()
	o.cancel()
	_ = o.content.CloseWithError(failure) // never fails
}

// countingWriter hands content to add, and counts what add took.
type countingWriter struct {
	uploads *Uploads
	one     *upload
}

func (w countingWriter) Write(content []byte) (int, error) {
	n, err := w.one.content.Write(content)

	w.uploads.mu.Lock()
	defer w.uploads.mu.Unlock()

	w.one.received += int64(n)

	if n > 0 && w.one.isOpen() {
		w.one.timer.Reset(uploadTimeout)
	}

	return n, err //nolint:wrapcheck // it only says that the upload ended, which has an error of its own
}

// announcedReader calls announce before each Read.
type announcedReader struct {
	io.Reader

	announce func()
}

func (r *announcedReader) Read(into []byte) (int, error) {
	r.announce()

	return r.Reader.Read(into) //nolint:wrapcheck // a decorator passes the reader's error through unchanged
}
