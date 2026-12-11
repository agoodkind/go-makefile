package staticcheck_test

import (
	"testing"

	"goodkind.io/go-makefile/staticcheck"
)

func TestSensitiveSlogFieldKeys(t *testing.T) {
	t.Parallel()

	const source = `package app

import (
	"context"
	logging "log/slog"
)

func write(ctx context.Context, record *logging.Logger, field string) {
	logging.Info("fetch token", "operation", "authenticate")
	logging.InfoContext(ctx, "credential lookup", field, "private value")
	record.Warn("safe message", "password", "example")
	logging.Log(ctx, logging.LevelInfo, "signing key accepted", "token", "example")
	(*logging.Logger).InfoContext(record, ctx, "message", "private_key", "example")
	record.LogAttrs(ctx, logging.LevelInfo, "secret check", logging.String("credential", "example"))
	record.Info("message", "operation", logging.String("session", "example"))
	record.Info("message", logging.Group("details", "cookie", "example"))
	record.Info("message", logging.Attr{Key: "api_key", Value: logging.StringValue("example")})
}
`

	diagnostics := runAnalyzerOnSource(t, staticcheck.SensitiveFieldInLogAnalyzer, "app.go", source)
	want := []string{"password", "token", "private_key", "credential", "cookie", "api_key"}
	if len(diagnostics) != len(want) {
		t.Fatalf("sensitive key diagnostics = %v, want %v", diagnostics, want)
	}

	for index, key := range want {
		expected := "slog key \"" + key + "\" looks sensitive; redact or log a summary"
		if diagnostics[index].Message != expected {
			t.Errorf("diagnostic %d = %q, want %q", index, diagnostics[index].Message, expected)
		}
	}
}
