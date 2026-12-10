package gomakecmd

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"goodkind.io/go-makefile/selfupdate"
)

// TestLogDir exposes the configured log directory to integration tests.
const TestLogDir = logDir

var (
	TestAsExitError                      = asExitError
	TestBuiltTestEngine                  = builtTestEngine
	TestCaptureNoticeStaticcheckFindings = captureNoticeStaticcheckFindings
	TestCaptureStderr                    = captureStderr
	TestChdir                            = chdir
	TestCompareGoVersions                = compareGoVersions
	TestDropPathsUnderNestedWorktrees    = dropPathsUnderNestedWorktrees
	TestGitListSubmodules                = gitListSubmodules
	TestGolangciCacheUsable              = golangciCacheUsable
	TestIsTruthy                         = isTruthy
	TestLoggedGitOutput                  = loggedGitOutput
	TestNestedWorktreeRoots              = nestedWorktreeRoots
	TestPathInAnyRoot                    = pathInAnyRoot
	TestPrepareSubmodulesForOutputs      = prepareSubmodulesForOutputs
	TestRepoRootForTest                  = repoRootForTest
	TestResolveEngineBinary              = resolveEngineBinary
	TestRunGolangciCacheSaveDecision     = runGolangciCacheSaveDecision
	TestTestProcessEnvironment           = testProcessEnvironment
)

type CIChangeInputFixture struct {
	ChangedPaths  []string
	SourceFiles   []string
	SubmoduleDirs []string
	WorkspaceDirs []string
	GenerateDirs  []string
}

const CINewBranchBase = zeroSHA

var (
	WorkspaceTriggerDirs = workspaceTriggerDirs
	GenerateInputDirs    = generateInputDirs
)

func DecideCIChange(input CIChangeInputFixture) (bool, string) {
	return decideChanged(ciChangeInputs{
		changedPaths:  input.ChangedPaths,
		sourceFiles:   input.SourceFiles,
		submoduleDirs: input.SubmoduleDirs,
		workspaceDirs: input.WorkspaceDirs,
		generateDirs:  input.GenerateDirs,
	})
}

func VerifyCIProofFixture(client *http.Client, jwksURL string, now time.Time) bool {
	proof := ciProofClient{httpClient: client, jwksURL: jwksURL}

	return proof.valid(currentCIProofEnv(), func() time.Time { return now })
}

func RunBuildGateWithFixture(
	client *http.Client,
	jwksURL string,
	now time.Time,
	stdout func(string),
) int {
	return runBuildGateWith(VerifyCIProofFixture(client, jwksURL, now), stdout)
}

// IsolatedTestEnvironment configures the environment for command fixtures.
func IsolatedTestEnvironment(root string, overrides map[string]string) []string {
	values := map[string]string{
		"PATH":                os.Getenv("PATH"),
		"HOME":                root,
		"XDG_CONFIG_HOME":     filepath.Join(root, "config"),
		"XDG_CACHE_HOME":      filepath.Join(root, "cache"),
		"GIT_CONFIG_GLOBAL":   filepath.Join(root, "gitconfig"),
		"GIT_CONFIG_SYSTEM":   os.DevNull,
		"GIT_AUTHOR_NAME":     "CI fixture",
		"GIT_AUTHOR_EMAIL":    "ci-fixture@example.invalid",
		"GIT_COMMITTER_NAME":  "CI fixture",
		"GIT_COMMITTER_EMAIL": "ci-fixture@example.invalid",
		"GOPATH":              filepath.Join(root, "go-path"),
		"GOCACHE":             filepath.Join(root, "go-build"),
		"GOMODCACHE":          filepath.Join(root, "go-mod"),
		"GOENV":               "off",
		"GOFLAGS":             "-modcacherw",
		"GOTOOLCHAIN":         "local",
		"CGO_ENABLED":         "0",
	}

	for key, value := range overrides {
		values[key] = value
	}

	environment := make([]string, 0, len(values))
	for key, value := range values {
		environment = append(environment, key+"="+value)
	}

	return environment
}

type ScaffoldContext = scaffoldContext

const CICgoInputDefault = ciCgoInputDefault

var LeadingSpaceCount = leadingSpaceCount

var (
	ReadModulePath              = readModulePath
	ConsumerBootstrap           = consumerBootstrapMk
	ReconcileBootstrap          = reconcileBootstrapMk
	ReconcileGoModTools         = reconcileGoModTools
	ReconcileReleaseWorkflow    = reconcileReleaseWorkflow
	ReconcileCIWorkflow         = reconcileCIWorkflow
	ScaffoldTrackedFiles        = configuredScaffoldTrackedFiles
	ScaffoldGitignoreEntries    = scaffoldGitignoreEntries
	ScaffoldManagedTools        = goMakefileManagedTools
	TestRepositoryRoot          = testRepoRoot
	ReadFixtureFile             = mustReadFile
	MakeFixtureDirectory        = mustMkdirAll
	WriteScaffoldFixtureFile    = writeScaffoldTestFile
	AssertFixtureFileText       = assertFileText
	InitializeFixtureRepository = initGitRepo
	CrossCompilerEnvironment    = crossCompilerEnv
	BuildPlatformEnvironment    = buildPlatformEnv
	CgoPrefixForTarget          = cgoPrefixForTarget
	ProvisionCgoDeps            = provisionCgoDeps
	SignDarwinWithRetry         = signDarwinWithRetry
	DirWritable                 = dirWritable
)

const (
	DarwinSignAttempts   = defaultDarwinSignAttempts
	DarwinSignRetryDelay = defaultDarwinRetryDelay
)

func RunScaffoldFixture(
	modulePath string,
	forceLibrary bool,
	forceBinary bool,
	yes bool,
	stdout io.Writer,
	stderr io.Writer,
) error {
	return runScaffold(scaffoldOptions{
		modulePath:   modulePath,
		forceLibrary: forceLibrary,
		forceBinary:  forceBinary,
		yes:          yes,
		stdout:       stdout,
		stderr:       stderr,
	})
}

type InstallBin struct {
	Name    string
	MainPkg string
	Dir     string
}

func ParseInstallBins(text, binary, mainPkg, installDir string) ([]InstallBin, error) {
	bins, err := parseInstallBins(text, binary, mainPkg, installDir)
	if err != nil {
		return nil, err
	}

	parsed := make([]InstallBin, 0, len(bins))
	for _, bin := range bins {
		parsed = append(parsed, InstallBin{Name: bin.name, MainPkg: bin.mainPkg, Dir: bin.dir})
	}

	return parsed, nil
}

func InstallPreparedBinaries() error {
	cfg, err := loadInstallConfig()
	if err != nil {
		return err
	}

	return installAll(cfg)
}

func initGitRepo(t *testing.T, repoDir string) {
	t.Helper()
	command := exec.Command("git", "init", "-q")
	command.Dir = repoDir
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git init failed: %v\noutput:\n%s", err, string(output))
	}
}

func assertFileText(t *testing.T, filePath string, expectedText string) {
	t.Helper()
	if actualText := mustReadFile(t, filePath); actualText != expectedText {
		t.Fatalf("%s changed unexpectedly\nwant:\n%s\ngot:\n%s", filePath, expectedText, actualText)
	}
}

func mustReadFile(t *testing.T, filePath string) string {
	t.Helper()
	contents, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read %s: %v", filePath, err)
	}

	return string(contents)
}

func writeScaffoldTestFile(t *testing.T, filePath string, contents string) {
	t.Helper()
	if err := os.WriteFile(filePath, []byte(contents), 0o644); err != nil {
		t.Fatalf("write %s: %v", filePath, err)
	}
}

func mustMkdirAll(t *testing.T, directoryPath string) {
	t.Helper()
	if err := os.MkdirAll(directoryPath, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", directoryPath, err)
	}
}

func testRepoRoot(t *testing.T) string {
	t.Helper()

	return filepath.Clean(filepath.Join(filepath.Dir(testFilePath(t)), "..", ".."))
}

func testFilePath(t *testing.T) string {
	t.Helper()
	_, filePath, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}

	return filePath
}

// WriteFixtureFile creates a file and its parent directories for a test.
var WriteFixtureFile = writeFile

// writeFile creates path with content, creating parent directories as
// needed. Tests use it to drop placeholder .git files and stub .go files
// into a temp tree.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
}

const (
	TestMakeDirectory           = makeDir
	TestGolangciCacheDirectory  = golangciCacheDirName
	TestStaticcheckFlagsEnv     = staticcheckFlagsEnv
	TestStaticcheckTestFlagsEnv = staticcheckTestFlagsEnv
)

var (
	TestExtractFindings           = extractFindings
	TestGoFindingPattern          = goFindingPattern
	TestLintEnvironment           = lintEnv
	TestOutOfTreeNotice           = outOfTreeNotice
	TestRunLintTools              = runLintTools
	TestToolFailedWithoutFindings = toolFailedWithoutFindings
)

// repoRootForTest resolves the engine checkout so a test can invoke a script by
// its committed path regardless of the temp working directory.
func repoRootForTest(t *testing.T) string {
	t.Helper()
	output, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	return strings.TrimSpace(string(output))
}

var (
	testEngineOnce sync.Once
	testEnginePath string
	testEngineErr  error
)

// BuiltTestEngine gives external command fixtures the cached real engine.
var BuiltTestEngine = builtTestEngine

// SeedTestEngine installs the shared test engine in a consumer's cache.
var SeedTestEngine = seedTestEngine

func builtTestEngine(t *testing.T) string {
	t.Helper()
	testEngineOnce.Do(func() {
		root := repoRootForTest(t)
		dir, err := os.MkdirTemp("", "go-mk-test-engine.")
		if err != nil {
			testEngineErr = err

			return
		}

		testEnginePath = filepath.Join(dir, "go-mk")
		cmd := exec.Command("go", "build", "-o", testEnginePath, "./cmd/go-mk")
		cmd.Dir = root
		if output, err := cmd.CombinedOutput(); err != nil {
			testEngineErr = fmt.Errorf("go build: %w\n%s", err, output)
		}
	})
	if testEngineErr != nil {
		t.Fatalf("build go-mk for tests: %v", testEngineErr)
	}

	return testEnginePath
}

func seedTestEngine(t *testing.T, dir string) {
	t.Helper()
	dest := filepath.Join(dir, ".make", "go-mk")
	if _, err := os.Stat(dest); err == nil {
		return
	}

	if err := copyFile(builtTestEngine(t), dest); err != nil {
		t.Fatalf("seed go-mk: %v", err)
	}
}

func copyFile(source string, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}

	in, err := os.Open(source)
	if err != nil {
		return err
	}

	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}

	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}

	if closeErr != nil {
		return closeErr
	}

	return os.Chmod(dest, 0o755)
}

// testProcessEnvironment builds a complete environment for a spawned make or
// helper by allow-list, naming what the child needs rather than inheriting
// everything and clearing what it must not see.
//
// The inherit-and-clear shape this replaces leaked MAKEFLAGS. This repo's own
// Makefile runs its sub-makes with GO_MK_DEV_DIR="$(CURDIR)" as a make
// command-line variable, make propagates command-line variables to every
// descendant through MAKEFLAGS, and there they OVERRIDE the environment. So
// under `make test` an explicit GO_MK_DEV_DIR= was silently undone for any
// make a test spawned, and four tests measured dev-dir mode instead of the
// path they named: nothing was fetched, request counts read as 0, and a timing
// bound passed in 46ms. They passed locally and failed only in CI.
//
// Clearing MAKEFLAGS by name would fix that one variable. Building the
// environment from scratch fixes the class, because the next ambient variable
// that would change behavior is absent by default instead of leaking until
// someone notices. A variable the child genuinely needs is named here, and a
// missing one surfaces as a loud failure rather than a quiet false pass.
func testProcessEnvironment(overrides map[string]string) []string {
	// PATH finds make, bash, curl, tar, mktemp and awk. HOME and TMPDIR are
	// used for scratch space. Nothing else is required by either child.
	allowed := map[string]string{
		"PATH":   os.Getenv("PATH"),
		"HOME":   os.Getenv("HOME"),
		"TMPDIR": os.Getenv("TMPDIR"),
	}

	for key, value := range overrides {
		allowed[key] = value
	}

	environment := make([]string, 0, len(allowed))
	for key, value := range allowed {
		environment = append(environment, key+"="+value)
	}

	return environment
}

func asExitError(err error, target **exec.ExitError) bool {
	exitErr, ok := err.(*exec.ExitError)
	if ok {
		*target = exitErr
	}

	return ok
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

var (
	CopyFixtureFile         = copyFile
	FixtureEnvironmentValue = envValue
	TestProvisionLockDir    = provisionLockDir
)

const TestDefaultReleasePlatforms = defaultReleasePlatforms

type (
	TestCgoListPackage      = cgoListPackage
	TestPlatformCgoPresence = platformCgoPresence
	TestPlatformListPackage = platformListPackage
)

var (
	TestAssertFileText             = assertFileText
	TestCgoDisabled                = cgoDisabled
	TestCgoOptionalAllowlist       = cgoOptionalAllowlist
	TestCgoRequiringPackages       = cgoRequiringPackages
	TestCgoStubTargets             = cgoStubTargets
	TestCheckCgoStub               = checkCgoStub
	TestCheckReleaseCgoStub        = checkReleaseCgoStub
	TestConfiguredBaselineFiles    = configuredBaselineFiles
	TestDecodeGoListPackages       = decodeGoListPackages
	TestFilterCgoRequiringPackages = filterCgoRequiringPackages
	TestFlagPlatformSplitPackages  = flagPlatformSplitPackages
	TestGateStep                   = gateStep
	TestPlatformListEnv            = platformListEnv
	TestPlatformStubAllowlist      = platformStubAllowlist
	TestPlatformStubPlatforms      = platformStubPlatforms
	TestRecordPlatformPresence     = recordPlatformPresence
	TestRunGateAndPrint            = runGateAndPrint
	TestRunNotice                  = runNotice
	TestRunOneGate                 = runOneGate
)

func PlatformCgoPresenceForTest(withCgo, withoutCgo bool) *TestPlatformCgoPresence {
	return &platformCgoPresence{withCgo: withCgo, withoutCgo: withoutCgo}
}

func PlatformHasCgoForTest(presence *TestPlatformCgoPresence) bool {
	return presence != nil && presence.withCgo
}

func SetGateCollectionForTest(active bool) {
	gateCollecting = active
}

func chdir(t *testing.T, directory string) {
	t.Helper()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Chdir(directory); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := os.Chdir(previous); err != nil {
			t.Fatalf("restore working directory: %v", err)
		}
	})
}

func captureStderr(
	t *testing.T,
	action func(),
) string {
	t.Helper()
	previous := os.Stderr
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	writerClosed := false
	defer func() {
		os.Stderr = previous
		if !writerClosed {
			_ = writer.Close()
		}

		_ = reader.Close()
	}()
	os.Stderr = writer
	action()
	os.Stderr = previous
	closeErr := writer.Close()
	writerClosed = true
	if closeErr != nil {
		t.Fatal(closeErr)
	}

	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}

	return string(output)
}

// TestPlatformTarget represents one selected Go platform.
type TestPlatformTarget = platformTarget

// PlatformTargetForTest constructs a platform for host and cross-build cases.
func PlatformTargetForTest(goos, goarch string) TestPlatformTarget {
	return platformTarget{goos: goos, goarch: goarch}
}

// PlatformOSForTest returns the target operating system.
func PlatformOSForTest(target TestPlatformTarget) string {
	return target.goos
}

// ActivePlatformForTest returns the platform selected for the current pass.
func ActivePlatformForTest() TestPlatformTarget {
	return activePlatform
}

// SetActivePlatformForTest selects the platform for an environment test.
func SetActivePlatformForTest(target TestPlatformTarget) {
	activePlatform = target
}

var (
	TestPlatformMatrix                      = platformMatrix
	TestRunAcrossPlatforms                  = runAcrossPlatforms
	TestCacheManifestOutputDelimiterFor     = cacheManifestOutputDelimiterFor
	TestCacheManifestValuesContainDelimiter = cacheManifestValuesContainDelimiter
	TestCacheManifestHashesForPaths         = cacheManifestHashesForPaths
)

const (
	TestExecutableManifestLabel      = executableManifestLabel
	TestCacheManifestOutputDelimiter = cacheManifestOutputDelimiter
)

// RunningExecutableHashForTest returns the engine identifier and its content digest.
func RunningExecutableHashForTest() (string, string, error) {
	result, err := runningExecutableHash()

	return result.path, result.digest, err
}

// CgoCacheCompilerForTest returns the compiler's target and version.
func CgoCacheCompilerForTest(command string) (bool, string, string) {
	result := cgoCacheCompilerFingerprint(command)

	return result.available, result.dumpMachine, result.versionLine
}

const TestGolangciCacheDirName = golangciCacheDirName

var (
	TestDecodeReuseSourceFiles = decodeReuseSourceFiles
	TestNormalizeLdflags       = normalizeLdflags
)

const TestReuseStampFile = reuseStampFile

var RegisterSelfUpdateForTest = registerSelfUpdateCommandWith

func SelfUpdateExitStatusForTest() int {
	return recordedExit
}

func InstallDarwinSelfUpdateServiceForTest(
	programPath string,
	plistPath string,
	logPath string,
	environment []string,
	install func(selfupdate.LaunchdServiceOptions) error,
) error {
	var options selfUpdateInstallServiceOptions
	options.programPath = programPath
	options.plistPath = plistPath
	options.logPath = logPath
	options.env = environment

	return installSelfUpdateService(options, string(selfUpdateServicePlatformDarwin), install, nil)
}
