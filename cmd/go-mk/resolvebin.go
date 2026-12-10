package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"goodkind.io/go-makefile/internal/lint"
)

type resolveBinCommand string

const (
	resolveBinCommandBin         resolveBinCommand = "bin"
	resolveBinCommandSelectedBin resolveBinCommand = "selected-bin"
)

func runResolveBin() int {
	commandName := resolveBinCommandBin
	if len(os.Args) > 2 {
		commandName = resolveBinCommand(os.Args[2])
	}

	switch commandName {
	case resolveBinCommandBin:
		if err := resolveEngineBinary(); err != nil {
			writeStderr("go-mk: " + err.Error() + "\n")
			return 1
		}

		return 0
	case resolveBinCommandSelectedBin:
		path, err := selectedEngineBinaryPath()
		if err != nil {
			writeStderr("go-mk: " + err.Error() + "\n")
			return 1
		}

		if path != "" {
			writeStdout(path + "\n")
		}

		return 0
	default:
		writeStderr(fmt.Sprintf("go-mk resolve-bin: unknown command %s\n", commandName))
		return 2
	}
}

func resolveEngineBinary() error {
	if configured := strings.TrimSpace(os.Getenv(lint.EngineBinaryEnv)); configured != "" {
		if !executableFile(configured) {
			return fmt.Errorf("%s not executable", configured)
		}

		if missingRequiredFlags(configured) {
			return fmt.Errorf("%s does not support the required capabilities", configured)
		}

		return nil
	}

	outputPath := engineBinaryOutputPath()
	repoPath := strings.TrimSpace(os.Getenv("GO_MK_BUILD_REPO"))
	if repoPath != "" {
		if _, err := os.Stat(repoPath); err != nil {
			writeStderr(fmt.Sprintf("go-mk: build repo %s not present; skipping\n", repoPath))
			return nil
		}

		rebuildReason := ""
		if !executableFile(outputPath) {
			rebuildReason = "missing cached binary"
		} else if isSymlink(outputPath) {
			rebuildReason = "cached binary is an install symlink, not a dev build"
		} else if sourceNewerThanEngine(repoPath, outputPath) {
			rebuildReason = "source newer than cached binary"
		} else if missingRequiredFlags(outputPath) {
			rebuildReason = "cached binary missing required capabilities"
		}

		if rebuildReason != "" {
			return buildEngineFromRepo(repoPath, outputPath)
		}

		return nil
	}

	return installEngineBinary(outputPath)
}

func selectedEngineBinaryPath() (string, error) {
	if configured := strings.TrimSpace(os.Getenv(lint.EngineBinaryEnv)); configured != "" {
		return configured, nil
	}

	outputPath := engineBinaryOutputPath()
	if executableFile(outputPath) {
		return outputPath, nil
	}

	return "", nil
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
		return err
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(outputPath), filepath.Base(outputPath)+".*")
	if err != nil {
		return err
	}

	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	slog.Info(
		"resolve-bin build from repo",
		slog.String("repo", repoPath),
		slog.String("output", outputPath),
	)
	cmd := exec.Command("go", "build", "-o", tmpPath, packagePath)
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
		return err
	}

	return nil
}

// installEngineBinary installs the engine into this consumer's own output path
// rather than a shared GOPATH bin.
//
// GOBIN points at a temporary directory beside the output, so the rename that
// puts the binary in place stays on one filesystem, and nothing outside this
// consumer is written. A machine-wide binary cannot serve two consumers pinned
// to different refs: each build rewrites it for the other, and a symlink from
// the output path then resolves to the wrong engine. Measured before this
// change, two clones of one repository on two refs alternated, and the fourth
// build failed with unknown command "provision".
func installEngineBinary(outputPath string) error {
	installSpec := strings.TrimSpace(os.Getenv("GO_MK_INSTALL"))
	if installSpec == "" {
		installSpec = "goodkind.io/go-makefile/cmd/go-mk@main"
	}

	slog.Info("resolve-bin install binary", slog.String("spec", installSpec))
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return err
	}

	staging, err := os.MkdirTemp(filepath.Dir(outputPath), ".go-mk-install.")
	if err != nil {
		return err
	}

	defer func() { _ = os.RemoveAll(staging) }()

	cmd := exec.Command("go", "install", installSpec)
	cmd.Env = setEnvVar(os.Environ(), "GOBIN", staging)
	if output, cmdErr := cmd.CombinedOutput(); cmdErr != nil {
		writeStderr(string(output))
		return cmdErr
	}

	binaryName := filepath.Base(strings.SplitN(installSpec, "@", 2)[0])
	// Rename replaces the directory entry itself, so a symlink an earlier
	// version left at the output path is destroyed rather than written through.
	return os.Rename(filepath.Join(staging, binaryName), outputPath)
}

func sourceNewerThanEngine(repoPath string, outputPath string) bool {
	info, err := os.Stat(outputPath)
	if err != nil {
		return true
	}

	binaryTime := info.ModTime()
	catalogRoot := filepath.Join(repoPath, "cmd", "go-mk", "help_examples")
	roots := []string{
		filepath.Join(repoPath, "cmd", "go-mk"),
		filepath.Join(repoPath, "internal"),
		filepath.Join(repoPath, "go.mod"),
		filepath.Join(repoPath, "go.sum"),
	}
	newer := false

	for _, root := range roots {
		_ = filepath.Walk(
			root,
			func(path string, fileInfo os.FileInfo, walkErr error) error {
				if walkErr != nil || fileInfo == nil || fileInfo.IsDir() {
					return walkErr
				}

				name := fileInfo.Name()
				isCatalog := filepath.Dir(path) == catalogRoot && strings.HasSuffix(name, ".json")
				if !isCatalog && !strings.HasSuffix(name, ".go") && name != "go.mod" &&
					name != "go.sum" {
					return nil
				}

				if fileInfo.ModTime().After(binaryTime) {
					newer = true
				}

				return nil
			},
		)
		if newer {
			return true
		}
	}

	return false
}

func missingRequiredFlags(binaryPath string) bool {
	slog.Info("resolve-bin probe flags", slog.String("binary", binaryPath))
	cmd := exec.Command(binaryPath, "-flags")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return true
	}

	return !strings.Contains(string(output), "write-batch")
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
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
