package baseline

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

// Mode is a baseline update mode. The user-facing output never names a mode;
// the mode only selects which rows the rewriter keeps.
type Mode int

const (
	// ModeSync records every current finding and drops fixed in-scope rows.
	ModeSync Mode = iota
	// ModePruneFixed keeps only current findings already in the baseline.
	ModePruneFixed
	// ModeAcceptNew records every current finding and keeps every old row.
	ModeAcceptNew
)

// modeByName maps each accepted mode string to its Mode. "remove-fixed" is an
// alias for "prune-fixed".
var modeByName = map[string]Mode{
	"sync":         ModeSync,
	"prune-fixed":  ModePruneFixed,
	"remove-fixed": ModePruneFixed,
	"accept-new":   ModeAcceptNew,
}

var errUnknownMode = errors.New("unknown baseline update mode")

// ParseMode converts a mode string to a Mode.
//
// It accepts supported aliases and returns an error for unknown values.
//
//	mode, err := ParseMode("sync")
//	fmt.Println(err == nil && mode == ModeSync) // true
func ParseMode(value string) (Mode, error) {
	if mode, ok := modeByName[value]; ok {
		return mode, nil
	}

	slog.Error(
		"parse baseline update mode",
		slog.String("mode", value),
		slog.Any("err", errUnknownMode),
	)

	return 0, fmt.Errorf("%w: %s", errUnknownMode, value)
}

// isBlank reports whether a line is empty or only spaces and tabs, matching the
// awk /^[ \t]*$/ test.
func isBlank(line string) bool {
	for index := range len(line) {
		if line[index] != ' ' && line[index] != '\t' {
			return false
		}
	}

	return true
}

// skipInput reports whether an input line is ignored on read, matching the awk
// `line ~ /^[ \t]*$/ || line ~ /^#/` guard.
func skipInput(line string) bool {
	return isBlank(line) || strings.HasPrefix(line, "#")
}

func firstAddedFrom(metadata string) string {
	for field := range strings.FieldsSeq(metadata) {
		if strings.HasPrefix(field, "first_added=") {
			return field[len("first_added="):]
		}
	}

	return ""
}

// RewriteInput holds everything the rewriter needs for one baseline.
type RewriteInput struct {
	CurrentLines []string
	OldLines     []string
	Label        string
	Now          string
	ScopePattern string
	Mode         Mode
}

// RewriteBody returns the updated baseline rows.
//
// It preserves insertion order, first-added metadata, and rows outside the
// update scope. The caller adds the generated header.
//
//	input := RewriteInput{
//		CurrentLines: []string{"main.go:3:1: unused"},
//		Label:        "golangci-lint",
//		Now:          "2026-12-10T00:00:00Z",
//		Mode:         ModeSync,
//	}
//	lines, err := RewriteBody(input)
//	if err == nil {
//		fmt.Println(len(lines)) // 1
//	}
func RewriteBody(input RewriteInput) ([]string, error) {
	scopeRegexp, err := compileFilter(input.ScopePattern)
	if err != nil {
		return nil, err
	}

	switch input.Mode {
	case ModeSync, ModePruneFixed, ModeAcceptNew:
	default:
		return nil, nil
	}

	currentOrder, currentFound := currentRows(input.CurrentLines)
	oldOrder, oldFound := previousRows(input.OldLines, input.Label)
	var output []string

	for _, key := range currentOrder {
		previous, exists := oldFound[key]
		if input.Mode == ModePruneFixed && !exists {
			continue
		}

		firstAdded := previous.firstAdded
		if firstAdded == "" {
			firstAdded = input.Now
		}

		output = append(
			output,
			fmt.Sprintf(
				"%s\t# %s:first_added=%s last_seen=%s",
				currentFound[key],
				input.Label,
				firstAdded,
				input.Now,
			),
		)
	}

	for _, key := range oldOrder {
		if _, present := currentFound[key]; present {
			continue
		}

		row := oldFound[key]
		if input.Mode == ModeAcceptNew ||
			(scopeRegexp != nil && !scopeRegexp.MatchString(row.finding)) {
			output = append(output, row.line)
		}
	}

	return output, nil
}

func currentRows(lines []string) ([]string, map[string]string) {
	var order []string
	rows := make(map[string]string, len(lines))

	for _, line := range lines {
		if skipInput(line) {
			continue
		}

		key := Key(line)
		if _, seen := rows[key]; !seen {
			order = append(order, key)
		}

		rows[key] = line
	}

	return order, rows
}

type previousRow struct {
	line       string
	finding    string
	firstAdded string
}

func previousRows(lines []string, label string) ([]string, map[string]previousRow) {
	marker := "\t# " + label + ":"
	var order []string
	rows := make(map[string]previousRow, len(lines))

	for _, line := range lines {
		if skipInput(line) {
			continue
		}

		finding, metadata, _ := strings.Cut(line, marker)
		if finding == "" {
			continue
		}

		key := Key(finding)
		if _, seen := rows[key]; !seen {
			order = append(order, key)
		}

		rows[key] = previousRow{line: line, finding: finding, firstAdded: firstAddedFrom(metadata)}
	}

	return order, rows
}

// RenderFile formats a complete baseline file.
//
// It writes the generated timestamp first and appends the supplied rows.
//
//	body := RenderFile("Lint", "2026-12-09T00:00:00Z", nil)
//	fmt.Print(body) // # Lint: generated_at=2026-12-09T00:00:00Z
func RenderFile(title, now string, body []string) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "# %s: generated_at=%s\n", title, now)

	for _, line := range body {
		builder.WriteString(line)
		builder.WriteByte('\n')
	}

	return builder.String()
}
