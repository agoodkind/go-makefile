package baseline

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

// baselineFinding removes baseline metadata and leading parent paths.
// It returns an empty string for blank lines and comments.
func baselineFinding(line, label string) string {
	if skipInput(line) {
		return ""
	}

	finding := line
	marker := "\t# " + label + ":"
	if before, _, ok := strings.Cut(line, marker); ok {
		finding = before
	}

	return stripDotDot(finding)
}

// compileFilter compiles an extended-regex filter pattern (the grep -E form the
// shell uses for exclude and scope). An empty pattern compiles to nil, meaning
// "no filter".
func compileFilter(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, nil
	}

	compiled, err := regexp.Compile(pattern)
	if err != nil {
		slog.Error("compile baseline filter", slog.String("pattern", pattern), slog.Any("err", err))

		return nil, fmt.Errorf("compile baseline filter %q: %w", pattern, err)
	}

	return compiled, nil
}

// baselineKeySet extracts findings, applies the exclusion and scope
// filters, and deduplicates the remaining keys. The statistics compare this
// set before and after a rewrite.
func baselineKeySet(
	baselineLines []string,
	label string,
	excludePattern string,
	scopePattern string,
) (map[string]struct{}, error) {
	exclude, err := compileFilter(excludePattern)
	if err != nil {
		return nil, err
	}

	scope, err := compileFilter(scopePattern)
	if err != nil {
		return nil, err
	}

	keys := map[string]struct{}{}

	for _, line := range baselineLines {
		finding := baselineFinding(line, label)
		if finding == "" {
			continue
		}

		if exclude != nil && exclude.MatchString(finding) {
			continue
		}

		if scope != nil && !scope.MatchString(finding) {
			continue
		}

		keys[Key(finding)] = struct{}{}
	}

	return keys, nil
}

// findingKeyList returns one key per raw finding. The list preserves
// order and duplicates.
func findingKeyList(findingsLines []string) []string {
	keys := make([]string, 0, len(findingsLines))
	for _, line := range findingsLines {
		if isBlank(line) {
			continue
		}

		keys = append(keys, Key(line))
	}

	return keys
}
