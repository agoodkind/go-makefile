// Package findings implements the pure finding transforms. Each transform takes
// finding lines and its parameters, then returns the transformed lines. The
// package reads no file, no clock, and no process stream: the command layer in
// cmd/go-mk owns stdin, stdout, and file reads, mirroring the internal/baseline
// split. The ":" joins, the "\t" columns in baseline and range rows, and the
// per-action newline handling keep the byte format of the awk script this
// package replaced.
//
// =============================================================================
// findings
// =============================================================================
package findings

import (
	"regexp"
	"strconv"
	"strings"
)

// locationPattern matches the :line:col: run the awk collapses for keys and
// splits on for printing. It mirrors the awk regexp /:[0-9]+:[0-9]+:/ exactly.
var locationPattern = regexp.MustCompile(`:[0-9]+:[0-9]+:`)

// lineLocationPattern matches Go diagnostics that omit the column.
var lineLocationPattern = regexp.MustCompile(`^.+\.go:[0-9]+:[ \t]`)

// blankPattern matches a line that is empty or only spaces and tabs, mirroring
// the awk /^[ \t]*$/ test that drops blank baseline lines.
var blankPattern = regexp.MustCompile(`^[ \t]*$`)

// NormalizePath removes checkout and parent prefixes from a finding.
//
// It checks pwd and then cwd at the start of the line before removing leading
// parent segments. Diagnostics without a column use column one.
//
//	fmt.Println(NormalizePath("./main.go:5: note", "", "./")) // main.go:5:1: note
func NormalizePath(line, pwd, cwd string) string {
	out := line
	if pwd != "" && strings.HasPrefix(out, pwd) {
		out = out[len(pwd):]
	}

	if cwd != "" && strings.HasPrefix(out, cwd) {
		out = out[len(cwd):]
	}

	for strings.HasPrefix(out, "../") {
		out = out[len("../"):]
	}

	location := lineLocationPattern.FindStringIndex(out)
	if location == nil {
		return out
	}

	column := location[1] - len(": ")

	return out[:column] + ":1" + out[column:]
}

// Key reduces a finding to a stable identifier.
//
// It normalizes the path and removes the first line and column location. It
// preserves normalized lines that lack a location.
//
//	fmt.Println(Key("main.go:5:1: note", "", "")) // main.go::: note
func Key(line, pwd, cwd string) string {
	out := SourceLocationKey(ErrorExpressionKey(NormalizePath(line, pwd, cwd)))
	location := locationPattern.FindStringIndex(out)
	if location == nil {
		return out
	}

	return out[:location[0]] + ":::" + out[location[1]:]
}

// FindingPath extracts the path from a finding.
//
// It identifies the first line and column location and returns false when the
// finding lacks one.
//
//	path, ok := FindingPath("main.go:5:1: note")
//	fmt.Println(path, ok) // main.go true
func FindingPath(line string) (string, bool) {
	location := locationPattern.FindStringIndex(line)
	if location == nil {
		return "", false
	}

	return line[:location[0]], true
}

// Baseline extracts a finding from a baseline row.
//
// It skips blank rows and comments. It removes the metadata suffix for the
// supplied label and normalizes the remaining finding.
//
//	raw := "main.go:5:1: note\t# gocyclo: accepted"
//	line, ok := Baseline(raw, "gocyclo", "", "")
//	fmt.Println(line, ok) // main.go:5:1: note true
func Baseline(line, label, pwd, cwd string) (string, bool) {
	if blankPattern.MatchString(line) || strings.HasPrefix(line, "#") {
		return "", false
	}

	marker := "\t# " + label + ":"
	finding := line
	if before, _, ok := strings.Cut(line, marker); ok {
		finding = before
	}

	return NormalizePath(finding, pwd, cwd), true
}

// Map selects findings with keys in savedKeys.
//
// It reads saved keys exactly as supplied and preserves the finding order.
//
//	line := "pkg/source.go:1:1: finding"
//	savedKeys := map[string]struct{}{Key(line, "", ""): {}}
//	fmt.Println(Map([]string{line}, savedKeys, "", "")[0]) // Prints line.
func Map(lines []string, savedKeys map[string]struct{}, pwd, cwd string) []string {
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if _, ok := savedKeys[Key(line, pwd, cwd)]; ok {
			kept = append(kept, line)
		}
	}

	return kept
}

// Print formats a finding for display.
//
// It uses a separate indented message line when the finding includes a source
// location. The returned string ends with a newline.
//
//	text := Print("main.go:5:1: note", "", "")
//	fmt.Printf("%q", text) // "  main.go:5:1\n    note\n"
func Print(line, pwd, cwd string) string {
	out := NormalizePath(line, pwd, cwd)
	location := locationPattern.FindStringIndex(out)
	if location == nil {
		return "  " + out + "\n"
	}

	locationText := out[:location[1]-1]
	message := strings.TrimLeft(out[location[1]:], " \t")

	return "  " + locationText + "\n    " + message + "\n"
}

// Range is one diff hunk span the awk ranges action emits as file, start, end
// joined by tabs, and the linefilter action reads back to decide membership.
type Range struct {
	File  string
	Start int
	End   int
}

// hunkHeaderPattern matches the @@ -old +new @@ hunk header and captures the
// new-side start and optional count, mirroring how the awk reads $3 after the
// @@ field and splits on a comma.
var hunkHeaderPattern = regexp.MustCompile(`^@@ \S+ \+([0-9]+)(?:,([0-9]+))? @@`)

const diffRangeCountGroup = 2

// Ranges extracts source line spans from unified diff hunks.
//
// It ignores deleted files and zero-length hunks. A hunk without an explicit
// count covers one line.
//
//	diff := []string{"+++ b/main.go", "@@ -4 +4,2 @@"}
//	span := Ranges(diff)[0]
//	fmt.Println(span.File, span.Start, span.End) // main.go 4 5
func Ranges(lines []string) []Range {
	ranges := make([]Range, 0, len(lines))
	currentFile := ""

	for _, line := range lines {
		if strings.HasPrefix(line, "+++ ") {
			currentFile = parseDiffFile(line)

			continue
		}

		if currentFile == "" {
			continue
		}

		match := hunkHeaderPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}

		start, startErr := strconv.Atoi(match[1])
		if startErr != nil {
			continue
		}

		count := 1
		if match[diffRangeCountGroup] != "" {
			parsed, countErr := strconv.Atoi(match[diffRangeCountGroup])
			if countErr != nil {
				continue
			}

			count = parsed
		}

		if count <= 0 {
			continue
		}

		ranges = append(ranges, Range{File: currentFile, Start: start, End: start + count - 1})
	}

	return ranges
}

const diffHeaderMinimumFields = 2

// parseDiffFile extracts the file path from a "+++ " diff header, dropping a
// leading "b/" and mapping /dev/null to the empty string, matching the awk's
// handling of $2 on a "+++ " line.
func parseDiffFile(line string) string {
	fields := strings.Fields(line)
	if len(fields) < diffHeaderMinimumFields {
		return ""
	}

	file := strings.TrimPrefix(fields[1], "b/")
	if file == "/dev/null" {
		return ""
	}

	return file
}

// LineFilter selects findings inside the supplied source ranges.
//
// It reads the file and line from each finding and preserves input order.
//
//	lines := []string{"main.go:5:1: inside", "main.go:10:1: outside"}
//	ranges := []Range{{File: "main.go", Start: 4, End: 6}}
//	fmt.Println(LineFilter(lines, ranges)) // [main.go:5:1: inside]
func LineFilter(lines []string, ranges []Range) []string {
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		file, lineNumber := findingFileAndLine(line)
		if file == "" || lineNumber == 0 {
			continue
		}

		if rangesContain(ranges, file, lineNumber) {
			kept = append(kept, line)
		}
	}

	return kept
}

const findingLineField = 1

// findingFileAndLine splits a finding into its file path and line number using
// the awk convention: split on colon, field one is the path, field two coerced
// to an integer is the line. awk's numeric coercion of a non-numeric or absent
// field is zero, which the numeric-prefix helper reproduces.
func findingFileAndLine(line string) (string, int) {
	parts := strings.Split(line, ":")
	file := parts[0]
	if len(parts) <= findingLineField {
		return file, 0
	}

	lineNumber := awkNumericPrefix(parts[findingLineField])

	return file, lineNumber
}

// awkNumericPrefix reproduces awk's string-to-number coercion: it reads an
// optional leading sign and the leading run of digits and returns their value,
// yielding zero when the field has no leading digits. This matches parts[2] + 0
// in the awk for fields like "12abc" or the empty string.
func awkNumericPrefix(field string) int {
	trimmed := strings.TrimLeft(field, " \t")
	end := 0
	if end < len(trimmed) && (trimmed[end] == '+' || trimmed[end] == '-') {
		end++
	}

	digitsStart := end
	for end < len(trimmed) && trimmed[end] >= '0' && trimmed[end] <= '9' {
		end++
	}

	if end == digitsStart {
		return 0
	}

	value, err := strconv.Atoi(trimmed[:end])
	if err != nil {
		return 0
	}

	return value
}

// rangesContain reports whether the file and line fall inside any range,
// matching the awk inclusive bounds check start <= line <= end.
func rangesContain(ranges []Range, file string, lineNumber int) bool {
	for _, candidate := range ranges {
		if candidate.File != file {
			continue
		}

		if lineNumber >= candidate.Start && lineNumber <= candidate.End {
			return true
		}
	}

	return false
}
