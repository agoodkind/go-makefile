package gomakecmd

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/google/shlex"

	"goodkind.io/go-makefile/internal/cioutput"
	"goodkind.io/go-makefile/internal/lint"
)

const (
	cacheManifestOutputDelimiter                    = "__GO_MK_CACHE_OUTPUT__"
	cacheManifestDelimiterRandomBytes               = 8
	errEmptyCompilerCommand           sentinelError = "empty compiler command"
	goMKDirEnv                                      = "GO_MK_DIR"
	defaultGoMKDir                                  = ".make"
)

var cacheManifestTrackedPathspecs = []string{
	makefileName,
	"*.mk",
	goModuleFilename,
	goSumFilename,
	goWorkspaceFilename,
	goWorkspaceSumFilename,
	".gitmodules",
	"buf.yaml",
	"buf.gen.yaml",
}

var cacheManifestOutputNames = []string{
	"generated_cache_enabled",
	"generated_cache_requires_submodules",
	"generated_cache_paths",
	"generated_cache_key",
	"generated_cache_warnings",
	"cgo_cache_enabled",
	"cgo_cache_paths",
	"cgo_cache_key",
	"lint_cache_paths",
}

type cacheManifestConfig struct {
	getenv         func(string) string
	stdout         func(string)
	stderr         func(string)
	executableHash func() (cacheManifestFileHash, error)
}

type cacheManifestFileHash struct {
	path   string
	digest string
}

type cacheManifestResult struct {
	enabled            string
	requiresSubmodules string
	paths              string
	key                string
	warnings           string
	cgoEnabled         string
	cgoPaths           string
	cgoKey             string
	lintCachePaths     string
}

func runCacheManifest() int {
	return runCacheManifestWith(cacheManifestConfig{
		getenv:         os.Getenv,
		stdout:         writeStdout,
		stderr:         writeStderr,
		executableHash: runningExecutableHash,
	})
}

func runCacheManifestWith(config cacheManifestConfig) int {
	config = normalizeCacheManifestConfig(config)
	outputPaths, warnings := filterCacheManifestGeneratedOutputs(
		config.getenv("GO_MK_GENERATE_OUTPUTS"),
		config.stderr,
	)

	enabled := config.getenv("GO_MK_GENERATE") != "" &&
		config.getenv("GO_MK_GENERATE_INPUTS") != "" &&
		outputPaths != ""
	requiresSubmodules := enabled && fileExists(".gitmodules")

	manifest, manifestErr := buildCacheManifest(config, outputPaths)
	if manifestErr != nil {
		config.stderr("go-mk-cache-manifest: " + manifestErr.Error() + "\n")

		return 1
	}

	keyBytes := sha256.Sum256([]byte(manifest))
	cgoEnabled := cgoCacheManifestEnabled(config)
	cgoPaths := ""
	cgoKey := ""
	if cgoEnabled {
		cgoPaths = cgoCacheManifestPath(config)
		cgoManifest, cgoManifestErr := buildCgoCacheManifest(config, cgoPaths)
		if cgoManifestErr != nil {
			config.stderr("go-mk-cache-manifest: " + cgoManifestErr.Error() + "\n")

			return 1
		}

		cgoKeyBytes := sha256.Sum256([]byte(cgoManifest))
		cgoKey = hex.EncodeToString(cgoKeyBytes[:])
	}

	result := cacheManifestResult{
		enabled:            strconv.FormatBool(enabled),
		requiresSubmodules: strconv.FormatBool(requiresSubmodules),
		paths:              outputPaths,
		key:                hex.EncodeToString(keyBytes[:]),
		warnings:           strings.Join(warnings, "\n"),
		cgoEnabled:         strconv.FormatBool(cgoEnabled),
		cgoPaths:           cgoPaths,
		cgoKey:             cgoKey,
		lintCachePaths:     lintCacheManifestPaths(config),
	}

	if outputErr := writeCacheManifestGitHubOutputs(
		config.getenv(lint.GitHubOutputEnv),
		result,
	); outputErr != nil {
		config.stderr("go-mk-cache-manifest: " + outputErr.Error() + "\n")

		return 1
	}

	config.stdout("go-mk-cache-manifest: generated_cache_enabled=" + result.enabled + "\n")
	config.stdout(
		"go-mk-cache-manifest: generated_cache_requires_submodules=" + result.requiresSubmodules + "\n",
	)
	if result.paths != "" {
		config.stdout("go-mk-cache-manifest: generated output paths:\n" + result.paths + "\n")
	}

	if result.warnings != "" {
		config.stderr(result.warnings + "\n")
	}

	return 0
}

func normalizeCacheManifestConfig(config cacheManifestConfig) cacheManifestConfig {
	if config.getenv == nil {
		config.getenv = os.Getenv
	}

	if config.stdout == nil {
		config.stdout = writeStdout
	}

	if config.stderr == nil {
		config.stderr = writeStderr
	}

	if config.executableHash == nil {
		config.executableHash = runningExecutableHash
	}

	return config
}

// filterCacheManifestGeneratedOutputs drops any declared output that git
// already tracks (codegen must never overwrite a tracked file from a restored
// cache) and resolves the rest to absolute paths; see cacheManifestAbsolutePath
// for why.
func filterCacheManifestGeneratedOutputs(
	rawOutputs string,
	stderr func(string),
) (string, []string) {
	outputs := make([]string, 0)
	warnings := make([]string, 0)

	for _, output := range normalizeCacheManifestFields(rawOutputs) {
		if output == "" {
			continue
		}

		if cacheManifestPathIsTracked(output) {
			stderr("go-mk-cache-manifest: skip tracked generated output: " + output + "\n")
			warnings = append(warnings, "tracked output skipped: "+output)

			continue
		}

		outputs = append(outputs, cacheManifestAbsolutePath(output))
	}

	return strings.Join(outputs, "\n"), warnings
}

func buildCacheManifest(config cacheManifestConfig, outputPaths string) (string, error) {
	var builder strings.Builder
	builder.WriteString("repo_prefix\t")
	builder.WriteString(cacheManifestRepoPrefix())
	builder.WriteString("\n")
	builder.WriteString("generate\t")
	builder.WriteString(config.getenv("GO_MK_GENERATE"))
	builder.WriteString("\n")
	builder.WriteString("generate_inputs_begin\n")

	for _, input := range normalizeCacheManifestFields(config.getenv("GO_MK_GENERATE_INPUTS")) {
		builder.WriteString(input)
		builder.WriteString("\n")
	}

	builder.WriteString("generate_inputs_end\n")
	builder.WriteString("generate_outputs_begin\n")
	builder.WriteString(outputPaths)
	builder.WriteString("\n")
	builder.WriteString("generate_outputs_end\n")
	builder.WriteString("workspace_use\t")
	builder.WriteString(config.getenv("GO_MK_WORKSPACE_USE"))
	builder.WriteString("\n")
	builder.WriteString("tree_sitter_abi\t")
	builder.WriteString(config.getenv("TREE_SITTER_ABI"))
	builder.WriteString("\n")
	builder.WriteString("go_mk_api_repo\t")
	builder.WriteString(config.getenv("GO_MK_API_REPO"))
	builder.WriteString("\n")
	builder.WriteString("go_mk_api_ref\t")
	builder.WriteString(config.getenv("GO_MK_API_REF"))
	builder.WriteString("\n")

	for outputPath := range strings.SplitSeq(outputPaths, "\n") {
		if outputPath == "" {
			continue
		}

		builder.WriteString("output_path\t")
		builder.WriteString(outputPath)
		builder.WriteString("\n")
	}

	builder.WriteString(cacheManifestSubmoduleStatus())
	trackedHashes, trackedErr := collectCacheManifestTrackedHashes(config)
	if trackedErr != nil {
		return "", trackedErr
	}

	for _, hash := range trackedHashes {
		builder.WriteString("file\t")
		builder.WriteString(hash.path)
		builder.WriteString("\t")
		builder.WriteString(hash.digest)
		builder.WriteString("\n")
	}

	implementationHashes, implementationErr := collectCacheManifestImplementationHashes(config)
	if implementationErr != nil {
		return "", implementationErr
	}

	for _, hash := range implementationHashes {
		builder.WriteString("file\t")
		builder.WriteString(hash.path)
		builder.WriteString("\t")
		builder.WriteString(hash.digest)
		builder.WriteString("\n")
	}

	return builder.String(), nil
}

func cgoCacheManifestEnabled(config cacheManifestConfig) bool {
	if strings.TrimSpace(config.getenv("GO_MK_CGO_DEPS")) == "" {
		return false
	}

	if strings.TrimSpace(config.getenv("GO_MK_TARGET_GOOS")) == "" {
		return false
	}

	if strings.TrimSpace(config.getenv("GO_MK_TARGET_GOARCH")) == "" {
		return false
	}

	return true
}

// cacheManifestAbsolutePath resolves path relative to this process's working
// directory. A consumer's targets can run from a working directory that need
// not be the workspace root (the working_directory input on the reusable CI,
// release, build, and package workflows), so a relative cache path would be
// misresolved once handed to actions/cache, which always resolves its path:
// input from the workspace root regardless of any run step's
// working-directory. Falling back to the unresolved, slash-normalized form on
// a [filepath.Abs] error keeps the manifest usable.
func cacheManifestAbsolutePath(path string) string {
	absolute, absErr := filepath.Abs(path)
	if absErr != nil {
		return filepath.ToSlash(path)
	}

	return filepath.ToSlash(absolute)
}

// cgoCacheManifestPath returns the absolute cgo dependency-cache directory for
// the given target os/arch, or "" when either is unset. See
// cacheManifestAbsolutePath for why the path is absolute.
func cgoCacheManifestPath(config cacheManifestConfig) string {
	goos := strings.TrimSpace(config.getenv("GO_MK_TARGET_GOOS"))
	goarch := strings.TrimSpace(config.getenv("GO_MK_TARGET_GOARCH"))
	if goos == "" || goarch == "" {
		return ""
	}

	dir := strings.TrimSpace(config.getenv(goMKDirEnv))
	if dir == "" {
		dir = defaultGoMKDir
	}

	return cacheManifestAbsolutePath(filepath.Join(dir, "cgo", goos+"-"+goarch))
}

// lintCacheManifestPaths gives CI the cache paths for host, matrix, and
// nested module runs.
//
// A caller that pins GOLANGCI_LINT_CACHE gets that path back (resolved to an
// absolute form by cacheManifestAbsolutePath), because lintEnv leaves such a
// value alone and the cache lives wherever it points.
func lintCacheManifestPaths(config cacheManifestConfig) string {
	patterns := golangciCachePatterns()
	if pinned := strings.TrimSpace(config.getenv(lint.GolangciCacheEnv)); pinned != "" {
		patterns = []string{pinned}
	}

	resolved := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		resolved = append(resolved, cacheManifestAbsolutePath(pattern))
	}

	return strings.Join(resolved, "\n")
}

func buildCgoCacheManifest(config cacheManifestConfig, cgoPaths string) (string, error) {
	var builder strings.Builder
	builder.WriteString("repo_prefix\t")
	builder.WriteString(cacheManifestRepoPrefix())
	builder.WriteString("\n")
	builder.WriteString("cgo_deps\t")
	builder.WriteString(
		strings.Join(normalizeCacheManifestFields(config.getenv("GO_MK_CGO_DEPS")), " "),
	)
	builder.WriteString("\n")
	builder.WriteString("cgo_versions\t")
	builder.WriteString(
		strings.Join(normalizeCacheManifestFields(config.getenv("GO_MK_CGO_CACHE_VERSIONS")), " "),
	)
	builder.WriteString("\n")
	builder.WriteString("target_goos\t")
	builder.WriteString(strings.TrimSpace(config.getenv("GO_MK_TARGET_GOOS")))
	builder.WriteString("\n")
	builder.WriteString("target_goarch\t")
	builder.WriteString(strings.TrimSpace(config.getenv("GO_MK_TARGET_GOARCH")))
	builder.WriteString("\n")
	builder.WriteString("cgo_cache_path\t")
	builder.WriteString(cgoPaths)
	builder.WriteString("\n")

	compilerCommand := resolvedCgoCacheCompiler(config)
	builder.WriteString("compiler_command\t")
	builder.WriteString(compilerCommand)
	builder.WriteString("\n")
	compiler := cgoCacheCompilerFingerprint(compilerCommand)
	if compiler.available {
		builder.WriteString("compiler_dumpmachine\t")
		builder.WriteString(compiler.dumpMachine)
		builder.WriteString("\n")
		builder.WriteString("compiler_version\t")
		builder.WriteString(compiler.versionLine)
		builder.WriteString("\n")
	} else {
		builder.WriteString("compiler_unavailable\ttrue\n")
	}

	builder.WriteString("toolchain_id\t")
	builder.WriteString(strings.TrimSpace(config.getenv("GO_MK_CGO_TOOLCHAIN_ID")))
	builder.WriteString("\n")

	for _, hash := range collectCgoCacheInputHashes(config) {
		builder.WriteString("cgo_cache_input\t")
		builder.WriteString(hash.path)
		builder.WriteString("\t")
		builder.WriteString(hash.digest)
		builder.WriteString("\n")
	}

	makefileHashes, makefileErr := collectCgoCacheMakefileHashes()
	if makefileErr != nil {
		return "", makefileErr
	}

	for _, hash := range makefileHashes {
		builder.WriteString("file\t")
		builder.WriteString(hash.path)
		builder.WriteString("\t")
		builder.WriteString(hash.digest)
		builder.WriteString("\n")
	}

	return builder.String(), nil
}

func resolvedCgoCacheCompiler(config cacheManifestConfig) string {
	if compiler := strings.TrimSpace(config.getenv(lint.CompilerOverrideEnv)); compiler != "" {
		return compiler
	}

	if compiler := strings.TrimSpace(config.getenv("CC")); compiler != "" {
		return compiler
	}

	return "cc"
}

type cgoCacheCompilerMetadata struct {
	dumpMachine string
	versionLine string
	available   bool
}

func cgoCacheCompilerFingerprint(compilerCommand string) cgoCacheCompilerMetadata {
	dumpMachine, dumpErr := cgoCacheCompilerOutput(compilerCommand, "-dumpmachine")
	versionOutput, versionErr := cgoCacheCompilerOutput(compilerCommand, "--version")
	if dumpErr != nil || versionErr != nil {
		var unavailable cgoCacheCompilerMetadata

		return unavailable
	}

	versionLines := strings.Split(strings.TrimRight(versionOutput, "\n"), "\n")
	versionLine := ""
	if len(versionLines) > 0 {
		versionLine = versionLines[0]
	}

	return cgoCacheCompilerMetadata{
		dumpMachine: strings.TrimSpace(dumpMachine),
		versionLine: strings.TrimSpace(versionLine),
		available:   true,
	}
}

func cgoCacheCompilerOutput(compilerCommand string, arg string) (string, error) {
	slog.Info("cache-manifest cgo compiler probe", slog.String("arg", arg))
	// Preserve quoted compiler paths when a wrapper precedes the compiler.
	fields, err := shlex.Split(compilerCommand)
	if err != nil {
		return "", recordOperationError("parse cgo compiler command", err)
	}

	if len(fields) == 0 {
		return "", errEmptyCompilerCommand
	}

	compiler, err := exec.LookPath(fields[0])
	if err != nil {
		slog.Error("locate cgo compiler", slog.Any("err", err))

		return "", fmt.Errorf("locate cgo compiler: %w", err)
	}

	args := make([]string, 0, len(fields))
	args = append(args, fields[1:]...)
	args = append(args, arg)
	output, err := cgoCompilerProbeOutput(compiler, args)
	if err != nil {
		return "", err
	}

	return string(output), nil
}

// cgoCompilerProbeOutput runs the resolved program with explicit argv. The
// command never interprets compiler configuration as shell source.
func cgoCompilerProbeOutput(compiler string, args []string) ([]byte, error) {
	output, err := exec.CommandContext(context.Background(), compiler, args...).Output()
	if err != nil {
		slog.Error("run cgo compiler probe", slog.Any("err", err))

		return nil, fmt.Errorf("run cgo compiler probe: %w", err)
	}

	return output, nil
}

func collectCgoCacheInputHashes(config cacheManifestConfig) []cacheManifestFileHash {
	inputs := cacheManifestSortedUnique(
		normalizeCacheManifestFields(config.getenv("GO_MK_CGO_CACHE_INPUTS")),
	)

	hashes := make([]cacheManifestFileHash, 0, len(inputs))
	for _, input := range inputs {
		fileHash, hashErr := cacheManifestHashFile(input)
		if hashErr != nil {
			hashes = append(
				hashes,
				cacheManifestFileHash{
					path:   input,
					digest: "missing",
				},
			)

			continue
		}

		hashes = append(hashes, fileHash)
	}

	return hashes
}

func collectCgoCacheMakefileHashes() ([]cacheManifestFileHash, error) {
	paths := cacheManifestGitLsFiles(makefileName, "*.mk")

	return cacheManifestHashesForPaths(paths)
}

func normalizeCacheManifestFields(value string) []string {
	fields := make([]string, 0)

	for field := range strings.FieldsSeq(value) {
		if field == "" || field == "." {
			continue
		}

		normalized := collapseCacheManifestSlashes(field)
		normalized = strings.TrimPrefix(normalized, "./")
		normalized = strings.TrimSuffix(normalized, "/")
		fields = append(fields, normalized)
	}

	return fields
}

func collapseCacheManifestSlashes(value string) string {
	var builder strings.Builder
	lastWasSlash := false

	for _, character := range value {
		if character == '/' {
			if !lastWasSlash {
				builder.WriteRune(character)
			}

			lastWasSlash = true

			continue
		}

		builder.WriteRune(character)
		lastWasSlash = false
	}

	return builder.String()
}

func cacheManifestRepoPrefix() string {
	slog.Info("cache-manifest git repo prefix")
	command := exec.CommandContext(context.Background(), "git", "rev-parse", "--show-prefix")
	output, err := command.Output()
	if err != nil {
		return ""
	}

	prefix := strings.TrimRight(string(output), "\n")

	return strings.TrimSuffix(prefix, "/")
}

func cacheManifestPathIsTracked(path string) bool {
	slog.Info("cache-manifest check tracked path", slog.String("path", path))
	parent := deepestCacheManifestExistingParent(path)
	if parent == "" {
		return false
	}

	gitRootOutput, rootErr := exec.CommandContext(
		context.Background(),
		"git",
		"-C",
		parent,
		"rev-parse",
		"--show-toplevel",
	).Output()
	if rootErr != nil {
		return false
	}

	gitRoot := strings.TrimRight(string(gitRootOutput), "\n")
	if gitRoot == "" {
		return false
	}

	absolutePath := path
	if !filepath.IsAbs(path) {
		cwd, cwdErr := physicalWorkingDirectory()
		if cwdErr != nil {
			return false
		}

		absolutePath = filepath.Join(cwd, path)
	}

	relativePath := strings.TrimPrefix(absolutePath, gitRoot+string(os.PathSeparator))
	if exec.CommandContext(
		context.Background(),
		"git",
		"-C",
		gitRoot,
		"ls-files",
		"--error-unmatch",
		relativePath,
	).Run() == nil {
		return true
	}

	args := []string{"-C", gitRoot, "ls-files", "--", relativePath}
	output, outputErr := exec.CommandContext(context.Background(), "git", args...).Output()
	if outputErr != nil {
		return false
	}

	return strings.TrimSpace(string(output)) != ""
}

func deepestCacheManifestExistingParent(path string) string {
	parent := filepath.Dir(path)
	for parent != "." && parent != string(os.PathSeparator) {
		if _, err := os.Stat(parent); err == nil {
			return parent
		}

		parent = filepath.Dir(parent)
	}

	if _, err := os.Stat("."); err == nil {
		return "."
	}

	return ""
}

func physicalWorkingDirectory() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		slog.Error("read cache manifest working directory", slog.Any("err", err))

		return "", fmt.Errorf("read cache manifest working directory: %w", err)
	}

	physical, evalErr := filepath.EvalSymlinks(cwd)
	if evalErr == nil {
		return physical, nil
	}

	slog.Warn("using logical cache manifest working directory", slog.Any("err", evalErr))

	return cwd, nil
}

func cacheManifestSubmoduleStatus() string {
	if !fileExists(".gitmodules") {
		return ""
	}

	slog.Info("cache-manifest git submodule status")
	var builder strings.Builder
	builder.WriteString("submodules_begin\n")
	command := exec.CommandContext(
		context.Background(),
		"git",
		"submodule",
		"status",
		"--recursive",
	)
	output, _ := command.Output()
	builder.Write(output)
	builder.WriteString("submodules_end\n")

	return builder.String()
}

func collectCacheManifestTrackedHashes(
	config cacheManifestConfig,
) ([]cacheManifestFileHash, error) {
	paths := make([]string, 0)
	paths = append(paths, cacheManifestGitLsFiles(cacheManifestTrackedPathspecs...)...)

	for _, input := range normalizeCacheManifestFields(config.getenv("GO_MK_GENERATE_INPUTS")) {
		if input == "" {
			continue
		}

		paths = append(paths, cacheManifestGitLsFiles(input)...)
	}

	return cacheManifestHashesForPaths(paths)
}

// executableManifestLabel is the stable path label recorded for the running
// go-mk binary in the manifest. The real executable bytes are still hashed;
// only the label is fixed, so the cache key does not vary with the checkout or
// workspace directory the binary happens to run from.
const executableManifestLabel = "go-mk-executable"

func cacheManifestGitLsFiles(pathspecs ...string) []string {
	slog.Info("cache-manifest git ls-files", slog.Any("pathspecs", pathspecs))
	args := slices.Concat([]string{"ls-files", "--"}, pathspecs)
	output, err := exec.CommandContext(context.Background(), "git", args...).Output()
	if err != nil {
		return nil
	}

	return splitNonEmptyCacheManifestLines(string(output))
}

func collectCacheManifestImplementationHashes(
	config cacheManifestConfig,
) ([]cacheManifestFileHash, error) {
	hashes := make([]cacheManifestFileHash, 0)
	executableHash, executableErr := config.executableHash()
	if executableErr != nil {
		return nil, executableErr
	}

	hashes = append(hashes, executableHash)
	candidatePaths := []string{
		config.getenv("_GO_MK_SELF"),
		".make/go.mk",
	}
	candidateHashes, candidateErr := cacheManifestHashesForPaths(candidatePaths)
	if candidateErr != nil {
		return nil, candidateErr
	}

	hashes = append(hashes, candidateHashes...)

	return hashes, nil
}

func cacheManifestHashesForPaths(paths []string) ([]cacheManifestFileHash, error) {
	uniquePaths := cacheManifestSortedUnique(paths)

	hashes := make([]cacheManifestFileHash, 0, len(uniquePaths))
	for _, path := range uniquePaths {
		if path == "" || !fileExists(path) {
			continue
		}

		// A file that exists but cannot be hashed (a permission or read error)
		// must fail the manifest rather than be omitted, so a missing input can
		// never silently reuse a stale cache. This matches the prior shell
		// script's set -euo pipefail behavior.
		fileHash, hashErr := cacheManifestHashFile(path)
		if hashErr != nil {
			return nil, hashErr
		}

		hashes = append(hashes, fileHash)
	}

	return hashes, nil
}

func cacheManifestHashFile(path string) (cacheManifestFileHash, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		slog.Error("read file for cache manifest", slog.Any("err", err))

		return cacheManifestFileHash{}, fmt.Errorf("read file for cache manifest: %w", err)
	}

	digest := sha256.Sum256(data)

	return cacheManifestFileHash{
		path:   path,
		digest: hex.EncodeToString(digest[:]),
	}, nil
}

func runningExecutableHash() (cacheManifestFileHash, error) {
	executablePath, err := os.Executable()
	if err != nil {
		slog.Error("locate engine for cache manifest", slog.Any("err", err))

		return cacheManifestFileHash{}, fmt.Errorf("locate engine for cache manifest: %w", err)
	}

	fileHash, hashErr := cacheManifestHashFile(executablePath)
	if hashErr != nil {
		return cacheManifestFileHash{}, hashErr
	}

	fileHash.path = executableManifestLabel

	return fileHash, nil
}

func cacheManifestSortedUnique(paths []string) []string {
	seen := make(map[string]struct{}, len(paths))

	unique := make([]string, 0, len(paths))
	for _, path := range paths {
		if _, ok := seen[path]; ok {
			continue
		}

		seen[path] = struct{}{}
		unique = append(unique, path)
	}

	sort.Strings(unique)

	return unique
}

func splitNonEmptyCacheManifestLines(text string) []string {
	lines := make([]string, 0)

	for line := range strings.SplitSeq(text, "\n") {
		if line == "" {
			continue
		}

		lines = append(lines, line)
	}

	return lines
}

func writeCacheManifestGitHubOutputs(path string, result cacheManifestResult) error {
	if path == "" {
		return nil
	}

	values := map[string]string{
		"generated_cache_enabled":             result.enabled,
		"generated_cache_requires_submodules": result.requiresSubmodules,
		"generated_cache_paths":               result.paths,
		"generated_cache_key":                 result.key,
		"generated_cache_warnings":            result.warnings,
		"cgo_cache_enabled":                   result.cgoEnabled,
		"cgo_cache_paths":                     result.cgoPaths,
		"cgo_cache_key":                       result.cgoKey,
		"lint_cache_paths":                    result.lintCachePaths,
	}
	delimiter, delimiterErr := cacheManifestOutputDelimiterFor(values)
	if delimiterErr != nil {
		return delimiterErr
	}

	var output strings.Builder

	for _, name := range cacheManifestOutputNames {
		output.WriteString(name + "<<" + delimiter + "\n" + values[name] + "\n" + delimiter + "\n")
	}

	err := cioutput.Write(path, output.String())

	return recordOperationError("write cache manifest outputs", err)
}

// cacheManifestOutputDelimiterFor returns a heredoc delimiter that no value can
// prematurely terminate. A GitHub Actions heredoc ends at a line exactly equal
// to the delimiter, so if any value already contains such a line the stable
// delimiter is extended with random hex until it is collision-free. The common
// case keeps the fixed delimiter, since real values are booleans, a sha256 hex
// key, and file paths.
func cacheManifestOutputDelimiterFor(values map[string]string) (string, error) {
	delimiter := cacheManifestOutputDelimiter
	for cacheManifestValuesContainDelimiter(values, delimiter) {
		suffix, err := cacheManifestRandomSuffix()
		if err != nil {
			return "", err
		}

		delimiter = cacheManifestOutputDelimiter + "-" + suffix
	}

	return delimiter, nil
}

func cacheManifestValuesContainDelimiter(values map[string]string, delimiter string) bool {
	for _, value := range values {
		if slices.Contains(strings.Split(value, "\n"), delimiter) {
			return true
		}
	}

	return false
}

func cacheManifestRandomSuffix() (string, error) {
	buffer := make([]byte, cacheManifestDelimiterRandomBytes)
	if _, err := rand.Read(buffer); err != nil {
		slog.Error("generate cache manifest delimiter", slog.Any("err", err))

		return "", fmt.Errorf("generate cache manifest delimiter: %w", err)
	}

	return hex.EncodeToString(buffer), nil
}
