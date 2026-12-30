package config

import (
	"log/slog"
	"strconv"
)

const (
	// EncryptionKeyLength is the length in bytes of every encryption key.
	EncryptionKeyLength = 32

	redacted = "[redacted]"
)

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

// EncryptionKey is one entry of ENCRYPTION_KEYS. The key bytes redact themselves when printed, logged or
// marshalled; only the ID is shown.
type EncryptionKey struct {
	// ID identifies the key; ciphertext records it.
	ID string
	// Key is the raw key, [EncryptionKeyLength] bytes.
	Key []byte
}

// String shows the ID and hides the key.
func (k EncryptionKey) String() string { return k.ID + ":" + redacted }

// GoString shows the ID and hides the key.
func (k EncryptionKey) GoString() string {
	return "config.EncryptionKey{ID:" + strconv.Quote(k.ID) + "}"
}

// MarshalText shows the ID and hides the key.
func (k EncryptionKey) MarshalText() ([]byte, error) { return []byte(k.String()), nil }

// LogValue shows the ID and hides the key.
func (k EncryptionKey) LogValue() slog.Value { return slog.StringValue(k.String()) }

// String describes the configuration with secrets redacted, for logs and diagnostics.
func (c Config) String() string {
	return c.LogValue().String()
}

// LogValue implements [slog.LogValuer]: every field, with secrets redacted, keys reduced to their IDs and, as logs
// hold no email address and no path of a library, the administrators, the users of the external login and the library
// roots to their number.
func (c Config) LogValue() slog.Value {
	keyIDs := make([]string, len(c.EncryptionKeys))
	for i, k := range c.EncryptionKeys {
		keyIDs[i] = k.ID
	}

	proxies := make([]string, len(c.TrustedProxies))
	for i, p := range c.TrustedProxies {
		proxies[i] = p.String()
	}

	return slog.GroupValue(
		slog.Any("database_url", c.DatabaseURL),
		slog.String("public_url", c.PublicURL),
		slog.Any("encryption_key_ids", keyIDs),
		slog.Int("admin_emails", len(c.AdminEmails)),
		slog.String("listen_addr", c.ListenAddr),
		slog.String("metrics_addr", c.MetricsAddr),
		slog.String("log_level", c.LogLevel.String()),
		slog.Any("trusted_proxies", proxies),
		slog.Duration("session_idle_timeout", c.SessionIdleTimeout),
		slog.Duration("session_absolute_timeout", c.SessionAbsoluteTimeout),
		slog.Duration("invite_ttl", c.InviteTTL),
		slog.Duration("reset_link_ttl", c.ResetLinkTTL),
		slog.Duration("shutdown_timeout", c.ShutdownTimeout),
		slog.Int("db_max_conns", c.DBMaxConns),
		slog.Int("password_checks", c.PasswordChecks),
		slog.Bool("hsts", c.HSTS),
		slog.String("external_auth", c.ExternalAuth),
		slog.String("external_auth_team", c.ExternalAuthTeam),
		slog.String("external_auth_audience", c.ExternalAuthAudience),
		slog.Int("external_auth_users", len(c.ExternalAuthUsers)),
		slog.Int("library_roots", len(c.LibraryRoots)),
		slog.Bool("dev", c.Dev),
	)
}
