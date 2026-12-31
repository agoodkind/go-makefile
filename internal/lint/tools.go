package lint

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed tools.json
var toolPins []byte

const (
	golangciInstallOverride = "GOLANGCI_LINT_INSTALL"
	golangciVersionCommand  = "version"
	golangciShortFlag       = "--short"
	versionPrefix           = "v"
)

type toolPin struct {
	Override string `json:"override"`
	Install  string `json:"install"`
}

var (
	errMissingToolPinFields = errors.New(
		"each pin in lint tools.json requires an override and install specification",
	)
	errMissingGolangciPin    = errors.New("declare GOLANGCI_LINT_INSTALL in lint tools.json")
	errGolangciNotExecutable = errors.New("GOLANGCI_LINT is not executable")
)

var readToolPins = sync.OnceValues(func() ([]toolPin, error) {
	var pins []toolPin
	if err := json.Unmarshal(toolPins, &pins); err != nil {
		return nil, fmt.Errorf("read lint tools.json: %w", err)
	}

	for _, pin := range pins {
		if pin.Override == "" || pin.Install == "" {
			return nil, errMissingToolPinFields
		}
	}

	return pins, nil
})

// GolangciInstallSpec returns the configured GolangCI install specification.
//
// A consumer override takes precedence over the embedded version.
//
//	spec, err := GolangciInstallSpec()
//	// Result: spec contains the pinned module path and version.
func GolangciInstallSpec() (string, error) {
	pins, err := readToolPins()
	if err != nil {
		return "", err
	}

	for _, pin := range pins {
		if pin.Override == golangciInstallOverride {
			return pin.spec(), nil
		}
	}

	return "", errMissingGolangciPin
}

func pinnedGolangciVersion() (string, bool) {
	spec, err := GolangciInstallSpec()
	if err != nil {
		return "", false
	}

	_, version, ok := strings.Cut(spec, installVersionSeparator)
	version = strings.TrimPrefix(strings.TrimSpace(version), versionPrefix)
	if !ok || version == "" {
		return "", false
	}

	return version, true
}

func matchingPathGolangci(executable func(string) bool) (string, bool) {
	want, ok := pinnedGolangciVersion()
	if !ok {
		return "", false
	}

	path, err := exec.LookPath(DefaultGolangciBinary)
	if err != nil || !executable(path) {
		return "", false
	}

	// #nosec G204 -- path resolves the pinned golangci-lint binary from PATH.
	output, err := exec.CommandContext(
		context.Background(),
		path,
		golangciVersionCommand,
		golangciShortFlag,
	).Output()
	if err != nil {
		return "", false
	}

	got := strings.TrimPrefix(strings.TrimSpace(string(output)), versionPrefix)
	if got != want {
		return "", false
	}

	slog.Info(
		"reuse golangci-lint from PATH",
		slog.String("path", path),
		slog.String("version", got),
	)

	return path, true
}

// PrepareTools checks a direct GolangCI path or installs the pinned tools.
//
// The first executable check or install failure stops preparation.
//
//	if err := PrepareTools(install, executable); err != nil {
//	    return err // The first failed install stops preparation.
//	}
func PrepareTools(
	install func(string) error,
	executable func(string) bool,
) error {
	binary := os.Getenv(GolangciBinaryEnv)
	if filepath.IsAbs(binary) {
		if !executable(binary) {
			slog.Error(
				"prepare GolangCI",
				slog.String("path", binary),
				slog.Any("err", errGolangciNotExecutable),
			)

			return fmt.Errorf("%w: %s", errGolangciNotExecutable, binary)
		}

		return nil
	}

	if _, ok := matchingPathGolangci(executable); ok {
		return nil
	}

	pins, err := readToolPins()
	if err != nil {
		return err
	}

	for _, pin := range pins {
		if err := install(pin.spec()); err != nil {
			return err
		}
	}

	return nil
}

func (pin toolPin) spec() string {
	if override := strings.TrimSpace(os.Getenv(pin.Override)); override != "" {
		return override
	}

	return pin.Install
}
