// Package cioutput appends step outputs to the file GitHub Actions provides.
package cioutput

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

var errOutputRequired = errors.New("GITHUB_OUTPUT is required")

// Write appends step outputs to the configured file.
//
// The file and any symbolic link must stay inside its parent directory.
// Pass the file the runner assigned to the current step.
//
//	if err := Write(os.Getenv("GITHUB_OUTPUT"), "changed=true\n"); err != nil {
//		log.Fatal(err)
//	}
//	// GitHub Actions exposes the changed output as true.
func Write(path, contents string) error {
	if path == "" {
		return errOutputRequired
	}

	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		slog.Error("open GitHub Actions output directory", slog.Any("err", err))

		return fmt.Errorf("open GITHUB_OUTPUT directory: %w", err)
	}

	defer func() { _ = root.Close() }()

	output, err := root.OpenFile(filepath.Base(path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		slog.Error("open GitHub Actions output", slog.Any("err", err))

		return fmt.Errorf("open GITHUB_OUTPUT: %w", err)
	}

	_, writeErr := output.WriteString(contents)
	if err := errors.Join(writeErr, output.Close()); err != nil {
		slog.Error("write GitHub Actions output", slog.Any("err", err))

		return fmt.Errorf("write GITHUB_OUTPUT: %w", err)
	}

	return nil
}
