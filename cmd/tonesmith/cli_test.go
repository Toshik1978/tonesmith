package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// executeWith runs the command line with the .env file at dotenv, none for "".
func executeWith(t *testing.T, info buildinfo.Info, dotenv string, args ...string) (int, string, string) {
	t.Helper()

	stdout, stderr := testutil.NewOutputCapture(t, "stdout"), testutil.NewOutputCapture(t, "stderr")

	code := run(context.Background(), newRootCommand(info, testAssets(), dotenv), args, stdout, stderr)

	return code, stdout.String(), stderr.String()
}

// execute runs the command line without a .env file, so its settings are the variables of the process, which a test
// sets with setenv.
func execute(t *testing.T, info buildinfo.Info, args ...string) (int, string, string) {
	t.Helper()

	return executeWith(t, info, "", args...)
}

// The root loads the configuration, once, before one of these commands runs, and for no other command.
func TestOnlyTheCommandsThatNeedSettingsLoadThem(t *testing.T) {
	t.Parallel()

	want := []string{
		"tonesmith admin enable-password-sign-in",
		"tonesmith admin remove-authenticator",
		"tonesmith admin reset-link",
		"tonesmith admin setup-link",
		"tonesmith healthcheck",
		"tonesmith migrate",
		"tonesmith serve",
	}

	var got []string

	var walk func(*cobra.Command)

	walk = func(cmd *cobra.Command) {
		if _, marked := cmd.Annotations[needsSettings]; marked {
			got = append(got, cmd.CommandPath())
		}

		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}

	walk(newRootCommand(buildinfo.Info{}, testAssets(), ""))

	if !slices.Equal(got, want) {
		t.Errorf("commands that load the settings = %v, want %v", got, want)
	}
}

// A command that needs no settings runs whatever they are.
func TestCommandsThatNeedNoSettingsIgnoreThem(t *testing.T) {
	setenv(t, map[string]string{"TONESMITH_SHUTDOWN_TIMEOUT": "soon"})

	for _, args := range [][]string{{"version"}, {"help"}, {"serve", "--help"}} {
		if code, _, stderr := execute(t, buildinfo.Info{}, args...); code != exitOK {
			t.Errorf("%q: exit code %d, stderr %q; want 0", args, code, stderr)
		}
	}
}

func TestVersionPrintsBuildMetadata(t *testing.T) {
	t.Parallel()

	info := buildinfo.Info{Version: "1.2.3", Commit: "abc123", BuildTime: "2026-01-02T03:04:05Z"}

	code, stdout, stderr := execute(t, info, "version")

	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	for _, want := range []string{"1.2.3", "abc123", "2026-01-02T03:04:05Z"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout %q does not contain %q", stdout, want)
		}
	}

	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
}

func TestVersionRejectsExtraArguments(t *testing.T) {
	t.Parallel()

	code, stdout, stderr := execute(t, buildinfo.Info{}, "version", "extra")

	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}

	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}

	if !strings.Contains(stderr, "extra") {
		t.Errorf("stderr %q does not mention the unexpected argument", stderr)
	}
}

func TestHelpListsEveryCommand(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}} {
		code, stdout, stderr := execute(t, buildinfo.Info{}, args...)

		if code != exitOK || stderr != "" {
			t.Errorf("%q: exit code %d, stderr %q; want 0 and nothing", args, code, stderr)
		}

		for _, want := range []string{"admin", "healthcheck", "migrate", "serve", "version"} {
			if !strings.Contains(stdout, "\n  "+want+" ") {
				t.Errorf("%q does not list %s:\n%s", args, want, stdout)
			}
		}
	}
}

func TestHelpForACommandNamesItsOperations(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"help", "admin"}, {"admin", "--help"}} {
		code, stdout, stderr := execute(t, buildinfo.Info{}, args...)

		if code != exitOK || stderr != "" {
			t.Errorf("%q: exit code %d, stderr %q; want 0 and nothing", args, code, stderr)
		}

		for _, want := range []string{"enable-password-sign-in", "reset-link", "setup-link"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("%q does not name %s:\n%s", args, want, stdout)
			}
		}
	}
}

// Help is not a command that needs settings: it never reads the environment, so a .env file that cannot be read
// does not stop it.
func TestHelpNeverReadsTheEnvironment(t *testing.T) {
	t.Parallel()

	malformed := writeDotenv(t, "this is not a setting\n")

	for _, args := range [][]string{
		{"help"},
		{"--help"},
		{"-h"},
		{"help", "serve"},
		{"serve", "--help"},
		{"migrate", "-h"},
		{"admin", "--help"},
		{"admin", "setup-link", "-h"},
		{"admin", "reset-link", "-h"},
		{"admin", "enable-password-sign-in", "-h"},
	} {
		code, stdout, stderr := executeWith(t, buildinfo.Info{}, malformed, args...)

		if code != exitOK || stderr != "" || !strings.Contains(stdout, "Usage:") {
			t.Errorf("%q: got (%d, %q, %q), want exit code 0, the usage on stdout and nothing on stderr",
				args, code, stdout, stderr)
		}
	}
}

func TestHelpForEveryLevelOfTheTreeExitsWithCode0(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"help"},
		{"help", "serve"},
		{"help", "help"},
	} {
		code, stdout, stderr := execute(t, buildinfo.Info{}, args...)

		if code != exitOK || stderr != "" || !strings.Contains(stdout, "Usage:") {
			t.Errorf("%q: got (%d, %q, %q), want exit code 0, the usage on stdout and nothing on stderr",
				args, code, stdout, stderr)
		}
	}
}

// An unknown topic is an unknown command, at whatever level of the tree it is asked for.
func TestHelpForAnUnknownTopicExitsWithCode2(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		args []string
		word string
	}{
		"top level":                   {[]string{"help", "frobnicate"}, "frobnicate"},
		"under a command without any": {[]string{"help", "serve", "extra"}, "extra"},
		"under help":                  {[]string{"help", "help", "extra"}, "extra"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			code, stdout, stderr := execute(t, buildinfo.Info{}, test.args...)

			if code != exitUsage || stdout != "" {
				t.Errorf("got exit code %d and stdout %q, want 2 and nothing", code, stdout)
			}

			want := `tonesmith help: unknown help topic "` + test.word + `"`
			if !strings.HasPrefix(stderr, want) || !strings.Contains(stderr, "Usage:") {
				t.Errorf("stderr %q, want it to start with %q and to hold the usage", stderr, want)
			}
		})
	}
}

func TestUsageErrorsExitWithCode2(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		args   []string
		prefix string
	}{
		"unknown command": {[]string{"frobnicate"}, `tonesmith: unknown command "frobnicate"`},
		"unknown flag":    {[]string{"--bogus"}, "tonesmith: unknown flag: --bogus"},
		"extra argument":  {[]string{"serve", "extra"}, "tonesmith serve: "},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			code, stdout, stderr := execute(t, buildinfo.Info{}, test.args...)

			if code != exitUsage || stdout != "" {
				t.Errorf("got exit code %d and stdout %q, want 2 and nothing", code, stdout)
			}

			if !strings.HasPrefix(stderr, test.prefix) || !strings.Contains(stderr, "Usage:") {
				t.Errorf("stderr %q, want it to start with %q and to hold the usage", stderr, test.prefix)
			}
		})
	}
}

func TestServeIsTheDefaultSubcommand(t *testing.T) {
	setenv(t, noSettings())

	// Without configuration, serve stops at the configuration error, which names the subcommand that ran.
	code, stdout, stderr := execute(t, buildinfo.Info{})
	wantCode, wantOut, wantErr := execute(t, buildinfo.Info{}, "serve")

	if code != wantCode || stdout != wantOut || stderr != wantErr {
		t.Errorf("got (%d, %q, %q), want same as serve (%d, %q, %q)", code, stdout, stderr, wantCode, wantOut, wantErr)
	}

	if code != exitUsage || !strings.Contains(stderr, "tonesmith serve:") {
		t.Errorf("got exit code %d and stderr %q, want a configuration error of serve", code, stderr)
	}
}

// Settings come from the environment only, so no subcommand takes a configuration file.
func TestNoSubcommandTakesAConfigurationFile(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"serve"}, {"migrate"}, {"healthcheck"}, {"admin", "setup-link", "--email", "admin@example.com"},
	} {
		code, _, stderr := execute(t, buildinfo.Info{}, append(args, "--config", "/etc/tonesmith.yaml")...)

		if code != exitUsage || !strings.Contains(stderr, "unknown flag: --config") {
			t.Errorf("%v --config: got (%d, %q), want an unknown flag and exit code 2", args, code, stderr)
		}
	}
}
