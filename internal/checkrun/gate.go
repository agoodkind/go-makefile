package checkrun

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"goodkind.io/go-makefile/internal/findings"
	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/lintgate"
	"goodkind.io/go-makefile/internal/report"
)

// BaselineGate reports findings absent from the saved baseline.
//
// The gate records a blocking violation before returning a failed verdict.
//
// For a new blocking finding:
//
//	passed, err := BaselineGate(name, current, path, fix, exclude, scope,
//	    false, read, patterns, false, marker, failed, stdout)
//	// Result: passed is false and err is nil after the gate reports the finding.
func BaselineGate(
	name string,
	current []string,
	path string,
	remediation string,
	excludePattern string,
	scopePattern string,
	suppressFixed bool,
	read func(string, string, string, string) ([]string, error),
	patterns func(string, string) (*regexp.Regexp, *regexp.Regexp, error),
	collecting bool,
	marker func(report.GateMarker),
	failed func(string),
	stdout func(string),
) (bool, error) {
	slog.Info("lint run gate", slog.String("gate", name), slog.String("baseline", path))
	baseline, err := read(path, name, excludePattern, scopePattern)
	if err != nil {
		return false, err
	}

	exclude, scope, err := patterns(excludePattern, scopePattern)
	if err != nil {
		return false, err
	}

	result := lintgate.Evaluate(name, current, baseline, exclude, scope, remediation)
	result.SuppressFixedCount = suppressFixed
	if collecting {
		marker(report.GateMarker{
			Name:        name,
			Passed:      result.Passed,
			Findings:    result.NewFindings,
			Remediation: result.Remediation,
		})
	} else {
		for _, line := range lintgate.Render(result) {
			stdout(line + "\n")
		}
	}

	if !result.Passed {
		MarkQualityViolation()
		failed(name)
	}

	return result.Passed, nil
}

// GateExitCode converts a standalone baseline gate verdict to an exit status.
//
// Rule violations record help guidance. Operational errors print a diagnostic.
//
// For a successful comparison with a new blocking finding:
//
//	GateExitCode(args, gate, stderr) == 1
func GateExitCode(args []string, gate func([]string) (bool, error), stderr func(string)) int {
	passed, err := gate(args)
	if err != nil {
		stderr("go-mk: " + err.Error() + "\n")
		return 1
	}

	if !passed {
		MarkQualityViolation()
		return 1
	}

	return 0
}

// GateStep reports the outcome of a lint gate.
//
// A passing marker with findings displays those findings as advisory.
//
//	GateStep("lint-golangci", report.GateMarker{}, false, 1, []string{"tool failed"})
//	// Result: a failed step with the tool error as its finding.
func GateStep(
	gateName string,
	marker report.GateMarker,
	found bool,
	status int,
	rest []string,
) report.StepResult {
	if found {
		if marker.Passed && len(marker.Findings) == 0 {
			return report.StepResult{Name: gateName, Status: report.StatusOK}
		}

		resultStatus := report.StatusFailed
		remediation := marker.Remediation
		if marker.Passed {
			remediation = ""
		}

		if marker.Passed {
			resultStatus = report.StatusAdvisory
		}

		return report.StepResult{
			Name:   gateName,
			Status: resultStatus,
			Note: fmt.Sprintf(
				"%d new finding%s",
				len(marker.Findings),
				findingPlural(len(marker.Findings)),
			),
			Findings:    formatFindings(marker.Findings),
			Remediation: remediation,
		}
	}

	if status == 0 {
		return report.StepResult{Name: gateName, Status: report.StatusOK}
	}

	return report.StepResult{
		Name:     gateName,
		Status:   report.StatusFailed,
		Findings: lint.FilterMakeErrorLines(rest),
	}
}

func formatFindings(raw []string) []string {
	out := make([]string, 0, len(raw)*2)
	for _, finding := range raw {
		rendered := strings.TrimSuffix(findings.Print(finding, "", ""), "\n")
		out = append(out, strings.Split(rendered, "\n")...)
	}

	return out
}

func findingPlural(count int) string {
	if count == 1 {
		return ""
	}

	return "s"
}
