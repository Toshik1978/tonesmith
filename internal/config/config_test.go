package config_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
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

// minimalEnv returns the two required variables, without the prefix.
func minimalEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL": dbURL,
		"PUBLIC_URL":   "https://tonesmith.example.com",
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
		DatabaseURL:     dbURL,
		PublicURL:       "https://tonesmith.example.com",
		ListenAddr:      ":8080",
		MetricsAddr:     "",
		LogLevel:        slog.LevelInfo,
		ShutdownTimeout: 30 * time.Second,
		DBMaxConns:      10,
		HSTS:            true,
	}

	if got := mustLoad(t, minimalEnv()); !reflect.DeepEqual(got, want) {
		t.Errorf("config = %+v, want %+v", got, want)
	}

	// An empty variable counts as unset: the default applies.
	empty := minimalEnv()
	for _, name := range []string{
		"LISTEN_ADDR", "METRICS_ADDR", "LOG_LEVEL", "SHUTDOWN_TIMEOUT", "DB_MAX_CONNS", "HSTS", "DEV",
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
		"PUBLIC_URL", "http://localhost:5173/",
		"DEV", "true",
		"LISTEN_ADDR", "127.0.0.1:9000",
		"METRICS_ADDR", "127.0.0.1:9090",
		"LOG_LEVEL", "DEBUG",
		"SHUTDOWN_TIMEOUT", "5s",
		"DB_MAX_CONNS", "25",
		"HSTS", "false",
	)

	want := config.Config{
		DatabaseURL:     dbURL,
		PublicURL:       "http://localhost:5173",
		ListenAddr:      "127.0.0.1:9000",
		MetricsAddr:     "127.0.0.1:9090",
		LogLevel:        slog.LevelDebug,
		ShutdownTimeout: 5 * time.Second,
		DBMaxConns:      25,
		HSTS:            false,
		Dev:             true,
	}

	if got := mustLoad(t, env); !reflect.DeepEqual(got, want) {
		t.Errorf("config = %+v, want %+v", got, want)
	}
}

func TestLoadRequiresTheRequiredSettings(t *testing.T) {
	t.Parallel()

	required := []string{"DATABASE_URL", "PUBLIC_URL"}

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
		"missing":   {"/run/secrets/" + dbPassword, "no such file or directory"},
		"directory": {t.TempDir(), "is a directory"},
		"too large": {large, "larger than 1 MiB"},
	}

	for name, tc := range tests {
		got := loadError(t, with("DATABASE_URL", "-", "DATABASE_URL_FILE", tc.path))

		if !strings.Contains(got, "TONESMITH_DATABASE_URL_FILE") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: error %q, want one that names the variable and says %q", name, got, tc.want)
		}

		if strings.Contains(got, tc.path) {
			t.Errorf("%s: error %q shows the path", name, got)
		}
	}
}

// DATABASE_URL is the secret among the settings: no error shows it, whether it comes from the variable or from a file.
func TestLoadNeverShowsTheSecrets(t *testing.T) {
	t.Parallel()

	const marker = "TOPSECRET"

	for name, env := range map[string]map[string]string{
		"database URL of another scheme": with("DATABASE_URL", "mysql://user:"+marker+"@db.example.com/x"),
		"database URL without a form":    with("DATABASE_URL", marker),
		"database URL with other errors": with("DATABASE_URL", marker, "LOG_LEVEL", "loud", "DEV", "maybe"),
		"database URL from a file":       with("DATABASE_URL", "-", "DATABASE_URL_FILE", writeFile(t, marker)),
	} {
		if got := loadError(t, env); strings.Contains(got, marker) {
			t.Errorf("%s: error %q shows the secret", name, got)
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
		"DATABASE_URL", "-", "DATABASE_URL_FILE", filepath.Join(t.TempDir(), "missing"),
		"SHUTDOWN_TIMEOUT", "soon",
		"DEV", "maybe", "PUBLIC_URL", "http://localhost:8080",
		"DB_MAX_CONNS", "0",
	))

	want := []string{
		"TONESMITH_DATABASE_URL_FILE: cannot read the file",
		"TONESMITH_SHUTDOWN_TIMEOUT: ",
		"TONESMITH_DEV: ",
		"TONESMITH_DB_MAX_CONNS must be",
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
		{"shutdown not positive", []string{"SHUTDOWN_TIMEOUT", "0s"}, "SHUTDOWN_TIMEOUT"},
		{"one connection", []string{"DB_MAX_CONNS", "1"}, ""},
		{"no connections", []string{"DB_MAX_CONNS", "0"}, "DB_MAX_CONNS"},
		{"more connections than pgx takes", []string{"DB_MAX_CONNS", "2147483648"}, "DB_MAX_CONNS"},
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

func TestValidateReportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	cfg := mustLoad(t, minimalEnv())
	cfg.PublicURL = "http://tonesmith.example.com"
	cfg.ListenAddr = "nonsense"
	cfg.DBMaxConns = 0

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want the problems")
	}

	for _, name := range []string{"PUBLIC_URL", "LISTEN_ADDR", "DB_MAX_CONNS"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("Validate() = %q, does not name %s", err, name)
		}
	}
}

func TestConfigIsRedactedWhenPrinted(t *testing.T) {
	t.Parallel()

	cfg := mustLoad(t, minimalEnv())

	var jsonLog, textLog bytes.Buffer

	slog.New(slog.NewJSONHandler(&jsonLog, nil)).Info("config", "config", cfg)
	slog.New(slog.NewTextHandler(&textLog, nil)).Info("config", "config", cfg, "db", cfg.DatabaseURL)

	marshalled, err := json.Marshal(map[string]any{"config": cfg})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	outputs := map[string]string{
		"String":       cfg.String(),
		"%v":           fmt.Sprintf("<%v>", cfg),
		"%+v":          fmt.Sprintf("%+v", cfg),
		"%#v":          fmt.Sprintf("%#v", cfg),
		"%v pointer":   fmt.Sprintf("<%v>", &cfg),
		"%s database":  fmt.Sprintf("<%s>", cfg.DatabaseURL),
		"json handler": jsonLog.String(),
		"text handler": textLog.String(),
		"json.Marshal": string(marshalled),
	}

	for name, out := range outputs {
		if strings.Contains(out, dbPassword) {
			t.Errorf("%s output contains the password: %s", name, out)
		}
	}

	if got := cfg.String(); !strings.Contains(got, "https://tonesmith.example.com") {
		t.Errorf("String() = %q, want the values that are no secret", got)
	}

	if got := cfg.DatabaseURL.Reveal(); got != dbURL {
		t.Errorf("Reveal() = %q, want the configured value", got)
	}
}
