// Staticcheck-extra orchestration resolves an explicit binary, local build,
// source installation, or verified rolling release before capturing and
// gating analyzer diagnostics.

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
	"strings"

	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/logsummary"
	"goodkind.io/go-makefile/internal/staticcheckresult"
	"goodkind.io/go-makefile/selfupdate"
)

// errStaticcheckBin signals that staticcheck-extra binary resolution failed
// with a message already printed to stdout, so the dispatcher returns a
// non-zero exit without statusFromError printing a second diagnostic.
const errStaticcheckBin sentinelError = "staticcheck-extra bin resolution failed"

const staticcheckDiagnosticsStatus = staticcheckresult.DiagnosticsStatus

const (
	staticcheckFlagsEnv     = "STATICCHECK_EXTRA_FLAGS"
	staticcheckTestFlagsEnv = "STATICCHECK_EXTRA_TEST_FLAGS"
)

// The engine appends explicitly configured test analyzer flags.
func staticcheckFlagsText() string {
	return lint.StaticcheckFlagsText()
}

func staticcheckExcludePattern() string {
	defaultPatterns := lint.StaticcheckDefaultExcludePaths(
		lintEnvDefault(lint.StaticcheckDefaultExcludeEnv, `_test\.go:`),
		staticcheckFlagsText(),
	)

	return lint.ExcludePattern(defaultPatterns, os.Getenv(lint.StaticcheckExcludeEnv))
}

// staticcheckOutputPath returns the resolved binary path under the
// repository root, mirroring staticcheck_output_path:
// ${_GO_MK_ROOT:-${PWD}}/.make/ staticcheck-extra. It is absolute so a dev
// build with the working directory set to the source repo still writes into
// the consumer's .make.
func staticcheckOutputPath() (string, error) {
	root := os.Getenv(lint.ConsumerRootEnv)
	if root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", recordOperationError("resolve analyzer output directory", err)
		}

		root = wd
	}

	return filepath.Join(root, makeDir, string(componentStaticcheck)), nil
}

// staticcheckMissingFlags reports whether the candidate binary fails to
// advertise every flag in STATICCHECK_EXTRA_FLAGS, mirroring
// staticcheck_missing_flags: it runs the candidate with -flags and checks
// each requested flag name appears on a "Name" line. A binary that cannot
// run is treated as missing every flag. It runs a process, so it emits a
// boundary log.
func staticcheckMissingFlags(candidate string) bool {
	flagsText := staticcheckFlagsText()
	if strings.TrimSpace(flagsText) == "" {
		return false
	}

	slog.Info("staticcheck probe flags", slog.String("binary", candidate))
	out, err := exec.CommandContext(context.Background(), candidate, "-flags").CombinedOutput()
	if err != nil {
		return true
	}

	text := string(out)

	for word := range strings.FieldsSeq(flagsText) {
		name := strings.TrimLeft(word, "-")
		pattern := regexp.MustCompile(`Name.*` + regexp.QuoteMeta(name))
		if !pattern.MatchString(text) {
			return true
		}
	}

	return false
}

// staticcheckBuildFromRepo builds the analyzer from the source repo into
// the output path, mirroring staticcheck_build_from_repo. It runs go build
// with the working directory set to the source repo and the output path
// absolute, under the lint concurrency environment. It runs a process, so
// it emits a boundary log.
func staticcheckBuildFromRepo() error {
	output, err := staticcheckOutputPath()
	if err != nil {
		return err
	}

	repo := os.Getenv(lint.StaticcheckBuildRepoEnv)
	pkg := lintEnvDefault(lint.StaticcheckBuildPackageEnv, "./cmd/staticcheck-extra")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return recordOperationError("create analyzer output directory", err)
	}

	slog.Info(
		"staticcheck build from repo",
		slog.String("repo", repo),
		slog.String("output", output),
	)
	cmd := exec.CommandContext(context.Background(), "go", "build", "-o", output, pkg)
	cmd.Dir = repo
	cmd.Env = hostLintEnv()
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return recordOperationError("build the custom analyzer", cmd.Run())
}

// staticcheckNewerSource reports whether any .go file under repo is newer
// than the output binary, mirroring the shell `find repo -name "*.go"
// -newer output` staleness check. A missing output is treated as stale. It
// reads the filesystem, so it emits a boundary log.
func staticcheckNewerSource(repo, output string) (bool, error) {
	info, err := os.Stat(output)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}

	if err != nil {
		return false, recordOperationError("inspect analyzer binary", err)
	}

	outputModTime := info.ModTime()
	slog.Info("staticcheck scan source staleness", slog.String("repo", repo))
	found := false
	walkErr := filepath.WalkDir(
		repo,
		func(walkPath string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}

			if entry.IsDir() {
				return nil
			}

			if !strings.HasSuffix(entry.Name(), ".go") {
				return nil
			}

			fileInfo, infoErr := entry.Info()
			if infoErr != nil {
				return recordOperationError("read analyzer source metadata", infoErr)
			}

			if fileInfo.ModTime().After(outputModTime) {
				found = true

				return filepath.SkipAll
			}

			return nil
		},
	)
	if walkErr != nil {
		return false, recordOperationError("walk analyzer sources", walkErr)
	}

	return found, nil
}

// staticcheckResolveBin uses an explicit binary or local checkout before
// installing the analyzer from a source specification or rolling release.
func staticcheckResolveBin() error {
	err := lint.ResolveStaticcheck(
		staticcheckOutputPath,
		hostLintEnv,
		executableFile,
		staticcheckMissingFlags,
		staticcheckBuildFromRepo,
		staticcheckNewerSource,
		staticcheckInstallRelease,
		writeStdout,
		errStaticcheckBin,
	)
	if err != nil {
		slog.Error(lint.PrepareStaticcheckOperation, slog.Any(logsummary.ErrorKey, err))

		return fmt.Errorf(lint.PrepareStaticcheckErrorFormat, err)
	}

	return nil
}

func staticcheckInstallRelease() error {
	slog.Info("staticcheck install rolling release")
	output, err := staticcheckOutputPath()
	if err != nil {
		return err
	}

	directory := filepath.Dir(output)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return recordOperationError("create analyzer installation directory", err)
	}

	cache := filepath.Join(directory, "staticcheck-release")
	installed, err := selfupdate.InstallReleaseBinaries(
		context.Background(),
		selfupdate.InstallReleaseBinariesOptions{
			Channel: selfupdate.ReleaseChannelRolling,
			BinDir:  directory,
			Options: []selfupdate.Options{
				{
					Config: selfupdate.Config{
						Repo:              goMkSelfUpdateRepo,
						Binary:            string(componentStaticcheck),
						WebBaseURLEnv:     lint.StaticcheckReleaseBaseURLEnv,
						ValidateArgs:      append(splitWords(staticcheckFlagsText()), "-flags"),
						ValidateMatch:     "\"Name\"",
						CurrentVersion:    "",
						CurrentCommit:     "",
						CurrentBuildHash:  "",
						AllowPrerelease:   nil,
						Interval:          0,
						SignerWorkflowURI: "",
						APIBaseURL:        "",
						APIBaseURLEnv:     "",
						AuthToken:         "",
						WebBaseURL:        "",
						ValidateEnv:       nil,
						MaxDownloadBytes:  0,
						MaxBinaryBytes:    0,
						CurrentDirty:      false,
					},
					CacheDir:       cache,
					StatePath:      filepath.Join(cache, "state.json"),
					Client:         nil,
					InstallPath:    "",
					DryRun:         false,
					Log:            nil,
					RequiredAssets: nil,
					ChecksumsAsset: "",
					ExpectedCommit: "",
				},
			},
			Version:  "",
			Symlinks: nil,
		},
	)
	if err != nil {
		return recordOperationError("install custom analyzer release", err)
	}

	slog.Info("staticcheck installed release", slog.String("tag", installed[0].Tag))

	return nil
}

// staticcheckSelectedBin returns the binary the gate runs, mirroring
// staticcheck_selected_bin: an explicit STATICCHECK_EXTRA_BIN, otherwise the
// build output when it is executable, otherwise the empty string.
func staticcheckSelectedBin() (string, error) {
	result, err := lint.StaticcheckBinary(staticcheckOutputPath, executableFile)
	if err != nil {
		slog.Error(lint.SelectStaticcheckOperation, slog.Any(logsummary.ErrorKey, err))

		return "", fmt.Errorf(lint.SelectStaticcheckErrorFormat, err)
	}

	return result, nil
}

// staticcheckCaptureFindings writes observed lint diagnostics after path
// normalization and exclusions. An incomplete analysis returns an error
// after writing those observations. Package and analyzer failures remain
// separate.
func staticcheckCaptureFindings(rawPath, findingsPath string) error {
	return captureStaticcheckFindings(rawPath, findingsPath, captureStandard)
}

func captureStaticcheckFindings(rawPath, findingsPath string, mode captureMode) error {
	err := staticcheckresult.Capture(
		rawPath,
		findingsPath,
		mode,
		captureNotice,
		staticcheckSelectedBin,
		expandedPackageTargetsFor(staticcheckExcludePackagesEnv),
		captureCommand,
		readFileLines,
		writeFindingsFile,
		lintRoot,
		staticcheckExcludePattern,
		filterExcluded,
		sortedUnique,
		isExecutable,
		writeStdout,
	)
	if _, incomplete := errors.AsType[*staticcheckresult.IncompleteError](err); incomplete {
		// The gate renders compiler and analyzer errors in its report.
		slog.Warn("custom analyzer capture incomplete")

		return fmt.Errorf("capture custom analyzer findings: %w", err)
	}

	return recordOperationError("capture custom analyzer findings", err)
}

// runStaticcheckBin resolves the analyzer binary, mirroring the shell `bin`
// command. It returns 1 without a second diagnostic when resolution failed
// with a message already printed.
func runStaticcheckBin() int {
	if err := staticcheckResolveBin(); err != nil {
		if errors.Is(err, errStaticcheckBin) {
			return 1
		}

		return statusFromError(err)
	}

	return 0
}

// runStaticcheckCapture is the staticcheck-extra-capture dispatcher,
// mirroring the shell `capture` arm: it writes the raw and findings files
// to the supplied positional paths or the .make defaults, without running
// the baseline gate.
func runStaticcheckCapture(args []string) int {
	if err := ensureMakeDir(); err != nil {
		return statusFromError(err)
	}

	rawPath := captureArg(args, 0, filepath.Join(makeDir, "staticcheck-extra.raw.out"))
	findingsPath := captureArg(args, 1, filepath.Join(makeDir, "staticcheck-extra.out"))

	return statusFromError(staticcheckCaptureFindings(rawPath, findingsPath))
}

// runStaticcheckExtra runs the staticcheck-extra gate, mirroring
// staticcheck_run_gate: it captures the analyzer findings, resolves the
// baseline scope pattern and the suppress-fixed flag, and gates the
// findings against the baseline.
func runStaticcheckExtra() int {
	return staticcheckresult.RunGate(
		makeDir,
		staticcheckCaptureFindings,
		readFileLines,
		readBaselineFindings,
		compilePatterns,
		staticcheckExcludePattern,
		runGateAndPrintSuppress,
		gateCollecting,
		recordGateToolFailure,
		recordFailedGate,
		markQualityViolation,
		writeStdout,
		statusFromError,
		ensureMakeDir,
		runStaticcheckNotices,
		checksToolsPrepared,
		runStaticcheckBin,
	)
}

func runStaticcheckNotices() {
	runNoticeFor(noticeGateStaticcheck)
}
