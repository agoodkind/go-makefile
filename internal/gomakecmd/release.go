// release orchestration for go-mk. It cross-compiles the binary for each
// configured platform with CGO disabled, signs and notarizes the darwin
// binaries with anchore/quill (invoked as a process), writes tar.gz archives
// and a sha256 checksums file with the standard library, and publishes a GitHub
// release through the GitHub REST API, which creates the release tag. It
// replaces the previous GoReleaser plus shell pipeline so the whole release
// flow lives in one Go command with no shell script. It owns process execution
// and file I/O; process boundaries emit a structured slog event and return the
// raw error for the caller to surface.

package gomakecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"goodkind.io/go-makefile/internal/cioutput"
	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
	"goodkind.io/go-makefile/internal/releaseverify"
)

const (
	errMissingQuill         sentinelError = "cannot locate quill"
	errDarwinIdentityVerify sentinelError = "darwin signing identifier verification failed"

	// defaultReleasePlatforms is the os/arch matrix built when RELEASE_PLATFORMS is
	// unset. CGO is disabled, so darwin binaries cross-compile from any host.
	defaultReleasePlatforms   = "darwin/amd64 darwin/arm64 linux/amd64 linux/arm64"
	defaultDarwinSignAttempts = 3
	defaultDarwinRetryDelay   = 10 * time.Second

	// cgoDepsTarget is the make target that provisions the external C libraries a
	// consumer declares through GO_MK_CGO_DEPS.
	cgoDepsTarget = "go-mk-cgo-deps"
	// cgoCacheStampFile records the manifest key that produced the restored cgo
	// dependency prefix.
	cgoCacheStampFile     = ".go-mk-cgo-cache-key"
	crossCompilerEnvExtra = 2

	appleEnvPrefix      = "APPLE_"
	githubWorkspaceEnv  = "GITHUB_WORKSPACE"
	gitMetadataEntry    = ".git"
	releaseDetectPrefix = "releases="
	cgoDepsEnv          = "GO_MK_CGO_DEPS"
	cgoCacheKeyEnv      = "GO_MK_CGO_CACHE_KEY"
	cgoCacheHitEnv      = "GO_MK_CGO_CACHE_HIT"
	crossCXXOverrideEnv = "GO_MK_CXX"
	releaseBinariesEnv       = "RELEASE_BINARIES"
	quillSignP12Env          = "QUILL_SIGN_P12"
	requireDarwinCodesignEnv = "REQUIRE_DARWIN_CODESIGN"
	quillVersionEnv          = "QUILL_VERSION"
	defaultQuillVersion      = "v0.7.1"
	quillModulePath          = "github.com/anchore/quill/cmd/quill"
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

func runReleaseStage(stage string) int {
	cfg, err := loadReleaseConfig()
	if err != nil {
		return statusFromError(err)
	}

	return statusFromError(newReleaseRunner().Run(stage, cfg))
}

func runReleaseTag() int {
	return runReleaseStage("tag")
}

func runReleaseCompile() int {
	return runReleaseStage("compile")
}

func runReleaseSign() int {
	return runReleaseStage("sign")
}

func runReleasePackage() int {
	return runReleaseStage("package")
}

func runInstallQuill() int {
	return statusFromError(installQuillIfNeeded(os.Getenv, goEnvPath, runProcess))
}

func installQuillIfNeeded(
	getenv func(string) string,
	readGoEnv func(string) (string, error),
	run func(string, []string, []string) error,
) error {
	signP12 := strings.TrimSpace(getenv(quillSignP12Env))
	requireSign := strings.TrimSpace(getenv(requireDarwinCodesignEnv)) == envTrueValue
	if signP12 == "" && !requireSign {
		slog.Info("install quill skipped: QUILL_SIGN_P12 unset")

		return nil
	}

	gopath, err := readGoEnv("GOPATH")
	if err != nil {
		return err
	}

	candidate := filepath.Join(gopath, "bin", "quill")
	if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
		slog.Info("install quill skipped: cached binary present", slog.String("path", candidate))

		return nil
	}

	version := strings.TrimSpace(getenv(quillVersionEnv))
	if version == "" {
		version = defaultQuillVersion
	}

	return run(
		"go",
		[]string{"install", quillModulePath + "@" + version},
		[]string{"GOFLAGS="},
	)
}

func runReleaseDMG() int {
	return statusFromError(release.DiskImages(context.Background(), runDiskTool))
}

func runDiskTool(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = os.Stderr
	cmd.Env = slices.DeleteFunc(
		os.Environ(),
		func(value string) bool {
			return strings.HasPrefix(value, appleEnvPrefix)
		},
	)

	slog.InfoContext(ctx, "run disk image tool", "tool", name, "operation", args[0])

	data, err := cmd.Output()
	if err != nil {
		return nil, recordOperationError(name+" "+args[0], err)
	}

	return data, nil
}

func runReleasePublish() int {
	return runReleaseStage("publish")
}

func runReleaseVerify() int {
	if strings.TrimSpace(os.Getenv(releaseBinariesEnv)) == "" {
		slog.Info("release verify skipped: RELEASE_BINARIES unset")

		return 0
	}

	cfg, err := loadReleaseConfig()
	if err != nil {
		return statusFromError(err)
	}

	verifyCfg := releaseverify.VerifyConfigFromEnv(
		strings.Fields(cfg.AssetNames()),
		cfg.ChecksumsFileName(),
	)
	err = releaseverify.VerifyBinaries(context.Background(), verifyCfg, os.Stdout, os.Stderr)

	return statusFromError(err)
}

func runCIReleaseDetect() int {
	return statusFromError(detectCIReleaseConfiguration())
}

func detectCIReleaseConfiguration() error {
	workflowPath := filepath.Join(ciReleaseWorkspaceRoot(), releaseWorkflowPath)
	releases := fileExists(workflowPath) && !releaseconfig.IsLibraryMode()
	line := releaseDetectPrefix + strconv.FormatBool(releases) + "\n"
	writeStdout(line)

	outputPath := strings.TrimSpace(os.Getenv(lint.GitHubOutputEnv))
	if outputPath == "" {
		return nil
	}

	return recordOperationError("write release detection output", cioutput.Write(outputPath, line))
}

func ciReleaseWorkspaceRoot() string {
	if workspace := strings.TrimSpace(os.Getenv(githubWorkspaceEnv)); workspace != "" {
		return workspace
	}

	startDir, err := os.Getwd()
	if err != nil {
		return "."
	}

	if gitRoot := findGitRoot(startDir); gitRoot != "" {
		return gitRoot
	}

	return startDir
}

func findGitRoot(startDir string) string {
	current := filepath.Clean(startDir)

	for {
		if _, err := os.Stat(filepath.Join(current, gitMetadataEntry)); err == nil {
			return current
		}

		parent := filepath.Dir(current)
		if parent == current {
			return ""
		}

		current = parent
	}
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
	config, err := releaseconfig.Load(gitOutput, declaredPlatforms)

	return config, recordOperationError("load release configuration", err)
}

// cgoPrefixForTarget returns the absolute per-target install prefix for
// provisioned cgo dependencies, keyed by os/arch so a darwin cross build and a
// linux native build never share artifacts. It mirrors the GO_MK_CGO_PREFIX
// default in go.mk (whose empty-tuple case falls back to the host os/arch;
// this function always receives an explicit tuple) and is the single source of
// truth the make hook is given.
func cgoPrefixForTarget(workDir, osName, arch string) string {
	dir := strings.TrimSpace(os.Getenv(goMKDirEnv))
	if dir == "" {
		dir = defaultGoMKDir
	}

	return filepath.Join(workDir, dir, "cgo", osName+"-"+arch)
}

// provisionCgoDeps runs the cgo dependency hook for one build target.
// It returns the target prefix for pkg-config. An empty GO_MK_CGO_DEPS
// skips provisioning and returns an empty path.
func provisionCgoDeps(osName, arch string) (string, error) {
	if strings.TrimSpace(os.Getenv(cgoDepsEnv)) == "" {
		return "", nil
	}

	workDir, err := os.Getwd()
	if err != nil {
		return "", recordOperationError("resolve cgo dependency directory", err)
	}

	prefix := cgoPrefixForTarget(workDir, osName, arch)
	pkgConfigDir := filepath.Join(prefix, "lib", "pkgconfig")

	cacheKey := strings.TrimSpace(os.Getenv(cgoCacheKeyEnv))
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

	env := slices.Concat(
		[]string{
			"GO_MK_TARGET_GOOS=" + osName,
			"GO_MK_TARGET_GOARCH=" + arch,
			"GO_MK_CGO_PREFIX=" + prefix,
		},
		crossCompilerEnv(),
	)
	if err := runProcess("make", []string{cgoDepsTarget}, env); err != nil {
		return "", err
	}

	if err := writeCgoDepsCacheStamp(prefix, cacheKey); err != nil {
		return "", err
	}

	return pkgConfigDir, nil
}

func cgoDepsCacheRestored(prefix, pkgConfigDir, cacheKey string) bool {
	if strings.TrimSpace(os.Getenv(cgoCacheHitEnv)) != envTrueValue {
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

		return recordOperationError("inspect cgo dependency prefix", err)
	}

	if !info.IsDir() {
		return nil
	}

	return writeConfinedFile(filepath.Join(prefix, cgoCacheStampFile), []byte(cacheKey))
}

// crossCompilerEnv returns the CC/CXX the workflow supplies for a cross build
// through GO_MK_CC and GO_MK_CXX. A darwin cross build sets them to the
// osxcross
// compiler; a native build leaves them empty and inherits the host toolchain.
// They are kept out of the global environment on purpose, so a host-tool build
// in the same job (the go-mk binary itself, quill) is never compiled with the
// target's cross compiler; only the target build and its cgo-dep provisioning
// receive them.
func crossCompilerEnv() []string {
	env := make([]string, 0, crossCompilerEnvExtra)
	if cc := strings.TrimSpace(os.Getenv(lint.CompilerOverrideEnv)); cc != "" {
		env = append(env, "CC="+cc)
	}

	if cxx := strings.TrimSpace(os.Getenv(crossCXXOverrideEnv)); cxx != "" {
		env = append(env, "CXX="+cxx)
	}

	return env
}

// buildPlatformEnv returns the environment for a `go build` of one os/arch
// target. It sets the cross compiler for cross builds and prepends a
// supplied per-target directory to PKG_CONFIG_PATH.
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

type quillMachoDetails struct {
	SuperBlob *quillSuperBlobDetails `json:"superBlob"`
}

type quillSuperBlobDetails struct {
	CodeDirectories []quillCodeDirectoryDetails `json:"codeDirectories"`
}

type quillCodeDirectoryDetails struct {
	ID string `json:"id"`
}

func signAndNotarizeDarwinBinary(
	quill string,
	bin string,
	identity string,
	entitlements string,
) error {
	if err := signDarwinWithRetry(
		quill,
		bin,
		identity,
		entitlements,
		runProcess,
		func(delay time.Duration) {
			timer := time.NewTimer(delay)
			<-timer.C
		},
	); err != nil {
		return err
	}

	return verifyDarwinSigningIdentity(quill, bin, identity, runQuillDescribe)
}

func signDarwinWithRetry(
	quill string,
	bin string,
	identity string,
	entitlements string,
	sign func(string, []string, []string) error,
	wait func(time.Duration),
) error {
	args := []string{"sign-and-notarize", bin, "-vv"}
	if identity != "" {
		args = append(args, "--identity", identity)
	}

	if entitlements != "" {
		args = append(args, "--entitlements", entitlements)
	}

	var lastErr error

	for attempt := 1; attempt <= defaultDarwinSignAttempts; attempt++ {
		err := sign(quill, args, nil)
		if err == nil {
			return nil
		}

		lastErr = err

		if attempt == defaultDarwinSignAttempts {
			break
		}

		slog.Warn(
			"release darwin sign-and-notarize failed; retrying",
			slog.Int("attempt", attempt),
			slog.Int("max_attempts", defaultDarwinSignAttempts),
			slog.String("bin", bin),
			slog.Any("err", err),
		)
		wait(defaultDarwinRetryDelay)
	}

	return lastErr
}

func verifyDarwinSigningIdentity(
	quill string,
	bin string,
	expectedIdentity string,
	describe func(string, []string) ([]byte, error),
) error {
	expected := strings.TrimSpace(expectedIdentity)
	if expected == "" {
		return nil
	}

	output, err := describe(quill, []string{"describe", bin, "-o", "json"})
	if err != nil {
		return err
	}

	var machoSlices []quillMachoDetails
	if err := json.Unmarshal(output, &machoSlices); err != nil {
		return recordOperationError("decode quill describe output", err)
	}

	if len(machoSlices) == 0 {
		return commandError{
			kind:    errDarwinIdentityVerify,
			message: fmt.Sprintf("release: quill describe returned zero Mach-O slices for %s", bin),
		}
	}

	for sliceIndex, slice := range machoSlices {
		if slice.SuperBlob == nil || len(slice.SuperBlob.CodeDirectories) == 0 {
			return commandError{
				kind: errDarwinIdentityVerify,
				message: fmt.Sprintf(
					"release: Mach-O slice %d of %s is missing a code directory",
					sliceIndex,
					bin,
				),
			}
		}

		for dirIndex, directory := range slice.SuperBlob.CodeDirectories {
			if directory.ID != expected {
				return commandError{
					kind: errDarwinIdentityVerify,
					message: fmt.Sprintf(
						"release: Mach-O slice %d code directory %d of %s recorded signing identifier %q, want %q",
						sliceIndex,
						dirIndex,
						bin,
						directory.ID,
						expected,
					),
				}
			}
		}
	}

	return nil
}

func runQuillDescribe(quill string, args []string) ([]byte, error) {
	slog.Info("release describe signed darwin binary", slog.String("command", quill))

	output, err := exec.CommandContext(context.Background(), quill, args...).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			slog.Warn(
				"release quill describe failed",
				slog.String("stderr", strings.TrimSpace(string(exitErr.Stderr))),
			)
		}

		return nil, recordOperationError("describe signed darwin binary", err)
	}

	return output, nil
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
		return "", commandError{
			kind:    errMissingQuill,
			message: "release: quill not found on PATH or in " + candidate,
		}
	}

	return candidate, nil
}

// runProcess runs name with args, streaming stdout and stderr, with extraEnv
// appended to the inherited environment. It is a process boundary, so it emits
// a structured slog event and returns the raw command error.
func runProcess(name string, args []string, extraEnv []string) error {
	slog.Info("release run process", slog.String("command", name), slog.Int("args", len(args)))
	cmd := exec.CommandContext(context.Background(), name, args...)
	cmd.Stdout = os.Stdout

	cmd.Stderr = os.Stderr
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}

	return recordOperationError("run release command", cmd.Run())
}

// gitOutput returns the trimmed stdout of a git command. It is a process
// boundary, so it emits a structured slog event.
func gitOutput(args ...string) (string, error) {
	return loggedGitOutput("release git", args...)
}

func loggedGitOutput(message string, args ...string) (string, error) {
	slog.Info(message, slog.Int("args", len(args)))

	out, err := exec.CommandContext(context.Background(), "git", args...).Output()
	if err != nil {
		return "", recordOperationError("run Git for release metadata", err)
	}

	return strings.TrimSpace(string(out)), nil
}
