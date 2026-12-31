package lint

import (
	"os"
	"regexp"
	"strconv"
	"strings"

	"goodkind.io/go-makefile/internal/findings"
)

const (
	// CaptureGocycloOperation identifies the gocyclo capture step.
	CaptureGocycloOperation = "capture gocyclo findings"
	// CaptureGocycloErrorFormat wraps gocyclo capture failures.
	CaptureGocycloErrorFormat = "capture gocyclo findings: %w"
	// CaptureDeadcodeOperation identifies the deadcode capture step.
	CaptureDeadcodeOperation = "capture deadcode findings"
	// CaptureDeadcodeErrorFormat wraps deadcode capture failures.
	CaptureDeadcodeErrorFormat = "capture deadcode findings: %w"
	// GocycloInstallEnv selects the gocyclo install specification.
	GocycloInstallEnv = "GOCYCLO_INSTALL"
	// DefaultGocycloInstall selects the upstream gocyclo package.
	DefaultGocycloInstall   = "github.com/fzipp/gocyclo/cmd/gocyclo@latest"
	gocycloThresholdEnv     = "GOCYCLO_OVER"
	gocycloDefaultThreshold = "30"
	// GocycloDefaultExcludeEnv configures the default gocyclo exclusions.
	GocycloDefaultExcludeEnv = "GOCYCLO_DEFAULT_EXCLUDE_PATHS"
	// GocycloExcludeEnv configures consumer gocyclo exclusions.
	GocycloExcludeEnv    = "GOCYCLO_EXCLUDE_PATHS"
	gocycloBinary        = "gocyclo"
	gocycloThresholdFlag = "-over"
	// DefaultGocycloExcludePattern excludes test files from gocyclo findings.
	DefaultGocycloExcludePattern = `_test\.go:`
	deadcodeFlagsEnv             = "DEADCODE_FLAGS"
	deadcodeRunFlagsEnv          = "DEADCODE_RUN_FLAGS"
	deadcodeTargetsEnv           = "DEADCODE_TARGETS"
	deadcodeDefaultTargets       = "./..."
)

// CaptureGocycloFindings runs gocyclo from the consumer's tool directory.
//
// The caller supplies target resolution and finding output for the active gate.
//
//	Raw row
//	42 main run main.go:10:1
//
//	Finding
//	main.go:10:1: gocyclo: complexity 42 over 30 in main run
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
	threshold, _ := strconv.Atoi(lintEnvDefault(gocycloThresholdEnv, gocycloDefaultThreshold))
	excludePattern := ExcludePattern(
		lintEnvDefault(GocycloDefaultExcludeEnv, DefaultGocycloExcludePattern),
		os.Getenv(GocycloExcludeEnv),
	)
	targets, err := gocycloTargets()
	if err != nil {
		return 0, err
	}

	spec := lintEnvDefault(GocycloInstallEnv, DefaultGocycloInstall)
	gocycloPath, err := ManagedToolPath(spec, gocycloBinary)
	if err != nil {
		return 0, err
	}

	args := append([]string{gocycloThresholdFlag, strconv.Itoa(threshold)}, targets...)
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
//	Raw output
//	cmd/service/main.go:38:6: unreachable func: staleHandler
//	cmd/service/main_test.go:22:6: unreachable func: oldFixture
//
//	Finding
//	cmd/service/main.go:38:6: unreachable func: staleHandler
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
		lintEnvDefault(deadcodeDefaultExcludeEnv, deadcodeDefaultExcludePattern),
		os.Getenv(deadcodeExcludeEnv),
	)
	targets, err := expandedPackageTargets(
		strings.Fields(lintEnvDefault(deadcodeTargetsEnv, deadcodeDefaultTargets)),
	)
	if err != nil {
		return err
	}

	moduleFlags, err := splitFlagWords(deadcodeFlagsEnv)
	if err != nil {
		return err
	}

	runFlags, err := splitFlagWords(deadcodeRunFlagsEnv)
	if err != nil {
		return err
	}

	spec := lintEnvDefault(DeadcodeInstallEnv, DefaultDeadcodeInstall)
	deadcodePath, err := ManagedToolPath(spec, deadcodeCheck)
	if err != nil {
		return err
	}

	arguments := make([]string, 0, len(moduleFlags)+len(runFlags)+len(targets))
	arguments = append(arguments, moduleFlags...)
	arguments = append(arguments, runFlags...)
	arguments = append(arguments, targets...)

	if _, err := captureCommand(deadcodePath, arguments, rawPath); err != nil {
		return err
	}

	extracted, _, err := extractFindings(rawPath, goLocationPattern.String(), excludePattern)
	if err != nil {
		return err
	}

	return writeFindingsFile(findingsPath, extracted)
}
