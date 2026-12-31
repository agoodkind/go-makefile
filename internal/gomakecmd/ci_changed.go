// ci-changed reports whether a CI push touched anything the Go build or
// tests depend on, so the reusable workflow can skip the gate work on an
// irrelevant push without ever skipping the matrix jobs that publish
// required checks. The answer comes from the Go toolchain (go list -e)
// plus build-config, submodule, workspace, and declared codegen-input
// paths, never from a path glob, and every uncertain case fails safe to
// "changed" so a wrong answer over-runs rather than wrongly skips. This
// file owns the git/go process boundary and the GITHUB_OUTPUT write; the
// decision itself is the pure decideChanged.

package gomakecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"goodkind.io/go-makefile/internal/cioutput"
	"goodkind.io/go-makefile/internal/lint"
)

const (
	diffHeadEnv        = "GO_MK_DIFF_HEAD"
	eventNameEnv       = "GO_MK_EVENT_NAME"
	diffBaseEnv        = "GO_MK_DIFF_BASE"
	diffBaseIsExactEnv = "GO_MK_DIFF_BASE_IS_EXACT"
	refNameEnv         = "GO_MK_REF_NAME"
	generateEnv        = "GO_MK_GENERATE"
	generateInputsEnv  = "GO_MK_GENERATE_INPUTS"
)

const (
	ciTrueValue                     = "true"
	makefileName                    = "Makefile"
	goModuleFilename                = "go.mod"
	goSumFilename                   = "go.sum"
	goWorkspaceFilename             = "go.work"
	goWorkspaceSumFilename          = "go.work.sum"
	missingGitConfigEntryExitStatus = 1
	gitConfigMinimumFieldCount      = 2
)

// zeroSHA is the all-zero before-commit GitHub sends for the first push to
// a new branch.
const zeroSHA = "0000000000000000000000000000000000000000"

// ciChangedConfig injects the git, go, and environment seams so the
// decision is unit-testable without spawning git or the Go toolchain.
type ciChangedConfig struct {
	eventName      string
	base           string
	baseIsExact    bool
	head           string
	defaultBranch  string
	refName        string
	workspaceUse   string
	generate       string
	generateInputs string
	outputPath     string
	prefix         string
	baseInHistory  func(base string) bool
	mergeBase      func(defaultBranch, head string) (string, bool)
	diffNames      func(base, head string) ([]string, error)
	sourceFiles    func() ([]string, error)
	submoduleDirs  func() ([]string, error)
	stdout         func(string)
}

// ciChangeInputs holds everything the pure decision needs, all as repo-root
// relative slash paths.
type ciChangeInputs struct {
	changedPaths  []string
	sourceFiles   []string
	submoduleDirs []string
	workspaceDirs []string
	generateDirs  []string
}

// goListPackage lists the go list fields for build and test inputs.
// Embedded files and C sources count as inputs.
//
// Error and DepsErrors are what -e reports instead of failing. A package
// that did not load contributes a partial file list, so a caller that must
// see every input reads these; ci-changed does not, because it already
// fails safe to running the gates whenever go list itself fails.
type goListPackage struct {
	Dir             string        `json:"Dir"`
	Standard        bool          `json:"Standard"`
	Error           *goListError  `json:"Error"`
	DepsErrors      []goListError `json:"DepsErrors"`
	GoFiles         []string      `json:"GoFiles"`
	CgoFiles        []string      `json:"CgoFiles"`
	CFiles          []string      `json:"CFiles"`
	CXXFiles        []string      `json:"CXXFiles"`
	MFiles          []string      `json:"MFiles"`
	HFiles          []string      `json:"HFiles"`
	FFiles          []string      `json:"FFiles"`
	SFiles          []string      `json:"SFiles"`
	SwigFiles       []string      `json:"SwigFiles"`
	SwigCXXFiles    []string      `json:"SwigCXXFiles"`
	SysoFiles       []string      `json:"SysoFiles"`
	EmbedFiles      []string      `json:"EmbedFiles"`
	TestGoFiles     []string      `json:"TestGoFiles"`
	XTestGoFiles    []string      `json:"XTestGoFiles"`
	TestEmbedFiles  []string      `json:"TestEmbedFiles"`
	XTestEmbedFiles []string      `json:"XTestEmbedFiles"`
}

// goListError is one load failure go list -e reports in place of exiting.
type goListError struct {
	Err string `json:"Err"`
}

// buildConfigBasenames identifies files that affect the gates in any
// module in the repository. For example, go.mod matches nested modules.
var buildConfigBasenames = map[string]struct{}{
	goModuleFilename:                  {},
	goSumFilename:                     {},
	goWorkspaceFilename:               {},
	goWorkspaceSumFilename:            {},
	makefileName:                      {},
	"bootstrap.mk":                    {},
	"golangci.yml":                    {},
	".gitmodules":                     {},
	".golangci-lint-baseline.txt":     {},
	".gocyclo-baseline.txt":           {},
	".deadcode-baseline.txt":          {},
	".staticcheck-extra-baseline.txt": {},
}

// sourceExtensions includes file types from go list, including new and
// deleted source files.
var sourceExtensions = map[string]struct{}{
	".go":      {},
	".c":       {},
	".h":       {},
	".cc":      {},
	".cpp":     {},
	".cxx":     {},
	".hpp":     {},
	".hxx":     {},
	".m":       {},
	".f":       {},
	".for":     {},
	".f90":     {},
	".s":       {},
	".swig":    {},
	".swigcxx": {},
	".syso":    {},
}

// runCIChanged resolves the git context and environment, then delegates to
// runCIChangedWith. A missing repo root means the diff cannot be scoped,
// so it runs every gate.
func runCIChanged() int {
	outputPath := strings.TrimSpace(os.Getenv(lint.GitHubOutputEnv))
	repoRoot, rootErr := loggedGitOutput("ci-changed git", "rev-parse", "--show-toplevel")
	if rootErr != nil {
		slog.Warn(
			"ci-changed could not resolve repo root; running all gates",
			slog.String("error", rootErr.Error()),
		)

		return emitChanged(outputPath, writeStdout, true, "git rev-parse failed; running all gates")
	}

	prefixRaw, _ := loggedGitOutput("ci-changed git", "rev-parse", "--show-prefix")
	prefix := filepath.ToSlash(prefixRaw)

	head := strings.TrimSpace(os.Getenv(diffHeadEnv))
	if head == "" {
		head = "HEAD"
	}

	config := ciChangedConfig{
		eventName: strings.TrimSpace(os.Getenv(eventNameEnv)),
		base:      strings.TrimSpace(os.Getenv(diffBaseEnv)),
		baseIsExact: strings.EqualFold(
			strings.TrimSpace(os.Getenv(diffBaseIsExactEnv)),
			ciTrueValue,
		),
		head:           head,
		defaultBranch:  strings.TrimSpace(os.Getenv(lint.DefaultBranchEnv)),
		refName:        strings.TrimSpace(os.Getenv(refNameEnv)),
		workspaceUse:   os.Getenv(workspaceUseEnv),
		generate:       strings.TrimSpace(os.Getenv(generateEnv)),
		generateInputs: os.Getenv(generateInputsEnv),
		outputPath:     outputPath,
		prefix:         prefix,
		baseInHistory:  func(base string) bool { return gitIsAncestor(base, head) },
		mergeBase:      gitMergeBase,
		diffNames:      gitDiffNames,
		sourceFiles:    func() ([]string, error) { return goListSourceFiles(repoRoot) },
		submoduleDirs:  func() ([]string, error) { return gitSubmoduleDirs(repoRoot) },
		stdout:         writeStdout,
	}

	return runCIChangedWith(config)
}

// runCIChangedWith applies the fail-safe gates, computes the changed paths
// and the build-input set, and emits the boolean. It always returns 0:
// detection is not a gate, and a non-zero exit would let the changes job
// fail and skip the matrix.
func runCIChangedWith(config ciChangedConfig) int {
	if config.eventName != "push" {
		return emitChanged(
			config.outputPath,
			config.stdout,
			true,
			"event "+config.eventName+" is not push; running all gates",
		)
	}

	base, baseReason := ciChangedBase(config)
	if baseReason != "" {
		return emitChanged(config.outputPath, config.stdout, true, baseReason)
	}

	changedPaths, diffErr := config.diffNames(base, config.head)
	if diffErr != nil {
		slog.Warn(
			"ci-changed git diff failed; running all gates",
			slog.String("error", diffErr.Error()),
		)

		return emitChanged(
			config.outputPath,
			config.stdout,
			true,
			"git diff failed; running all gates",
		)
	}

	if len(changedPaths) == 0 {
		return emitChanged(
			config.outputPath,
			config.stdout,
			false,
			"diff is empty; nothing to gate",
		)
	}

	generateDirs := generateInputDirs(config.generateInputs)
	if config.generate != "" && len(generateDirs) == 0 {
		return emitChanged(
			config.outputPath,
			config.stdout,
			true,
			"codegen declares no inputs; running all gates",
		)
	}

	source, listErr := config.sourceFiles()
	if listErr != nil {
		slog.Warn(
			"ci-changed go list failed; running all gates",
			slog.String("error", listErr.Error()),
		)

		return emitChanged(
			config.outputPath,
			config.stdout,
			true,
			"go list failed; running all gates",
		)
	}

	submodules, subErr := config.submoduleDirs()
	if subErr != nil {
		slog.Warn(
			"ci-changed submodule discovery failed; running all gates",
			slog.String("error", subErr.Error()),
		)

		return emitChanged(
			config.outputPath,
			config.stdout,
			true,
			"submodule discovery failed; running all gates",
		)
	}

	changed, reason := decideChanged(ciChangeInputs{
		changedPaths:  changedPaths,
		sourceFiles:   source,
		submoduleDirs: submodules,
		workspaceDirs: workspaceTriggerDirs(config.workspaceUse, config.prefix),
		generateDirs:  generateDirs,
	})

	return emitChanged(config.outputPath, config.stdout, changed, reason)
}

// ciChangedBase finds a diff base. An explanation asks the caller to run
// all gates when the branch history cannot provide one.
func ciChangedBase(config ciChangedConfig) (string, string) {
	if config.refName != "" && config.refName == config.defaultBranch {
		if config.base == "" || config.base == zeroSHA {
			return "", "no base commit (new branch); running all gates"
		}

		if !config.baseIsExact && !config.baseInHistory(config.base) {
			return "", "base commit " + config.base +
				" is not an ancestor of head (force push or shallow clone); running all gates"
		}

		return config.base, ""
	}

	mergeBase, found := config.mergeBase(config.defaultBranch, config.head)
	if !found {
		branch := displayDefaultBranch(config.defaultBranch)

		return "", "cannot compute merge-base with " + branch + "; running all gates"
	}

	return mergeBase, ""
}

// decideChanged returns whether any changed path is a Go build input. It
// stops at the first relevant path and reports it, so the summary names
// the trigger.
//
// GO_MK_GENERATE_INPUTS lists repository directories that trigger the
// gates. The caller runs every gate when a codegen target omits its
// inputs.
func decideChanged(inputs ciChangeInputs) (bool, string) {
	source := make(map[string]struct{}, len(inputs.sourceFiles))
	for _, file := range inputs.sourceFiles {
		source[file] = struct{}{}
	}

	for _, path := range inputs.changedPaths {
		if _, ok := source[path]; ok {
			return true, "Go build input changed: " + path
		}

		if hasSourceExtension(path) {
			return true, "source file changed: " + path
		}

		if isBuildConfigPath(path) {
			return true, "build configuration changed: " + path
		}

		if underAnyDir(path, inputs.submoduleDirs) {
			return true, "submodule changed: " + path
		}

		if underAnyDir(path, inputs.workspaceDirs) {
			return true, "workspace input changed: " + path
		}

		if underAnyDir(path, inputs.generateDirs) {
			return true, "declared codegen input changed: " + path
		}
	}

	return false, "no Go-relevant changes"
}

// hasSourceExtension checks for a Go or cgo source suffix.
func hasSourceExtension(path string) bool {
	_, ok := sourceExtensions[strings.ToLower(filepath.Ext(path))]

	return ok
}

// isBuildConfigPath matches build configuration by basename in any module.
// Make fragments and CI workflow files also trigger the gates.
func isBuildConfigPath(path string) bool {
	if _, ok := buildConfigBasenames[filepath.Base(path)]; ok {
		return true
	}

	if strings.HasSuffix(path, ".mk") {
		return true
	}

	return strings.HasPrefix(path, ".github/workflows/")
}

// underAnyDir reports whether a path is one of the directories or sits
// beneath one of them.
func underAnyDir(path string, dirs []string) bool {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}

		if path == dir || strings.HasPrefix(path, dir+"/") {
			return true
		}
	}

	return false
}

// workspaceTriggerDirs converts GO_MK_WORKSPACE_USE into repo-root
// directories that should trigger gates. The "." entry is dropped because
// the module itself is already covered by go list and build-config,
// leaving the vendored modules whose inputs go list cannot see on their
// own.
func workspaceTriggerDirs(workspaceUse, prefix string) []string {
	base := strings.TrimSuffix(prefix, "/")
	dirs := make([]string, 0)

	for field := range strings.FieldsSeq(workspaceUse) {
		if field == "." || field == "" {
			continue
		}

		joined := field
		if base != "" {
			joined = base + "/" + field
		}

		dirs = append(dirs, filepath.ToSlash(filepath.Clean(joined)))
	}

	return dirs
}

func displayDefaultBranch(defaultBranch string) string {
	if defaultBranch == "" {
		return "default branch"
	}

	return defaultBranch
}

// generateInputDirs converts GO_MK_GENERATE_INPUTS into repo-root
// directories that should trigger gates. The entries are already repo-root
// relative, so the parser only splits fields, drops ".", and normalizes
// separators.
func generateInputDirs(generateInputs string) []string {
	dirs := make([]string, 0)

	for field := range strings.FieldsSeq(generateInputs) {
		if field == "." || field == "" {
			continue
		}

		dirs = append(dirs, filepath.ToSlash(filepath.Clean(field)))
	}

	return dirs
}

// emitChanged prints the decision and appends it to GITHUB_OUTPUT when set.
// An output-file error produces a warning and preserves exit status zero.
func emitChanged(
	outputPath string,
	stdout func(string),
	changed bool,
	reason string,
) int {
	value := strconv.FormatBool(changed)

	stdout("ci-changed: " + value + " (" + reason + ")\n")
	if outputPath != "" {
		if err := cioutput.Write(outputPath, "changed="+value+"\n"); err != nil {
			slog.Warn("ci-changed could not write GITHUB_OUTPUT", slog.String("error", err.Error()))
		}
	}

	return 0
}

// gitIsAncestor reports whether base is an ancestor of head, which also
// requires base to exist locally. This is stricter than mere existence: a
// force push that rewrote history (base no longer reachable from head) or
// a shallow clone (base absent) makes it false, where the caller fails
// safe to running every gate.
func gitIsAncestor(base, head string) bool {
	slog.Info(
		"ci-changed verify base ancestry",
		slog.String("base", base),
		slog.String("head", head),
	)

	_, err := loggedGitOutput(
		"ci-changed git ancestry",
		"merge-base",
		"--is-ancestor",
		"--",
		base,
		head,
	)

	return err == nil
}

// gitDiffNames returns the repo-root-relative paths changed between base
// and head, including renames and deletions. It spawns a process, so it
// emits a boundary log.
func gitDiffNames(base, head string) ([]string, error) {
	out, err := loggedGitOutput(
		"ci-changed git diff",
		"diff",
		"--name-only",
		"--diff-filter=ACMRTD",
		base,
		head,
	)
	if err != nil {
		return nil, err
	}

	return splitNonEmptyLines(out), nil
}

// gitMergeBase returns the merge-base between HEAD and the default
// branch's remote-tracking ref. If the first attempt fails, it fetches
// that one branch once and retries before giving up.
func gitMergeBase(defaultBranch, head string) (string, bool) {
	defaultBranch = strings.TrimSpace(defaultBranch)
	if defaultBranch == "" {
		return "", false
	}

	defaultRef := "origin/" + defaultBranch
	base, err := loggedGitOutput("ci-changed git merge-base", "merge-base", defaultRef, head)
	if err == nil && base != "" {
		return base, true
	}

	slog.Warn(
		"ci-changed merge-base failed; fetching default branch and retrying",
		slog.String("default_ref", defaultRef),
		slog.String("head", head),
		slog.String("error", errString(err)),
	)
	if _, fetchErr := loggedGitOutput(
		"ci-changed git fetch default branch",
		"fetch",
		"--no-tags",
		"origin",
		defaultBranch,
	); fetchErr != nil {
		slog.Warn(
			"ci-changed fetch default branch failed",
			slog.String("default_ref", defaultRef),
			slog.String("error", fetchErr.Error()),
		)

		return "", false
	}

	base, err = loggedGitOutput("ci-changed git merge-base", "merge-base", defaultRef, head)
	if err != nil || base == "" {
		slog.Warn(
			"ci-changed merge-base retry failed",
			slog.String("default_ref", defaultRef),
			slog.String("head", head),
			slog.String("error", errString(err)),
		)

		return "", false
	}

	return base, true
}

func errString(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

// gitSubmoduleDirs reads the submodule paths from .gitmodules at the repo
// root. A repo with no .gitmodules, or one with no path entries, returns
// an empty slice. A genuine read failure (malformed or unreadable
// .gitmodules) returns an error so the caller fails safe rather than
// silently dropping submodule paths. It spawns a process when the file
// exists, so it emits a boundary log.
func gitSubmoduleDirs(root string) ([]string, error) {
	gitmodules := filepath.Join(root, ".gitmodules")
	if _, err := os.Stat(gitmodules); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}

		slog.Error("inspect submodule configuration", slog.Any("err", err))

		return nil, fmt.Errorf("inspect submodule configuration %q: %w", gitmodules, err)
	}

	out, err := loggedGitOutput(
		"ci-changed git submodules",
		"config",
		"--file",
		gitmodules,
		"--get-regexp",
		`^submodule\..*\.path$`,
	)
	if err != nil {
		// git config exits 1 when the regexp matches nothing, which is a normal
		// empty result, not a failure. Any other exit is a real read error.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == missingGitConfigEntryExitStatus {
			return nil, nil
		}

		return nil, err
	}

	dirs := make([]string, 0)

	for _, line := range splitNonEmptyLines(out) {
		fields := strings.Fields(line)
		if len(fields) >= gitConfigMinimumFieldCount {
			dirs = append(dirs, filepath.ToSlash(fields[len(fields)-1]))
		}
	}

	return dirs, nil
}

// loggedGoListOutput runs go list and returns its stdout. The -e flag
// keeps the package stream going when a generated embed target is absent,
// so detection can stay cheap and still see the package's .go files. It
// spawns a process, so it emits a boundary log.
func loggedGoListOutput() (string, error) {
	slog.Info("ci-changed go list deps")
	out, err := exec.CommandContext(
		context.Background(),
		"go",
		goListSubcommand,
		"-e",
		"-deps",
		"-json",
		"./...",
	).Output()
	if err != nil {
		slog.Error("list Go build dependencies", slog.Any("err", err))

		return "", fmt.Errorf("list Go build dependencies: %w", err)
	}

	return string(out), nil
}

// goListSourceFiles returns repository-relative build and test inputs from
// go list -e -deps -json. It excludes the standard library and any files
// outside the repository.
func goListSourceFiles(root string) ([]string, error) {
	out, err := loggedGoListOutput()
	if err != nil {
		return nil, err
	}

	decoder := json.NewDecoder(strings.NewReader(out))
	files := make([]string, 0)

	for decoder.More() {
		var pkg goListPackage
		if decodeErr := decoder.Decode(&pkg); decodeErr != nil {
			slog.Error("decode Go build dependencies", slog.Any("err", decodeErr))

			return nil, fmt.Errorf("decode Go build dependencies: %w", decodeErr)
		}

		if pkg.Standard || pkg.Dir == "" {
			continue
		}

		for _, group := range packageFileGroups(pkg) {
			for _, name := range group {
				rel, ok := repoRelative(root, filepath.Join(pkg.Dir, name))
				if ok {
					files = append(files, rel)
				}
			}
		}
	}

	return sortedUnique(files), nil
}

// packageFileGroups gathers every file-name slice that names a build or
// test input of one package.
func packageFileGroups(pkg goListPackage) [][]string {
	return [][]string{
		pkg.GoFiles,
		pkg.CgoFiles,
		pkg.CFiles,
		pkg.CXXFiles,
		pkg.MFiles,
		pkg.HFiles,
		pkg.FFiles,
		pkg.SFiles,
		pkg.SwigFiles,
		pkg.SwigCXXFiles,
		pkg.SysoFiles,
		pkg.EmbedFiles,
		pkg.TestGoFiles,
		pkg.XTestGoFiles,
		pkg.TestEmbedFiles,
		pkg.XTestEmbedFiles,
	}
}

// repoRelative converts an absolute path to a repo-root-relative slash
// path, reporting false when the path is outside the repo.
func repoRelative(root, full string) (string, bool) {
	rel, err := filepath.Rel(root, full)
	if err != nil {
		return "", false
	}

	rel = filepath.ToSlash(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}

	return rel, true
}

// splitNonEmptyLines splits text on newlines and drops blank lines.
func splitNonEmptyLines(text string) []string {
	lines := make([]string, 0)

	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			lines = append(lines, trimmed)
		}
	}

	return lines
}
