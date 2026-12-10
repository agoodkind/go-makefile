package gomakecmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"goodkind.io/go-makefile/internal/capture"
	"goodkind.io/go-makefile/internal/findings"
	"goodkind.io/go-makefile/internal/findings/extract"
	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/lintgate"
	"goodkind.io/go-makefile/internal/logsummary"
	"goodkind.io/go-makefile/internal/report"
)

// goFindingPattern and goLocationPattern mirror GO_MK_GO_FINDING_PATTERN
// and GO_MK_GO_LOCATION_PATTERN from scripts/go-mk-lint.sh. The first
// matches a golangci-style "file:line:col: message" line or a trailing
// "(linter)" tag; the second matches only the leading location prefix used
// by deadcode and the scoped gates.
var (
	goFindingPattern = regexp.MustCompile(
		`^[^[:space:]][^:]+:[0-9]+:[0-9]+: |^[^[:space:]].*\([[:alnum:]_-]+\)$`,
	)
	goLocationPattern = regexp.MustCompile(`^[^[:space:]][^:]+:[0-9]+:[0-9]+:`)
)

// lintEnvDefault returns the environment variable value or the supplied
// default when the variable is empty or unset, mirroring the shell
// ${VAR:-def}.
func lintEnvDefault(name, fallback string) string {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}

	return value
}

// makeDir is the .make directory under the repository root, where the gates
// write their raw, findings, key, and failed-gate files. It mirrors the
// hardcoded ".make" the shell uses relative to the working directory.
const makeDir = ".make"

// golangciCacheDirName is the base name of golangci-lint's results cache
// under .make. A platform-matrix pass appends its target to it, so every
// cache directory a run can produce starts with this name.
const golangciCacheDirName = "golangci-cache"

// ensureMakeDir creates the .make directory, mirroring the shell's mkdir -p
// .make before each gate. It emits a boundary log because it mutates the
// filesystem.
func ensureMakeDir() error {
	slog.Info("lint ensure make dir", slog.String("dir", makeDir))

	return recordOperationError("create build cache directory", os.MkdirAll(makeDir, 0o755))
}

// lintCommand is the named enum of lint-* subcommands runLint dispatches,
// one per case label ported from go-mk-lint.sh. A named string type lets
// the compiler reason about the closed set and keeps the dispatch switch
// off bare string literals, satisfying the bare-string-switch analyzer.
type lintCommand string

const (
	cmdLint                    lintCommand = "lint"
	cmdLintTools               lintCommand = "lint-tools"
	cmdLintGolangci            lintCommand = "lint-golangci"
	cmdLintGolangciScope       lintCommand = "lint-golangci-scope"
	cmdLintFormat              lintCommand = "lint-format"
	cmdLintGocyclo             lintCommand = "lint-gocyclo"
	cmdLintDeadcode            lintCommand = "lint-deadcode"
	cmdLintFiles               lintCommand = "lint-files"
	cmdLintDiff                lintCommand = "lint-diff"
	cmdFmt                     lintCommand = "fmt"
	cmdVet                     lintCommand = "vet"
	cmdTest                    lintCommand = "test"
	cmdGovulncheck             lintCommand = "govulncheck"
	cmdCaptureGolangci         lintCommand = "capture-golangci"
	cmdCaptureGolangciBaseline lintCommand = "capture-golangci-baseline"
	cmdCaptureGolangciScope    lintCommand = "capture-golangci-scope"
	cmdCaptureGocyclo          lintCommand = "capture-gocyclo"
	cmdCaptureDeadcode         lintCommand = "capture-deadcode"
	cmdStaticcheckExtra        lintCommand = "staticcheck-extra"
	cmdStaticcheckExtraBin     lintCommand = "staticcheck-extra-bin"
	cmdStaticcheckExtraCapture lintCommand = "staticcheck-extra-capture"
)

// runLint runs the requested lint subcommand and returns its exit code.
func runLint(command string, args []string) int {
	switch lintCommand(command) {
	case cmdLint:
		return runLintChain()
	case cmdLintTools:
		return statusFromError(runLintTools())
	case cmdLintGolangci:
		return runAcrossPlatforms(runLintGolangci)
	case cmdLintGolangciScope:
		return runLintGolangciScope()
	case cmdLintFormat:
		return runAcrossPlatforms(runLintFormat)
	case cmdLintGocyclo:
		return runAcrossPlatforms(runLintGocyclo)
	case cmdLintDeadcode:
		return runAcrossPlatforms(runLintDeadcode)
	case cmdLintFiles:
		return runLintFiles()
	case cmdLintDiff:
		return runLintDiff()
	case cmdFmt:
		return statusFromError(runFmt())
	case cmdVet:
		return runAcrossPlatforms(func() int { return statusFromError(runVet()) })
	case cmdTest:
		return statusFromError(runTest())
	case cmdGovulncheck:
		return runStandaloneGovulncheck()
	case cmdCaptureGolangci:
		return statusFromError(runCaptureGolangci(args))
	case cmdCaptureGolangciBaseline:
		return statusFromError(runCaptureGolangciBaseline(args))
	case cmdCaptureGolangciScope:
		return statusFromError(runCaptureGolangciScope(args))
	case cmdCaptureGocyclo:
		return statusFromError(runCaptureGocyclo(args))
	case cmdCaptureDeadcode:
		return statusFromError(runCaptureDeadcode(args))
	case cmdStaticcheckExtra:
		return runAcrossPlatforms(runStaticcheckExtra)
	case cmdStaticcheckExtraBin:
		return runStaticcheckBin()
	case cmdStaticcheckExtraCapture:
		return runStaticcheckCapture(args)
	default:
		return 0
	}
}

// statusFromError converts an error to a process exit code: nil is 0,
// anything else is 1, matching how the shell functions return non-zero on
// failure.
func statusFromError(err error) int {
	if err != nil {
		writeStderr("go-mk: " + err.Error() + "\n")

		return 1
	}

	return 0
}

// recordFailedGate appends a gate name to .make/lint.failed so the chain
// runner can list the failed gates, mirroring go_mk_record_failed_gate. It
// emits a boundary log because it mutates the filesystem.
func recordFailedGate(gateName string) {
	slog.Info("lint record failed gate", slog.String("gate", gateName))
	if err := os.MkdirAll(makeDir, 0o755); err != nil {
		slog.Error("lint could not create make dir", slog.String("err", err.Error()))

		return
	}

	path := filepath.Join(makeDir, "lint.failed")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		slog.Error("lint could not open failed-gate file", slog.String("err", err.Error()))

		return
	}

	defer func() { _ = file.Close() }()
	if _, err := file.WriteString(gateName + "\n"); err != nil {
		slog.Error("lint could not write failed-gate file", slog.String("err", err.Error()))
	}
}

// splitWords splits a string on whitespace, mirroring the shell
// word-splitting go_mk_split_words performs on flag and target lists. It
// does not honor shell quoting; the make layer passes already-tokenizable
// strings.
func splitWords(text string) []string {
	return strings.Fields(text)
}

// captureCommand runs name with args under the lint GOMAXPROCS/GOFLAGS
// environment and writes combined output to outputPath, returning the
// captured exit status. It mirrors go_mk_run_lint_capture: a non-zero
// command exit is returned as a status, not a Go error; a real failure
// (exec not found, output write error) is returned as an error. The
// boundary log lives in capture.Run.
func captureCommand(name string, args []string, outputPath string) (int, error) {
	result, err := lint.CaptureTool(
		name,
		args,
		lintEnv(),
		hostLintEnv(),
		executableFile,
		outputPath,
	)
	if err != nil {
		slog.Error(lint.CaptureCommandOperation, slog.Any(logsummary.ErrorKey, err))

		return 0, fmt.Errorf(lint.CaptureCommandErrorFormat, err)
	}

	return result, nil
}

// lintEnv builds the environment for a captured lint command, mirroring
// go_mk_run_lint_cpu: it resolves the host concurrency, sets GOMAXPROCS to
// it, and rewrites GOFLAGS to carry -p=<concurrency>. When the resolved
// concurrency is zero the shell runs the command unchanged; go-mk never
// resolves zero from the host, so this always sets the two variables.
func lintEnv() []string {
	concurrency := capture.HostConcurrency()
	env := os.Environ()
	env = setEnvVar(env, lint.GoMaxProcsEnv, strconv.Itoa(concurrency))
	env = setEnvVar(
		env,
		lint.GoFlagsEnv,
		capture.LintGOFLAGS(os.Getenv(lint.GoFlagsEnv), concurrency),
	)
	// A platform-matrix pass forces GOOS/GOARCH so the gates analyze the build
	// for that target, overriding the host and any caller-set value. This is
	// what makes the matrix non-bypassable: an empty or darwin host GOOS is
	// replaced for each declared platform, so a single gate or an unset GOOS
	// still runs the full set.
	if activePlatform.goos != "" {
		env = setEnvVar(env, lint.GoOSEnv, activePlatform.goos)
		env = setEnvVar(env, lint.GoArchEnv, activePlatform.goarch)
		// A pass for any target the host cannot compile natively must not
		// inherit the host C toolchain. A cgo consumer's CI job exports CC for
		// its native target, and with CC set Go enables cgo even for a cross
		// build, so the pass would compile runtime/cgo with the wrong compiler
		// and fail before analyzing anything. Architecture counts as much as
		// operating system here: an amd64 host has no arm64 C compiler either.
		// Go's own default for a cross build without a toolchain is cgo off, so
		// match it. A caller that really has a cross toolchain declares it
		// through GO_MK_CC.
		crossTarget := activePlatform.goos != runtime.GOOS ||
			activePlatform.goarch != runtime.GOARCH
		if crossTarget && strings.TrimSpace(os.Getenv(lint.CompilerOverrideEnv)) == "" {
			env = setEnvVar(env, lint.CGOEnabledEnv, "0")
		}
	}

	// Isolate golangci-lint's content-addressed results cache per worktree, and
	// per platform during a matrix run, so a sibling worktree or a different
	// target cannot poison this run with stored absolute paths. A caller-set
	// value is respected. Only golangci-lint reads this variable, so other tools
	// are unaffected. golangci-lint requires an absolute cache path, so resolve
	// it against the working directory; if that resolution fails, leave the
	// variable unset and let golangci-lint fall back to its default cache.
	if os.Getenv(lint.GolangciCacheEnv) == "" {
		if cacheDir, absErr := filepath.Abs(golangciCacheDir()); absErr == nil {
			env = setEnvVar(env, lint.GolangciCacheEnv, cacheDir)
		}
	}

	return env
}

// golangciCacheDir returns the working-directory-relative directory
// golangci-lint writes its content-addressed results cache to. A
// platform-matrix pass gets its own directory per target so one target's
// stored absolute paths cannot poison another's. The cache manifest reports
// this path so continuous integration can persist the same directory
// between runs rather than reanalyzing every package on every run.
func golangciCacheDir() string {
	if activePlatform.goos != "" {
		return filepath.Join(
			makeDir,
			golangciCacheDirName+"-"+activePlatform.goos+"-"+activePlatform.goarch,
		)
	}

	return filepath.Join(makeDir, golangciCacheDirName)
}

// golangciCachePatterns returns the globs matching every golangci-lint
// cache directory a build can produce: the plain directory, the per-target
// directories a platform-matrix pass creates, and the directories a nested
// module creates when a target lints it in its own working directory.
// Continuous integration caches these patterns, so together they must match
// whatever golangciCacheDir chooses, at whatever depth the target that
// chose it ran.
//
// The depth is covered by two patterns rather than one recursive glob
// because implementations disagree on whether a leading ** may match zero
// path segments. Naming the working directory itself removes that
// ambiguity.
func golangciCachePatterns() []string {
	return []string{
		filepath.Join(makeDir, golangciCacheDirName+"*"),
		filepath.Join("**", makeDir, golangciCacheDirName+"*"),
	}
}

// setEnvVar replaces or appends a KEY=VALUE entry in an environment slice,
// returning the updated slice.
func setEnvVar(env []string, key, value string) []string {
	prefix := key + "="

	for index, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			env[index] = prefix + value

			return env
		}
	}

	return append(env, prefix+value)
}

// runLintCPU runs name with args under the lint concurrency environment,
// streaming stdout and stderr to the process streams, mirroring
// go_mk_run_lint_cpu for the fmt/vet/test/govulncheck passes that print
// directly. The boundary log is emitted here because this runs a process.
func runLintCPU(name string, args []string) error {
	err := lint.RunTool(name, args, lintEnv(), hostLintEnv(), executableFile)
	if err != nil {
		slog.Error(lint.RunCommandOperation, slog.Any(logsummary.ErrorKey, err))

		return fmt.Errorf(lint.RunCommandErrorFormat, err)
	}

	return nil
}

// goEnvPath returns the value of `go env <name>`, used to locate $(go env
// GOPATH)/bin for the installed tool binaries. The boundary log is emitted
// because this runs a process.
func goEnvPath(name string) (string, error) {
	slog.Info("lint resolve go env", slog.String("var", name))
	out, err := exec.CommandContext(context.Background(), "go", "env", name).Output()
	if err != nil {
		return "", recordOperationError("read Go environment", err)
	}

	return strings.TrimSpace(string(out)), nil
}

// hostLintEnv is lintEnv without the platform-matrix override. Tool binaries
// (golangci-lint, gocyclo, deadcode, govulncheck, the staticcheck-extra
// analyzer) must be built for and run on the host, so installing or building
// them must ignore the active target platform; only the analysis run that
// follows applies GOOS/GOARCH so the tool inspects the target build.
func hostLintEnv() []string {
	saved := activePlatform
	activePlatform = emptyPlatform
	env := lintEnv()
	activePlatform = saved

	return env
}

// installGoTool runs `go install <spec>` under the lint concurrency
// environment, mirroring go_mk_install_go_tool. It uses the host
// environment so a matrix pass never cross-compiles a tool binary the host
// then cannot run. The boundary log is emitted because this runs a process.
func installGoTool(spec string) error {
	err := lint.InstallTool(spec, hostLintEnv())
	if err != nil {
		slog.Error(lint.InstallToolOperation, slog.Any(logsummary.ErrorKey, err))

		return fmt.Errorf(lint.InstallToolErrorFormat, err)
	}

	return nil
}

// extractFindings reads a raw capture file, keeps lines matching
// matchPattern, normalizes each path against the repository root, drops
// lines matching the exclude pattern, and returns the sorted unique
// findings, mirroring go_mk_extract_findings. It also drops findings whose
// file does not resolve to an existing file inside the worktree root and
// returns how many it dropped: golangci-lint's results cache is
// content-addressed, so an identical file linted earlier in a now-deleted
// sibling worktree is replayed with that worktree's path, which
// NormalizePath would otherwise launder into a repo-local-looking path and
// surface as a false new finding. It reads files, so it emits a boundary
// log.
func extractFindings(rawPath, matchPattern, excludePattern string) ([]string, int, error) {
	findings, dropped, err := extract.Findings(
		rawPath,
		matchPattern,
		excludePattern,
		readFileLines,
		lintRoot,
		findingResolvesInTree,
		sortedUnique,
	)

	return findings, dropped, recordOperationError("extract linter findings", err)
}

// findingResolvesInTree reports whether the file named by a normalized
// finding path is an existing file at or under the worktree root. A
// relative path is joined to root; an absolute path is accepted only when
// it lies under root. The containment check catches an absolute foreign
// path, and the existence check catches a relative path that NormalizePath
// left pointing at a deleted sibling worktree (its top segment is the
// sibling's name, which is absent under root). A stat error other than
// not-exist is treated as resolved, so a transient filesystem error never
// silently drops a real finding. An empty path resolves, so a finding with
// no parseable path is kept unchanged.
func findingResolvesInTree(path, root string) bool {
	if path == "" {
		return true
	}

	rootClean := filepath.Clean(root)
	var target string
	if filepath.IsAbs(path) {
		target = filepath.Clean(path)
	} else {
		target = filepath.Clean(filepath.Join(rootClean, path))
	}

	if target != rootClean && !strings.HasPrefix(target, rootClean+string(filepath.Separator)) {
		return false
	}

	if _, statErr := os.Stat(target); statErr != nil {
		return !os.IsNotExist(statErr)
	}

	return true
}

// toolFailedWithoutFindings reports whether a non-zero tool exit with no
// surfaced findings should be treated as a tool failure. When findings were
// dropped as out-of-tree (a stale content-addressed cache replaying a
// deleted sibling worktree's paths), the non-zero exit is explained by
// those dropped findings, so the empty findings list is expected and is not
// a tool failure.
func toolFailedWithoutFindings(status, findingCount, droppedOutOfTree int) bool {
	return status != 0 && findingCount == 0 && droppedOutOfTree == 0
}

// outOfTreeNotice renders the user-facing line the golangci gate prints when
// extractFindings dropped findings whose paths point outside the worktree,
// which a stale content-addressed lint cache replays from a deleted sibling
// worktree.
func outOfTreeNotice(dropped int) string {
	return "ignored " + strconv.Itoa(dropped) +
		" finding(s) with out-of-tree paths (stale lint cache; run golangci-lint cache clean to clear)"
}

// lintRoot returns the normalization root, mirroring the shell _GO_MK_ROOT
// default of PWD with a trailing slash. The findings package strips a
// leading pwd then cwd prefix; the shell passes pwd=$PWD/ and
// cwd=$_GO_MK_ROOT/, which are the same directory here, so a single
// trailing-slashed root suffices.
func lintRoot() string {
	root := os.Getenv(lint.ConsumerRootEnv)
	if root == "" {
		if wd, err := os.Getwd(); err == nil {
			root = wd
		}
	}

	if root != "" && !strings.HasSuffix(root, "/") {
		root += "/"
	}

	return root
}

// sortedUnique returns the input lines sorted with duplicates removed,
// mirroring sort -u. The returned slice is never nil.
func sortedUnique(lines []string) []string {
	seen := make(map[string]struct{}, len(lines))

	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if _, ok := seen[line]; ok {
			continue
		}

		seen[line] = struct{}{}
		out = append(out, line)
	}

	sort.Strings(out)

	return out
}

// readFileLines reads a file into one slice element per line, returning an
// empty slice when the file does not exist (mirroring the shell tolerance
// for a missing capture file). It reads a file, so it emits a boundary log.
func readFileLines(path string) ([]string, error) {
	slog.Info("lint read file", slog.String("path", path))
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}

	if err != nil {
		return nil, recordOperationError("resolve linter findings path", err)
	}

	data, err := readConfinedFile(target)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}

		return nil, recordOperationError("read linter findings", err)
	}

	text := string(data)
	if text == "" {
		return []string{}, nil
	}

	trimmed := strings.TrimSuffix(text, "\n")
	if trimmed == "" {
		return []string{}, nil
	}

	return strings.Split(trimmed, "\n"), nil
}

// writeFindingsFile writes the finding lines, one per line, to path,
// mirroring the shell capture files the gate reads back. It mutates the
// filesystem, so it emits a boundary log.
func writeFindingsFile(path string, lines []string) error {
	slog.Info("lint write findings file", slog.String("path", path))
	var builder strings.Builder

	for _, line := range lines {
		builder.WriteString(line)
		builder.WriteString("\n")
	}

	return writeConfinedFile(path, []byte(builder.String()))
}

// runGateAndPrint evaluates one baseline-diff gate, prints its rendered
// block, and records the gate as failed when it does not pass. It reuses
// lintgate.Evaluate and lintgate.Render so the gate text matches the shell
// and the cmd/go-mk gate subcommand byte-for-byte. It reads the baseline
// file, so it emits a boundary log. It returns true when the gate passed.
func runGateAndPrint(
	gateName string,
	current []string,
	baselinePath string,
	remediation string,
	excludePattern string,
	scopePattern string,
) (bool, error) {
	return runGateAndPrintSuppress(
		gateName,
		current,
		baselinePath,
		remediation,
		excludePattern,
		scopePattern,
		false,
	)
}

// runGateAndPrintSuppress is runGateAndPrint with an explicit suppressFixed
// flag that drops the "Saved findings now fixed" line on a pass, mirroring
// the shell suppress_fixed_count argument the staticcheck-extra gate sets
// when flags are enabled without a scope. It reads the baseline file, so it
// emits a boundary log. It returns true when the gate passed.
func runGateAndPrintSuppress(
	gateName string,
	current []string,
	baselinePath string,
	remediation string,
	excludePattern string,
	scopePattern string,
	suppressFixed bool,
) (bool, error) {
	slog.Info("lint run gate", slog.String("gate", gateName), slog.String("baseline", baselinePath))
	baselineLines, err := readBaselineFindings(baselinePath, gateName, excludePattern, scopePattern)
	if err != nil {
		return false, err
	}

	excludeRegexp, scopeRegexp, err := compilePatterns(excludePattern, scopePattern)
	if err != nil {
		return false, err
	}

	result := lintgate.Evaluate(
		gateName,
		current,
		baselineLines,
		excludeRegexp,
		scopeRegexp,
		remediation,
	)
	result.SuppressFixedCount = suppressFixed
	if gateCollecting {
		recordGateMarker(report.GateMarker{
			Name:        gateName,
			Passed:      result.Passed,
			Findings:    result.NewFindings,
			Remediation: result.Remediation,
		})
	} else {
		for _, line := range lintgate.Render(result) {
			writeStdout(line + "\n")
		}
	}

	if !result.Passed {
		recordFailedGate(gateName)
	}

	return result.Passed, nil
}

// compilePatterns compiles the exclude and scope patterns, returning nil
// regexps for empty strings so lintgate treats them as the no-filter case.
func compilePatterns(excludePattern, scopePattern string) (*regexp.Regexp, *regexp.Regexp, error) {
	var excludeRegexp, scopeRegexp *regexp.Regexp
	if excludePattern != "" {
		compiled, err := regexp.Compile(excludePattern)
		if err != nil {
			return nil, nil, recordOperationError("compile findings exclusion pattern", err)
		}

		excludeRegexp = compiled
	}

	if scopePattern != "" {
		compiled, err := regexp.Compile(scopePattern)
		if err != nil {
			return nil, nil, recordOperationError("compile findings scope pattern", err)
		}

		scopeRegexp = compiled
	}

	return excludeRegexp, scopeRegexp, nil
}

// readBaselineFindings reads a baseline file and extracts its findings for
// the given label, mirroring go_mk_baseline_findings: it drops blank and
// hash lines, cuts the trailing label marker, normalizes the path, drops
// excluded lines, keeps only scoped lines, and returns the sorted unique
// result. A missing baseline yields an empty slice. It reads a file, so it
// emits a boundary log.
func readBaselineFindings(path, label, excludePattern, scopePattern string) ([]string, error) {
	slog.Info("lint read baseline", slog.String("path", path), slog.String("label", label))
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}

		return nil, recordOperationError("inspect lint baseline", err)
	}

	lines, err := readFileLines(path)
	if err != nil {
		return nil, err
	}

	root := lintRoot()

	extracted := make([]string, 0, len(lines))
	for _, line := range lines {
		payload, ok := findings.Baseline(line, label, root, root)
		if !ok {
			continue
		}

		extracted = append(extracted, payload)
	}

	excludeRegexp, scopeRegexp, err := compilePatterns(excludePattern, scopePattern)
	if err != nil {
		return nil, err
	}

	filtered := make([]string, 0, len(extracted))
	for _, line := range extracted {
		if excludeRegexp != nil && excludeRegexp.MatchString(line) {
			continue
		}

		if scopeRegexp != nil && !scopeRegexp.MatchString(line) {
			continue
		}

		filtered = append(filtered, line)
	}

	return sortedUnique(filtered), nil
}

// recordOperationError adds the operation to a failure and preserves the cause.
func recordOperationError(operation string, err error) error {
	if err == nil {
		return nil
	}

	slog.Warn(operation, slog.Any("err", err))

	return fmt.Errorf("%s: %w", operation, err)
}

type commandError struct {
	kind    sentinelError
	message string
}

func (diagnostic commandError) Error() string {
	return diagnostic.message
}

func (diagnostic commandError) Unwrap() error {
	return diagnostic.kind
}
