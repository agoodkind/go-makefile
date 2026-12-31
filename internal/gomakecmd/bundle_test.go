package gomakecmd_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestBundledMakeRulesPreserveConsumerHooks(t *testing.T) {
	t.Parallel()

	root := gomk.TestRepositoryRoot(t)
	dir := filepath.Join(t.TempDir(), "consumer project")
	source := gomk.ReadFixtureFile(t, "testdata/bundle.mk")
	bootstrap := gomk.ReadFixtureFile(t, filepath.Join(root, "bootstrap.mk"))
	helper := gomk.ReadFixtureFile(t, filepath.Join(root, "scripts", "go-mk-bootstrap.sh"))
	writeConsumerFile(t, dir, "Makefile", source)
	writeConsumerFile(t, dir, "bootstrap.mk", bootstrap)
	writeConsumerFile(t, dir, "go.mod", "module example.com/demo\n\ngo 1.26\n")
	writeConsumerFile(t, dir, "input.txt", "package main\nfunc main() {}\n")
	writeConsumerFile(
		t,
		dir,
		"main_test.go",
		"package main\nimport \"testing\"\nfunc TestGenerated(t *testing.T) { main() }\n",
	)

	runConsumerGit(t, dir, afterNoticeDate, "init", "--quiet", "--initial-branch=main")
	runConsumerGit(t, dir, afterNoticeDate, "commit", "--quiet", "--allow-empty", "-m", "Initial")

	var requests atomic.Int32
	server := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			requests.Add(1)
			if req.URL.Path != "/agoodkind/go-makefile/main/scripts/go-mk-bootstrap.sh" {
				http.NotFound(w, req)

				return
			}

			_, _ = w.Write([]byte(helper))
		}),
	)
	t.Cleanup(server.Close)

	env := map[string]string{
		"GO_MK_BOOTSTRAP_BASE_URL": server.URL,
		"GO_MK_BIN":                gomk.BuiltTestEngine(t),
		"GOWORK":                   "off",
	}
	run := func(target string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "make", target)
		cmd.Dir = dir
		cmd.Env = gomk.TestTestProcessEnvironment(env)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("make %s: %v\n%s", target, err, output)
		}

		return string(output)
	}

	bare := exec.CommandContext(t.Context(), "make")
	bare.Dir = dir
	bare.Env = gomk.TestTestProcessEnvironment(env)
	output, err := bare.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "Canonical entry points:") {
		t.Fatalf("bare make must print help: %v\n%s", err, output)
	}

	if output := run("test"); !strings.Contains(output, "PASS: TestGenerated") {
		t.Fatalf("go test omitted the generated package or ignored GO_TEST_TARGETS: %s", output)
	}

	gomk.AssertFixtureFileText(t, filepath.Join(dir, "compiler.txt"), "ccache demo-cc\n")
	env["_GO_MK_PROVISIONED"] = "1"
	run("local")
	if output := run(
		"go-mk-release-assets",
	); !strings.Contains(output, "probe_linux_amd64.tar.gz") {
		t.Fatalf("release target omitted the Linux archive: %s", output)
	}

	if requests.Load() != 1 {
		t.Fatalf("expected only the initial helper download, got %d requests", requests.Load())
	}

	gomk.AssertFixtureFileText(t, filepath.Join(dir, "Makefile"), source)
	gomk.AssertFixtureFileText(t, filepath.Join(dir, "bootstrap.mk"), bootstrap)
	if err := os.Remove(filepath.Join(dir, ".gomk", "golangci.yml")); err != nil {
		t.Fatal(err)
	}

	failure, code := runMake(t, dir, env)
	if code == 0 || !strings.Contains(failure, "golangci.yml") {
		t.Fatalf("offline make should report the missing configuration: %s", failure)
	}
}

func TestDirectDownloadUsesReleaseWithoutReplacingLoader(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	root := gomk.TestRepositoryRoot(t)
	loader := gomk.ReadFixtureFile(t, filepath.Join(root, "go.mk"))
	helper := gomk.ReadFixtureFile(t, filepath.Join(root, "scripts", "go-mk-bootstrap.sh"))
	server := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/scripts/go-mk-bootstrap.sh" {
				http.NotFound(w, req)

				return
			}

			_, _ = w.Write([]byte(helper))
		}),
	)
	t.Cleanup(server.Close)

	writeConsumerFile(t, dir, "Makefile", "include .make/go.mk\n")
	writeAsset(t, dir, "go.mk", loader)
	env := map[string]string{
		"GO_MK_BASE_URL": server.URL,
		"GO_MK_BIN":      gomk.BuiltTestEngine(t),
	}

	for _, offline := range []string{"0", "1"} {
		env["_GO_MK_PROVISIONED"] = offline
		output, code := runMakeTarget(t, "make", dir, "help", env)
		if code != 0 || !strings.Contains(output, "Canonical entry points:") {
			t.Fatalf("make help with offline=%s: exit %d\n%s", offline, code, output)
		}

		gomk.AssertFixtureFileText(t, filepath.Join(dir, ".make", "go.mk"), loader)
	}
}

func TestProvisionCreatesWorldReadableMakeFiles(t *testing.T) {
	t.Parallel()

	engine := gomk.BuiltTestEngine(t)
	root := gomk.TestRepositoryRoot(t)

	assertMode := func(t *testing.T, filePath string, want os.FileMode) {
		t.Helper()
		info, err := os.Stat(filePath)
		if err != nil {
			t.Fatalf("stat %s: %v", filePath, err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Fatalf("%s mode = %04o, want %04o", filePath, got, want)
		}
	}

	t.Run(
		"provision-bundle",
		func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cmd := exec.CommandContext(t.Context(), engine, "provision-bundle")
			cmd.Dir = dir
			env := map[string]string{"GO_MK_MODULES": "go-build.mk go-release.mk"}
			cmd.Env = gomk.TestTestProcessEnvironment(env)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go-mk provision-bundle: %v\n%s", err, output)
			}

			for _, rel := range []string{".make/go.mk", ".make/golangci.yml", ".make/notices.txt"} {
				assertMode(t, filepath.Join(dir, rel), 0o644)
			}
			assertMode(t, filepath.Join(dir, ".make/scripts/go-mk-bootstrap.sh"), 0o755)

			commitPath := filepath.Join(dir, ".make/.go-mk-commit")
			if _, err := os.Stat(commitPath); err == nil {
				assertMode(t, commitPath, 0o644)
			}

			// Verify stale 0600 permissions are repaired on re-run even when content matches.
			goMkPath := filepath.Join(dir, ".make/go.mk")
			if err := os.Chmod(goMkPath, 0o600); err != nil {
				t.Fatalf("chmod %s: %v", goMkPath, err)
			}
			retry := exec.CommandContext(t.Context(), engine, "provision-bundle")
			retry.Dir = dir
			retry.Env = gomk.TestTestProcessEnvironment(env)
			if output, err := retry.CombinedOutput(); err != nil {
				t.Fatalf("go-mk provision-bundle retry: %v\n%s", err, output)
			}
			assertMode(t, goMkPath, 0o644)
		},
	)

	t.Run(
		"provision-dev-dir",
		func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cmd := exec.CommandContext(t.Context(), engine, "provision")
			cmd.Dir = dir
			env := map[string]string{
				"GO_MK_DEV_DIR": root,
				"GO_MK_MODULES": "go-build.mk go-release.mk",
			}
			cmd.Env = gomk.TestTestProcessEnvironment(env)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go-mk provision: %v\n%s", err, output)
			}

			for _, rel := range []string{".make/go.mk", ".make/golangci.yml", ".make/notices.txt"} {
				assertMode(t, filepath.Join(dir, rel), 0o644)
			}
			assertMode(t, filepath.Join(dir, ".make/scripts/go-mk-bootstrap.sh"), 0o755)
		},
	)
}

func TestRenderBundledGoMKExportsSchemaVariables(t *testing.T) {
	t.Parallel()

	rendered, err := gomk.TestRenderBundledGoMK()
	if err != nil {
		t.Fatalf("renderBundledGoMK failed: %v", err)
	}

	text := string(rendered)
	for _, required := range []string{
		"# go-mk release wrapper",
		"export GO_TEST_TARGETS ?= ./...",
		"export GO_TEST_FLAGS ?=",
		"export GO_TEST_RUN_FLAGS ?=",
		"export GO_VET_TARGETS ?= ./...",
		"export GO_VET_FLAGS ?=",
		"export GO_VET_RUN_FLAGS ?=",
		"export GOVULNCHECK_TARGETS ?= ./...",
		"export GOVULNCHECK_FLAGS ?=",
		"export GOVULNCHECK_RUN_FLAGS ?=",
		"export DEADCODE_TARGETS ?= ./...",
		"export DEADCODE_FLAGS ?=",
		"export DEADCODE_RUN_FLAGS ?=",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("rendered bundle/go.mk missing %q", required)
		}
	}
}

func writeBundledGoMKFixture(t *testing.T, consumerDir string) string {
	t.Helper()

	rendered, err := gomk.TestRenderBundledGoMK()
	if err != nil {
		t.Fatalf("renderBundledGoMK: %v", err)
	}

	dest := filepath.Join(consumerDir, ".make", "go.mk")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(dest, rendered, 0o644); err != nil {
		t.Fatal(err)
	}

	return ".make/go.mk"
}
