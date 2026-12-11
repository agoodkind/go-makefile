// Command verify-release checks the archives in a published release.
package main

import (
	"log/slog"
	"os"

	"goodkind.io/go-makefile/internal/releaseverify"
)

func main() {
	slog.Info("verify release command start")
	os.Exit(releaseverify.Main())
}
