package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/joho/godotenv"

	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// setenv sets the variables of env in the process for the rest of the test, which then cannot run in parallel. An empty
// env sets nothing, so a parallel test may pass nil to a helper that calls setenv.
func setenv(t *testing.T, env map[string]string) {
	t.Helper()

	for name, value := range env {
		t.Setenv(name, value)
	}
}

// unsetenv removes the variable name from the process for the rest of the test.
func unsetenv(t *testing.T, name string) {
	t.Helper()

	t.Setenv(name, "") // puts back what the process had when the test ends
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}

// noSettings is an environment without the settings that the service requires: an empty variable counts as unset, and
// setting them empty hides any that the process of the tests may have.
func noSettings() map[string]string {
	return map[string]string{
		"TONESMITH_DATABASE_URL": "",
		"TONESMITH_PUBLIC_URL":   "",

		"TONESMITH_ENCRYPTION_KEYS": "",
		"TONESMITH_ADMIN_EMAILS":    "",
	}
}

// writeDotenv writes content to a .env file in a directory of its own and returns its path.
func writeDotenv(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	return path
}

func TestDotenvFileAddsWhatTheProcessDoesNotHave(t *testing.T) {
	path := writeDotenv(t, "TONESMITH_A=file\nTONESMITH_B=file\nTONESMITH_C=file\n")

	setenv(t, map[string]string{"TONESMITH_A": "process", "TONESMITH_B": ""})
	unsetenv(t, "TONESMITH_C")

	if err := loadDotenv(path); err != nil {
		t.Fatalf("loadDotenv: %v", err)
	}

	for name, want := range map[string]string{"TONESMITH_A": "process", "TONESMITH_B": "", "TONESMITH_C": "file"} {
		if got, set := os.LookupEnv(name); !set || got != want {
			t.Errorf(
				"%s = %q (set %v), want %q: the process wins, even when its variable is empty",
				name,
				got,
				set,
				want,
			)
		}
	}
}

func TestDotenvFileThatIsMissingIsNormal(t *testing.T) {
	t.Parallel()

	for _, path := range []string{filepath.Join(t.TempDir(), ".env"), ""} {
		if err := loadDotenv(path); err != nil {
			t.Errorf("loadDotenv(%q) = %v, want nil for no file", path, err)
		}
	}
}

func TestDotenvFileThatIsMalformedIsRefused(t *testing.T) {
	t.Parallel()

	for name, content := range map[string]string{
		"a line without a value": "TONESMITH_A=1\nhunter2-secret\nB=2\n",
		"an unterminated quote":  "A=\"hunter2-secret\n",
	} {
		path := writeDotenv(t, content)

		err := loadDotenv(path)
		if err == nil {
			t.Errorf("%s: no error", name)

			continue
		}

		if want := "the file " + path + " is not valid: it must hold NAME=value lines"; err.Error() != want {
			t.Errorf("%s: error = %q, want %q, which quotes nothing of the file", name, err, want)
		}
	}
}

func TestDotenvFileThatCannotBeReadIsRefused(t *testing.T) {
	t.Parallel()

	// A container runtime creates a directory when it mounts a file that does not exist.
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}

	err := loadDotenv(path)
	if err == nil || !strings.HasPrefix(err.Error(), "the file "+path+" cannot be read: ") {
		t.Errorf("error = %v, want one that names %s instead of starting as if there were no file", err, path)
	}
}

func TestMalformedDotenvFileIsAConfigurationError(t *testing.T) {
	t.Parallel()

	path := writeDotenv(t, "hunter2-secret\n")

	execute := func(args ...string) (int, *testutil.OutputCapture, *testutil.OutputCapture) {
		stdout, stderr := testutil.NewOutputCapture(t, "stdout"), testutil.NewOutputCapture(t, "stderr")
		root := newRootCommand(buildinfo.Info{Version: "1.2.3"}, testAssets(), path)

		return run(context.Background(), root, args, stdout, stderr), stdout, stderr
	}

	for _, args := range [][]string{
		{"serve"},
		{"migrate"},
		{"healthcheck"},
	} {
		code, stdout, stderr := execute(args...)
		if code != exitUsage {
			t.Errorf("%v: exit code = %d, want 2", args, code)
		}

		if !strings.Contains(stderr.String(), path) {
			t.Errorf("%v: stderr %q does not name %s", args, stderr.String(), path)
		}

		if strings.Contains(stderr.String()+stdout.String(), "hunter2") {
			t.Errorf("%v: the output quotes the file", args)
		}
	}

	if code, _, stderr := execute("version"); code != exitOK {
		t.Errorf("version: exit code = %d, want 0 (stderr %q)", code, stderr.String())
	}
}

func TestExampleEnvironmentIsValid(t *testing.T) {
	const path = "../../.env.example"

	variables, err := godotenv.Read(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}

	for name := range variables {
		unsetenv(t, name)
	}

	if err = loadDotenv(path); err != nil {
		t.Fatalf("loadDotenv: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	got := [...]string{cfg.DatabaseURL.Reveal(), cfg.PublicURL, cfg.ListenAddr, cfg.MetricsAddr}
	want := [...]string{
		"postgres://tonesmith:tonesmith@127.0.0.1:5434/tonesmith?sslmode=disable",
		"http://localhost:5183", "127.0.0.1:8180", "127.0.0.1:9190",
	}

	if !cfg.Dev || got != want {
		t.Errorf("config = dev %v, database, public URL, listen and metrics %q; want the development values %q",
			cfg.Dev, got, want)
	}

	if len(cfg.EncryptionKeys) != 1 || !slices.Equal(cfg.AdminEmails, []string{"admin@example.com"}) {
		t.Errorf("config = %d encryption keys, administrators %q; want one key and admin@example.com",
			len(cfg.EncryptionKeys), cfg.AdminEmails)
	}
}
