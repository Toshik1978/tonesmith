// Package config loads ToneSmith's settings from environment variables.
//
// Each setting is a field of [Config]. Its struct tags give the variable, after the prefix TONESMITH_, its default and
// whether it is required; github.com/caarlos0/env reads them. Any variable may instead be given as NAME_FILE, naming a
// file that holds the value, which is how secrets are supplied. An empty variable counts as unset. Errors never show
// the two secrets, DATABASE_URL and ENCRYPTION_KEYS, nor the path of a file.
package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

const (
	prefix     = "TONESMITH_"
	fileSuffix = "_FILE"

	// maxFileSize bounds the file of a NAME_FILE variable.
	maxFileSize = 1 << 20
)

// ExternalAuthCloudflareAccess is the value of EXTERNAL_AUTH that makes Cloudflare Access the only login.
const ExternalAuthCloudflareAccess = "cloudflare-access"

// Config is the validated ToneSmith configuration. Printing or logging it never reveals secrets: [Secret] and
// [EncryptionKey] redact themselves, and [Config.String] and [Config.LogValue] show key IDs only.
type Config struct {
	// DatabaseURL is the PostgreSQL connection string.
	DatabaseURL Secret `env:"DATABASE_URL,required,notEmpty"`
	// PublicURL is the external base URL, without a trailing slash.
	PublicURL string `env:"PUBLIC_URL,required,notEmpty"`
	// EncryptionKeys is the key list in configured order; the first key is primary.
	EncryptionKeys []EncryptionKey `env:"ENCRYPTION_KEYS,required,notEmpty"`
	// AdminEmails are the administrator email addresses, lower-cased and de-duplicated.
	AdminEmails []string `env:"ADMIN_EMAILS,required,notEmpty"`
	// ListenAddr is the public HTTP listener address.
	ListenAddr string `env:"LISTEN_ADDR" envDefault:":8080"`
	// MetricsAddr is the internal metrics listener address; empty, the default, disables it.
	MetricsAddr string `env:"METRICS_ADDR"`
	// LogLevel is the minimum level to log.
	LogLevel slog.Level `env:"LOG_LEVEL" envDefault:"info"`
	// TrustedProxies are the networks whose X-Forwarded-For header is honoured.
	TrustedProxies []netip.Prefix `env:"TRUSTED_PROXIES"`
	// SessionIdleTimeout ends a session after this long without use.
	SessionIdleTimeout time.Duration `env:"SESSION_IDLE_TIMEOUT" envDefault:"336h"`
	// SessionAbsoluteTimeout ends a session this long after sign-in.
	SessionAbsoluteTimeout time.Duration `env:"SESSION_ABSOLUTE_TIMEOUT" envDefault:"720h"`
	// InviteTTL is how long an invitation stays valid.
	InviteTTL time.Duration `env:"INVITE_TTL" envDefault:"168h"`
	// ResetLinkTTL is how long a password-reset link stays valid.
	ResetLinkTTL time.Duration `env:"RESET_LINK_TTL" envDefault:"24h"`
	// ShutdownTimeout is the graceful-stop budget.
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"30s"`
	// DBMaxConns is the database pool size.
	DBMaxConns int `env:"DB_MAX_CONNS" envDefault:"10"`
	// PasswordChecks is how many passwords may be hashed or verified at once, each with 64 MiB of memory.
	PasswordChecks int `env:"PASSWORD_CHECKS" envDefault:"4"`
	// HSTS sends Strict-Transport-Security when the public URL is https outside development; false leaves it to
	// the edge.
	HSTS bool `env:"HSTS" envDefault:"true"`
	// ExternalAuth is the login in front of the service that replaces the built-in one:
	// [ExternalAuthCloudflareAccess], or empty, the default, for the built-in login. The three settings below are used
	// only with it.
	ExternalAuth string `env:"EXTERNAL_AUTH"`
	// ExternalAuthTeam is the name of the Cloudflare Access team, the first label of its cloudflareaccess.com address.
	ExternalAuthTeam string `env:"EXTERNAL_AUTH_TEAM"`
	// ExternalAuthAudience is the ID (AUD tag) of the application in Cloudflare Access.
	ExternalAuthAudience string `env:"EXTERNAL_AUTH_AUDIENCE"`
	// ExternalAuthUsers are the email addresses of everyone who may use the service, administrators included,
	// lower-cased and de-duplicated.
	ExternalAuthUsers []string `env:"EXTERNAL_AUTH_USERS"`
	// LibraryRoots are the folders of the server below which an administrator may connect libraries, as cleaned
	// absolute paths; empty, the default, and no folder can be connected.
	LibraryRoots []string `env:"LIBRARY_ROOTS"`
	// Dev enables development mode: an HTTP public URL.
	Dev bool `env:"DEV" envDefault:"false"`
}

// Load reads the configuration from the environment of the process and validates it. The error lists every problem, one
// per line, each setting at most once.
func Load() (Config, error) {
	return load(os.Environ())
}

// load is [Load] from environ, "NAME=value" entries as os.Environ gives them, and from nothing else.
func load(environ []string) (Config, error) {
	var cfg Config

	// Never nil, even for no variables, so the library does not fall back to the environment of the process.
	vars := env.ToMap(environ)
	problems := resolveFiles(vars)
	problems = append(problems, libraryProblems(env.ParseWithOptions(&cfg, env.Options{
		Prefix:      prefix,
		Environment: vars,
		FuncMap: map[reflect.Type]env.ParserFunc{
			reflect.TypeFor[[]EncryptionKey](): parseEncryptionKeys,
			reflect.TypeFor[[]netip.Prefix]():  parseTrustedProxies,
		},
	}))...)

	// A setting with a problem is reported once, and the bounds are checked on the settings that have none.
	failed := map[string]bool{}

	var errs []error

	for _, p := range problems {
		if !failed[p.variable] {
			errs = append(errs, p.err)
		}

		failed[p.variable] = p.variable != ""
	}

	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	cfg.AdminEmails = normalizeEmails(cfg.AdminEmails)
	cfg.ExternalAuthUsers = normalizeEmails(cfg.ExternalAuthUsers)
	cfg.ExternalAuthAudience = strings.TrimSpace(cfg.ExternalAuthAudience)
	cfg.LibraryRoots = cleanPaths(cfg.LibraryRoots)

	if err := errors.Join(append(errs, cfg.validate(failed))...); err != nil {
		return Config{}, fmt.Errorf("invalid configuration:\n%w", err)
	}

	return cfg, nil
}

// problem is what is wrong with the variable, by its full name; empty for a problem of no one variable.
type problem struct {
	variable string
	err      error
}

// resolveFiles sets NAME in vars, for every NAME_FILE variable of vars, to the trimmed content of its file.
func resolveFiles(vars map[string]string) []problem {
	var problems []problem

	// Sorted, for a stable order of the problems. NAME sorts before NAME_FILE, so each key is read before any is set.
	for _, key := range slices.Sorted(maps.Keys(vars)) {
		name, isFile := strings.CutSuffix(key, fileSuffix)
		if !isFile || !strings.HasPrefix(key, prefix) || vars[key] == "" {
			continue
		}

		if vars[name] != "" {
			problems = append(problems, problem{name, fmt.Errorf("%s and %s are both set; use one", name, key)})

			continue
		}

		value, err := readFile(vars[key])
		if err != nil {
			problems = append(problems, problem{name, fmt.Errorf("%s: %w", key, err)})

			continue
		}

		vars[name] = value
	}

	return problems
}

// readFile returns the trimmed content of the file at path. Its errors leave the path out: a value put in NAME_FILE by
// mistake may be the secret itself.
func readFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", withoutPath(err)
	}

	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return "", withoutPath(err)
	}

	if len(data) > maxFileSize {
		return "", errors.New("the file is larger than 1 MiB")
	}

	return strings.TrimSpace(string(data)), nil
}

func withoutPath(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("cannot read the file: %w", pathErr.Err)
	}

	return errors.New("cannot read the file")
}

// libraryProblems splits the error of the library by variable, and names the variable instead of the Go field in the
// errors of values that do not parse.
func libraryProblems(err error) []problem {
	all, ok := errors.AsType[env.AggregateError](err)
	if !ok {
		return []problem{{"", err}} // nil, or a mistake in the struct tags, which Join drops or reports
	}

	problems := make([]problem, len(all.Errors))

	for i, err := range all.Errors {
		var name string

		if missing, ok := errors.AsType[env.VarIsNotSetError](err); ok {
			name = missing.Key
		} else if empty, ok := errors.AsType[env.EmptyVarError](err); ok {
			name = empty.Key
		} else if parseErr, ok := errors.AsType[env.ParseError](err); ok {
			field, _ := reflect.TypeFor[Config]().FieldByName(parseErr.Name)
			tag, _, _ := strings.Cut(field.Tag.Get("env"), ",")
			name = prefix + tag
			err = fmt.Errorf("%s: %w", name, parseErr.Err)
		}

		problems[i] = problem{name, err}
	}

	return problems
}
