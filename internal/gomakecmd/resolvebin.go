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
	"goodkind.io/go-makefile/selfupdate"
)

const (
	rootEnv         = "GO_MK_ROOT"
	buildPackageEnv = "GO_MK_BUILD_PKG"
	buildRepoEnv    = "GO_MK_BUILD_REPO"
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
	repoPath := strings.TrimSpace(os.Getenv(buildRepoEnv))
	if repoPath == "" {
		return installEngineRelease(outputPath)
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
		root = strings.TrimSpace(os.Getenv(rootEnv))
	}

	if root == "" {
		return filepath.Join(".make", "go-mk")
	}

	return filepath.Join(root, ".make", "go-mk")
}

func buildEngineFromRepo(repoPath string, outputPath string) error {
	packagePath := strings.TrimSpace(os.Getenv(buildPackageEnv))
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

func installEngineRelease(outputPath string) error {
	repo := strings.TrimSpace(os.Getenv(lint.EngineAPIRepoEnv))
	if repo == "" {
		repo = goMkSelfUpdateRepo
	}

	slog.Info(
		"resolve-bin install rolling release",
		slog.String("repo", repo),
		slog.String("output", outputPath),
	)
	directory := filepath.Dir(outputPath)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return recordOperationError("create engine installation directory", err)
	}

	cache := filepath.Join(directory, "go-mk-release")
	installed, err := selfupdate.InstallReleaseBinaries(
		context.Background(),
		selfupdate.InstallReleaseBinariesOptions{
			Channel: selfupdate.ReleaseChannelRolling,
			BinDir:  directory,
			Options: []selfupdate.Options{
				{
					Config: selfupdate.Config{
						Repo:              repo,
						Binary:            goMkSelfUpdateBinary,
						WebBaseURLEnv:     lint.EngineReleaseBaseURLEnv,
						ValidateArgs:      []string{"-flags"},
						ValidateMatch:     "Name: write-batch",
						CurrentVersion:    "",
						CurrentCommit:     "",
						CurrentBuildHash:  "",
						AllowPrerelease:   nil,
						Interval:          0,
						SignerWorkflowURI: "",
						APIBaseURL:        "",
						APIBaseURLEnv:     "",
						AuthToken:         "",
						WebBaseURL:        "",
						ValidateEnv:       nil,
						MaxDownloadBytes:  0,
						MaxBinaryBytes:    0,
						CurrentDirty:      false,
					},
					CacheDir:       cache,
					StatePath:      filepath.Join(cache, "state.json"),
					Client:         nil,
					InstallPath:    "",
					DryRun:         false,
					Log:            nil,
					RequiredAssets: nil,
					ChecksumsAsset: "",
					ExpectedCommit: "",
				},
			},
			Version:  "",
			Symlinks: nil,
		},
	)
	if err != nil {
		return recordOperationError("install Go Makefile engine release", err)
	}

	slog.Info("resolve-bin installed release", slog.String("tag", installed[0].Tag))

	return nil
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
