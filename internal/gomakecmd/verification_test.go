package gomakecmd_test

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"

	"goodkind.io/go-makefile/internal/checkrun"

	"goodkind.io/go-makefile/internal/lint"
)

const (
	govulncheckTestGoCacheEnv            = "GOCACHE"
	govulncheckTestGoModuleCacheEnv      = "GOMODCACHE"
	govulncheckTestGoFlagsEnv            = lint.GoFlagsEnv
	govulncheckTestTelemetryEnv          = "TEST_TELEMETRY_DIR"
	govulncheckTestHomeEnv               = "HOME"
	govulncheckTestConfigHomeEnv         = "XDG_CONFIG_HOME"
	govulncheckTestGoOSEnv               = lint.GoOSEnv
	govulncheckTestGoArchEnv             = lint.GoArchEnv
	govulncheckTestCGOEnv                = lint.CGOEnabledEnv
	govulncheckTestGitGlobalConfigEnv    = "GIT_CONFIG_GLOBAL"
	govulncheckTestGitSystemConfigEnv    = "GIT_CONFIG_SYSTEM"
	govulncheckTestGitAuthorNameEnv      = "GIT_AUTHOR_NAME"
	govulncheckTestGitAuthorEmailEnv     = "GIT_AUTHOR_EMAIL"
	govulncheckTestGitCommitterNameEnv   = "GIT_COMMITTER_NAME"
	govulncheckTestGitCommitterEmailEnv  = "GIT_COMMITTER_EMAIL"
	govulncheckTestLintGatesEnv          = "LINT_GATES"
	govulncheckTestStaticcheckPackageEnv = lint.StaticcheckBuildPackageEnv
	govulncheckTestDatabaseEnv           = "GOVULNDB"
	govulncheckTestTargetsEnv            = checkrun.GovulncheckTargetsEnv
	govulncheckTestGoProxy               = "https://proxy.golang.org"
	govulncheckTestGoSumDB               = "sum.golang.org"
	govulncheckTestAdvisory              = "ADVISORY"
	govulncheckTestInstallationFailure   = "installation failed:"
	govulncheckTestExecutionFailure      = govulncheckTestExecutionFailureText + ":"
	govulncheckTestExitFailure           = "exit status 1"
	govulncheckTestFixtureInstallDir     = "install"
	govulncheckTestFixtureInstallSpec    = "./install"
	govulncheckTestDatabaseFlag          = "-db"
	govulncheckTestPackageTarget         = "./..."
	govulncheckTestDatabaseTargets       = govulncheckTestDatabaseFlag + " %s " + govulncheckTestPackageTarget
	govulncheckTestDatabaseScheme        = "file"
	govulncheckTestGoCommand             = "go"
	govulncheckTestModuleCacheFlag       = "-modcacherw"
	govulncheckTestExecutionFailureText  = "govulncheck execution failed"
	govulncheckTestProxyDisabledOutput   = "module lookup disabled by GOPROXY=off"
	govulncheckTestInstallLogEntry       = `"spec":"` + govulncheckTestFixtureInstallSpec + `"`
)

func TestGovulncheckInstallationFailureIsAdvisory(t *testing.T) {
	t.Parallel()

	dir, env := govulncheckProject(t)
	env[lintTestGovulncheckInstallEnv] = "example.invalid/unavailable/cmd/govulncheck@v0.0.0"
	output := govulncheckCommand(t, dir, env, lintTestGovulncheckBinary)
	govulncheckRequireOutput(
		t,
		output,
		govulncheckTestAdvisory,
		govulncheckTestProxyDisabledOutput,
		govulncheckTestInstallationFailure,
		govulncheckTestExitFailure,
	)
	if strings.Contains(output, govulncheckTestExecutionFailureText) {
		t.Fatalf("installation failure continued to execution:\n%s", output)
	}
}

func TestBuildCheckLeavesGovulncheckStandalone(t *testing.T) {
	t.Parallel()

	dir, env := govulncheckProject(t)
	download := exec.Command(govulncheckTestGoCommand, "mod", "download")
	download.Dir = filepath.Join(gomk.TestRepositoryRoot(t), "staticcheck")
	downloadEnvironment := maps.Clone(env)
	downloadEnvironment[lintTestGoProxyEnv] = govulncheckTestGoProxy
	downloadEnvironment[lintTestGoSumDBEnv] = govulncheckTestGoSumDB
	download.Env = gomk.TestTestProcessEnvironment(downloadEnvironment)
	if output, err := download.CombinedOutput(); err != nil {
		t.Fatalf("download analyzer dependencies: %v\n%s", err, output)
	}

	govulncheckCopyBinary(t, env[lintTestGoBinEnv])
	gomk.WriteFixtureFile(
		t,
		filepath.Join(dir, govulncheckTestFixtureInstallDir, lintTestMainFilename),
		"package main\n\nfunc main() {}\n",
	)
	// These installs compile the fixture's own command because no lint gate runs.
	for _, name := range []string{
		lintTestGolangciInstallEnv,
		lintTestGofumptInstallEnv,
		lintTestGoimportsInstallEnv,
		lintTestGocycloInstallEnv,
		lintTestDeadcodeInstallEnv,
	} {
		env[name] = govulncheckTestFixtureInstallSpec
	}

	env[govulncheckTestLintGatesEnv] = " "
	env[lintTestStaticcheckRepoEnv] = filepath.Join(gomk.TestRepositoryRoot(t), "staticcheck")
	env[govulncheckTestStaticcheckPackageEnv] = "./cmd/staticcheck-extra"
	gomk.WriteFixtureFile(
		t,
		filepath.Join(dir, gomk.TestMakeDirectory, "go-latest-version"),
		"1.27.1\n",
	)
	output := govulncheckCommand(t, dir, env, lintTestBuildCheckCommand)
	if strings.Contains(output, lintTestGovulncheckBinary) {
		t.Fatalf("build-check ran standalone govulncheck:\n%s", output)
	}

	sharedTool := filepath.Join(env[lintTestGoBinEnv], govulncheckTestFixtureInstallDir)
	if _, err := os.Stat(sharedTool); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("build-check used the user bin for a managed lint tool: %v", err)
	}

	records := readGoMkLogRecords(t, dir)
	installIndex := strings.Index(records, govulncheckTestInstallLogEntry)
	vetIndex := strings.Index(records, `"tool":"vet"`)
	runIndex := strings.Index(records, `"tool":"govulncheck"`)
	if installIndex < 0 || vetIndex < installIndex || runIndex >= 0 {
		t.Fatalf("build-check must install lint tools before vet without scanning:\n%s", records)
	}
}

func TestGovulncheckFindingsAreAdvisory(t *testing.T) {
	t.Parallel()

	dir, env := govulncheckProject(t)
	env[lintTestGoProxyEnv] = govulncheckTestGoProxy
	govulncheckCopyBinary(t, env[lintTestGoBinEnv])
	scanner := exec.Command(
		filepath.Join(env[lintTestGoBinEnv], lintTestGovulncheckBinary),
		govulncheckTestDatabaseFlag,
		env[govulncheckTestDatabaseEnv],
		govulncheckTestPackageTarget,
	)
	scanner.Dir = dir
	scanner.Env = gomk.TestTestProcessEnvironment(env)
	output, err := scanner.CombinedOutput()
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) || exitError.ExitCode() != 3 {
		t.Fatalf("govulncheck exit = %v, want status 3:\n%s", err, output)
	}

	govulncheckRequireFindings(t, govulncheckCommand(t, dir, env, lintTestGovulncheckBinary))
}

func TestGovulncheckExecutionFailureIsAdvisory(t *testing.T) {
	t.Parallel()

	dir, env := govulncheckProject(t)
	env[lintTestGoProxyEnv] = govulncheckTestGoProxy
	govulncheckCopyBinary(t, env[lintTestGoBinEnv])
	missing := filepath.Join(dir, "missing-database")
	env[govulncheckTestDatabaseEnv] = (&url.URL{
		Scheme: govulncheckTestDatabaseScheme,
		Path:   missing,
	}).String()
	env[govulncheckTestTargetsEnv] = fmt.Sprintf(
		govulncheckTestDatabaseTargets,
		env[govulncheckTestDatabaseEnv],
	)
	output := govulncheckCommand(t, dir, env, lintTestGovulncheckBinary)
	govulncheckRequireOutput(
		t,
		output,
		govulncheckTestAdvisory,
		missing,
		govulncheckTestExecutionFailure,
		govulncheckTestExitFailure,
	)
}

var (
	govulncheckToolsOnce sync.Once
	govulncheckToolsDir  string
	govulncheckToolsErr  error
	govulncheckCaches    []string
)

func govulncheckTools(t *testing.T) string {
	t.Helper()
	govulncheckToolsOnce.Do(func() {
		govulncheckToolsDir, govulncheckToolsErr = os.MkdirTemp("", "go-mk-govulncheck.")
		if govulncheckToolsErr != nil {
			return
		}

		telemetryDir := filepath.Join(govulncheckToolsDir, "telemetry")
		gomk.WriteFixtureFile(t, filepath.Join(telemetryDir, "mode"), "off\n")
		// Go computes the ambient cache paths without reading the user's Go settings.
		cacheCommand := exec.Command(
			govulncheckTestGoCommand,
			"env",
			govulncheckTestGoModuleCacheEnv,
			govulncheckTestGoCacheEnv,
		)
		cacheCommand.Env = gomk.TestTestProcessEnvironment(map[string]string{
			lintTestGoEnvEnv:                lintTestDisabled,
			govulncheckTestGoFlagsEnv:       govulncheckTestModuleCacheFlag,
			govulncheckTestTelemetryEnv:     telemetryDir,
			govulncheckTestGoModuleCacheEnv: os.Getenv(govulncheckTestGoModuleCacheEnv),
			govulncheckTestGoCacheEnv:       os.Getenv(govulncheckTestGoCacheEnv),
			lintTestGoPathEnv:               os.Getenv(lintTestGoPathEnv),
		})
		cacheOutput, err := cacheCommand.CombinedOutput()
		if err != nil {
			govulncheckToolsErr = fmt.Errorf("resolve Go caches: %w\n%s", err, cacheOutput)

			return
		}

		govulncheckCaches = strings.Fields(string(cacheOutput))
		if len(govulncheckCaches) != 2 {
			govulncheckToolsErr = fmt.Errorf("Go returned unexpected cache paths: %s", cacheOutput)

			return
		}

		goMk, err := gomk.TestRenderBundledGoMK()
		if err != nil {
			govulncheckToolsErr = err

			return
		}

		var installSpec string

		for _, line := range strings.Split(string(goMk), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 4 && fields[0] == "export" &&
				fields[1] == lintTestGovulncheckInstallEnv && fields[2] == "?=" {
				installSpec = fields[3]
			} else if len(fields) == 3 && fields[0] == lintTestGovulncheckInstallEnv &&
				fields[1] == "?=" {
				installSpec = fields[2]
			}
		}

		if installSpec == "" {
			govulncheckToolsErr = errors.New("go.mk has no GOVULNCHECK_INSTALL pin")

			return
		}

		command := exec.Command(govulncheckTestGoCommand, "install", installSpec)
		command.Dir = govulncheckToolsDir
		command.Env = gomk.TestTestProcessEnvironment(map[string]string{
			govulncheckTestHomeEnv:          govulncheckToolsDir,
			lintTestGoEnvEnv:                lintTestDisabled,
			govulncheckTestGoFlagsEnv:       govulncheckTestModuleCacheFlag,
			govulncheckTestTelemetryEnv:     telemetryDir,
			lintTestGoWorkEnv:               lintTestDisabled,
			lintTestGoToolchainEnv:          lintTestLocalToolchain,
			lintTestGoBinEnv:                govulncheckToolsDir,
			lintTestGoPathEnv:               filepath.Join(govulncheckToolsDir, lintTestGoDir),
			govulncheckTestGoModuleCacheEnv: govulncheckCaches[0],
			govulncheckTestGoCacheEnv:       govulncheckCaches[1],
			lintTestGoProxyEnv:              govulncheckTestGoProxy,
			lintTestGoSumDBEnv:              govulncheckTestGoSumDB,
		})
		if output, err := command.CombinedOutput(); err != nil {
			govulncheckToolsErr = fmt.Errorf(
				"install pinned govulncheck %s: %w\n%s",
				installSpec,
				err,
				output,
			)
		}
	})
	if govulncheckToolsErr != nil {
		t.Fatalf("prepare real govulncheck: %v", govulncheckToolsErr)
	}

	return filepath.Join(govulncheckToolsDir, lintTestGovulncheckBinary)
}

func govulncheckProject(t *testing.T) (string, map[string]string) {
	t.Helper()
	govulncheckTools(t)
	dir := t.TempDir()

	env := map[string]string{
		govulncheckTestHomeEnv:              dir,
		lintTestGoEnvEnv:                    lintTestDisabled,
		govulncheckTestConfigHomeEnv:        filepath.Join(dir, ".config"),
		lintTestGoWorkEnv:                   lintTestDisabled,
		lintTestGoToolchainEnv:              lintTestLocalToolchain,
		govulncheckTestGoFlagsEnv:           govulncheckTestModuleCacheFlag,
		govulncheckTestGoOSEnv:              "",
		govulncheckTestGoArchEnv:            "",
		govulncheckTestCGOEnv:               "0",
		lintTestGoBinEnv:                    filepath.Join(dir, "custom-bin"),
		lintTestGoPathEnv:                   filepath.Join(dir, lintTestGoDir),
		govulncheckTestGoModuleCacheEnv:     govulncheckCaches[0],
		govulncheckTestGoCacheEnv:           govulncheckCaches[1],
		lintTestGoProxyEnv:                  lintTestDisabled,
		lintTestGoSumDBEnv:                  lintTestDisabled,
		govulncheckTestGitGlobalConfigEnv:   filepath.Join(dir, "gitconfig"),
		govulncheckTestGitSystemConfigEnv:   "/dev/null",
		govulncheckTestGitAuthorNameEnv:     "Fixture",
		govulncheckTestGitAuthorEmailEnv:    "fixture@example.invalid",
		govulncheckTestGitCommitterNameEnv:  "Fixture",
		govulncheckTestGitCommitterEmailEnv: "fixture@example.invalid",
		lintTestGovulncheckInstallEnv:       "",
		govulncheckTestTargetsEnv:           govulncheckTestPackageTarget,
	}
	env[govulncheckTestTelemetryEnv] = filepath.Join(dir, "telemetry")
	gomk.WriteFixtureFile(t, filepath.Join(env[govulncheckTestTelemetryEnv], "mode"), "off\n")
	configDir := env[govulncheckTestConfigHomeEnv]
	if runtime.GOOS == "darwin" {
		configDir = filepath.Join(dir, "Library", "Application Support")
	}

	gomk.WriteFixtureFile(t, filepath.Join(configDir, lintTestGoDir, "telemetry", "mode"), "off\n")
	gomk.WriteFixtureFile(
		t,
		filepath.Join(dir, lintTestGoModFilename),
		"module example.com/probe\n\ngo 1.24\n",
	)
	gomk.WriteFixtureFile(
		t,
		filepath.Join(dir, lintTestMainFilename),
		"package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"probe\") }\n",
	)
	database := filepath.Join(dir, "database")
	gomk.WriteFixtureFile(
		t,
		filepath.Join(database, "index", "db.json"),
		`{"modified":"2026-01-01T00:00:00Z"}`,
	)
	gomk.WriteFixtureFile(
		t,
		filepath.Join(database, "index", "modules.json"),
		`[{"path":"stdlib","vulns":[{"id":"GO-2026-1234","modified":"2026-01-01T00:00:00Z"}]}]`,
	)
	gomk.WriteFixtureFile(
		t,
		filepath.Join(database, "ID", "GO-2026-1234.json"),
		`{
		"schema_version":"1.3.1",
		"id":"GO-2026-1234",
		"modified":"2026-01-01T00:00:00Z",
		"published":"2026-01-01T00:00:00Z",
		"summary":"Fixture vulnerability in fmt.Println",
		"details":"The fixture project calls the affected symbol.",
		"database_specific":{"url":"https://example.invalid/GO-2026-1234"},
		"affected":[{
			"package":{"name":"stdlib","ecosystem":"Go"},
			"ranges":[{"type":"SEMVER","events":[{"introduced":"0"}]}],
			"ecosystem_specific":{"imports":[{"path":"fmt","symbols":["Println"]}]}
		}]
	}`,
	)
	env[govulncheckTestDatabaseEnv] = (&url.URL{
		Scheme: govulncheckTestDatabaseScheme,
		Path:   database,
	}).String()
	// The pinned scanner accepts the database through -db and ignores GOVULNDB.
	env[govulncheckTestTargetsEnv] = fmt.Sprintf(
		govulncheckTestDatabaseTargets,
		env[govulncheckTestDatabaseEnv],
	)

	return dir, env
}

func govulncheckCopyBinary(t *testing.T, directory string) {
	t.Helper()
	source := govulncheckTools(t)
	// The fork lock prevents child processes from inheriting the writable scanner file.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()

	if err := gomk.CopyFixtureFile(
		source,
		filepath.Join(directory, lintTestGovulncheckBinary),
	); err != nil {
		t.Fatalf("copy real govulncheck: %v", err)
	}
}

func govulncheckCommand(t *testing.T, dir string, env map[string]string, subcommand string) string {
	t.Helper()
	command := exec.Command(gomk.BuiltTestEngine(t), subcommand)
	command.Dir = dir
	command.Env = gomk.TestTestProcessEnvironment(env)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("go-mk %s exit = %v, want success:\n%s", subcommand, err, output)
	}

	return string(output)
}

func govulncheckRequireFindings(t *testing.T, output string) {
	t.Helper()
	govulncheckRequireOutput(t, output, govulncheckTestAdvisory, "GO-2026-1234", "fmt.Println")
	if strings.Contains(output, "execution failed") {
		t.Fatalf("vulnerability findings include an execution failure:\n%s", output)
	}
}

func govulncheckRequireOutput(t *testing.T, output string, values ...string) {
	t.Helper()

	for _, value := range values {
		if !strings.Contains(output, value) {
			t.Fatalf("output lacks %q:\n%s", value, output)
		}
	}
}
