package lint_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"goodkind.io/go-makefile/internal/lint"
)

func TestPrepareToolsHonorsInstallOverrides(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GOLANGCI_LINT", "golangci-lint")
	t.Setenv("GOLANGCI_LINT_INSTALL", "example.com/linter@v1.0.0")
	t.Setenv("GOFUMPT_INSTALL", "example.com/formatter@v2.0.0")
	t.Setenv("GOIMPORTS_INSTALL", "example.com/imports@v3.0.0")

	var installed []string
	err := lint.PrepareTools(
		func(spec string) error {
			installed = append(installed, spec)

			return nil
		},
		func(string) bool {
			t.Fatal("a command name must use the configured installer")

			return false
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"example.com/linter@v1.0.0",
		"example.com/formatter@v2.0.0",
		"example.com/imports@v3.0.0",
	}
	if !slices.Equal(installed, want) {
		t.Fatalf("installed = %v, want %v", installed, want)
	}
}

func TestPrepareToolsReportsInstallFailure(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GOLANGCI_LINT", "golangci-lint")
	want := errors.New("installation failed")
	err := lint.PrepareTools(
		func(string) error { return want },
		func(string) bool { return false },
	)
	if !errors.Is(err, want) {
		t.Fatalf("installation error = %v, want %v", err, want)
	}
}

func TestPrepareToolsReusesMatchingPathBinary(t *testing.T) {
	binDir := t.TempDir()
	fakeBin := filepath.Join(binDir, "golangci-lint")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\necho 2.16.0\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", binDir)
	t.Setenv("GOLANGCI_LINT", "golangci-lint")
	t.Setenv("GOLANGCI_LINT_INSTALL", "example.com/linter@v2.16.0")

	err := lint.PrepareTools(
		func(string) error {
			t.Fatal("matching PATH binary must skip go install")

			return nil
		},
		func(path string) bool { return path == fakeBin },
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPrepareToolsIgnoresMismatchedPathBinary(t *testing.T) {
	binDir := t.TempDir()
	fakeBin := filepath.Join(binDir, "golangci-lint")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\necho 2.14.0\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", binDir)
	t.Setenv("GOLANGCI_LINT", "golangci-lint")
	t.Setenv("GOLANGCI_LINT_INSTALL", "example.com/linter@v2.16.0")

	installed := false
	err := lint.PrepareTools(
		func(string) error {
			installed = true

			return nil
		},
		func(path string) bool { return path == fakeBin },
	)
	if err != nil {
		t.Fatal(err)
	}
	if !installed {
		t.Fatal("mismatched PATH binary must fall back to go install")
	}
}
