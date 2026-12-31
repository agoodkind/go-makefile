package gomakecmd

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	formatting "goodkind.io/go-makefile/internal/format"
	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/logsummary"
)

const (
	errNoticeGolangiAnalysis sentinelError = "cannot analyze historical notices with GolangCI"
)

type captureMode int

const (
	captureStandard captureMode = iota
	captureNotice
)

// golangciCommand builds the golangci-lint argv for the run or fmt mode,
// mirroring golangci_command: the run mode uses GOLANGCI_LINT_RUN_FLAGS (or
// GOLANGCI_LINT_FLAGS) and the fmt mode uses GOLANGCI_LINT_FLAGS, both
// followed by GOLANGCI_LINT_TARGETS (default ./...). golangci-lint v2 does
// its own filesystem walk for "./..." rather than going through go list, so
// the run mode expands the default target through expandedPackageTargets to
// drop packages that live under nested git working trees. The fmt mode
// keeps the raw targets because the format gate is driven separately
// through moduleGoFiles, which applies the same filter to the resolved file
// list.
func golangciCommand(mode string) (string, []string, error) {
	binary, arguments, err := lint.GolangciCommand(
		mode,
		expandedPackageTargetsFor(golangciExcludePackagesEnv),
	)

	return binary, arguments, recordOperationError("assemble GolangCI command", err)
}

// golangciExcludePattern resolves the golangci exclude pattern from the
// default and extra path environment variables.
func golangciExcludePattern() string {
	return lint.ExcludePattern(
		os.Getenv(lint.GolangciDefaultExcludeEnv),
		os.Getenv(lint.GolangciExcludeEnv),
	)
}

// captureGolangciFindings runs golangci-lint, captures its output to
// rawPath, extracts the findings to findingsPath, and returns the run
// status and the number of out-of-tree findings dropped (see
// extractFindings), mirroring capture_golangci_findings.
func captureGolangciFindings(rawPath, findingsPath string) (int, int, error) {
	status, dropped, err := formatting.CaptureGolangci(
		rawPath,
		findingsPath,
		goFindingPattern,
		golangciCommand,
		captureCommand,
		extractFindings,
		golangciExcludePattern,
		writeFindingsFile,
		staticcheckResolveBin,
		staticcheckSelectedBin,
	)

	return status, dropped, recordOperationError("capture GolangCI findings", err)
}

func runLintTools() error {
	return recordOperationError(
		"prepare Go lint tools",
		lint.PrepareTools(installGoTool, executableFile),
	)
}

// ensureLintTools installs the golangci-lint tool trio for a standalone
// gate or fmt run, the work the lint-tools make prerequisite used to do.
// The aggregate run installs every tool once in prepareChecks and sets
// checksToolsPrepared, so the per-gate ensure is a no-op there and the
// install happens exactly once.
func ensureLintTools() error {
	if checksToolsPrepared {
		return nil
	}

	return runLintTools()
}

// runLintGolangci runs the golangci-lint gate, mirroring run_lint_golangci.
// It captures findings, gates them against the baseline, and on a tool
// failure with no findings prints the FAILED block with the raw output.
func runLintGolangci() int {
	if err := ensureMakeDir(); err != nil {
		return statusFromError(err)
	}

	if err := ensureLintTools(); err != nil {
		return statusFromError(err)
	}

	rawPath := filepath.Join(makeDir, "golangci-lint.raw.out")
	findingsPath := filepath.Join(makeDir, "golangci-lint.out")
	status, dropped, err := captureGolangciFindings(rawPath, findingsPath)
	if err != nil {
		return statusFromError(err)
	}

	if dropped > 0 {
		slog.Warn(
			"lint dropped out-of-tree findings",
			slog.String("gate", "golangci-lint"),
			slog.Int("count", dropped),
		)
		if !gateCollecting {
			writeStdout(outOfTreeNotice(dropped) + "\n")
		}
	}

	current, err := readFileLines(findingsPath)
	if err != nil {
		return statusFromError(err)
	}

	passed, err := runGateAndPrint(
		"golangci-lint",
		current,
		lintEnvDefault(lint.GolangciBaselineEnv, lint.DefaultGolangciBaseline),
		"Fix the new findings before this gate will pass.",
		golangciExcludePattern(),
		"",
	)
	if err != nil {
		return statusFromError(err)
	}

	cacheUsable := golangciCacheUsable(passed, status, len(current), dropped)
	if cacheUsable {
		reportGolangciRunToCI()
	}

	if !passed {
		return 1
	}

	if !cacheUsable {
		return reportToolFailure("golangci-lint", status, rawPath)
	}

	return 0
}

func golangciCacheUsable(passed bool, status int, findingCount int, dropped int) bool {
	return !passed || !toolFailedWithoutFindings(status, findingCount, dropped)
}

// runLintGolangciScope runs and gates a single linter or rule against its
// slice of the golangci baseline, mirroring run_lint_golangci_scope. It
// requires a scope from LINTER, RULE, or
// GOLANGCI_LINT_BASELINE_SCOPE_PATTERN.
func runLintGolangciScope() int {
	scopePattern := lint.GolangciScopePattern(
		os.Getenv(lint.GolangciScopePatternEnv),
		os.Getenv(lint.ScopeRuleEnv),
		os.Getenv(lint.ScopeLinterEnv),
	)
	if scopePattern == "" {
		writeStdout(
			"lint-golangci-scope: set LINTER=<name>, RULE=<name>, or GOLANGCI_LINT_BASELINE_SCOPE_PATTERN\n",
		)

		return cliUsageExitStatus
	}

	if err := ensureMakeDir(); err != nil {
		return statusFromError(err)
	}

	if err := ensureLintTools(); err != nil {
		return statusFromError(err)
	}

	rawPath := filepath.Join(makeDir, "golangci-lint-scope.raw.out")
	findingsPath := filepath.Join(makeDir, "golangci-lint-scope.out")
	if err := captureGolangciScopeFindings(rawPath, findingsPath); err != nil {
		return statusFromError(err)
	}

	current, err := readFileLines(findingsPath)
	if err != nil {
		return statusFromError(err)
	}

	passed, err := runGateAndPrint(
		"golangci-lint",
		current,
		lintEnvDefault(lint.GolangciBaselineEnv, lint.DefaultGolangciBaseline),
		"Fix the new findings before this gate will pass.",
		golangciExcludePattern(),
		scopePattern,
	)
	if err != nil {
		return statusFromError(err)
	}

	if !passed {
		return 1
	}

	return 0
}

// captureGolangciScopeFindings runs golangci-lint, optionally narrowed to a
// LINTER via --enable-only, captures its output, extracts the findings, and
// scopes them to the resolved scope pattern, mirroring
// capture_golangci_scope_findings.
func captureGolangciScopeFindings(rawPath, findingsPath string) error {
	return captureGolangciScope(rawPath, findingsPath, captureStandard)
}

func captureNoticeGolangciFindings(rawPath, findingsPath string) error {
	return captureGolangciScope(rawPath, findingsPath, captureNotice)
}

func captureGolangciScope(rawPath, findingsPath string, mode captureMode) error {
	binary, args, err := golangciCommand("run")
	if err != nil {
		return err
	}

	if linterName := os.Getenv(lint.ScopeLinterEnv); linterName != "" {
		scoped := make([]string, 0, len(args)+1)
		scoped = append(scoped, args[0], "--enable-only="+linterName)
		scoped = append(scoped, args[1:]...)
		args = scoped
	}

	if mode == captureNotice {
		args = append(args, "--issues-exit-code=0")
	}

	status, err := captureCommand(binary, args, rawPath)
	if err != nil {
		return err
	}

	if mode == captureNotice && status != 0 {
		output, err := os.ReadFile(rawPath)
		if err != nil {
			return recordOperationError("read captured notice findings", err)
		}

		return commandError{
			kind: errNoticeGolangiAnalysis,
			message: fmt.Sprintf(
				"notice golangci-lint capture failed (exit status %d):\n%s",
				status,
				output,
			),
		}
	}

	excludePattern := golangciExcludePattern()
	if mode == captureNotice {
		excludePattern = ""
	}

	extracted, _, err := extractFindings(rawPath, goFindingPattern.String(), excludePattern)
	if err != nil {
		return err
	}

	if mode == captureNotice {
		for _, finding := range extracted {
			if strings.HasSuffix(finding, "(typecheck)") {
				return commandError{
					kind:    errNoticeGolangiAnalysis,
					message: "notice golangci-lint could not type-check the source: " + finding,
				}
			}
		}

		extracted = filterExcluded(extracted, golangciExcludePattern())
	}

	scopePattern := lint.GolangciScopePattern(
		os.Getenv(lint.GolangciScopePatternEnv),
		os.Getenv(lint.ScopeRuleEnv),
		os.Getenv(lint.ScopeLinterEnv),
	)
	scoped := scopeLines(extracted, scopePattern)

	return writeFindingsFile(findingsPath, scoped)
}

// scopeLines keeps only the lines matching the scope pattern, mirroring
// go_mk_scope_file. An empty pattern is the pass-through case.
func scopeLines(lines []string, scopePattern string) []string {
	_, scopeRegexp, err := compilePatterns("", scopePattern)
	if err != nil {
		slog.Error("invalid lint scope", slog.String("scope", scopePattern), slog.Any("error", err))

		return nil
	}

	return lint.ScopeLines(lines, scopeRegexp)
}

// runLintFormat delegates the complete formatter comparison.
func runLintFormat() int {
	return formatting.RunGate(
		makeDir,
		ensureMakeDir,
		ensureLintTools,
		golangciFmtCommand,
		staticcheckResolveBin,
		staticcheckSelectedBin,
		captureCommand,
		gateCollecting,
		recordGateMarker,
		recordFailedGate,
		recordGateToolFailure,
		writeStdout,
		statusFromError,
	)
}

// captureGocycloFindings runs gocyclo, transforms its output, normalizes,
// filters, and returns the sorted unique findings plus the run status,
// mirroring capture_gocyclo_findings.
func captureGocycloFindings(rawPath, findingsPath string) (int, error) {
	result, err := lint.CaptureGocycloFindings(
		rawPath,
		findingsPath,
		lintEnvDefault,
		gocycloTargets,
		captureCommand,
		readFileLines,
		lintRoot,
		filterExcluded,
		sortedUnique,
		writeFindingsFile,
	)
	if err != nil {
		slog.Error(lint.CaptureGocycloOperation, slog.Any(logsummary.ErrorKey, err))

		return 0, fmt.Errorf(lint.CaptureGocycloErrorFormat, err)
	}

	return result, nil
}

// gocycloTargets resolves the gocyclo target file list. The make default
// for GOCYCLO_TARGETS is the unexpanded command substitution $(find . -name
// "*.go" ...): make passes it as a literal string rather than running it,
// so the shell relied on word-splitting to execute the find. go-mk must not
// pass that literal to gocyclo; when GOCYCLO_TARGETS is empty or is that
// unexpanded find expression, the file list is built by walking the tree in
// Go. A real explicit GOCYCLO_TARGETS is honored by splitting it into
// words.
func gocycloTargets() ([]string, error) {
	targetsText := os.Getenv(lint.GocycloTargetsEnv)
	if targetsText != "" && !isUnexpandedFindExpression(targetsText) {
		return splitWords(targetsText), nil
	}

	return findGoFiles()
}

// isUnexpandedFindExpression reports whether text is the make default
// GOCYCLO_TARGETS value: a $(find ...) command substitution that make left
// unexpanded. It matches the literal "$(find" prefix the shell would have
// run.
func isUnexpandedFindExpression(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "$(find")
}

// findGoFiles reproduces the shell default GOCYCLO_TARGETS find command by
// walking the working tree from "." in Go: it collects every *.go file,
// drops *_test.go files, and prunes the vendor, gen, and third_party
// directories plus any nested git working tree discovered under the current
// directory, returning each path as "./<path>" the way find prints it. It
// reads the filesystem, so it emits a boundary log.
func findGoFiles() ([]string, error) {
	slog.Info("lint find go files for gocyclo")
	roots, err := nestedWorktreeRoots()
	if err != nil {
		return nil, err
	}

	prunedDirs := map[string]struct{}{
		"vendor":      {},
		"gen":         {},
		"third_party": {},
	}
	files := make([]string, 0)
	walkErr := filepath.WalkDir(
		".",
		func(walkPath string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}

			if entry.IsDir() {
				if filepath.Dir(walkPath) == "." {
					if _, pruned := prunedDirs[entry.Name()]; pruned {
						return filepath.SkipDir
					}
				}

				if walkPath != "." && pathInAnyRoot("./"+filepath.ToSlash(walkPath), roots) {
					return filepath.SkipDir
				}

				return nil
			}

			name := entry.Name()
			if !strings.HasSuffix(name, ".go") {
				return nil
			}

			if strings.HasSuffix(name, "_test.go") {
				return nil
			}

			files = append(files, "./"+filepath.ToSlash(walkPath))

			return nil
		},
	)
	if walkErr != nil {
		return nil, recordOperationError("list Go sources for lint", walkErr)
	}

	return files, nil
}

// filterExcluded drops lines matching the exclude pattern, mirroring
// go_mk_filter_file. An empty pattern is the pass-through case.
func filterExcluded(lines []string, excludePattern string) []string {
	if excludePattern == "" {
		return lines
	}

	regexpValue, _, err := compilePatterns(excludePattern, "")
	if err != nil || regexpValue == nil {
		return lines
	}

	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if regexpValue.MatchString(line) {
			continue
		}

		kept = append(kept, line)
	}

	return kept
}

// runLintGocyclo runs the gocyclo gate, mirroring run_lint_gocyclo.
func runLintGocyclo() int {
	if err := ensureMakeDir(); err != nil {
		return statusFromError(err)
	}

	if !checksToolsPrepared {
		if err := installGoTool(
			lintEnvDefault(lint.GocycloInstallEnv, lint.DefaultGocycloInstall),
		); err != nil {
			return statusFromError(err)
		}
	}

	rawPath := filepath.Join(makeDir, "gocyclo.raw.out")
	findingsPath := filepath.Join(makeDir, "gocyclo.out")
	status, err := captureGocycloFindings(rawPath, findingsPath)
	if err != nil {
		return statusFromError(err)
	}

	current, err := readFileLines(findingsPath)
	if err != nil {
		return statusFromError(err)
	}

	excludePattern := lint.ExcludePattern(
		lintEnvDefault(lint.GocycloDefaultExcludeEnv, lint.DefaultGocycloExcludePattern),
		os.Getenv(lint.GocycloExcludeEnv),
	)
	passed, err := runGateAndPrint(
		"gocyclo",
		current,
		lintEnvDefault(lint.GocycloBaselineEnv, lint.DefaultGocycloBaseline),
		"Reduce the reported cyclomatic complexity before this gate will pass.",
		excludePattern,
		"",
	)
	if err != nil {
		return statusFromError(err)
	}

	if !passed {
		return 1
	}

	if status != 0 && len(current) == 0 {
		return reportToolFailure("gocyclo", status, rawPath)
	}

	return 0
}

// captureDeadcodeFindings runs deadcode, captures its output, and extracts
// the findings using the location pattern, mirroring
// capture_deadcode_findings.
func captureDeadcodeFindings(rawPath, findingsPath string) error {
	err := lint.CaptureDeadcodeFindings(
		rawPath,
		findingsPath,
		goLocationPattern,
		lintEnvDefault,
		expandedPackageTargetsFor(deadcodeExcludePackagesEnv),
		captureCommand,
		extractFindings,
		writeFindingsFile,
	)
	if err != nil {
		slog.Error(lint.CaptureDeadcodeOperation, slog.Any(logsummary.ErrorKey, err))

		return fmt.Errorf(lint.CaptureDeadcodeErrorFormat, err)
	}

	return nil
}

func runLintDeadcode() int {
	return lint.CheckDeadcode(
		makeDir,
		checksToolsPrepared,
		ensureMakeDir,
		lintEnvDefault,
		installGoTool,
		captureDeadcodeFindings,
		readFileLines,
		runGateAndPrint,
		statusFromError,
	)
}

// reportToolFailure prints the FAILED block for a tool that exited non-zero
// with no extracted findings, mirroring the shell's tool-failure tail. It
// reads the raw file, so it emits a boundary log via readFileContent.
func reportToolFailure(gateName string, status int, rawPath string) int {
	if gateCollecting {
		rest := []string{"Exit status: " + strconv.Itoa(status), "", "Output:"}
		if lines, err := readFileLines(rawPath); err == nil {
			rest = append(rest, lines...)
		}

		recordGateToolFailure(rest)
		recordFailedGate(gateName)

		return status
	}

	writeStdout(gateName + ": FAILED\n")
	writeStdout("  Exit status: " + strconv.Itoa(status) + "\n\n")
	writeStdout("Output:\n")
	if content, err := readFileContent(rawPath); err == nil {
		writeStdout(content)
	}

	recordFailedGate(gateName)

	return status
}

// readFileContent reads a file's full contents as a string, returning empty
// for a missing file. It reads a file, so it emits a boundary log via
// readFileLines semantics; here it reads bytes directly and logs at the
// boundary.
func readFileContent(path string) (string, error) {
	slog.Info("lint read file content", slog.String("path", path))
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}

		return "", recordOperationError("read captured linter output", err)
	}

	return string(data), nil
}
