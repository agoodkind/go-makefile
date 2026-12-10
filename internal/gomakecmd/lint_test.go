package gomakecmd_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"

	"goodkind.io/go-makefile/internal/checkrun"

	"goodkind.io/go-makefile/internal/lint"
)

const (
	lintTestGoBinEnv              = lint.GoBinEnv
	lintTestGoPathEnv             = "GOPATH"
	lintTestGoEnvEnv              = "GOENV"
	lintTestGoWorkEnv             = "GOWORK"
	lintTestGoProxyEnv            = "GOPROXY"
	lintTestGoSumDBEnv            = "GOSUMDB"
	lintTestGoToolchainEnv        = "GOTOOLCHAIN"
	lintTestGolangciEnv           = lint.GolangciBinaryEnv
	lintTestGolangciCacheEnv      = lint.GolangciCacheEnv
	lintTestGolangciInstallEnv    = "GOLANGCI_LINT_INSTALL"
	lintTestGofumptInstallEnv     = "GOFUMPT_INSTALL"
	lintTestGoimportsInstallEnv   = "GOIMPORTS_INSTALL"
	lintTestGocycloInstallEnv     = lint.GocycloInstallEnv
	lintTestDeadcodeInstallEnv    = lint.DeadcodeInstallEnv
	lintTestGovulncheckInstallEnv = checkrun.GovulncheckInstallEnv
	lintTestStaticcheckInstallEnv = lint.StaticcheckInstallEnv
	lintTestStaticcheckBinEnv     = lint.StaticcheckBinaryEnv
	lintTestStaticcheckRepoEnv    = lint.StaticcheckBuildRepoEnv
	lintTestLogEnv                = "GO_MK_LOG"
	lintTestRootEnv               = lint.ConsumerRootEnv
	lintTestPathEnv               = "PATH"
	lintTestDisabled              = "off"
	lintTestLocalToolchain        = "local"
	lintTestGolangciBinary        = "golangci-lint"
	lintTestGofumptBinary         = "gofumpt"
	lintTestGoimportsBinary       = "goimports"
	lintTestGocycloBinary         = "gocyclo"
	lintTestDeadcodeBinary        = "deadcode"
	lintTestStaticcheckBinary     = "staticcheck-extra"
	lintTestGovulncheckBinary     = "govulncheck"
	lintTestBuildCheckCommand     = "build-check"
	lintTestGoBinDir              = "bin"
	lintTestGoDir                 = "go"
	lintTestGoModFilename         = "go.mod"
	lintTestMainFilename          = "main.go"
	lintTestUserBinDir            = "user-bin"
	lintTestFixtureFile           = "internal/lint/testdata/lint_tool/main.go"
	lintTestFirstConsumer         = "first"
	lintTestSecondConsumer        = "second"
	lintTestCallsDir              = "calls"
	lintTestToolsDir              = "tools"
	lintTestToolSpecPrefix        = "./tools/"
	lintTestConsumerModule        = "module example.com/%s\n\ngo 1.26\n"
	lintTestUserBinaryContents    = "user-owned tool"
)

func TestLintToolsUsesConfiguredExecutable(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	// An installed linter must not require Go or a network connection.
	t.Setenv(lintTestPathEnv, "")
	t.Setenv(lintTestGolangciEnv, binary)
	if err := gomk.TestRunLintTools(); err != nil {
		t.Fatal(err)
	}

	t.Setenv(lintTestGolangciEnv, filepath.Join(t.TempDir(), "missing-linter"))
	if err := gomk.TestRunLintTools(); err == nil || !strings.Contains(
		err.Error(),
		"is not executable",
	) {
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
		filepath.Join(root, "cmd", lintTestMainFilename),
		[]byte("package main\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	t.Setenv(lintTestRootEnv, root)

	rawPath := filepath.Join(root, "raw.out")
	rawLines := "cmd/main.go:6:11: real local finding (errcheck)\n" +
		"../../phantom/api/x.go:7:9: stale cache finding (godoclint)\n"
	if err := os.WriteFile(rawPath, []byte(rawLines), 0o644); err != nil {
		t.Fatal(err)
	}

	kept, dropped, err := gomk.TestExtractFindings(rawPath, gomk.TestGoFindingPattern.String(), "")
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

// TestLintEnvGolangciCacheDefault proves Component B: lintEnv defaults
// GOLANGCI_LINT_CACHE to a per-worktree path under .make so a worktree never
// shares golangci's content-addressed cache with a sibling.
func TestLintEnvGolangciCacheDefault(t *testing.T) {
	t.Setenv(lintTestGolangciCacheEnv, "")
	got, ok := gomk.FixtureEnvironmentValue(gomk.TestLintEnvironment(), lintTestGolangciCacheEnv)
	if !ok {
		t.Fatal("gomk.TestLintEnvironment did not set GOLANGCI_LINT_CACHE")
	}

	// golangci-lint requires an absolute cache path, so the default must be
	// absolute, not the relative ".make/golangci-cache".
	if !filepath.IsAbs(got) {
		t.Errorf("GOLANGCI_LINT_CACHE = %q, want an absolute path", got)
	}

	want, err := filepath.Abs(
		filepath.Join(gomk.TestMakeDirectory, gomk.TestGolangciCacheDirectory),
	)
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
	t.Setenv(lintTestGolangciCacheEnv, "/custom/golangci-cache")
	got, ok := gomk.FixtureEnvironmentValue(gomk.TestLintEnvironment(), lintTestGolangciCacheEnv)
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
				got := gomk.TestToolFailedWithoutFindings(
					testCase.status,
					testCase.count,
					testCase.dropped,
				)
				if got != testCase.want {
					t.Errorf(
						"gomk.TestToolFailedWithoutFindings(%d, %d, %d) = %v, want %v",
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
	got := gomk.TestOutOfTreeNotice(37)
	want := "ignored 37 finding(s) with out-of-tree paths (stale lint cache; run golangci-lint cache clean to clear)"
	if got != want {
		t.Errorf("gomk.TestOutOfTreeNotice(37) = %q, want %q", got, want)
	}
}

func TestManagedLintToolsUseConsumerBinaries(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	userBin := filepath.Join(root, lintTestUserBinDir)
	goPath := filepath.Join(root, lintTestGoDir)
	tools := map[string]string{
		lintTestGolangciBinary:    lintTestGolangciInstallEnv,
		lintTestGofumptBinary:     lintTestGofumptInstallEnv,
		lintTestGoimportsBinary:   lintTestGoimportsInstallEnv,
		lintTestGocycloBinary:     lintTestGocycloInstallEnv,
		lintTestDeadcodeBinary:    lintTestDeadcodeInstallEnv,
		lintTestStaticcheckBinary: lintTestStaticcheckInstallEnv,
		lintTestGovulncheckBinary: lintTestGovulncheckInstallEnv,
	}

	for tool := range tools {
		gomk.WriteFixtureFile(t, filepath.Join(userBin, tool), lintTestUserBinaryContents)
		gomk.WriteFixtureFile(
			t,
			filepath.Join(goPath, lintTestGoBinDir, tool),
			lintTestUserBinaryContents,
		)
	}

	source, err := os.ReadFile(
		filepath.Join(gomk.TestRepoRootForTest(t), filepath.FromSlash(lintTestFixtureFile)),
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{lintTestFirstConsumer, lintTestSecondConsumer} {
		t.Run(
			name,
			func(t *testing.T) {
				consumer := filepath.Join(root, name)
				calls := filepath.Join(consumer, lintTestCallsDir)
				if err := os.MkdirAll(calls, 0o700); err != nil {
					t.Fatal(err)
				}

				gomk.WriteFixtureFile(
					t,
					filepath.Join(consumer, lintTestGoModFilename),
					fmt.Sprintf(lintTestConsumerModule, name),
				)

				for tool := range tools {
					path := filepath.Join(consumer, lintTestToolsDir, tool, lintTestMainFilename)
					gomk.WriteFixtureFile(t, path, string(source))
				}

				env := map[string]string{
					lintTestGoBinEnv:                 userBin,
					lintTestGoPathEnv:                goPath,
					lintTestGoEnvEnv:                 lintTestDisabled,
					lintTestGoWorkEnv:                lintTestDisabled,
					lintTestGoProxyEnv:               lintTestDisabled,
					lintTestGoSumDBEnv:               lintTestDisabled,
					lintTestGoToolchainEnv:           lintTestLocalToolchain,
					lintTestGolangciEnv:              lintTestGolangciBinary,
					lintTestStaticcheckBinEnv:        "",
					lintTestStaticcheckRepoEnv:       "",
					gomk.TestStaticcheckFlagsEnv:     "",
					gomk.TestStaticcheckTestFlagsEnv: "",
					lintTestLogEnv:                   "",
				}

				for tool, name := range tools {
					env[name] = lintTestToolSpecPrefix + tool
				}

				for _, command := range []string{
					lintTestBuildCheckCommand,
					lintTestGovulncheckBinary,
				} {
					process := exec.CommandContext(t.Context(), gomk.BuiltTestEngine(t), command)
					process.Dir = consumer
					process.Env = gomk.TestTestProcessEnvironment(env)
					output, err := process.CombinedOutput()

					for tool := range tools {
						for _, bin := range []string{
							userBin,
							filepath.Join(goPath, lintTestGoBinDir),
						} {
							data, readErr := os.ReadFile(filepath.Join(bin, tool))
							if readErr != nil || string(data) != lintTestUserBinaryContents {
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
					lintTestGolangciBinary,
					lintTestGocycloBinary,
					lintTestDeadcodeBinary,
					lintTestStaticcheckBinary,
					lintTestGovulncheckBinary,
				} {
					data, err := os.ReadFile(filepath.Join(calls, tool))
					if err != nil {
						t.Fatalf("go-mk did not run %s: %v", tool, err)
					}

					wantRoot := filepath.Join(
						consumer,
						gomk.TestMakeDirectory,
					) + string(filepath.Separator)
					if !strings.HasPrefix(string(data), wantRoot) {
						t.Errorf("%s ran %q, want an executable under %q", tool, data, wantRoot)
					}
				}
			},
		)
	}
}
