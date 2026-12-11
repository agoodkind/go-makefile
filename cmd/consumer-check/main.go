// Command consumer-check compares go-makefile revisions with consumer builds.
package main

import (
	"log/slog"
	"os"

	"goodkind.io/go-makefile/internal/consumercheck"
)

func main() {
	slog.Info("consumer-check invoked")
	os.Exit(consumercheck.Main())
}
