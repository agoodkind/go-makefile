package lint

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
	"goodkind.io/go-makefile/internal/logsummary"
)

const (
	// StaticcheckBinaryEnv selects an explicit analyzer executable.
	StaticcheckBinaryEnv = "STATICCHECK_EXTRA_BIN"
	// StaticcheckBuildRepoEnv selects the checkout used to build the analyzer.
	StaticcheckBuildRepoEnv = "STATICCHECK_EXTRA_BUILD_REPO"
	// StaticcheckBuildPackageEnv selects the analyzer package in that checkout.
	StaticcheckBuildPackageEnv = "STATICCHECK_EXTRA_BUILD_PKG"
	// StaticcheckInstallEnv selects the Go source install specification.
	StaticcheckInstallEnv          = "STATICCHECK_EXTRA_INSTALL"
	staticcheckSourceNoSumDB       = "GONOSUMDB=goodkind.io/go-makefile,goodkind.io/go-makefile/staticcheck"
	staticcheckSourceStagingPrefix = ".staticcheck-source."
	staticcheckDiagnosticPrefix    = "staticcheck-extra: "
	staticcheckDirectoryMode       = 0o755

	// PrepareStaticcheckOperation identifies the analyzer preparation step.
	PrepareStaticcheckOperation = "prepare staticcheck-extra"
	// PrepareStaticcheckErrorFormat wraps analyzer preparation failures.
	PrepareStaticcheckErrorFormat = "prepare staticcheck-extra: %w"
	// SelectStaticcheckOperation identifies the analyzer selection step.
	SelectStaticcheckOperation = "select staticcheck-extra"
	// SelectStaticcheckErrorFormat wraps analyzer selection failures.
	SelectStaticcheckErrorFormat     = "select staticcheck-extra: %w"
	staticcheckPublishOperation      = "staticcheck publish source binary"
	staticcheckDirectoryOperation    = "create analyzer directory"
	staticcheckDirectoryFailure      = "create analyzer directory %s: %w"
	staticcheckStageLinkFailure      = "stage analyzer link in %s: %w"
	staticcheckLinkFailure           = "link managed analyzer %s: %w"
	staticcheckPublishFailure        = "publish analyzer link %s: %w"
	staticcheckResolveOperation      = "staticcheck resolve binary"
	staticcheckOutputField           = "output"
	staticcheckNotExecutableSuffix   = " not executable\n"
	staticcheckMissingFlagsSuffix    = " does not support requested flags\n"
	staticcheckBuildRepoPrefix       = "build repo "
	staticcheckMissingRepoSuffix     = " not present; skipping\n"
	staticcheckMissingPackageMessage = "staticcheck-extra: STATICCHECK_EXTRA_BUILD_PKG not set\n"
)

// staticcheckInstallBinary installs the requested source revision under the
// consumer's managed tool directory and updates its local analyzer link.
func installStaticcheckSource(
	installSpec string,
	output string,
	hostEnv func() []string,
	executableTool func(string) bool,
	missingFlags func(string) bool,
) error {
	installed, err := ManagedPackagePath(installSpec)
	if err != nil {
		return err
	}

	_, version, _ := strings.Cut(installSpec, installVersionSeparator)
	pinned := version != "" && semver.Canonical(version) == version
	if !pinned || !executableTool(installed) || missingFlags(installed) {
		env := append(slices.Clone(hostEnv()), staticcheckSourceNoSumDB)
		if err := InstallTool(installSpec, env); err != nil {
			return err
		}
	}

	return publishStaticcheckSource(output, installed)
}

// publishStaticcheckSource replaces the link itself, including a link created
// by an older installer that refers to a shared Go bin directory.
func publishStaticcheckSource(output string, installed string) error {
	directory := filepath.Dir(output)
	slog.Info(staticcheckPublishOperation, slog.String(staticcheckOutputField, output))
	if err := os.MkdirAll(directory, staticcheckDirectoryMode); err != nil {
		slog.Error(staticcheckDirectoryOperation, slog.Any(logsummary.ErrorKey, err))

		return fmt.Errorf(staticcheckDirectoryFailure, directory, err)
	}

	staging, err := os.MkdirTemp(directory, staticcheckSourceStagingPrefix)
	if err != nil {
		return fmt.Errorf(staticcheckStageLinkFailure, directory, err)
	}

	defer func() { _ = os.RemoveAll(staging) }()

	link := filepath.Join(staging, filepath.Base(output))
	if err := os.Symlink(installed, link); err != nil {
		return fmt.Errorf(staticcheckLinkFailure, installed, err)
	}

	if err := os.Rename(link, output); err != nil {
		return fmt.Errorf(staticcheckPublishFailure, output, err)
	}

	return nil
}

// ResolveStaticcheck prepares the analyzer selected by the consumer.
//
// A configured binary or checkout takes precedence over an install spec.
//
//	STATICCHECK_EXTRA_BIN=/opt/tools/staticcheck-extra make staticcheck-extra
func ResolveStaticcheck(
	staticcheckOutputPath func() (string, error),
	hostEnv func() []string,
	executableTool func(string) bool,
	staticcheckMissingFlags func(string) bool,
	staticcheckBuildFromRepo func() error,
	staticcheckNewerSource func(string, string) (bool, error),
	staticcheckInstallRelease func() error,
	writeStdout func(string),
	errStaticcheckBin error,
) error {
	slog.Info(staticcheckResolveOperation)
	configured := os.Getenv(StaticcheckBinaryEnv)
	repo := os.Getenv(StaticcheckBuildRepoEnv)
	pkg := os.Getenv(StaticcheckBuildPackageEnv)
	installSpec := os.Getenv(StaticcheckInstallEnv)
	output, err := staticcheckOutputPath()
	if err != nil {
		return err
	}

	if configured != "" {
		if !executableTool(configured) {
			writeStdout(staticcheckDiagnosticPrefix + configured + staticcheckNotExecutableSuffix)

			return errStaticcheckBin
		}

		if staticcheckMissingFlags(configured) {
			writeStdout(staticcheckDiagnosticPrefix + configured + staticcheckMissingFlagsSuffix)

			return errStaticcheckBin
		}

		return nil
	}

	if repo != "" {
		return resolveStaticcheckCheckout(
			repo,
			pkg,
			output,
			executableTool,
			staticcheckMissingFlags,
			staticcheckBuildFromRepo,
			staticcheckNewerSource,
			writeStdout,
			errStaticcheckBin,
		)
	}

	if installSpec == "" {
		return staticcheckInstallRelease()
	}

	return installStaticcheckSource(
		installSpec,
		output,
		hostEnv,
		executableTool,
		staticcheckMissingFlags,
	)
}

func resolveStaticcheckCheckout(
	repo string,
	pkg string,
	output string,
	executableTool func(string) bool,
	missingFlags func(string) bool,
	build func() error,
	newerSource func(string, string) (bool, error),
	writeStdout func(string),
	invalid error,
) error {
	if !staticcheckRepoAvailable(repo) {
		writeStdout(
			staticcheckDiagnosticPrefix + staticcheckBuildRepoPrefix + repo + staticcheckMissingRepoSuffix,
		)

		return nil
	}

	if pkg == "" {
		writeStdout(staticcheckMissingPackageMessage)

		return invalid
	}

	info, statErr := os.Lstat(output)
	if statErr != nil || !info.Mode().IsRegular() || !executableTool(output) {
		return build()
	}

	newer, err := newerSource(repo, output)
	if err != nil {
		return err
	}

	if newer || missingFlags(output) {
		return build()
	}

	return nil
}

func staticcheckRepoAvailable(repo string) bool {
	root, err := os.OpenRoot(repo)
	if err != nil {
		return false
	}

	_ = root.Close()

	return true
}

// StaticcheckBinary returns the selected analyzer path.
//
// Source installations use the consumer's Go tool directory.
//
//	STATICCHECK_EXTRA_INSTALL=goodkind.io/go-makefile/staticcheck/cmd/staticcheck-extra@main \
//	    make staticcheck-extra
func StaticcheckBinary(
	outputPath func() (string, error),
	executableTool func(string) bool,
) (string, error) {
	if configured := os.Getenv(StaticcheckBinaryEnv); configured != "" {
		return configured, nil
	}

	output, err := staticcheckSelectedOutput(outputPath)
	if err != nil {
		return "", err
	}

	if executableTool(output) {
		return output, nil
	}

	return "", nil
}

func staticcheckSelectedOutput(
	outputPath func() (string, error),
) (string, error) {
	spec := os.Getenv(StaticcheckInstallEnv)
	if spec != "" && os.Getenv(StaticcheckBuildRepoEnv) == "" {
		return ManagedPackagePath(spec)
	}

	return outputPath()
}

// OptionalStaticcheckBinary returns the selected analyzer if it can run.
//
// A scoped gate can skip an unavailable analyzer.
//
// For example, when selectBinary returns "/opt/tools/staticcheck-extra" and
// executableTool returns false, OptionalStaticcheckBinary returns "".
func OptionalStaticcheckBinary(
	selectBinary func() (string, error),
	executableTool func(string) bool,
) string {
	candidate, err := selectBinary()
	if err == nil && candidate != "" && executableTool(candidate) {
		return candidate
	}

	return ""
}
