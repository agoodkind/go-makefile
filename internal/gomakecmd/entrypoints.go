package gomakecmd

import (
	_ "embed"
	"os"
	"strings"

	"goodkind.io/go-makefile/internal/cioutput"
	"goodkind.io/go-makefile/internal/lint"
)

const releasePlatformsEnv = "RELEASE_PLATFORMS"

//go:embed bundle/help.txt
var makeHelp string

func runMakeTarget(args []string) int {
	if len(args) != 1 {
		writeStderr("go-mk make requires one target\n")

		return cliUsageExitStatus
	}

	target := args[0]
	if target == "identity" {
		writeStdout(developerIdentity())

		return 0
	}

	if err := loadTargetInputs(); err != nil {
		return statusFromError(err)
	}

	if err := prepareMakeBuild(); err != nil {
		return statusFromError(err)
	}

	if strings.HasPrefix(target, "service-") {
		return runMakeService(target)
	}

	if target == "baseline-bin" || target == "go-mk-bin" {
		return 0
	}

	if strings.Contains(target, "baseline") {
		return runMakeBaseline(target)
	}

	for _, entry := range lintNoArgCommands {
		if entry.use == target && target != "lint" {
			return runLint(target, nil)
		}
	}

	commands := map[string]func() int{
		"help": func() int {
			writeStdout(makeHelp)

			return 0
		},
		"help-examples":                      runHelpExamples,
		"build-check":                        runBuildCheck,
		"build-gate":                         runBuildGateCommand,
		"mutation":                           runMutation,
		"go-version-check":                   runGoVersionCheck,
		"ci-changed":                         runCIChanged,
		"go-mk-cache-manifest":               runCacheManifest,
		"go-mk-ci-job-layout":                runCIJobLayout,
		"go-mk-quality-gate-manifest":        runCIJobLayout,
		"go-mk-ci-release-detect":            runCIReleaseDetect,
		"go-mk-golangci-cache-save-decision": runGolangciCacheSaveDecision,
		"go-mk-prepare-submodules": func() int {
			return statusFromError(runPrepareGeneratedSubmodules())
		},
		"go-mk-platforms":      runMakePlatforms,
		"go-mk-notice":         runNotice,
		"go-mk-workspace":      runMakeWorkspace,
		"go-mk-sync":           runProvisionBundle,
		"update-go-mk":         runProvisionBundle,
		"release":              runRelease,
		"release-tag":          runReleaseTag,
		"release-compile":      runReleaseCompile,
		"release-sign":         runReleaseSign,
		"install-quill":        runInstallQuill,
		"release-package":      runReleasePackage,
		"release-dmg":          runReleaseDMG,
		"release-publish":      runReleasePublish,
		"release-verify":       runReleaseVerify,
		"go-mk-release-assets": runReleaseAssets,
	}
	if handler, ok := commands[target]; ok {
		return handler()
	}

	return runOtherMakeTarget(target)
}

// Make shares target exports with project prerequisites. Keep extra inputs
// private until the engine starts and accept only the supported names.
func loadTargetInputs() error {
	for _, name := range []string{
		"GO_BUILD_OUTPUT_FLAGS",
		"GO_BUILD_FLAGS",
		makeBuildRunFlagsEnv,
		"GO_BUILD_TARGETS",
		"GO_INSTALL_FLAGS",
		"GO_INSTALL_TARGET",
		makeBinaryEnv,
		"RELEASE_PLATFORMS",
		"LAUNCHD_LABEL",
		"LAUNCHD_PLIST",
		"LAUNCHD_TEMPLATE",
		"LAUNCHD_DOMAIN",
		"SYSTEMD_UNIT",
		"SYSTEMD_USER_DIR",
		"SYSTEMD_USER_UNIT",
		"SYSTEMD_TEMPLATE",
		"LOG_PATH",
		"INSTALL_BIN",
	} {
		if value, found := os.LookupEnv("_GO_MK_INPUT_" + name); found {
			if err := os.Setenv(name, value); err != nil {
				return recordOperationError("read Make target input", err)
			}
		}
	}

	return nil
}

func runOtherMakeTarget(target string) int {
	switch buildAction(target) {
	case buildCompile, buildDeploy, buildInstall, buildUninstall,
		buildClean, buildCleanDist, buildVersion:
		return runMakeBuild(target)
	default:
		writeStderr("make " + target + " is not supported. Run make build directly.\n")

		return cliUsageExitStatus
	}
}

func runMakePlatforms() int {
	platforms := strings.TrimSpace(os.Getenv(releasePlatformsEnv))
	if platforms == "" {
		platforms = strings.Join(declaredPlatforms(), " ")
	}

	writeStdout(platforms + "\n")

	if path := os.Getenv(lint.GitHubOutputEnv); path != "" {
		return statusFromError(cioutput.Write(path, "platforms="+platforms+"\n"))
	}

	return 0
}

func runMakeBaseline(target string) int {
	mode := modeSync

	for suffix, value := range map[string]baselineMode{
		"-prune-fixed":  modePruneFixed,
		"-remove-fixed": modePruneFixed,
		"-accept-new":   modeAcceptNew,
		"-add-new":      modeAcceptNew,
	} {
		if base, found := strings.CutSuffix(target, suffix); found {
			target = base
			mode = value

			break
		}
	}

	if err := os.Setenv(lint.BaselineUpdateModeEnv, string(mode)); err != nil {
		return statusFromError(err)
	}

	component := strings.TrimSuffix(strings.TrimPrefix(target, "lint-"), "-baseline")
	if target == "baseline" {
		component = "all"
	}

	if target == "lint-golangci-baseline-scope" {
		component = "golangci-scope"
	}

	return runBaseline([]string{component})
}
