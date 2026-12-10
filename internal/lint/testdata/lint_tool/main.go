// Package main records which managed fixture executable a consumer runs.
package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

const (
	fixtureCallsDirectory  = "calls"
	fixtureErrorField      = "error"
	fixtureRunOperation    = "run fixture tool"
	fixtureOpenOperation   = "open fixture calls directory"
	fixtureRecordOperation = "record fixture tool"
)

func main() {
	if err := recordTool(os.Args[0]); err != nil {
		slog.Error(fixtureRunOperation, slog.Any(fixtureErrorField, err))
		os.Exit(1)
	}
}

func recordTool(binary string) error {
	root, err := os.OpenRoot(fixtureCallsDirectory)
	if err != nil {
		slog.Error(fixtureOpenOperation, slog.Any(fixtureErrorField, err))

		return fmt.Errorf(fixtureOpenOperation+": %w", err)
	}

	defer func() { _ = root.Close() }()

	if err := root.WriteFile(filepath.Base(binary), []byte(binary), 0o600); err != nil {
		slog.Error(fixtureRecordOperation, slog.Any(fixtureErrorField, err))

		return fmt.Errorf(fixtureRecordOperation+": %w", err)
	}

	return nil
}
