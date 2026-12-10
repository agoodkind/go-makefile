// Package logsummary tests the stderr-collapse handler: mode parsing and the
// handler contract that INFO is dropped from the stderr stream while WARN and
// ERROR pass through to the base handler.
package logsummary_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/logsummary"
)

func TestParseMode(t *testing.T) {
	cases := map[string]logsummary.Mode{
		"":        logsummary.ModeSummary,
		"bogus":   logsummary.ModeSummary,
		"summary": logsummary.ModeSummary,
		"quiet":   logsummary.ModeQuiet,
		"off":     logsummary.ModeQuiet,
		"silent":  logsummary.ModeQuiet,
		"debug":   logsummary.ModeDebug,
		"verbose": logsummary.ModeDebug,
	}
	for value, want := range cases {
		if got := logsummary.ParseMode(value); got != want {
			t.Errorf("ParseMode(%q) = %d, want %d", value, got, want)
		}
	}
}

func TestHandlerSummaryDropsInfoAndPassesWarnError(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(logsummary.New(&buf, logsummary.ModeSummary))
	logger.Info("lint read file", slog.String("path", "a.go"))
	logger.Warn("watch out")
	logger.Error("broke", slog.String("err", "boom"))

	streamed := buf.String()
	if strings.Contains(streamed, "lint read file") {
		t.Errorf("INFO should be dropped from stderr, not streamed:\n%s", streamed)
	}

	if !strings.Contains(streamed, "watch out") || !strings.Contains(streamed, "broke") {
		t.Errorf("WARN and ERROR must pass through:\n%s", streamed)
	}
}

func TestHandlerQuietDropsInfoKeepsError(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(logsummary.New(&buf, logsummary.ModeQuiet))
	logger.Info("lint read file")
	logger.Error("broke", slog.String("err", "boom"))

	streamed := buf.String()
	if strings.Contains(streamed, "lint read file") {
		t.Errorf("quiet mode must drop INFO from stderr:\n%s", streamed)
	}

	if !strings.Contains(streamed, "broke") {
		t.Errorf("quiet mode must still stream ERROR:\n%s", streamed)
	}
}

func TestHandlerDebugStreamsInfo(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(logsummary.New(&buf, logsummary.ModeDebug))
	logger.Debug("lint debug detail")
	logger.Info("lint read file", slog.String("path", "a.go"))

	streamed := buf.String()
	if !strings.Contains(streamed, "lint read file") {
		t.Errorf("debug mode must stream INFO:\n%s", streamed)
	}

	if !strings.Contains(streamed, "lint debug detail") {
		t.Errorf("debug mode must stream DEBUG:\n%s", streamed)
	}
}

func TestHandlerEnabledThresholds(t *testing.T) {
	summary := logsummary.New(&bytes.Buffer{}, logsummary.ModeSummary)
	if summary.Enabled(context.Background(), slog.LevelDebug) {
		t.Error("summary mode should not enable Debug")
	}

	if !summary.Enabled(context.Background(), slog.LevelInfo) {
		t.Error("summary mode should enable Info")
	}
}
