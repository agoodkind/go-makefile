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
	"goodkind.io/go-makefile/internal/logsummary"
)

const (
	// GolangciBinaryEnv selects the executable for golangci-lint.
	GolangciBinaryEnv = "GOLANGCI_LINT"
	// CaptureCommandOperation identifies the lint capture step.
	CaptureCommandOperation = "capture lint command"
	// CaptureCommandErrorFormat wraps lint capture failures.
	CaptureCommandErrorFormat = "capture lint command: %w"
	// RunCommandOperation identifies the lint execution step.
	RunCommandOperation = "run lint command"
	// RunCommandErrorFormat wraps lint execution failures.
	RunCommandErrorFormat = "run lint command: %w"
	// InstallToolOperation identifies the managed installation step.
	InstallToolOperation = "install lint tool"
	// InstallToolErrorFormat wraps managed installation failures.
	InstallToolErrorFormat = "install lint tool: %w"
	// ResolveMutationToolOperation identifies the mutation executable lookup.
	ResolveMutationToolOperation = "resolve mutation tool"
	// ResolveMutationToolErrorFormat wraps mutation executable lookup failures.
	ResolveMutationToolErrorFormat    = "resolve mutation tool: %w"
	goToolCommand                     = "go"
	goEnvironmentCommand              = "env"
	goVersionEnv                      = "GOVERSION"
	goInstallCommand                  = "install"
	goOSEnvAssignment                 = GoOSEnv + "="
	goArchEnvAssignment               = GoArchEnv + "="
	goBinEnvAssignment                = GoBinEnv + "="
	managedToolKeySeparator           = "\x00"
	managedInstallStagingPrefix       = ".install."
	goEnvironmentLookupOperation      = "lint resolve go env"
	goToolchainReadOperation          = "read Go toolchain version"
	managedToolDirectoryFailure       = "resolve managed tool directory: %w"
	managedInstallOperation           = "lint install go tool"
	managedToolDirectoryCreateFailure = "create tool directory %s: %w"
	managedToolStagingFailure         = "stage lint tool in %s: %w"
	managedToolInstallFailure         = "install tool %s: %w"
	managedToolListOperation          = "list staged lint tools"
	managedToolListFailure            = "list staged binaries in %s: %w"
	managedToolPublishFailure         = "publish managed binary %s: %w"
	managedToolCaptureOperation       = "capture lint tool"
	managedToolCaptureFailure         = "capture lint tool %s: %w"
	managedToolRunOperation           = "lint run cpu command"
	managedToolRunFailureOperation    = "run lint tool"
	managedToolRunFailure             = "run lint tool %s: %w"
	toolOutputRunOperation            = "build-check run tool"
	toolOutputFailureOperation        = "collect tool output"
	toolOutputFailure                 = "run %s: %w"
	goEnvironmentField                = "var"
	toolSpecField                     = "spec"
	toolBinField                      = "bin"
	toolCommandField                  = "command"
	toolArgumentsField                = "args"
	toolNameField                     = "tool"
	managedToolDirectory              = ".make/lint-bin"
	// DefaultGolangciBinary identifies the managed golangci-lint command.
	DefaultGolangciBinary     = "golangci-lint"
	installVersionSeparator   = "@"
	managedToolDirectoryMode  = 0o755
	missingGoVersionMessage   = "go env GOVERSION did not return a Go toolchain version"
	missingInstallSpecMessage = "go install requires a tool specification"
	goToolchainReadFailure    = "read Go toolchain version: %w"
)

var (
	errEmptyGoVersion   = errors.New(missingGoVersionMessage)
	errEmptyInstallSpec = errors.New(missingInstallSpecMessage)
)

// ManagedToolPath resolves an executable for the consumer's install spec.
//
// The directory uses the current Go version and host platform.
//
//	const spec = "github.com/fzipp/gocyclo/cmd/gocyclo@latest"
//	binary, err := ManagedToolPath(spec, "gocyclo")
//	if err != nil {
//		return err
//	}
//	return runGocyclo(binary)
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
	slog.Info(goEnvironmentLookupOperation, slog.String(goEnvironmentField, goVersionEnv))
	output, err := exec.CommandContext(
		ctx,
		goToolCommand,
		goEnvironmentCommand,
		goVersionEnv,
	).Output()
	if err != nil {
		slog.ErrorContext(ctx, goToolchainReadOperation, slog.Any(logsummary.ErrorKey, err))

		return "", fmt.Errorf(goToolchainReadFailure, err)
	}

	goVersion := strings.TrimSpace(string(output))
	if goVersion == "" {
		return "", errEmptyGoVersion
	}

	input := strings.Join(
		[]string{runtime.GOOS, runtime.GOARCH, goVersion, spec},
		managedToolKeySeparator,
	)
	digest := sha256.Sum256([]byte(input))

	dir, err := filepath.Abs(filepath.Join(managedToolDirectory, hex.EncodeToString(digest[:])))
	if err != nil {
		return "", fmt.Errorf(managedToolDirectoryFailure, err)
	}

	return dir, nil
}

// InstallTool installs a managed tool for the current consumer.
//
// It replaces each tool only after Go stages the binaries successfully.
//
//	const spec = "github.com/fzipp/gocyclo/cmd/gocyclo@latest"
//	if err := InstallTool(spec, os.Environ()); err != nil {
//		return fmt.Errorf("prepare the complexity check: %w", err)
//	}
//	return runComplexityCheck()
func InstallTool(spec string, env []string) error {
	words := strings.Fields(spec)
	if len(words) == 0 {
		return errEmptyInstallSpec
	}

	dir, err := managedToolDir(context.Background(), spec)
	if err != nil {
		return err
	}

	slog.Info(
		managedInstallOperation,
		slog.String(toolSpecField, spec),
		slog.String(toolBinField, dir),
	)
	if err := os.MkdirAll(dir, managedToolDirectoryMode); err != nil {
		return fmt.Errorf(managedToolDirectoryCreateFailure, dir, err)
	}

	staging, err := os.MkdirTemp(dir, managedInstallStagingPrefix)
	if err != nil {
		return fmt.Errorf(managedToolStagingFailure, dir, err)
	}

	defer func() { _ = os.RemoveAll(staging) }()

	// #nosec G204 G702 -- Go receives the configured arguments directly.
	cmd := exec.CommandContext(
		context.Background(),
		goToolCommand,
		append([]string{goInstallCommand}, words...)...,
	)
	cmd.Env = append(
		slices.Clone(env),
		goOSEnvAssignment+runtime.GOOS,
		goArchEnvAssignment+runtime.GOARCH,
		goBinEnvAssignment+staging,
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		slog.Error(
			InstallToolOperation,
			slog.String(toolSpecField, spec),
			slog.Any(logsummary.ErrorKey, err),
		)

		return fmt.Errorf(managedToolInstallFailure, spec, err)
	}

	installed, err := os.ReadDir(staging)
	if err != nil {
		slog.Error(managedToolListOperation, slog.Any(logsummary.ErrorKey, err))

		return fmt.Errorf(managedToolListFailure, staging, err)
	}

	for _, entry := range installed {
		name := entry.Name()
		if err := os.Rename(filepath.Join(staging, name), filepath.Join(dir, name)); err != nil {
			return fmt.Errorf(managedToolPublishFailure, name, err)
		}
	}

	return nil
}

// ManagedPackagePath resolves a tool by its Go package basename.
//
// It uses the same consumer directory as InstallTool.
//
//	path, err := ManagedPackagePath("golang.org/x/tools/cmd/deadcode@latest")
//	if err != nil {
//		return err
//	}
//	fmt.Println(filepath.Base(path))
func ManagedPackagePath(spec string) (string, error) {
	return ManagedPackagePathContext(context.Background(), spec)
}

// ManagedPackagePathContext resolves a tool by its Go package basename.
//
// The context controls the Go toolchain lookup.
//
//	const spec = "goodkind.io/go-makefile/staticcheck/cmd/staticcheck-extra@main"
//	path, err := ManagedPackagePathContext(ctx, spec)
//	if err != nil {
//		return fmt.Errorf("select the historical analyzer: %w", err)
//	}
//	return captureHistory(path)
func ManagedPackagePathContext(ctx context.Context, spec string) (string, error) {
	packagePath, _, _ := strings.Cut(spec, installVersionSeparator)

	return managedToolPath(ctx, spec, filepath.Base(packagePath))
}

// ManagedGolangciPath resolves the consumer's default golangci-lint binary.
//
// The path uses the active Go toolchain and selected install specification.
//
//	binary, err := ManagedGolangciPath(ctx)
//	if err != nil {
//		return err
//	}
//	cmd := exec.CommandContext(ctx, "make", "lint-golangci")
//	cmd.Dir = historyDir
//	cmd.Env = append(os.Environ(), GolangciBinaryEnv+"="+binary)
//	return cmd.Run()
func ManagedGolangciPath(ctx context.Context) (string, error) {
	spec, err := GolangciInstallSpec()
	if err != nil {
		return "", err
	}

	return managedToolPath(ctx, spec, DefaultGolangciBinary)
}

func resolveLintCommand(
	name string,
	hostEnv []string,
	executableTool func(string) bool,
) (string, error) {
	if name != DefaultGolangciBinary {
		return name, nil
	}

	if path, ok := matchingPathGolangci(executableTool); ok {
		return path, nil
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
//	const raw = ".make/golangci-lint.raw.out"
//	args := []string{"run", "./internal/lint"}
//	env := append(os.Environ(), GoMaxProcsEnv+"=2")
//	status, err := CaptureTool("golangci-lint", args, env, os.Environ(), executable, raw)
//	if err != nil {
//		return err
//	}
//	if status != 0 {
//		return fmt.Errorf("golangci-lint exited with status %d. See %s", status, raw)
//	}
//	return nil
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
		slog.Error(managedToolCaptureOperation, slog.Any(logsummary.ErrorKey, err))

		return 0, fmt.Errorf(managedToolCaptureFailure, binary, err)
	}

	return result.Status, nil
}

// RunTool streams a lint command's output.
//
// It resolves the default golangci-lint command to the consumer's executable.
//
//	args := []string{"fmt", "cmd/go-mk/lint.go"}
//	env := append(os.Environ(), GoMaxProcsEnv+"=2")
//	if err := RunTool("golangci-lint", args, env, os.Environ(), executable); err != nil {
//		return fmt.Errorf("format go-mk lint source: %w", err)
//	}
//	return nil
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

	slog.Info(
		managedToolRunOperation,
		slog.String(toolCommandField, binary),
		slog.Int(toolArgumentsField, len(args)),
	)
	cmd := exec.CommandContext(context.Background(), binary, args...)
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	err = cmd.Run()
	if err != nil {
		slog.Error(managedToolRunFailureOperation, slog.Any(logsummary.ErrorKey, err))

		return fmt.Errorf(managedToolRunFailure, binary, err)
	}

	return nil
}

// InstallBinary installs a tool and returns its consumer-owned path.
//
// It reports failure before a caller can run the tool.
//
//	const spec = "golang.org/x/vuln/cmd/govulncheck@latest"
//	scanner, err := InstallBinary(spec, "govulncheck", os.Environ())
//	if err != nil {
//		return err
//	}
//	return exec.CommandContext(ctx, scanner, "./...").Run()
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
//	output, err := ToolOutput(scanner, []string{"./..."}, os.Environ())
//	fmt.Print(string(output))
//	return err
func ToolOutput(binary string, args []string, env []string) ([]byte, error) {
	slog.Info(toolOutputRunOperation, slog.String(toolNameField, filepath.Base(binary)))
	cmd := exec.CommandContext(context.Background(), binary, args...)
	cmd.Env = env

	output, err := cmd.CombinedOutput()
	if err != nil {
		slog.Error(toolOutputFailureOperation, slog.Any(logsummary.ErrorKey, err))

		return output, fmt.Errorf(toolOutputFailure, filepath.Base(binary), err)
	}

	return output, nil
}
