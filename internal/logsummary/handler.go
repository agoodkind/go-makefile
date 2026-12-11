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
//	handler := New(io.Discard, ModeSummary)
//	fmt.Println(handler.Enabled(context.Background(), slog.LevelDebug)) // false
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
//	output := &bytes.Buffer{}
//	handler := New(output, ModeSummary)
//	record := slog.NewRecord(time.Time{}, slog.LevelWarn, "lint failed", 0)
//	err := handler.Handle(context.Background(), record)
//	fmt.Println(err, strings.Contains(output.String(), "lint failed")) // <nil> true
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
//	handler := New(os.Stderr, ModeSummary)
//	logger := slog.New(handler.WithAttrs([]slog.Attr{slog.String("path", "go.mod")}))
//	logger.Warn("lint incomplete") // Adds path=go.mod to the event.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &Handler{base: h.base.WithAttrs(attrs), mode: h.mode}
}

// WithGroup creates a handler with an attribute group.
//
// It retains the current mode and opens the group on the base handler.
//
//	handler := New(os.Stderr, ModeSummary)
//	logger := slog.New(handler.WithGroup("lint"))
//	logger.Warn("lint incomplete", "path", "go.mod") // Includes lint.path=go.mod.
func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{base: h.base.WithGroup(name), mode: h.mode}
}

// New creates a handler for the stderr log stream.
//
// The selected mode determines which log levels the handler writes to the
// supplied writer.
//
//	logger := slog.New(New(os.Stderr, ModeDebug))
//	logger.Info("build started") // Writes the event to stderr.
func New(writer io.Writer, mode Mode) slog.Handler {
	level := slog.LevelInfo
	if mode == ModeDebug {
		level = slog.LevelDebug
	}

	base := slog.NewTextHandler(writer, &slog.HandlerOptions{Level: level})

	return &Handler{base: base, mode: mode}
}
