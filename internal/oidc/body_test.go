package oidc_test

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

// bodyFailing is a transport whose answers for one path, the first times times, fail after their headers: they break
// off, or stall until the request's time limit.
type bodyFailing struct {
	path   string
	stall  bool
	times  int32
	failed atomic.Int32
	next   http.RoundTripper
}

func (b *bodyFailing) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := b.next.RoundTrip(req)
	if err != nil || req.URL.Path != b.path || b.failed.Load() >= b.times {
		return resp, err //nolint:wrapcheck // The test passes the answer on as it is.
	}

	b.failed.Add(1)

	_ = resp.Body.Close()
	resp.Body = io.NopCloser(readerFunc(func([]byte) (int, error) {
		if !b.stall {
			return 0, errors.New(marker)
		}

		<-req.Context().Done()

		return 0, req.Context().Err()
	}))

	return resp, nil
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// An answer whose body does not arrive is no answer: discovery and key sets are asked again, the exchange of a code is
// not, and either way the provider was unreachable, not wrong.
func TestAnAnswerThatFailsInItsBodyIsNoAnswer(t *testing.T) {
	t.Parallel()

	tries := map[fakeoidc.Endpoint]int32{
		fakeoidc.DiscoveryEndpoint: fetchTries,
		fakeoidc.JWKSEndpoint:      fetchTries,
		fakeoidc.TokenEndpoint:     1,
	}

	for path, want := range tries {
		for name, stall := range map[string]bool{"breaks off": false, "stalls": true} {
			t.Run(string(path)+" "+name, func(t *testing.T) {
				t.Parallel()

				failing := &bodyFailing{path: string(path), stall: stall, times: 100}
				options := []fixtureOption{withTransportAround(func(next http.RoundTripper) http.RoundTripper {
					failing.next = next

					return failing
				})}

				if stall {
					withHang, _ := withHungCall(path)
					options = append(options, withHang)
				}

				f := newFixture(t, options...)

				err := signInThrough(t, f)
				if !errors.Is(err, oidc.ErrProviderUnreachable) {
					t.Fatalf("error = %v, want ErrProviderUnreachable", err)
				}

				if n := failing.failed.Load(); n != want {
					t.Errorf("%s answered %d times, want %d", path, n, want)
				}

				if strings.Contains(err.Error(), marker) || f.logs.Contains(marker) {
					t.Errorf("the failure is quoted: %v\n%s", err, f.logs.String())
				}
			})
		}
	}
}

func TestAnAnswerThatFailsInItsBodyOnceIsAskedAgain(t *testing.T) {
	t.Parallel()

	for _, path := range []fakeoidc.Endpoint{fakeoidc.DiscoveryEndpoint, fakeoidc.JWKSEndpoint} {
		t.Run(string(path), func(t *testing.T) {
			t.Parallel()

			failing := &bodyFailing{path: string(path), times: 1}
			f := newFixture(t, withTransportAround(func(next http.RoundTripper) http.RoundTripper {
				failing.next = next

				return failing
			}))

			if err := signInThrough(t, f); err != nil {
				t.Fatalf("sign-in: %v", err)
			}

			if n := f.fake.Requests(path); n != 2 {
				t.Errorf("%s requested %d times, want 2", path, n)
			}
		})
	}
}
