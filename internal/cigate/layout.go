// Package cigate selects CI jobs and writes their GitHub Actions outputs.
package cigate

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"goodkind.io/go-makefile/internal/cioutput"
	"goodkind.io/go-makefile/internal/lint"
)

type entry struct {
	Name                  string `json:"name"`
	Command               string `json:"command"`
	SecondaryCommand      string `json:"secondary_command"`
	ContinueOnError       bool   `json:"continue_on_error"`
	InstallGolangciLint   bool   `json:"install_golangci_lint"`
	GolangciLintCacheSlug string `json:"lint_cache_slug"`
	usesCgo               bool
}

type matrix struct {
	Include []entry `json:"include"`
}

type layoutMode string

const (
	parallelLayout    layoutMode = "parallel"
	splitLayout       layoutMode = "split"
	singleLayout      layoutMode = "single"
	qualityGateLayout layoutMode = "quality-gate"
)

const (
	buildCheckCommand = "make build-check"
	golangciGate      = "lint-golangci"
)

var (
	errUnknownQualityGate = errors.New("unsupported go-makefile quality gate")
	errInvalidJobLayout   = errors.New("invalid job_layout")
)

var testGate = entry{
	Name:                  "Test",
	Command:               "make test",
	SecondaryCommand:      "",
	ContinueOnError:       false,
	InstallGolangciLint:   false,
	GolangciLintCacheSlug: "",
	usesCgo:               true,
}

var buildCheck = entry{
	Name:                  "Quality",
	Command:               buildCheckCommand,
	SecondaryCommand:      "",
	ContinueOnError:       false,
	InstallGolangciLint:   true,
	GolangciLintCacheSlug: "golangci",
	usesCgo:               true,
}

var parallelGates = []entry{
	{
		Name:                  "Quality / Vet",
		Command:               "make vet",
		SecondaryCommand:      "",
		ContinueOnError:       false,
		InstallGolangciLint:   false,
		GolangciLintCacheSlug: "",
		usesCgo:               true,
	},
	{
		Name:                  "Quality / Test",
		Command:               testGate.Command,
		SecondaryCommand:      "",
		ContinueOnError:       false,
		InstallGolangciLint:   false,
		GolangciLintCacheSlug: "",
		usesCgo:               testGate.usesCgo,
	},
	{
		Name:                  "Quality / Golangci Lint",
		Command:               "make " + golangciGate,
		SecondaryCommand:      "",
		ContinueOnError:       false,
		InstallGolangciLint:   true,
		GolangciLintCacheSlug: "golangci",
		usesCgo:               true,
	},
	{
		Name:                  "Quality / Format",
		Command:               "make lint-format",
		SecondaryCommand:      "",
		ContinueOnError:       false,
		InstallGolangciLint:   true,
		GolangciLintCacheSlug: "",
		usesCgo:               false,
	},
	{
		Name:                  "Quality / Gocyclo",
		Command:               "make lint-gocyclo",
		SecondaryCommand:      "",
		ContinueOnError:       false,
		InstallGolangciLint:   false,
		GolangciLintCacheSlug: "",
		usesCgo:               false,
	},
	{
		Name:                  "Quality / Deadcode",
		Command:               "make lint-deadcode",
		SecondaryCommand:      "",
		ContinueOnError:       true,
		InstallGolangciLint:   false,
		GolangciLintCacheSlug: "",
		usesCgo:               true,
	},
	{
		Name:                  "Quality / Staticcheck Extra",
		Command:               "make staticcheck-extra",
		SecondaryCommand:      "",
		ContinueOnError:       false,
		InstallGolangciLint:   false,
		GolangciLintCacheSlug: "",
		usesCgo:               true,
	},
	{
		Name:                  "Quality / Govulncheck",
		Command:               "make govulncheck",
		SecondaryCommand:      "",
		ContinueOnError:       true,
		InstallGolangciLint:   false,
		GolangciLintCacheSlug: "",
		usesCgo:               true,
	},
	{
		Name:                  "Quality / Go Version",
		Command:               "make go-version-check",
		SecondaryCommand:      "",
		ContinueOnError:       false,
		InstallGolangciLint:   false,
		GolangciLintCacheSlug: "",
		usesCgo:               false,
	},
}

func gateForTarget(target string) (entry, error) {
	command := "make " + target
	if command == buildCheck.Command {
		return buildCheck, nil
	}

	for _, gate := range parallelGates {
		if gate.Command == command {
			return gate, nil
		}
	}

	slog.Error(
		"select CI quality gate",
		slog.String("target", target),
		slog.Any("err", errUnknownQualityGate),
	)

	return entry{}, fmt.Errorf("%w %q", errUnknownQualityGate, target)
}

func jobLayout(layout layoutMode) (matrix, error) {
	switch layout {
	case parallelLayout:
		return matrix{Include: parallelGates}, nil
	case splitLayout:
		return matrix{Include: []entry{testGate, buildCheck}}, nil
	case singleLayout:
		checks := buildCheck
		checks.Name = "Checks"
		checks.SecondaryCommand = testGate.Command

		return matrix{Include: []entry{checks}}, nil
	case qualityGateLayout:
		// The quality gate layout uses a separate manifest.
	}

	slog.Error(
		"select CI job layout",
		slog.String("layout", string(layout)),
		slog.Any("err", errInvalidJobLayout),
	)

	return matrix{}, fmt.Errorf(
		"%w %q: expected parallel, split, or single",
		errInvalidJobLayout,
		layout,
	)
}

func writeJobLayout(layout layoutMode) error {
	jobs, err := jobLayout(layout)
	if err != nil {
		return err
	}

	data, err := json.Marshal(jobs)
	if err != nil {
		slog.Error("encode CI job matrix", slog.Any("err", err))

		return fmt.Errorf("encode CI job matrix: %w", err)
	}

	return appendOutputs("matrix=" + string(data) + "\n")
}

func appendOutputs(values string) error {
	if err := cioutput.Write(os.Getenv(lint.GitHubOutputEnv), values); err != nil {
		slog.Error("write CI job outputs", slog.Any("err", err))

		return fmt.Errorf("write CI job outputs: %w", err)
	}

	return nil
}
