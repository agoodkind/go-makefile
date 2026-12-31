// Nested git working tree discovery and target filtering for go-mk lint
// gates. The lint gates walk the source tree from the current working
// directory; when a Claude Code (or similar) git worktree of the same repo
// is placed inside the main checkout (a common convention for tools that
// stage work in `.claude/worktrees/<name>/`), the gates would otherwise
// recurse into the nested checkout and lint a parallel copy of the
// repository. This file detects such nested working trees structurally and
// provides helpers each gate calls before invoking its tool.
//
// Detection is name-agnostic: a directory is treated as a nested working
// tree when it contains a `.git` entry (file or directory) of its own. A
// `.git` file means a git worktree (`git worktree add`); a `.git` directory
// means an ordinary nested clone or a submodule. Either way the subtree
// belongs to a different working tree and lint should leave it alone.
//
// Discovery starts from the current working directory and walks downward
// only, so a lint run executed from inside a nested worktree finds no
// nested worktrees and lints the worktree's own code normally.
//
// Set GO_MK_LINT_INCLUDE_NESTED_WORKTREES=1 to disable the filter.

package gomakecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const includeNestedWorktreesEnv = "GO_MK_LINT_INCLUDE_NESTED_WORKTREES"

const (
	errGoPackageLoad         sentinelError = "cannot load a Go package"
	errEmptyExcludedPackages sentinelError = "package filtering excluded every Go package"

	globalExcludePackagesEnv      = "GO_MK_EXCLUDE_PACKAGES"
	goTestExcludePackagesEnv      = "GO_TEST_EXCLUDE_PACKAGES"
	goVetExcludePackagesEnv       = "GO_VET_EXCLUDE_PACKAGES"
	govulncheckExcludePackagesEnv = "GOVULNCHECK_EXCLUDE_PACKAGES"
	deadcodeExcludePackagesEnv    = "DEADCODE_EXCLUDE_PACKAGES"
	golangciExcludePackagesEnv    = "GOLANGCI_LINT_EXCLUDE_PACKAGES"
	staticcheckExcludePackagesEnv = "STATICCHECK_EXTRA_EXCLUDE_PACKAGES"
)

// nestedWorktreeRoots walks from the current working directory and returns
// the set of subdirectory paths that are themselves git working trees
// nested inside the current working tree, expressed as "./<path>" with
// forward slashes. The current working tree's own `.git` marker is excluded
// from the result.
//
// When GO_MK_LINT_INCLUDE_NESTED_WORKTREES=1 is set the function returns an
// empty set, which makes the per-gate filter helpers a no-op.
func nestedWorktreeRoots() (map[string]struct{}, error) {
	if isTruthy(os.Getenv(includeNestedWorktreesEnv)) {
		return map[string]struct{}{}, nil
	}

	roots := map[string]struct{}{}
	walkErr := filepath.WalkDir(
		".",
		func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				if entry != nil && entry.IsDir() {
					return filepath.SkipDir
				}

				return nil
			}

			if entry.Name() != ".git" {
				return nil
			}

			parent := filepath.Dir(path)
			if parent == "." {
				if entry.IsDir() {
					return filepath.SkipDir
				}

				return nil
			}

			roots["./"+filepath.ToSlash(parent)] = struct{}{}

			return filepath.SkipDir
		},
	)
	if walkErr != nil {
		return nil, recordOperationError("find nested worktrees", walkErr)
	}

	if len(roots) > 0 {
		logNestedWorktreeRoots(roots)
	}

	return roots, nil
}

// logNestedWorktreeRoots emits a single structured log line listing the
// nested worktree roots that lint gates will skip. The roots are sorted so
// the log is stable across runs.
func logNestedWorktreeRoots(roots map[string]struct{}) {
	sorted := make([]string, 0, len(roots))
	for root := range roots {
		sorted = append(sorted, root)
	}

	slices.Sort(sorted)
	slog.Info("lint skip nested worktrees", slog.Any("roots", sorted))
}

// pathInAnyRoot reports whether p lies at or below any of the given root
// paths. Both p and roots are expected to use the "./<path>" form.
func pathInAnyRoot(p string, roots map[string]struct{}) bool {
	normalized := normalizePathForRootMatch(p)

	for root := range roots {
		if normalized == root || strings.HasPrefix(normalized, root+"/") {
			return true
		}
	}

	return false
}

// normalizePathForRootMatch writes a relative path as "./<slashpath>" so
// pathInAnyRoot can compare it to roots produced by nestedWorktreeRoots.
func normalizePathForRootMatch(filePath string) string {
	filePath = filepath.ToSlash(filePath)
	if filePath == "." || strings.HasPrefix(filePath, "./") {
		return filePath
	}

	if strings.HasPrefix(filePath, "/") {
		return filePath
	}

	return "./" + filePath
}

// dropPathsUnderNestedWorktrees returns paths with any entry that lies at
// or below a nested working tree root removed. An empty roots set is a
// pass-through.
func dropPathsUnderNestedWorktrees(paths []string, roots map[string]struct{}) []string {
	if len(roots) == 0 {
		return paths
	}

	kept := make([]string, 0, len(paths))
	for _, p := range paths {
		if pathInAnyRoot(p, roots) {
			continue
		}

		kept = append(kept, p)
	}

	return kept
}

// expandedPackageTargets resolves a list of package patterns to pass to a
// lint tool. When targets contains the literal "./..." and at least one
// nested working tree exists, the pattern is expanded via `go list ./...`
// and any package whose directory sits under a nested worktree root is
// dropped. Other entries pass through unchanged. The returned slice is
// stable-sorted.
//
// When there are no nested worktrees or no "./..." pattern, targets is
// returned unchanged so the tool sees exactly what the user configured.
func expandedPackageTargetsFor(excludeEnvKey string) func([]string) ([]string, error) {
	return func(targets []string) ([]string, error) {
		return expandedPackageTargetsWithExcludes(targets, excludeEnvKey)
	}
}

func expandedPackageTargetsWithExcludes(
	targets []string,
	excludeEnvKey string,
) ([]string, error) {
	roots, err := nestedWorktreeRoots()
	if err != nil {
		return nil, err
	}

	excludes := configuredExcludedPackages(excludeEnvKey)
	if len(roots) == 0 && len(excludes) == 0 {
		return targets, nil
	}

	if len(excludes) == 0 && !slices.Contains(targets, "./...") {
		return targets, nil
	}

	result := make([]string, 0, len(targets))

	for _, target := range targets {
		if strings.Contains(target, "...") {
			pkgs, listErr := listFilteredPackages(target, roots, excludes)
			if listErr != nil {
				return nil, listErr
			}

			result = append(result, pkgs...)

			continue
		}

		if targetExcludedByList(target, excludes) {
			continue
		}

		result = append(result, target)
	}

	slices.Sort(result)
	result = slices.Compact(result)

	if len(excludes) > 0 && len(result) == 0 {
		return nil, commandError{
			kind: errEmptyExcludedPackages,
			message: fmt.Sprintf(
				"package filtering selected zero packages; check %s and %s",
				globalExcludePackagesEnv,
				excludeEnvKey,
			),
		}
	}

	return result, nil
}

func configuredExcludedPackages(excludeEnvKey string) []string {
	var excludes []string

	for _, raw := range strings.Fields(os.Getenv(globalExcludePackagesEnv)) {
		excludes = append(excludes, normalizeExcludePattern(raw))
	}

	if excludeEnvKey != "" {
		for _, raw := range strings.Fields(os.Getenv(excludeEnvKey)) {
			excludes = append(excludes, normalizeExcludePattern(raw))
		}
	}

	return excludes
}

func normalizeExcludePattern(pattern string) string {
	trimmed := strings.TrimSpace(pattern)
	trimmed = strings.TrimSuffix(trimmed, "/...")
	trimmed = strings.TrimSuffix(trimmed, "/")

	return trimmed
}

func packageMatchesExclusion(relTarget string, importPath string, excludes []string) bool {
	relNoDot := strings.TrimPrefix(relTarget, "./")

	for _, excluded := range excludes {
		if excluded == "" {
			continue
		}

		excludedNoDot := strings.TrimPrefix(excluded, "./")
		if relTarget == excluded || strings.HasPrefix(relTarget, excluded+"/") {
			return true
		}

		if relNoDot == excludedNoDot || strings.HasPrefix(relNoDot, excludedNoDot+"/") {
			return true
		}

		if importPath != "" &&
			(importPath == excluded || strings.HasPrefix(importPath, excluded+"/")) {
			return true
		}
	}

	return false
}

func targetExcludedByList(target string, excludes []string) bool {
	normalized := normalizeExcludePattern(target)
	relTarget := normalized
	firstSegment := strings.Split(relTarget, "/")[0]
	if !strings.HasPrefix(relTarget, "./") && !strings.Contains(firstSegment, ".") {
		relTarget = "./" + relTarget
	}

	return packageMatchesExclusion(relTarget, normalized, excludes)
}

// listFilteredPackages runs `go list -e -json <pattern>` and returns the
// "./"-prefixed relative directory of every package outside nested worktree
// roots and configured package exclusions. Relative directory targets are used
// because golangci-lint v2 stats positional arguments as filesystem paths.
func listFilteredPackages(
	pattern string,
	roots map[string]struct{},
	excludes []string,
) ([]string, error) {
	slog.Info("lint list packages for nested worktree filter")
	// -e keeps a package that cannot be loaded for the active GOOS/GOARCH in
	// the output instead of failing the whole listing. Naming such a package
	// explicitly is what a bare "./..." never does: the pattern skips a
	// package with no files for the target, while an explicit directory
	// reports "build constraints exclude all Go files" as a hard error. A
	// consumer whose platform matrix covers more than one target would see
	// every package absent from one target reported there, so drop exactly
	// those and keep the expansion equivalent to the pattern it replaces.
	ctx := context.Background()
	out, err := exec.CommandContext(ctx, "go", goListSubcommand, "-e", "-json", pattern).Output()
	if err != nil {
		return nil, recordOperationError("list Go packages in the current worktree", err)
	}

	packages, err := unmarshalListedPackages(out)
	if err != nil {
		return nil, err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return nil, recordOperationError("resolve the current worktree", err)
	}

	pkgs := make([]string, 0, len(packages))
	for _, pkg := range packages {
		if !pkg.hasFiles() {
			// A package with no files is either absent from this target,
			// which the pattern would skip, or genuinely broken. Only the
			// first is dropped; anything else fails the listing so a
			// malformed source cannot slip past every gate unanalyzed.
			if !packageAbsentFromTarget(pkg) {
				return nil, commandError{
					kind: errGoPackageLoad,
					message: fmt.Sprintf(
						"lint: cannot load package in %s: %s",
						pkg.Dir,
						pkg.errorText(),
					),
				}
			}

			continue
		}

		rel, relErr := filepath.Rel(cwd, pkg.Dir)
		if relErr != nil {
			continue
		}

		relTarget := "./" + filepath.ToSlash(rel)
		if pathInAnyRoot(relTarget, roots) ||
			packageMatchesExclusion(relTarget, pkg.ImportPath, excludes) {
			continue
		}

		pkgs = append(pkgs, relTarget)
	}

	slices.Sort(pkgs)

	return slices.Compact(pkgs), nil
}

// listedPackage is the subset of `go list -json` the expansion reads.
type listedPackage struct {
	Dir            string              `json:"Dir"`
	ImportPath     string              `json:"ImportPath"`
	GoFiles        []string            `json:"GoFiles"`
	CgoFiles       []string            `json:"CgoFiles"`
	TestGoFiles    []string            `json:"TestGoFiles"`
	XTestGoFiles   []string            `json:"XTestGoFiles"`
	IgnoredGoFiles []string            `json:"IgnoredGoFiles"`
	InvalidGoFiles []string            `json:"InvalidGoFiles"`
	Error          *listedPackageError `json:"Error"`
}

// hasFiles reports whether the package carries any source the gates can
// analyze on the active target. Test files count: a package that holds only
// tests is a valid package the gates lint, and it has no GoFiles at all.
func (p listedPackage) hasFiles() bool {
	return len(p.GoFiles) > 0 ||
		len(p.CgoFiles) > 0 ||
		len(p.TestGoFiles) > 0 ||
		len(p.XTestGoFiles) > 0
}

// listedPackageError is the load error `go list -e` reports in place of
// failing.
type listedPackageError struct {
	Err string `json:"Err"`
}

// errorText returns the package's load error message, or a placeholder when
// the package carried no error at all.
func (p listedPackage) errorText() string {
	if p.Error == nil {
		return "no Go files and no reported error"
	}

	return p.Error.Err
}

// packageAbsentFromTarget reports whether a package has no files purely
// because every file is excluded for the active GOOS/GOARCH. A file the
// compiler rejects appears in InvalidGoFiles, and any other load failure
// carries a different message, so both stay visible to the caller.
func packageAbsentFromTarget(pkg listedPackage) bool {
	if len(pkg.InvalidGoFiles) > 0 {
		return false
	}

	if pkg.Error == nil {
		return len(pkg.IgnoredGoFiles) > 0
	}

	message := pkg.Error.Err

	return strings.Contains(message, "build constraints exclude all Go files") ||
		strings.Contains(message, "no Go files")
}

// unmarshalListedPackages decodes the stream of concatenated JSON objects
// that `go list -json` writes.
const goListInitialCapacity = 64

func unmarshalListedPackages(out []byte) ([]listedPackage, error) {
	packages := make([]listedPackage, 0, goListInitialCapacity)

	decoder := json.NewDecoder(bytes.NewReader(out))
	for decoder.More() {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err != nil {
			wrapped := fmt.Errorf("lint: decode go list output: %w", err)
			slog.Error("lint decode go list output failed", slog.Any("err", wrapped))

			return nil, wrapped
		}

		packages = append(packages, pkg)
	}

	return packages, nil
}

// truthyEnvValues enumerates the env-var-style strings that count as a
// "yes, this toggle is on" answer. Stored as a set so callers can swap in
// new spellings without growing a switch statement (and so the
// string_switch_should_be_enum analyzer stays happy with this tiny lookup).
var truthyEnvValues = map[string]struct{}{
	"1":          {},
	envTrueValue: {},
	"yes":        {},
	"on":         {},
}

// isTruthy reports whether the env-var-style string represents an enabled
// boolean. It mirrors how Make-style toggles (1, true, yes, on) are
// commonly read in shell scripts.
func isTruthy(value string) bool {
	_, ok := truthyEnvValues[strings.ToLower(strings.TrimSpace(value))]

	return ok
}
