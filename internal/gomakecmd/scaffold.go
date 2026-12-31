package gomakecmd

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const (
	goModulePathEnv = "GO_MODULE_PATH"
	goVanityRootEnv = "GO_VANITY_ROOT"
)

const (
	errConflictingScaffoldModes  sentinelError = "--library and --binary are mutually exclusive"
	errEmptyScaffoldModule       sentinelError = "module path is empty"
	errMissingScaffoldGo         sentinelError = "go command not found on PATH"
	errCannotInferScaffoldModule sentinelError = "no go.mod found and could not infer a module path. " +
		"Pass --module=<path> or set GO_MODULE_PATH"
	errInteractiveModulePrompt        sentinelError = "cannot prompt for a module path"
	errMissingScaffoldModuleDirective sentinelError = "could not read module from go.mod"
)

//go:embed scaffold_assets/bootstrap.mk scaffold_assets/bootstrap_header.tmpl scaffold_assets/Makefile.tmpl
//go:embed scaffold_assets/ci.yml scaffold_assets/release.yml
var scaffoldAssetFS embed.FS

var scaffoldBinaryNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

const (
	defaultScaffoldVanityRoot  = "goodkind.io"
	goMakefileEngineModule     = "goodkind.io/go-makefile"
	scaffoldAssetsDirectory    = "scaffold_assets"
	makefileAssetPath          = scaffoldAssetsDirectory + "/Makefile.tmpl"
	bootstrapMkAssetPath       = scaffoldAssetsDirectory + "/bootstrap.mk"
	bootstrapHeaderAssetPath   = scaffoldAssetsDirectory + "/bootstrap_header.tmpl"
	ciWorkflowAssetPath        = scaffoldAssetsDirectory + "/ci.yml"
	ciWorkflowPath             = ".github/workflows/ci.yml"
	releaseWorkflowAssetPath   = scaffoldAssetsDirectory + "/release.yml"
	releaseWorkflowPath        = ".github/workflows/release.yml"
	releaseReusableWorkflowRef = "agoodkind/go-makefile/.github/workflows/_release.yml"
	ciReusableWorkflowRef      = "agoodkind/go-makefile/.github/workflows/_ci.yml"
	cgoInputKey                = "cgo"
	workingDirectoryInputKey   = "working_directory"
	generatedMakefileFirstLine = "# `make help` is the canonical source of truth for every target this repo"
	makefileHeaderBeginMarker  = "# BEGIN go-makefile managed header"
	makefileHeaderEndMarker    = "# END go-makefile managed header"
	makefileIncludeBeginMarker = "# BEGIN go-makefile managed include"
	makefileIncludeEndMarker   = "# END go-makefile managed include"
)

type scaffoldOptions struct {
	modulePath   string
	vanityRoot   string
	forceLibrary bool
	forceBinary  bool
	yes          bool
	stdin        *os.File
	stdout       io.Writer
	stderr       io.Writer
}

type scaffoldContext struct {
	Binary           string
	Cmd              string
	Layout           string
	Vpkg             string
	BaseURL          string
	BootstrapInclude string
}

type generatedMakefileKey string

const (
	generatedKeyBinary      generatedMakefileKey = "BINARY"
	generatedKeyCmd         generatedMakefileKey = "CMD"
	generatedKeyVpkg        generatedMakefileKey = "VPKG"
	generatedKeyLibrary     generatedMakefileKey = "LIBRARY"
	generatedKeyGoMkModules generatedMakefileKey = "GO_MK_MODULES"
)

func registerScaffoldCommand(root *cobra.Command) {
	var options scaffoldOptions
	command := &cobra.Command{
		Use:     "scaffold",
		Aliases: []string{"bootstrap"},
		Short:   "Scaffold or repair a Go repo against go-makefile",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			options.stdin = os.Stdin
			options.stdout = os.Stdout
			options.stderr = os.Stderr
			recordedExit = statusFromError(runScaffold(options))

			return nil
		},
	}
	command.Flags().StringVar(&options.modulePath, "module", "", "module path for go mod init")
	command.Flags().StringVar(
		&options.vanityRoot,
		"vanity",
		"",
		"vanity import root for inferred modules",
	)
	command.Flags().BoolVar(&options.forceLibrary, "library", false, "force library layout")
	command.Flags().BoolVar(&options.forceBinary, "binary", false, "force binary layout")
	command.Flags().BoolVarP(
		&options.yes,
		"yes",
		"y",
		false,
		"accept inferred values without prompting",
	)
	root.AddCommand(command)
}

func runScaffold(options scaffoldOptions) error {
	slog.Info("scaffold repo")
	if options.stdout == nil {
		options.stdout = io.Discard
	}

	if options.stderr == nil {
		options.stderr = io.Discard
	}

	if options.stdin == nil {
		options.stdin = os.Stdin
	}

	if options.forceLibrary && options.forceBinary {
		return errConflictingScaffoldModes
	}

	modulePath, err := ensureGoModule(options)
	if err != nil {
		return err
	}

	layout, err := resolveScaffoldLayout(options)
	if err != nil {
		return err
	}

	context, err := buildScaffoldContext(modulePath, layout)
	if err != nil {
		return err
	}

	releaseBinary := releaseWorkflowBinary(context)
	if releaseBinary != "" && !isSafeScaffoldBinaryName(releaseBinary) {
		fmt.Fprintf(
			options.stderr,
			"warning: unsafe BINARY %q; skipping release workflow binary input\n",
			releaseBinary,
		)
		releaseBinary = ""
	}

	futureTrackedFiles := scaffoldManagedTrackedFiles(options.stderr)
	nestedRoot, isNested := nestedGitRepoRoot()
	printScaffoldSummary(options.stdout, modulePath, context)
	if err := reconcileMakefile(context, options.stdout, options.stderr); err != nil {
		return err
	}

	if err := reconcileBootstrapMk(options.stdout); err != nil {
		return err
	}

	if isNested {
		fmt.Fprintln(
			options.stdout,
			"skipping .github/workflows (nested module; manage workflows at repository root)",
		)
	} else {
		// The release caller is reconciled first because the CI caller copies its
		// cgo value, so a new repo's first run already agrees with its release.
		if err := reconcileReleaseWorkflow(releaseBinary, options.stdout); err != nil {
			return err
		}

		if err := reconcileCIWorkflow(options.stdout); err != nil {
			return err
		}
	}

	warnIfLocalGolangCI(options.stderr)
	if isNested && rootGitignoreCoversBuildDirs(nestedRoot) {
		fmt.Fprintln(
			options.stdout,
			"skipping .gitignore (repository root already ignores .gomk/ and .make/)",
		)
	} else {
		if err := reconcileGitignore(futureTrackedFiles, options.stdout); err != nil {
			return err
		}
	}

	if err := reconcileGoModTools(options.stdout); err != nil {
		return err
	}

	printScaffoldDone(options.stdout, isNested)

	return nil
}

func ensureGoModule(options scaffoldOptions) (string, error) {
	if fileExists(goModuleFilename) {
		return readModulePath(goModuleFilename)
	}

	modulePath, err := resolveNewModulePath(options)
	if err != nil {
		return "", err
	}

	if strings.TrimSpace(modulePath) == "" {
		return "", errEmptyScaffoldModule
	}

	if _, err := exec.LookPath("go"); err != nil {
		return "", errMissingScaffoldGo
	}

	fmt.Fprintf(options.stdout, "running: go mod init %s\n", modulePath)
	if err := runScaffoldProcess(
		"go",
		[]string{"mod", "init", modulePath},
		options.stdout,
		options.stderr,
	); err != nil {
		return "", err
	}

	return readModulePath(goModuleFilename)
}

func resolveNewModulePath(options scaffoldOptions) (string, error) {
	if strings.TrimSpace(options.modulePath) != "" {
		return strings.TrimSpace(options.modulePath), nil
	}

	if modulePath := strings.TrimSpace(os.Getenv(goModulePathEnv)); modulePath != "" {
		return modulePath, nil
	}

	inferred, err := inferModulePath(resolveVanityRoot(options))
	if err != nil {
		return "", err
	}

	if inferred == "" {
		return "", errCannotInferScaffoldModule
	}

	if term.IsTerminal(int(options.stdin.Fd())) && !options.yes {
		return promptWithDefault("module path", inferred, options.stdin, options.stderr)
	}

	if !options.yes {
		return "", commandError{
			kind: errInteractiveModulePrompt,
			message: "no go.mod and stdin is not a TTY. Pass --module=<path>, set GO_MODULE_PATH, " +
				"or add --yes to accept inferred value: " + inferred,
		}
	}

	return inferred, nil
}

func resolveVanityRoot(options scaffoldOptions) string {
	if strings.TrimSpace(options.vanityRoot) != "" {
		return strings.TrimSpace(options.vanityRoot)
	}

	if vanityRoot := strings.TrimSpace(os.Getenv(goVanityRootEnv)); vanityRoot != "" {
		return vanityRoot
	}

	return defaultScaffoldVanityRoot
}

func inferModulePath(vanityRoot string) (string, error) {
	if isInsideGitWorkTree() {
		remote, err := scaffoldGitOutput("config", "--get", "remote.origin.url")
		if err == nil {
			normalized := normalizeGitRemote(remote)
			if normalized != "" {
				return normalized, nil
			}
		}
	}

	workingDirectory, err := os.Getwd()
	if err != nil {
		return "", recordOperationError("resolve scaffold working directory", err)
	}

	baseName := filepath.Base(workingDirectory)
	if vanityRoot != "" && baseName != "" && baseName != string(filepath.Separator) {
		return vanityRoot + "/" + baseName, nil
	}

	return "", nil
}

func normalizeGitRemote(remoteURL string) string {
	remoteURL = strings.TrimSpace(remoteURL)
	if strings.HasPrefix(remoteURL, "git@") && strings.Contains(remoteURL, ":") {
		pathPart := strings.TrimPrefix(remoteURL, "git@")
		pathPart = strings.Replace(pathPart, ":", "/", 1)

		return strings.TrimSuffix(strings.TrimSuffix(pathPart, "/"), ".git")
	}

	if strings.HasPrefix(remoteURL, "http://") ||
		strings.HasPrefix(remoteURL, "https://") ||
		strings.HasPrefix(remoteURL, "ssh://") {
		pathPart := remoteURL
		if schemeIndex := strings.Index(pathPart, "://"); schemeIndex >= 0 {
			pathPart = pathPart[schemeIndex+len("://"):]
		}

		if userIndex := strings.Index(pathPart, "@"); userIndex >= 0 {
			pathPart = pathPart[userIndex+1:]
		}

		return strings.TrimSuffix(strings.TrimSuffix(pathPart, "/"), ".git")
	}

	return ""
}

func isInsideGitWorkTree() bool {
	slog.Info("scaffold inspect git work tree")
	command := exec.CommandContext(
		context.Background(),
		"git",
		"rev-parse",
		"--is-inside-work-tree",
	)
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		return false
	}

	return true
}

func promptWithDefault(
	question string,
	defaultValue string,
	stdin *os.File,
	stderr io.Writer,
) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err == nil {
		defer func() { _ = tty.Close() }()
		fmt.Fprintf(tty, "%s [%s]: ", question, defaultValue)
		answer, readErr := bufio.NewReader(tty).ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return "", recordOperationError("read scaffold input", readErr)
		}

		return defaultedAnswer(answer, defaultValue), nil
	}

	fmt.Fprintf(stderr, "%s [%s]: ", question, defaultValue)
	answer, readErr := bufio.NewReader(stdin).ReadString('\n')
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return "", recordOperationError("read scaffold input", readErr)
	}

	return defaultedAnswer(answer, defaultValue), nil
}

func defaultedAnswer(answer string, defaultValue string) string {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return defaultValue
	}

	return answer
}

func readModulePath(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", recordOperationError("open go.mod", err)
	}

	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[0] == "module" {
			return fields[1], nil
		}
	}

	if err := scanner.Err(); err != nil {
		return "", recordOperationError("read go.mod", err)
	}

	return "", errMissingScaffoldModuleDirective
}

func resolveScaffoldLayout(options scaffoldOptions) (string, error) {
	if options.forceLibrary {
		return "library", nil
	}

	if options.forceBinary {
		return scaffoldLayoutBinary, nil
	}

	directories, err := immediateSubdirectories("cmd")
	if err != nil {
		return "", err
	}

	if len(directories) > 0 {
		return scaffoldLayoutBinary, nil
	}

	rootMain, err := directoryBuildsCommand(".")
	if err != nil {
		return "", err
	}

	if rootMain {
		return scaffoldLayoutBinary, nil
	}

	return "library", nil
}

// The scaffold skips a file that the host build excludes, such as a
// //go:build ignore generator, and rejects a directory with two packages.
// [build.ImportDir] applies the host build constraints and returns that error.
func directoryBuildsCommand(dir string) (bool, error) {
	pkg, err := build.ImportDir(dir, 0)
	if _, ok := errors.AsType[*build.NoGoError](err); ok {
		return false, nil
	}

	if err != nil {
		slog.Error(
			"scaffold read root package",
			slog.String("dir", dir),
			slog.String("err", err.Error()),
		)

		return false, fmt.Errorf("read the Go package in %s: %w", dir, err)
	}

	return pkg.IsCommand(), nil
}

func buildScaffoldContext(modulePath string, layout string) (scaffoldContext, error) {
	context := scaffoldContext{
		Layout:           layout,
		BaseURL:          "https://raw.githubusercontent.com/agoodkind/go-makefile/main",
		BootstrapInclude: resolveBootstrapIncludePath(),
		Binary:           "",
		Cmd:              "",
		Vpkg:             "",
	}
	if layout != "binary" {
		return context, nil
	}

	binaryName := path.Base(modulePath)
	cmdPath := "./cmd/" + binaryName
	directories, err := immediateSubdirectories("cmd")
	if err != nil {
		return scaffoldContext{}, err
	}

	switch {
	case directoryExists(filepath.Join("cmd", binaryName)):
		// Prefer the command directory matching the module name.
	case len(directories) == 1:
		binaryName = directories[0]
		cmdPath = "./cmd/" + directories[0]
	case len(directories) == 0:
		rootMain, err := directoryBuildsCommand(".")
		if err != nil {
			return scaffoldContext{}, err
		}

		if rootMain {
			cmdPath = "."
		}
	}

	context.Binary = binaryName
	context.Cmd = cmdPath
	if directoryExists(filepath.Join("internal", "version")) {
		context.Vpkg = modulePath + "/internal/version"
	}

	return context, nil
}

func printScaffoldSummary(writer io.Writer, modulePath string, context scaffoldContext) {
	fmt.Fprintf(writer, "module:  %s\n", modulePath)
	fmt.Fprintf(writer, "layout:  %s\n", context.Layout)
	if context.Layout == "binary" {
		fmt.Fprintf(writer, "binary:  %s\n", context.Binary)
		fmt.Fprintf(writer, "cmd:     %s\n", context.Cmd)
	}

	fmt.Fprintln(writer)
}

func reconcileMakefile(context scaffoldContext, stdout io.Writer, stderr io.Writer) error {
	slog.Info("scaffold reconcile Makefile", slog.String("layout", context.Layout))
	rendered, err := renderMakefile(context)
	if err != nil {
		return err
	}

	if !fileExists(makefileName) {
		if err := writeConfinedFile(makefileName, []byte(rendered)); err != nil {
			return err
		}

		fmt.Fprintf(stdout, "created Makefile (%s)\n", context.Layout)

		return nil
	}

	existingBytes, err := readConfinedFile(makefileName)
	if err != nil {
		return err
	}

	if string(existingBytes) == rendered {
		fmt.Fprintln(stdout, "skipping Makefile (already current)")

		return nil
	}

	if isClearlyGeneratedMakefile(string(existingBytes)) {
		if err := writeConfinedFile(makefileName, []byte(rendered)); err != nil {
			return err
		}

		fmt.Fprintf(stdout, "updated Makefile (%s)\n", context.Layout)

		return nil
	}

	if updated, ok := replaceManagedMakefileSections(string(existingBytes), rendered); ok {
		if updated == string(existingBytes) {
			fmt.Fprintln(stdout, "skipping Makefile (already current)")

			return nil
		}

		if err := writeConfinedFile(makefileName, []byte(updated)); err != nil {
			return err
		}

		fmt.Fprintln(stdout, "updated Makefile managed sections")

		return nil
	}

	absolutePath, err := filepath.Abs(makefileName)
	if err != nil {
		absolutePath = makefileName
	}

	fmt.Fprintf(
		stderr,
		"warning: %s exists and appears customized; leaving it unchanged\n",
		absolutePath,
	)

	return nil
}

func renderMakefile(context scaffoldContext) (string, error) {
	templateBytes, err := scaffoldAssetFS.ReadFile(makefileAssetPath)
	if err != nil {
		return "", recordOperationError("read embedded Makefile template", err)
	}

	tmpl, err := template.New("Makefile.tmpl").Delims("[[", "]]").Option("missingkey=error").
		Parse(
			string(templateBytes),
		)
	if err != nil {
		return "", recordOperationError("parse Makefile template", err)
	}

	var output bytes.Buffer
	if err := tmpl.Execute(&output, context); err != nil {
		return "", recordOperationError("render Makefile template", err)
	}

	return output.String(), nil
}

func isClearlyGeneratedMakefile(content string) bool {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(content, makefileHeaderBeginMarker) &&
		!strings.HasPrefix(content, generatedMakefileFirstLine) {
		return false
	}

	sawManagedLine := false

	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if isManagedBootstrapIncludeLine(line) || line == ".DEFAULT_GOAL := check" {
			sawManagedLine = true

			continue
		}

		if !isGeneratedAssignment(line) {
			return false
		}

		sawManagedLine = true
	}

	return sawManagedLine
}

// replaceManagedMakefileSections replaces marked managed header and include
// blocks inside existing with the blocks from rendered, preserving custom lines
// outside the markers.
func replaceManagedMakefileSections(existing string, rendered string) (string, bool) {
	current := strings.ReplaceAll(existing, "\r\n", "\n")
	replacedAny := false

	if updated, ok := replaceManagedMakefileSection(
		current,
		rendered,
		makefileHeaderBeginMarker,
		makefileHeaderEndMarker,
	); ok {
		current = updated
		replacedAny = true
	}

	if updated, ok := replaceManagedMakefileSection(
		current,
		rendered,
		makefileIncludeBeginMarker,
		makefileIncludeEndMarker,
	); ok {
		current = updated
		replacedAny = true
	}

	return current, replacedAny
}

func replaceManagedMakefileSection(
	existing string,
	rendered string,
	beginMarker string,
	endMarker string,
) (string, bool) {
	newSection, ok := extractManagedMakefileSection(rendered, beginMarker, endMarker)
	if !ok {
		return "", false
	}

	beginIndex := strings.Index(existing, beginMarker)
	if beginIndex < 0 {
		return "", false
	}

	endOffset := strings.Index(existing[beginIndex:], endMarker)
	if endOffset < 0 {
		return "", false
	}

	endIndex := beginIndex + endOffset + len(endMarker)

	return existing[:beginIndex] + newSection + existing[endIndex:], true
}

func extractManagedMakefileSection(
	rendered string,
	beginMarker string,
	endMarker string,
) (string, bool) {
	normalized := strings.ReplaceAll(rendered, "\r\n", "\n")
	beginIndex := strings.Index(normalized, beginMarker)
	if beginIndex < 0 {
		return "", false
	}

	endOffset := strings.Index(normalized[beginIndex:], endMarker)
	if endOffset < 0 {
		return "", false
	}

	endIndex := beginIndex + endOffset + len(endMarker)

	return normalized[beginIndex:endIndex], true
}

func isGeneratedAssignment(line string) bool {
	key, _, ok := strings.Cut(line, ":=")
	if !ok {
		return false
	}

	switch generatedMakefileKey(strings.TrimSpace(key)) {
	case generatedKeyBinary,
		generatedKeyCmd,
		generatedKeyVpkg,
		generatedKeyLibrary,
		generatedKeyGoMkModules:
		return true
	default:
		return false
	}
}

func releaseWorkflowBinary(context scaffoldContext) string {
	if binary, ok := readMakefileAssignment(makefileName, "BINARY"); ok {
		return binary
	}

	return context.Binary
}

func isSafeScaffoldBinaryName(binary string) bool {
	return scaffoldBinaryNamePattern.MatchString(binary)
}

func readMakefileAssignment(filePath string, key string) (string, bool) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", false
	}

	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		name, value, ok := strings.Cut(line, ":=")
		if !ok {
			name, value, ok = strings.Cut(line, "=")
		}

		if !ok || strings.TrimSpace(name) != key {
			continue
		}

		return strings.TrimSpace(value), true
	}

	if err := scanner.Err(); err != nil {
		return "", false
	}

	return "", false
}

func isGoMakefileEngineRepo() bool {
	if !fileExists(filepath.Join(engineImplementationDirectory, bootstrapMkAssetPath)) &&
		!fileExists(filepath.Join(engineCommandDirectory, bootstrapMkAssetPath)) {
		return false
	}

	if !fileExists(goModuleFilename) {
		return false
	}

	modulePath, err := readModulePath(goModuleFilename)
	if err != nil {
		return false
	}

	return modulePath == goMakefileEngineModule
}

func consumerBootstrapMk(canonical []byte) []byte {
	headerBytes, err := scaffoldAssetFS.ReadFile(bootstrapHeaderAssetPath)
	if err != nil {
		return canonical
	}

	header := string(headerBytes)
	scanner := bufio.NewScanner(bytes.NewReader(canonical))
	var lines []string
	defineDepth := 0

	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "\t") {
			lines = append(lines, line)

			continue
		}

		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "define" {
			defineDepth++
			lines = append(lines, line)

			continue
		}

		if len(fields) == 1 && fields[0] == "endef" && defineDepth > 0 {
			defineDepth--
			lines = append(lines, line)

			continue
		}

		if defineDepth == 0 && strings.HasPrefix(strings.TrimLeft(line, " "), "#") {
			continue
		}

		lines = append(lines, line)
	}

	if err := scanner.Err(); err != nil {
		return canonical
	}

	var collapsed []string
	prevBlank := false

	for _, line := range lines {
		isBlank := strings.TrimSpace(line) == ""
		if isBlank && prevBlank {
			continue
		}

		collapsed = append(collapsed, line)
		prevBlank = isBlank
	}

	body := strings.TrimRight(strings.Join(collapsed, "\n"), "\n")
	if body == "" {
		return []byte(header + "\n")
	}

	return []byte(header + "\n" + body + "\n")
}

const bootstrapSourceMode = 0o644

func writeConsumerBootstrapMk(contents []byte) error {
	slog.Info("scaffold write bootstrap.mk")
	root, err := os.OpenRoot(".")
	if err != nil {
		return recordOperationError("open bootstrap directory", err)
	}

	defer func() { _ = root.Close() }()

	if _, err := root.Stat("bootstrap.mk"); err == nil {
		if err := root.Chmod("bootstrap.mk", bootstrapSourceMode); err != nil {
			return recordOperationError("set bootstrap.mk permissions", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return recordOperationError("inspect bootstrap.mk", err)
	}

	if err := root.WriteFile("bootstrap.mk", contents, 0o600); err != nil {
		return recordOperationError("write bootstrap.mk", err)
	}

	// The embedded source is public. Use its standard mode after writing it.
	return recordOperationError(
		"set bootstrap.mk permissions",
		root.Chmod("bootstrap.mk", bootstrapSourceMode),
	)
}

func setConsumerBootstrapMode() error {
	root, err := os.OpenRoot(".")
	if err != nil {
		return recordOperationError("open bootstrap directory", err)
	}

	defer func() { _ = root.Close() }()

	return recordOperationError(
		"set bootstrap.mk permissions",
		root.Chmod("bootstrap.mk", bootstrapSourceMode),
	)
}

func reconcileBootstrapMk(stdout io.Writer) error {
	slog.Info("scaffold reconcile bootstrap.mk")
	contents, err := scaffoldAssetFS.ReadFile(bootstrapMkAssetPath)
	if err != nil {
		return recordOperationError("read embedded bootstrap.mk", err)
	}

	if isGoMakefileEngineRepo() {
		fmt.Fprintln(stdout, "skipping bootstrap.mk (go-makefile engine repo)")

		return nil
	}

	if parentPath, ok := includedParentBootstrapMk(makefileName); ok {
		fmt.Fprintf(stdout, "skipping bootstrap.mk (uses %s)\n", parentPath)

		return nil
	}

	consumerContents := consumerBootstrapMk(contents)
	if !fileExists("bootstrap.mk") {
		if err := writeConsumerBootstrapMk(consumerContents); err != nil {
			return err
		}

		fmt.Fprintln(stdout, "created bootstrap.mk")

		return nil
	}

	existing, err := readConfinedFile("bootstrap.mk")
	if err != nil {
		return err
	}

	if bytes.Equal(existing, consumerContents) {
		info, err := os.Stat("bootstrap.mk")
		if err != nil {
			return recordOperationError("inspect existing bootstrap file", err)
		}

		if info.Mode().Perm() == bootstrapSourceMode {
			fmt.Fprintln(stdout, "skipping bootstrap.mk (already current)")

			return nil
		}

		if err := setConsumerBootstrapMode(); err != nil {
			return err
		}

		fmt.Fprintln(stdout, "updated bootstrap.mk")

		return nil
	}

	if err := writeConsumerBootstrapMk(consumerContents); err != nil {
		return err
	}

	fmt.Fprintln(stdout, "updated bootstrap.mk")

	return nil
}

// includedParentBootstrapMk reports whether makefilePath includes an existing
// bootstrap.mk from a parent directory, such as `include ../bootstrap.mk`.
func includedParentBootstrapMk(makefilePath string) (string, bool) {
	file, err := os.Open(makefilePath)
	if err != nil {
		return "", false
	}

	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}

		if fields[0] != "include" && fields[0] != "-include" {
			continue
		}

		for _, target := range fields[1:] {
			cleaned := path.Clean(filepath.ToSlash(target))
			if !strings.HasPrefix(cleaned, "../") || path.Base(cleaned) != "bootstrap.mk" {
				continue
			}

			if fileExists(filepath.FromSlash(cleaned)) {
				return cleaned, true
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return "", false
	}

	return "", false
}

func configuredBaselineFiles() []string {
	return []string{
		lintEnvDefault("GOLANGCI_LINT_BASELINE", ".golangci-lint-baseline.txt"),
		lintEnvDefault("GOCYCLO_BASELINE", ".gocyclo-baseline.txt"),
		lintEnvDefault("DEADCODE_BASELINE", ".deadcode-baseline.txt"),
		lintEnvDefault("STATICCHECK_EXTRA_BASELINE", ".staticcheck-extra-baseline.txt"),
	}
}

func configuredAppliedNoticesFile() string {
	return lintEnvDefault("GO_MK_APPLIED_NOTICES", ".go-mk-applied-notices")
}

func configuredScaffoldTrackedFiles() []string {
	trackedFiles := append([]string{}, configuredBaselineFiles()...)
	trackedFiles = append(trackedFiles, configuredAppliedNoticesFile())

	return trackedFiles
}

func scaffoldManagedTrackedFiles(stderr io.Writer) []string {
	managedFiles := make([]string, 0, len(configuredScaffoldTrackedFiles()))

	seen := make(map[string]bool, len(configuredScaffoldTrackedFiles()))
	for _, trackedFile := range configuredScaffoldTrackedFiles() {
		managedPath, ok := sanitizeScaffoldManagedPath(trackedFile)
		if !ok {
			fmt.Fprintf(
				stderr,
				"warning: scaffold skips non-repo tracked file %s; keep it tracked manually\n",
				trackedFile,
			)

			continue
		}

		if seen[managedPath] {
			continue
		}

		seen[managedPath] = true
		managedFiles = append(managedFiles, managedPath)
	}

	return managedFiles
}

func sanitizeScaffoldManagedPath(filePath string) (string, bool) {
	trimmedPath := strings.TrimSpace(filePath)
	if trimmedPath == "" {
		return "", false
	}

	cleanPath := filepath.Clean(trimmedPath)
	if filepath.IsAbs(cleanPath) {
		return "", false
	}

	if cleanPath == "." || cleanPath == ".." {
		return "", false
	}

	if strings.HasPrefix(cleanPath, ".."+string(filepath.Separator)) {
		return "", false
	}

	normalizedPath := path.Clean(filepath.ToSlash(cleanPath))
	if normalizedPath == "." || normalizedPath == ".." || strings.HasPrefix(normalizedPath, "../") {
		return "", false
	}

	return normalizedPath, true
}

func warnIfLocalGolangCI(stderr io.Writer) {
	slog.Info("scaffold inspect golangci config")
	if fileExists(".golangci.yml") {
		fmt.Fprintln(
			stderr,
			"warning: .golangci.yml exists in project root. "+
				"The central go-makefile/golangci.yml fetched into .make/golangci.yml is the canonical config; "+
				"the per-repo file is ignored by GOLANGCI_LINT_FLAGS. "+
				"Remove it or move overrides upstream into go-makefile.",
		)
	}
}

func reconcileGitignore(trackedFiles []string, stdout io.Writer) error {
	slog.Info("scaffold reconcile gitignore")
	managedEntries := scaffoldGitignoreEntries(trackedFiles)
	if !fileExists(".gitignore") {
		contents := strings.Join(managedEntries, "\n") + "\n"
		if err := writeConfinedFile(".gitignore", []byte(contents)); err != nil {
			return err
		}

		fmt.Fprintln(stdout, "created .gitignore")

		return nil
	}

	contents, err := readConfinedFile(".gitignore")
	if err != nil {
		return err
	}

	missingEntries := missingGitignoreEntries(string(contents), managedEntries)
	if len(missingEntries) == 0 {
		return nil
	}

	var builder strings.Builder
	builder.Write(contents)
	if len(contents) > 0 && !strings.HasSuffix(string(contents), "\n") {
		builder.WriteString("\n")
	}

	for _, entry := range missingEntries {
		builder.WriteString(entry)
		builder.WriteString("\n")
	}

	if err := writeConfinedFile(".gitignore", []byte(builder.String())); err != nil {
		return err
	}

	fmt.Fprintln(stdout, "updated .gitignore")

	return nil
}

// goMakefileManagedTools lists tool packages go-makefile installs directly.
// Bootstrap removes duplicate tool directives from consumers and preserves
// project tools such as buf and mockgen.
var goMakefileManagedTools = []string{
	"github.com/golangci/golangci-lint/v2/cmd/golangci-lint",
	"github.com/fzipp/gocyclo/cmd/gocyclo",
	"golang.org/x/tools/cmd/deadcode",
	"golang.org/x/tools/cmd/goimports",
	"golang.org/x/vuln/cmd/govulncheck",
	"mvdan.cc/gofumpt",
	"goodkind.io/go-makefile/staticcheck/cmd/staticcheck-extra",
}

func reconcileGoModTools(stdout io.Writer) error {
	slog.Info("scaffold reconcile go.mod tool directives")
	if !fileExists(goModuleFilename) {
		return nil
	}

	declared, err := goModToolDirectives()
	if err != nil {
		return err
	}

	managed := make(map[string]bool, len(goMakefileManagedTools))
	for _, toolPath := range goMakefileManagedTools {
		managed[toolPath] = true
	}

	dropArgs := []string{"mod", "edit"}
	droppedCount := 0

	for _, toolPath := range declared {
		if !managed[toolPath] {
			continue
		}

		dropArgs = append(dropArgs, "-droptool="+toolPath)
		droppedCount++
	}

	if droppedCount == 0 {
		return nil
	}

	if err := exec.CommandContext(context.Background(), "go", dropArgs...).Run(); err != nil {
		return recordOperationError("update tool directives", err)
	}

	fmt.Fprintf(
		stdout,
		"removed %d go-makefile-managed tool directive(s) from go.mod; run `go mod tidy` to prune their dependencies\n",
		droppedCount,
	)

	return nil
}

// goModToolDirectives returns the tool directive paths declared in the current
// module's go.mod, read via `go mod edit -json`.
func goModToolDirectives() ([]string, error) {
	slog.Info("scaffold read go.mod tool directives")
	output, err := exec.CommandContext(context.Background(), "go", "mod", "edit", "-json").Output()
	if err != nil {
		return nil, recordOperationError("read tool directives", err)
	}

	var parsed struct {
		Tool []struct {
			Path string `json:"Path"`
		} `json:"Tool"`
	}
	if err := json.Unmarshal(output, &parsed); err != nil {
		return nil, recordOperationError("decode tool directives", err)
	}

	toolPaths := make([]string, 0, len(parsed.Tool))
	for _, tool := range parsed.Tool {
		toolPaths = append(toolPaths, tool.Path)
	}

	return toolPaths, nil
}

func scaffoldGitignoreEntries(trackedFiles []string) []string {
	// go.work stays untracked: it is per-developer, and go.mk regenerates it on
	// demand from GO_MK_WORKSPACE_USE for routing the module proxy cannot resolve
	// on its own, so the workspace file is never committed.
	entries := []string{".gomk/", ".make/", goWorkspaceFilename, goWorkspaceSumFilename}
	seen := map[string]bool{
		".gomk/":               true,
		".make/":               true,
		goWorkspaceFilename:    true,
		goWorkspaceSumFilename: true,
	}

	for _, trackedFile := range trackedFiles {
		for _, entry := range gitignoreAllowlistEntries(trackedFile) {
			if seen[entry] {
				continue
			}

			seen[entry] = true
			entries = append(entries, entry)
		}
	}

	return entries
}

func gitignoreAllowlistEntries(filePath string) []string {
	pathParts := strings.Split(path.Clean(filePath), "/")
	entries := make([]string, 0, len(pathParts))
	currentPath := ""

	for index, pathPart := range pathParts {
		if currentPath == "" {
			currentPath = pathPart
		} else {
			currentPath += "/" + pathPart
		}

		if index < len(pathParts)-1 {
			entries = append(entries, "!"+currentPath+"/")

			continue
		}

		entries = append(entries, "!"+currentPath)
	}

	return entries
}

func missingGitignoreEntries(contents string, entries []string) []string {
	missingEntries := make([]string, 0, len(entries))
	for _, entry := range entries {
		if hasLine(contents, entry) {
			continue
		}

		missingEntries = append(missingEntries, entry)
	}

	return missingEntries
}

func hasLine(contents string, expected string) bool {
	scanner := bufio.NewScanner(strings.NewReader(contents))
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == expected {
			return true
		}
	}

	return false
}

func printScaffoldDone(writer io.Writer, isNested bool) {
	fmt.Fprintln(writer)
	fmt.Fprintln(writer, "done.")
	fmt.Fprintln(writer)
	fmt.Fprintln(
		writer,
		"Lint and build are centralized in go-makefile. The canonical entry points are:",
	)
	fmt.Fprintln(writer)
	fmt.Fprintln(writer, "  make build   vet + full lint chain + govulncheck, then go build")
	fmt.Fprintln(writer, "  make test    run tests")
	fmt.Fprintln(writer, "  make fmt     apply gofumpt + goimports")
	fmt.Fprintln(writer)
	if isNested {
		fmt.Fprintln(
			writer,
			"Commit Makefile. Child modules can share a parent bootstrap.mk by pointing",
		)
		fmt.Fprintln(writer, "the include line at ../bootstrap.mk (or ../../bootstrap.mk).")
	} else {
		fmt.Fprintln(
			writer,
			"Commit Makefile, bootstrap.mk, .github/workflows/ci.yml, and .gitignore.",
		)
		fmt.Fprintln(
			writer,
			"Child modules in a multi-module repo can point their Makefile include at",
		)
		fmt.Fprintln(writer, "../bootstrap.mk instead of committing duplicate bootstrap.mk copies.")
	}

	fmt.Fprintln(
		writer,
		"Commit baseline files or .go-mk-applied-notices only after a baseline or notice run creates them.",
	)
	fmt.Fprintln(
		writer,
		"Run 'make help' for the full target list, including per-linter sub-targets",
	)
	fmt.Fprintln(
		writer,
		"and baseline-refresh targets. Do not add project-local lint, deadcode, audit,",
	)
	fmt.Fprintln(
		writer,
		"or staticcheck targets; doing so splits enforcement and lets agents bypass",
	)
	fmt.Fprintln(writer, "the central rules.")
}

func immediateSubdirectories(directoryPath string) ([]string, error) {
	entries, err := os.ReadDir(directoryPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, recordOperationError("list immediate module subdirectories", err)
	}

	directories := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			directories = append(directories, entry.Name())
		}
	}

	return directories, nil
}

func directoryExists(directoryPath string) bool {
	info, ok := inspectAuthorizedPath(directoryPath)

	return ok && info.IsDir()
}

func fileExists(filePath string) bool {
	info, err := os.Stat(filePath)
	if err != nil {
		return false
	}

	return !info.IsDir()
}

func runScaffoldProcess(name string, args []string, stdout io.Writer, stderr io.Writer) error {
	slog.Info("scaffold run process", slog.String("command", name), slog.Int("args", len(args)))
	command := exec.CommandContext(context.Background(), name, args...)
	command.Stdout = stdout
	command.Stderr = stderr

	return recordOperationError("run scaffold command", command.Run())
}

func scaffoldGitOutput(args ...string) (string, error) {
	return loggedGitOutput("scaffold git", args...)
}

func isManagedBootstrapIncludeLine(line string) bool {
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[0] != "include" {
		return false
	}

	cleaned := path.Clean(filepath.ToSlash(fields[1]))
	if cleaned == "bootstrap.mk" {
		return true
	}

	return strings.HasPrefix(cleaned, "../") && path.Base(cleaned) == "bootstrap.mk"
}

func nestedGitRepoRoot() (string, bool) {
	if !isInsideGitWorkTree() {
		return "", false
	}

	topLevel, err := scaffoldGitOutput("rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(topLevel) == "" {
		return "", false
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "", false
	}

	cleanTop, err := filepath.EvalSymlinks(strings.TrimSpace(topLevel))
	if err != nil {
		cleanTop = filepath.Clean(strings.TrimSpace(topLevel))
	}

	cleanCwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		cleanCwd = filepath.Clean(cwd)
	}

	if cleanTop == cleanCwd {
		return "", false
	}

	return cleanTop, true
}

func resolveBootstrapIncludePath() string {
	repoRoot, ok := nestedGitRepoRoot()
	if !ok {
		return "bootstrap.mk"
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "bootstrap.mk"
	}

	cleanCwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		cleanCwd = filepath.Clean(cwd)
	}

	dir := filepath.Dir(cleanCwd)

	for {
		candidate := filepath.Join(dir, "bootstrap.mk")
		if fileExists(candidate) {
			if rel, relErr := filepath.Rel(cleanCwd, candidate); relErr == nil {
				return filepath.ToSlash(rel)
			}
		}

		if dir == repoRoot {
			break
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}

		dir = parent
	}

	return "bootstrap.mk"
}

func rootGitignoreCoversBuildDirs(repoRoot string) bool {
	contents, err := os.ReadFile(filepath.Join(repoRoot, ".gitignore"))
	if err != nil {
		return false
	}

	text := string(contents)
	hasGomk := hasLine(text, ".gomk/") || hasLine(text, ".gomk")
	hasMake := hasLine(text, ".make/") || hasLine(text, ".make")

	return hasGomk && hasMake
}
