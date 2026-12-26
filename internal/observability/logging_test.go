package observability_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/observability"
)

func decode(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()

	var entries []map[string]any

	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}

		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}

		entries = append(entries, entry)
	}

	return entries
}

func TestNewLoggerWritesJSON(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	logger := observability.NewLogger(&buf, slog.LevelInfo)
	logger.Info("user signed in", "user_id", "u-1")

	entries := decode(t, &buf)
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1: %s", len(entries), buf.String())
	}

	entry := entries[0]
	if entry["msg"] != "user signed in" || entry["level"] != "INFO" || entry["user_id"] != "u-1" {
		t.Errorf("unexpected entry: %v", entry)
	}

	if _, ok := entry["time"]; !ok {
		t.Errorf("entry has no time: %v", entry)
	}
}

func TestNewLoggerHonoursLevel(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	logger := observability.NewLogger(&buf, slog.LevelWarn)
	logger.Info("dropped")
	logger.Debug("dropped too")
	logger.Warn("kept")

	entries := decode(t, &buf)
	if len(entries) != 1 || entries[0]["msg"] != "kept" {
		t.Errorf("entries = %v, want only the warning", entries)
	}
}

func TestNewLoggerRedactsSecretKeys(t *testing.T) {
	t.Parallel()

	keys := []string{
		"password", "Password", "new_password", "token", "session_token", "link_token", "sessionToken",
		"secret", "client_secret", "SECRET_KEY", "cookie", "set_cookie", "Set-Cookie", "authorization",
		"Authorization", "proxy_authorization",
	}

	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer

			observability.NewLogger(&buf, slog.LevelInfo).Info("event", key, "hunter2-value", "plain", "visible")

			entry := decode(t, &buf)[0]
			if entry[key] != observability.Redacted {
				t.Errorf("%s = %v, want %q", key, entry[key], observability.Redacted)
			}

			if entry["plain"] != "visible" {
				t.Errorf("plain = %v, want it untouched", entry["plain"])
			}

			if strings.Contains(buf.String(), "hunter2-value") {
				t.Errorf("secret value leaked: %s", buf.String())
			}
		})
	}
}

func TestNewLoggerRedactsInsideNestedGroups(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	observability.NewLogger(&buf, slog.LevelInfo).Info("event",
		slog.Group("request",
			slog.String("path", "/login"),
			slog.String("password", "p1"),
			slog.Group("headers", slog.String("authorization", "p2"), slog.String("accept", "json")),
		),
	)

	if strings.Contains(buf.String(), `"p1"`) || strings.Contains(buf.String(), `"p2"`) {
		t.Errorf("secret leaked: %s", buf.String())
	}

	request, ok := decode(t, &buf)[0]["request"].(map[string]any)
	if !ok {
		t.Fatalf("request group missing: %s", buf.String())
	}

	if request["path"] != "/login" || request["password"] != observability.Redacted {
		t.Errorf("request = %v", request)
	}

	headers, ok := request["headers"].(map[string]any)
	if !ok || headers["authorization"] != observability.Redacted || headers["accept"] != "json" {
		t.Errorf("headers = %v", request["headers"])
	}
}

func TestNewLoggerRedactsWithGroupAndWithAttrs(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	logger := observability.NewLogger(&buf, slog.LevelInfo)
	logger.WithGroup("auth").Info("event", "token", "p3", "user_id", "u-1")
	logger.With(slog.Group("ctx", slog.String("cookie", "p4"))).Info("event")
	logger.Info("event", slog.Group("password", slog.String("value", "p5")))

	for _, leaked := range []string{`"p3"`, `"p4"`, `"p5"`} {
		if strings.Contains(buf.String(), leaked) {
			t.Errorf("secret %s leaked: %s", leaked, buf.String())
		}
	}

	entries := decode(t, &buf)

	auth, ok := entries[0]["auth"].(map[string]any)
	if !ok || auth["token"] != observability.Redacted || auth["user_id"] != "u-1" {
		t.Errorf("auth group = %v", entries[0]["auth"])
	}

	ctx, ok := entries[1]["ctx"].(map[string]any)
	if !ok || ctx["cookie"] != observability.Redacted {
		t.Errorf("ctx group = %v", entries[1]["ctx"])
	}
}

func TestNewLoggerRedactsResolvedLogValuer(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	observability.NewLogger(&buf, slog.LevelInfo).Info("event", "session_token", valuer("s3cr3t-value"))

	if strings.Contains(buf.String(), "s3cr3t-value") {
		t.Errorf("secret leaked: %s", buf.String())
	}
}

type valuer string

func (v valuer) LogValue() slog.Value { return slog.StringValue(string(v)) }

func TestNewLoggerAppliesWrappers(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	wrap := func(next slog.Handler) slog.Handler { return tagHandler{Handler: next} }

	observability.NewLogger(&buf, slog.LevelInfo, wrap).Info("event", "password", "p")

	entry := decode(t, &buf)[0]
	if entry["tagged"] != any(true) {
		t.Errorf("wrapper did not run: %v", entry)
	}

	if entry["password"] != observability.Redacted {
		t.Errorf("redaction must still apply under a wrapper: %v", entry)
	}
}

type tagHandler struct{ slog.Handler }

func (h tagHandler) Handle(ctx context.Context, r slog.Record) error {
	r.AddAttrs(slog.Bool("tagged", true))

	return h.Handler.Handle(ctx, r) //nolint:wrapcheck // test double
}

func (h tagHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return tagHandler{Handler: h.Handler.WithAttrs(attrs)}
}

func (h tagHandler) WithGroup(name string) slog.Handler {
	return tagHandler{Handler: h.Handler.WithGroup(name)}
}
