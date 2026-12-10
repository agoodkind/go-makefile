package vet

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os/exec"

	"goodkind.io/go-makefile/internal/report"
)

const checkName = "vet"

// Step runs vet and returns its findings for the build report.
//
// It reports command failures and signals when an analyzer finds a violation.
//
// A caller can print the findings after a failed check.
//
//	step, status := Step(expand, environment, markViolation)
//	if status != 0 {
//	    fmt.Println(step.Findings)
//	}
func Step(
	expand func([]string) ([]string, error),
	environment func() []string,
	markViolation func(),
) (report.StepResult, int) {
	result := check(expand, environment, markViolation)
	if result.Status == 0 {
		return report.StepResult{
			Name:        checkName,
			Status:      report.StatusOK,
			Note:        "",
			Findings:    nil,
			Remediation: "",
		}, 0
	}

	return report.StepResult{
		Name:        checkName,
		Status:      report.StatusFailed,
		Note:        "",
		Remediation: "",
		Findings:    result.Output,
	}, result.Status
}

// Print runs vet and writes any diagnostics.
//
// It returns an error when vet finds a violation or cannot complete the check.
//
// A command can exit after writing vet's output to stderr.
//
//	return Print(expand, environment, markViolation, writeStderr)
func Print(
	expand func([]string) ([]string, error),
	environment func() []string,
	markViolation func(),
	writeStderr func(string),
) error {
	result := check(expand, environment, markViolation)
	for _, line := range result.Output {
		writeStderr(line + "\n")
	}

	if result.Status != 0 {
		return exitStatusError{status: result.Status}
	}

	return nil
}

type exitStatusError struct {
	status int
}

func (err exitStatusError) Error() string {
	return fmt.Sprintf("exit status %d", err.status)
}

func check(
	expand func([]string) ([]string, error),
	environment func() []string,
	markViolation func(),
) Result {
	result := Run(
		func() ([][]string, error) { return Commands(expand, environment) },
		func(args []string) ([]byte, []byte, error) { return capture(args, environment()) },
	)
	if result.Violation {
		markViolation()
	}

	return result
}

func capture(args, environment []string) ([]byte, []byte, error) {
	slog.Info("vet run tool", slog.String("tool", checkName))
	command := exec.CommandContext(context.Background(), "go", args...)
	command.Env = environment

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()

	return stdout.Bytes(), stderr.Bytes(), err
}
