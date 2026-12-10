// build-check orchestration for go-mk. It runs vet, every lint gate,
// and the Go version check in one process, collects a StepResult
// for each, and prints one report. It lives in package main, which owns stdout,
// process execution, and the report; the gates still recurse through make for
// their dependency setup.
package main

import (
	"fmt"
	"log/slog"

	"goodkind.io/go-makefile/internal/checkrun"
	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/logsummary"
	"goodkind.io/go-makefile/internal/report"
	"goodkind.io/go-makefile/internal/vet"
)

// runBuildCheck runs vet, the lint gates, and the Go version check,
// then prints one report. GO_MK_LOG=debug streams each phase for troubleshooting.
// It returns the exit code, non-zero when any blocking step failed.
func runBuildCheck() int {
	return checkrun.Build(
		runNotice,
		prepareChecks,
		statusFromError,
		runChecks,
		buildCheckChecks,
		runBuildCheckRaw,
	)
}

// runBuildCheckRaw streams vet, the gates, and Go version for the
// GO_MK_LOG=debug path, mirroring the historical separate-target behaviour.
func runBuildCheckRaw() int {
	return checkrun.Raw(
		runAcrossPlatforms,
		runVet,
		statusFromError,
		runLintChain,
		runGoVersionCheck,
	)
}

// runVetStep runs go vet as a captured build-check step.
func runVetStep() (report.StepResult, int) {
	return vet.Step(expandedPackageTargets, lintEnv, markQualityViolation)
}

func runVet() error {
	return vet.Print(expandedPackageTargets, lintEnv, markQualityViolation, writeStderr)
}

func installGovulncheck(spec string) (string, error) {
	result, err := lint.InstallBinary(spec, checkrun.GovulncheckBinary, hostLintEnv())
	if err != nil {
		slog.Error(checkrun.InstallGovulncheckOperation, slog.Any(logsummary.ErrorKey, err))

		return "", fmt.Errorf(checkrun.InstallGovulncheckErrorFormat, err)
	}

	return result, nil
}

func runGovulncheck(binary string, args []string) ([]byte, error) {
	output, err := lint.ToolOutput(binary, args, lintEnv())
	if err != nil {
		slog.Error(checkrun.RunGovulncheckOperation, slog.Any(logsummary.ErrorKey, err))

		return output, fmt.Errorf(checkrun.RunGovulncheckErrorFormat, err)
	}

	return output, nil
}

func runGovulncheckStep() report.StepResult {
	return checkrun.ScanVulnerabilities(
		checkrun.DefaultGovulncheckInstall,
		lintEnvDefault,
		installGovulncheck,
		runGovulncheck,
	)
}

func runStandaloneGovulncheck() int {
	return checkrun.PrintStep(checkrun.VulnerabilityTitle, runGovulncheckStep(), writeStdout)
}
