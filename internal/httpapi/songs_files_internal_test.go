package httpapi

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
)

// The tests in this file prove how long a file may take to arrive (004/FR-018): as long as it needs, while a client
// that stopped sending is dropped. Time passes at once in them, as in those of the files that are sent.

const testReadTimeout = 30 * time.Second

// receive has a server with the timeouts of the service take a file of 10 bytes, and returns the client's end of the
// connection, what the operation read, and what ends the context of the server. The operation takes long after that, as
// writing to a slow disk does.
func receive(t *testing.T, operationID string) (client net.Conn, received chan error, stop context.CancelFunc) {
	t.Helper()

	received = make(chan error, 1)
	operation := func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, request any) (any, error) {
		var body io.Reader

		switch file := request.(type) {
		case gen.SendSongUploadPartRequestObject:
			body = file.Body
		case gen.ReadSongFileFactsRequestObject:
			body = file.Body
		default:
			t.Errorf("request = %T", request)

			return nil, nil //nolint:nilnil // The test has failed.
		}

		_, err := io.ReadAll(body)
		if err == nil {
			time.Sleep(2 * testWriteTimeout)

			err = ctx.Err()
		}

		received <- err

		return nil, nil //nolint:nilnil // Nobody looks at the answer of the operation.
	}

	ctx, stop := context.WithCancel(t.Context())
	server := &http.Server{
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: testReadTimeout, WriteTimeout: testWriteTimeout,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request any = gen.SendSongUploadPartRequestObject{Body: r.Body}
			if operationID == operationFileFacts {
				request = gen.ReadSongFileFactsRequestObject{Body: r.Body}
			}

			_, _ = receiveFile(operation, operationID)(r.Context(), w, r, request)

			w.WriteHeader(http.StatusCreated)
		}),
	}
	listener := &oneConnection{accepted: make(chan net.Conn, 1), closed: make(chan struct{})}

	go func() { _ = server.Serve(listener) }()

	client, accepted := net.Pipe()
	listener.accepted <- accepted

	t.Cleanup(func() {
		stop()

		_ = client.Close()
		_ = server.Close()

		time.Sleep(time.Second) // The server takes a moment to end a connection.
	})

	send(t, client, "POST / HTTP/1.1\r\nHost: example.com\r\nContent-Length: 10\r\n\r\n")

	return client, received, stop
}

func send(t *testing.T, client io.Writer, text string) {
	t.Helper()

	if _, err := io.WriteString(client, text); err != nil {
		t.Fatalf("sending %q: %v", text, err)
	}
}

func TestASlowClientSendsAWholeFile(t *testing.T) {
	t.Parallel()

	for _, operationID := range []string{operationSendPart, operationFileFacts} {
		t.Run(operationID, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				client, received, _ := receive(t, operationID)

				for range 10 {
					time.Sleep(testReadTimeout / 2)
					send(t, client, "a")
				}

				if err := <-received; err != nil {
					t.Errorf("receiving a slow file: %v", err)
				}

				resp, err := http.ReadResponse(bufio.NewReader(client), nil)
				if err != nil {
					t.Fatalf("reading the answer: %v", err)
				}

				if _ = resp.Body.Close(); resp.StatusCode != http.StatusCreated {
					t.Errorf("status = %d, want 201", resp.StatusCode)
				}
			})
		})
	}
}

func TestAClientThatStoppedSendingIsDropped(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client, received, _ := receive(t, operationSendPart)
		send(t, client, "aaa")

		started := time.Now()

		if err := <-received; !errors.Is(err, errFileNotReceived) {
			t.Errorf("receiving half a file: %v, want errFileNotReceived", err)
		}

		if took := time.Since(started); took > 2*testReadTimeout {
			t.Errorf("the server waited for %v", took)
		}
	})
}

// The end of the context, as when the client goes away, ends a wait at once. A service that stops does not end it.
func TestAFileThatComesInEndsWithItsContext(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client, received, stop := receive(t, operationSendPart)
		send(t, client, "aaa")
		synctest.Wait()

		started := time.Now()

		stop()

		if err := <-received; !errors.Is(err, errFileNotReceived) {
			t.Errorf("receiving while the service stops: %v, want errFileNotReceived", err)
		}

		if took := time.Since(started); took > 0 {
			t.Errorf("the server waited for %v", took)
		}
	})
}
