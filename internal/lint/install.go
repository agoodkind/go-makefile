package lint

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"goodkind.io/go-makefile/internal/capture"
)

const (
	managedToolDirectory  = ".make/lint-bin"
	defaultGolangciBinary = "golangci-lint"
)

var (
	errEmptyGoVersion   = errors.New("go env GOVERSION did not return a Go toolchain version")
	errEmptyInstallSpec = errors.New("go install requires a tool specification")
)

// ManagedToolPath resolves an executable for the consumer's install spec.
//
// The directory uses the current Go version and host platform.
//
// Example:
//
//	path, err := ManagedToolPath(spec, "golangci-lint")
func ManagedToolPath(spec string, binary string) (string, error) {
	return managedToolPath(context.Background(), spec, binary)
}

func managedToolPath(ctx context.Context, spec string, binary string) (string, error) {
	dir, err := managedToolDir(ctx, spec)
	if err != nil {
		return "", err
	}

	return filepath.Join(dir, binary), nil
}

func managedToolDir(ctx context.Context, spec string) (string, error) {
	slog.Info("lint resolve go env", slog.String("var", "GOVERSION"))
	output, err := exec.CommandContext(ctx, "go", "env", "GOVERSION").Output()
	if err != nil {
		slog.ErrorContext(ctx, "read Go toolchain version", slog.Any("err", err))

		return "", fmt.Errorf("read Go toolchain version: %w", err)
	}

	goVersion := strings.TrimSpace(string(output))
	if goVersion == "" {
		return "", errEmptyGoVersion
	}

	input := strings.Join([]string{runtime.GOOS, runtime.GOARCH, goVersion, spec}, "\x00")
	digest := sha256.Sum256([]byte(input))

	dir, err := filepath.Abs(filepath.Join(managedToolDirectory, hex.EncodeToString(digest[:])))
	if err != nil {
		return "", fmt.Errorf("resolve managed tool directory: %w", err)
	}

	return dir, nil
}

// InstallTool installs a managed tool for the current consumer.
//
// It replaces each tool only after Go stages the binaries successfully.
//
// Example:
//
//	err := InstallTool(spec, env)
func InstallTool(spec string, env []string) error {
	words := strings.Fields(spec)
	if len(words) == 0 {
		return errEmptyInstallSpec
	}

	dir, err := managedToolDir(context.Background(), spec)
	if err != nil {
		return err
	}

	slog.Info("lint install go tool", slog.String("spec", spec), slog.String("bin", dir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create tool directory %s: %w", dir, err)
	}

	staging, err := os.MkdirTemp(dir, ".install.")
	if err != nil {
		return fmt.Errorf("stage lint tool in %s: %w", dir, err)
	}

	defer func() { _ = os.RemoveAll(staging) }()

	// #nosec G204 G702 -- Go receives the configured arguments directly.
	cmd := exec.CommandContext(context.Background(), "go", append([]string{"install"}, words...)...)
	cmd.Env = append(
		slices.Clone(env),
		"GOOS="+runtime.GOOS,
		"GOARCH="+runtime.GOARCH,
		"GOBIN="+staging,
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		slog.Error("install lint tool", slog.String("spec", spec), slog.Any("err", err))

		return fmt.Errorf("install tool %s: %w", spec, err)
	}

	installed, err := os.ReadDir(staging)
	if err != nil {
		slog.Error("list staged lint tools", slog.Any("err", err))

		return fmt.Errorf("list staged binaries in %s: %w", staging, err)
	}

	for _, entry := range installed {
		name := entry.Name()
		if err := os.Rename(filepath.Join(staging, name), filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("publish managed binary %s: %w", name, err)
		}
	}

	return nil
}

// ManagedPackagePath resolves a tool by its Go package basename.
//
// It uses the same consumer directory as InstallTool.
//
// Example:
//
//	path, err := ManagedPackagePath(spec)
func ManagedPackagePath(spec string) (string, error) {
	return ManagedPackagePathContext(context.Background(), spec)
}

// ManagedPackagePathContext resolves a tool by its Go package basename.
//
// The context controls the Go toolchain lookup.
//
// Example:
//
//	path, err := ManagedPackagePathContext(ctx, spec)
func ManagedPackagePathContext(ctx context.Context, spec string) (string, error) {
	packagePath, _, _ := strings.Cut(spec, "@")

	return managedToolPath(ctx, spec, filepath.Base(packagePath))
}

// ManagedGolangciPath resolves the consumer's default golangci-lint binary.
//
// The path uses the active Go toolchain and selected install specification.
//
// Example:
//
//	binary, err := ManagedGolangciPath(ctx)
func ManagedGolangciPath(ctx context.Context) (string, error) {
	spec, err := GolangciInstallSpec()
	if err != nil {
		return "", err
	}

	return managedToolPath(ctx, spec, defaultGolangciBinary)
}

func resolveLintCommand(
	name string,
	hostEnv []string,
	executableTool func(string) bool,
) (string, error) {
	if name != defaultGolangciBinary {
		return name, nil
	}

	binary, err := ManagedGolangciPath(context.Background())
	if err != nil {
		return "", err
	}

	if !executableTool(binary) {
		err := PrepareTools(
			func(spec string) error { return InstallTool(spec, hostEnv) },
			executableTool,
		)
		if err != nil {
			return "", err
		}
	}

	return binary, nil
}

// CaptureTool captures a lint command under the analysis environment.
//
// It resolves the default golangci-lint command to the consumer's executable.
//
// Example:
//
//	status, err := CaptureTool(name, args, env, hostEnv, outputPath)
func CaptureTool(
	name string,
	args []string,
	env []string,
	hostEnv []string,
	executableTool func(string) bool,
	outputPath string,
) (int, error) {
	binary, err := resolveLintCommand(name, hostEnv, executableTool)
	if err != nil {
		return 0, err
	}

	result, err := capture.Run(binary, args, env, outputPath)
	if err != nil {
		slog.Error("capture lint tool", slog.Any("err", err))

		return 0, fmt.Errorf("capture lint tool %s: %w", binary, err)
	}

	return result.Status, nil
}

// RunTool streams a lint command's output.
//
// It resolves the default golangci-lint command to the consumer's executable.
//
// Example:
//
//	err := RunTool(name, args, env, hostEnv)
func RunTool(
	name string,
	args []string,
	env []string,
	hostEnv []string,
	executableTool func(string) bool,
) error {
	binary, err := resolveLintCommand(name, hostEnv, executableTool)
	if err != nil {
		return err
	}

	slog.Info("lint run cpu command", slog.String("command", binary), slog.Int("args", len(args)))
	cmd := exec.CommandContext(context.Background(), binary, args...)
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	err = cmd.Run()
	if err != nil {
		slog.Error("run lint tool", slog.Any("err", err))

		return fmt.Errorf("run lint tool %s: %w", binary, err)
	}

	return nil
}

// InstallBinary installs a tool and returns its consumer-owned path.
//
// It reports failure before a caller can run the tool.
//
// Example:
//
//	binary, err := InstallBinary(spec, "govulncheck", env)
func InstallBinary(spec string, binary string, env []string) (string, error) {
	if err := InstallTool(spec, env); err != nil {
		return "", err
	}

	return ManagedToolPath(spec, binary)
}

// ToolOutput runs an already resolved tool and returns its combined output.
//
// It passes the requested analysis environment to the subprocess.
//
// Example:
//
//	output, err := ToolOutput(binary, args, env)
func ToolOutput(binary string, args []string, env []string) ([]byte, error) {
	slog.Info("build-check run tool", slog.String("tool", filepath.Base(binary)))
	cmd := exec.CommandContext(context.Background(), binary, args...)
	cmd.Env = env

	output, err := cmd.CombinedOutput()
	if err != nil {
		slog.Error("collect tool output", slog.Any("err", err))

		return output, fmt.Errorf("run %s: %w", filepath.Base(binary), err)
	}

	return output, nil
}
