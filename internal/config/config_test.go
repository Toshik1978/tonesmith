package config_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/config"
)

const (
	dbPassword = "s3cr3t-db-password"
	dbURL      = "postgres://tonesmith:" + dbPassword + "@db.example.com/tonesmith"
)

// keyB64 returns the base64 encoding of 32 bytes that all hold fill.
func keyB64(fill byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, config.EncryptionKeyLength))
}

// minimalEnv returns the four required variables, without the prefix.
func minimalEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":    dbURL,
		"PUBLIC_URL":      "https://tonesmith.example.com",
		"ENCRYPTION_KEYS": "k1:" + keyB64(1),
		"ADMIN_EMAILS":    "admin@example.com",
	}
}

// with returns a copy of minimalEnv with the name/value pairs kv set; a value "-" removes the variable.
func with(kv ...string) map[string]string {
	env := minimalEnv()

	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "-" {
			delete(env, kv[i])
		} else {
			env[kv[i]] = kv[i+1]
		}
	}

	return env
}

// load loads the configuration from env, whose names it prefixes with TONESMITH_, and not from the environment of the
// process.
func load(env map[string]string) (config.Config, error) {
	environ := make([]string, 0, len(env))
	for name, value := range env {
		environ = append(environ, "TONESMITH_"+name+"="+value)
	}

	return config.LoadEnviron(environ) //nolint:wrapcheck // test helper
}

func mustLoad(t *testing.T, env map[string]string) config.Config {
	t.Helper()

	cfg, err := load(env)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	return cfg
}

// loadError loads env and returns the text of the error, failing the test when there is none.
func loadError(t *testing.T, env map[string]string) string {
	t.Helper()

	_, err := load(env)
	if err == nil {
		t.Fatal("Load() error = nil, want an error")
	}

	return err.Error()
}

// writeFile writes content to a new file and returns its path.
func writeFile(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "value")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestLoadAppliesDefaults(t *testing.T) {
	t.Parallel()

	want := config.Config{
		DatabaseURL:            dbURL,
		PublicURL:              "https://tonesmith.example.com",
		EncryptionKeys:         []config.EncryptionKey{{ID: "k1", Key: bytes.Repeat([]byte{1}, 32)}},
		AdminEmails:            []string{"admin@example.com"},
		ListenAddr:             ":8080",
		MetricsAddr:            "",
		LogLevel:               slog.LevelInfo,
		SessionIdleTimeout:     336 * time.Hour,
		SessionAbsoluteTimeout: 720 * time.Hour,
		InviteTTL:              168 * time.Hour,
		ResetLinkTTL:           24 * time.Hour,
		ShutdownTimeout:        30 * time.Second,
		DBMaxConns:             10,
		PasswordChecks:         4,
		HSTS:                   true,
	}

	if got := mustLoad(t, minimalEnv()); !reflect.DeepEqual(got, want) {
		t.Errorf("config = %+v, want %+v", got, want)
	}

	// An empty variable counts as unset: the default applies.
	empty := minimalEnv()
	for _, name := range []string{
		"LISTEN_ADDR", "METRICS_ADDR", "LOG_LEVEL", "TRUSTED_PROXIES", "SESSION_IDLE_TIMEOUT",
		"SESSION_ABSOLUTE_TIMEOUT", "INVITE_TTL", "RESET_LINK_TTL", "SHUTDOWN_TIMEOUT", "DB_MAX_CONNS",
		"PASSWORD_CHECKS", "HSTS", "DEV", "EXTERNAL_AUTH", "EXTERNAL_AUTH_TEAM", "EXTERNAL_AUTH_AUDIENCE",
		"EXTERNAL_AUTH_USERS", "LIBRARY_ROOTS",
	} {
		empty[name] = ""
	}

	if got := mustLoad(t, empty); !reflect.DeepEqual(got, want) {
		t.Errorf("config with empty optional variables = %+v, want the defaults %+v", got, want)
	}
}

func TestLoadParsesEveryVariable(t *testing.T) {
	t.Parallel()

	env := with(
		"PUBLIC_URL", "http://localhost:5183/",
		"DEV", "true",
		"ENCRYPTION_KEYS", "k2:"+keyB64(2)+", k1:"+keyB64(1),
		"ADMIN_EMAILS", "Admin@Example.com, ops@example.com,admin@example.com",
		"LISTEN_ADDR", "127.0.0.1:9000",
		"METRICS_ADDR", "127.0.0.1:9190",
		"LOG_LEVEL", "DEBUG",
		"TRUSTED_PROXIES", "10.0.0.0/8, fd00::/8",
		"SESSION_IDLE_TIMEOUT", "2h",
		"SESSION_ABSOLUTE_TIMEOUT", "48h",
		"INVITE_TTL", "1h",
		"RESET_LINK_TTL", "15m",
		"SHUTDOWN_TIMEOUT", "5s",
		"DB_MAX_CONNS", "25",
		"PASSWORD_CHECKS", "2",
		"HSTS", "false",
		"LIBRARY_ROOTS", " /srv/library/ ,, /mnt/courses/./guitar ",
		"EXTERNAL_AUTH", "cloudflare-access",
		"EXTERNAL_AUTH_TEAM", "example-team",
		"EXTERNAL_AUTH_AUDIENCE", "0a1b2c",
		"EXTERNAL_AUTH_USERS", "admin@example.com, Ops@example.com,user@example.com",
	)

	want := config.Config{
		DatabaseURL: dbURL,
		PublicURL:   "http://localhost:5183",
		EncryptionKeys: []config.EncryptionKey{
			{ID: "k2", Key: bytes.Repeat([]byte{2}, 32)},
			{ID: "k1", Key: bytes.Repeat([]byte{1}, 32)},
		},
		AdminEmails:            []string{"admin@example.com", "ops@example.com"},
		ListenAddr:             "127.0.0.1:9000",
		MetricsAddr:            "127.0.0.1:9190",
		LogLevel:               slog.LevelDebug,
		TrustedProxies:         []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")},
		SessionIdleTimeout:     2 * time.Hour,
		SessionAbsoluteTimeout: 48 * time.Hour,
		InviteTTL:              time.Hour,
		ResetLinkTTL:           15 * time.Minute,
		ShutdownTimeout:        5 * time.Second,
		DBMaxConns:             25,
		PasswordChecks:         2,
		Dev:                    true,
		HSTS:                   false,
		LibraryRoots:           []string{"/srv/library", "/mnt/courses/guitar"},
		ExternalAuth:           config.ExternalAuthCloudflareAccess,
		ExternalAuthTeam:       "example-team",
		ExternalAuthAudience:   "0a1b2c",
		ExternalAuthUsers:      []string{"admin@example.com", "ops@example.com", "user@example.com"},
	}

	if got := mustLoad(t, env); !reflect.DeepEqual(got, want) {
		t.Errorf("config = %+v, want %+v", got, want)
	}
}

func TestLoadRequiresTheFourSettings(t *testing.T) {
	t.Parallel()

	required := []string{"DATABASE_URL", "PUBLIC_URL", "ENCRYPTION_KEYS", "ADMIN_EMAILS"}

	// Every missing setting is reported at once.
	got := loadError(t, map[string]string{})
	for _, name := range required {
		if !strings.Contains(got, `"TONESMITH_`+name+`" is not set`) {
			t.Errorf("error %q does not report %s as missing", got, name)
		}
	}

	for _, name := range required {
		if got := loadError(t, with(name, "")); !strings.Contains(got, `"TONESMITH_`+name+`" should not be empty`) {
			t.Errorf("empty %s: error %q, want it reported as empty", name, got)
		}
	}

	// A list of separators only holds no entry.
	for _, name := range []string{"ENCRYPTION_KEYS", "ADMIN_EMAILS"} {
		if got := loadError(t, with(name, " , ")); !strings.Contains(got, name) {
			t.Errorf("%s of separators only: error %q, want one that names it", name, got)
		}
	}
}

func TestLoadReadsTheProcessEnvironment(t *testing.T) {
	for name, value := range with("LISTEN_ADDR", "127.0.0.1:9000") {
		t.Setenv("TONESMITH_"+name, value)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.ListenAddr != "127.0.0.1:9000" || cfg.DatabaseURL.Reveal() != dbURL {
		t.Errorf("config = %v, want the settings of the process", cfg)
	}
}

// The tests of the package give the environment, so that they run in parallel: what they give must be all there is.
func TestLoadFromAGivenEnvironmentIgnoresTheProcessOne(t *testing.T) {
	for name, value := range minimalEnv() {
		t.Setenv("TONESMITH_"+name, value)
	}

	if _, err := config.LoadEnviron(nil); err == nil {
		t.Error("LoadEnviron(nil) read the settings of the process")
	}
}

func TestLoadReadsFileVariables(t *testing.T) {
	t.Parallel()

	path := writeFile(t, "\n "+dbURL+"\n")

	cfg := mustLoad(t, with("DATABASE_URL", "-", "DATABASE_URL_FILE", path))
	if cfg.DatabaseURL.Reveal() != dbURL {
		t.Errorf("DatabaseURL = %q, want the trimmed content of the file", cfg.DatabaseURL.Reveal())
	}

	// "TONESMITH_X: ${X}" in a compose file sets an empty variable next to the file one: no conflict.
	if cfg := mustLoad(t, with("DATABASE_URL", "", "DATABASE_URL_FILE", path)); cfg.DatabaseURL.Reveal() != dbURL {
		t.Errorf("DatabaseURL = %q, want the file to win over an empty variable", cfg.DatabaseURL.Reveal())
	}

	if got := loadError(t, with("DATABASE_URL_FILE", path)); !strings.Contains(got,
		"TONESMITH_DATABASE_URL and TONESMITH_DATABASE_URL_FILE are both set") {
		t.Errorf("error %q, want a conflict of both forms", got)
	}
}

// The value of a _FILE variable may be the secret itself, put there by mistake, so an error about the file names the
// variable and never shows the path.
func TestLoadRefusesAnUnusableFileWithoutShowingItsPath(t *testing.T) {
	t.Parallel()

	large := writeFile(t, strings.Repeat("k", 1<<20+1))

	tests := map[string]struct{ path, want string }{
		"missing":   {"/run/secrets/k1:" + keyB64(9), "no such file or directory"},
		"directory": {t.TempDir(), "is a directory"},
		"too large": {large, "larger than 1 MiB"},
	}

	for name, tc := range tests {
		got := loadError(t, with("ENCRYPTION_KEYS", "-", "ENCRYPTION_KEYS_FILE", tc.path))

		if !strings.Contains(got, "TONESMITH_ENCRYPTION_KEYS_FILE") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: error %q, want one that names the variable and says %q", name, got, tc.want)
		}

		if strings.Contains(got, tc.path) {
			t.Errorf("%s: error %q shows the path", name, got)
		}
	}
}

// DATABASE_URL and ENCRYPTION_KEYS are the two secrets among the settings: no error shows them, whether they come from
// the variable or from a file.
func TestLoadNeverShowsTheSecrets(t *testing.T) {
	t.Parallel()

	const marker = "TOPSECRET"

	markedKey := base64.StdEncoding.EncodeToString([]byte(marker + marker + marker)) // 27 bytes: not a key

	for name, env := range map[string]map[string]string{
		"database URL of another scheme": with("DATABASE_URL", "mysql://user:"+marker+"@db.example.com/x"),
		"database URL without a form":    with("DATABASE_URL", marker),
		"database URL with other errors": with("DATABASE_URL", marker, "LOG_LEVEL", "loud", "DEV", "maybe"),
		"database URL from a file":       with("DATABASE_URL", "-", "DATABASE_URL_FILE", writeFile(t, marker)),
		"key of the wrong length":        with("ENCRYPTION_KEYS", "k1:"+markedKey),
		"key that is not base64":         with("ENCRYPTION_KEYS", "k1:"+marker+"!"),
		"key without an ID":              with("ENCRYPTION_KEYS", marker),
		"key with a bad ID":              with("ENCRYPTION_KEYS", marker+" x:"+keyB64(1)),
		"keys from a file":               with("ENCRYPTION_KEYS", "-", "ENCRYPTION_KEYS_FILE", writeFile(t, marker)),
	} {
		got := loadError(t, env)

		for _, secret := range []string{marker, markedKey} {
			if strings.Contains(got, secret) {
				t.Errorf("%s: error %q shows the secret", name, got)
			}
		}
	}
}

func TestLoadNamesTheVariableOfAValueThatDoesNotParse(t *testing.T) {
	t.Parallel()

	got := loadError(t, with("SHUTDOWN_TIMEOUT", "soon", "DB_MAX_CONNS", "many", "DEV", "maybe", "HSTS", "sometimes"))
	for _, name := range []string{"SHUTDOWN_TIMEOUT", "DB_MAX_CONNS", "DEV", "HSTS"} {
		if !strings.Contains(got, name) {
			t.Errorf("error %q does not name %s", got, name)
		}
	}
}

// Every problem is reported in one list, whatever step finds it, and each problem once: a setting that is missing or
// does not parse is not also reported as out of bounds.
func TestLoadReportsEveryProblemInOneList(t *testing.T) {
	t.Parallel()

	got := loadError(t, with(
		"ENCRYPTION_KEYS", "-", "ENCRYPTION_KEYS_FILE", filepath.Join(t.TempDir(), "missing"),
		"ADMIN_EMAILS", "-",
		"SHUTDOWN_TIMEOUT", "soon",
		"DEV", "maybe", "PUBLIC_URL", "http://localhost:8080",
		"INVITE_TTL", "1m",
	))

	want := []string{
		"TONESMITH_ENCRYPTION_KEYS_FILE: cannot read the file",
		`"TONESMITH_ADMIN_EMAILS" is not set`,
		"TONESMITH_SHUTDOWN_TIMEOUT: ",
		"TONESMITH_DEV: ",
		"TONESMITH_INVITE_TTL must be between",
	}

	lines := strings.Split(got, "\n")[1:]
	if len(lines) != len(want) {
		t.Errorf("error lists %d problems, want %d:\n%s", len(lines), len(want), got)
	}

	for _, problem := range want {
		if !strings.Contains(got, problem) {
			t.Errorf("error does not contain %q:\n%s", problem, got)
		}
	}
}

func TestLoadBounds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		kv   []string
		want string // the setting the error must name; empty means the load must succeed
	}{
		{"idle at lower bound", []string{"SESSION_IDLE_TIMEOUT", "1h"}, ""},
		{"idle below lower bound", []string{"SESSION_IDLE_TIMEOUT", "59m"}, "SESSION_IDLE_TIMEOUT"},
		{"idle at upper bound", []string{"SESSION_IDLE_TIMEOUT", "720h", "SESSION_ABSOLUTE_TIMEOUT", "720h"}, ""},
		{
			"idle above upper bound",
			[]string{"SESSION_IDLE_TIMEOUT", "721h", "SESSION_ABSOLUTE_TIMEOUT", "2160h"},
			"SESSION_IDLE_TIMEOUT",
		},
		{"absolute equal to idle", []string{"SESSION_IDLE_TIMEOUT", "100h", "SESSION_ABSOLUTE_TIMEOUT", "100h"}, ""},
		{"absolute below idle", []string{"SESSION_ABSOLUTE_TIMEOUT", "335h"}, "SESSION_ABSOLUTE_TIMEOUT"},
		{"absolute at upper bound", []string{"SESSION_ABSOLUTE_TIMEOUT", "2160h"}, ""},
		{"absolute above upper bound", []string{"SESSION_ABSOLUTE_TIMEOUT", "2161h"}, "SESSION_ABSOLUTE_TIMEOUT"},
		{"invite below lower bound", []string{"INVITE_TTL", "59m"}, "INVITE_TTL"},
		{"invite above upper bound", []string{"INVITE_TTL", "721h"}, "INVITE_TTL"},
		{"reset at lower bound", []string{"RESET_LINK_TTL", "15m"}, ""},
		{"reset below lower bound", []string{"RESET_LINK_TTL", "14m"}, "RESET_LINK_TTL"},
		{"reset above upper bound", []string{"RESET_LINK_TTL", "73h"}, "RESET_LINK_TTL"},
		{"shutdown not positive", []string{"SHUTDOWN_TIMEOUT", "0s"}, "SHUTDOWN_TIMEOUT"},
		{"one connection", []string{"DB_MAX_CONNS", "1"}, ""},
		{"no connections", []string{"DB_MAX_CONNS", "0"}, "DB_MAX_CONNS"},
		{"more connections than pgx takes", []string{"DB_MAX_CONNS", "2147483648"}, "DB_MAX_CONNS"},
		{"one password check", []string{"PASSWORD_CHECKS", "1"}, ""},
		{"no password check", []string{"PASSWORD_CHECKS", "0"}, "PASSWORD_CHECKS"},
		{"most password checks", []string{"PASSWORD_CHECKS", "1000"}, ""},
		{"too many password checks", []string{"PASSWORD_CHECKS", "1001"}, "PASSWORD_CHECKS"},
		{"log level warn", []string{"LOG_LEVEL", "warn"}, ""},
		{"log level with an offset", []string{"LOG_LEVEL", "info+2"}, "LOG_LEVEL"},
		{"https public URL with a slash", []string{"PUBLIC_URL", "https://example.com/"}, ""},
		{"http public URL", []string{"PUBLIC_URL", "http://tonesmith.example.com"}, "PUBLIC_URL"},
		{"http public URL in dev", []string{"PUBLIC_URL", "http://localhost:8080", "DEV", "true"}, ""},
		{"public URL of another scheme", []string{"PUBLIC_URL", "ftp://example.com", "DEV", "true"}, "PUBLIC_URL"},
		{"public URL without host", []string{"PUBLIC_URL", "https://"}, "PUBLIC_URL"},
		{"public URL with credentials", []string{"PUBLIC_URL", "https://user:pw@example.com"}, "PUBLIC_URL"},
		{"public URL with a query", []string{"PUBLIC_URL", "https://example.com/?a=b"}, "PUBLIC_URL"},
		{"public URL with a path", []string{"PUBLIC_URL", "https://example.com/app/"}, "PUBLIC_URL"},
		{"database URL as key=value", []string{"DATABASE_URL", "host=db user=tonesmith dbname=tonesmith"}, ""},
		{"listen address with a named port", []string{"LISTEN_ADDR", "0.0.0.0:http"}, "LISTEN_ADDR"},
		{"listen address with a large port", []string{"LISTEN_ADDR", ":70000"}, "LISTEN_ADDR"},
		{"metrics address without a port", []string{"METRICS_ADDR", "9090"}, "METRICS_ADDR"},
		{"trusted proxy bare address", []string{"TRUSTED_PROXIES", "10.0.0.0/8,10.0.0.1"}, "TRUSTED_PROXIES"},
		{"admin email with a display name", []string{"ADMIN_EMAILS", "Admin <admin@example.com>"}, "ADMIN_EMAILS"},
		{"admin email not an address", []string{"ADMIN_EMAILS", "admin@example.com,admin"}, "ADMIN_EMAILS"},
		{"admin email of 254 characters", []string{"ADMIN_EMAILS", strings.Repeat("a", 242) + "@example.com"}, ""},
		{"admin email too long", []string{"ADMIN_EMAILS", strings.Repeat("a", 243) + "@example.com"}, "ADMIN_EMAILS"},
		{
			"library root that is not absolute",
			[]string{"LIBRARY_ROOTS", "/srv/library,library"},
			"LIBRARY_ROOTS entry 2",
		},
		{"library root that is missing", []string{"LIBRARY_ROOTS", "/nonexistent/library"}, ""},
		{"key ID repeated", []string{"ENCRYPTION_KEYS", "k1:" + keyB64(1) + ",k1:" + keyB64(2)}, "ENCRYPTION_KEYS"},
		{"key ID too long", []string{"ENCRYPTION_KEYS", strings.Repeat("k", 65) + ":" + keyB64(1)}, "ENCRYPTION_KEYS"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if tc.want == "" {
				mustLoad(t, with(tc.kv...))

				return
			}

			if got := loadError(t, with(tc.kv...)); strings.Count(got, "\n") != 1 || !strings.Contains(got, tc.want) {
				t.Errorf("error %q, want one problem that names %s", got, tc.want)
			}
		})
	}
}

// The external login replaces the built-in one, so a half-made configuration of it must not start.
func TestLoadChecksTheExternalLogin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		changes []string
		want    string // the setting the error must name; empty means the load must succeed
	}{
		{"complete", nil, ""},
		{"unknown kind", []string{"EXTERNAL_AUTH", "other"}, "EXTERNAL_AUTH must"},
		{"no team", []string{"EXTERNAL_AUTH_TEAM", ""}, "EXTERNAL_AUTH_TEAM"},
		{"team as an address", []string{"EXTERNAL_AUTH_TEAM", "team.cloudflareaccess.com"}, "EXTERNAL_AUTH_TEAM"},
		{"team with a path", []string{"EXTERNAL_AUTH_TEAM", "evil.example.com/a"}, "EXTERNAL_AUTH_TEAM"},
		{"no audience", []string{"EXTERNAL_AUTH_AUDIENCE", " "}, "EXTERNAL_AUTH_AUDIENCE"},
		{"no users", []string{"EXTERNAL_AUTH_USERS", ""}, "EXTERNAL_AUTH_USERS"},
		{
			"a user that is no address",
			[]string{"EXTERNAL_AUTH_USERS", "admin@example.com,x"},
			"EXTERNAL_AUTH_USERS entry 2",
		},
		{
			"an administrator who is not listed",
			[]string{"EXTERNAL_AUTH_USERS", "user@example.com"},
			"EXTERNAL_AUTH_USERS",
		},
		{"switched off, the rest left behind", []string{"EXTERNAL_AUTH", "", "EXTERNAL_AUTH_TEAM", ""}, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			env := with(append([]string{
				"EXTERNAL_AUTH", "cloudflare-access",
				"EXTERNAL_AUTH_TEAM", "example-team",
				"EXTERNAL_AUTH_AUDIENCE", "0a1b2c",
				"EXTERNAL_AUTH_USERS", "ADMIN@example.com,user@example.com",
			}, tc.changes...)...)

			if tc.want == "" {
				mustLoad(t, env)

				return
			}

			if got := loadError(t, env); strings.Count(got, "\n") != 1 || !strings.Contains(got, tc.want) {
				t.Errorf("error %q, want one problem that names %s", got, tc.want)
			}
		})
	}
}

func TestValidateReportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	cfg := mustLoad(t, minimalEnv())
	cfg.PublicURL = "http://tonesmith.example.com"
	cfg.ListenAddr = "nonsense"
	cfg.InviteTTL = time.Minute
	cfg.DBMaxConns = 0

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want the problems")
	}

	for _, name := range []string{"PUBLIC_URL", "LISTEN_ADDR", "INVITE_TTL", "DB_MAX_CONNS"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("Validate() = %q, does not name %s", err, name)
		}
	}
}

// The configuration is made to be logged, and logs hold no email address (001/FR-057).
func TestConfigLeavesAddressesOutOfWhatItPrints(t *testing.T) {
	t.Parallel()

	cfg := mustLoad(t, with(
		"ADMIN_EMAILS", "admin@example.com,ops@example.com",
		"EXTERNAL_AUTH_USERS", "admin@example.com,ops@example.com,user@example.com",
		"LIBRARY_ROOTS", "/srv/library,/mnt/courses",
	))

	var jsonLog bytes.Buffer

	slog.New(slog.NewJSONHandler(&jsonLog, nil)).Info("config", "config", cfg)

	for name, out := range map[string]string{"String": cfg.String(), "json handler": jsonLog.String()} {
		if strings.Contains(out, "@example.com") {
			t.Errorf("%s output contains an address: %s", name, out)
		}
	}

	if !strings.Contains(jsonLog.String(), `"admin_emails":2`) {
		t.Errorf("log %s, want the number of administrators", jsonLog.String())
	}

	if !strings.Contains(jsonLog.String(), `"external_auth_users":3`) {
		t.Errorf("log %s, want the number of users of the external login", jsonLog.String())
	}

	// Nor does it hold the paths of the folders of the library (003/FR-027).
	if got := jsonLog.String(); !strings.Contains(got, `"library_roots":2`) || strings.Contains(got, "/srv/library") {
		t.Errorf("log %s, want the number of library roots and no path", got)
	}
}

func TestConfigIsRedactedWhenPrinted(t *testing.T) {
	t.Parallel()

	cfg := mustLoad(t, with("ENCRYPTION_KEYS", "k2:"+keyB64(2)+",k1:"+keyB64(1)))

	var jsonLog, textLog bytes.Buffer

	slog.New(slog.NewJSONHandler(&jsonLog, nil)).Info("config", "config", cfg, "keys", cfg.EncryptionKeys)
	slog.New(slog.NewTextHandler(&textLog, nil)).Info("config", "config", cfg, "db", cfg.DatabaseURL)

	marshalled, err := json.Marshal(map[string]any{"config": cfg, "keys": cfg.EncryptionKeys})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	outputs := map[string]string{
		"String":       cfg.String(),
		"%v":           fmt.Sprintf("<%v>", cfg),
		"%+v":          fmt.Sprintf("%+v", cfg),
		"%#v":          fmt.Sprintf("%#v", cfg),
		"%v pointer":   fmt.Sprintf("<%v>", &cfg),
		"%#v key":      fmt.Sprintf("%#v", cfg.EncryptionKeys[0]),
		"%s database":  fmt.Sprintf("<%s>", cfg.DatabaseURL),
		"json handler": jsonLog.String(),
		"text handler": textLog.String(),
		"json.Marshal": string(marshalled),
	}

	for name, out := range outputs {
		for _, secret := range []string{dbPassword, keyB64(2), keyB64(1)} {
			if strings.Contains(out, secret) {
				t.Errorf("%s output contains a secret: %s", name, out)
			}
		}
	}

	if got := cfg.String(); !strings.Contains(got, "k2") || !strings.Contains(got, "https://tonesmith.example.com") {
		t.Errorf("String() = %q, want the key IDs and the values that are no secret", got)
	}

	if got := cfg.DatabaseURL.Reveal(); got != dbURL {
		t.Errorf("Reveal() = %q, want the configured value", got)
	}
}
