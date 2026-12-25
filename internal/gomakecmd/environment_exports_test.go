package gomakecmd_test

import (
	"path/filepath"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

const testAllowlistedCgoPackage = "github.com/google/certificate-transparency-go/x509"

func TestReleaseExportsCgoOptionalFromConsumerMakefile(t *testing.T) {
	repoRoot := gomk.TestRepositoryRoot(t)

	consumerDir := newReleaseMakeFixture(t)
	makefile := "GO_MK_DEV_DIR := " + repoRoot + "\n_GO_MK_PROVISIONED := 1\n" +
		"GO_MK_BIN := $(CURDIR)/.make/go-mk\n" +
		"BINARY := probe\nCMD := ./cmd/probe\n" +
		"GO_MK_CGO_OPTIONAL := " + testAllowlistedCgoPackage + "\n" +
		"include " + makeIncludePath(repoRoot, "go.mk") + "\n" +
		"include " + makeIncludePath(repoRoot, "go-release.mk") + "\n" +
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
	repoRoot := gomk.TestRepositoryRoot(t)

	consumerDir := newReleaseMakeFixture(t)
	makefile := "GO_MK_DEV_DIR := " + repoRoot + "\n_GO_MK_PROVISIONED := 1\n" +
		"GO_MK_BIN := $(CURDIR)/.make/go-mk\n" +
		"LIBRARY := 1\n" +
		"include " + makeIncludePath(repoRoot, "go.mk") + "\n" +
		"include " + makeIncludePath(repoRoot, "go-release.mk") + "\n" +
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

func TestReleaseExportsBundleIDAndCustomLdflagsFromConsumerMakefile(t *testing.T) {
	repoRoot := gomk.TestRepositoryRoot(t)

	consumerDir := newReleaseMakeFixture(t)
	for _, moduleName := range []string{"go-build.mk", "go-release.mk"} {
		if err := gomk.CopyFixtureFile(
			filepath.Join(repoRoot, moduleName),
			filepath.Join(consumerDir, ".make", moduleName),
		); err != nil {
			t.Fatalf("seed %s: %v", moduleName, err)
		}
	}

	makefile := "GO_MK_DEV_DIR := " + repoRoot + "\n_GO_MK_PROVISIONED := 1\n" +
		"GO_MK_BIN := $(CURDIR)/.make/go-mk\n" +
		"BINARY := clyde\nCMD := ./cmd/clyde\n" +
		"GKLOG_VPKG := goodkind.io/gklog/version\n" +
		"GO_MK_MODULES := go-build.mk go-release.mk\n" +
		"GO_BUILD_LDFLAGS += -X goodkind.io/clyde/internal/daemonsupervisor.BuildFingerprint=abc123\n" +
		"RELEASE_LDFLAGS := -X example.com/release.Only=1\n" +
		"include " + makeIncludePath(repoRoot, "go.mk") + "\n" +
		"probe-release-signing:\n" +
		"\t@printf 'bundle_id=%s\\n' \"$$BUNDLE_ID\"\n" +
		"\t@printf 'custom_ldflags=%s\\n' \"$$GO_BUILD_CUSTOM_LDFLAGS\"\n" +
		"\t@printf 'release_ldflags=%s\\n' \"$$RELEASE_LDFLAGS\"\n"
	writeConsumerFile(t, consumerDir, "Makefile", makefile)

	output, err := runConsumerMake(consumerDir, "--silent", "probe-release-signing")
	if err != nil {
		t.Fatalf("make probe-release-signing: %v\n%s", err, output)
	}

	if !strings.Contains(output, "bundle_id=io.goodkind.clyde\n") {
		t.Fatalf("recipe environment lacks BUNDLE_ID=io.goodkind.clyde:\n%s", output)
	}

	wantCustom := "custom_ldflags=-X goodkind.io/clyde/internal/daemonsupervisor.BuildFingerprint=abc123\n"
	if !strings.Contains(output, wantCustom) {
		t.Fatalf("recipe environment lacks captured GO_BUILD_CUSTOM_LDFLAGS:\n%s", output)
	}

	if strings.Contains(output, "goodkind.io/gklog/version.Version=") {
		t.Fatalf("GO_BUILD_CUSTOM_LDFLAGS leaked local gklog version stamp:\n%s", output)
	}

	if !strings.Contains(output, "release_ldflags=-X example.com/release.Only=1\n") {
		t.Fatalf("recipe environment lacks RELEASE_LDFLAGS:\n%s", output)
	}
}
