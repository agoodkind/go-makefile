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

	"github.com/google/shlex"
)

const goVetTargetsEnv = "GO_VET_TARGETS"

const (
	goVetFlagsEnv    = "GO_VET_FLAGS"
	goVetRunFlagsEnv = "GO_VET_RUN_FLAGS"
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
	targets := os.Getenv(goVetTargetsEnv)
	if targets == "" {
		targets = "./..."
	}

	moduleFlags, err := splitVetFlags(goVetFlagsEnv)
	if err != nil {
		return nil, err
	}

	runFlags, err := splitVetFlags(goVetRunFlagsEnv)
	if err != nil {
		return nil, err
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
		arguments = append(arguments, moduleFlags...)
		arguments = append(arguments, runFlags...)

		for _, file := range files {
			arguments = append(arguments, filepath.Join(pkg.Dir, file))
		}

		commands = append(commands, arguments)
	}

	return commands, nil
}

func splitVetFlags(envKey string) ([]string, error) {
	raw := strings.TrimSpace(os.Getenv(envKey))
	if raw == "" {
		return nil, nil
	}

	words, err := shlex.Split(raw)
	if err != nil {
		slog.Error("parse vet flags failed", slog.String("env", envKey), slog.Any("err", err))

		return nil, fmt.Errorf("parse %s: %w", envKey, err)
	}

	return words, nil
}
