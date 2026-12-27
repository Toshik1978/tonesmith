package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	serveWaitTimeout     = 15 * time.Second
	serveShutdownTimeout = 2 * time.Second
)

// serveEnv returns a valid configuration for databaseURL whose listeners use free loopback ports.
func serveEnv(t *testing.T, databaseURL string) map[string]string {
	t.Helper()

	env := migrateEnv(t, databaseURL)
	env["TONESMITH_LISTEN_ADDR"] = "127.0.0.1:0"
	env["TONESMITH_METRICS_ADDR"] = "127.0.0.1:0"
	env["TONESMITH_SHUTDOWN_TIMEOUT"] = serveShutdownTimeout.String()

	return env
}

// testAssetsMarker is the text of the web app that the serve tests serve, which does not depend on a built
// web/dist.
const testAssetsMarker = "tonesmith test web app"

func testAssets() fstest.MapFS {
	return fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>" + testAssetsMarker + "</title>")}}
}

// runServe runs the serve subcommand with args and the variables of env set in the process until ctx is cancelled and
// returns its exit code on done.
func runServe(
	ctx context.Context, t *testing.T, env map[string]string, args []string, stdout, stderr io.Writer,
) <-chan int {
	t.Helper()

	setenv(t, env)

	done := make(chan int, 1)

	go func() {
		root := newRootCommand(buildinfo.Info{Version: "1.2.3"}, testAssets(), "")
		done <- run(ctx, root, append([]string{"serve"}, args...), stdout, stderr)
	}()

	return done
}

func executeServe(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), serveWaitTimeout)
	defer cancel()

	stdout, stderr := testutil.NewOutputCapture(t, "stdout"), testutil.NewOutputCapture(t, "stderr")

	select {
	case code := <-runServe(ctx, t, env, args, stdout, stderr):
		return code, stdout.String(), stderr.String()
	case <-ctx.Done():
		t.Fatalf("serve did not exit; it should not have started\nstdout: %s", stdout.String())

		return 0, "", ""
	}
}

// publicAddr waits for the log entry of the public listener in stdout and returns its address.
func publicAddr(t *testing.T, stdout *testutil.OutputCapture, done <-chan int) string {
	t.Helper()

	deadline := time.Now().Add(serveWaitTimeout)

	for time.Now().Before(deadline) {
		scanner := bufio.NewScanner(strings.NewReader(stdout.String()))
		for scanner.Scan() {
			var entry struct {
				Msg  string `json:"msg"`
				Addr string `json:"addr"`
			}

			if json.Unmarshal(scanner.Bytes(), &entry) == nil && entry.Msg == "public listener started" {
				return entry.Addr
			}
		}

		select {
		case code := <-done:
			t.Fatalf("serve exited with %d before listening\nstdout: %s", code, stdout.String())
		case <-time.After(20 * time.Millisecond):
		}
	}

	t.Fatalf("serve did not start listening\nstdout: %s", stdout.String())

	return ""
}

func TestServeMigratesServesTheAppAndStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stdout, stderr := testutil.NewOutputCapture(t, "stdout"), testutil.NewOutputCapture(t, "stderr")

	done := runServe(ctx, t, serveEnv(t, testutil.ScratchDatabase(t)), nil, stdout, stderr)
	base := "http://" + publicAddr(t, stdout, done)

	if status, _ := testutil.Fetch(t, http.MethodGet, base+"/healthz/ready"); status != http.StatusOK {
		t.Errorf("readiness status = %d, want 200", status)
	}

	// The service answers only the host of its public URL, which a reverse proxy passes on.
	status, body := testutil.FetchAt(t, http.MethodGet, base+"/", "tonesmith.example.com")
	if status != http.StatusOK || !strings.Contains(body, testAssetsMarker) {
		t.Errorf("GET / = %d %q, want the web app's index.html", status, body)
	}

	if !strings.Contains(stdout.String(), `"msg":"migration applied"`) {
		t.Errorf("serve did not migrate the empty database:\n%s", stdout.String())
	}

	begin := time.Now()

	cancel()

	select {
	case code := <-done:
		if code != exitOK {
			t.Errorf("exit code = %d, want 0 (stderr %q)", code, stderr.String())
		}
	case <-time.After(serveWaitTimeout):
		t.Fatal("serve did not exit after cancellation")
	}

	if took := time.Since(begin); took > serveShutdownTimeout {
		t.Errorf("stopping took %v, want at most SHUTDOWN_TIMEOUT %v", took, serveShutdownTimeout)
	}

	if stderr.String() != "" {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}

func TestServeReportsEveryConfigurationProblemWithExitCode2(t *testing.T) {
	env := noSettings()
	env["TONESMITH_SHUTDOWN_TIMEOUT"] = "soon"

	code, stdout, stderr := executeServe(t, env)

	if code != exitUsage {
		t.Errorf("exit code = %d, want 2", code)
	}

	for _, name := range []string{"DATABASE_URL", "PUBLIC_URL", "ENCRYPTION_KEYS", "ADMIN_EMAILS", "SHUTDOWN_TIMEOUT"} {
		if !strings.Contains(stderr, name) {
			t.Errorf("stderr does not mention %s: %q", name, stderr)
		}
	}

	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}
}

func TestServeRejectsUnexpectedArguments(t *testing.T) {
	t.Parallel()

	code, _, stderr := executeServe(t, nil, "extra")

	if code != exitUsage {
		t.Errorf("exit code = %d, want 2", code)
	}

	if !strings.Contains(stderr, "extra") {
		t.Errorf("stderr does not mention the argument: %q", stderr)
	}
}

func TestServeFailsWithExitCode1WhenTheDatabaseIsUnreachable(t *testing.T) {
	code, stdout, stderr := executeServe(t, serveEnv(t, unreachableDatabaseURL))

	if code != exitFailure {
		t.Errorf("exit code = %d, want 1", code)
	}

	if !strings.Contains(stderr, "connecting to the database") {
		t.Errorf("stderr does not explain the failure: %q", stderr)
	}

	if strings.Contains(stdout+stderr, "hunter2secret") {
		t.Errorf("output leaks the database password: %q %q", stdout, stderr)
	}
}
