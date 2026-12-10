// Package vet runs Go vet for the selected source files.
package vet

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"slices"
)

const failureStatus = 1

// Result records the exit status, output, and any source violations from vet.
type Result struct {
	Status    int
	Output    []string
	Violation bool
}

// Run vets the selected production source files.
//
// The first failure stops the run. Go vet can print diagnostics in JSON and
// exit with status zero. Run returns status one when it finds a diagnostic.
//
// This example prints a message when vet reports a source violation.
//
//	result := Run(commands, capture)
//	if result.Violation {
//	    fmt.Println("Fix the vet findings.")
//	}
func Run(
	commands func() ([][]string, error),
	capture func([]string) ([]byte, []byte, error),
) Result {
	result := Result{Status: 0, Output: nil, Violation: false}
	selected, err := commands()
	if err != nil {
		result.fail(err.Error())

		return result
	}

	for _, arguments := range selected {
		stdout, stderr, err := capture(arguments)
		result.recordProcess(stderr, err)
		result.recordDiagnostics(stdout)

		if result.Status != 0 {
			break
		}
	}

	return result
}

func (result *Result) fail(message string) {
	if result.Status == 0 {
		result.Status = failureStatus
	}

	result.Output = append(result.Output, message)
}

func (result *Result) recordProcess(stderr []byte, err error) {
	previousLines := len(result.Output)
	result.recordStderr(stderr)
	if err == nil {
		return
	}

	if exitError, ok := errors.AsType[*exec.ExitError](err); ok {
		result.Status = exitError.ExitCode()

		if len(result.Output) > previousLines {
			return
		}
	}

	result.fail(err.Error())
}

// Older Go versions print a package header before writing vet JSON to stderr.
func (result *Result) recordStderr(stderr []byte) {
	const lineBreak = '\n'

	for len(stderr) > 0 {
		line, rest, _ := bytes.Cut(stderr, []byte{lineBreak})
		if bytes.HasPrefix(line, []byte("# ")) && bytes.HasPrefix(rest, []byte("{")) {
			decoder := json.NewDecoder(bytes.NewReader(rest))
			var packages diagnosticTree
			if err := decoder.Decode(&packages); err == nil {
				result.recordPackages(packages)
				stderr = bytes.TrimPrefix(rest[decoder.InputOffset():], []byte{lineBreak})

				continue
			}
		}

		result.Output = append(result.Output, string(line))
		stderr = rest
	}
}

type diagnosticTree map[string]map[string]json.RawMessage

type sourceMessage struct {
	Position string `json:"posn"`
	Message  string `json:"message"`
}

type diagnostic struct {
	sourceMessage

	Related []sourceMessage `json:"related"`
}

func (result *Result) recordDiagnostics(stdout []byte) {
	decoder := json.NewDecoder(bytes.NewReader(stdout))

	for {
		var packages diagnosticTree
		err := decoder.Decode(&packages)
		if errors.Is(err, io.EOF) {
			return
		}

		if err != nil {
			result.fail(fmt.Sprintf("Cannot read vet diagnostics: %v", err))

			return
		}

		result.recordPackages(packages)
	}
}

func (result *Result) recordPackages(packages diagnosticTree) {
	for _, packageName := range slices.Sorted(maps.Keys(packages)) {
		analyzers := packages[packageName]
		for _, analyzer := range slices.Sorted(maps.Keys(analyzers)) {
			result.recordAnalyzer(analyzer, analyzers[analyzer])
		}
	}
}

func (result *Result) recordAnalyzer(analyzer string, data json.RawMessage) {
	if bytes.HasPrefix(data, []byte("[")) {
		var diagnostics []diagnostic
		if err := json.Unmarshal(data, &diagnostics); err != nil {
			result.fail(fmt.Sprintf("Cannot read %s vet findings: %v", analyzer, err))

			return
		}

		for _, item := range diagnostics {
			result.recordFinding(analyzer, item)
		}

		return
	}

	var failure struct {
		Error string `json:"error"`
	}

	if err := json.Unmarshal(data, &failure); err != nil {
		result.fail(fmt.Sprintf("Cannot read %s vet error: %v", analyzer, err))

		return
	}

	result.fail(fmt.Sprintf("%s: %s", analyzer, failure.Error))
}

func (result *Result) recordFinding(analyzer string, finding diagnostic) {
	if finding.Message == "" {
		result.fail(fmt.Sprintf("The %s vet finding is missing a message.", analyzer))

		return
	}

	result.Violation = true
	result.fail(fmt.Sprintf("%s: %s (%s)", finding.Position, finding.Message, analyzer))

	for _, related := range finding.Related {
		result.Output = append(
			result.Output,
			fmt.Sprintf("%s: %s", related.Position, related.Message),
		)
	}
}
