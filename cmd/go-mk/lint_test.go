package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLintToolsUsesConfiguredExecutable(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	// An installed linter must not require Go or a network connection.
	t.Setenv("PATH", "")
	t.Setenv("GOLANGCI_LINT", binary)
	if err := runLintTools(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GOLANGCI_LINT", filepath.Join(t.TempDir(), "missing-linter"))
	if err := runLintTools(); err == nil || !strings.Contains(err.Error(), "is not executable") {
		t.Fatalf("missing linter error = %v", err)
	}
}

// TestExtractFindingsDropsOutOfTree proves the cache-poisoning backstop: a
// finding whose file does not exist under the worktree root (the laundered
// sibling-worktree path) is dropped and counted, while a real local finding is
// kept and normalized.
func TestExtractFindingsDropsOutOfTree(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "cmd"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		filepath.Join(root, "cmd", "main.go"),
		[]byte("package main\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	t.Setenv("_GO_MK_ROOT", root)

	rawPath := filepath.Join(root, "raw.out")
	rawLines := "cmd/main.go:6:11: real local finding (errcheck)\n" +
		"../../phantom/api/x.go:7:9: stale cache finding (godoclint)\n"
	if err := os.WriteFile(rawPath, []byte(rawLines), 0o644); err != nil {
		t.Fatal(err)
	}

	kept, dropped, err := extractFindings(rawPath, goFindingPattern.String(), "")
	if err != nil {
		t.Fatal(err)
	}

	if dropped != 1 {
		t.Errorf("dropped = %d, want 1", dropped)
	}

	if !slices.Contains(kept, "cmd/main.go:6:11: real local finding (errcheck)") {
		t.Errorf("local finding missing from kept: %v", kept)
	}

	for _, line := range kept {
		if strings.Contains(line, "phantom") {
			t.Errorf("out-of-tree finding survived: %q", line)
		}
	}
}

// envValue returns the value of key in a KEY=VALUE environment slice.
func envValue(env []string, key string) (string, bool) {
	prefix := key + "="

	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return entry[len(prefix):], true
		}
	}

	return "", false
}

// TestLintEnvGolangciCacheDefault proves Component B: lintEnv defaults
// GOLANGCI_LINT_CACHE to a per-worktree path under .make so a worktree never
// shares golangci's content-addressed cache with a sibling.
func TestLintEnvGolangciCacheDefault(t *testing.T) {
	t.Setenv("GOLANGCI_LINT_CACHE", "")
	got, ok := envValue(lintEnv(), "GOLANGCI_LINT_CACHE")
	if !ok {
		t.Fatal("lintEnv did not set GOLANGCI_LINT_CACHE")
	}

	// golangci-lint requires an absolute cache path, so the default must be
	// absolute, not the relative ".make/golangci-cache".
	if !filepath.IsAbs(got) {
		t.Errorf("GOLANGCI_LINT_CACHE = %q, want an absolute path", got)
	}

	want, err := filepath.Abs(filepath.Join(makeDir, "golangci-cache"))
	if err != nil {
		t.Fatal(err)
	}

	if got != want {
		t.Errorf("GOLANGCI_LINT_CACHE = %q, want %q", got, want)
	}
}

// TestLintEnvGolangciCacheRespectsOverride proves an explicit
// GOLANGCI_LINT_CACHE is never overridden.
func TestLintEnvGolangciCacheRespectsOverride(t *testing.T) {
	t.Setenv("GOLANGCI_LINT_CACHE", "/custom/golangci-cache")
	got, ok := envValue(lintEnv(), "GOLANGCI_LINT_CACHE")
	if !ok || got != "/custom/golangci-cache" {
		t.Errorf("GOLANGCI_LINT_CACHE = %q (ok=%v), want %q", got, ok, "/custom/golangci-cache")
	}
}

// TestToolFailedWithoutFindings proves that a non-zero golangci exit with no
// surfaced findings is a real tool failure only when nothing was dropped as
// out-of-tree; when out-of-tree findings were dropped, the non-zero exit is
// explained by them and the gate must not report a tool failure.
func TestToolFailedWithoutFindings(t *testing.T) {
	testCases := []struct {
		name    string
		status  int
		count   int
		dropped int
		want    bool
	}{
		{name: "genuine failure", status: 1, count: 0, dropped: 0, want: true},
		{name: "explained by drops", status: 1, count: 0, dropped: 2, want: false},
		{name: "clean run", status: 0, count: 0, dropped: 0, want: false},
		{name: "has findings", status: 1, count: 3, dropped: 0, want: false},
	}
	for _, testCase := range testCases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				got := toolFailedWithoutFindings(testCase.status, testCase.count, testCase.dropped)
				if got != testCase.want {
					t.Errorf(
						"toolFailedWithoutFindings(%d, %d, %d) = %v, want %v",
						testCase.status,
						testCase.count,
						testCase.dropped,
						got,
						testCase.want,
					)
				}
			},
		)
	}
}

// TestOutOfTreeNotice pins the user-facing line the golangci gate prints when it
// drops out-of-tree findings.
func TestOutOfTreeNotice(t *testing.T) {
	got := outOfTreeNotice(37)
	want := "ignored 37 finding(s) with out-of-tree paths (stale lint cache; run golangci-lint cache clean to clear)"
	if got != want {
		t.Errorf("outOfTreeNotice(37) = %q, want %q", got, want)
	}
}

func TestManagedLintToolsUseConsumerBinaries(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	userBin := filepath.Join(root, "user-bin")
	goPath := filepath.Join(root, "go")
	tools := map[string]string{
		"golangci-lint":     "GOLANGCI_LINT_INSTALL",
		"gofumpt":           "GOFUMPT_INSTALL",
		"goimports":         "GOIMPORTS_INSTALL",
		"gocyclo":           "GOCYCLO_INSTALL",
		"deadcode":          "DEADCODE_INSTALL",
		"staticcheck-extra": "STATICCHECK_EXTRA_INSTALL",
		"govulncheck":       "GOVULNCHECK_INSTALL",
	}
	const sentinel = "user-owned tool"

	for tool := range tools {
		writeFile(t, filepath.Join(userBin, tool), sentinel)
		writeFile(t, filepath.Join(goPath, "bin", tool), sentinel)
	}

	source, err := os.ReadFile(
		filepath.Join(repoRootForTest(t), "internal", "lint", "testdata", "lint_tool", "main.go"),
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"first", "second"} {
		t.Run(
			name,
			func(t *testing.T) {
				consumer := filepath.Join(root, name)
				calls := filepath.Join(consumer, "calls")
				if err := os.MkdirAll(calls, 0o700); err != nil {
					t.Fatal(err)
				}

				writeFile(
					t,
					filepath.Join(consumer, "go.mod"),
					"module example.com/"+name+"\n\ngo 1.26\n",
				)

				for tool := range tools {
					writeFile(t, filepath.Join(consumer, "tools", tool, "main.go"), string(source))
				}

				env := map[string]string{
					"GOBIN":                        userBin,
					"GOPATH":                       goPath,
					"GOENV":                        "off",
					"GOWORK":                       "off",
					"GOPROXY":                      "off",
					"GOSUMDB":                      "off",
					"GOTOOLCHAIN":                  "local",
					"GOLANGCI_LINT":                "golangci-lint",
					"STATICCHECK_EXTRA_BIN":        "",
					"STATICCHECK_EXTRA_BUILD_REPO": "",
					"STATICCHECK_EXTRA_FLAGS":      "",
					"STATICCHECK_EXTRA_TEST_FLAGS": "",
					"GO_MK_LOG":                    "",
				}

				for tool, name := range tools {
					env[name] = "./tools/" + tool
				}

				for _, command := range []string{"build-check", "govulncheck"} {
					process := exec.CommandContext(t.Context(), builtTestEngine(t), command)
					process.Dir = consumer
					process.Env = testProcessEnvironment(env)
					output, err := process.CombinedOutput()

					for tool := range tools {
						for _, bin := range []string{userBin, filepath.Join(goPath, "bin")} {
							data, readErr := os.ReadFile(filepath.Join(bin, tool))
							if readErr != nil || string(data) != sentinel {
								t.Errorf(
									"%s modified the user's %s in %s (read error %v)",
									command,
									tool,
									bin,
									readErr,
								)
							}
						}
					}

					if err != nil {
						t.Fatalf("go-mk %s: %v\n%s", command, err, output)
					}
				}

				for _, tool := range []string{
					"golangci-lint",
					"gocyclo",
					"deadcode",
					"staticcheck-extra",
					"govulncheck",
				} {
					data, err := os.ReadFile(filepath.Join(calls, tool))
					if err != nil {
						t.Fatalf("go-mk did not run %s: %v", tool, err)
					}

					wantRoot := filepath.Join(consumer, ".make") + string(filepath.Separator)
					if !strings.HasPrefix(string(data), wantRoot) {
						t.Errorf("%s ran %q, want an executable under %q", tool, data, wantRoot)
					}
				}
			},
		)
	}
}
