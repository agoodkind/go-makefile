// Package capture computes lint concurrency and records command output.
//
// It matches the lint-concurrency and command-capture helpers from
// scripts/go-mk-common.sh into pure-ish Go. ResolveConcurrency and LintGOFLAGS
// are deterministic and reproduce the shell arithmetic and GOFLAGS tokenization
// exactly. Run owns the one impure boundary: it spawns an external process and
// writes its combined output to a file, emitting a structured slog call at that
// boundary. The package never writes to stdout/stderr directly; diagnostics
// route through slog, mirroring the internal/baseline and internal/findings
// split.
//
// =============================================================================
// capture
// =============================================================================
package capture

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const minimumMulticoreSlots = 2

// ResolveConcurrency estimates available CPU slots.
//
// It subtracts the current load and one reserved CPU. It truncates toward
// zero, uses a minimum of two slots on multicore hosts, and caps the result
// at the CPU count.
//
//	fmt.Println(ResolveConcurrency(8, 2.5)) // 4
func ResolveConcurrency(cpuCount int, loadAverage float64) int {
	value := int(float64(cpuCount) - loadAverage - 1.0)

	minimum := minimumMulticoreSlots
	if cpuCount < minimumMulticoreSlots {
		minimum = 1
	}

	if value < minimum {
		value = minimum
	}

	if value > cpuCount {
		value = cpuCount
	}

	return value
}

// LintGOFLAGS sets the Go build concurrency flag.
//
// It preserves flags other than earlier -p= settings and appends the
// requested concurrency.
//
//	fmt.Println(LintGOFLAGS("-mod=vendor -p=2", 4)) // -mod=vendor -p=4
func LintGOFLAGS(existing string, concurrency int) string {
	var kept []string

	for token := range strings.FieldsSeq(existing) {
		if strings.HasPrefix(token, "-p=") {
			continue
		}

		kept = append(kept, token)
	}

	concurrencyFlag := "-p=" + strconv.Itoa(concurrency)
	if len(kept) == 0 {
		return concurrencyFlag
	}

	return strings.Join(kept, " ") + " " + concurrencyFlag
}

// Result captures the outcome of a Run: the combined-output file path and the
// command's exit status. Status mirrors GO_MK_COMMAND_STATUS in the shell
// helpers, where a non-zero command exit is recorded rather than treated as a
// hard error.
type Result struct {
	OutputPath string
	Status     int
}

// Run records a command's combined output and exit status.
//
// It returns a nonzero process exit in Result.Status. It returns an error if
// it cannot execute the command or write the output.
//
// For example, when output file creation and command execution succeed, running
// "go version" with outputPath "/tmp/go-version.out" writes the version string
// to that file and returns Status 0 and a nil error.
func Run(name string, args []string, env []string, outputPath string) (Result, error) {
	slog.Info(
		"capture.Run executing command",
		"command",
		name,
		"args",
		args,
		"output_path",
		outputPath,
	)

	out, createErr := os.Create(outputPath)
	if createErr != nil {
		slog.Error(
			"capture.Run failed to create output file",
			"output_path",
			outputPath,
			"error",
			createErr,
		)

		return Result{
			OutputPath: outputPath,
			Status:     0,
		}, fmt.Errorf("create command output: %w", createErr)
	}

	defer func() {
		if closeErr := out.Close(); closeErr != nil {
			slog.Error(
				"capture.Run failed to close output file",
				"output_path",
				outputPath,
				"error",
				closeErr,
			)
		}
	}()

	cmd := exec.CommandContext(context.Background(), name, args...)
	cmd.Env = env
	cmd.Stdout = out
	cmd.Stderr = out

	runErr := cmd.Run()
	if runErr == nil {
		return Result{OutputPath: outputPath, Status: 0}, nil
	}

	var exitErr *exec.ExitError
	isExit := errors.As(runErr, &exitErr)
	if isExit {
		slog.Info(
			"capture.Run command exited non-zero",
			"command",
			name,
			"status",
			exitErr.ExitCode(),
			"output_path",
			outputPath,
		)

		return Result{OutputPath: outputPath, Status: exitErr.ExitCode()}, nil
	}

	slog.Error(
		"capture.Run failed to execute command",
		"command",
		name,
		"output_path",
		outputPath,
		"error",
		runErr,
	)

	return Result{OutputPath: outputPath, Status: 0}, fmt.Errorf("run %s: %w", name, runErr)
}
