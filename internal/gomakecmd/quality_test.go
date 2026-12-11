package gomakecmd_test

import (
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/report"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

const (
	advisoryUnusedLabel        = "(unused)"
	advisoryErrcheckLabel      = "(errcheck)"
	advisoryUnreachableLabel   = "unreachable func"
	advisoryUnusedFinding      = "main.go:3:6: func futureCaller is unused " + advisoryUnusedLabel
	advisoryErrcheckFinding    = "main.go:5:2: error return value is not checked " + advisoryErrcheckLabel
	advisoryUnreachableFinding = "main.go:3:6: " + advisoryUnreachableLabel + ": futureCaller"
	advisoryGolangciGate       = "golangci-lint"
	advisoryDeadcodeGate       = "deadcode"
	advisoryUnusedCase         = "unused only"
	advisoryErrcheckCase       = "unchecked error"
	advisoryDeadcodeCase       = "unreachable function"
	advisoryBaselineFile       = "baseline.txt"
	advisoryFindingBreak       = "\n"
	advisoryUnexpectedOutcome  = "got status %v and exit %d, want %v and %d"
	advisoryOmittedFinding     = "report omitted %q: %v"
)

func TestBaselineGateAdvisoryFindings(t *testing.T) {
	tests := []struct {
		name     string
		gate     string
		findings []string
		message  string
		status   report.Status
		exit     int
	}{
		{
			name:     advisoryUnusedCase,
			gate:     advisoryGolangciGate,
			findings: []string{advisoryUnusedFinding},
			message:  advisoryUnusedLabel,
			status:   report.StatusAdvisory,
			exit:     0,
		},
		{
			name:     advisoryErrcheckCase,
			gate:     advisoryGolangciGate,
			findings: []string{advisoryUnusedFinding, advisoryErrcheckFinding},
			message:  advisoryErrcheckLabel,
			status:   report.StatusFailed,
			exit:     1,
		},
		{
			name:     advisoryDeadcodeCase,
			gate:     advisoryDeadcodeGate,
			findings: []string{advisoryUnreachableFinding},
			message:  advisoryUnreachableLabel,
			status:   report.StatusAdvisory,
			exit:     0,
		},
	}

	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Chdir(t.TempDir())
				gomk.SetGateCollectionForTest(true)
				t.Cleanup(func() { gomk.SetGateCollectionForTest(false) })

				result, exit := gomk.TestRunOneGate(
					test.gate,
					func() int {
						passed, err := gomk.TestRunGateAndPrint(
							test.gate,
							test.findings,
							advisoryBaselineFile,
							"",
							"",
							"",
						)
						if err != nil {
							t.Fatal(err)
						}

						if !passed {
							return 1
						}

						return 0
					},
				)

				if result.Status != test.status || exit != test.exit {
					t.Fatalf(advisoryUnexpectedOutcome, result.Status, exit, test.status, test.exit)
				}

				if !strings.Contains(
					strings.Join(result.Findings, advisoryFindingBreak),
					test.message,
				) {
					t.Errorf(advisoryOmittedFinding, test.message, result.Findings)
				}
			},
		)
	}
}

func TestGateStepFromMarker(t *testing.T) {
	pass := gomk.TestGateStep(
		"lint-format",
		report.GateMarker{Name: "lint-format", Passed: true},
		true,
		0,
		nil,
	)
	if pass.Status != report.StatusOK {
		t.Errorf("passing gate should be ok, got %+v", pass)
	}

	fail := gomk.TestGateStep(
		"lint-gocyclo",
		report.GateMarker{
			Name:        "lint-gocyclo",
			Passed:      false,
			Findings:    []string{"a.go:42:1: gocyclo: too complex"},
			Remediation: "refresh the baseline.",
		},
		true,
		1,
		nil,
	)
	if fail.Status != report.StatusFailed {
		t.Fatalf("failing gate should be failed, got %+v", fail)
	}

	if fail.Note != "1 new finding" {
		t.Errorf("note = %q, want %q", fail.Note, "1 new finding")
	}

	if len(fail.Findings) == 0 {
		t.Error("failing gate must carry its findings")
	}
}

func TestGateStepFallbackWithoutMarker(t *testing.T) {
	step := gomk.TestGateStep("staticcheck-extra", report.GateMarker{}, false, 2, []string{"boom"})
	if step.Status != report.StatusFailed {
		t.Errorf("no-marker failure should be failed, got %+v", step)
	}

	if len(step.Findings) == 0 {
		t.Error("fallback must surface captured output so nothing is hidden")
	}
}
