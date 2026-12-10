package checkrun

import (
	"errors"
	"os"

	"goodkind.io/go-makefile/internal/logsummary"
)

const (
	checkLogEnv     = "GO_MK_LOG"
	buildCheckTitle = "go-mk build-check"
)

// Build runs default quality checks without vulnerability scanning.
//
// It prepares tools before reporting results.
// GO_MK_LOG selects the debug runner.
//
// Example:
//
//	Build(notice, prepare, statusFromError, execute, plan, debug)
//	// Result: the exit status from debug when GO_MK_LOG=debug.
func Build(
	notice func() int,
	prepare func(bool) error,
	statusFromError func(error) int,
	execute func(string, []Check) int,
	plan func() []Check,
	debug func() int,
) int {
	notice()
	if logsummary.ParseMode(os.Getenv(checkLogEnv)) == logsummary.ModeDebug {
		return debug()
	}

	if err := prepare(false); err != nil {
		return statusFromError(err)
	}

	return execute(buildCheckTitle, plan())
}

// errStaticcheckPrepare reports that prepareChecks could not resolve the
// staticcheck-extra analyzer binary up front.
var errStaticcheckPrepare = errors.New("staticcheck-extra: could not resolve analyzer binary")

// PrepareTools installs the tools for a quality check.
//
// The check marks preparation complete after every required install succeeds.
//
// Example:
//
//	prepared := false
//	PrepareTools(false, ensure, clear, lintTools, env, install, analyzer, &prepared)
//	// Effect: prepared stays false if the analyzer setup fails.
func PrepareTools(
	includeGovulncheck bool,
	ensureMakeDir func() error,
	clearFailedGateFile func(),
	runLintTools func() error,
	lintEnvDefault func(string, string) string,
	installGoTool func(string) error,
	runStaticcheckBin func() int,
	checksToolsPrepared *bool,
) error {
	if err := ensureMakeDir(); err != nil {
		return err
	}

	clearFailedGateFile()
	if err := runLintTools(); err != nil {
		return err
	}

	if err := installGoTool(
		lintEnvDefault("GOCYCLO_INSTALL", "github.com/fzipp/gocyclo/cmd/gocyclo@latest"),
	); err != nil {
		return err
	}

	if err := installGoTool(
		lintEnvDefault("DEADCODE_INSTALL", "golang.org/x/tools/cmd/deadcode@latest"),
	); err != nil {
		return err
	}

	if status := runStaticcheckBin(); status != 0 {
		return errStaticcheckPrepare
	}

	if includeGovulncheck {
		if err := installGoTool(
			lintEnvDefault("GOVULNCHECK_INSTALL", DefaultGovulncheckInstall),
		); err != nil {
			return err
		}
	}

	*checksToolsPrepared = true

	return nil
}

// Raw runs the default checks with each tool's normal output.
//
// It returns a nonzero exit status when a check fails.
//
// Example:
//
//	Raw(acrossPlatforms, vet, statusFromError, lint, version)
//	// Result: 1 when lint returns 1 and the other checks pass.
func Raw(
	acrossPlatforms func(
		func() int,
	) int,
	vet func() error,
	statusFromError func(error) int,
	lint func() int,
	version func() int,
) int {
	status := 0
	if code := acrossPlatforms(func() int { return statusFromError(vet()) }); code != 0 {
		status = code
	}

	if code := lint(); code != 0 {
		status = code
	}

	if code := version(); code != 0 {
		status = code
	}

	return status
}
