package config

import "log/slog"

const redacted = "[redacted]"

// Secret is a configuration value that must not be printed. It redacts itself when formatted, logged or
// marshalled; call [Secret.Reveal] where the real value is needed.
type Secret string

// Reveal returns the secret value.
func (s Secret) Reveal() string { return string(s) }

// String returns a placeholder instead of the value.
func (Secret) String() string { return redacted }

// GoString returns a placeholder instead of the value.
func (Secret) GoString() string { return redacted }

// MarshalText returns a placeholder instead of the value.
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// LogValue returns a placeholder instead of the value.
func (Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// String describes the configuration with secrets redacted, for logs and diagnostics.
func (c Config) String() string {
	return c.LogValue().String()
}

// LogValue implements [slog.LogValuer]: every field, with secrets redacted.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Any("database_url", c.DatabaseURL),
		slog.String("public_url", c.PublicURL),
		slog.String("listen_addr", c.ListenAddr),
		slog.String("metrics_addr", c.MetricsAddr),
		slog.String("log_level", c.LogLevel.String()),
		slog.Duration("shutdown_timeout", c.ShutdownTimeout),
		slog.Int("db_max_conns", c.DBMaxConns),
		slog.Bool("hsts", c.HSTS),
		slog.Bool("dev", c.Dev),
	)
}
