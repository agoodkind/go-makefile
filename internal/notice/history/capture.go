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

func (check comparison) inDirectory(
	ctx context.Context,
	directory string,
	rawPath string,
	findingsPath string,
) error {
	workingDir, err := os.Getwd()
	if err != nil {
		return failed("locate notice working directory", err)
	}

	for _, name := range []string{"STATICCHECK_EXTRA_BIN", "GOLANGCI_LINT"} {
		previous, had := os.LookupEnv(name)
		analyzer, err := check.currentAnalyzer(ctx, name, previous)
		if err != nil {
			return failed("select current notice analyzer", err)
		}

		if analyzer == "" {
			continue
		}

		resolved, err := exec.LookPath(analyzer)
		if err != nil {
			return failed("resolve notice analyzer executable", err)
		}

		absolute, err := filepath.Abs(resolved)
		if err != nil {
			return failed("resolve absolute notice analyzer path", err)
		}

		if err := os.Setenv(name, absolute); err != nil {
			return failed("set notice analyzer executable", err)
		}

		defer restoreEnvironment(name, previous, had)
	}

	previousRoot, hadRoot := os.LookupEnv("_GO_MK_ROOT")
	if err := os.Setenv("_GO_MK_ROOT", directory); err != nil {
		return failed("set historical notice root", err)
	}

	defer restoreEnvironment("_GO_MK_ROOT", previousRoot, hadRoot)
	if err := os.Chdir(directory); err != nil {
		return failed("enter historical notice directory", err)
	}

	restoration := directoryRestoration{path: workingDir, attempted: false}
	defer restoration.onExit()

	captureErr := check.capturePrepared(ctx, rawPath, findingsPath)
	restoreErr := restoration.restore()
	if err := errors.Join(captureErr, restoreErr); err != nil {
		slog.Error("notice capture historical directory", slog.Any("error", err))

		return err
	}

	return nil
}

func (check comparison) currentAnalyzer(
	ctx context.Context,
	name string,
	configured string,
) (string, error) {
	if name == "GOLANGCI_LINT" && (configured == "" || configured == "golangci-lint") {
		if check.gate != "golangci" && check.policy != Upgrade {
			return "", nil
		}

		binary, err := lint.ManagedGolangciPath(ctx)
		if err != nil {
			return "", failed("resolve managed golangci-lint", err)
		}

		return binary, nil
	}

	if name == "STATICCHECK_EXTRA_BIN" && configured == "" &&
		(check.gate != "golangci" || check.policy == Upgrade) {
		spec := os.Getenv("STATICCHECK_EXTRA_INSTALL")
		if spec != "" && os.Getenv("STATICCHECK_EXTRA_BUILD_REPO") == "" {
			binary, err := lint.ManagedPackagePathContext(ctx, spec)
			if err != nil {
				return "", failed("resolve managed staticcheck-extra", err)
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
		return failed("capture historical notice findings", err)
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
		slog.Error("notice restore environment", slog.String("name", name), slog.Any("error", err))
	}
}
