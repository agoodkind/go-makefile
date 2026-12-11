// Package logsummary filters repetitive lint diagnostics on standard error.
//
// The [slog.Handler] writes warnings and errors through its base handler.
// The log router separately records every diagnostic in the JSONL files.
package logsummary

import (
	"context"
	"fmt"
	"io"
	"log/slog"
)

// Mode selects which records the handler writes to standard error.
// Summary and quiet write warnings and errors. Debug writes every record.
type Mode int

const (
	// ModeSummary drops INFO records from the stderr stream.
	ModeSummary Mode = iota
	// ModeDebug emits every record through the base text handler.
	ModeDebug
	// ModeQuiet also drops INFO records from the stderr stream.
	ModeQuiet
)

// ParseMode resolves the logging mode.
//
// An empty or unrecognized value selects summary mode. Debug mode streams
// records at every enabled level.
//
//	fmt.Println(ParseMode("off") == ModeQuiet) // true
func ParseMode(value string) Mode {
	if value == "debug" || value == "verbose" {
		return ModeDebug
	}

	if value == "quiet" || value == "off" || value == "silent" {
		return ModeQuiet
	}

	return ModeSummary
}

// Handler filters records before forwarding them to its [slog.Handler].
type Handler struct {
	base slog.Handler
	mode Mode
}

// Enabled checks whether the handler accepts a level.
//
// Debug mode delegates the check. Summary and quiet accept records at INFO or
// above for filtering by Handle.
//
// For example, a handler in ModeSummary returns false for slog.LevelDebug and
// true for slog.LevelInfo.
func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	if h.mode == ModeDebug {
		return h.base.Enabled(ctx, level)
	}

	return level >= slog.LevelInfo
}

const handleLogError = "write diagnostic log: %w"

// Handle forwards permitted records to the base handler.
//
// Summary and quiet omit INFO records from stderr. Debug mode forwards all
// enabled records.
//
// For example, in ModeSummary a WARN record with message "lint failed" writes
// to the base handler while an INFO record writes zero bytes.
func (h *Handler) Handle(ctx context.Context, record slog.Record) error {
	if h.mode == ModeDebug || record.Level >= slog.LevelWarn {
		if err := h.base.Handle(ctx, record); err != nil {
			// The base handler itself failed, so return its error to the caller.
			return fmt.Errorf(handleLogError, err)
		}
	}

	return nil
}

// WithAttrs creates a handler with additional attributes.
//
// It retains the current mode and passes the attributes to the base handler.
//
// For example, attaching attribute `path="go.mod"` emits `path=go.mod` on
// every subsequent warning event logged through the returned handler.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &Handler{base: h.base.WithAttrs(attrs), mode: h.mode}
}

// WithGroup creates a handler with an attribute group.
//
// It retains the current mode and opens the group on the base handler.
//
// For example, opening group "lint" prefixes a `path="go.mod"` warning field
// as `lint.path=go.mod`.
func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{base: h.base.WithGroup(name), mode: h.mode}
}

// New creates a handler for the stderr log stream.
//
// The selected mode determines which log levels the handler writes to the
// supplied writer.
//
// For example, `ModeDebug` writes an INFO `"build started"` record to stderr
// while `ModeSummary` omits it and writes only WARN and ERROR records.
func New(writer io.Writer, mode Mode) slog.Handler {
	level := slog.LevelInfo
	if mode == ModeDebug {
		level = slog.LevelDebug
	}

	base := slog.NewTextHandler(writer, &slog.HandlerOptions{Level: level})

	return &Handler{base: base, mode: mode}
}
