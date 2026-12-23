// Command render applies a scaffold template to a JSON document.
package main

import (
	"log/slog"
	"os"

	"goodkind.io/go-makefile/internal/render"
)

func main() {
	status := render.Run()
	slog.Debug("exit render", slog.Int("status", status))
	os.Exit(status)
}
