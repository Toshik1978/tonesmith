package main

import (
	"context"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	publicURL      = "https://tonesmith.example.com"
	setupLinkStart = publicURL + "/link#"
)

// executeAdmin runs the admin subcommand with the variables of env set in the process and returns its exit code, stdout
// and stderr. The link that a successful setup-link or reset-link prints is the one secret the command returns by
// design: its token is allowed on that stdout and nowhere else.
func executeAdmin(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()

	setenv(t, env)

	stdout, stderr := testutil.NewOutputCapture(t, "stdout"), testutil.NewOutputCapture(t, "stderr")

	root := newRootCommand(buildinfo.Info{}, testAssets(), "")
	code := run(context.Background(), root, append([]string{"admin"}, args...), stdout, stderr)

	if len(args) > 0 && (args[0] == "setup-link" || args[0] == "reset-link") && code == exitOK {
		if _, token, found := strings.Cut(strings.TrimSpace(stdout.String()), "#"); found && token != "" {
			stdout.AllowReturned(t, token)
		}
	}

	return code, stdout.String(), stderr.String()
}

// openPool opens a pool on the database named by env, closed when the test ends.
func openPool(t *testing.T, env map[string]string) *pgxpool.Pool {
	t.Helper()

	pool, err := store.Open(context.Background(), env["TONESMITH_DATABASE_URL"], 2)
	if err != nil {
		t.Fatalf("opening the database: %v", err)
	}

	t.Cleanup(pool.Close)

	return pool
}

func linksOn(pool *pgxpool.Pool) *accounts.Links {
	return accounts.NewLinks(accounts.LinksConfig{
		DB: store.NewDB(pool), Admins: accounts.NewAdmins([]string{"admin@example.com"}),
		PublicURL: publicURL, Clock: clock.RealClock{}, Random: clock.RealRandom{},
	})
}

// tokenOf returns the token in the link that a successful command printed, after checking that stdout holds
// that link and a newline and nothing else.
func tokenOf(t *testing.T, stdout string) string {
	t.Helper()

	url := strings.TrimSuffix(stdout, "\n")
	if !strings.HasPrefix(url, setupLinkStart) || strings.Count(stdout, "\n") != 1 {
		t.Fatalf("stdout = %q, want exactly the link followed by a newline", stdout)
	}

	token := strings.TrimPrefix(url, setupLinkStart)
	if token == "" {
		t.Fatal("the link has no token")
	}

	return token
}

func TestAdminSetupLinkPrintsAWorkingLinkToStdoutOnly(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))
	env["TONESMITH_LOG_LEVEL"] = "debug"

	code, stdout, stderr := executeAdmin(t, env, "setup-link", "--email", "admin@example.com")
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	token := tokenOf(t, stdout)

	if strings.Contains(stderr, token) {
		t.Errorf("stderr contains the link token: %q", stderr)
	}

	link, err := linksOn(openPool(t, env)).InspectLink(context.Background(), token)
	if err != nil {
		t.Fatalf("the printed link is not open: %v", err)
	}

	if link.Purpose != accounts.PurposeSetup || link.Email != "admin@example.com" {
		t.Errorf("link = %+v, want a setup link for admin@example.com", link)
	}

	if left := time.Until(link.ExpiresAt); left < 23*time.Hour || left > 24*time.Hour {
		t.Errorf("the link expires in %v, want about 24 hours", left)
	}
}

func TestAdminSetupLinkRecordsTheEventAndNeverLogsTheLink(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))
	env["TONESMITH_LOG_LEVEL"] = "debug"

	code, stdout, stderr := executeAdmin(t, env, "setup-link", "--email", "admin@example.com")
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	token := strings.TrimPrefix(strings.TrimSpace(stdout), setupLinkStart)

	var kinds []string

	rows, err := openPool(t, env).Query(context.Background(), `SELECT kind FROM security_events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	for rows.Next() {
		var kind string
		if err = rows.Scan(&kind); err != nil {
			t.Fatal(err)
		}

		kinds = append(kinds, kind)
	}

	if len(kinds) != 1 || kinds[0] != "setup_link_issued" {
		t.Errorf("security events = %v, want [setup_link_issued]", kinds)
	}

	if strings.Contains(stderr, token) || strings.Contains(stderr, "/link#") {
		t.Errorf("the link leaked into the logs: %q", stderr)
	}
}

func TestAdminSetupLinkRevokesTheEarlierLink(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))

	_, first, _ := executeAdmin(t, env, "setup-link", "--email", "admin@example.com")
	_, second, _ := executeAdmin(t, env, "setup-link", "--email", "admin@example.com")

	links := linksOn(openPool(t, env))
	firstToken := strings.TrimPrefix(strings.TrimSpace(first), setupLinkStart)
	secondToken := strings.TrimPrefix(strings.TrimSpace(second), setupLinkStart)

	if _, err := links.InspectLink(context.Background(), firstToken); err == nil {
		t.Error("the earlier link is still open")
	}

	if _, err := links.InspectLink(context.Background(), secondToken); err != nil {
		t.Errorf("the new link is not open: %v", err)
	}
}

func TestAdminSetupLinkIgnoresTheCaseOfTheEmail(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))

	code, _, stderr := executeAdmin(t, env, "setup-link", "--email", "Admin@Example.com")
	if code != exitOK {
		t.Errorf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}
}

func TestAdminSetupLinkRefusesAnEmailThatIsNotAnAdministratorWithExitCode2(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))

	code, stdout, stderr := executeAdmin(t, env, "setup-link", "--email", "someone@example.com")

	if code != exitUsage {
		t.Errorf("exit code = %d, want 2", code)
	}

	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}

	if !strings.Contains(stderr, "email is not a configured administrator") {
		t.Errorf("stderr = %q, want the not-an-administrator message", stderr)
	}
}

func TestAdminSetupLinkRefusesAnExistingAccountWithExitCode1(t *testing.T) {
	env := migrateEnv(t, testutil.MigratedDatabase(t))

	err := dbq.New(openPool(t, env)).CreateUser(context.Background(), dbq.CreateUserParams{
		ID: uuid.NewV7(), Email: "admin@example.com", DisplayName: "Admin", CreatedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("creating the account: %v", err)
	}

	code, stdout, stderr := executeAdmin(t, env, "setup-link", "--email", "admin@example.com")

	if code != exitFailure {
		t.Errorf("exit code = %d, want 1", code)
	}

	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}

	if !strings.Contains(stderr, "an account with this email already exists") {
		t.Errorf("stderr = %q, want the account-exists message", stderr)
	}
}

func TestAdminSetupLinkRequiresAMigratedDatabase(t *testing.T) {
	env := migrateEnv(t, testutil.ScratchDatabase(t))

	code, stdout, stderr := executeAdmin(t, env, "setup-link", "--email", "admin@example.com")

	if code != exitFailure {
		t.Errorf("exit code = %d, want 1", code)
	}

	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}

	if !strings.Contains(stderr, "tonesmith migrate") {
		t.Errorf("stderr = %q, want a hint to run migrations", stderr)
	}

	// The command leaves migrating to the service and to `tonesmith migrate`.
	var migrated bool

	err := openPool(t, env).QueryRow(context.Background(),
		`SELECT to_regclass('goose_db_version') IS NOT NULL OR to_regclass('users') IS NOT NULL`).Scan(&migrated)
	if err != nil {
		t.Fatal(err)
	}

	if migrated {
		t.Error("the command migrated the database")
	}
}

func TestAdminSetupLinkFailsWithExitCode1WhenTheDatabaseIsUnreachable(t *testing.T) {
	code, stdout, stderr := executeAdmin(t, migrateEnv(t, unreachableDatabaseURL),
		"setup-link", "--email", "admin@example.com")

	if code != exitFailure {
		t.Errorf("exit code = %d, want 1", code)
	}

	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}

	if strings.Contains(stderr, "hunter2secret") {
		t.Errorf("stderr leaks the database password: %q", stderr)
	}
}

// A usage error stops the command before it loads the settings, so none are needed.
func TestAdminUsageErrorsExitWithCode2(t *testing.T) {
	t.Parallel()

	tests := map[string][]string{
		"no subcommand":       {},
		"unknown subcommand":  {"frobnicate"},
		"missing email":       {"setup-link"},
		"empty email":         {"setup-link", "--email", ""},
		"extra argument":      {"setup-link", "--email", "admin@example.com", "extra"},
		"unknown flag":        {"setup-link", "--email", "admin@example.com", "--bogus"},
		"reset without email": {"reset-link"},
		"enable extra":        {"enable-password-sign-in", "extra"},
		"enable with email":   {"enable-password-sign-in", "--email", "member@example.com"},
		"remove no email":     {"remove-authenticator"},
		"remove empty email":  {"remove-authenticator", "--email", ""},
		"remove extra":        {"remove-authenticator", "--email", "member@example.com", "extra"},
		"reset empty email":   {"reset-link", "--email", ""},
		"reset extra":         {"reset-link", "--email", "member@example.com", "extra"},
	}

	for name, args := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			code, stdout, stderr := executeAdmin(t, nil, args...)

			if code != exitUsage {
				t.Errorf("exit code = %d, want 2 (stderr %q)", code, stderr)
			}

			if stdout != "" || stderr == "" {
				t.Errorf("stdout = %q, stderr = %q, want only an error on stderr", stdout, stderr)
			}
		})
	}
}

func TestAdminReportsConfigurationProblemsWithExitCode2(t *testing.T) {
	code, _, stderr := executeAdmin(t, noSettings(), "setup-link", "--email", "admin@example.com")

	if code != exitUsage {
		t.Errorf("exit code = %d, want 2", code)
	}

	if !strings.Contains(stderr, "DATABASE_URL") {
		t.Errorf("stderr does not mention the missing configuration: %q", stderr)
	}
}
