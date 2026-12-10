package lint

import (
	"os"
	"strings"
)

// GolangciCommand builds the command for the requested mode.
//
// Run mode expands package targets before invoking the linter.
//
// For example:
//
//	_, args, err := GolangciCommand("run", expand)
//	// Result: args starts with run and --output.text.print-issued-lines=false on success.
func GolangciCommand(
	mode string,
	expand func([]string) ([]string, error),
) (string, []string, error) {
	binary := os.Getenv(GolangciBinaryEnv)
	if binary == "" {
		binary = DefaultGolangciBinary
	}

	flags := os.Getenv(GolangciRunFlagsEnv)
	if flags == "" || mode == "fmt" {
		flags = os.Getenv(GolangciFlagsEnv)
	}

	targets := os.Getenv(GolangciTargetsEnv)
	if targets == "" {
		targets = "./..."
	}

	packages := strings.Fields(targets)
	if mode == "run" {
		var err error
		packages, err = expand(packages)
		if err != nil {
			return "", nil, err
		}
	}

	args := []string{mode}
	if mode == "run" {
		args = append(args, "--output.text.print-issued-lines=false")
	}

	args = append(args, strings.Fields(flags)...)
	args = append(args, packages...)

	return binary, args, nil
}
