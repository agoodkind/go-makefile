// Package installer installs binaries from GitHub releases.
package installer

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"goodkind.io/go-makefile/selfupdate"
)

const (
	githubTokenEnv = "GITHUB_TOKEN"
	ghTokenEnv     = "GH_TOKEN"
	xdgBinHomeEnv  = "XDG_BIN_HOME"
)

type installerOptions struct {
	repo             string
	binary           string
	darwinImage      string
	binDir           string
	version          string
	maxDownloadBytes int64
	maxBinaryBytes   int64
	postInstallArgs  []string
}

var (
	errRepoRequired   = errors.New("--repo is required")
	errBinaryRequired = errors.New("--binary is required")
	errBinDirRequired = errors.New("--bin-dir is required")
)

// InstallRelease installs a binary from the requested release.
type InstallRelease func(
	context.Context,
	selfupdate.InstallReleaseBinaryOptions,
) (selfupdate.InstallReleaseBinaryResult, error)

// Main runs the installer with command-line arguments and production services.
//
// The command exits with the returned status.
//
//	os.Exit(installer.Main())
func Main() int {
	return Run(
		context.Background(),
		os.Args[1:],
		os.Stdout,
		os.Stderr,
		selfupdate.InstallReleaseBinary,
		execInstalledBinary,
	)
}

// Run parses command-line arguments and installs the requested binary.
//
// It passes ctx to installation and executes any post-install arguments.
// The caller supplies the installation and execution operations:
//
//	args := []string{"--unrecognized-option"}
//	status := Run(ctx, args, stdout, stderr, installRelease, execute)
//	fmt.Println(status) // 2 for invalid arguments.
func Run(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	installRelease InstallRelease,
	execute func(string, []string) error,
) int {
	options, err := parseInstallerOptions(args, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "go-mk-install: %v\n", err)

		return 1
	}

	result, err := installRelease(
		ctx,
		selfupdate.InstallReleaseBinaryOptions{
			Options: selfupdateOptions(options),
			Version: options.version,
			Channel: selfupdate.ReleaseChannelRolling,
			BinDir:  options.binDir,
		},
	)
	if err != nil {
		fmt.Fprintf(stderr, "go-mk-install: %v\n", err)

		return 1
	}

	fmt.Fprintf(stdout, "installed: %s\n", result.InstallPath)
	fmt.Fprintf(stdout, "tag: %s\n", result.Tag)
	fmt.Fprintf(stdout, "asset: %s\n", result.AssetName)
	if len(options.postInstallArgs) == 0 {
		return 0
	}

	if err := execute(result.InstallPath, options.postInstallArgs); err != nil {
		fmt.Fprintf(stderr, "go-mk-install: %v\n", err)

		return 1
	}

	return 0
}

func parseInstallerOptions(args []string, stderr io.Writer) (installerOptions, error) {
	var options installerOptions
	options.binDir = defaultInstallerBinDir()
	flagSet := flag.NewFlagSet("go-mk-install", flag.ContinueOnError)
	flagSet.SetOutput(stderr)
	flagSet.StringVar(&options.repo, "repo", "", "GitHub repository in OWNER/NAME form")
	flagSet.StringVar(&options.binary, "binary", "", "release binary name")
	flagSet.StringVar(
		&options.darwinImage,
		"darwin-image",
		"",
		"macOS disk image name without the platform suffix",
	)
	flagSet.StringVar(
		&options.binDir,
		"bin-dir",
		options.binDir,
		"directory to install the binary into",
	)
	flagSet.StringVar(&options.version, "version", "", "exact release tag to install")
	flagSet.Int64Var(
		&options.maxDownloadBytes,
		"max-download-bytes",
		0,
		"reject a release asset larger than this many bytes; 0 uses the default",
	)
	flagSet.Int64Var(
		&options.maxBinaryBytes,
		"max-binary-bytes",
		0,
		"reject an unpacked binary larger than this many bytes; 0 uses the default",
	)
	if err := flagSet.Parse(args); err != nil {
		slog.Error("parse installer flags", slog.Any("err", err))

		return installerOptions{}, fmt.Errorf("parse installer flags: %w", err)
	}

	options.postInstallArgs = append([]string{}, flagSet.Args()...)
	if strings.TrimSpace(options.repo) == "" {
		return installerOptions{}, errRepoRequired
	}

	if strings.TrimSpace(options.binary) == "" {
		return installerOptions{}, errBinaryRequired
	}

	if strings.TrimSpace(options.binDir) == "" {
		return installerOptions{}, errBinDirRequired
	}

	return options, nil
}

func selfupdateOptions(options installerOptions) selfupdate.Options {
	token := strings.TrimSpace(os.Getenv(githubTokenEnv))
	if token == "" {
		token = strings.TrimSpace(os.Getenv(ghTokenEnv))
	}

	var resolved selfupdate.Options
	resolved.Config.Repo = options.repo
	resolved.Config.Binary = options.binary
	resolved.Config.DarwinImage = options.darwinImage
	resolved.Config.AuthToken = token
	resolved.Config.MaxDownloadBytes = options.maxDownloadBytes
	resolved.Config.MaxBinaryBytes = options.maxBinaryBytes

	return resolved
}

func defaultInstallerBinDir() string {
	if xdgBinHome := strings.TrimSpace(os.Getenv(xdgBinHomeEnv)); xdgBinHome != "" {
		return xdgBinHome
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "bin")
	}

	return filepath.Join(".local", "bin")
}

func execInstalledBinary(path string, args []string) error {
	argv := make([]string, 0, len(args)+1)
	argv = append(argv, path)
	argv = append(argv, args...)

	if err := syscall.Exec(path, argv, os.Environ()); err != nil {
		slog.Error("execute installed binary", slog.String("path", path), slog.Any("err", err))

		return fmt.Errorf("execute installed binary %s: %w", path, err)
	}

	return nil
}
