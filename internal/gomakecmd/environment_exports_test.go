package gomakecmd_test

import (
	"path/filepath"
	"strings"
	"testing"
)

const testAllowlistedCgoPackage = "github.com/google/certificate-transparency-go/x509"

func TestReleaseExportsCgoOptionalFromConsumerMakefile(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}

	consumerDir := newReleaseMakeFixture(t)
	makefile := "GO_MK_DEV_DIR := " + repoRoot + "\n_GO_MK_PROVISIONED := 1\n" +
		"GO_MK_BIN := $(CURDIR)/.make/go-mk\n" +
		"BINARY := probe\nCMD := ./cmd/probe\n" +
		"GO_MK_CGO_OPTIONAL := " + testAllowlistedCgoPackage + "\n" +
		"include " + filepath.Join(repoRoot, "go.mk") + "\n" +
		"include " + filepath.Join(repoRoot, "go-release.mk") + "\n" +
		"probe-cgo-optional:\n\t@printf 'cgo_optional=%s\\n' \"$$GO_MK_CGO_OPTIONAL\"\n"
	writeConsumerFile(t, consumerDir, "Makefile", makefile)

	output, err := runConsumerMake(consumerDir, "--silent", "probe-cgo-optional")
	if err != nil {
		t.Fatalf("make probe-cgo-optional: %v\n%s", err, output)
	}

	if !strings.Contains(output, "cgo_optional="+testAllowlistedCgoPackage+"\n") {
		t.Fatalf(
			"recipe environment lacks GO_MK_CGO_OPTIONAL=%s:\n%s",
			testAllowlistedCgoPackage,
			output,
		)
	}
}

func TestReleaseExportsLibraryFromConsumerMakefile(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}

	consumerDir := newReleaseMakeFixture(t)
	makefile := "GO_MK_DEV_DIR := " + repoRoot + "\n_GO_MK_PROVISIONED := 1\n" +
		"GO_MK_BIN := $(CURDIR)/.make/go-mk\n" +
		"LIBRARY := 1\n" +
		"include " + filepath.Join(repoRoot, "go.mk") + "\n" +
		"include " + filepath.Join(repoRoot, "go-release.mk") + "\n" +
		"probe-library:\n\t@printf 'library=%s\\n' \"$$LIBRARY\"\n"
	writeConsumerFile(t, consumerDir, "Makefile", makefile)

	output, err := runConsumerMake(consumerDir, "--silent", "probe-library")
	if err != nil {
		t.Fatalf("make probe-library: %v\n%s", err, output)
	}

	if !strings.Contains(output, "library=1\n") {
		t.Fatalf("recipe environment lacks LIBRARY=1:\n%s", output)
	}
}
