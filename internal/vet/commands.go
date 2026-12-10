package vet

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/build"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Commands selects production files for each Go vet command.
//
// The Go package list supplies the files selected for the current platform.
//
// For example, the root package in a project with one production file
// produces this command.
//
//	go vet -json /project/main.go
func Commands(
	expand func([]string) ([]string, error),
	environment func() []string,
) ([][]string, error) {
	targets := os.Getenv("GO_VET_TARGETS")
	if targets == "" {
		targets = "./..."
	}

	packages, err := expand(strings.Fields(targets))
	if err != nil {
		return nil, err
	}

	if len(packages) == 0 {
		return nil, nil
	}

	slog.Info("lint list production packages for vet")
	command := exec.CommandContext(context.Background(), "go", "list", "-json", "--")
	// Package names follow the option terminator and cannot set command flags.
	command.Args = append(command.Args, packages...)
	command.Env = environment()
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		slog.Error("list production packages for vet", slog.Any("err", err))

		return nil, fmt.Errorf("list production packages for vet: %w", err)
	}

	decoder := json.NewDecoder(bytes.NewReader(output))
	commands := make([][]string, 0)

	for decoder.More() {
		var pkg build.Package
		if err := decoder.Decode(&pkg); err != nil {
			wrapped := fmt.Errorf("lint: decode go list output: %w", err)
			slog.Error("lint decode go list output failed", slog.Any("err", wrapped))

			return nil, wrapped
		}

		files := slices.Concat(pkg.GoFiles, pkg.CgoFiles)
		if len(files) == 0 {
			continue
		}

		arguments := []string{checkName, "-json"}

		for _, file := range files {
			arguments = append(arguments, filepath.Join(pkg.Dir, file))
		}

		commands = append(commands, arguments)
	}

	return commands, nil
}
