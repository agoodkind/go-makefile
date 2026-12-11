package gomakecmd

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"goodkind.io/go-makefile/internal/lint"
)

const (
	errUnavailableEngine sentinelError = "cannot use the configured engine"
)

type resolveBinCommand string

const (
	resolveBinCommandBin         resolveBinCommand = "bin"
	resolveBinCommandSelectedBin resolveBinCommand = "selected-bin"
)

const (
	engineCommandDirectory        = "cmd/go-mk"
	engineImplementationDirectory = "internal/gomakecmd"
)

const resolveBinCommandIndex = 2

func runResolveBin() int {
	commandName := resolveBinCommandBin
	if len(os.Args) > resolveBinCommandIndex {
		commandName = resolveBinCommand(os.Args[resolveBinCommandIndex])
	}

	switch commandName {
	case resolveBinCommandBin:
		if err := resolveEngineBinary(); err != nil {
			writeStderr("go-mk: " + err.Error() + "\n")

			return 1
		}

		return 0
	case resolveBinCommandSelectedBin:
		path := selectedEngineBinaryPath()

		if path != "" {
			writeStdout(path + "\n")
		}

		return 0
	default:
		writeStderr(fmt.Sprintf("go-mk resolve-bin: unknown command %s\n", commandName))

		return cliUsageExitStatus
	}
}

func resolveEngineBinary() error {
	if configured := strings.TrimSpace(os.Getenv(lint.EngineBinaryEnv)); configured != "" {
		if !executableFile(configured) {
			return commandError{kind: errUnavailableEngine, message: configured + " not executable"}
		}

		if missingRequiredFlags(configured) {
			return commandError{
				kind:    errUnavailableEngine,
				message: configured + " does not support the required capabilities",
			}
		}

		return nil
	}

	outputPath := engineBinaryOutputPath()
	repoPath := strings.TrimSpace(os.Getenv("GO_MK_BUILD_REPO"))
	if repoPath == "" {
		return installEngineBinary(outputPath)
	}

	if !directoryExists(repoPath) {
		writeStderr(fmt.Sprintf("go-mk: build repo %s not present; skipping\n", repoPath))

		return nil
	}

	if !executableFile(outputPath) || isSymlink(outputPath) ||
		sourceNewerThanEngine(repoPath, outputPath) || missingRequiredFlags(outputPath) {
		return buildEngineFromRepo(repoPath, outputPath)
	}

	return nil
}

func selectedEngineBinaryPath() string {
	if configured := strings.TrimSpace(os.Getenv(lint.EngineBinaryEnv)); configured != "" {
		return configured
	}

	outputPath := engineBinaryOutputPath()
	if executableFile(outputPath) {
		return outputPath
	}

	return ""
}

func engineBinaryOutputPath() string {
	root := strings.TrimSpace(os.Getenv(lint.ConsumerRootEnv))
	if root == "" {
		root = strings.TrimSpace(os.Getenv("GO_MK_ROOT"))
	}

	if root == "" {
		return filepath.Join(".make", "go-mk")
	}

	return filepath.Join(root, ".make", "go-mk")
}

func buildEngineFromRepo(repoPath string, outputPath string) error {
	packagePath := strings.TrimSpace(os.Getenv("GO_MK_BUILD_PKG"))
	if packagePath == "" {
		packagePath = "./cmd/go-mk"
	}

	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return recordOperationError("create engine output directory", err)
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(outputPath), filepath.Base(outputPath)+".*")
	if err != nil {
		return recordOperationError("create temporary engine binary", err)
	}

	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	slog.Info(
		"resolve-bin build from repo",
		slog.String("repo", repoPath),
		slog.String("output", outputPath),
	)
	cmd := exec.CommandContext(
		context.Background(),
		"go",
		"build",
		"-o",
		tmpPath,
		"--",
		packagePath,
	)
	cmd.Dir = repoPath
	cmd.Env = os.Environ()
	output, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(tmpPath)
		slog.Error("resolve-bin dev build failed", slog.Any("err", err))

		return fmt.Errorf("dev build failed: %w\n%s", err, output)
	}

	if err := os.Rename(tmpPath, outputPath); err != nil {
		_ = os.Remove(tmpPath)

		return recordOperationError("publish engine binary", err)
	}

	return nil
}

// installEngineBinary installs the engine into this consumer's own output
// path rather than a shared GOPATH bin.
//
// GOBIN points at a temporary directory beside the output, so the rename
// that puts the binary in place stays on one filesystem, and nothing
// outside this consumer is written. A machine-wide binary cannot serve two
// consumers pinned to different refs: each build rewrites it for the other,
// and a symlink from the output path then resolves to the wrong engine.
// Measured before this change, two clones of one repository on two refs
// alternated, and the fourth build failed with unknown command "provision".
func installEngineBinary(outputPath string) error {
	installSpec := strings.TrimSpace(os.Getenv("GO_MK_INSTALL"))
	if installSpec == "" {
		installSpec = "goodkind.io/go-makefile/cmd/go-mk@main"
	}

	slog.Info("resolve-bin install binary", slog.String("spec", installSpec))
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return recordOperationError("create engine install output directory", err)
	}

	staging, err := os.MkdirTemp(filepath.Dir(outputPath), ".go-mk-install.")
	if err != nil {
		return recordOperationError("create engine installation directory", err)
	}

	defer func() { _ = os.RemoveAll(staging) }()

	cmd := exec.CommandContext(context.Background(), "go", "install", "--", installSpec)
	cmd.Env = setEnvVar(os.Environ(), "GOBIN", staging)
	if output, cmdErr := cmd.CombinedOutput(); cmdErr != nil {
		writeStderr(string(output))

		return recordOperationError("install Go Makefile engine", cmdErr)
	}

	installPackage, _, _ := strings.Cut(installSpec, "@")
	binaryName := filepath.Base(installPackage)
	// Rename replaces the directory entry itself, so a symlink an earlier
	// version left at the output path is destroyed rather than written through.
	return recordOperationError(
		"publish installed engine",
		os.Rename(filepath.Join(staging, binaryName), outputPath),
	)
}

func sourceNewerThanEngine(repoPath string, outputPath string) bool {
	info, err := os.Stat(outputPath)
	if err != nil {
		return true
	}

	repository, err := os.OpenRoot(repoPath)
	if err != nil {
		return true
	}

	defer func() { _ = repository.Close() }()
	binaryTime := info.ModTime()
	assetRoots := []string{engineCommandDirectory, engineImplementationDirectory}
	roots := []string{engineCommandDirectory, "internal", goModuleFilename, goSumFilename}

	for _, root := range roots {
		changed := false
		_ = fs.WalkDir(
			repository.FS(),
			root,
			func(path string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}

				if entry.IsDir() || !isEngineSource(path, assetRoots) {
					return nil
				}

				fileInfo, infoErr := entry.Info()
				if infoErr != nil {
					return recordOperationError("inspect Go Makefile source", infoErr)
				}

				if fileInfo.ModTime().After(binaryTime) {
					changed = true

					return fs.SkipAll
				}

				return nil
			},
		)
		if changed {
			return true
		}
	}

	return false
}

func isEngineSource(path string, assetRoots []string) bool {
	name := filepath.Base(path)

	return strings.HasSuffix(name, ".go") || name == goModuleFilename ||
		name == goSumFilename || isEngineAsset(path, assetRoots)
}

func isEngineAsset(path string, roots []string) bool {
	directory := filepath.Dir(path)
	name := filepath.Base(path)

	for _, root := range roots {
		switch directory {
		case filepath.Join(root, helpExamplesDirectory):
			return filepath.Ext(path) == ".json"
		case filepath.Join(root, scaffoldAssetsDirectory):
			_, err := scaffoldAssetFS.ReadFile(scaffoldAssetsDirectory + "/" + name)

			return err == nil
		case root:
			return name == makeContractStopAsset
		}
	}

	return false
}

func missingRequiredFlags(binaryPath string) bool {
	slog.Info("resolve-bin probe flags", slog.String("binary", binaryPath))
	cmd := exec.CommandContext(context.Background(), binaryPath, "-flags")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return true
	}

	return !strings.Contains(string(output), "write-batch")
}

func executableFile(path string) bool {
	info, exists := inspectAuthorizedPath(path)
	if !exists {
		return false
	}

	return info.Mode().IsRegular() && info.Mode()&0o111 != 0
}

func isSymlink(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}

	return info.Mode()&os.ModeSymlink != 0
}
