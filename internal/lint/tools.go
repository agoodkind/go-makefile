package lint

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed tools.json
var toolPins []byte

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
		if pin.Override == "GOLANGCI_LINT_INSTALL" {
			return pin.spec(), nil
		}
	}

	return "", errMissingGolangciPin
}

// PrepareTools checks a direct GolangCI path or installs the pinned tools.
//
// The first executable check or install failure stops preparation.
//
// For example, when GOLANGCI_LINT="/opt/bin/golangci-lint" is not
// executable, PrepareTools logs an error and returns an error wrapping
// errGolangciNotExecutable with that path.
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
