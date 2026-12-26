package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/buildinfo"
)

// healthcheckEnv returns a valid configuration of the service that listens on addr.
func healthcheckEnv(t *testing.T, addr string) map[string]string {
	t.Helper()

	env := migrateEnv(t, unreachableDatabaseURL)
	env["TONESMITH_LISTEN_ADDR"] = addr

	return env
}

// healthcheckWith runs the healthcheck command with a valid configuration whose listen address is addr.
func healthcheckWith(t *testing.T, addr string, args ...string) (int, string, string) {
	t.Helper()

	setenv(t, healthcheckEnv(t, addr))

	return execute(t, buildinfo.Info{}, append([]string{"healthcheck"}, args...)...)
}

func TestHealthcheckExitsZeroForAHealthyService(t *testing.T) {
	paths := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths <- r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	code, stdout, stderr := healthcheckWith(t, server.Listener.Addr().String())

	if code != exitOK || stdout != "" || stderr != "" {
		t.Errorf("got (%d, %q, %q), want exit code 0 and no output", code, stdout, stderr)
	}

	select {
	case got := <-paths:
		if got != "/healthz/live" {
			t.Errorf("probed %q, want /healthz/live", got)
		}
	default:
		t.Error("the service was not probed")
	}
}

// A listener on every interface is asked on 127.0.0.1, also an IPv6 one ([::]): in a container without IPv6 such a
// listener serves IPv4 alone, and ::1 does not answer. The server of the test listens on 127.0.0.1 alone, like it.
func TestHealthcheckReachesAServiceOnAllInterfaces(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(server.Close)

	_, port, _ := net.SplitHostPort(server.Listener.Addr().String())

	for _, addr := range []string{":" + port, "0.0.0.0:" + port, "[::]:" + port, "[0:0::0]:" + port} {
		if code, _, stderr := healthcheckWith(t, addr); code != exitOK {
			t.Errorf("listen address %q: exit code %d, stderr %q; want 0", addr, code, stderr)
		}
	}
}

func TestHealthcheckExitsOneWhenNothingListens(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr := listener.Addr().String()
	_ = listener.Close()

	code, stdout, stderr := healthcheckWith(t, addr)

	if code != exitFailure || stdout != "" {
		t.Errorf("got (%d, %q), want exit code 1 and nothing on stdout", code, stdout)
	}

	if !strings.HasPrefix(stderr, "tonesmith healthcheck: ") || strings.Contains(stderr, "Usage:") {
		t.Errorf("stderr %q, want the reason after \"tonesmith healthcheck: \" and no usage", stderr)
	}
}

func TestHealthcheckExitsOneForAnUnhealthyAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)

	if code, _, stderr := healthcheckWith(t, server.Listener.Addr().String()); code != exitFailure {
		t.Errorf("exit code = %d, want 1 (stderr %q)", code, stderr)
	}
}

func TestHealthcheckExitsOneWhenTheServiceDoesNotAnswerInTime(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { <-release }))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	started := time.Now()
	code, _, stderr := healthcheckWith(t, server.Listener.Addr().String(), "--timeout", "200ms")

	if code != exitFailure {
		t.Errorf("exit code = %d, want 1 (stderr %q)", code, stderr)
	}

	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Errorf("took %s, want about the 200ms timeout", elapsed)
	}
}

// The probe loads the configuration like the service: in the container it has the same environment and secret files.
func TestHealthcheckRefusesAnInvalidConfiguration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(server.Close)

	env := healthcheckEnv(t, server.Listener.Addr().String())
	env["TONESMITH_DATABASE_URL"] = ""
	setenv(t, env)

	code, stdout, stderr := execute(t, buildinfo.Info{}, "healthcheck")
	if code != exitUsage || stdout != "" || !strings.Contains(stderr, "DATABASE_URL") {
		t.Errorf("got (%d, %q, %q), want exit code 2 and a complaint about DATABASE_URL", code, stdout, stderr)
	}
}

func TestHealthcheckDefaultsToPort8080(t *testing.T) {
	// Nothing is expected on 8080 here; what counts is that an unset address is valid, so the answer is a failed
	// probe (1) or a healthy one (0), never a configuration error (2).
	code, _, stderr := healthcheckWith(t, "", "--timeout", "200ms")
	if code == exitUsage {
		t.Errorf("exit code 2 for the default address, stderr %q", stderr)
	}
}

func TestHealthcheckRejectsAnInvalidListenAddress(t *testing.T) {
	code, stdout, stderr := healthcheckWith(t, "not-an-address")

	if code != exitUsage || stdout != "" || !strings.Contains(stderr, "LISTEN_ADDR") {
		t.Errorf("got (%d, %q, %q), want exit code 2 and a complaint about LISTEN_ADDR", code, stdout, stderr)
	}
}

func TestHealthcheckRejectsAnArgument(t *testing.T) {
	t.Parallel()

	if code, _, _ := execute(t, buildinfo.Info{}, "healthcheck", "extra"); code != exitUsage {
		t.Errorf("exit code = %d, want 2", code)
	}
}
