package gomakecmd_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestMakeBuildStampsVersionAndKeepsProjectFlags(t *testing.T) {
	t.Parallel()

	harness := newReuseHarness(t, "0")
	gomk.WriteFixtureFile(
		t,
		harness.path("main.go"),
		"package main\n\nvar Version, Commit, Dirty, BuildTime, Flavor string\n\n"+
			"func main() { println(Version, Commit, Dirty, BuildTime, Flavor) }\n",
	)
	harness.env["GO_MK_MODULES"] = "go-build.mk go-release.mk"
	harness.env["GO_MK_BIN"] = harness.engine
	harness.env["GOLANGCI_LINT"] = builtTestLinter(t)
	harness.env["VPKG"] = "main"

	harness.env["GO_BUILD_LDFLAGS"] = "-X main.Flavor=local"
	harness.env["BUNDLE_ID"] = "io.goodkind.tool"
	harness.env["DIST_DIR"] = "build output"

	harness.run("provision-bundle", 0)
	build := exec.CommandContext(
		t.Context(),
		"make",
		"-f",
		".make/go.mk",
		"build",
		"GIT_VERSION=v7",
		"GIT_COMMIT=12ab34",
		"GIT_DIRTY=false",
		"BUILD_TIME=2026-08-14T00:00:00Z",
		"LINT_GATES=lint-gocyclo",
	)
	build.Dir = harness.dir
	build.Env = gomk.TestTestProcessEnvironment(harness.env)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("make build: %v\n%s", err, output)
	}

	binary := exec.CommandContext(t.Context(), harness.path("build output/tool"))
	output, err := binary.CombinedOutput()
	if err != nil ||
		strings.TrimSpace(string(output)) != "v7 12ab34 false 2026-08-14T00:00:00Z local" {
		t.Fatalf("built executable reported %q, exit error %v", output, err)
	}
}

func TestMakeCleanDistPreservesAdjacentFiles(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeConsumerFile(t, dir, "dist output/tool", "binary")
	writeConsumerFile(t, dir, "dist", "keep")
	writeConsumerFile(t, dir, "output", "keep")
	command := exec.CommandContext(t.Context(), gomk.BuiltTestEngine(t), "make", "clean-dist")
	command.Dir = dir
	command.Env = gomk.TestTestProcessEnvironment(map[string]string{
		"GO_MK_MODULES": "go-build.mk",
		"BINARY":        "tool",
		"CMD":           ".",
		"DIST_DIR":      "dist output",
	})
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("go-mk make clean-dist: %v\n%s", err, output)
	}

	if _, err := os.Stat(filepath.Join(dir, "dist output")); !os.IsNotExist(err) {
		t.Fatalf("expected clean-dist to remove the distribution directory, got %v", err)
	}

	for _, name := range []string{"dist", "output"} {
		gomk.AssertFixtureFileText(t, filepath.Join(dir, name), "keep")
	}
}
