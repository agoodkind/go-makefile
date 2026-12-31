package gomakecmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/shlex"

	"goodkind.io/go-makefile/internal/clock"
	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

const (
	goInstallFlagsEnv     = "GO_INSTALL_FLAGS"
	goBuildOutputFlagsEnv = "GO_BUILD_OUTPUT_FLAGS"
	goBuildOutputEnv      = "GO_BUILD_OUTPUT"
	goBuildFlagsEnv       = "GO_BUILD_FLAGS"
	selectedModulesEnv    = "_GO_MK_MODULES"
)

const (
	darwinOS          = "darwin"
	allGoPackages     = "./..."
	goBuildSubcommand = "build"

	makeBinaryEnv         = "BINARY"
	makeInstallDirEnv     = "INSTALL_DIR"
	makeDistDirEnv        = "DIST_DIR"
	makeBuildTagsEnv      = "GO_BUILD_TAGS"
	makeBuildRunFlagsEnv  = "GO_BUILD_RUN_FLAGS"
	makeBuildLdflagsEnv   = "GO_BUILD_LDFLAGS"
	makeIdentityEnv       = "CODESIGN_IDENTITY"
	makeEntitlementsEnv   = "CODESIGN_ENTITLEMENTS"
	makeVersionPackageEnv = "VPKG"
	makeLogPackageEnv     = "GKLOG_VPKG"

	errMissingBuildName    sentinelError = "go-build.mk: BINARY is not set"
	errMissingBuildPackage sentinelError = "go-build.mk: CMD is not set"
	errMissingDeployTarget sentinelError = "deploy: GO_INSTALL_TARGET is not set"
	errInvalidCleanDir     sentinelError = "clean-dist: set DIST_DIR to a build output directory"
)

type buildAction string

const (
	buildCompile   buildAction = goBuildSubcommand
	buildInstall   buildAction = cliInstallCommand
	buildDeploy    buildAction = "deploy"
	buildUninstall buildAction = "uninstall"
	buildVersion   buildAction = "version-info"
	buildClean     buildAction = "clean"
	buildCleanDist buildAction = "clean-dist"
)

func usesBuildModule() bool {
	modules, supplied := os.LookupEnv(selectedModulesEnv)
	if supplied {
		return slices.Contains(strings.Fields(modules), "go-build.mk")
	}

	return slices.Contains(loadProvisionConfig().modules, "go-build.mk")
}

func prepareMakeBuild() error {
	if !usesBuildModule() || releaseconfig.IsLibraryMode() {
		return nil
	}

	if strings.TrimSpace(os.Getenv(makeBinaryEnv)) == "" {
		return errMissingBuildName
	}

	if strings.TrimSpace(os.Getenv(lint.CommandEnv)) == "" {
		return errMissingBuildPackage
	}

	return nil
}

func runMakeBuild(target string) int {
	action := buildAction(target)
	if !usesBuildModule() {
		return runStandaloneBuild(action)
	}

	if releaseconfig.IsLibraryMode() {
		return runLibraryAction(action)
	}

	switch action {
	case buildCompile, buildInstall, buildDeploy:
		if action == buildCompile {
			return runBuild()
		}

		return runInstall()
	case buildUninstall:
		return runUninstall()
	case buildVersion:
		printBuildVersion()
	case buildCleanDist:
		return statusFromError(cleanMakeDist())
	case buildClean:
		// Projects that import go-build.mk can supply their own clean recipe.
	}

	return 0
}

func runLibraryAction(action buildAction) int {
	switch action {
	case buildCompile:
		if code := runBuildGateCommand(); code != 0 {
			return code
		}

		writeStdout("library mode: no binary to build\n")
	case buildDeploy, buildInstall:
		writeStdout("library mode: install is a no-op\n")
	case buildUninstall:
		writeStdout("library mode: uninstall is a no-op\n")
	case buildVersion:
		writeStdout("library mode: no version stamping\n")
	case buildCleanDist, buildClean:
	}

	return 0
}

func cleanMakeDist() error {
	dir, set := os.LookupEnv(makeDistDirEnv)
	if !set {
		dir = "dist"
	}

	if strings.TrimSpace(dir) == "" {
		return errInvalidCleanDir
	}

	absolute, err := filepath.Abs(dir)
	if err != nil {
		return recordOperationError("resolve build directory", err)
	}

	current, err := os.Getwd()
	if err != nil {
		return recordOperationError("resolve working directory", err)
	}

	if absolute == current || strings.HasPrefix(current, absolute+"/") || absolute == "/" {
		return errInvalidCleanDir
	}

	slog.Info("remove build directory", slog.String("path", dir))
	if err := os.RemoveAll(dir); err != nil {
		return recordOperationError("clean build directory", err)
	}

	writeStdout("cleaned: " + dir + "\n")

	return nil
}

func runStandaloneBuild(action buildAction) int {
	switch action {
	case buildCompile:
		if code := runBuildGateCommand(); code != 0 {
			return code
		}

		return statusFromError(standaloneBuild())
	case buildDeploy:
		target := lintEnvDefault("GO_INSTALL_TARGET", os.Getenv(lint.CommandEnv))
		if strings.TrimSpace(target) == "" {
			return statusFromError(errMissingDeployTarget)
		}

		writeStdout("deploy: installing " + target + "\n")

		flags := os.Getenv(goInstallFlagsEnv)

		return statusFromError(runStandaloneGo([]string{"install"}, flags, target))
	case buildClean:
		binary := os.Getenv(makeBinaryEnv)
		if strings.TrimSpace(binary) == "" {
			writeStdout("clean: BINARY is not set (skipped)\n")

			return 0
		}

		return statusFromError(runProcess("rm", []string{"-f", "--", binary}, nil))
	case buildInstall, buildUninstall, buildVersion, buildCleanDist:
		return cliUsageExitStatus
	}

	return cliUsageExitStatus
}

func standaloneBuild() error {
	mainPkg := os.Getenv(lint.CommandEnv)
	args := []string{goBuildSubcommand}
	outputFlags, customOutput := os.LookupEnv(goBuildOutputFlagsEnv)
	if !customOutput {
		output, set := os.LookupEnv(goBuildOutputEnv)
		if !set && mainPkg != "" {
			output = os.Getenv(makeBinaryEnv)
		}

		if output != "" {
			args = append(args, "-o", output)
		}
	}

	if mainPkg == "" {
		mainPkg = allGoPackages
	}

	return runStandaloneGo(
		args,
		outputFlags,
		os.Getenv(goBuildFlagsEnv),
		os.Getenv(makeBuildRunFlagsEnv),
		lintEnvDefault("GO_BUILD_TARGETS", mainPkg),
	)
}

// Keep quoted arguments together without evaluating shell commands.
func runStandaloneGo(args []string, inputs ...string) error {
	for _, input := range inputs {
		words, err := shlex.Split(input)
		if err != nil {
			return recordOperationError("parse Go arguments", err)
		}

		args = append(args, words...)
	}

	return runProcess("go", args, nil)
}

type localBuildVersion struct {
	commit    string
	version   string
	dirty     string
	buildTime string
}

func readBuildVersion() localBuildVersion {
	commit, commitErr := gitOutput("rev-parse", "--short", "HEAD")
	if commitErr != nil {
		commit = "unknown"
	}

	version, versionErr := gitOutput("describe", "--tags", "--always", "--dirty")
	if versionErr != nil {
		version = "dev"
	}

	slog.Info("inspect tracked changes for build metadata")
	dirty := exec.CommandContext(context.Background(), "git", "diff", "--quiet").Run() != nil

	return localBuildVersion{
		commit:    lintEnvDefault("GIT_COMMIT", commit),
		version:   lintEnvDefault("GIT_VERSION", version),
		dirty:     lintEnvDefault("GIT_DIRTY", strconv.FormatBool(dirty)),
		buildTime: lintEnvDefault("BUILD_TIME", clock.Now().UTC().Format(time.RFC3339)),
	}
}

func printBuildVersion() {
	version := readBuildVersion()
	message := fmt.Sprintf(
		"binary:      %s\ncmd:         %s\nvpkg:        %s\ngklog_vpkg:  %s\n"+
			"commit:      %s\nversion:     %s\ndirty:       %s\nbuild_time:  %s\n"+
			"tags:        %s\ncgo_enabled: %s\ncodesign_entitlements: %s\ninstall_dir: %s\n",
		os.Getenv(makeBinaryEnv),
		os.Getenv(lint.CommandEnv),
		os.Getenv(makeVersionPackageEnv),
		os.Getenv(makeLogPackageEnv),
		version.commit,
		version.version,
		version.dirty,
		version.buildTime,
		os.Getenv(makeBuildTagsEnv),
		os.Getenv(lint.CGOEnabledEnv),
		os.Getenv(makeEntitlementsEnv),
		lintEnvDefault(makeInstallDirEnv, defaultInstallDir()),
	)
	writeStdout(message)
}

func developerIdentity() string {
	if runtime.GOOS != darwinOS {
		return ""
	}

	slog.Info("look up Developer ID Application certificate")
	output, err := exec.CommandContext(
		context.Background(),
		"security",
		"find-identity",
		"-v",
		"-p",
		"codesigning",
	).Output()
	if err != nil {
		slog.Warn("could not inspect code signing identities", slog.Any("err", err))

		return ""
	}

	for line := range strings.SplitSeq(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.Contains(line, "Developer ID Application") {
			return fields[1]
		}
	}

	return ""
}
