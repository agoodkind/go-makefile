// Command go-mk runs the Go build and quality workflows.
package main

import (
	"log/slog"
	"os"

	"goodkind.io/go-makefile/internal/gomakecmd"
)

func main() {
	status := gomakecmd.Run()
	slog.Debug("exit go-mk", slog.Int("status", status))
	os.Exit(status)
}
