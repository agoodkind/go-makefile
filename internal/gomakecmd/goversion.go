// go version currency check for go-mk. It compares the installed Go version
// against the latest stable release and reports an advisory during build-check.
// Module directives declare compatibility minima, so the notice never asks a
// consumer to raise them. The check caches the latest version for a day and
// reports lookup failures visibly.

package gomakecmd

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"goodkind.io/go-makefile/internal/checkrun"
	"goodkind.io/go-makefile/internal/clock"
	"goodkind.io/go-makefile/internal/report"
)

// goVersionEndpoint returns the latest stable Go version as a single line like
// "go1.26.4" followed by build metadata.
const goVersionEndpoint = "https://go.dev/VERSION?m=text"

// goLatestCacheTTL bounds how long a fetched latest-version answer is reused so
// repeated local builds do not hit the network each time.
const goLatestCacheTTL = 24 * time.Hour

const (
	goVersionRequestTimeout                    = 2 * time.Second
	goVersionResponseLimit                     = 256
	errMissingInstalledGoVersion sentinelError = "read installed Go version: Go returned no version"
	errUnexpectedGoVersionStatus sentinelError = "look up latest Go version: server returned"
	errMissingLatestGoVersion    sentinelError = "look up latest Go version: server returned no version"
)

func runGoVersionStep() (report.StepResult, int) {
	return checkrun.Outcome(
		checkrun.GoVersion(installedGoVersion, latestStableGo, compareGoVersions),
	)
}

func runGoVersionCheck() int {
	result, _ := runGoVersionStep()

	return checkrun.PrintStep(checkrun.GoVersionTitle, result, writeStdout)
}

// installedGoVersion returns the Go version available on PATH without the
// leading "go" prefix. It runs the compiler command instead of reading go.mod
// because module directives are compatibility minima, not version preferences.
func installedGoVersion() (string, error) {
	slog.Info("go version read installed toolchain")
	output, err := exec.CommandContext(context.Background(), "go", "env", "GOVERSION").Output()
	if err != nil {
		slog.Warn("go version read installed toolchain failed", slog.Any("err", err))

		return "", fmt.Errorf("read installed Go version: %w", err)
	}

	version := strings.TrimPrefix(strings.TrimSpace(string(output)), "go")
	if version == "" {
		return "", errMissingInstalledGoVersion
	}

	return version, nil
}

// latestStableGo returns the latest stable Go version (without the "go"
// prefix), using a day-long cache under .make and falling back to a network
// fetch. It returns the network or response failure when no cache is usable.
func latestStableGo() (string, error) {
	cachePath := filepath.Join(makeDir, "go-latest-version")
	if cached, ok := freshCachedGoVersion(cachePath); ok {
		return cached, nil
	}

	version, err := fetchLatestStableGo()
	if err != nil {
		return "", err
	}

	writeGoVersionCache(cachePath, version)

	return version, nil
}

// freshCachedGoVersion returns the cached latest version when the cache file is
// younger than the TTL.
func freshCachedGoVersion(cachePath string) (string, bool) {
	info, err := os.Stat(cachePath)
	if err != nil {
		return "", false
	}

	if clock.Now().Sub(info.ModTime()) > goLatestCacheTTL {
		return "", false
	}

	data, err := os.ReadFile(cachePath)
	if err != nil {
		return "", false
	}

	version := strings.TrimSpace(string(data))
	if version == "" {
		return "", false
	}

	return version, true
}

// writeGoVersionCache stores the latest version under .make, ignoring write
// errors because the check is best-effort.
func writeGoVersionCache(cachePath, version string) {
	slog.Info("go version cache write", slog.String("path", cachePath))
	if err := os.MkdirAll(makeDir, 0o755); err != nil {
		return
	}

	_ = os.WriteFile(cachePath, []byte(version+"\n"), 0o600)
}

// fetchLatestStableGo queries the Go release endpoint and returns the version
// without the "go" prefix. It is a network boundary, so it emits a slog event.
func fetchLatestStableGo() (string, error) {
	slog.Info("go version fetch latest", slog.String("endpoint", goVersionEndpoint))
	ctx := context.Background()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, goVersionEndpoint, nil)
	if err != nil {
		slog.Error("prepare Go version request", slog.Any("err", err))

		return "", fmt.Errorf("prepare Go version request: %w", err)
	}

	client := &http.Client{Timeout: goVersionRequestTimeout}
	resp, err := client.Do(request)
	if err != nil {
		slog.Warn("go version lookup request failed", slog.Any("err", err))

		return "", fmt.Errorf("look up latest Go version: network request failed: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w %s", errUnexpectedGoVersionStatus, resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, goVersionResponseLimit))
	if err != nil {
		slog.Warn("go version lookup response failed", slog.Any("err", err))

		return "", fmt.Errorf("look up latest Go version: read response: %w", err)
	}

	firstLine, _, _ := strings.Cut(string(body), "\n")
	version := strings.TrimPrefix(strings.TrimSpace(firstLine), "go")
	if version == "" {
		return "", errMissingLatestGoVersion
	}

	return version, nil
}

// compareGoVersions compares two dotted numeric Go versions, returning -1, 0,
// or 1. Missing trailing components are treated as zero, so "1.26" sorts before
// "1.26.4".
func compareGoVersions(left, right string) int {
	leftParts := goVersionParts(left)
	rightParts := goVersionParts(right)
	count := max(len(rightParts), len(leftParts))

	for index := range count {
		leftValue := goVersionComponent(leftParts, index)
		rightValue := goVersionComponent(rightParts, index)
		if leftValue < rightValue {
			return -1
		}

		if leftValue > rightValue {
			return 1
		}
	}

	return 0
}

// goVersionParts splits a dotted version into its numeric components, stopping
// at the first non-numeric fragment such as a release-candidate suffix.
func goVersionParts(version string) []int {
	parts := []int{}

	for fragment := range strings.SplitSeq(version, ".") {
		value, err := strconv.Atoi(fragment)
		if err != nil {
			break
		}

		parts = append(parts, value)
	}

	return parts
}

// goVersionComponent returns the component at index, or zero when the version
// has fewer components.
func goVersionComponent(parts []int, index int) int {
	if index < len(parts) {
		return parts[index]
	}

	return 0
}
