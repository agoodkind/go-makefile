package gomakecmd_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

const (
	testPublishTargetSHA        = "0123456789abcdef0123456789abcdef01234567"
	testPublishTag              = "202609151509-7b-0123456"
	testPublishGitHubRepository = "acme/agent-gate"
	testPublishGitHubToken      = "test-publish-token"
	testPublishReleaseID        = 7
)

func TestArchivePlatformsWritesOneArchivePerBinaryAndPlatform(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	distDir := "dist"
	binaries := []releaseconfig.Binary{
		{Name: "agent-gate", MainPkg: "./cmd/agent-gate"},
		{Name: "agentctl", MainPkg: "./cmd/agentctl"},
	}
	platforms := []string{"darwin/arm64", "linux/amd64"}

	for _, binary := range binaries {
		for _, platform := range platforms {
			osName, arch, ok := strings.Cut(platform, "/")
			if !ok {
				t.Fatalf("bad test platform %q", platform)
			}

			outDir := filepath.Join(distDir, binary.Name+"_"+osName+"_"+arch)
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", outDir, err)
			}

			outPath := filepath.Join(outDir, binary.Name)
			if err := os.WriteFile(outPath, []byte(binary.Name), 0o755); err != nil {
				t.Fatalf("write %s: %v", outPath, err)
			}
		}
	}

	archives, err := release.Archives(releaseconfig.Config{
		Binary:    "agent-gate",
		Binaries:  binaries,
		Platforms: platforms,
		DistDir:   distDir,
	})
	if err != nil {
		t.Fatalf("release.Archives() error: %v", err)
	}

	wantArchives := []string{
		filepath.Join(distDir, "agent-gate_darwin_arm64.tar.gz"),
		filepath.Join(distDir, "agentctl_darwin_arm64.tar.gz"),
		filepath.Join(distDir, "agent-gate_linux_amd64.tar.gz"),
		filepath.Join(distDir, "agentctl_linux_amd64.tar.gz"),
	}
	if !slices.Equal(archives, wantArchives) {
		t.Fatalf("archives = %#v, want %#v", archives, wantArchives)
	}

	for _, archive := range wantArchives {
		if _, err := os.Stat(archive); err != nil {
			t.Fatalf("stat %s: %v", archive, err)
		}
	}
}

func TestReleaseLdflagsStampsGklogVersion(t *testing.T) {
	flags := release.Ldflags(releaseconfig.Config{
		GKLogPkg:  "goodkind.io/gklog/version",
		Tag:       "v1.2.3",
		ShortSHA:  "abc1234",
		BuildTime: "2026-07-02T00:00:00Z",
	})
	if !strings.Contains(flags, "-X goodkind.io/gklog/version.Version=v1.2.3") {
		t.Fatalf("release.Ldflags() = %q, want gklog Version stamp", flags)
	}
}

func TestGoBuildMkStampsGklogVersionForLocalBuilds(t *testing.T) {
	makeBin, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make not available")
	}

	repoRoot := gomk.TestRepositoryRoot(t)

	workDir := t.TempDir()
	makefile := "BINARY := demo\n" +
		"CMD := ./cmd/demo\n" +
		"GKLOG_VPKG := goodkind.io/gklog/version\n" +
		"include " + makeIncludePath(repoRoot, "go-build.mk") + "\n\n" +
		"print-ldflags:\n" +
		"\t@printf '%s\\n' '$(GO_BUILD_LDFLAGS)'\n"
	if err := os.WriteFile(
		filepath.Join(workDir, "Makefile"),
		[]byte(makefile),
		0o644,
	); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}

	cmd := exec.Command(makeBin, "print-ldflags")
	cmd.Dir = workDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make print-ldflags failed: %v\n%s", err, output)
	}

	if !strings.Contains(string(output), "-X goodkind.io/gklog/version.Version=dev") {
		t.Fatalf("GO_BUILD_LDFLAGS = %q, want gklog Version=dev", output)
	}
}

func TestGoReleaseMkExportsReleaseBins(t *testing.T) {
	makeBin, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make not available")
	}

	repoRoot := gomk.TestRepositoryRoot(t)

	workDir := t.TempDir()
	makefile := fmt.Sprintf(
		`BINARY := demo
CMD := ./cmd/demo
RELEASE_BINS := demo:./cmd/demo helper:./cmd/helper
include %s

print-release-bins:
	@printf '%%s\n' "$$RELEASE_BINS"
`,
		makeIncludePath(repoRoot, "go-release.mk"),
	)
	if err := os.WriteFile(
		filepath.Join(workDir, "Makefile"),
		[]byte(makefile),
		0o644,
	); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}

	cmd := exec.Command(makeBin, "--no-print-directory", "print-release-bins")
	cmd.Dir = workDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make print-release-bins failed: %v\n%s", err, output)
	}

	// GNU make prints "Entering/Leaving directory" lines under recursion even
	// with --no-print-directory in some versions, so assert the RELEASE_BINS
	// value appears on its own line rather than exact-matching the whole output.
	want := "demo:./cmd/demo helper:./cmd/helper"
	found := false

	for _, line := range strings.Split(string(output), "\n") {
		if line == want {
			found = true

			break
		}
	}

	if !found {
		t.Fatalf("RELEASE_BINS line %q not found in recipe output %q", want, output)
	}
}

func TestSignDarwinBinariesRequiresSigningWhenConfigured(t *testing.T) {
	var runner release.Runner

	t.Setenv("QUILL_SIGN_P12", "")
	err := runner.SignDarwin(releaseconfig.Config{
		RequireDarwinCodesign: true,
		Platforms:             []string{"darwin/arm64"},
	})
	if err == nil {
		t.Fatal("runner.SignDarwin() = nil, want error")
	}

	if err.Error() != "release: darwin signing required but QUILL_SIGN_P12 is unset" {
		t.Fatalf("runner.SignDarwin() error = %v", err)
	}
}

func TestSignDarwinBinariesSkipsWhenNoDarwinTargets(t *testing.T) {
	var runner release.Runner

	t.Setenv("QUILL_SIGN_P12", "")
	if err := runner.SignDarwin(releaseconfig.Config{
		RequireDarwinCodesign: true,
		Platforms:             []string{"linux/amd64"},
	}); err != nil {
		t.Fatalf("runner.SignDarwin() error = %v, want nil", err)
	}
}

func TestSignAndNotarizeDarwinBinaryRetriesThenSucceeds(t *testing.T) {
	callCount := 0
	sign := func(_ string, _ []string, _ []string) error {
		callCount++
		if callCount < gomk.DarwinSignAttempts {
			return errStubRetry
		}

		return nil
	}

	if err := gomk.SignDarwinWithRetry(
		"quill",
		"dist/agent-gate",
		"io.goodkind.agent-gate",
		"",
		sign,
		func(_ time.Duration) {},
	); err != nil {
		t.Fatalf("signing error = %v, want nil", err)
	}

	if callCount != gomk.DarwinSignAttempts {
		t.Fatalf("signing attempts = %d, want %d", callCount, gomk.DarwinSignAttempts)
	}
}

func TestSignAndNotarizeDarwinBinaryReturnsLastError(t *testing.T) {
	finalError := errors.New("notarization rejected")
	calls := 0
	sign := func(tool string, args []string, _ []string) error {
		calls++
		if tool != "quill" ||
			!slices.Equal(
				args,
				[]string{
					"sign-and-notarize",
					"dist/program",
					"-vv",
					"--identity",
					"io.goodkind.program",
				},
			) {
			t.Fatalf("signing command = %s %v", tool, args)
		}

		if calls == gomk.DarwinSignAttempts {
			return finalError
		}

		return errStubRetry
	}

	var delays []time.Duration
	wait := func(delay time.Duration) {
		delays = append(delays, delay)
	}

	err := gomk.SignDarwinWithRetry("quill", "dist/program", "io.goodkind.program", "", sign, wait)
	if !errors.Is(err, finalError) {
		t.Fatalf("signing error = %v, want the final error %v", err, finalError)
	}

	if calls != gomk.DarwinSignAttempts || len(delays) != calls-1 {
		t.Fatalf("signing made %d attempts and scheduled %d delays", calls, len(delays))
	}

	for _, delay := range delays {
		if delay != gomk.DarwinSignRetryDelay {
			t.Fatalf("retry delay = %s, want %s", delay, gomk.DarwinSignRetryDelay)
		}
	}
}

func TestVerifyDarwinSigningIdentityChecksEveryMachOSlice(t *testing.T) {
	validJSON := []byte(`[{"superBlob":{"codeDirectories":[{"id":"io.goodkind.clyde"}]}}]`)
	var capturedArgs []string
	describe := func(tool string, args []string) ([]byte, error) {
		if tool != "quill" {
			t.Fatalf("describe tool = %q, want quill", tool)
		}

		capturedArgs = append([]string(nil), args...)

		return validJSON, nil
	}

	if err := gomk.VerifyDarwinSigningIdentity(
		"quill",
		"dist/clyde_darwin_arm64/clyde",
		"io.goodkind.clyde",
		describe,
	); err != nil {
		t.Fatalf("VerifyDarwinSigningIdentity() error = %v, want nil", err)
	}

	wantArgs := []string{"describe", "dist/clyde_darwin_arm64/clyde", "-o", "json"}
	if !slices.Equal(capturedArgs, wantArgs) {
		t.Fatalf("describe args = %v, want %v", capturedArgs, wantArgs)
	}
}

func TestVerifyDarwinSigningIdentityRejectsMismatchAndMissingCodeDirectory(t *testing.T) {
	cases := []struct {
		name       string
		output     string
		wantSubstr string
	}{
		{
			name:       "identifier mismatch",
			output:     `[{"superBlob":{"codeDirectories":[{"id":"clyde"}]}}]`,
			wantSubstr: `recorded signing identifier "clyde", want "io.goodkind.clyde"`,
		},
		{
			name:       "missing code directory",
			output:     `[{"superBlob":{"codeDirectories":[]}}]`,
			wantSubstr: "missing a code directory",
		},
		{
			name:       "zero slices",
			output:     `[]`,
			wantSubstr: "zero Mach-O slices",
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				err := gomk.VerifyDarwinSigningIdentity(
					"quill",
					"dist/clyde",
					"io.goodkind.clyde",
					func(string, []string) ([]byte, error) {
						return []byte(testCase.output), nil
					},
				)
				if err == nil {
					t.Fatal("VerifyDarwinSigningIdentity() = nil, want error")
				}

				if !strings.Contains(err.Error(), testCase.wantSubstr) {
					t.Fatalf("error = %q, want substring %q", err.Error(), testCase.wantSubstr)
				}
			},
		)
	}
}

func TestReleaseLdflagsPlacesExtraLdflagsBeforeVersionStamps(t *testing.T) {
	flags := release.Ldflags(releaseconfig.Config{
		GKLogPkg:     "goodkind.io/gklog/version",
		ExtraLdflags: "-X goodkind.io/clyde/internal/daemonsupervisor.BuildFingerprint=abc123 -X goodkind.io/gklog/version.Version=stale",
		Tag:          "202612250117-22c-a901634b",
		ShortSHA:     "a901634b",
		BuildTime:    "2026-12-25T01:17:00Z",
	})
	fingerprintIdx := strings.Index(
		flags,
		"-X goodkind.io/clyde/internal/daemonsupervisor.BuildFingerprint=abc123",
	)
	staleIdx := strings.Index(flags, "-X goodkind.io/gklog/version.Version=stale")
	releaseIdx := strings.Index(
		flags,
		"-X goodkind.io/gklog/version.Version=202612250117-22c-a901634b",
	)
	if fingerprintIdx < 0 {
		t.Fatalf("release.Ldflags() = %q, want BuildFingerprint flag", flags)
	}

	if staleIdx < 0 || releaseIdx < 0 || releaseIdx <= staleIdx {
		t.Fatalf("release.Ldflags() = %q, want release Version stamp after custom flags", flags)
	}
}

func TestCgoPrefixForTarget(t *testing.T) {
	got := gomk.CgoPrefixForTarget("/work", "darwin", "arm64")
	want := filepath.Join("/work", ".make", "cgo", "darwin-arm64")
	if got != want {
		t.Fatalf("cgoPrefixForTarget = %q, want %q", got, want)
	}
}

// TestBuildPlatformEnv proves the per-target pkg-config directory is prepended to
// any inherited PKG_CONFIG_PATH for a cgo build, and that a non-cgo build (empty
// pkgConfigDir) leaves PKG_CONFIG_PATH out of the environment entirely.
func TestBuildPlatformEnv(t *testing.T) {
	separator := string(os.PathListSeparator)

	cases := []struct {
		name         string
		pkgConfigDir string
		inherited    string
		wantPkg      string
	}{
		{name: "no cgo leaves env unchanged", pkgConfigDir: "", inherited: "", wantPkg: ""},
		{
			name:         "no cgo ignores inherited path",
			pkgConfigDir: "",
			inherited:    "/usr/lib/pkgconfig",
			wantPkg:      "",
		},
		{
			name:         "cgo without inherited",
			pkgConfigDir: "/p/lib/pkgconfig",
			inherited:    "",
			wantPkg:      "/p/lib/pkgconfig",
		},
		{
			name:         "cgo prepends inherited",
			pkgConfigDir: "/p/lib/pkgconfig",
			inherited:    "/usr/lib/pkgconfig",
			wantPkg:      "/p/lib/pkgconfig" + separator + "/usr/lib/pkgconfig",
		},
	}
	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				env := gomk.BuildPlatformEnvironment(
					"linux",
					"amd64",
					testCase.pkgConfigDir,
					testCase.inherited,
				)
				if !slices.Contains(env, "CGO_ENABLED="+releaseconfig.CGOEnabledValue()) {
					t.Fatalf("env missing CGO_ENABLED: %v", env)
				}

				if !slices.Contains(env, "GOOS=linux") || !slices.Contains(env, "GOARCH=amd64") {
					t.Fatalf("env missing GOOS/GOARCH: %v", env)
				}

				gotPkg := pkgConfigEntry(env)
				if testCase.wantPkg == "" {
					if gotPkg != "" {
						t.Fatalf("PKG_CONFIG_PATH = %q, want absent", gotPkg)
					}

					return
				}

				if gotPkg != "PKG_CONFIG_PATH="+testCase.wantPkg {
					t.Fatalf(
						"PKG_CONFIG_PATH = %q, want %q",
						gotPkg,
						"PKG_CONFIG_PATH="+testCase.wantPkg,
					)
				}
			},
		)
	}
}

func TestProvisionCgoDepsNoOpWhenUnset(t *testing.T) {
	fixture := relProcCgoFixture(t)
	t.Setenv("GO_MK_CGO_DEPS", "")
	dir, err := gomk.ProvisionCgoDeps("linux", "amd64")
	if err != nil {
		t.Fatalf("provisionCgoDeps error = %v, want nil", err)
	}

	if dir != "" {
		t.Fatalf("provisionCgoDeps dir = %q, want empty", dir)
	}

	relProcAssertHook(t, fixture, false)
}

func TestProvisionCgoDepsRunsHookAndComposesEnv(t *testing.T) {
	fixture := relProcCgoFixture(t)
	t.Setenv("GO_MK_CC", "target-cc")
	t.Setenv("GO_MK_CXX", "target-cxx")
	t.Setenv("CC", "host-cc")
	t.Setenv("CXX", "host-cxx")
	dir, err := gomk.ProvisionCgoDeps("darwin", "arm64")
	if err != nil {
		t.Fatalf("provisionCgoDeps error = %v", err)
	}

	wantPrefix := filepath.Join(fixture.workDir, ".make", "cgo", "darwin-arm64")
	wantDir := filepath.Join(wantPrefix, "lib", "pkgconfig")
	if dir != wantDir {
		t.Fatalf("provisionCgoDeps dir = %q, want %q", dir, wantDir)
	}

	relProcAssertHook(t, fixture, true)
	wantEnv := strings.Join(
		[]string{
			"GO_MK_TARGET_GOOS=darwin",
			"GO_MK_TARGET_GOARCH=arm64",
			"GO_MK_CGO_PREFIX=" + wantPrefix,
			"CC=target-cc",
			"CXX=target-cxx",
			"",
		},
		"\n",
	)
	if got := relProcReadFile(t, fixture.envPath); got != wantEnv {
		t.Fatalf("hook environment = %q, want %q", got, wantEnv)
	}

	if got := relProcReadFile(t, filepath.Join(dir, "demolib.pc")); got != "Name: demolib\n" {
		t.Fatalf("pkg-config file = %q, want demolib metadata", got)
	}
}

func TestProvisionCgoDepsSkipsWarmCache(t *testing.T) {
	fixture := relProcCgoFixture(t)
	t.Setenv("GO_MK_CGO_CACHE_HIT", "true")
	t.Setenv("GO_MK_CGO_CACHE_KEY", "cache-key-1")
	prefix := filepath.Join(fixture.workDir, ".make", "cgo", "darwin-arm64")
	pkgConfigDir := filepath.Join(prefix, "lib", "pkgconfig")
	if err := os.MkdirAll(pkgConfigDir, 0o755); err != nil {
		t.Fatalf("mkdir pkg-config dir: %v", err)
	}

	stampPath := filepath.Join(prefix, ".go-mk-cgo-cache-key")
	if err := os.WriteFile(stampPath, []byte("cache-key-1"), 0o644); err != nil {
		t.Fatalf("write stamp: %v", err)
	}

	if directory, err := gomk.ProvisionCgoDeps(
		"darwin",
		"arm64",
	); err != nil || directory != pkgConfigDir {
		t.Fatalf(
			"cached dependency directory = %q, error = %v, want %q",
			directory,
			err,
			pkgConfigDir,
		)
	}

	relProcAssertHook(t, fixture, false)
	if got := relProcReadFile(t, stampPath); got != "cache-key-1" {
		t.Fatalf("stamp content = %q, want cache-key-1", got)
	}
}

func TestProvisionCgoDepsSkipsWarmCacheWithTrailingNewlineStamp(t *testing.T) {
	fixture := relProcCgoFixture(t)
	t.Setenv("GO_MK_CGO_CACHE_HIT", "true")
	t.Setenv("GO_MK_CGO_CACHE_KEY", "cache-key-1")
	prefix := filepath.Join(fixture.workDir, ".make", "cgo", "darwin-arm64")
	pkgConfigDir := filepath.Join(prefix, "lib", "pkgconfig")
	if err := os.MkdirAll(pkgConfigDir, 0o755); err != nil {
		t.Fatalf("mkdir pkg-config dir: %v", err)
	}

	stampPath := filepath.Join(prefix, ".go-mk-cgo-cache-key")
	if err := os.WriteFile(stampPath, []byte("cache-key-1\n"), 0o644); err != nil {
		t.Fatalf("write stamp: %v", err)
	}

	if directory, err := gomk.ProvisionCgoDeps(
		"darwin",
		"arm64",
	); err != nil || directory != pkgConfigDir {
		t.Fatalf(
			"cached dependency directory = %q, error = %v, want %q",
			directory,
			err,
			pkgConfigDir,
		)
	}

	relProcAssertHook(t, fixture, false)
	if got := relProcReadFile(t, stampPath); got != "cache-key-1\n" {
		t.Fatalf("stamp content = %q, want cache-key-1 with a newline", got)
	}
}

// TestRunReleaseStageRejectsUnknownStage proves an unrecognized RELEASE_STAGE
// fails with an error rather than falling through to the publishing all-in-one
// path, so a stray or version-skewed stage name never publishes a release.
func TestRunReleaseStageRejectsUnknownStage(t *testing.T) {
	var runner release.Runner

	err := runner.Run("frobnicate", releaseconfig.Config{})
	if err == nil {
		t.Fatal("runner.Run() = nil, want error for unknown stage")
	}

	if !strings.Contains(err.Error(), `unknown RELEASE_STAGE "frobnicate"`) {
		t.Fatalf("runner.Run() error = %v, want unknown stage error", err)
	}
}

// TestPackageStageArchivesCompiledBinariesWithoutSigning proves the package
// stage archives the binaries the compile stage produced and skips signing when
// no signing material is present, so a dry run still produces one tar.gz per
// (binary, platform) pair without recompiling.
func TestPackageStageArchivesCompiledBinariesWithoutSigning(t *testing.T) {
	var runner release.Runner

	t.Setenv("QUILL_SIGN_P12", "")
	workDir := t.TempDir()
	t.Chdir(workDir)
	distDir := "dist"
	binaries := []releaseconfig.Binary{{Name: "agent-gate", MainPkg: "."}}
	platforms := []string{"darwin/arm64", "linux/amd64"}

	for _, binary := range binaries {
		for _, platform := range platforms {
			osName, arch, ok := strings.Cut(platform, "/")
			if !ok {
				t.Fatalf("bad test platform %q", platform)
			}

			outDir := filepath.Join(distDir, binary.Name+"_"+osName+"_"+arch)
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", outDir, err)
			}

			if err := os.WriteFile(
				filepath.Join(outDir, binary.Name),
				[]byte(binary.Name),
				0o755,
			); err != nil {
				t.Fatalf("write compiled binary: %v", err)
			}
		}
	}

	if err := runner.Run(
		"package",
		releaseconfig.Config{
			Binary:    "agent-gate",
			Binaries:  binaries,
			Platforms: platforms,
			DistDir:   distDir,
		},
	); err != nil {
		t.Fatalf("packageStage() error = %v, want nil", err)
	}

	for _, want := range []string{
		filepath.Join(distDir, "agent-gate_darwin_arm64.tar.gz"),
		filepath.Join(distDir, "agent-gate_linux_amd64.tar.gz"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("stat %s: %v", want, err)
		}
	}
}

func TestProvisionCgoDepsRunsWhenWarmCacheConditionFails(t *testing.T) {
	testCases := []struct {
		name             string
		cacheHit         string
		cacheKey         string
		stampValue       string
		createStamp      bool
		createPkgConfig  bool
		wantStampContent string
	}{
		{
			name:             "cache_hit_is_false",
			cacheHit:         "false",
			cacheKey:         "cache-key-1",
			stampValue:       "cache-key-1",
			createStamp:      true,
			createPkgConfig:  true,
			wantStampContent: "cache-key-1",
		},
		{
			name:             "cache_key_is_empty",
			cacheHit:         "true",
			cacheKey:         "",
			stampValue:       "",
			createStamp:      true,
			createPkgConfig:  true,
			wantStampContent: "",
		},
		{
			name:             "stamp_is_missing",
			cacheHit:         "true",
			cacheKey:         "cache-key-1",
			createPkgConfig:  true,
			wantStampContent: "cache-key-1",
		},
		{
			name:             "stamp_mismatches",
			cacheHit:         "true",
			cacheKey:         "cache-key-1",
			stampValue:       "other-key",
			createStamp:      true,
			createPkgConfig:  true,
			wantStampContent: "cache-key-1",
		},
		{
			name:             "pkg_config_dir_is_missing",
			cacheHit:         "true",
			cacheKey:         "cache-key-1",
			stampValue:       "cache-key-1",
			createStamp:      true,
			wantStampContent: "cache-key-1",
		},
	}

	for _, testCase := range testCases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				fixture := relProcCgoFixture(t)
				t.Setenv("GO_MK_CGO_CACHE_HIT", testCase.cacheHit)
				t.Setenv("GO_MK_CGO_CACHE_KEY", testCase.cacheKey)
				prefix := filepath.Join(fixture.workDir, ".make", "cgo", "darwin-arm64")
				pkgConfigDir := filepath.Join(prefix, "lib", "pkgconfig")
				if testCase.createPkgConfig {
					if err := os.MkdirAll(pkgConfigDir, 0o755); err != nil {
						t.Fatalf("mkdir pkg-config dir: %v", err)
					}
				} else {
					if err := os.MkdirAll(prefix, 0o755); err != nil {
						t.Fatalf("mkdir prefix: %v", err)
					}
				}

				stampPath := filepath.Join(prefix, ".go-mk-cgo-cache-key")
				if testCase.createStamp {
					if err := os.MkdirAll(prefix, 0o755); err != nil {
						t.Fatalf("mkdir prefix: %v", err)
					}

					if err := os.WriteFile(
						stampPath,
						[]byte(testCase.stampValue),
						0o644,
					); err != nil {
						t.Fatalf("write stamp: %v", err)
					}
				}

				if directory, err := gomk.ProvisionCgoDeps(
					"darwin",
					"arm64",
				); err != nil || directory != pkgConfigDir {
					t.Fatalf(
						"dependency directory = %q, error = %v, want %q",
						directory,
						err,
						pkgConfigDir,
					)
				}

				relProcAssertHook(t, fixture, true)
				if got := relProcReadFile(
					t,
					filepath.Join(pkgConfigDir, "demolib.pc"),
				); got != "Name: demolib\n" {
					t.Fatalf("pkg-config file = %q, want demolib metadata", got)
				}

				gotStamp, err := os.ReadFile(stampPath)
				if testCase.cacheKey == "" {
					if err != nil {
						t.Fatalf("read existing stamp: %v", err)
					}
				} else if err != nil {
					t.Fatalf("read stamp: %v", err)
				}

				if string(gotStamp) != testCase.wantStampContent {
					t.Fatalf(
						"stamp content = %q, want %q",
						string(gotStamp),
						testCase.wantStampContent,
					)
				}
			},
		)
	}
}

func TestProvisionCgoDepsWritesStampAfterSuccess(t *testing.T) {
	engine, fixture := relProcCgoCommandFixture(t)
	t.Setenv("GO_MK_CGO_CACHE_KEY", "cache-key-1")
	prefix := filepath.Join(fixture.workDir, ".make", "cgo", "linux-amd64")

	relProcRunCgoCompile(t, engine, fixture, "linux/amd64")
	relProcAssertHook(t, fixture, true)
	stampPath := filepath.Join(prefix, ".go-mk-cgo-cache-key")
	gotStamp, err := os.ReadFile(stampPath)
	if err != nil {
		t.Fatalf("read stamp: %v", err)
	}

	if string(gotStamp) != "cache-key-1" {
		t.Fatalf("stamp content = %q, want cache-key-1", string(gotStamp))
	}
}

func TestProvisionCgoDepsDoesNotWriteStampWhenKeyIsEmpty(t *testing.T) {
	fixture := relProcCgoFixture(t)
	t.Setenv("GO_MK_CGO_CACHE_KEY", "")
	prefix := filepath.Join(fixture.workDir, ".make", "cgo", "linux-amd64")

	if _, err := gomk.ProvisionCgoDeps("linux", "amd64"); err != nil {
		t.Fatal(err)
	}

	relProcAssertHook(t, fixture, true)
	stampPath := filepath.Join(prefix, ".go-mk-cgo-cache-key")
	if _, err := os.Stat(stampPath); !os.IsNotExist(err) {
		t.Fatalf("stamp stat error = %v, want missing stamp", err)
	}
}

// TestGoMkCgoDepsHookProvisionsConsumerTarget checks the recipe environment and
// the pkg-config file under the target prefix.
func TestGoMkCgoDepsHookProvisionsConsumerTarget(t *testing.T) {
	makeBin, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make not available")
	}

	repoRoot := gomk.TestRepositoryRoot(t)

	workDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workDir, ".make"), 0o755); err != nil {
		t.Fatalf("mkdir .make: %v", err)
	}

	if err := os.WriteFile(
		filepath.Join(workDir, ".make", "golangci.yml"),
		nil,
		0o644,
	); err != nil {
		t.Fatalf("seed golangci.yml: %v", err)
	}

	bundledGoMK := writeBundledGoMKFixture(t, workDir)
	makefile := "GO_MK_DEV_DIR := " + repoRoot + "\n" +
		"GO_MK_BIN := " + gomk.BuiltTestEngine(t) + "\n" +
		"_GO_MK_PROVISIONED := 1\n" +
		"GO_MK_CGO_DEPS := demolib\n" +
		"include " + bundledGoMK + "\n\n" +
		".PHONY: go-mk-cgo-dep-demolib\n" +
		"go-mk-cgo-dep-demolib:\n" +
		"\t@mkdir -p \"$$GO_MK_CGO_PREFIX/lib/pkgconfig\"\n" +
		"\t@printf 'Name: demolib\\n' > \"$$GO_MK_CGO_PREFIX/lib/pkgconfig/demolib.pc\"\n"
	if err := os.WriteFile(
		filepath.Join(workDir, "Makefile"),
		[]byte(makefile),
		0o644,
	); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}

	cmd := exec.Command(
		makeBin,
		"go-mk-cgo-deps",
		"GO_MK_TARGET_GOOS=darwin",
		"GO_MK_TARGET_GOARCH=arm64",
		"_GO_MK_PROVISIONED=1",
	)
	cmd.Dir = workDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make go-mk-cgo-deps failed: %v\n%s", err, out)
	}

	provisioned := filepath.Join(
		workDir,
		".make",
		"cgo",
		"darwin-arm64",
		"lib",
		"pkgconfig",
		"demolib.pc",
	)
	if _, err := os.Stat(provisioned); err != nil {
		t.Fatalf("expected provisioned .pc at %s: %v", provisioned, err)
	}
}

// TestPublishStageCreatesTagThroughGitHubAPI proves the publish stage creates
// the release and uploads assets through the GitHub Releases API without
// pushing a tag with git, for both a prerelease and a stable release.
func TestPublishStageCreatesTagThroughGitHubAPI(t *testing.T) {
	engine := gomk.BuiltTestEngine(t)

	testCases := []struct {
		name           string
		prereleaseEnv  string
		wantPrerelease bool
	}{
		{
			name:           "prerelease",
			prereleaseEnv:  "true",
			wantPrerelease: true,
		},
		{
			name:           "default",
			prereleaseEnv:  "",
			wantPrerelease: false,
		},
	}
	for _, testCase := range testCases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				var (
					mu         sync.Mutex
					gotPayload struct {
						TagName              string `json:"tag_name"`
						TargetCommitish      string `json:"target_commitish"`
						Name                 string `json:"name"`
						Draft                bool   `json:"draft"`
						Prerelease           bool   `json:"prerelease"`
						GenerateReleaseNotes bool   `json:"generate_release_notes"`
					}
					gotUpdateDraft *bool
					gotSteps       []string
					gotAssets      []string
				)

				releasePath := fmt.Sprintf(
					"/repos/%s/releases/%d",
					testPublishGitHubRepository,
					testPublishReleaseID,
				)
				server := httptest.NewServer(
					http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
						mu.Lock()
						defer mu.Unlock()

						switch {
						case req.Method == http.MethodPost &&
							strings.HasSuffix(req.URL.Path, "/releases"):
							gotSteps = append(gotSteps, "create")
							if err := json.NewDecoder(req.Body).Decode(&gotPayload); err != nil {
								writer.WriteHeader(http.StatusBadRequest)

								return
							}

							writer.Header().Set("Content-Type", "application/json")
							writer.WriteHeader(http.StatusCreated)
							_ = json.NewEncoder(writer).Encode(map[string]any{
								"id":       testPublishReleaseID,
								"tag_name": gotPayload.TagName,
								"draft":    gotPayload.Draft,
							})
						case req.Method == http.MethodPost &&
							strings.HasSuffix(req.URL.Path, "/assets"):
							_, _ = io.Copy(io.Discard, req.Body)
							name := req.URL.Query().Get("name")
							gotSteps = append(gotSteps, "upload:"+name)
							gotAssets = append(gotAssets, name)
							writer.Header().Set("Content-Type", "application/json")
							writer.WriteHeader(http.StatusCreated)
							_ = json.NewEncoder(writer).Encode(map[string]any{
								"id":   len(gotAssets),
								"name": name,
							})
						case req.Method == http.MethodPatch && req.URL.Path == releasePath:
							gotSteps = append(gotSteps, "publish")
							var updateBody struct {
								Draft *bool `json:"draft"`
							}
							if err := json.NewDecoder(req.Body).Decode(&updateBody); err != nil {
								writer.WriteHeader(http.StatusBadRequest)

								return
							}

							gotUpdateDraft = updateBody.Draft
							writer.Header().Set("Content-Type", "application/json")
							writer.WriteHeader(http.StatusOK)
							_ = json.NewEncoder(writer).Encode(map[string]any{
								"id":    testPublishReleaseID,
								"draft": false,
							})
						default:
							writer.WriteHeader(http.StatusNotFound)
						}
					}),
				)
				t.Cleanup(server.Close)

				workDir := t.TempDir()
				t.Chdir(workDir)
				initSingleCommitRepo(t, workDir)

				distDir := "dist"
				archive := filepath.Join(distDir, "agent-gate_linux_amd64.tar.gz")
				gomk.WriteFixtureFile(t, archive, "archive")
				bundle := archive + ".sigstore.json"
				gomk.WriteFixtureFile(t, bundle, "bundle")

				t.Setenv("BINARY", "agent-gate")
				t.Setenv("RELEASE_BINS", "")
				t.Setenv("RELEASE_STAGE", "publish")
				t.Setenv("RELEASE_TAG", testPublishTag)
				t.Setenv("RELEASE_PRERELEASE", testCase.prereleaseEnv)
				t.Setenv("RELEASE_PLATFORMS", "linux/amd64")
				t.Setenv("GITHUB_SHA", testPublishTargetSHA)
				t.Setenv("DIST_DIR", distDir)
				t.Setenv("GH_TOKEN", testPublishGitHubToken)
				t.Setenv("GITHUB_TOKEN", "")
				t.Setenv("GITHUB_REPOSITORY", testPublishGitHubRepository)
				t.Setenv("GITHUB_API_URL", server.URL)
				t.Setenv("GITHUB_UPLOAD_URL", server.URL)

				if output, err := exec.Command(engine, "release").CombinedOutput(); err != nil {
					t.Fatalf("go-mk release: %v\n%s", err, output)
				}

				if gotPayload.TagName != testPublishTag ||
					gotPayload.TargetCommitish != testPublishTargetSHA ||
					gotPayload.Name != "agent-gate "+testPublishTag ||
					!gotPayload.Draft ||
					gotPayload.Prerelease != testCase.wantPrerelease ||
					!gotPayload.GenerateReleaseNotes {
					t.Fatalf("create payload = %+v", gotPayload)
				}

				if gotUpdateDraft == nil || *gotUpdateDraft {
					t.Fatalf("update draft = %v, want false", gotUpdateDraft)
				}

				wantAssets := []string{
					"agent-gate_linux_amd64.tar.gz",
					"agent-gate_linux_amd64.tar.gz.sigstore.json",
					"checksums.txt",
				}
				if !slices.Equal(gotAssets, wantAssets) {
					t.Fatalf("uploaded assets = %q, want %q", gotAssets, wantAssets)
				}

				wantSteps := []string{
					"create",
					"upload:agent-gate_linux_amd64.tar.gz",
					"upload:agent-gate_linux_amd64.tar.gz.sigstore.json",
					"upload:checksums.txt",
					"publish",
				}
				if !slices.Equal(gotSteps, wantSteps) {
					t.Fatalf("steps = %q, want %q", gotSteps, wantSteps)
				}
			},
		)
	}
}

func TestPublishStageWritesWorldReadableChecksums(t *testing.T) {
	engine := gomk.BuiltTestEngine(t)
	releasePath := fmt.Sprintf(
		"/repos/%s/releases/%d",
		testPublishGitHubRepository,
		testPublishReleaseID,
	)
	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
			switch {
			case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/releases"):
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"id":       testPublishReleaseID,
					"tag_name": testPublishTag,
					"draft":    true,
				})
			case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/assets"):
				_, _ = io.Copy(io.Discard, req.Body)
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"id":   1,
					"name": req.URL.Query().Get("name"),
				})
			case req.Method == http.MethodPatch && req.URL.Path == releasePath:
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"id":    testPublishReleaseID,
					"draft": false,
				})
			default:
				writer.WriteHeader(http.StatusNotFound)
			}
		}),
	)
	t.Cleanup(server.Close)

	workDir := t.TempDir()
	t.Chdir(workDir)
	initSingleCommitRepo(t, workDir)

	distDir := "dist"
	archive := filepath.Join(distDir, "agent-gate_linux_amd64.tar.gz")
	gomk.WriteFixtureFile(t, archive, "archive")

	t.Setenv("BINARY", "agent-gate")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_STAGE", "publish")
	t.Setenv("RELEASE_TAG", testPublishTag)
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")
	t.Setenv("GITHUB_SHA", testPublishTargetSHA)
	t.Setenv("DIST_DIR", distDir)
	t.Setenv("GH_TOKEN", testPublishGitHubToken)
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITHUB_REPOSITORY", testPublishGitHubRepository)
	t.Setenv("GITHUB_API_URL", server.URL)
	t.Setenv("GITHUB_UPLOAD_URL", server.URL)

	if output, err := exec.Command(engine, "release").CombinedOutput(); err != nil {
		t.Fatalf("go-mk release: %v\n%s", err, output)
	}

	checksumsPath := filepath.Join(distDir, "checksums.txt")
	info, err := os.Stat(checksumsPath)
	if err != nil {
		t.Fatalf("stat %s: %v", checksumsPath, err)
	}

	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("checksums.txt permissions = %04o, want 0644", perm)
	}
}

func initSingleCommitRepo(t *testing.T, dir string) {
	t.Helper()

	gomk.WriteFixtureFile(t, filepath.Join(dir, "README.md"), "fixture\n")
	gitConfig := filepath.Join(dir, ".test-gitconfig")
	gomk.WriteFixtureFile(t, gitConfig, "")

	env := append(
		os.Environ(),
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_GLOBAL="+gitConfig,
		"GIT_AUTHOR_NAME=Release Test",
		"GIT_AUTHOR_EMAIL=release@example.test",
		"GIT_COMMITTER_NAME=Release Test",
		"GIT_COMMITTER_EMAIL=release@example.test",
	)
	for _, arguments := range [][]string{
		{"init"},
		{"add", "README.md"},
		{"-c", "commit.gpgsign=false", "commit", "-m", "Add fixture"},
	} {
		command := exec.Command("git", arguments...)
		command.Dir = dir
		command.Env = env
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(arguments, " "), err, output)
		}
	}
}

func TestCIReleaseDetectCommand(t *testing.T) {
	engine := gomk.BuiltTestEngine(t)

	cases := []struct {
		name               string
		hasReleaseWorkflow bool
		library            string
		subDir             string
		setWorkspaceEnv    bool
		gitEntryMode       string
		want               string
	}{
		{
			name:               "binary repo with release workflow",
			hasReleaseWorkflow: true,
			library:            "",
			setWorkspaceEnv:    true,
			want:               "releases=true\n",
		},
		{
			name:               "binary repo without release workflow",
			hasReleaseWorkflow: false,
			library:            "",
			setWorkspaceEnv:    true,
			want:               "releases=false\n",
		},
		{
			name:               "library repo with release workflow",
			hasReleaseWorkflow: true,
			library:            "1",
			setWorkspaceEnv:    true,
			want:               "releases=false\n",
		},
		{
			name:               "subdirectory module in binary repo with workspace",
			hasReleaseWorkflow: true,
			library:            "",
			subDir:             "module",
			setWorkspaceEnv:    true,
			want:               "releases=true\n",
		},
		{
			name:               "subdirectory module in library repo with workspace",
			hasReleaseWorkflow: true,
			library:            "1",
			subDir:             "module",
			setWorkspaceEnv:    true,
			want:               "releases=false\n",
		},
		{
			name:               "subdirectory walks to git directory without workspace env",
			hasReleaseWorkflow: true,
			library:            "",
			subDir:             filepath.Join("nested", "module"),
			setWorkspaceEnv:    false,
			gitEntryMode:       "dir",
			want:               "releases=true\n",
		},
		{
			name:               "subdirectory walks to worktree git file without workspace env",
			hasReleaseWorkflow: true,
			library:            "1",
			subDir:             filepath.Join("nested", "module"),
			setWorkspaceEnv:    false,
			gitEntryMode:       "file",
			want:               "releases=false\n",
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				workspace := t.TempDir()
				if testCase.hasReleaseWorkflow {
					gomk.WriteFixtureFile(
						t,
						filepath.Join(workspace, ".github", "workflows", "release.yml"),
						"name: Release\n",
					)
				}

				switch testCase.gitEntryMode {
				case "dir":
					if err := os.MkdirAll(filepath.Join(workspace, ".git"), 0o755); err != nil {
						t.Fatalf("mkdir .git: %v", err)
					}
				case "file":
					gomk.WriteFixtureFile(
						t,
						filepath.Join(workspace, ".git"),
						"gitdir: /tmp/example-worktree\n",
					)
				}

				workDir := workspace
				if testCase.subDir != "" {
					workDir = filepath.Join(workspace, testCase.subDir)
					if err := os.MkdirAll(workDir, 0o755); err != nil {
						t.Fatalf("mkdir %s: %v", workDir, err)
					}
				}

				workspaceEnv := ""
				if testCase.setWorkspaceEnv {
					workspaceEnv = workspace
				}

				outputPath := filepath.Join(t.TempDir(), "github-output")
				command := exec.Command(engine, "ci-release-detect")
				command.Dir = workDir
				command.Env = append(
					os.Environ(),
					"GITHUB_WORKSPACE="+workspaceEnv,
					"GITHUB_OUTPUT="+outputPath,
					"LIBRARY="+testCase.library,
				)
				stdout, err := command.CombinedOutput()
				if err != nil {
					t.Fatalf("go-mk ci-release-detect: %v\n%s", err, stdout)
				}

				if string(stdout) != testCase.want {
					t.Fatalf("stdout = %q, want %q", string(stdout), testCase.want)
				}

				gotOutput := relProcReadFile(t, outputPath)
				if gotOutput != testCase.want {
					t.Fatalf("GITHUB_OUTPUT = %q, want %q", gotOutput, testCase.want)
				}
			},
		)
	}
}

// pkgConfigEntry returns the PKG_CONFIG_PATH entry in env, or "" when absent.
func pkgConfigEntry(env []string) string {
	for _, entry := range env {
		if strings.HasPrefix(entry, "PKG_CONFIG_PATH=") {
			return entry
		}
	}

	return ""
}

type relProcFixture struct {
	workDir    string
	markerPath string
	envPath    string
}

func relProcEnvironment(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("release process fixtures use POSIX shell scripts")
	}

	workDir := t.TempDir()
	t.Chdir(workDir)

	for key, value := range map[string]string{
		"HOME":                workDir,
		"XDG_CACHE_HOME":      filepath.Join(workDir, "cache"),
		"XDG_CONFIG_HOME":     filepath.Join(workDir, "config"),
		"PATH":                "/usr/bin:/bin",
		"GIT_CONFIG_GLOBAL":   filepath.Join(workDir, "gitconfig"),
		"GIT_CONFIG_SYSTEM":   "/dev/null",
		"GIT_AUTHOR_NAME":     "Release Test",
		"GIT_AUTHOR_EMAIL":    "release@example.test",
		"GIT_COMMITTER_NAME":  "Release Test",
		"GIT_COMMITTER_EMAIL": "release@example.test",
		"MAKEFLAGS":           "",
		"MFLAGS":              "",
		"MAKELEVEL":           "",
		"MAKEFILES":           "",
		"GNUMAKEFLAGS":        "",
		"GO_MK_CGO_DEPS":      "demolib",
		"GO_MK_CGO_CACHE_HIT": "",
		"GO_MK_CGO_CACHE_KEY": "",
		"GO_MK_TARGET_GOOS":   "",
		"GO_MK_TARGET_GOARCH": "",
		"GO_MK_CGO_PREFIX":    "",
		"GO_MK_CC":            "",
		"GO_MK_CXX":           "",
		"CC":                  "",
		"CXX":                 "",
		"PKG_CONFIG_PATH":     "",
		"QUILL_SIGN_P12":      "",
		"QUILL_SIGN_PASSWORD": "",
		"QUILL_NOTARY_KEY":    "",
	} {
		t.Setenv(key, value)
	}

	if err := os.WriteFile(filepath.Join(workDir, "gitconfig"), nil, 0o600); err != nil {
		t.Fatalf("write git config: %v", err)
	}

	// macOS resolves temporary directory symlinks when the process reads its working directory.
	resolvedDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("read working directory: %v", err)
	}

	return resolvedDir
}

func relProcCgoFixture(t *testing.T) relProcFixture {
	t.Helper()
	workDir := relProcEnvironment(t)
	if _, err := exec.LookPath("make"); err != nil {
		t.Fatalf("find make: %v", err)
	}

	makefile := `.PHONY: go-mk-cgo-deps
go-mk-cgo-deps:
	@printf '%s\n' "GO_MK_TARGET_GOOS=$$GO_MK_TARGET_GOOS" "GO_MK_TARGET_GOARCH=$$GO_MK_TARGET_GOARCH" "GO_MK_CGO_PREFIX=$$GO_MK_CGO_PREFIX" "CC=$$CC" "CXX=$$CXX" > hook.env
	@printf 'hook\n' >> hook.marker
	@if test -z "$$GO_MK_CGO_PREFIX"; then printf 'GO_MK_CGO_PREFIX is unset\n' >&2; exit 1; fi
	@mkdir -p "$$GO_MK_CGO_PREFIX/lib/pkgconfig"
	@printf 'Name: demolib\n' > "$$GO_MK_CGO_PREFIX/lib/pkgconfig/demolib.pc"
`
	if err := os.WriteFile(
		filepath.Join(workDir, "Makefile"),
		[]byte(makefile),
		0o644,
	); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}

	return relProcFixture{
		workDir:    workDir,
		markerPath: filepath.Join(workDir, "hook.marker"),
		envPath:    filepath.Join(workDir, "hook.env"),
	}
}

func relProcCgoCommandFixture(t *testing.T) (string, relProcFixture) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("release process fixtures use POSIX shell scripts")
	}

	goPath, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("find go: %v", err)
	}

	engine := gomk.BuiltTestEngine(t)
	cache, err := exec.Command(goPath, "env", "GOCACHE").Output()
	if err != nil {
		t.Fatalf("resolve Go build cache: %v", err)
	}

	buildDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(buildDir, "gitconfig"), nil, 0o600); err != nil {
		t.Fatalf("write build git config: %v", err)
	}

	for key, value := range map[string]string{
		"HOME":                buildDir,
		"GOCACHE":             strings.TrimSpace(string(cache)),
		"GOPATH":              filepath.Join(buildDir, "go"),
		"GOMODCACHE":          filepath.Join(buildDir, "modules"),
		"GOENV":               "off",
		"GOWORK":              "off",
		"GOFLAGS":             "-modcacherw",
		"GOTOOLCHAIN":         "local",
		"GOOS":                runtime.GOOS,
		"GOARCH":              runtime.GOARCH,
		"CGO_ENABLED":         "0",
		"GIT_CONFIG_GLOBAL":   filepath.Join(buildDir, "gitconfig"),
		"GIT_CONFIG_SYSTEM":   "/dev/null",
		"GIT_AUTHOR_NAME":     "Release Test",
		"GIT_AUTHOR_EMAIL":    "release@example.test",
		"GIT_COMMITTER_NAME":  "Release Test",
		"GIT_COMMITTER_EMAIL": "release@example.test",
	} {
		t.Setenv(key, value)
	}

	fixture := relProcCgoFixture(t)
	t.Setenv("PATH", filepath.Dir(goPath)+string(os.PathListSeparator)+"/usr/bin:/bin")

	for name, content := range map[string]string{
		"go.mod":  "module example.test/release\n\ngo 1.26\n",
		"main.go": "package main\n\nfunc main() {}\n",
	} {
		if err := os.WriteFile(
			filepath.Join(fixture.workDir, name),
			[]byte(content),
			0o644,
		); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	for _, arguments := range [][]string{
		{"init"},
		{"add", "."},
		{"-c", "commit.gpgsign=false", "commit", "-m", "Add release fixture"},
	} {
		command := exec.Command("git", arguments...)
		command.Dir = fixture.workDir
		command.Env = relProcCgoCommandEnv(fixture)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(arguments, " "), err, output)
		}
	}

	return engine, fixture
}

func relProcCgoCommandEnv(fixture relProcFixture) []string {
	environment := []string{
		"BINARY=consumer",
		"CMD=.",
		"RELEASE_STAGE=compile",
		"RELEASE_TAG=v1.0.0",
		"HOME=" + fixture.workDir,
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_GLOBAL=" + filepath.Join(fixture.workDir, "gitconfig"),
		"GIT_AUTHOR_NAME=Release Test",
		"GIT_AUTHOR_EMAIL=release@example.test",
		"GIT_COMMITTER_NAME=Release Test",
		"GIT_COMMITTER_EMAIL=release@example.test",
		"GOENV=off",
		"GOWORK=off",
		"GOTOOLCHAIN=local",
		"CGO_ENABLED=0",
		"XDG_CACHE_HOME=" + filepath.Join(fixture.workDir, "cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(fixture.workDir, "config"),
	}

	for _, key := range []string{
		"PATH",
		"GOCACHE",
		"GOPATH",
		"GOMODCACHE",
		"GO_MK_CGO_DEPS",
		"GO_MK_CGO_CACHE_KEY",
		"GO_MK_CGO_CACHE_HIT",
	} {
		environment = append(environment, key+"="+os.Getenv(key))
	}

	return environment
}

func relProcRunCgoCompile(t *testing.T, engine string, fixture relProcFixture, platform string) {
	t.Helper()
	command := exec.Command(engine, "release")
	command.Dir = fixture.workDir
	command.Env = append(relProcCgoCommandEnv(fixture), "RELEASE_PLATFORMS="+platform)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("go-mk release compile: %v\n%s", err, output)
	}

	osName, arch, _ := strings.Cut(platform, "/")
	if _, err := os.Stat(
		filepath.Join(fixture.workDir, "dist", "consumer_"+osName+"_"+arch, "consumer"),
	); err != nil {
		t.Fatalf("stat compiled consumer: %v", err)
	}
}

func relProcReadFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", filepath.Base(path), err)
	}

	return string(content)
}

func relProcAssertHook(t *testing.T, fixture relProcFixture, wantRan bool) {
	t.Helper()
	if !wantRan {
		if _, err := os.Stat(fixture.markerPath); !os.IsNotExist(err) {
			t.Fatalf("hook marker stat error = %v, want missing marker", err)
		}

		return
	}

	if got := relProcReadFile(t, fixture.markerPath); got != "hook\n" {
		t.Fatalf("hook marker = %q, want one hook invocation", got)
	}
}

var errStubRetry = sentinelRetryError("retry me")

type sentinelRetryError string

func (e sentinelRetryError) Error() string {
	return string(e)
}

func TestReleaseStageTargetsHonorPrereqs(t *testing.T) {
	makeBin, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make not available")
	}

	engine, fixture := relProcCgoCommandFixture(t)
	repoRoot := gomk.TestRepositoryRoot(t)
	prereqMarker := filepath.Join(fixture.workDir, "prereq-ran")
	makefile := fmt.Sprintf(
		`BINARY := consumer
CMD := .
GO_MK_MODULES := go-release.mk
GO_MK_PREREQS := mark-prereq
__GO_MK_ENGINE := %s
include %s

go-mk-bin:
	@:

mark-prereq:
	@printf 'ran\n' > %s
`,
		engine,
		makeIncludePath(repoRoot, "go-release.mk"),
		prereqMarker,
	)
	makefilePath := filepath.Join(fixture.workDir, "Makefile")
	if err := os.WriteFile(makefilePath, []byte(makefile), 0o644); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}

	tagCmd := exec.Command(makeBin, "--no-print-directory", "release-tag")
	tagCmd.Dir = fixture.workDir
	tagEnv := relProcCgoCommandEnv(fixture)
	tagCmd.Env = append(tagEnv, "RELEASE_STAGE=", "RELEASE_TAG=v1.2.3")
	tagOutput, err := tagCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make release-tag failed: %v\n%s", err, tagOutput)
	}
	if !strings.Contains(string(tagOutput), "v1.2.3") {
		t.Fatalf("make release-tag output = %q, want v1.2.3", tagOutput)
	}
	if _, err := os.Stat(prereqMarker); !os.IsNotExist(err) {
		t.Fatalf("release-tag ran GO_MK_PREREQS unexpectedly: stat err = %v", err)
	}

	compileCmd := exec.Command(makeBin, "--no-print-directory", "release-compile")
	compileCmd.Dir = fixture.workDir
	compileEnv := relProcCgoCommandEnv(fixture)
	compileCmd.Env = append(
		compileEnv,
		"RELEASE_STAGE=",
		"RELEASE_PLATFORMS=linux/amd64",
		"GO_MK_CGO_DEPS=",
	)
	compileOutput, err := compileCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make release-compile failed: %v\n%s", err, compileOutput)
	}
	if got := relProcReadFile(t, prereqMarker); got != "ran\n" {
		t.Fatalf("release-compile prereq marker = %q, want ran", got)
	}
	binaryPath := filepath.Join(fixture.workDir, "dist", "consumer_linux_amd64", "consumer")
	if _, err := os.Stat(binaryPath); err != nil {
		t.Fatalf("stat compiled consumer: %v", err)
	}
}
