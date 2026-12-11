// Command go-mk-install installs a binary from a GitHub release.
package main

import (
	"log/slog"
	"os"

	"goodkind.io/go-makefile/internal/installer"
)

func main() {
	slog.Info("go-mk-install invoked")
	os.Exit(installer.Main())
}
