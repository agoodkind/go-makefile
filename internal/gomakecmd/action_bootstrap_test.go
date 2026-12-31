package gomakecmd_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestBootstrapActionInstallsHelperIntoColdDirectory(t *testing.T) {
	t.Parallel()

	root := gomk.TestRepositoryRoot(t)
	want := gomk.ReadFixtureFile(t, filepath.Join(root, "scripts", "go-mk-bootstrap.sh"))
	dir := filepath.Join(t.TempDir(), "module with spaces")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create module directory: %v", err)
	}

	env := map[string]string{
		"GO_MK_BOOTSTRAP_DIR": dir,
		"GO_MK_DEV_DIR":       "",
	}
	runBootstrapInstallAction(t, root, env)

	target := filepath.Join(dir, ".make", "scripts", "go-mk-bootstrap.sh")
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read installed helper: %v", err)
	}

	if string(got) != want {
		t.Fatal("installed helper bytes differ from scripts/go-mk-bootstrap.sh")
	}

	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat installed helper: %v", err)
	}

	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed helper mode = %#o, want executable", info.Mode().Perm())
	}
}

func TestBootstrapActionPreservesExistingHelperAndReplacesEmpty(t *testing.T) {
	t.Parallel()

	root := gomk.TestRepositoryRoot(t)
	want := gomk.ReadFixtureFile(t, filepath.Join(root, "scripts", "go-mk-bootstrap.sh"))

	warmDir := t.TempDir()
	warmHelper := filepath.Join(warmDir, ".make", "scripts", "go-mk-bootstrap.sh")
	if err := os.MkdirAll(filepath.Dir(warmHelper), 0o755); err != nil {
		t.Fatalf("create warm helper directory: %v", err)
	}

	existing := []byte("#!/usr/bin/env bash\n# preserved\n")
	if err := os.WriteFile(warmHelper, existing, 0o755); err != nil {
		t.Fatalf("write warm helper: %v", err)
	}

	warmEnv := map[string]string{
		"GO_MK_BOOTSTRAP_DIR": warmDir,
		"GO_MK_DEV_DIR":       "",
	}
	runBootstrapInstallAction(t, root, warmEnv)

	gotWarm, err := os.ReadFile(warmHelper)
	if err != nil {
		t.Fatalf("read warm helper: %v", err)
	}

	if string(gotWarm) != string(existing) {
		t.Fatal("existing non-empty helper was overwritten")
	}

	emptyDir := t.TempDir()
	emptyHelper := filepath.Join(emptyDir, ".make", "scripts", "go-mk-bootstrap.sh")
	if err := os.MkdirAll(filepath.Dir(emptyHelper), 0o755); err != nil {
		t.Fatalf("create empty helper directory: %v", err)
	}

	if err := os.WriteFile(emptyHelper, nil, 0o644); err != nil {
		t.Fatalf("write empty helper: %v", err)
	}

	emptyEnv := map[string]string{
		"GO_MK_BOOTSTRAP_DIR": emptyDir,
		"GO_MK_DEV_DIR":       "",
	}
	runBootstrapInstallAction(t, root, emptyEnv)

	gotEmpty, err := os.ReadFile(emptyHelper)
	if err != nil {
		t.Fatalf("read replaced helper: %v", err)
	}

	if string(gotEmpty) != want {
		t.Fatal("empty helper was not replaced with scripts/go-mk-bootstrap.sh")
	}
}

func TestBootstrapActionSkipsWhenDevDirSet(t *testing.T) {
	t.Parallel()

	root := gomk.TestRepositoryRoot(t)
	dir := t.TempDir()
	env := map[string]string{
		"GO_MK_BOOTSTRAP_DIR": dir,
		"GO_MK_DEV_DIR":       root,
	}
	runBootstrapInstallAction(t, root, env)

	target := filepath.Join(dir, ".make", "scripts", "go-mk-bootstrap.sh")
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("stat %s = %v, want absent when GO_MK_DEV_DIR is set", target, err)
	}
}

func TestBootstrapActionSeedsMultipleModuleDirectories(t *testing.T) {
	t.Parallel()

	root := gomk.TestRepositoryRoot(t)
	want := gomk.ReadFixtureFile(t, filepath.Join(root, "scripts", "go-mk-bootstrap.sh"))
	base := t.TempDir()
	first := filepath.Join(base, "cli")
	second := filepath.Join(base, "daemon")
	third := filepath.Join(base, "provider")
	for _, dir := range []string{first, second, third} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create module directory %s: %v", dir, err)
		}
	}

	env := map[string]string{
		"GO_MK_BOOTSTRAP_DIRS": first + " " + second + "\n" + third + "\n",
		"GO_MK_DEV_DIR":        "",
	}
	runBootstrapInstallAction(t, root, env)

	for _, dir := range []string{first, second, third} {
		target := filepath.Join(dir, ".make", "scripts", "go-mk-bootstrap.sh")
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("read seeded helper in %s: %v", dir, err)
		}

		if string(got) != want {
			t.Fatalf("seeded helper in %s differs from scripts/go-mk-bootstrap.sh", dir)
		}
	}
}

func TestCompositeActionsSeedBootstrapBeforeMake(t *testing.T) {
	t.Parallel()

	root := gomk.TestRepositoryRoot(t)
	for _, relative := range []string{
		filepath.Join(".github", "actions", "bootstrap", "action.yml"),
		filepath.Join(".github", "actions", "ci", "action.yml"),
		filepath.Join(".github", "actions", "quality-gate", "action.yml"),
	} {
		body := gomk.ReadFixtureFile(t, filepath.Join(root, relative))
		if strings.Contains(body, "github.action_path") {
			t.Fatalf("%s uses github.action_path instead of GITHUB_ACTION_PATH", relative)
		}

		if !strings.Contains(body, "${GITHUB_ACTION_PATH}") {
			t.Fatalf("%s missing GITHUB_ACTION_PATH reference", relative)
		}
	}

	for _, relative := range []string{
		filepath.Join(".github", "actions", "ci", "action.yml"),
		filepath.Join(".github", "actions", "quality-gate", "action.yml"),
	} {
		body := gomk.ReadFixtureFile(t, filepath.Join(root, relative))
		requireWorkflowOrder(t, body, "Install go-mk bootstrap helper", "run: make ")
	}
}

func TestBootstrapAndBinScriptsHardenCurlRetries(t *testing.T) {
	t.Parallel()

	root := gomk.TestRepositoryRoot(t)
	for _, relative := range []string{
		filepath.Join("scripts", "go-mk-bootstrap.sh"),
		filepath.Join("scripts", "go-mk-bin.sh"),
	} {
		raw := gomk.ReadFixtureFile(t, filepath.Join(root, relative))
		body := strings.Join(strings.Fields(raw), " ")
		if !strings.Contains(body, "--max-time 15 --retry 3 --retry-delay 2 --retry-max-time 30") {
			t.Fatalf("%s missing hardened latest-release retry flags", relative)
		}

		if !strings.Contains(body, "--max-time 30 --retry 3 --retry-delay 2 --retry-max-time 45") {
			t.Fatalf("%s missing hardened release download retry flags", relative)
		}
	}

	goMK := gomk.ReadFixtureFile(t, filepath.Join(root, "go.mk"))
	wantDirect := "--speed-limit 1024 --speed-time 10 --retry 3 --retry-delay 2 --retry-max-time 30"
	if !strings.Contains(goMK, wantDirect) {
		t.Fatal("go.mk direct bootstrap download missing hardened retry flags")
	}
}

func runBootstrapInstallAction(t *testing.T, root string, overrides map[string]string) {
	t.Helper()

	script := filepath.Join(root, ".github", "actions", "bootstrap", "install.sh")
	cmd := exec.CommandContext(context.Background(), "bash", script)
	env := os.Environ()
	for key, value := range overrides {
		env = append(env, key+"="+value)
	}

	cmd.Env = env
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run %s: %v\n%s", script, err, output)
	}
}
