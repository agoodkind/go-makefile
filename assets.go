// Package gomakefile supplies the release assets used by the go-mk engine.
package gomakefile

import "embed"

// Assets contains the configuration, notices and bootstrap helper.
//
// Each release supplies its own files to the build commands.
//
// Example file: golangci.yml.
//
//go:embed go-build.mk go-release.mk golangci.yml notices.txt scripts/go-mk-bootstrap.sh
var Assets embed.FS
