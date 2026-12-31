package gomakecmd

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"goodkind.io/go-makefile/internal/cioutput"
	"goodkind.io/go-makefile/internal/lint"
)

const (
	ciPrimaryCommandEnv    = "GO_MK_CI_PRIMARY_COMMAND"
	ciPrimaryOutcomeEnv    = "GO_MK_CI_PRIMARY_OUTCOME"
	ciGolangciRanEnv       = "GO_MK_CI_GOLANGCI_RAN"
	ciLintCacheHitEnv      = "GO_MK_CI_LINT_CACHE_HIT"
	ciLintCachePathsEnv    = "GO_MK_CI_LINT_CACHE_PATHS"
	ciReportGolangciRunEnv = "GO_MK_CI_REPORT_GOLANGCI_RUN"
)

func runGolangciCacheSaveDecision() int {
	primaryCommand := os.Getenv(ciPrimaryCommandEnv)
	primaryOutcome := os.Getenv(ciPrimaryOutcomeEnv)
	golangciRan := os.Getenv(ciGolangciRanEnv) == ciTrueValue
	cacheHit := os.Getenv(ciLintCacheHitEnv) == ciTrueValue

	shouldVerify := primaryOutcome == "success" ||
		(primaryCommand == "make build-check" && primaryOutcome == "failure" && golangciRan)
	if cacheHit || !shouldVerify {
		return writeGolangciCacheSaveDecision(false)
	}

	directories, err := readGolangciCacheDirectories(os.Getenv(ciLintCachePathsEnv))
	if err != nil {
		writeStderr("go-mk-golangci-cache: " + err.Error() + "\n")

		return 1
	}

	if len(directories) == 0 {
		writeStderr(
			"go-mk-golangci-cache: no cache directory matched any configured path after " + primaryCommand + "\n",
		)

		return 1
	}

	for _, directory := range directories {
		writeStdout("golangci-lint cache: " + directory + "\n")
	}

	return writeGolangciCacheSaveDecision(true)
}

func reportGolangciRunToCI() {
	if os.Getenv(ciReportGolangciRunEnv) != ciTrueValue {
		return
	}

	if err := cioutput.Write(os.Getenv(lint.GitHubOutputEnv), "golangci_ran=true\n"); err != nil {
		writeStderr("go-mk-golangci-cache: report completed lint run: " + err.Error() + "\n")
	}
}

func readGolangciCacheDirectories(patterns string) ([]string, error) {
	directories := make([]string, 0)
	seen := make(map[string]bool)

	for pattern := range strings.SplitSeq(patterns, "\n") {
		pattern = filepath.FromSlash(strings.TrimSuffix(pattern, "\r"))
		if pattern == "" {
			continue
		}

		matches, err := expandGolangciCachePattern(pattern)
		if err != nil {
			slog.Error(
				"invalid golangci-lint cache path pattern",
				slog.String("pattern", pattern),
				slog.Any("error", err),
			)

			return nil, fmt.Errorf("invalid cache path pattern %q: %w", pattern, err)
		}

		for _, match := range matches {
			if !seen[match] && isGolangciCacheDirectory(match) {
				directories = append(directories, match)
				seen[match] = true
			}
		}
	}

	return directories, nil
}

func isGolangciCacheDirectory(path string) bool {
	root, err := os.OpenRoot(path)
	if err != nil {
		return false
	}

	_ = root.Close()

	return true
}

func expandGolangciCachePattern(pattern string) ([]string, error) {
	separator := string(filepath.Separator)
	marker := separator + "**" + separator
	before, suffix, recursive := strings.Cut(pattern, marker)
	if !recursive {
		matches, err := filepath.Glob(pattern)

		return matches, recordOperationError("glob golangci-lint cache paths", err)
	}

	if before == "" {
		return nil, nil
	}

	root, err := os.OpenRoot(before)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, recordOperationError("open golangci-lint cache path prefix", err)
	}

	defer func() { _ = root.Close() }()
	matches := make([]string, 0)
	collect := func(relativePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if !entry.IsDir() {
			return nil
		}

		path := filepath.Join(before, filepath.FromSlash(relativePath))
		matched, matchErr := pathMatchesGolangciCacheSuffix(path, suffix)
		if matchErr != nil {
			return matchErr
		}

		if matched {
			matches = append(matches, path)
		}

		return nil
	}
	err = fs.WalkDir(root.FS(), ".", collect)

	return matches, recordOperationError("walk golangci-lint cache paths", err)
}

func pathMatchesGolangciCacheSuffix(path string, suffix string) (bool, error) {
	pathParts := strings.Split(filepath.Clean(path), string(filepath.Separator))
	suffixParts := strings.Split(filepath.Clean(suffix), string(filepath.Separator))
	if len(pathParts) < len(suffixParts) {
		return false, nil
	}

	pathParts = pathParts[len(pathParts)-len(suffixParts):]
	for i, suffixPart := range suffixParts {
		matched, err := filepath.Match(suffixPart, pathParts[i])
		if err != nil {
			return false, recordOperationError("match golangci-lint cache path suffix", err)
		}

		if !matched {
			return false, nil
		}
	}

	return true, nil
}

func writeGolangciCacheSaveDecision(save bool) int {
	outputPath := os.Getenv(lint.GitHubOutputEnv)
	if outputPath == "" {
		writeStderr("go-mk-golangci-cache: GITHUB_OUTPUT is required\n")

		return 1
	}

	if err := cioutput.Write(outputPath, "save="+strconv.FormatBool(save)+"\n"); err != nil {
		writeStderr("go-mk-golangci-cache: " + err.Error() + "\n")

		return 1
	}

	return 0
}
