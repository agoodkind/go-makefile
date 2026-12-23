package gomakecmd_test

import (
	"os/exec"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestBundledRulesPreserveMakeVariablesAndRecipeExports(t *testing.T) {
	t.Parallel()

	dir := newReleaseMakeFixture(t)
	source := gomk.ReadFixtureFile(t, "testdata/parity.mk")
	writeConsumerFile(t, dir, "Makefile", source)

	// Use the same Git revision and build time for both sets of Make rules.
	probe := func(command string, overrides ...string) string {
		t.Helper()
		provision := exec.CommandContext(t.Context(), gomk.BuiltTestEngine(t), command)
		provision.Dir = dir
		provision.Env = gomk.TestTestProcessEnvironment(map[string]string{
			"GO_MK_DEV_DIR": gomk.TestRepositoryRoot(t),
			"GO_MK_MODULES": "go-build.mk go-service.mk go-release.mk",
		})
		if output, err := provision.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", command, err, output)
		}

		args := []string{"--silent", "inspect", "BUILD_TIME=2026-01-01T00:00:00Z"}
		output, err := runConsumerMake(dir, append(args, overrides...)...)
		if err != nil {
			t.Fatalf("consumer target after %s: %v\n%s", command, err, output)
		}

		return output
	}

	for _, overrides := range [][]string{
		nil,
		{"LINT_CONCURRENCY=2", "INSTALL_DIR=custom path", "GO_BUILD_LDFLAGS=-X main.Id=cli"},
	} {
		bundle := probe("provision-bundle", overrides...)
		archive := probe("provision", overrides...)
		if bundle != archive {
			t.Errorf(
				"make inspect %v differs\narchive:\n%s\nbundle:\n%s",
				overrides,
				archive,
				bundle,
			)
		}
	}
}
