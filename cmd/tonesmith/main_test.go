package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// buildBinary builds the real binary into a temporary directory and returns its path.
func buildBinary(t *testing.T, ldflags string) string {
	t.Helper()

	bin := filepath.Join(t.TempDir(), "tonesmith")

	build := exec.CommandContext(t.Context(), "go", "build", "-ldflags", ldflags, "-o", bin, ".")
	build.Env = append(build.Environ(), "CGO_ENABLED=0")

	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	return bin
}

// TestBinaryReportsInjectedBuildMetadata builds the real binary with -ldflags -X
// and checks that `tonesmith version` reports what was injected.
func TestBinaryReportsInjectedBuildMetadata(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary; skipped in short mode")
	}

	pkg := "github.com/Toshik1978/tonesmith/internal/buildinfo"
	ldflags := "-X " + pkg + ".Version=9.8.7 -X " + pkg + ".Commit=deadbeef -X " + pkg + ".BuildTime=2026-05-06T07:08:09Z"
	bin := buildBinary(t, ldflags)

	stdout, stderr := testutil.NewOutputCapture(t, "stdout"), testutil.NewOutputCapture(t, "stderr")

	cmd := exec.CommandContext(t.Context(), bin, "version")
	cmd.Dir = t.TempDir()
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		t.Fatalf("tonesmith version: %v\n%s", err, stderr.String())
	}

	for _, want := range []string{"9.8.7", "deadbeef", "2026-05-06T07:08:09Z"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q does not contain %q", stdout.String(), want)
		}
	}
}

// TestBinaryReadsTheDotenvFileOfItsWorkingDirectory starts the real binary without environment variables in a
// directory whose .env file holds an invalid setting. The complaint about that setting proves that main reads the
// file of the working directory.
func TestBinaryReadsTheDotenvFileOfItsWorkingDirectory(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary; skipped in short mode")
	}

	bin := buildBinary(t, "")
	dir := t.TempDir()

	dotenv := []byte("TONESMITH_SHUTDOWN_TIMEOUT=soon\n")

	if err := os.WriteFile(filepath.Join(dir, ".env"), dotenv, 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr := testutil.NewOutputCapture(t, "stdout"), testutil.NewOutputCapture(t, "stderr")

	cmd := exec.CommandContext(t.Context(), bin, "serve")
	cmd.Dir = dir
	cmd.Env = []string{}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	var exit *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != exitUsage {
		t.Fatalf("tonesmith serve: %v, want exit code 2\n%s", err, stderr.String())
	}

	if !strings.Contains(stderr.String(), "SHUTDOWN_TIMEOUT") {
		t.Errorf("stderr %q does not complain about the setting of the .env file", stderr.String())
	}
}
