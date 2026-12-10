package lint

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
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

	_, version, _ := strings.Cut(installSpec, "@")
	pinned := version != "" && semver.Canonical(version) == version
	if !pinned || !executableTool(installed) || missingFlags(installed) {
		env := append(
			slices.Clone(hostEnv()),
			"GONOSUMDB=goodkind.io/go-makefile,goodkind.io/go-makefile/staticcheck",
		)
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
	slog.Info("staticcheck publish source binary", slog.String("output", output))
	if err := os.MkdirAll(directory, 0o755); err != nil {
		slog.Error("create analyzer directory", slog.Any("err", err))

		return fmt.Errorf("create analyzer directory %s: %w", directory, err)
	}

	staging, err := os.MkdirTemp(directory, ".staticcheck-source.")
	if err != nil {
		return fmt.Errorf("stage analyzer link in %s: %w", directory, err)
	}

	defer func() { _ = os.RemoveAll(staging) }()

	link := filepath.Join(staging, filepath.Base(output))
	if err := os.Symlink(installed, link); err != nil {
		return fmt.Errorf("link managed analyzer %s: %w", installed, err)
	}

	if err := os.Rename(link, output); err != nil {
		return fmt.Errorf("publish analyzer link %s: %w", output, err)
	}

	return nil
}

// ResolveStaticcheck prepares the analyzer selected by the consumer.
//
// A configured binary or checkout takes precedence over an install spec.
//
// Example:
//
//	err := ResolveStaticcheck(output, hostEnv, flags, build, newer, release, print, invalid)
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
	slog.Info("staticcheck resolve binary")
	configured := os.Getenv("STATICCHECK_EXTRA_BIN")
	repo := os.Getenv("STATICCHECK_EXTRA_BUILD_REPO")
	pkg := os.Getenv("STATICCHECK_EXTRA_BUILD_PKG")
	installSpec := os.Getenv("STATICCHECK_EXTRA_INSTALL")
	output, err := staticcheckOutputPath()
	if err != nil {
		return err
	}

	if configured != "" {
		if !executableTool(configured) {
			writeStdout("staticcheck-extra: " + configured + " not executable\n")

			return errStaticcheckBin
		}

		if staticcheckMissingFlags(configured) {
			writeStdout("staticcheck-extra: " + configured + " does not support requested flags\n")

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
		writeStdout("staticcheck-extra: build repo " + repo + " not present; skipping\n")

		return nil
	}

	if pkg == "" {
		writeStdout("staticcheck-extra: STATICCHECK_EXTRA_BUILD_PKG not set\n")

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
// Example:
//
//	binary, err := StaticcheckBinary(output)
func StaticcheckBinary(
	outputPath func() (string, error),
	executableTool func(string) bool,
) (string, error) {
	if configured := os.Getenv("STATICCHECK_EXTRA_BIN"); configured != "" {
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

func staticcheckSelectedOutput(outputPath func() (string, error)) (string, error) {
	spec := os.Getenv("STATICCHECK_EXTRA_INSTALL")
	if spec != "" && os.Getenv("STATICCHECK_EXTRA_BUILD_REPO") == "" {
		return ManagedPackagePath(spec)
	}

	return outputPath()
}

// OptionalStaticcheckBinary returns the selected analyzer if it can run.
//
// A scoped gate can skip an unavailable analyzer.
//
// Example:
//
//	binary := OptionalStaticcheckBinary(selectBinary)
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
