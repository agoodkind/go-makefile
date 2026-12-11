package checkrun_test

import (
	"testing"

	"goodkind.io/go-makefile/internal/checkrun"
	"goodkind.io/go-makefile/internal/report"
)

func TestFinishedCheckViewKeepsStatusTableOnly(t *testing.T) {
	checks := []checkrun.Check{{Name: "check-1"}, {Name: "check-2"}}
	model := checkrun.TestNewCheckModel("go-mk check", len("check-2"), checks)
	model.Update(
		checkrun.FinishedCheckForTest(
			0,
			report.StepResult{
				Name:   "check-1",
				Status: report.StatusOK,
			},
		),
	)
	model.Update(
		checkrun.FinishedCheckForTest(
			1,
			report.StepResult{
				Name:     "check-2",
				Status:   report.StatusFailed,
				Findings: []string{"failure detail"},
			},
		),
	)
	want := "go-mk check\n\n  check-1  ok\n  check-2  FAILED"
	if got := model.View().Content; got != want {
		t.Fatalf("finished view = %q, want %q", got, want)
	}
}

func TestCheckCompletionDetailsExcludeStatusRows(t *testing.T) {
	results := []report.StepResult{
		{Name: "check-1", Status: report.StatusOK},
		{
			Name:     "check-2",
			Status:   report.StatusFailed,
			Findings: []string{"failure detail"},
		},
	}

	want := "\n  check-2\n  failure detail\n\n  1 check failed: check-2\n"
	if got := checkrun.TestCheckCompletionDetails(results); got != want {
		t.Fatalf("completion details = %q, want %q", got, want)
	}
}
