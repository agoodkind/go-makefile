package main

import (
	"bufio"
	"bytes"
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

//go:embed scaffold_assets/bootstrap.mk scaffold_assets/Makefile.tmpl scaffold_assets/ci.yml scaffold_assets/release.yml
//go:embed scaffold_assets/pr-labels.yml
var scaffoldAssetFS embed.FS

var scaffoldBinaryNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

const (
	defaultScaffoldVanityRoot  = "goodkind.io"
	goMakefileEngineModule     = "goodkind.io/go-makefile"
	makefileAssetPath          = "scaffold_assets/Makefile.tmpl"
	bootstrapMkAssetPath       = "scaffold_assets/bootstrap.mk"
	ciWorkflowAssetPath        = "scaffold_assets/ci.yml"
	ciWorkflowPath             = ".github/workflows/ci.yml"
	releaseWorkflowAssetPath   = "scaffold_assets/release.yml"
	releaseWorkflowPath        = ".github/workflows/release.yml"
	releaseReusableWorkflowRef = "agoodkind/go-makefile/.github/workflows/_release.yml"
	ciReusableWorkflowRef      = "agoodkind/go-makefile/.github/workflows/_ci.yml"
	cgoInputKey                = "cgo"
	workingDirectoryInputKey   = "working_directory"
	generatedMakefileFirstLine = "# `make help` is the canonical source of truth for every target this repo"
	consumerBootstrapMkHeader  = "# DO NOT MODIFY.\n" +
		"#\n" +
		"# Owned by go-makefile. This shim fetches the engine and includes go.mk.\n" +
		"# Refresh with: go-mk scaffold\n" +
		"# https://github.com/agoodkind/go-makefile\n"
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
	Binary  string
	Cmd     string
	Layout  string
	Vpkg    string
	BaseURL string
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
	options := scaffoldOptions{}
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
		return errors.New("--library and --binary are mutually exclusive")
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
	printScaffoldSummary(options.stdout, modulePath, context)
	if err := reconcileMakefile(context, options.stdout, options.stderr); err != nil {
		return err
	}

	if err := reconcileBootstrapMk(options.stdout); err != nil {
		return err
	}

	// The release caller is reconciled first because the CI caller copies its
	// cgo value, so a new repo's first run already agrees with its release.
	if err := reconcileReleaseWorkflow(releaseBinary, options.stdout); err != nil {
		return err
	}

	if err := reconcileCIWorkflow(options.stdout); err != nil {
		return err
	}
	if err := createPRLabelsWorkflow(options.stdout); err != nil {
		return err
	}

	warnIfLocalGolangCI(options.stderr)
	if err := reconcileGitignore(futureTrackedFiles, options.stdout); err != nil {
		return err
	}

	if err := reconcileGoModTools(options.stdout); err != nil {
		return err
	}

	printScaffoldDone(options.stdout)

	return nil
}

func ensureGoModule(options scaffoldOptions) (string, error) {
	if fileExists("go.mod") {
		return readModulePath("go.mod")
	}

	modulePath, err := resolveNewModulePath(options)
	if err != nil {
		return "", err
	}

	if strings.TrimSpace(modulePath) == "" {
		return "", errors.New("module path is empty")
	}

	if _, err := exec.LookPath("go"); err != nil {
		return "", errors.New("go command not found on PATH")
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

	return readModulePath("go.mod")
}

func resolveNewModulePath(options scaffoldOptions) (string, error) {
	if strings.TrimSpace(options.modulePath) != "" {
		return strings.TrimSpace(options.modulePath), nil
	}

	if modulePath := strings.TrimSpace(os.Getenv("GO_MODULE_PATH")); modulePath != "" {
		return modulePath, nil
	}

	inferred, err := inferModulePath(resolveVanityRoot(options))
	if err != nil {
		return "", err
	}

	if inferred == "" {
		return "", errors.New(
			"no go.mod found and could not infer a module path. Pass --module=<path> or set GO_MODULE_PATH",
		)
	}

	if term.IsTerminal(int(options.stdin.Fd())) && !options.yes {
		return promptWithDefault("module path", inferred, options.stdin, options.stderr)
	}

	if !options.yes {
		return "", fmt.Errorf(
			"no go.mod and stdin is not a TTY. Pass --module=<path>, set GO_MODULE_PATH, or add --yes to accept inferred value: %s",
			inferred,
		)
	}

	return inferred, nil
}

func resolveVanityRoot(options scaffoldOptions) string {
	if strings.TrimSpace(options.vanityRoot) != "" {
		return strings.TrimSpace(options.vanityRoot)
	}

	if vanityRoot := strings.TrimSpace(os.Getenv("GO_VANITY_ROOT")); vanityRoot != "" {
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
		return "", err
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
	command := exec.Command("git", "rev-parse", "--is-inside-work-tree")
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
			return "", readErr
		}

		return defaultedAnswer(answer, defaultValue), nil
	}

	fmt.Fprintf(stderr, "%s [%s]: ", question, defaultValue)
	answer, readErr := bufio.NewReader(stdin).ReadString('\n')
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return "", readErr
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
		return "", err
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
		return "", err
	}

	return "", errors.New("could not read module from go.mod")
}

func resolveScaffoldLayout(options scaffoldOptions) (string, error) {
	if options.forceLibrary {
		return "library", nil
	}

	if options.forceBinary {
		return "binary", nil
	}

	directories, err := immediateSubdirectories("cmd")
	if err != nil {
		return "", err
	}

	if len(directories) > 0 {
		return "binary", nil
	}

	rootMain, err := directoryBuildsCommand(".")
	if err != nil {
		return "", err
	}

	if rootMain {
		return "binary", nil
	}

	return "library", nil
}

// The scaffold skips a file that the host build excludes, such as a
// //go:build ignore generator, and rejects a directory with two packages.
// build.ImportDir applies the host build constraints and returns that error.
func directoryBuildsCommand(dir string) (bool, error) {
	pkg, err := build.ImportDir(dir, 0)
	var noGo *build.NoGoError
	if errors.As(err, &noGo) {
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
		Layout:  layout,
		BaseURL: "https://raw.githubusercontent.com/agoodkind/go-makefile/main",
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

	if directoryExists(filepath.Join("cmd", binaryName)) {
		cmdPath = "./cmd/" + binaryName
	} else if len(directories) == 1 {
		binaryName = directories[0]
		cmdPath = "./cmd/" + directories[0]
	} else if len(directories) == 0 {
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

	if !fileExists("Makefile") {
		if err := os.WriteFile("Makefile", []byte(rendered), 0o644); err != nil {
			return err
		}

		fmt.Fprintf(stdout, "created Makefile (%s)\n", context.Layout)

		return nil
	}

	existingBytes, err := os.ReadFile("Makefile")
	if err != nil {
		return err
	}

	if string(existingBytes) == rendered {
		fmt.Fprintln(stdout, "skipping Makefile (already current)")
		return nil
	}

	if isClearlyGeneratedMakefile(string(existingBytes)) {
		if err := os.WriteFile("Makefile", []byte(rendered), 0o644); err != nil {
			return err
		}

		fmt.Fprintf(stdout, "updated Makefile (%s)\n", context.Layout)

		return nil
	}

	absolutePath, err := filepath.Abs("Makefile")
	if err != nil {
		absolutePath = "Makefile"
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
		return "", err
	}

	tmpl, err := template.New("Makefile.tmpl").Delims("[[", "]]").Option("missingkey=error").
		Parse(
			string(templateBytes),
		)
	if err != nil {
		return "", err
	}

	var output bytes.Buffer
	if err := tmpl.Execute(&output, context); err != nil {
		return "", err
	}

	return output.String(), nil
}

func isClearlyGeneratedMakefile(content string) bool {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(content, generatedMakefileFirstLine) {
		return false
	}

	sawManagedLine := false

	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if line == "include bootstrap.mk" || line == ".DEFAULT_GOAL := check" {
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
	if binary, ok := readMakefileAssignment("Makefile", "BINARY"); ok {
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
	if !fileExists("cmd/go-mk/scaffold_assets/bootstrap.mk") {
		return false
	}

	if !fileExists("go.mod") {
		return false
	}

	modulePath, err := readModulePath("go.mod")
	if err != nil {
		return false
	}

	return modulePath == goMakefileEngineModule
}

func consumerBootstrapMk(canonical []byte) []byte {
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
		return []byte(consumerBootstrapMkHeader + "\n")
	}

	return []byte(consumerBootstrapMkHeader + "\n" + body + "\n")
}

func writeConsumerBootstrapMk(contents []byte) error {
	slog.Info("scaffold write bootstrap.mk")
	if fileExists("bootstrap.mk") {
		if err := os.Chmod("bootstrap.mk", 0o644); err != nil {
			return err
		}
	}

	return os.WriteFile("bootstrap.mk", contents, 0o644)
}

func reconcileBootstrapMk(stdout io.Writer) error {
	slog.Info("scaffold reconcile bootstrap.mk")
	contents, err := scaffoldAssetFS.ReadFile(bootstrapMkAssetPath)
	if err != nil {
		return err
	}

	if isGoMakefileEngineRepo() {
		fmt.Fprintln(stdout, "skipping bootstrap.mk (go-makefile engine repo)")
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

	existing, err := os.ReadFile("bootstrap.mk")
	if err != nil {
		return err
	}

	if bytes.Equal(existing, consumerContents) {
		info, err := os.Stat("bootstrap.mk")
		if err != nil {
			return err
		}

		if info.Mode().Perm() == 0o644 {
			fmt.Fprintln(stdout, "skipping bootstrap.mk (already current)")
			return nil
		}

		if err := os.Chmod("bootstrap.mk", 0o644); err != nil {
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

// reconcileCIWorkflow owns the consumer's CI caller so the CI-permissions drift
// cannot recur. When no ci.yml exists it scaffolds the canonical caller. When a
// ci.yml already calls the go-makefile reusable CI workflow it repairs the caller
// job's permissions block in place (adding id-token and attestations write for
// the reusable release-build path) and adds secrets: inherit so the signing
// secrets reach that build, while preserving the uses line, with inputs,
// comments, and formatting. In both cases each caller job takes the cgo value of
// the release caller job that shares its working_directory, so CI compiles with
// the cgo setting the release uses. A ci.yml that does not reference the
// reusable workflow is left untouched, matching the custom-workflow rule for
// release.yml.
func reconcileCIWorkflow(stdout io.Writer) error {
	slog.Info("scaffold reconcile ci workflow")
	releaseCgo, releaseErr := releaseCgoByWorkingDirectory()
	if releaseErr != nil {
		return releaseErr
	}

	if !fileExists(ciWorkflowPath) {
		contents, err := scaffoldAssetFS.ReadFile(ciWorkflowAssetPath)
		if err != nil {
			return err
		}

		rendered, _ := syncCallerCgo(string(contents), releaseCgo)
		if err := os.MkdirAll(filepath.Dir(ciWorkflowPath), 0o755); err != nil {
			return err
		}

		if err := os.WriteFile(ciWorkflowPath, []byte(rendered), 0o644); err != nil {
			return err
		}

		fmt.Fprintln(stdout, "created .github/workflows/ci.yml")

		return nil
	}

	existing, err := os.ReadFile(ciWorkflowPath)
	if err != nil {
		return err
	}

	if !strings.Contains(string(existing), ciReusableWorkflowRef) {
		fmt.Fprintln(
			stdout,
			"skipping .github/workflows/ci.yml (exists; leaving consumer workflow unchanged)",
		)
		return nil
	}

	repaired, permsChanged := repairCallerPermissions(
		string(existing),
		ciReusableWorkflowRef,
		ciCallerPermissions,
	)
	repaired, secretsChanged := ensureSecretsInherit(repaired, ciReusableWorkflowRef)
	repaired, cgoChanged := syncCallerCgo(repaired, releaseCgo)
	if !permsChanged && !secretsChanged && !cgoChanged {
		fmt.Fprintln(stdout, "skipping .github/workflows/ci.yml (already current)")
		return nil
	}

	if err := os.WriteFile(ciWorkflowPath, []byte(repaired), 0o644); err != nil {
		return err
	}

	fmt.Fprintln(stdout, "updated .github/workflows/ci.yml")

	return nil
}

func createPRLabelsWorkflow(stdout io.Writer) error {
	const workflow = ".github/workflows/pr-labels.yml"
	contents, err := scaffoldAssetFS.ReadFile("scaffold_assets/pr-labels.yml")
	if err != nil {
		return err
	}

	file, err := os.OpenFile(workflow, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}

	_, writeErr := file.Write(contents)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, os.Remove(workflow))
	}

	fmt.Fprintf(stdout, "created %s\n", workflow)

	return nil
}

// workflowPermission is a single permissions-block entry (a scope key and its
// grant), used to insert or repair a reusable-workflow caller's permissions.
type workflowPermission struct {
	key   string
	value string
}

// requiredReleasePermissions are the permission keys the reusable release
// workflow's attestation steps need. Consumers that granted only contents:write
// failed at startup because the id-token and attestations grants were missing,
// so scaffold repairs the release caller to grant all three.
var requiredReleasePermissions = []workflowPermission{
	{"contents", "write"},
	{"id-token", "write"},
	{"attestations", "write"},
}

// ciCallerPermissions are the permission keys the reusable CI workflow's
// release-build path needs from its caller: repo read for checkout, an OIDC
// token, and attestation write. A CI caller is purely the reusable-CI job, so
// contents:read is the correct least-privilege grant, and repairing to these
// exact values also ensures contents is present (a permissions block that omits
// it would otherwise leave contents at none and break checkout).
var ciCallerPermissions = []workflowPermission{
	{"contents", "read"},
	{"id-token", "write"},
	{"attestations", "write"},
}

// reconcileReleaseWorkflow owns the consumer's release caller so the
// release-permissions drift cannot recur. When no release.yml exists it
// scaffolds the canonical caller for every repo. When releaseBinary is known,
// it also writes the binary input used by post-publish release verification.
// When a release.yml already calls the go-makefile reusable release workflow it
// repairs the release job's permissions block in place, adding any missing
// required key while preserving the uses line, the with inputs, secrets:
// inherit, comments, and formatting. A release.yml that does not reference the
// reusable workflow is left untouched, matching the custom-workflow rule for
// ci.yml.
func reconcileReleaseWorkflow(releaseBinary string, stdout io.Writer) error {
	slog.Info("scaffold reconcile release workflow")
	if !fileExists(releaseWorkflowPath) {
		contents, err := scaffoldAssetFS.ReadFile(releaseWorkflowAssetPath)
		if err != nil {
			return err
		}

		rendered, _ := repairReleaseBinaryInput(string(contents), releaseBinary)
		if err := os.MkdirAll(filepath.Dir(releaseWorkflowPath), 0o755); err != nil {
			return err
		}

		if err := os.WriteFile(releaseWorkflowPath, []byte(rendered), 0o644); err != nil {
			return err
		}

		fmt.Fprintln(stdout, "created .github/workflows/release.yml")

		return nil
	}

	existing, err := os.ReadFile(releaseWorkflowPath)
	if err != nil {
		return err
	}

	if !strings.Contains(string(existing), releaseReusableWorkflowRef) {
		fmt.Fprintln(
			stdout,
			"skipping .github/workflows/release.yml (exists; leaving consumer workflow unchanged)",
		)
		return nil
	}

	repaired, permissionsChanged := repairReleasePermissions(string(existing))
	repaired, binaryChanged := repairReleaseBinaryInput(repaired, releaseBinary)
	if !permissionsChanged && !binaryChanged {
		fmt.Fprintln(stdout, "skipping .github/workflows/release.yml (already current)")
		return nil
	}

	if err := os.WriteFile(releaseWorkflowPath, []byte(repaired), 0o644); err != nil {
		return err
	}

	fmt.Fprintln(stdout, "updated .github/workflows/release.yml")

	return nil
}

// repairReleasePermissions repairs the release caller's permissions block using
// the release workflow's required grant.
func repairReleasePermissions(content string) (string, bool) {
	return repairCallerPermissions(content, releaseReusableWorkflowRef, requiredReleasePermissions)
}

func repairReleaseBinaryInput(content string, releaseBinary string) (string, bool) {
	releaseBinary = strings.TrimSpace(releaseBinary)
	if releaseBinary == "" {
		return content, false
	}

	lineEnding := "\n"
	if strings.Contains(content, "\r\n") {
		lineEnding = "\r\n"
	}

	lines := strings.Split(content, lineEnding)
	indices := allUsesLineIndices(lines, releaseReusableWorkflowRef)
	changed := false

	for cursor := len(indices) - 1; cursor >= 0; cursor-- {
		var did bool
		lines, did = upsertJobWithEntryAt(lines, indices[cursor], "binary", releaseBinary)
		changed = changed || did
	}

	return strings.Join(lines, lineEnding), changed
}

// releaseCgoByWorkingDirectory reads the release caller and maps each reusable
// release job's working_directory to the cgo value it passes. A job that omits
// cgo maps to false, the reusable release workflow's default. A directory is
// left out when a job's cgo is not a literal true or false, when its with block
// cannot be read line by line, or when two jobs for it disagree, since scaffold
// cannot tell which value CI should carry. A missing release.yml yields an empty
// map.
func releaseCgoByWorkingDirectory() (map[string]string, error) {
	releaseCgo := map[string]string{}
	if !fileExists(releaseWorkflowPath) {
		return releaseCgo, nil
	}

	contents, err := os.ReadFile(releaseWorkflowPath)
	if err != nil {
		return nil, err
	}

	lines := strings.Split(strings.ReplaceAll(string(contents), "\r\n", "\n"), "\n")
	unresolved := map[string]bool{}

	for _, usesIndex := range allUsesLineIndices(lines, releaseReusableWorkflowRef) {
		entries, ok := jobWithEntries(lines, usesIndex)
		if !ok {
			continue
		}

		workingDirectory := path.Clean(entries[workingDirectoryInputKey])
		cgoValue, present := entries[cgoInputKey]
		if !present {
			cgoValue = "false"
		}

		if cgoValue != "true" && cgoValue != "false" {
			unresolved[workingDirectory] = true
			continue
		}

		if recorded, seen := releaseCgo[workingDirectory]; seen && recorded != cgoValue {
			unresolved[workingDirectory] = true
		}

		releaseCgo[workingDirectory] = cgoValue
	}

	for workingDirectory := range unresolved {
		delete(releaseCgo, workingDirectory)
	}

	return releaseCgo, nil
}

// ciCgoInputDefault is the default of the reusable CI workflow's cgo input. A
// caller job that omits cgo compiles with this value.
const ciCgoInputDefault = "false"

// syncCallerCgo sets the cgo input of every reusable CI caller job to the value
// releaseCgo records for the job's working_directory, so CI compiles with the
// release's cgo setting. A job with no matching release job is left alone. A
// job that omits cgo inherits ciCgoInputDefault, so it is only rewritten when
// the release passes the other value. The second return value reports whether
// any line changed.
func syncCallerCgo(content string, releaseCgo map[string]string) (string, bool) {
	lineEnding := "\n"
	if strings.Contains(content, "\r\n") {
		lineEnding = "\r\n"
	}

	lines := strings.Split(content, lineEnding)
	indices := allUsesLineIndices(lines, ciReusableWorkflowRef)
	changed := false

	for cursor := len(indices) - 1; cursor >= 0; cursor-- {
		usesIndex := indices[cursor]
		entries, ok := jobWithEntries(lines, usesIndex)
		if !ok {
			continue
		}

		releaseValue, matched := releaseCgo[path.Clean(entries[workingDirectoryInputKey])]
		if !matched {
			continue
		}

		effectiveValue, present := entries[cgoInputKey]
		if !present {
			effectiveValue = ciCgoInputDefault
		}

		if effectiveValue == releaseValue {
			continue
		}

		var did bool
		lines, did = upsertJobWithEntryAt(lines, usesIndex, cgoInputKey, releaseValue)
		changed = changed || did
	}

	return strings.Join(lines, lineEnding), changed
}

// jobWithEntries returns the scalar entries of the with block of the job whose
// uses line sits at usesIndex, with inline comments and surrounding quotes
// removed. A job with no with key returns an empty map. The second return value
// is false when the job header cannot be found or the with key is not the block
// form, since neither shape can be read line by line.
func jobWithEntries(lines []string, usesIndex int) (map[string]string, bool) {
	usesIndent := leadingSpaceCount(lines[usesIndex])
	jobHeaderIndex := jobHeaderIndexAbove(lines, usesIndex, usesIndent)
	if jobHeaderIndex < 0 {
		return nil, false
	}

	jobEnd := jobBodyEndIndex(lines, usesIndex, leadingSpaceCount(lines[jobHeaderIndex]))
	entries := map[string]string{}
	withIndex := jobChildKeyLineIndex(lines, jobHeaderIndex+1, jobEnd, usesIndent, "with")
	if withIndex < 0 {
		return entries, true
	}

	if !isBlockFormKey(lines[withIndex]) {
		return nil, false
	}

	childIndent := -1

	for index := withIndex + 1; index < jobEnd; index++ {
		if isBlankOrCommentLine(lines[index]) {
			continue
		}

		indent := leadingSpaceCount(lines[index])
		if indent <= usesIndent {
			break
		}

		if childIndent < 0 {
			childIndent = indent
		}

		if indent != childIndent {
			continue
		}

		key, value, found := strings.Cut(strings.TrimSpace(lines[index]), ":")
		if !found {
			continue
		}

		entries[strings.TrimSpace(key)] = workflowScalarValue(value)
	}

	return entries, true
}

// workflowScalarValue strips an inline comment and one layer of quotes from a
// workflow scalar, so `"true"`, `true`, and `true # note` all read as true.
func workflowScalarValue(value string) string {
	value = strings.TrimSpace(value)
	if commentIndex := strings.Index(value, " #"); commentIndex >= 0 {
		value = strings.TrimSpace(value[:commentIndex])
	}

	return strings.Trim(value, `"'`)
}

// upsertJobWithEntryAt sets key to value in the with block of the job whose uses
// line sits at usesIndex, creating the with block when the job has none. A with
// key in the scalar or inline-map form is left untouched.
func upsertJobWithEntryAt(
	lines []string,
	usesIndex int,
	key string,
	value string,
) ([]string, bool) {
	usesIndent := leadingSpaceCount(lines[usesIndex])
	jobHeaderIndex := jobHeaderIndexAbove(lines, usesIndex, usesIndent)
	if jobHeaderIndex < 0 {
		return lines, false
	}

	jobIndent := leadingSpaceCount(lines[jobHeaderIndex])
	jobEnd := jobBodyEndIndex(lines, usesIndex, jobIndent)
	withIndex := jobChildKeyLineIndex(lines, jobHeaderIndex+1, jobEnd, usesIndent, "with")
	if withIndex >= 0 {
		if !isBlockFormKey(lines[withIndex]) {
			return lines, false
		}

		return insertOrUpdateBlockEntryLines(lines, withIndex, jobEnd, usesIndent, key, value)
	}

	insertAt := usesIndex + 1
	permissionsIndex := jobChildKeyLineIndex(
		lines,
		jobHeaderIndex+1,
		jobEnd,
		usesIndent,
		"permissions",
	)
	if permissionsIndex >= 0 && isBlockFormPermissions(lines[permissionsIndex]) {
		insertAt = blockEndIndex(lines, permissionsIndex, jobEnd, usesIndent)
	}

	indentStep := usesIndent - jobIndent
	childIndent := usesIndent + indentStep
	block := []string{
		strings.Repeat(" ", usesIndent) + "with:",
		strings.Repeat(" ", childIndent) + key + ": " + value,
	}
	updated := make([]string, 0, len(lines)+len(block))
	updated = append(updated, lines[:insertAt]...)
	updated = append(updated, block...)
	updated = append(updated, lines[insertAt:]...)

	return updated, true
}

// repairCallerPermissions performs a surgical, formatting-preserving edit of a
// reusable-workflow caller: it finds the job whose uses line references usesRef,
// locates that job's permissions key, and repairs the block-form permissions
// mapping by inserting any missing permissions key and rewriting any present
// permissions key whose value is not the required grant. A job with no
// permissions key gets the whole block inserted after its uses line. A job that
// already declares permissions in the scalar form (for example
// permissions: write-all) or the inline-map form (for example
// permissions: { contents: write }) is left untouched, since a scalar grant such
// as write-all already covers every scope and surgically editing a non-block
// form risks corrupting the mapping. Every other byte is left identical. The
// second return value reports whether any key was inserted or rewritten.
func repairCallerPermissions(
	content string,
	usesRef string,
	permissions []workflowPermission,
) (string, bool) {
	lineEnding := "\n"
	if strings.Contains(content, "\r\n") {
		lineEnding = "\r\n"
	}

	lines := strings.Split(content, lineEnding)
	indices := allUsesLineIndices(lines, usesRef)
	changed := false

	for cursor := len(indices) - 1; cursor >= 0; cursor-- {
		var did bool
		lines, did = repairCallerPermissionsAt(lines, indices[cursor], permissions)
		changed = changed || did
	}

	return strings.Join(lines, lineEnding), changed
}

func repairCallerPermissionsAt(
	lines []string,
	usesIndex int,
	permissions []workflowPermission,
) ([]string, bool) {
	usesIndent := leadingSpaceCount(lines[usesIndex])
	jobHeaderIndex := jobHeaderIndexAbove(lines, usesIndex, usesIndent)
	if jobHeaderIndex < 0 {
		return lines, false
	}

	jobIndent := leadingSpaceCount(lines[jobHeaderIndex])
	jobEnd := jobBodyEndIndex(lines, usesIndex, jobIndent)
	permissionsIndex := permissionsLineIndex(lines, jobHeaderIndex+1, jobEnd, usesIndent)
	if permissionsIndex < 0 {
		return insertPermissionsBlockLines(
			lines,
			usesIndex,
			usesIndent,
			usesIndent-jobIndent,
			permissions,
		), true
	}

	if !isBlockFormPermissions(lines[permissionsIndex]) {
		return lines, false
	}

	return insertMissingPermissionsLines(lines, permissionsIndex, jobEnd, usesIndent, permissions)
}

// allUsesLineIndices returns the index of every job uses line that references
// usesRef, so a caller with more than one reusable-workflow job (for example a
// repo that runs the reusable CI workflow once per module) has each job
// repaired, not only the first.
func allUsesLineIndices(lines []string, usesRef string) []int {
	var indices []int

	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "uses:") && strings.Contains(trimmed, usesRef) {
			indices = append(indices, index)
		}
	}

	return indices
}

func jobHeaderIndexAbove(lines []string, fromIndex int, childIndent int) int {
	for index := fromIndex - 1; index >= 0; index-- {
		if isBlankOrCommentLine(lines[index]) {
			continue
		}

		if leadingSpaceCount(lines[index]) < childIndent {
			return index
		}
	}

	return -1
}

func jobBodyEndIndex(lines []string, fromIndex int, jobIndent int) int {
	for index := fromIndex + 1; index < len(lines); index++ {
		if isBlankOrCommentLine(lines[index]) {
			continue
		}

		if leadingSpaceCount(lines[index]) <= jobIndent {
			return index
		}
	}

	return len(lines)
}

func permissionsLineIndex(lines []string, startIndex int, endIndex int, jobChildIndent int) int {
	return jobChildKeyLineIndex(lines, startIndex, endIndex, jobChildIndent, "permissions")
}

func jobChildKeyLineIndex(
	lines []string,
	startIndex int,
	endIndex int,
	jobChildIndent int,
	wantKey string,
) int {
	for index := startIndex; index < endIndex; index++ {
		if leadingSpaceCount(lines[index]) != jobChildIndent {
			continue
		}

		key, _, found := strings.Cut(strings.TrimSpace(lines[index]), ":")
		if found && strings.TrimSpace(key) == wantKey {
			return index
		}
	}

	return -1
}

// isBlockFormPermissions reports whether a permissions key line is the block
// form (permissions: with no inline value), as opposed to the scalar form
// (permissions: write-all) or the inline-map form (permissions: { ... }). Only
// the block form is safe to repair in place by adding or rewriting child keys.
func isBlockFormPermissions(line string) bool {
	return isBlockFormKey(line)
}

func isBlockFormKey(line string) bool {
	_, value, _ := strings.Cut(strings.TrimSpace(line), ":")
	return strings.TrimSpace(value) == ""
}

func blockEndIndex(lines []string, blockIndex int, jobEnd int, parentIndent int) int {
	index := blockIndex + 1
	for index < jobEnd {
		if isBlankOrCommentLine(lines[index]) {
			index++
			continue
		}

		if leadingSpaceCount(lines[index]) <= parentIndent {
			break
		}

		index++
	}

	return index
}

func insertOrUpdateBlockEntryLines(
	lines []string,
	blockIndex int,
	jobEnd int,
	parentIndent int,
	key string,
	value string,
) ([]string, bool) {
	childIndent := -1

	insertAt := blockIndex + 1
	for index := blockIndex + 1; index < jobEnd; index++ {
		if isBlankOrCommentLine(lines[index]) {
			continue
		}

		indent := leadingSpaceCount(lines[index])
		if indent <= parentIndent {
			break
		}

		if childIndent < 0 {
			childIndent = indent
		}

		insertAt = index + 1
		if indent != childIndent {
			continue
		}

		childKey, _, _ := strings.Cut(strings.TrimSpace(lines[index]), ":")
		if strings.TrimSpace(childKey) == key {
			updated := append([]string(nil), lines...)
			corrected := strings.Repeat(" ", indent) + key + ": " + value
			if updated[index] == corrected {
				return updated, false
			}

			updated[index] = corrected

			return updated, true
		}
	}

	if childIndent < 0 {
		childIndent = parentIndent + 2
	}

	entry := strings.Repeat(" ", childIndent) + key + ": " + value
	updated := make([]string, 0, len(lines)+1)
	updated = append(updated, lines[:insertAt]...)
	updated = append(updated, entry)
	updated = append(updated, lines[insertAt:]...)

	return updated, true
}

func insertPermissionsBlockLines(
	lines []string,
	usesIndex int,
	jobChildIndent int,
	indentStep int,
	permissions []workflowPermission,
) []string {
	childIndent := jobChildIndent + indentStep
	block := []string{strings.Repeat(" ", jobChildIndent) + "permissions:"}

	for _, permission := range permissions {
		block = append(block, strings.Repeat(" ", childIndent)+permission.key+": "+permission.value)
	}

	updated := make([]string, 0, len(lines)+len(block))
	updated = append(updated, lines[:usesIndex+1]...)
	updated = append(updated, block...)
	updated = append(updated, lines[usesIndex+1:]...)

	return updated
}

func insertMissingPermissionsLines(
	lines []string,
	permissionsIndex int,
	jobEnd int,
	jobChildIndent int,
	permissions []workflowPermission,
) ([]string, bool) {
	presentIndex := map[string]int{}
	childIndent := -1

	lastChildIndex := permissionsIndex
	for index := permissionsIndex + 1; index < jobEnd; index++ {
		if isBlankOrCommentLine(lines[index]) {
			continue
		}

		indent := leadingSpaceCount(lines[index])
		if indent <= jobChildIndent {
			break
		}

		if childIndent < 0 {
			childIndent = indent
		}

		key, _, _ := strings.Cut(strings.TrimSpace(lines[index]), ":")
		presentIndex[strings.TrimSpace(key)] = index
		lastChildIndex = index
	}

	if childIndent < 0 {
		childIndent = jobChildIndent + 2
	}

	updated := append([]string(nil), lines...)
	changed := false

	for _, permission := range permissions {
		index, ok := presentIndex[permission.key]
		if !ok {
			continue
		}

		corrected := strings.Repeat(
			" ",
			leadingSpaceCount(updated[index]),
		) + permission.key + ": " + permission.value
		if updated[index] != corrected {
			updated[index] = corrected
			changed = true
		}
	}

	insertions := make([]string, 0, len(permissions))
	for _, permission := range permissions {
		if _, ok := presentIndex[permission.key]; !ok {
			insertions = append(
				insertions,
				strings.Repeat(" ", childIndent)+permission.key+": "+permission.value,
			)
		}
	}

	if len(insertions) == 0 {
		return updated, changed
	}

	result := make([]string, 0, len(updated)+len(insertions))
	result = append(result, updated[:lastChildIndex+1]...)
	result = append(result, insertions...)
	result = append(result, updated[lastChildIndex+1:]...)

	return result, true
}

// ensureSecretsInherit adds a job-level `secrets: inherit` to the reusable-CI
// caller job so the consumer's signing secrets reach the reusable workflow's
// release-build path. It finds the job whose uses line references usesRef and, if
// that job body has no `secrets:` key at the job-child indentation, inserts
// `secrets: inherit` right after the uses line. A job that already declares a
// `secrets:` key (inherit or an explicit mapping) is left untouched. The second
// return value reports whether the line was inserted.
func ensureSecretsInherit(content string, usesRef string) (string, bool) {
	lineEnding := "\n"
	if strings.Contains(content, "\r\n") {
		lineEnding = "\r\n"
	}

	lines := strings.Split(content, lineEnding)
	indices := allUsesLineIndices(lines, usesRef)
	changed := false

	for cursor := len(indices) - 1; cursor >= 0; cursor-- {
		var did bool
		lines, did = ensureSecretsInheritAt(lines, indices[cursor])
		changed = changed || did
	}

	return strings.Join(lines, lineEnding), changed
}

func ensureSecretsInheritAt(lines []string, usesIndex int) ([]string, bool) {
	usesIndent := leadingSpaceCount(lines[usesIndex])
	jobHeaderIndex := jobHeaderIndexAbove(lines, usesIndex, usesIndent)
	if jobHeaderIndex < 0 {
		return lines, false
	}

	jobIndent := leadingSpaceCount(lines[jobHeaderIndex])

	jobEnd := jobBodyEndIndex(lines, usesIndex, jobIndent)
	for index := jobHeaderIndex + 1; index < jobEnd; index++ {
		if leadingSpaceCount(lines[index]) != usesIndent {
			continue
		}

		key, _, found := strings.Cut(strings.TrimSpace(lines[index]), ":")
		if found && strings.TrimSpace(key) == "secrets" {
			return lines, false
		}
	}

	// Insert after the uses line and any contiguous comment or blank lines that
	// document it, so a comment block stays attached to uses rather than being
	// split from it.
	insertAt := usesIndex + 1
	for insertAt < jobEnd && isBlankOrCommentLine(lines[insertAt]) {
		insertAt++
	}

	secretsLine := strings.Repeat(" ", usesIndent) + "secrets: inherit"
	updated := make([]string, 0, len(lines)+1)
	updated = append(updated, lines[:insertAt]...)
	updated = append(updated, secretsLine)
	updated = append(updated, lines[insertAt:]...)

	return updated, true
}

func leadingSpaceCount(line string) int {
	count := 0

	for _, character := range line {
		if character != ' ' {
			break
		}

		count++
	}

	return count
}

func isBlankOrCommentLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed == "" || strings.HasPrefix(trimmed, "#")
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
			"warning: .golangci.yml exists in project root. The central go-makefile/golangci.yml fetched into .make/golangci.yml is the canonical config; the per-repo file is ignored by GOLANGCI_LINT_FLAGS. Remove it or move overrides upstream into go-makefile.",
		)
	}
}

func reconcileGitignore(trackedFiles []string, stdout io.Writer) error {
	slog.Info("scaffold reconcile gitignore")
	managedEntries := scaffoldGitignoreEntries(trackedFiles)
	if !fileExists(".gitignore") {
		if err := os.WriteFile(
			".gitignore",
			[]byte(strings.Join(managedEntries, "\n")+"\n"),
			0o644,
		); err != nil {
			return err
		}

		fmt.Fprintln(stdout, "created .gitignore")

		return nil
	}

	contents, err := os.ReadFile(".gitignore")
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

	if err := os.WriteFile(".gitignore", []byte(builder.String()), 0o644); err != nil {
		return err
	}

	fmt.Fprintln(stdout, "updated .gitignore")

	return nil
}

// goMakefileManagedTools are the tool packages go-makefile installs itself via
// `go install`, with versions controlled by go.mk's *_INSTALL variables. A
// consumer must
// not also pin them with a go.mod `tool` directive: that pulls each tool's large
// transitive graph into the module (for example golangci-lint -> viper, which
// drags in the pre-split google.golang.org/genproto and then collides with the
// split genproto modules in a go.work build). Bootstrap removes these directives
// so they cannot accumulate; project-specific tools (buf, mockgen, and the like)
// are left untouched.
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
	if !fileExists("go.mod") {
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

	if err := exec.Command("go", dropArgs...).Run(); err != nil {
		return err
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
	output, err := exec.Command("go", "mod", "edit", "-json").Output()
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Tool []struct {
			Path string `json:"Path"`
		} `json:"Tool"`
	}
	if err := json.Unmarshal(output, &parsed); err != nil {
		return nil, err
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
	entries := []string{".make/", "go.work", "go.work.sum"}
	seen := map[string]bool{
		".make/":      true,
		"go.work":     true,
		"go.work.sum": true,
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

func printScaffoldDone(writer io.Writer) {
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
	fmt.Fprintln(writer, "Commit Makefile, bootstrap.mk, .github/workflows/ci.yml, and .gitignore.")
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
		return nil, err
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
	info, err := os.Stat(directoryPath)
	if err != nil {
		return false
	}

	return info.IsDir()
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
	command := exec.Command(name, args...)
	command.Stdout = stdout
	command.Stderr = stderr

	return command.Run()
}

func scaffoldGitOutput(args ...string) (string, error) {
	return loggedGitOutput("scaffold git", args...)
}
