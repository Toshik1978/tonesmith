package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/mail"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// maxEmailLength is the most characters of an address: the longest an account's email may be.
const maxEmailLength = 254

// maxLabelLength is the most characters of one label of a host name.
const maxLabelLength = 63

// Validate checks the bounds of every setting and returns all problems, joined. No problem shows a value.
func (c Config) Validate() error { return c.validate(nil) }

// validate is [Config.Validate] for the settings whose variable, by full name, is not in failed: those already have a
// problem, and their zero value would only add another.
func (c Config) validate(failed map[string]bool) error {
	levels := []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError}
	rules := []struct {
		name string
		ok   bool
		rule string
	}{
		{
			"DATABASE_URL", validDatabaseURL(c.DatabaseURL.Reveal()),
			"must be a postgres:// or postgresql:// URL or a key=value connection string",
		},
		{"LISTEN_ADDR", validAddress(c.ListenAddr), "must be a host:port address such as :8080"},
		{
			"METRICS_ADDR",
			c.MetricsAddr == "" || validAddress(c.MetricsAddr),
			"must be a host:port address such as :9090",
		},
		{"LOG_LEVEL", slices.Contains(levels, c.LogLevel), "must be one of debug, info, warn, error"},
		{
			"SESSION_IDLE_TIMEOUT",
			between(c.SessionIdleTimeout, time.Hour, 720*time.Hour),
			"must be between 1h and 720h",
		},
		{
			"SESSION_ABSOLUTE_TIMEOUT", between(c.SessionAbsoluteTimeout, c.SessionIdleTimeout, 2160*time.Hour),
			"must be between SESSION_IDLE_TIMEOUT and 2160h",
		},
		{"INVITE_TTL", between(c.InviteTTL, time.Hour, 720*time.Hour), "must be between 1h and 720h"},
		{"RESET_LINK_TTL", between(c.ResetLinkTTL, 15*time.Minute, 72*time.Hour), "must be between 15m and 72h"},
		{"SHUTDOWN_TIMEOUT", c.ShutdownTimeout > 0, "must be a positive duration such as 30s"},
		// pgxpool takes an int32.
		{"DB_MAX_CONNS", between(c.DBMaxConns, 1, math.MaxInt32), "must be a whole number between 1 and 2147483647"},
		{"PASSWORD_CHECKS", between(c.PasswordChecks, 1, 1000), "must be a whole number between 1 and 1000"},
	}

	var errs []error
	for _, r := range rules {
		if !r.ok && !failed[prefix+r.name] {
			errs = append(errs, fmt.Errorf("%s%s %s", prefix, r.name, r.rule))
		}
	}

	// Without a usable DEV nobody knows whether http is allowed.
	problem := publicURLProblem(c.PublicURL, c.Dev || failed[prefix+"DEV"])
	if problem != "" && !failed[prefix+"PUBLIC_URL"] {
		errs = append(errs, fmt.Errorf("%sPUBLIC_URL %s", prefix, problem))
	}

	if !failed[prefix+"ADMIN_EMAILS"] {
		errs = append(errs, emailErrors("ADMIN_EMAILS", c.AdminEmails)...)
	}

	errs = append(errs, libraryRootErrors(c.LibraryRoots)...)

	return errors.Join(append(errs, c.externalAuthErrors(failed)...)...)
}

// libraryRootErrors requires absolute paths. Whether a folder is there is not checked: a share that is not mounted yet
// must not keep the service from starting.
func libraryRootErrors(roots []string) []error {
	var errs []error

	for i, root := range roots {
		if !filepath.IsAbs(root) {
			errs = append(errs, fmt.Errorf("%sLIBRARY_ROOTS entry %d must be an absolute path", prefix, i+1))
		}
	}

	return errs
}

// externalAuthErrors checks the settings of the external login, when there is one. They are for the whole login, so
// one that is missing refuses the start rather than leave out a check.
func (c Config) externalAuthErrors(failed map[string]bool) []error {
	switch c.ExternalAuth {
	case "":
		return nil
	case ExternalAuthCloudflareAccess:
	default:
		return []error{fmt.Errorf("%sEXTERNAL_AUTH must be %s, or empty for the built-in login",
			prefix, ExternalAuthCloudflareAccess)}
	}

	var errs []error

	if !failed[prefix+"EXTERNAL_AUTH_TEAM"] && !validTeam(c.ExternalAuthTeam) {
		errs = append(errs, errors.New(prefix+"EXTERNAL_AUTH_TEAM must be the name of the Cloudflare Access team: "+
			"example-team for example-team.cloudflareaccess.com"))
	}

	if !failed[prefix+"EXTERNAL_AUTH_AUDIENCE"] && c.ExternalAuthAudience == "" {
		errs = append(errs, errors.New(prefix+"EXTERNAL_AUTH_AUDIENCE must be the ID (AUD tag) of the application in "+
			"Cloudflare Access"))
	}

	if failed[prefix+"EXTERNAL_AUTH_USERS"] {
		return errs
	}

	return append(errs, c.externalUserErrors(failed)...)
}

// externalUserErrors requires a list of addresses that names every administrator, so that nobody configures an
// instance that they cannot administer.
func (c Config) externalUserErrors(failed map[string]bool) []error {
	errs := emailErrors("EXTERNAL_AUTH_USERS", c.ExternalAuthUsers)
	if errs != nil || failed[prefix+"ADMIN_EMAILS"] {
		return errs
	}

	for i, admin := range c.AdminEmails {
		if !slices.Contains(c.ExternalAuthUsers, admin) {
			errs = append(errs, fmt.Errorf(
				"%sEXTERNAL_AUTH_USERS must list every administrator; ADMIN_EMAILS entry %d is missing", prefix, i+1,
			))
		}
	}

	return errs
}

// validTeam accepts one label of a host name. The keys that the tokens are checked with come from a host named after
// the team, so nothing else may get into that name.
func validTeam(v string) bool {
	if v == "" || len(v) > maxLabelLength || strings.HasPrefix(v, "-") || strings.HasSuffix(v, "-") {
		return false
	}

	return !strings.ContainsFunc(v, func(r rune) bool {
		return r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z')
	})
}

func between[T int | time.Duration](v, lo, hi T) bool { return lo <= v && v <= hi }

// emailErrors requires at least one address in the setting name, each a plain one no longer than an account's email may
// be.
func emailErrors(name string, emails []string) []error {
	if len(emails) == 0 {
		return []error{fmt.Errorf("%s%s must hold at least one address", prefix, name)}
	}

	var errs []error

	for i, email := range emails {
		if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email {
			errs = append(errs, fmt.Errorf("%s%s entry %d must be a plain email address", prefix, name, i+1))
		} else if utf8.RuneCountInString(email) > maxEmailLength {
			errs = append(errs, fmt.Errorf("%s%s entry %d must be at most %d characters long",
				prefix, name, i+1, maxEmailLength))
		}
	}

	return errs
}

func validDatabaseURL(v string) bool {
	if !strings.Contains(v, "://") {
		return strings.Contains(v, "=")
	}

	u, err := url.Parse(v)

	return err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") && (u.Host != "" || u.Path != "")
}

// publicURLProblem requires an absolute https URL, or http in development, at the root of its host: the service serves
// the web app and the API at the root.
func publicURLProblem(v string, dev bool) string {
	u, err := url.Parse(v)

	switch {
	case err != nil || u.Host == "":
		return "must be an absolute URL such as https://tonesmith.example.com"
	case u.Scheme != "https" && (!dev || u.Scheme != "http"):
		return "must use https (http is only allowed when DEV=true)"
	case u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "":
		return "must not contain credentials, a path, a query or a fragment"
	}

	return ""
}

// validAddress accepts a host:port listener address with a numeric port.
func validAddress(v string) bool {
	_, port, err := net.SplitHostPort(v)
	if err == nil {
		_, err = strconv.ParseUint(port, 10, 16)
	}

	return err == nil
}

// normalizeEmails trims, lower-cases and de-duplicates the addresses of a setting, and drops empty entries.
func normalizeEmails(entries []string) []string {
	var emails []string

	for _, entry := range trimEntries(entries) {
		if email := strings.ToLower(entry); !slices.Contains(emails, email) {
			emails = append(emails, email)
		}
	}

	return emails
}

// trimEntries trims blanks from the entries of a comma-separated list and drops the empty ones.
func trimEntries(entries []string) []string {
	var trimmed []string

	for _, entry := range entries {
		if entry = strings.TrimSpace(entry); entry != "" {
			trimmed = append(trimmed, entry)
		}
	}

	return trimmed
}

// cleanPaths trims and cleans the paths of a setting, and drops empty entries.
func cleanPaths(entries []string) []string {
	paths := trimEntries(entries)
	for i, path := range paths {
		paths[i] = filepath.Clean(path)
	}

	return paths
}

// parseTrustedProxies parses TRUSTED_PROXIES: comma-separated CIDRs.
func parseTrustedProxies(raw string) (any, error) {
	var prefixes []netip.Prefix

	for i, entry := range trimEntries(strings.Split(raw, ",")) {
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return nil, fmt.Errorf("entry %d is not a CIDR such as 10.0.0.0/8: %w", i+1, err)
		}

		prefixes = append(prefixes, prefix)
	}

	return prefixes, nil
}

// parseEncryptionKeys parses ENCRYPTION_KEYS: comma-separated id:base64 entries of 32-byte keys, the first primary.
// Its errors never quote an entry, which holds a key.
func parseEncryptionKeys(raw string) (any, error) {
	var keys []EncryptionKey

	for i, entry := range trimEntries(strings.Split(raw, ",")) {
		id, encoded, _ := strings.Cut(entry, ":")
		key, err := base64.StdEncoding.DecodeString(encoded)

		switch {
		case !validKeyID(id):
			return nil, fmt.Errorf("entry %d must have the form id:base64, "+
				"where the ID is 1 to 64 letters, digits, '.', '_' or '-'", i+1)
		case err != nil || len(key) != EncryptionKeyLength:
			return nil, fmt.Errorf("entry %d must hold a key of %d bytes in standard base64", i+1, EncryptionKeyLength)
		case slices.ContainsFunc(keys, func(k EncryptionKey) bool { return k.ID == id }):
			return nil, fmt.Errorf("entry %d repeats the ID of an earlier entry", i+1)
		}

		keys = append(keys, EncryptionKey{ID: id, Key: key})
	}

	if len(keys) == 0 {
		return nil, errors.New("must hold at least one key")
	}

	return keys, nil
}

func validKeyID(id string) bool {
	const allowed = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-"

	return id != "" && len(id) <= 64 && !strings.ContainsFunc(id, func(r rune) bool {
		return !strings.ContainsRune(allowed, r)
	})
}
