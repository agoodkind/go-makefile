package cigate

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"goodkind.io/go-makefile/internal/lint"
)

const (
	lintGatesEnv      = "LINT_GATES"
	jobLayoutEnv      = "GO_MK_JOB_LAYOUT"
	ciQualityGateEnv  = "GO_MK_CI_QUALITY_GATE"
	cgoToolchainIDEnv = "GO_MK_CGO_TOOLCHAIN_ID"
)

var (
	errQualityGateRequired = errors.New("set GO_MK_CI_QUALITY_GATE to a quality gate target")
	errCacheManifest       = errors.New(
		"read go-makefile cache paths: cache manifest exited with status",
	)
)

// Run writes the job layout or quality gate outputs for GitHub Actions.
//
// The quality gate layout uses the caller's cache manifest operation.
// Run returns a nonzero status when it cannot write the outputs.
//
//	status := Run(cacheManifest, modulePrefix, defaultLintGates, clock.Now)
//	if status != 0 {
//		os.Exit(status)
//	}
func Run(
	cacheManifest func() int,
	modulePrefix func() string,
	defaultLintGates string,
	now func() time.Time,
) int {
	layout := layoutMode(os.Getenv(jobLayoutEnv))
	if layout == qualityGateLayout {
		if err := writeGateManifest(
			cacheManifest,
			modulePrefix,
			defaultLintGates,
			now(),
		); err != nil {
			fmt.Fprintln(os.Stderr, "go-mk-quality-gate-manifest:", err)

			return 1
		}

		return 0
	}

	if err := writeJobLayout(layout); err != nil {
		fmt.Fprintln(os.Stderr, "go-mk-ci-job-layout:", err)

		return 1
	}

	return 0
}

func writeGateManifest(
	cacheManifest func() int,
	modulePrefix func() string,
	defaultLintGates string,
	now time.Time,
) error {
	target := os.Getenv(ciQualityGateEnv)
	if target == "" {
		return errQualityGateRequired
	}

	gate, err := gateForTarget(target)
	if err != nil {
		return err
	}

	restoreCgo := gate.usesCgo && os.Getenv(cgoToolchainIDEnv) != ""
	restoreLint := gate.restoresLintCache(defaultLintGates)
	key, prefix := "", ""
	if restoreLint {
		key, prefix, err = lintCacheKeys(modulePrefix(), now)
		if err != nil {
			return err
		}
	}

	if restoreCgo || restoreLint {
		if status := cacheManifest(); status != 0 {
			slog.Error(
				"read cache manifest",
				slog.Int("status", status),
				slog.Any("err", errCacheManifest),
			)

			return fmt.Errorf("%w %d", errCacheManifest, status)
		}
	}

	return appendOutputs(
		fmt.Sprintf(
			"quality_gate=%s\nquality_gate_command=%s\nrestore_cgo=%t\nlint_cache_key=%s\nlint_cache_restore_key=%s\n",
			target,
			gate.Command,
			restoreCgo,
			key,
			prefix,
		),
	)
}

func (gate entry) restoresLintCache(defaultLintGates string) bool {
	if gate.GolangciLintCacheSlug == "" {
		return false
	}

	if gate.Command != buildCheckCommand {
		return true
	}

	gates := strings.Fields(os.Getenv(lintGatesEnv))
	if len(gates) == 0 {
		gates = strings.Fields(defaultLintGates)
	}

	return slices.Contains(gates, golangciGate)
}

func lintCacheKeys(modulePrefix string, now time.Time) (string, string, error) {
	linter, err := lint.GolangciInstallSpec()
	if err != nil {
		slog.Error("read linter install specification", slog.Any("err", err))

		return "", "", fmt.Errorf("read linter install specification: %w", err)
	}

	dependencies, err := lintDependencyHash()
	if err != nil {
		return "", "", err
	}

	scope := sha256.Sum256([]byte(modulePrefix + "\x00" + linter))
	prefix := fmt.Sprintf("go-mk-golangci-%s-%s-%x-", runtime.GOOS, runtime.GOARCH, scope)
	year, week := now.UTC().ISOWeek()

	return fmt.Sprintf("%s%s-%04d-%02d", prefix, dependencies, year, week), prefix, nil
}

func lintDependencyHash() (string, error) {
	var manifest strings.Builder

	for _, name := range []string{"go.mod", "go.sum", "go.work", "go.work.sum"} {
		data, err := os.ReadFile(name)
		if name != "go.mod" && errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			slog.Error("read lint dependency file", slog.String("path", name), slog.Any("err", err))

			return "", fmt.Errorf("read lint dependency file: %w", err)
		}

		fmt.Fprintf(&manifest, "%s %x\n", name, sha256.Sum256(data))
	}

	return fmt.Sprintf("%x", sha256.Sum256([]byte(manifest.String()))), nil
}
