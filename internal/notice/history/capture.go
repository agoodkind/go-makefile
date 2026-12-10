package history

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"

	"goodkind.io/go-makefile/internal/lint"
)

const (
	historicalNoticeRootEnv                 = "_GO_MK_ROOT"
	golangciNoticeGate                      = "golangci"
	selectNoticeAnalyzerOperation           = "select current notice analyzer"
	resolveManagedGolangciOperation         = "resolve managed golangci-lint"
	resolveManagedStaticcheckOperation      = "resolve managed staticcheck-extra"
	locateNoticeWorkingDirectoryOperation   = "locate notice working directory"
	resolveNoticeAnalyzerOperation          = "resolve notice analyzer executable"
	resolveAbsoluteAnalyzerOperation        = "resolve absolute notice analyzer path"
	setNoticeAnalyzerOperation              = "set notice analyzer executable"
	setHistoricalNoticeRootOperation        = "set historical notice root"
	enterHistoricalNoticeDirectoryOperation = "enter historical notice directory"
	captureHistoricalDirectoryOperation     = "notice capture historical directory"
	captureHistoricalFindingsOperation      = "capture historical notice findings"
	restoreNoticeEnvironmentOperation       = "notice restore environment"
	noticeErrorField                        = "error"
	noticeEnvironmentNameField              = "name"
)

func (check comparison) inDirectory(
	ctx context.Context,
	directory string,
	rawPath string,
	findingsPath string,
) error {
	workingDir, err := os.Getwd()
	if err != nil {
		return failed(locateNoticeWorkingDirectoryOperation, err)
	}

	for _, name := range []string{lint.StaticcheckBinaryEnv, lint.GolangciBinaryEnv} {
		previous, had := os.LookupEnv(name)
		analyzer, err := check.currentAnalyzer(ctx, name, previous)
		if err != nil {
			return failed(selectNoticeAnalyzerOperation, err)
		}

		if analyzer == "" {
			continue
		}

		resolved, err := exec.LookPath(analyzer)
		if err != nil {
			return failed(resolveNoticeAnalyzerOperation, err)
		}

		absolute, err := filepath.Abs(resolved)
		if err != nil {
			return failed(resolveAbsoluteAnalyzerOperation, err)
		}

		if err := os.Setenv(name, absolute); err != nil {
			return failed(setNoticeAnalyzerOperation, err)
		}

		defer restoreEnvironment(name, previous, had)
	}

	previousRoot, hadRoot := os.LookupEnv(historicalNoticeRootEnv)
	if err := os.Setenv(historicalNoticeRootEnv, directory); err != nil {
		return failed(setHistoricalNoticeRootOperation, err)
	}

	defer restoreEnvironment(historicalNoticeRootEnv, previousRoot, hadRoot)
	if err := os.Chdir(directory); err != nil {
		return failed(enterHistoricalNoticeDirectoryOperation, err)
	}

	restoration := directoryRestoration{path: workingDir, attempted: false}
	defer restoration.onExit()

	captureErr := check.capturePrepared(ctx, rawPath, findingsPath)
	restoreErr := restoration.restore()
	if err := errors.Join(captureErr, restoreErr); err != nil {
		slog.Error(captureHistoricalDirectoryOperation, slog.Any(noticeErrorField, err))

		return err
	}

	return nil
}

func (check comparison) currentAnalyzer(
	ctx context.Context,
	name string,
	configured string,
) (string, error) {
	if name == lint.GolangciBinaryEnv &&
		(configured == "" || configured == lint.DefaultGolangciBinary) {
		if check.gate != golangciNoticeGate && check.policy != Upgrade {
			return "", nil
		}

		binary, err := lint.ManagedGolangciPath(ctx)
		if err != nil {
			return "", failed(resolveManagedGolangciOperation, err)
		}

		return binary, nil
	}

	if name == lint.StaticcheckBinaryEnv && configured == "" &&
		(check.gate != golangciNoticeGate || check.policy == Upgrade) {
		spec := os.Getenv(lint.StaticcheckInstallEnv)
		if spec != "" && os.Getenv(lint.StaticcheckBuildRepoEnv) == "" {
			binary, err := lint.ManagedPackagePathContext(ctx, spec)
			if err != nil {
				return "", failed(resolveManagedStaticcheckOperation, err)
			}

			return binary, nil
		}
	}

	return configured, nil
}

func (check comparison) capturePrepared(ctx context.Context, rawPath, findingsPath string) error {
	if err := prepareSource(ctx); err != nil {
		return err
	}

	if check.policy == Upgrade {
		if err := check.format(); err != nil {
			return err
		}
	}

	if err := check.capture(rawPath, findingsPath); err != nil {
		return failed(captureHistoricalFindingsOperation, err)
	}

	return nil
}

func restoreEnvironment(name, previous string, had bool) {
	var err error
	if had {
		err = os.Setenv(name, previous)
	} else {
		err = os.Unsetenv(name)
	}

	if err != nil {
		slog.Error(
			restoreNoticeEnvironmentOperation,
			slog.String(noticeEnvironmentNameField, name),
			slog.Any(noticeErrorField, err),
		)
	}
}
