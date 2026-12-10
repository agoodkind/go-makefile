package lint

import (
	"os"
	"regexp"
	"strconv"
	"strings"

	"goodkind.io/go-makefile/internal/findings"
)

// CaptureGocycloFindings runs gocyclo from the consumer's tool directory.
//
// The caller supplies target resolution and finding output for the active gate.
//
// Example:
//
//	status, err := CaptureGocycloFindings(raw, output, env, targets, capture, read, root, filter, sort, write)
func CaptureGocycloFindings(
	rawPath string,
	findingsPath string,
	lintEnvDefault func(string, string) string,
	gocycloTargets func() ([]string, error),
	captureCommand func(string, []string, string) (int, error),
	readFileLines func(string) ([]string, error),
	lintRoot func() string,
	filterExcluded func([]string, string) []string,
	sortedUnique func([]string) []string,
	writeFindingsFile func(string, []string) error,
) (int, error) {
	threshold, _ := strconv.Atoi(lintEnvDefault("GOCYCLO_OVER", "30"))
	excludePattern := ExcludePattern(
		lintEnvDefault("GOCYCLO_DEFAULT_EXCLUDE_PATHS", `_test\.go:`),
		os.Getenv("GOCYCLO_EXCLUDE_PATHS"),
	)
	targets, err := gocycloTargets()
	if err != nil {
		return 0, err
	}

	spec := lintEnvDefault("GOCYCLO_INSTALL", "github.com/fzipp/gocyclo/cmd/gocyclo@latest")
	gocycloPath, err := ManagedToolPath(spec, "gocyclo")
	if err != nil {
		return 0, err
	}

	args := append([]string{"-over", strconv.Itoa(threshold)}, targets...)
	status, err := captureCommand(gocycloPath, args, rawPath)
	if err != nil {
		return 0, err
	}

	rawLines, err := readFileLines(rawPath)
	if err != nil {
		return 0, err
	}

	transformed := GocycloTransform(rawLines, threshold)
	root := lintRoot()

	normalized := make([]string, 0, len(transformed))
	for _, line := range transformed {
		normalized = append(normalized, findings.NormalizePath(line, root, root))
	}

	filtered := filterExcluded(normalized, excludePattern)
	result := sortedUnique(filtered)
	if writeErr := writeFindingsFile(findingsPath, result); writeErr != nil {
		return 0, writeErr
	}

	return status, nil
}

// CaptureDeadcodeFindings runs the consumer's deadcode executable.
//
// It records findings with the source location and exclusion rules.
//
// Example:
//
//	err := CaptureDeadcodeFindings(raw, output, location, env, targets, capture, extract, write)
func CaptureDeadcodeFindings(
	rawPath string,
	findingsPath string,
	goLocationPattern *regexp.Regexp,
	lintEnvDefault func(string, string) string,
	expandedPackageTargets func([]string) ([]string, error),
	captureCommand func(string, []string, string) (int, error),
	extractFindings func(string, string, string) ([]string, int, error),
	writeFindingsFile func(string, []string) error,
) error {
	excludePattern := ExcludePattern(
		lintEnvDefault("DEADCODE_DEFAULT_EXCLUDE_PATHS", `_test\.go:`),
		os.Getenv("DEADCODE_EXCLUDE_PATHS"),
	)
	targets, err := expandedPackageTargets(
		strings.Fields(lintEnvDefault("DEADCODE_TARGETS", "./...")),
	)
	if err != nil {
		return err
	}

	spec := lintEnvDefault(deadcodeInstallEnv, deadcodeDefaultInstall)
	deadcodePath, err := ManagedToolPath(spec, "deadcode")
	if err != nil {
		return err
	}

	if _, err := captureCommand(deadcodePath, targets, rawPath); err != nil {
		return err
	}

	extracted, _, err := extractFindings(rawPath, goLocationPattern.String(), excludePattern)
	if err != nil {
		return err
	}

	return writeFindingsFile(findingsPath, extracted)
}
