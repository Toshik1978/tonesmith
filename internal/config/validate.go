package config

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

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
		{"SHUTDOWN_TIMEOUT", c.ShutdownTimeout > 0, "must be a positive duration such as 30s"},
		// pgxpool takes an int32.
		{
			"DB_MAX_CONNS",
			1 <= c.DBMaxConns && c.DBMaxConns <= math.MaxInt32,
			"must be a whole number between 1 and 2147483647",
		},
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

	return errors.Join(errs...)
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
