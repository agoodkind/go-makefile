package checkrun

import (
	"os"
	"regexp"
	"slices"

	"goodkind.io/go-makefile/config"
	"goodkind.io/go-makefile/internal/findings"
	"goodkind.io/go-makefile/internal/lint"
)

// ScopedGate reports findings for selected files or staged lines.
//
// The gate saves extracted findings before applying the scope. BASELINE
// controls whether it compares the selected findings with saved findings.
//
// For a finding outside the selected files:
//
//	passed, err := ScopedGate(name, raw, output, files, baseline, exclude,
//	    "", location, extract, write, ranges, compare, stdout)
//	// Result: passed is true and err is nil when the scope contains zero findings.
func ScopedGate(
	name string,
	rawPath string,
	findingsPath string,
	files []string,
	baselinePath string,
	excludePattern string,
	rangesFile string,
	location *regexp.Regexp,
	extract func(string, string, string) ([]string, int, error),
	write func(string, []string) error,
	loadRanges func(string) ([]findings.Range, error),
	compare func(string, []string, string, string, string, string) (bool, error),
	stdout func(string),
) (bool, error) {
	extracted, _, err := extract(rawPath, location.String(), excludePattern)
	if err != nil {
		return false, err
	}

	if err := write(findingsPath, extracted); err != nil {
		return false, err
	}

	label, filtered, err := scopedFindings(extracted, files, rangesFile, loadRanges)
	if err != nil {
		return false, err
	}

	if len(filtered) == 0 {
		stdout(name + ": OK (0 findings on " + label + ")\n")

		return true, nil
	}

	if os.Getenv(lint.BaselineEnv) != "" {
		return compare(
			name,
			filtered,
			baselinePath,
			"Fix the new findings before this gate will pass.",
			excludePattern,
			"",
		)
	}

	stdout(name + " findings on " + label + ":\n")

	for _, line := range filtered {
		stdout(line + "\n")
	}

	if slices.ContainsFunc(
		filtered,
		func(line string) bool {
			return !config.AdvisoryFinding(name, line)
		},
	) {
		MarkQualityViolation()
	}

	return false, nil
}

func scopedFindings(
	lines []string,
	files []string,
	rangesFile string,
	loadRanges func(string) ([]findings.Range, error),
) (string, []string, error) {
	if rangesFile == "" {
		return "listed files", lint.FilterScopedFindings(lines, files), nil
	}

	ranges, err := loadRanges(rangesFile)
	if err != nil {
		return "", nil, err
	}

	return "staged lines", findings.LineFilter(lines, ranges), nil
}
