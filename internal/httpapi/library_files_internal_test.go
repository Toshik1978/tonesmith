package httpapi

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove how long a file may take to be sent. They run a real server on connections in memory,
// where time passes at once and nothing is buffered between the two ends.

const (
	testWriteTimeout = time.Minute
	testFileSize     = 1 << 20
)

// contentInMemory is the content of a file. Its reads fail with failure, if there is one, after the first.
type contentInMemory struct {
	*bytes.Reader

	failure error
	reads   int
	closed  bool
}

func (c *contentInMemory) Read(p []byte) (int, error) {
	c.reads++
	if c.failure != nil && c.reads > 1 {
		return 0, c.failure
	}

	return c.Reader.Read(p) //nolint:wrapcheck // The error of a reader has to stay as it is.
}

func (c *contentInMemory) Close() error {
	c.closed = true

	return nil
}

// oneConnection is a listener that accepts one connection.
type oneConnection struct {
	accepted chan net.Conn
	closed   chan struct{}
}

func (l *oneConnection) Accept() (net.Conn, error) {
	select {
	case conn := <-l.accepted:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *oneConnection) Close() error {
	close(l.closed)

	return nil
}

func (l *oneConnection) Addr() net.Addr { return &net.IPAddr{} }

// delivery is a file that a server is sending to a client.
type delivery struct {
	client  net.Conn
	resp    *http.Response
	content *contentInMemory
	logs    *testutil.LogCapture
	started time.Time
	// ended is when the server was done with the request.
	ended chan time.Time
}

// deliver has a server with the timeouts of the service send a file, and returns when the client has the header.
func deliver(t *testing.T, failure error) *delivery {
	t.Helper()

	d := &delivery{
		content: &contentInMemory{Reader: bytes.NewReader(make([]byte, testFileSize)), failure: failure},
		logs:    testutil.NewLogCapture(t), started: time.Now(), ended: make(chan time.Time, 1),
	}

	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { d.ended <- time.Now() }()

		err := fileContent{
			file: library.OpenFile{Name: "Quizzaciously.mp4", Content: d.content}, request: r,
		}.VisitGetLibraryFileContentResponse(w)
		if err != nil {
			operationErrorHandler(d.logs.Logger())(w, r, err)
		}
	})
	// These wrap the writer.
	handler = recoverPanics(d.logs.Logger())(observability.NewMetrics(clock.RealClock{}).Middleware()(handler))

	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: testWriteTimeout,
		ErrorLog:     slog.NewLogLogger(d.logs.Logger().Handler(), slog.LevelError),
	}
	listener := &oneConnection{accepted: make(chan net.Conn, 1), closed: make(chan struct{})}

	go func() { _ = server.Serve(listener) }()

	t.Cleanup(func() { _ = server.Close() })

	client, accepted := net.Pipe()
	listener.accepted <- accepted

	d.client = client

	t.Cleanup(func() { _ = d.client.Close() })

	if _, err := io.WriteString(d.client, "GET / HTTP/1.1\r\nHost: example.com\r\n\r\n"); err != nil {
		t.Fatal(err)
	}

	resp, err := http.ReadResponse(bufio.NewReader(d.client), nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = resp.Body.Close() })

	d.resp = resp

	return d
}

// requireEnded waits for the end of the request and checks that the file is closed and what is in the log.
func (d *delivery) requireEnded(t *testing.T, logged string) time.Time {
	t.Helper()

	ended := <-d.ended
	synctest.Wait()

	if !d.content.closed {
		t.Error("the file was not closed")
	}

	if logs := d.logs.String(); (logged == "" && logs != "") || !strings.Contains(logs, logged) ||
		strings.Contains(logs, "uizzaciously") {
		t.Errorf("the log is %q, want only %q and no name", logs, logged)
	}

	return ended
}

func TestASlowClientGetsTheWholeFile(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		d := deliver(t, nil)

		var received int64

		for {
			time.Sleep(testWriteTimeout / 2)

			// As much as the server reads and sends at once.
			n, err := io.CopyN(io.Discard, d.resp.Body, 32<<10)
			received += n

			if errors.Is(err, io.EOF) {
				break
			}

			if err != nil {
				t.Fatalf("after %d bytes and %v: %v", received, time.Since(d.started), err)
			}
		}

		if received != testFileSize {
			t.Errorf("received %d bytes, want %d", received, testFileSize)
		}

		if took := d.requireEnded(t, "").Sub(d.started); took < 10*testWriteTimeout {
			t.Errorf("it took %v, which proves nothing about a limit of %v", took, testWriteTimeout)
		}
	})
}

func TestAClientThatStoppedReadingIsDropped(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		d := deliver(t, nil)

		if took := d.requireEnded(t, "").Sub(d.started); took > 2*testWriteTimeout {
			t.Errorf("the server waited for %v", took)
		}

		if n, err := io.Copy(io.Discard, d.resp.Body); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("after the end the client got %d bytes and %v, want an end that is too early", n, err)
		}
	})
}

func TestAClientThatGoesAwayIsNoFailure(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		d := deliver(t, nil)
		_ = d.client.Close()
		d.requireEnded(t, "")
	})
}

func TestAFileThatCannotBeReadToItsEndIsAFailureWithoutItsName(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		d := deliver(t, &fs.PathError{Op: "read", Path: "Quizzaciously.mp4", Err: syscall.EIO})

		if _, err := io.Copy(io.Discard, d.resp.Body); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("the client got %v, want an end that is too early", err)
		}

		d.requireEnded(t, "input/output error")
	})
}
