package gomakecmd_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

const testAllowlistedCgoPackage = "github.com/google/certificate-transparency-go/x509"

func TestReleaseExportsCgoOptionalFromConsumerMakefile(t *testing.T) {
	repoRoot := gomk.TestRepositoryRoot(t)

	consumerDir := newReleaseMakeFixture(t)
	bundledGoMK := writeBundledGoMKFixture(t, consumerDir)
	makefile := "GO_MK_DEV_DIR := " + repoRoot + "\n_GO_MK_PROVISIONED := 1\n" +
		"GO_MK_BIN := $(CURDIR)/.make/go-mk\n" +
		"BINARY := probe\nCMD := ./cmd/probe\n" +
		"GO_MK_CGO_OPTIONAL := " + testAllowlistedCgoPackage + "\n" +
		"include " + bundledGoMK + "\n" +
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
	bundledGoMK := writeBundledGoMKFixture(t, consumerDir)
	makefile := "GO_MK_DEV_DIR := " + repoRoot + "\n_GO_MK_PROVISIONED := 1\n" +
		"GO_MK_BIN := $(CURDIR)/.make/go-mk\n" +
		"LIBRARY := 1\n" +
		"include " + bundledGoMK + "\n" +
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

func TestReleaseCompilePreservesProjectFlags(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"provision-bundle", "provision"} {
		t.Run(
			mode,
			func(t *testing.T) {
				dir := newReleaseMakeFixture(t)
				writeConsumerFile(
					t,
					dir,
					"Makefile",
					gomk.ReadFixtureFile(t, "testdata/release-flags.mk"),
				)
				writeConsumerFile(
					t,
					dir,
					"main.go",
					gomk.ReadFixtureFile(t, "testdata/release-flags.go"),
				)
				writeConsumerFile(t, dir, "go.mod", "module example.org/probe\n\ngo 1.26\n")

				platform := runtime.GOOS + "/" + runtime.GOARCH
				provision := exec.CommandContext(t.Context(), gomk.BuiltTestEngine(t), mode)
				provision.Dir = dir
				provision.Env = gomk.TestTestProcessEnvironment(map[string]string{
					"GO_MK_DEV_DIR": gomk.TestRepositoryRoot(t),
					"GO_MK_MODULES": "go-build.mk go-release.mk",
				})
				if out, err := provision.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v\n%s", mode, err, out)
				}

				out, err := runConsumerMake(
					dir,
					"release-compile",
					"RELEASE_PLATFORMS="+platform,
					"RELEASE_TAG=v1.2.3",
				)
				if err != nil {
					t.Fatalf("release-compile: %v\n%s", err, out)
				}

				bin := filepath.Join(dir, "dist", "probe_"+runtime.GOOS+"_"+runtime.GOARCH, "probe")
				got, err := exec.CommandContext(t.Context(), bin).CombinedOutput()
				if err != nil || string(got) != "project release v1.2.3" {
					t.Fatalf("compiled release printed %q, error %v", got, err)
				}
			},
		)
	}
}
