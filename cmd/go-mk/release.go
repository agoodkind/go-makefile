// release orchestration for go-mk. It cross-compiles the binary for each
// configured platform with CGO disabled, signs and notarizes the darwin
// binaries with anchore/quill (invoked as a process), writes tar.gz archives
// and a sha256 checksums file with the standard library, and publishes a GitHub
// release with gh, which creates the release tag. It replaces the previous GoReleaser
// plus shell pipeline so the whole release flow lives in one Go command with no
// shell script. It owns process execution and file I/O; process boundaries emit
// a structured slog event and return the raw error for the caller to surface.
package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

// defaultReleasePlatforms is the os/arch matrix built when RELEASE_PLATFORMS is
// unset. CGO is disabled, so darwin binaries cross-compile from any host.
const defaultReleasePlatforms = "darwin/amd64 darwin/arm64 linux/amd64 linux/arm64"

const (
	defaultDarwinSignAttempts = 3
	defaultDarwinRetryDelay   = 10 * time.Second
)

var (
	releaseRunProcess       = runProcess
	releaseSleep            = time.Sleep
	darwinSignAttempts      = defaultDarwinSignAttempts
	darwinSignRetryInterval = defaultDarwinRetryDelay
)

// runRelease loads the release configuration and runs the requested stage. The
// matrix workflow drives four stages: tag computes one shared tag, compile runs
// per native runner (one platform, cgo honored, no signing) and uploads the
// raw binary, package downloads a compiled binary and signs, notarizes, and
// archives it, and publish collects every uploaded archive into the GitHub
// release. An empty stage keeps the single-runner all-in-one pipeline for a
// pure-Go consumer that does not need the matrix. Any other value is an error,
// so a stray or version-skewed stage name fails safe instead of falling through
// to the publishing all-in-one path. It returns the process exit code.
func runRelease() int {
	return statusFromError(newReleaseRunner().RunConfiguredStage(loadReleaseConfig))
}

func newReleaseRunner() *release.Runner {
	return release.New(
		checkReleaseCgoStub,
		provisionCgoDeps,
		buildPlatformEnv,
		resolveQuill,
		signAndNotarizeDarwinBinary,
		runProcess,
		writeStdout,
	)
}

func loadReleaseConfig() (releaseconfig.Config, error) {
	return releaseconfig.Load(gitOutput, declaredPlatforms)
}

// cgoDepsTarget is the make target that provisions the external C libraries a
// consumer declares through GO_MK_CGO_DEPS.
const cgoDepsTarget = "go-mk-cgo-deps"

// cgoCacheStampFile records the manifest key that produced the restored cgo
// dependency prefix.
const cgoCacheStampFile = ".go-mk-cgo-cache-key"

// cgoPrefixForTarget returns the absolute per-target install prefix for
// provisioned cgo dependencies, keyed by os/arch so a darwin cross build and a
// linux native build never share artifacts. It mirrors the GO_MK_CGO_PREFIX
// default in go.mk (whose empty-tuple case falls back to the host os/arch;
// this function always receives an explicit tuple) and is the single source of
// truth the make hook is given.
func cgoPrefixForTarget(workDir, osName, arch string) string {
	return filepath.Join(workDir, ".make", "cgo", osName+"-"+arch)
}

// provisionCgoDeps runs the make cgo-deps hook for one build target and returns
// the pkg-config directory under that target's prefix. An empty GO_MK_CGO_DEPS is
// a complete no-op: it starts no process and returns an empty path, so the build
// environment is left unchanged.
func provisionCgoDeps(osName, arch string) (string, error) {
	if strings.TrimSpace(os.Getenv("GO_MK_CGO_DEPS")) == "" {
		return "", nil
	}

	workDir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	prefix := cgoPrefixForTarget(workDir, osName, arch)
	pkgConfigDir := filepath.Join(prefix, "lib", "pkgconfig")
	cacheKey := strings.TrimSpace(os.Getenv("GO_MK_CGO_CACHE_KEY"))
	if cgoDepsCacheRestored(prefix, pkgConfigDir, cacheKey) {
		slog.Info(
			"release skip cgo deps from restored cache",
			slog.String("goos", osName),
			slog.String("goarch", arch),
		)
		return pkgConfigDir, nil
	}

	slog.Info(
		"release provision cgo deps",
		slog.String("goos", osName),
		slog.String("goarch", arch),
	)
	env := []string{
		"GO_MK_TARGET_GOOS=" + osName,
		"GO_MK_TARGET_GOARCH=" + arch,
		"GO_MK_CGO_PREFIX=" + prefix,
	}
	// The dep build (for example a static darwin pcre2) needs the same cross
	// compiler as the target build, supplied per-target rather than globally.
	env = append(env, crossCompilerEnv()...)
	if err := releaseRunProcess("make", []string{cgoDepsTarget}, env); err != nil {
		return "", err
	}

	if err := writeCgoDepsCacheStamp(prefix, cacheKey); err != nil {
		return "", err
	}

	return pkgConfigDir, nil
}

func cgoDepsCacheRestored(prefix, pkgConfigDir, cacheKey string) bool {
	if strings.TrimSpace(os.Getenv("GO_MK_CGO_CACHE_HIT")) != "true" {
		return false
	}

	if cacheKey == "" {
		return false
	}

	stamp, err := os.ReadFile(filepath.Join(prefix, cgoCacheStampFile))
	if err != nil {
		return false
	}

	// Trim surrounding whitespace so a stamp with a trailing newline (for
	// example one rewritten by a shell script) still compares equal and does
	// not force an unnecessary cold rebuild.
	if strings.TrimSpace(string(stamp)) != cacheKey {
		return false
	}

	info, err := os.Stat(pkgConfigDir)

	return err == nil && info.IsDir()
}

func writeCgoDepsCacheStamp(prefix, cacheKey string) error {
	slog.Info("release write cgo deps cache stamp", slog.String("prefix", prefix))
	if cacheKey == "" {
		return nil
	}

	info, err := os.Stat(prefix)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}

		return err
	}

	if !info.IsDir() {
		return nil
	}

	return os.WriteFile(filepath.Join(prefix, cgoCacheStampFile), []byte(cacheKey), 0o644)
}

// crossCompilerEnv returns the CC/CXX the workflow supplies for a cross build
// through GO_MK_CC and GO_MK_CXX. A darwin cross build sets them to the osxcross
// compiler; a native build leaves them empty and inherits the host toolchain.
// They are kept out of the global environment on purpose, so a host-tool build
// in the same job (the go-mk binary itself, quill) is never compiled with the
// target's cross compiler; only the target build and its cgo-dep provisioning
// receive them.
func crossCompilerEnv() []string {
	env := make([]string, 0, 2)
	if cc := strings.TrimSpace(os.Getenv(lint.CompilerOverrideEnv)); cc != "" {
		env = append(env, "CC="+cc)
	}

	if cxx := strings.TrimSpace(os.Getenv("GO_MK_CXX")); cxx != "" {
		env = append(env, "CXX="+cxx)
	}

	return env
}

// buildPlatformEnv returns the environment for a `go build` of one os/arch
// target. It applies the cross compiler for a cross build, and when pkgConfigDir
// is non-empty it prepends that per-target pkg-config directory to any inherited
// PKG_CONFIG_PATH so a consumer's `#cgo pkg-config` resolves a provisioned cgo
// dependency. An empty pkgConfigDir and no cross compiler leave the environment
// untouched, which keeps a pure-Go release byte-identical.
func buildPlatformEnv(osName, arch, pkgConfigDir, inheritedPkgConfigPath string) []string {
	env := []string{"CGO_ENABLED=" + cgoEnabledValue(), "GOOS=" + osName, "GOARCH=" + arch}
	env = append(env, crossCompilerEnv()...)
	if pkgConfigDir == "" {
		return env
	}

	pkgConfigPath := pkgConfigDir
	if strings.TrimSpace(inheritedPkgConfigPath) != "" {
		pkgConfigPath = pkgConfigDir + string(os.PathListSeparator) + inheritedPkgConfigPath
	}

	return append(env, "PKG_CONFIG_PATH="+pkgConfigPath)
}

// cgoEnabledValue returns the CGO_ENABLED value for release builds, defaulting
// to "0" so a pure-Go consumer keeps reproducible cross-compiles. A consumer
// with a cgo dependency sets CGO_ENABLED=1 in the build job, where the native
// runner and the system libraries the workflow installed make cgo compilation
// possible.
func cgoEnabledValue() string {
	return releaseconfig.CGOEnabledValue()
}

func signAndNotarizeDarwinBinary(quill string, bin string, entitlements string) error {
	args := []string{"sign-and-notarize", bin, "-vv"}
	if entitlements != "" {
		args = append(args, "--entitlements", entitlements)
	}

	var lastErr error

	for attempt := 1; attempt <= darwinSignAttempts; attempt++ {
		err := releaseRunProcess(quill, args, nil)
		if err == nil {
			return nil
		}

		lastErr = err
		if attempt == darwinSignAttempts {
			break
		}

		slog.Warn(
			"release darwin sign-and-notarize failed; retrying",
			slog.Int("attempt", attempt),
			slog.Int("max_attempts", darwinSignAttempts),
			slog.String("bin", bin),
			slog.Any("err", err),
		)
		releaseSleep(darwinSignRetryInterval)
	}

	return lastErr
}

// resolveQuill returns the quill executable path, preferring PATH and falling
// back to the Go install bin directory where `go install` places it.
func resolveQuill() (string, error) {
	if path, err := exec.LookPath("quill"); err == nil {
		return path, nil
	}

	gopath, err := goEnvPath("GOPATH")
	if err != nil {
		return "", err
	}

	candidate := filepath.Join(gopath, "bin", "quill")
	if _, statErr := os.Stat(candidate); statErr != nil {
		return "", fmt.Errorf("release: quill not found on PATH or in %s", candidate)
	}

	return candidate, nil
}

// runProcess runs name with args, streaming stdout and stderr, with extraEnv
// appended to the inherited environment. It is a process boundary, so it emits
// a structured slog event and returns the raw command error.
func runProcess(name string, args []string, extraEnv []string) error {
	slog.Info("release run process", slog.String("command", name), slog.Int("args", len(args)))
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}

	return cmd.Run()
}

// gitOutput returns the trimmed stdout of a git command. It is a process
// boundary, so it emits a structured slog event.
func gitOutput(args ...string) (string, error) {
	return loggedGitOutput("release git", args...)
}

func loggedGitOutput(message string, args ...string) (string, error) {
	slog.Info(message, slog.Int("args", len(args)))
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}
