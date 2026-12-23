package gomakecmd_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestCacheManifestSkipsTrackedGeneratedOutputs(t *testing.T) {
	repoDir := cacheManifestTestRepo(t)
	gomk.MakeFixtureDirectory(t, filepath.Join(repoDir, "gen"))
	gomk.WriteScaffoldFixtureFile(t, filepath.Join(repoDir, "gen", "checked.txt"), "tracked\n")
	gomk.WriteScaffoldFixtureFile(t, filepath.Join(repoDir, "Makefile"), "all:\n\t@true\n")
	cacheManifestGit(t, repoDir, "add", "gen/checked.txt", "Makefile")
	t.Chdir(repoDir)

	result := runCacheManifestForTest(
		t,
		map[string]string{
			"GO_MK_GENERATE":         "generate",
			"GO_MK_GENERATE_INPUTS":  ".",
			"GO_MK_GENERATE_OUTPUTS": "gen/checked.txt cache/out",
		},
	)

	if result.status != 0 {
		t.Fatalf("status = %d, want 0", result.status)
	}

	if result.outputs["generated_cache_enabled"] != "true" {
		t.Fatalf(
			"generated_cache_enabled = %q, want true",
			result.outputs["generated_cache_enabled"],
		)
	}

	wantCachePath, wantCachePathErr := filepath.Abs("cache/out")
	if wantCachePathErr != nil {
		t.Fatalf("resolve want cache path: %v", wantCachePathErr)
	}

	if result.outputs["generated_cache_paths"] != filepath.ToSlash(wantCachePath) {
		t.Fatalf(
			"generated_cache_paths = %q, want %q",
			result.outputs["generated_cache_paths"],
			filepath.ToSlash(wantCachePath),
		)
	}

	if result.outputs["generated_cache_warnings"] != "tracked output skipped: gen/checked.txt" {
		t.Fatalf(
			"generated_cache_warnings = %q, want tracked output warning",
			result.outputs["generated_cache_warnings"],
		)
	}

	if !strings.Contains(
		result.stderr,
		"go-mk-cache-manifest: skip tracked generated output: gen/checked.txt\n",
	) {
		t.Fatalf("stderr missing tracked-output diagnostic:\n%s", result.stderr)
	}

	if !strings.Contains(result.stderr, "tracked output skipped: gen/checked.txt\n") {
		t.Fatalf("stderr missing final warning stream:\n%s", result.stderr)
	}
}

func TestCacheManifestEnabledTruthTable(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		enabled string
	}{
		{
			name: "disabled without generate target",
			env: map[string]string{
				"GO_MK_GENERATE_INPUTS":  "schema",
				"GO_MK_GENERATE_OUTPUTS": "cache/out",
			},
			enabled: "false",
		},
		{
			name: "disabled without inputs",
			env: map[string]string{
				"GO_MK_GENERATE":         "generate",
				"GO_MK_GENERATE_OUTPUTS": "cache/out",
			},
			enabled: "false",
		},
		{
			name: "disabled without outputs",
			env: map[string]string{
				"GO_MK_GENERATE":        "generate",
				"GO_MK_GENERATE_INPUTS": "schema",
			},
			enabled: "false",
		},
		{
			name: "enabled with generate inputs and untracked outputs",
			env: map[string]string{
				"GO_MK_GENERATE":         "generate",
				"GO_MK_GENERATE_INPUTS":  "schema",
				"GO_MK_GENERATE_OUTPUTS": "cache/out",
			},
			enabled: "true",
		},
	}
	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				repoDir := cacheManifestTestRepo(t)
				t.Chdir(repoDir)

				result := runCacheManifestForTest(t, testCase.env)

				if result.outputs["generated_cache_enabled"] != testCase.enabled {
					t.Fatalf(
						"generated_cache_enabled = %q, want %q",
						result.outputs["generated_cache_enabled"],
						testCase.enabled,
					)
				}
			},
		)
	}
}

func TestCacheManifestRequiresSubmodules(t *testing.T) {
	repoDir := cacheManifestTestRepo(t)
	gomk.WriteScaffoldFixtureFile(
		t,
		filepath.Join(repoDir, ".gitmodules"),
		"[submodule \"vendor/lib\"]\n\tpath = vendor/lib\n\turl = https://example.invalid/lib.git\n",
	)
	cacheManifestGit(t, repoDir, "add", ".gitmodules")
	t.Chdir(repoDir)

	result := runCacheManifestForTest(
		t,
		map[string]string{
			"GO_MK_GENERATE":         "generate",
			"GO_MK_GENERATE_INPUTS":  "schema",
			"GO_MK_GENERATE_OUTPUTS": "cache/out",
		},
	)

	if result.outputs["generated_cache_requires_submodules"] != "true" {
		t.Fatalf(
			"generated_cache_requires_submodules = %q, want true",
			result.outputs["generated_cache_requires_submodules"],
		)
	}
}

func TestCacheManifestWritesGitHubOutputHeredocs(t *testing.T) {
	repoDir := cacheManifestTestRepo(t)
	t.Chdir(repoDir)

	result := runCacheManifestForTest(
		t,
		map[string]string{
			"GO_MK_GENERATE":         "generate",
			"GO_MK_GENERATE_INPUTS":  "schema",
			"GO_MK_GENERATE_OUTPUTS": "cache/out",
		},
	)

	expectedNames := []string{
		"generated_cache_enabled",
		"generated_cache_requires_submodules",
		"generated_cache_paths",
		"generated_cache_key",
		"generated_cache_warnings",
		"cgo_cache_enabled",
		"cgo_cache_paths",
		"cgo_cache_key",
		"lint_cache_paths",
	}
	actualNames := githubOutputNames(t, result.githubOutput)
	if strings.Join(actualNames, ",") != strings.Join(expectedNames, ",") {
		t.Fatalf(
			"output names = %v, want %v\nGITHUB_OUTPUT:\n%s",
			actualNames,
			expectedNames,
			result.githubOutput,
		)
	}

	for _, name := range expectedNames {
		header := name + "<<__GO_MK_CACHE_OUTPUT__\n"
		if !strings.Contains(result.githubOutput, header) {
			t.Fatalf("GITHUB_OUTPUT missing heredoc header %q:\n%s", header, result.githubOutput)
		}
	}

	wantCachePath, wantCachePathErr := filepath.Abs("cache/out")
	if wantCachePathErr != nil {
		t.Fatalf("resolve want cache path: %v", wantCachePathErr)
	}

	expectedStdout := "go-mk-cache-manifest: generated_cache_enabled=true\n" +
		"go-mk-cache-manifest: generated_cache_requires_submodules=false\n" +
		"go-mk-cache-manifest: generated output paths:\n" +
		filepath.ToSlash(wantCachePath) + "\n"
	if result.stdout != expectedStdout {
		t.Fatalf("stdout mismatch\nwant:\n%s\ngot:\n%s", expectedStdout, result.stdout)
	}
}

// TestCacheManifestLintCachePathMatchesLintEnv proves the manifest reports the
// directory golangci-lint actually writes to. Continuous integration caches the
// reported path, so if the two ever disagree the cache silently stores nothing
// and every run reanalyzes the whole module.
func TestCacheManifestLintCachePathMatchesLintEnv(t *testing.T) {
	repoDir := cacheManifestTestRepo(t)
	t.Chdir(repoDir)
	t.Setenv("GOLANGCI_LINT_CACHE", "")

	lintCacheDir, ok := gomk.FixtureEnvironmentValue(
		gomk.TestLintEnvironment(),
		"GOLANGCI_LINT_CACHE",
	)
	if !ok {
		t.Fatal("gomk.TestLintEnvironment did not set GOLANGCI_LINT_CACHE")
	}

	// Only an existing directory can match a glob, and a real lint run creates
	// this one before golangci-lint writes its first result.
	gomk.MakeFixtureDirectory(t, lintCacheDir)

	result := runCacheManifestForTest(t, map[string]string{})

	reported := result.outputs["lint_cache_paths"]
	if reported == "" {
		t.Fatal("lint_cache_paths is empty")
	}

	// The value must be usable by a reader that is not standing in the working
	// directory the manifest ran from, so it is absolute.
	for _, pattern := range strings.Split(reported, "\n") {
		if !filepath.IsAbs(pattern) {
			t.Fatalf("lint_cache_paths carries %q, want every pattern absolute", pattern)
		}
	}

	if !lintCachePatternMatches(t, reported, lintCacheDir) {
		t.Fatalf("lint_cache_paths %q does not reach the lint cache %q", reported, lintCacheDir)
	}
}

// TestCacheManifestLintCachePathCoversPlatformMatrix proves the reported pattern
// also matches the per-target cache directories a platform-matrix pass creates,
// so a matrix run caches every target's analysis rather than none of it.
func TestCacheManifestLintCachePathCoversPlatformMatrix(t *testing.T) {
	repoDir := cacheManifestTestRepo(t)
	t.Chdir(repoDir)
	t.Setenv("GOLANGCI_LINT_CACHE", "")

	targetCacheDir := filepath.Join(
		repoDir,
		gomk.TestMakeDirectory,
		gomk.TestGolangciCacheDirName+"-linux-amd64",
	)
	gomk.MakeFixtureDirectory(t, targetCacheDir)
	// A target that lints a nested module writes the cache under that module's
	// own directory, which the reported pattern must reach as well.
	nestedCacheDir := filepath.Join(
		repoDir,
		"tools",
		gomk.TestMakeDirectory,
		gomk.TestGolangciCacheDirName,
	)
	gomk.MakeFixtureDirectory(t, nestedCacheDir)

	result := runCacheManifestForTest(t, map[string]string{})

	for _, want := range []string{targetCacheDir, nestedCacheDir} {
		if !lintCachePatternMatches(t, result.outputs["lint_cache_paths"], want) {
			t.Errorf(
				"lint_cache_paths %q does not reach %q",
				result.outputs["lint_cache_paths"],
				want,
			)
		}
	}
}

// TestCacheManifestLintCachePathHonorsPinnedCache proves a caller that pins
// GOLANGCI_LINT_CACHE gets that path reported, because gomk.TestLintEnvironment leaves such a
// value alone and the cache then lives wherever the caller pointed it.
func TestCacheManifestLintCachePathHonorsPinnedCache(t *testing.T) {
	repoDir := cacheManifestTestRepo(t)
	t.Chdir(repoDir)

	result := runCacheManifestForTest(
		t,
		map[string]string{
			"GOLANGCI_LINT_CACHE": "/custom/golangci-cache",
		},
	)

	// A pinned path is reported unchanged. Rewriting it, for example by joining
	// it onto a working directory, would send the cache reader somewhere
	// golangci-lint never writes.
	if got := result.outputs["lint_cache_paths"]; got != "/custom/golangci-cache" {
		t.Fatalf("lint_cache_paths = %q, want %q", got, "/custom/golangci-cache")
	}
}

// lintCachePatternMatches reports whether the reported cache pattern expands to
// the given directory, resolving both sides so a relative match and an absolute
// target still compare equal.
func lintCachePatternMatches(t *testing.T, reported string, want string) bool {
	t.Helper()
	wantAbsolute, absErr := filepath.Abs(want)
	if absErr != nil {
		t.Fatalf("resolve %q: %v", want, absErr)
	}

	for _, pattern := range strings.Split(reported, "\n") {
		if pattern == "" {
			continue
		}

		// filepath.Glob treats ** as a single segment, while the cache action's
		// matcher lets it span zero or more, so expand the recursive pattern into
		// the depths this test actually creates and try each.
		candidates := []string{pattern}
		if strings.Contains(pattern, "**") {
			candidates = []string{
				strings.ReplaceAll(pattern, "**"+string(filepath.Separator), ""),
				strings.ReplaceAll(pattern, "**", "*"),
			}
		}

		for _, candidate := range candidates {
			matches, globErr := filepath.Glob(candidate)
			if globErr != nil {
				t.Fatalf("glob %q: %v", candidate, globErr)
			}

			for _, match := range matches {
				matchAbsolute, matchErr := filepath.Abs(match)
				if matchErr != nil {
					t.Fatalf("resolve %q: %v", match, matchErr)
				}

				if matchAbsolute == wantAbsolute {
					return true
				}
			}
		}
	}

	return false
}

func TestCacheManifestCgoKeyStableAndChangesWithInputFile(t *testing.T) {
	repoDir := cacheManifestTestRepo(t)
	gomk.WriteScaffoldFixtureFile(t, filepath.Join(repoDir, "Makefile"), "all:\n\t@true\n")
	gomk.MakeFixtureDirectory(t, filepath.Join(repoDir, "scripts"))
	inputPath := filepath.Join(repoDir, "scripts", "build-pcre2.sh")
	gomk.WriteScaffoldFixtureFile(t, inputPath, "printf 'pcre2 10.45\\n'\n")
	fakeCompiler := writeFakeCacheManifestCompiler(t, repoDir)
	cacheManifestGit(t, repoDir, "add", "Makefile")
	t.Chdir(repoDir)

	env := map[string]string{
		"GO_MK_CGO_DEPS":           "pcre2",
		"GO_MK_CGO_CACHE_VERSIONS": "pcre2=10.45",
		"GO_MK_CGO_CACHE_INPUTS":   "scripts/build-pcre2.sh",
		"GO_MK_CGO_TOOLCHAIN_ID":   "ghcr.io/goreleaser/goreleaser-cross:v1.26.3",
		"GO_MK_TARGET_GOOS":        "darwin",
		"GO_MK_TARGET_GOARCH":      "arm64",
		"GO_MK_CC":                 fakeCompiler,
	}
	first := runCacheManifestForTest(t, env)
	second := runCacheManifestForTest(t, env)

	if first.outputs["cgo_cache_enabled"] != "true" {
		t.Fatalf("cgo_cache_enabled = %q, want true", first.outputs["cgo_cache_enabled"])
	}

	wantCgoCachePath, wantCgoCachePathErr := filepath.Abs(
		filepath.Join(".make", "cgo", "darwin-arm64"),
	)
	if wantCgoCachePathErr != nil {
		t.Fatalf("resolve want cgo cache path: %v", wantCgoCachePathErr)
	}

	if first.outputs["cgo_cache_paths"] != filepath.ToSlash(wantCgoCachePath) {
		t.Fatalf(
			"cgo_cache_paths = %q, want %q",
			first.outputs["cgo_cache_paths"],
			filepath.ToSlash(wantCgoCachePath),
		)
	}

	if first.outputs["cgo_cache_key"] == "" {
		t.Fatal("cgo_cache_key is empty")
	}

	if first.outputs["cgo_cache_key"] != second.outputs["cgo_cache_key"] {
		t.Fatalf(
			"cgo key changed across stable runs\nfirst: %s\nsecond: %s",
			first.outputs["cgo_cache_key"],
			second.outputs["cgo_cache_key"],
		)
	}

	gomk.WriteScaffoldFixtureFile(t, inputPath, "printf 'pcre2 10.46\\n'\n")
	after := runCacheManifestForTest(t, env)
	if first.outputs["cgo_cache_key"] == after.outputs["cgo_cache_key"] {
		t.Fatalf(
			"cgo key did not change after cache input changed: %s",
			first.outputs["cgo_cache_key"],
		)
	}
}

func TestCgoCacheCompilerProbeRunsTwoWordCommand(t *testing.T) {
	repoDir := t.TempDir()
	fakeCompiler := writeFakeCacheManifestCompiler(t, repoDir)
	writeFakeCcache(t, repoDir)
	t.Setenv("PATH", repoDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	command := "ccache " + strconv.Quote(fakeCompiler)
	available, dumpMachine, versionLine := gomk.CgoCacheCompilerForTest(command)

	if !available {
		t.Fatal("compiler probe did not resolve the ccache-wrapped compiler")
	}

	if dumpMachine != "arm64-apple-darwin" {
		t.Fatalf("dumpMachine = %q, want arm64-apple-darwin", dumpMachine)
	}

	if versionLine != "fake cc 1.0" {
		t.Fatalf("versionLine = %q, want fake cc 1.0", versionLine)
	}
}

func TestCacheManifestKeyStable(t *testing.T) {
	repoDir := cacheManifestTestRepo(t)
	gomk.WriteScaffoldFixtureFile(t, filepath.Join(repoDir, "Makefile"), "all:\n\t@true\n")
	cacheManifestGit(t, repoDir, "add", "Makefile")
	t.Chdir(repoDir)

	env := map[string]string{
		"GO_MK_GENERATE":         "generate",
		"GO_MK_GENERATE_INPUTS":  ".",
		"GO_MK_GENERATE_OUTPUTS": "cache/out",
	}
	first := runCacheManifestForTest(t, env)
	second := runCacheManifestForTest(t, env)

	if first.outputs["generated_cache_key"] == "" {
		t.Fatal("generated_cache_key is empty")
	}

	if first.outputs["generated_cache_key"] != second.outputs["generated_cache_key"] {
		t.Fatalf(
			"cache key changed across stable runs\nfirst: %s\nsecond: %s",
			first.outputs["generated_cache_key"],
			second.outputs["generated_cache_key"],
		)
	}
}

func TestCacheManifestKeyChangesWhenTrackedInputChanges(t *testing.T) {
	repoDir := cacheManifestTestRepo(t)
	makefilePath := filepath.Join(repoDir, "Makefile")
	gomk.WriteScaffoldFixtureFile(t, makefilePath, "all:\n\t@true\n")
	cacheManifestGit(t, repoDir, "add", "Makefile")
	t.Chdir(repoDir)

	env := map[string]string{
		"GO_MK_GENERATE":         "generate",
		"GO_MK_GENERATE_INPUTS":  ".",
		"GO_MK_GENERATE_OUTPUTS": "cache/out",
	}
	before := runCacheManifestForTest(t, env)
	gomk.WriteScaffoldFixtureFile(t, makefilePath, "all:\n\t@printf changed\\n\n")
	after := runCacheManifestForTest(t, env)

	if before.outputs["generated_cache_key"] == after.outputs["generated_cache_key"] {
		t.Fatalf(
			"cache key did not change after tracked input changed: %s",
			before.outputs["generated_cache_key"],
		)
	}
}

func TestRunningExecutableHashUsesStableLabel(t *testing.T) {
	label, digest, err := gomk.RunningExecutableHashForTest()
	if err != nil {
		t.Fatalf("runningExecutableHash() error: %v", err)
	}

	if label != gomk.TestExecutableManifestLabel {
		t.Fatalf(
			"executable hash path = %q, want stable label %q",
			label,
			gomk.TestExecutableManifestLabel,
		)
	}

	executablePath, pathErr := os.Executable()
	if pathErr != nil {
		t.Fatalf("os.Executable() error: %v", pathErr)
	}

	executableBytes, readErr := os.ReadFile(executablePath)
	if readErr != nil {
		t.Fatalf("read %s: %v", executablePath, readErr)
	}

	wantDigest := sha256.Sum256(executableBytes)
	if digest != hex.EncodeToString(wantDigest[:]) {
		t.Fatalf("executable hash digest = %q, want the sha256 of the executable bytes", digest)
	}
}

func TestCacheManifestOutputDelimiterKeepsStableWhenNoCollision(t *testing.T) {
	values := map[string]string{
		"generated_cache_key":      "deadbeef",
		"generated_cache_warnings": "tracked output skipped: gen/out",
	}
	delimiter, err := gomk.TestCacheManifestOutputDelimiterFor(values)
	if err != nil {
		t.Fatalf("gomk.TestCacheManifestOutputDelimiterFor() error: %v", err)
	}

	if delimiter != gomk.TestCacheManifestOutputDelimiter {
		t.Fatalf(
			"delimiter = %q, want stable %q with no collision",
			delimiter,
			gomk.TestCacheManifestOutputDelimiter,
		)
	}
}

func TestCacheManifestOutputDelimiterExtendsOnCollision(t *testing.T) {
	values := map[string]string{
		"generated_cache_warnings": "safe line\n" + gomk.TestCacheManifestOutputDelimiter + "\nmore",
	}
	delimiter, err := gomk.TestCacheManifestOutputDelimiterFor(values)
	if err != nil {
		t.Fatalf("gomk.TestCacheManifestOutputDelimiterFor() error: %v", err)
	}

	if delimiter == gomk.TestCacheManifestOutputDelimiter {
		t.Fatal("delimiter did not extend past a value containing the stable delimiter line")
	}

	if !strings.HasPrefix(delimiter, gomk.TestCacheManifestOutputDelimiter+"-") {
		t.Fatalf(
			"extended delimiter = %q, want %q- prefix",
			delimiter,
			gomk.TestCacheManifestOutputDelimiter,
		)
	}

	if gomk.TestCacheManifestValuesContainDelimiter(values, delimiter) {
		t.Fatal("extended delimiter still collides with a value line")
	}
}

func TestCacheManifestHashesForPathsFailsOnUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}

	dir := t.TempDir()
	unreadable := filepath.Join(dir, "unreadable")
	if err := os.WriteFile(unreadable, []byte("secret"), 0o000); err != nil {
		t.Fatalf("write unreadable file: %v", err)
	}

	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o644) })

	if _, err := gomk.TestCacheManifestHashesForPaths([]string{
		unreadable,
	}); !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), unreadable) {
		t.Fatalf("hash unreadable input = %v, want permission error for %s", err, unreadable)
	}
}

type cacheManifestTestResult struct {
	status       int
	stdout       string
	stderr       string
	githubOutput string
	outputs      map[string]string
}

func runCacheManifestForTest(t *testing.T, env map[string]string) cacheManifestTestResult {
	t.Helper()
	var stderr strings.Builder
	outputPath := filepath.Join(t.TempDir(), "github_output.txt")
	command := exec.Command(gomk.BuiltTestEngine(t), "cache-manifest")
	command.Env = append(os.Environ(), "GITHUB_OUTPUT="+outputPath)

	for key, value := range env {
		command.Env = append(command.Env, key+"="+value)
	}

	command.Stderr = &stderr
	status := 0
	output, runErr := command.Output()
	if runErr != nil {
		var exitError *exec.ExitError
		if !errors.As(runErr, &exitError) {
			t.Fatalf("run cache-manifest: %v", runErr)
		}

		status = exitError.ExitCode()
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read GITHUB_OUTPUT: %v", err)
	}

	githubOutput := string(data)

	return cacheManifestTestResult{
		status:       status,
		stdout:       string(output),
		stderr:       stderr.String(),
		githubOutput: githubOutput,
		outputs:      parseGitHubOutputHeredocs(t, githubOutput),
	}
}

func cacheManifestTestRepo(t *testing.T) string {
	t.Helper()
	gomk.BuiltTestEngine(t)
	repoDir := t.TempDir()
	gomk.InitializeFixtureRepository(t, repoDir)

	return repoDir
}

func cacheManifestGit(t *testing.T, repoDir string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = repoDir
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\noutput:\n%s", strings.Join(args, " "), err, string(output))
	}
}

func writeFakeCacheManifestCompiler(t *testing.T, repoDir string) string {
	t.Helper()
	compilerPath := filepath.Join(repoDir, "fake-cc.sh")
	script := `#!/usr/bin/env bash
set -euo pipefail

if [[ "${1:-}" == "-dumpmachine" ]]; then
    printf '%s\n' 'arm64-apple-darwin'
    exit 0
fi

if [[ "${1:-}" == "--version" ]]; then
    printf '%s\n' 'fake cc 1.0'
    printf '%s\n' 'extra version line'
    exit 0
fi

printf '%s\n' "unexpected fake compiler argument: ${1:-}" >&2
exit 2
`
	if err := os.WriteFile(compilerPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake compiler: %v", err)
	}

	return compilerPath
}

func writeFakeCcache(t *testing.T, repoDir string) {
	t.Helper()
	ccachePath := filepath.Join(repoDir, "ccache")
	script := `#!/usr/bin/env bash
set -euo pipefail

exec "$@"
`
	if err := os.WriteFile(ccachePath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake ccache: %v", err)
	}
}

func parseGitHubOutputHeredocs(t *testing.T, output string) map[string]string {
	t.Helper()
	parsed := make(map[string]string)

	lines := strings.Split(output, "\n")
	for index := 0; index < len(lines); index++ {
		line := lines[index]
		name, ok := strings.CutSuffix(line, "<<__GO_MK_CACHE_OUTPUT__")
		if !ok {
			if line == "" {
				continue
			}

			t.Fatalf("unexpected GITHUB_OUTPUT line %q in:\n%s", line, output)
		}

		index++
		valueLines := make([]string, 0)

		for index < len(lines) && lines[index] != "__GO_MK_CACHE_OUTPUT__" {
			valueLines = append(valueLines, lines[index])
			index++
		}

		if index >= len(lines) {
			t.Fatalf("unterminated heredoc for %s in:\n%s", name, output)
		}

		parsed[name] = strings.Join(valueLines, "\n")
	}

	return parsed
}

func githubOutputNames(t *testing.T, output string) []string {
	t.Helper()
	lines := strings.Split(output, "\n")
	names := make([]string, 0)

	for index := 0; index < len(lines); index++ {
		line := lines[index]
		name, ok := strings.CutSuffix(line, "<<__GO_MK_CACHE_OUTPUT__")
		if !ok {
			continue
		}

		names = append(names, name)

		for index < len(lines) && lines[index] != "__GO_MK_CACHE_OUTPUT__" {
			index++
		}
	}

	return names
}
