package gomakecmd

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/logsummary"
	"goodkind.io/go-makefile/internal/mutation"
)

const defaultMutationInstall = "github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0"

// The tool multiplies the coverage run time by this value to set each
// mutant timeout. The coverage run can replay cached test results in
// milliseconds, and each mutant run compiles the mutated package. The tool
// default timed out every mutant in that case.
const defaultMutationTimeoutCoefficient = "20"

const (
	defaultMutationReport  = makeDir + "/mutation-report.json"
	defaultMutationSummary = makeDir + "/mutation-summary.md"
)

const errMutationNoReport sentinelError = "mutation tool wrote no report"

func runMutation() int {
	if err := ensureMakeDir(); err != nil {
		return statusFromError(err)
	}

	minimum, err := mutationMinimumScore()
	if err != nil {
		writeStdout(mutation.MinimumScoreDiagnostic)

		return cliUsageExitStatus
	}

	installSpec := lintEnvDefault(mutation.InstallEnv, defaultMutationInstall)
	if err := installGoTool(installSpec); err != nil {
		return statusFromError(err)
	}

	binary, err := mutationBinaryPath(installSpec)
	if err != nil {
		return statusFromError(err)
	}

	packages := splitWords(lintEnvDefault(mutation.PackagesEnv, "."))

	reports := make([]mutation.PackageReport, 0, len(packages))
	for index, packageDir := range packages {
		report, runErr := runMutationPackage(binary, packageDir, index)
		if runErr != nil {
			return statusFromError(runErr)
		}

		reports = append(reports, mutation.PackageReport{Package: packageDir, Report: report})
	}

	summary := mutation.Summarize(reports)
	rendered := mutation.RenderMarkdown(summary, minimum)
	if err := writeMutationOutputs(summary, rendered); err != nil {
		return statusFromError(err)
	}

	writeStdout(rendered)
	if !summary.MeetsMinimum(minimum) {
		return 1
	}

	return 0
}

func mutationMinimumScore() (float64, error) {
	text := strings.TrimSpace(os.Getenv(mutation.MinimumScoreEnv))
	if text == "" {
		return 0, nil
	}

	score, err := strconv.ParseFloat(text, 64)

	return score, recordOperationError("parse minimum mutation score", err)
}

func mutationBinaryPath(installSpec string) (string, error) {
	result, err := lint.ManagedPackagePath(installSpec)
	if err != nil {
		slog.Error(lint.ResolveMutationToolOperation, slog.Any(logsummary.ErrorKey, err))

		return "", fmt.Errorf(lint.ResolveMutationToolErrorFormat, err)
	}

	return result, nil
}

// The report file decides success: the tool can exit non-zero and still
// write a report.
func runMutationPackage(binary, packageDir string, index int) (mutation.Report, error) {
	slog.Info("mutation run package", slog.String("package", packageDir))
	reportPath := filepath.Join(makeDir, "mutation."+itoa(index)+".json")
	logPath := filepath.Join(makeDir, "mutation."+itoa(index)+".log")
	if err := os.Remove(reportPath); err != nil && !os.IsNotExist(err) {
		return mutation.Report{}, recordOperationError("remove stale mutation report", err)
	}

	args := slices.Concat(
		[]string{
			"unleash",
			"--timeout-coefficient",
			lintEnvDefault(mutation.TimeoutCoefficientEnv, defaultMutationTimeoutCoefficient),
		},
		splitWords(os.Getenv(mutation.FlagsEnv)),
		[]string{"--output", reportPath, packageDir},
	)
	if _, err := captureCommand(binary, args, logPath); err != nil {
		return mutation.Report{}, err
	}

	data, err := os.ReadFile(reportPath)
	if err != nil {
		if os.IsNotExist(err) {
			printMutationLog(packageDir, logPath)

			return mutation.Report{}, errMutationNoReport
		}

		return mutation.Report{}, recordOperationError("read mutation report", err)
	}

	result, err := mutation.ParseReport(data)

	return result, recordOperationError("parse mutation report", err)
}

func printMutationLog(packageDir, logPath string) {
	writeStdout("mutation: no report for " + packageDir + "\n")
	if content, err := readFileContent(logPath); err == nil {
		writeStdout(content)
	}
}

func writeMutationOutputs(summary mutation.Summary, rendered string) error {
	reportPath := lintEnvDefault(mutation.ReportEnv, defaultMutationReport)
	summaryPath := lintEnvDefault(mutation.SummaryEnv, defaultMutationSummary)
	slog.Info(
		"mutation write outputs",
		slog.String("report", reportPath),
		slog.String("summary", summaryPath),
	)
	encoded, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return recordOperationError("encode mutation summary", err)
	}

	if err := os.WriteFile(reportPath, append(encoded, '\n'), 0o600); err != nil {
		return recordOperationError("write mutation report", err)
	}

	err = os.WriteFile(summaryPath, []byte(rendered), 0o600)

	return recordOperationError("write mutation summary", err)
}
