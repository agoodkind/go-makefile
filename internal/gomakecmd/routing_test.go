package gomakecmd_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestWorkspacePreservesGeneratedAndLocalModules(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "local checkout")
	work := filepath.Join(dir, "go.work")
	gomk.WriteFixtureFile(t, filepath.Join(dir, "go.mod"), "module example.com/demo\n\ngo 1.26\n")
	gomk.WriteFixtureFile(
		t,
		work,
		"go 1.26\n\nuse (\n\t.\n\t\"./generated code\"\n\t\"./missing module\"\n)\n",
	)
	command := exec.Command(gomk.BuiltTestEngine(t), "make", "go-mk-workspace")
	command.Dir = dir
	command.Env = gomk.TestTestProcessEnvironment(map[string]string{
		"GO_MK_WORKSPACE_USE": `"./generated code"`,
	})
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("go-mk-workspace: %v\n%s", err, output)
	}

	result := gomk.ReadFixtureFile(t, work)
	hasGenerated := strings.Contains(result, "./generated code")
	hasLocal := strings.Contains(result, "\t.\n")
	if strings.Contains(result, "missing module") || !hasGenerated || !hasLocal {
		t.Fatalf("expected only the undeclared missing module to be removed:\n%s", result)
	}
}

func TestWorkspaceDoesNotEditAnInheritedWorkspace(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "nested")
	parent := "go 1.26\n\nuse .\n"
	gomk.WriteFixtureFile(t, filepath.Join(root, "go.work"), parent)
	gomk.WriteFixtureFile(t, filepath.Join(root, "go.mod"), "module example.com/root\n\ngo 1.26\n")
	gomk.WriteFixtureFile(t, filepath.Join(dir, "go.mod"), "module example.com/nested\n\ngo 1.26\n")

	for _, disable := range []string{"1", ""} {
		command := exec.Command(gomk.BuiltTestEngine(t), "make", "go-mk-workspace")
		command.Dir = dir
		command.Env = gomk.TestTestProcessEnvironment(map[string]string{
			"GO_MK_WORKSPACE_NO_AUTOSHADOW": disable,
		})
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("go-mk-workspace: %v\n%s", err, output)
		}

		gomk.AssertFixtureFileText(t, filepath.Join(root, "go.work"), parent)
		_, err := os.Stat(filepath.Join(dir, "go.work"))
		if disable != "" && !os.IsNotExist(err) {
			t.Fatalf("opt-out should leave the nested checkout without go.work: %v", err)
		}

		if disable == "" && err != nil {
			t.Fatalf("expected a local workspace for the nested module: %v", err)
		}
	}
}
