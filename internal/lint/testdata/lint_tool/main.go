// Package main records which managed fixture executable a consumer runs.
package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

func main() {
	if err := recordTool(os.Args[0]); err != nil {
		slog.Error("run fixture tool", slog.Any("error", err))
		os.Exit(1)
	}
}

func recordTool(binary string) error {
	root, err := os.OpenRoot("calls")
	if err != nil {
		slog.Error("open fixture calls directory", slog.Any("error", err))

		return fmt.Errorf("open fixture calls directory: %w", err)
	}

	defer func() { _ = root.Close() }()

	if err := root.WriteFile(filepath.Base(binary), []byte(binary), 0o600); err != nil {
		slog.Error("record fixture tool", slog.Any("error", err))

		return fmt.Errorf("record fixture tool: %w", err)
	}

	return nil
}
