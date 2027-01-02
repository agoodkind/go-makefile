// Command download-release-assets prepares inputs for actions/download-artifact.
package main

import (
	"log/slog"
	"os"

	"goodkind.io/go-makefile/internal/release"
)

func main() {
	status := release.PlanArtifactDownload()
	slog.Debug("exit download-release-assets", slog.Int("status", status))
	os.Exit(status)
}
