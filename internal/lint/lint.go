// Package lint ports the pure helpers from scripts/go-mk-lint.sh and the lint
// portions of scripts/go-mk-common.sh into Go. It holds the string-shaping
// logic the lint gates need: the exclude and scope regex builders, the
// golangci and staticcheck scope-pattern resolvers, the gocyclo awk transform,
// the scoped-package and scoped-finding filters, and the make-error-line
// filter the chain runner applies to aggregated output. The package never
// touches the filesystem, the clock, or the process streams: the command layer
// in cmd/go-mk owns running tools, reading and writing files, and printing,
// mirroring the internal/findings, internal/capture, and internal/lintgate
// split. Output is shaped to match the shell byte-for-byte.
//
// =============================================================================
// lint
// =============================================================================
package lint

import (
	"go/token"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	staticcheckExtraFlagsEnv     = "STATICCHECK_EXTRA_FLAGS"
	staticcheckExtraTestFlagsEnv = "STATICCHECK_EXTRA_TEST_FLAGS"
)

// StaticcheckFlagsText combines the configured production and test flags.
//
// An exact scope selects its enabled configured analyzer. Other scopes
// preserve the combined settings.
//
// For example, test flags follow production flags:
//
//	STATICCHECK_EXTRA_FLAGS="-first" STATICCHECK_EXTRA_TEST_FLAGS="-second"
func StaticcheckFlagsText() string {
	configured := strings.TrimSpace(
		os.Getenv(staticcheckExtraFlagsEnv) + " " + os.Getenv(staticcheckExtraTestFlagsEnv),
	)
	scope := os.Getenv(StaticcheckScopePatternEnv)
	if analyzer, exact := strings.CutSuffix(scope, ":"); exact && token.IsIdentifier(analyzer) {
		for word := range strings.FieldsSeq(configured) {
			name, value, flag := parseStaticcheckFlagWord(word)
			if flag && name == analyzer && value != falseFlagValue && value != "0" {
				return "-" + analyzer
			}
		}
	}

	return configured
}

// ExcludePattern joins the default and extra exclude patterns.
//
// It splits the supplied comma-separated patterns, drops empty fields, and
// joins the result as a regular expression alternation.
//
//	pattern := ExcludePattern("vendor,generated", "third_party")
//	fmt.Println(pattern) // vendor|generated|third_party
func ExcludePattern(defaultPatterns, extraPatterns string) string {
	combined := defaultPatterns + "," + extraPatterns
	fields := make([]string, 0)

	for field := range strings.SplitSeq(combined, ",") {
		if field != "" {
			fields = append(fields, field)
		}
	}

	return strings.Join(fields, "|")
}

const (
	testFileExcludePath  = `_test\.go:`
	falseFlagValue       = "false"
	gocycloMinimumFields = 4
)

var staticcheckTestFileFlags = map[string]struct{}{
	"filenameprefix": {},
	"argumentlines":  {},
	"testdouble":     {},
	"testpackage":    {},
	"testassert":     {},
	"testsourcefile": {},
	"testseam":       {},
}

// StaticcheckDefaultExcludePaths computes the default test exclusion.
//
// It removes the test-file exclusion when an enabled analyzer reports
// findings in tests. Other entries retain their order.
//
//	defaults := "vendor,_test\\.go:"
//	fmt.Println(StaticcheckDefaultExcludePaths(defaults, "-testassert")) // vendor
func StaticcheckDefaultExcludePaths(defaultPatterns, flagsText string) string {
	if !staticcheckTestFileFlagEnabled(flagsText) {
		return defaultPatterns
	}

	kept := make([]string, 0)

	for field := range strings.SplitSeq(defaultPatterns, ",") {
		if field == testFileExcludePath {
			continue
		}

		kept = append(kept, field)
	}

	return strings.Join(kept, ",")
}

// A flag is enabled unless its value is false or 0, matching
// StaticcheckScopePattern.
func staticcheckTestFileFlagEnabled(flagsText string) bool {
	for word := range strings.FieldsSeq(flagsText) {
		name, value, isFlag := parseStaticcheckFlagWord(word)
		if !isFlag || value == "false" || value == "0" {
			continue
		}

		if _, ok := staticcheckTestFileFlags[name]; ok {
			return true
		}
	}

	return false
}

// GolangciScopePattern computes the scope for a GolangCI lint run.
//
// An explicit regular expression takes priority. Otherwise it uses the
// supplied rule or linter to select matching findings.
//
//	pattern := GolangciScopePattern("", "", "errcheck")
//	fmt.Println(regexp.MustCompile(pattern).MatchString("unhandled error (errcheck)")) // true
func GolangciScopePattern(explicit, rule, linter string) string {
	if explicit != "" {
		return explicit
	}

	if rule != "" {
		if linter != "" {
			return rule + `:.*\(` + linter + `\)$`
		}

		return rule + ":"
	}

	if linter != "" {
		return `\(` + linter + `\)$`
	}

	return ""
}

// GocycloTransform converts complexity output into findings.
//
// It parses the complexity, symbol, and location from each line. It skips
// lines with fewer than four fields and preserves input order.
//
//	lines := []string{"31 app Read src.go:19:2"}
//	fmt.Println(GocycloTransform(lines, 30)[0])
//	// src.go:19:2: gocyclo: complexity 31 over 30 in app Read
func GocycloTransform(lines []string, threshold int) []string {
	out := make([]string, 0, len(lines))
	thresholdText := strconv.Itoa(threshold)

	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < gocycloMinimumFields {
			continue
		}

		complexity := fields[0]
		location := fields[len(fields)-1]
		symbol := strings.Join(fields[1:len(fields)-1], " ")
		out = append(
			out,
			location+": gocyclo: complexity "+complexity+" over "+thresholdText+" in "+symbol,
		)
	}

	return out
}

// ScopedPackagesFromFiles selects package targets from file paths.
//
// It sorts and deduplicates the directories and prefixes each target with ./.
//
//	files := []string{"cmd/main.go", "cmd/run.go", "internal/parse.go"}
//	fmt.Println(ScopedPackagesFromFiles(files)) // [./cmd ./internal]
func ScopedPackagesFromFiles(files []string) []string {
	seen := make(map[string]struct{}, len(files))
	for _, file := range files {
		if file == "" {
			continue
		}

		directory := path.Dir(file)
		seen["./"+directory] = struct{}{}
	}

	packages := make([]string, 0, len(seen))
	for pkg := range seen {
		packages = append(packages, pkg)
	}

	sort.Strings(packages)

	return packages
}

// FilterScopedFindings selects findings from the specified files.
//
// It matches each exact file path followed by a colon and preserves input
// order.
//
//	lines := []string{"main.go:5:1: note", "main_test.go:9:1: note"}
//	fmt.Println(FilterScopedFindings(lines, []string{"main.go"})) // [main.go:5:1: note]
func FilterScopedFindings(lines, files []string) []string {
	keep := make([]string, 0)

	for _, file := range files {
		if file != "" {
			keep = append(keep, file+":")
		}
	}

	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		for _, prefix := range keep {
			if strings.HasPrefix(line, prefix) {
				kept = append(kept, line)

				break
			}
		}
	}

	return kept
}

// makeErrorLine matches the recursive-make error summary lines the chain runner
// strips from aggregated gate output, mirroring the awk negation
// !/^make(\[[0-9]+\])?: \*\*\* \[[^]]+\] Error [0-9]+$/.
var makeErrorLine = regexp.MustCompile(`^make(\[[0-9]+\])?: \*\*\* \[[^]]+\] Error [0-9]+$`)

// FilterMakeErrorLines removes recursive make error summaries.
//
// It leaves the original lint diagnostics in their input order.
//
//	output := []string{"main.go:5:1: note", "make[1]: *** [lint] Error 1"}
//	fmt.Println(FilterMakeErrorLines(output)) // [main.go:5:1: note]
func FilterMakeErrorLines(lines []string) []string {
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if makeErrorLine.MatchString(line) {
			continue
		}

		kept = append(kept, line)
	}

	return kept
}

// DedupeFailedGates lists each failed gate once.
//
// It preserves the order in which the gates first failed.
//
//	names := []string{"vet", "lint-format", "vet", ""}
//	fmt.Println(DedupeFailedGates(names)) // [vet lint-format]
func DedupeFailedGates(names []string) []string {
	seen := make(map[string]struct{}, len(names))

	out := make([]string, 0, len(names))
	for _, name := range names {
		if name == "" {
			continue
		}

		if _, ok := seen[name]; ok {
			continue
		}

		seen[name] = struct{}{}
		out = append(out, name)
	}

	return out
}

// staticcheckFlagScopePatterns maps a staticcheck-extra flag name to the
// baseline scope regex that narrows the gate to that flag's findings, mirroring
// go_mk_staticcheck_scope_pattern_for_flag. No flag has a default scope
// mapping today, so any enabled flag collapses the scope to empty (the gate
// then runs unscoped).
var staticcheckFlagScopePatterns = map[string]string{}

// StaticcheckScopePattern computes the scope for a staticcheck-extra run.
//
// An explicit regular expression takes priority. When any enabled analyzer
// lacks a scope mapping, the function returns an empty scope.
//
//	fmt.Printf("%q", StaticcheckScopePattern("", "-testassert")) // ""
func StaticcheckScopePattern(explicit, flagsText string) string {
	if explicit != "" {
		return explicit
	}

	if strings.TrimSpace(flagsText) == "" {
		return ""
	}

	patterns := make([]string, 0)

	for word := range strings.FieldsSeq(flagsText) {
		name, value, isFlag := parseStaticcheckFlagWord(word)
		if !isFlag {
			continue
		}

		if value == "false" || value == "0" {
			continue
		}

		pattern, ok := staticcheckFlagScopePatterns[name]
		if !ok {
			return ""
		}

		patterns = append(patterns, pattern)
	}

	if len(patterns) == 0 {
		return ""
	}

	return strings.Join(patterns, "|")
}

// parseStaticcheckFlagWord splits the flag name from its value. The forms
// --name and -name default to true. A word without a leading dash is not a
// flag.
func parseStaticcheckFlagWord(word string) (name, value string, isFlag bool) {
	trimmed := strings.TrimLeft(word, "-")
	if trimmed == word || trimmed == "" {
		return "", "", false
	}

	if before, after, ok := strings.Cut(trimmed, "="); ok {
		return before, after, true
	}

	return trimmed, "true", true
}

// StaticcheckSuppressFixed reports whether to omit the fixed finding count.
//
// It returns true when flags select analyzers without a resolved scope.
//
//	fmt.Println(StaticcheckSuppressFixed("-testassert", "")) // true
func StaticcheckSuppressFixed(flagsText, scopePattern string) bool {
	return strings.TrimSpace(flagsText) != "" && scopePattern == ""
}

// Slugify prepares a bypass token for comparison.
//
// It lowercases ASCII letters and preserves ASCII digits, underscores, and
// hyphens.
//
//	fmt.Println(Slugify("Build: Tar_1-rc")) // buildtar_1-rc
func Slugify(text string) string {
	var builder strings.Builder

	for _, char := range text {
		switch {
		case char >= 'A' && char <= 'Z':
			builder.WriteRune(char + ('a' - 'A'))
		case char >= 'a' && char <= 'z':
			builder.WriteRune(char)
		case char >= '0' && char <= '9':
			builder.WriteRune(char)
		case char == '_' || char == '-':
			builder.WriteRune(char)
		}
	}

	return builder.String()
}
