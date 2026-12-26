// Package observability sets up ToneSmith's logging and correlation IDs, and metrics.
//
// Loggers are built here and handed to the code that needs them; there is no global logger. Messages are lower
// case and attribute keys are snake_case.
package observability

import (
	"io"
	"log/slog"
	"slices"
	"strings"
)

// Redacted is the value that replaces any attribute whose key looks like it holds a secret.
const Redacted = "[REDACTED]"

// HandlerWrapper decorates a [slog.Handler]. Wrappers are applied in order on top of the redacting JSON handler,
// so the first wrapper is the innermost. They are how callers add behaviour such as correlation IDs without
// changing the handler construction.
type HandlerWrapper func(slog.Handler) slog.Handler

// NewHandler returns the JSON handler used by every logger: it writes to w at the given level and redacts
// sensitive attributes.
func NewHandler(w io.Writer, level slog.Leveler) slog.Handler {
	return slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: redact,
	})
}

// NewLogger returns a JSON logger writing to w at the given level, with its handler decorated by wrappers.
func NewLogger(w io.Writer, level slog.Leveler, wrappers ...HandlerWrapper) *slog.Logger {
	handler := NewHandler(w, level)
	for _, wrap := range wrappers {
		handler = wrap(handler)
	}

	return slog.New(handler)
}

// redact replaces the value of any non-group attribute whose key, or whose enclosing group's name, is sensitive.
func redact(groups []string, attr slog.Attr) slog.Attr {
	if attr.Value.Kind() == slog.KindGroup {
		return attr
	}

	if SensitiveKey(attr.Key) || slices.ContainsFunc(groups, SensitiveKey) {
		return slog.String(attr.Key, Redacted)
	}

	return attr
}

// SensitiveKey reports whether key contains, case-insensitively, a fragment that marks an attribute or a field as
// secret. Fragments match anywhere in a key, so session_token, client_secret and Set-Cookie are covered.
// Over-redacting a harmless key such as token_count is accepted: leaking a secret is the worse failure.
func SensitiveKey(key string) bool {
	key = strings.ToLower(key)

	return slices.ContainsFunc([]string{"password", "token", "secret", "cookie", "authorization"},
		func(fragment string) bool { return strings.Contains(key, fragment) })
}
