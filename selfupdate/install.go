package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

var (
	errMixedInstallRepositories = errors.New("install set mixes repositories")
	errRepeatedInstallBinary    = errors.New("install set repeats binary")
	errRepeatedInstallName      = errors.New("install set repeats name")
	errInvalidInstallSymlink    = errors.New("must be a plain name with a target")
	errInstallOptionsRequired   = errors.New("install options are required")
	errInvalidReleaseChannel    = errors.New("release channel must be rolling or stable")
	errInstallBinDirRequired    = errors.New("install bin dir is required")
)

// ReleaseChannel selects which GitHub release stream resolves when no exact
// version tag is supplied.
type ReleaseChannel string

const (
	// ReleaseChannelRolling selects the newest non-draft release, including
	// prereleases.
	ReleaseChannelRolling ReleaseChannel = "rolling"
	// ReleaseChannelStable selects GitHub's latest non-prerelease release.
	ReleaseChannelStable ReleaseChannel = "stable"
)

// InstallReleaseBinaryOptions configures one release binary install.
type InstallReleaseBinaryOptions struct {
	Options Options
	Version string
	Channel ReleaseChannel
	BinDir  string
}

// InstallReleaseBinaryResult describes the release asset that was installed.
type InstallReleaseBinaryResult struct {
	Tag         string
	AssetName   string
	InstallPath string
}

// InstallReleaseBinary installs the archive for the runtime platform.
//
// It resolves the requested release, verifies its archive, and returns the
// installed path.
//
// For example, requesting Version "v1.2.3" for binary "widget" with a
// non-empty Repo into "/usr/local/bin" when release resolution, asset
// selection, verification, extraction, and installation succeed returns
// InstallPath "/usr/local/bin/widget".
func InstallReleaseBinary(
	ctx context.Context,
	installOptions InstallReleaseBinaryOptions,
) (InstallReleaseBinaryResult, error) {
	options := resolveOptions(installOptions.Options)
	if err := validateInstallReleaseBinaryInput(options.Config, installOptions.BinDir); err != nil {
		return InstallReleaseBinaryResult{}, err
	}

	latest, err := resolveRequestedRelease(
		ctx,
		options,
		installOptions.Version,
		installOptions.Channel,
	)
	if err != nil {
		return InstallReleaseBinaryResult{}, err
	}

	asset, err := selectArchiveAsset(latest.Assets, options.Config.Binary)
	if err != nil {
		return InstallReleaseBinaryResult{}, err
	}

	if err := os.MkdirAll(options.CacheDir, 0o700); err != nil {
		options.Log.WarnContext(
			ctx,
			"release install cache dir create failed",
			"path",
			options.CacheDir,
			"err",
			err,
		)

		return InstallReleaseBinaryResult{}, fmt.Errorf("create release install cache dir: %w", err)
	}

	archivePath := filepath.Join(options.CacheDir, filepath.Base(asset.Name))
	if err := downloadReleaseAsset(ctx, options, asset, archivePath); err != nil {
		return InstallReleaseBinaryResult{}, err
	}

	if err := updateVerifyChecksum(ctx, options, latest, asset, archivePath); err != nil {
		return InstallReleaseBinaryResult{}, err
	}

	if err := verifyGitHubAttestations(ctx, options, latest, asset, archivePath); err != nil {
		return InstallReleaseBinaryResult{}, err
	}

	candidatePath, cleanup, err := updateExtractCandidate(
		archivePath,
		options.Config.Binary,
		options.Config.MaxBinaryBytes,
		installOptions.BinDir,
	)
	if err != nil {
		return InstallReleaseBinaryResult{}, err
	}
	defer cleanup()
	installPath := filepath.Join(installOptions.BinDir, options.Config.Binary)
	if err := installCandidate(candidatePath, installPath); err != nil {
		return InstallReleaseBinaryResult{}, err
	}

	return InstallReleaseBinaryResult{
		Tag:         latest.TagName,
		AssetName:   asset.Name,
		InstallPath: installPath,
	}, nil
}

// InstallReleaseBinariesOptions configures an install of several binaries from
// one release of one repository into one bin directory.
type InstallReleaseBinariesOptions struct {
	Options []Options
	Version string
	Channel ReleaseChannel
	BinDir  string
	// Symlinks lists symlinks in BinDir that the install writes in the same
	// commit as the binaries, with the same backup and rollback.
	Symlinks []InstallSymlink
}

// InstallSymlink is a symlink named Name in the bin directory that points at
// Target.
type InstallSymlink struct {
	Name   string
	Target string
}

// InstallReleaseBinaries installs several binaries from one release.
//
// It stages and verifies every binary before replacing any installed file.
// All installation options must use the same repository.
//
// For example, when repository options and BinDir are valid, both "widget"
// and "widgetd" have matching platform archives in one repository on
// ReleaseChannelStable, and downloads, verification, and installation succeed,
// InstallReleaseBinaries returns two results under "/usr/local/bin".
func InstallReleaseBinaries(
	ctx context.Context,
	installOptions InstallReleaseBinariesOptions,
) ([]InstallReleaseBinaryResult, error) {
	return installReleaseBinaries(ctx, installOptions, verifyGitHubAttestations)
}

func installReleaseBinaries(
	ctx context.Context,
	installOptions InstallReleaseBinariesOptions,
	verifyAttestation releaseAttestationVerifier,
) ([]InstallReleaseBinaryResult, error) {
	if len(installOptions.Options) == 0 {
		return nil, errInstallOptionsRequired
	}

	resolvedOptions := make([]Options, 0, len(installOptions.Options))
	for _, option := range installOptions.Options {
		option.InstallPath = filepath.Join(installOptions.BinDir, option.Config.Binary)
		option.DryRun = false
		resolved := resolveOptions(option)
		if err := validateInstallReleaseBinaryInput(
			resolved.Config,
			installOptions.BinDir,
		); err != nil {
			return nil, err
		}

		resolvedOptions = append(resolvedOptions, resolved)
	}

	binaries := make(map[string]bool, len(resolvedOptions))
	for _, option := range resolvedOptions {
		if option.Config.Repo != resolvedOptions[0].Config.Repo {
			return nil, fmt.Errorf(
				"%w %s and %s",
				errMixedInstallRepositories,
				resolvedOptions[0].Config.Repo,
				option.Config.Repo,
			)
		}

		if binaries[option.Config.Binary] {
			return nil, fmt.Errorf("%w %s", errRepeatedInstallBinary, option.Config.Binary)
		}

		binaries[option.Config.Binary] = true
	}

	for _, symlink := range installOptions.Symlinks {
		if symlink.Name == "" || filepath.Base(symlink.Name) != symlink.Name ||
			symlink.Target == "" {
			return nil, fmt.Errorf(
				"install symlink %q to %q %w",
				symlink.Name,
				symlink.Target,
				errInvalidInstallSymlink,
			)
		}

		if binaries[symlink.Name] {
			return nil, fmt.Errorf("%w %s", errRepeatedInstallName, symlink.Name)
		}

		binaries[symlink.Name] = true
	}

	var results []InstallReleaseBinaryResult
	err := updateWithLock(
		ctx,
		resolvedOptions[0].StatePath,
		func() error {
			installed, installErr := installReleaseSet(
				ctx,
				resolvedOptions,
				installOptions,
				verifyAttestation,
			)
			results = installed

			return installErr
		},
	)
	if err != nil {
		resolvedOptions[0].Log.WarnContext(ctx, "release install set failed", "err", err)

		return nil, err
	}

	return results, nil
}

func installReleaseSet(
	ctx context.Context,
	options []Options,
	installOptions InstallReleaseBinariesOptions,
	verifyAttestation releaseAttestationVerifier,
) ([]InstallReleaseBinaryResult, error) {
	recoverOptions := append([]Options(nil), options...)

	for _, symlink := range installOptions.Symlinks {
		recoveryOption := options[0]
		recoveryOption.InstallPath = filepath.Join(installOptions.BinDir, symlink.Name)
		recoverOptions = append(recoverOptions, recoveryOption)
	}

	if err := recoverInterruptedInstall(recoverOptions); err != nil {
		return nil, err
	}

	latest, err := resolveRequestedRelease(
		ctx,
		options[0],
		installOptions.Version,
		installOptions.Channel,
	)
	if err != nil {
		return nil, err
	}

	staged := make([]stagedCandidate, 0, len(options)+len(installOptions.Symlinks))
	defer func() {
		for _, candidate := range staged {
			candidate.cleanup()
		}
	}()

	for _, symlink := range installOptions.Symlinks {
		candidate, err := stageSymlink(installOptions.BinDir, symlink)
		if err != nil {
			return nil, err
		}

		staged = append(staged, candidate)
	}

	results := make([]InstallReleaseBinaryResult, 0, len(options))
	for _, option := range options {
		candidate, err := stageCandidate(ctx, option, latest, verifyAttestation)
		if err != nil {
			return nil, err
		}

		staged = append(staged, candidate)
		asset, err := selectArchiveAsset(latest.Assets, option.Config.Binary)
		if err != nil {
			return nil, err
		}

		results = append(
			results,
			InstallReleaseBinaryResult{
				Tag:         latest.TagName,
				AssetName:   asset.Name,
				InstallPath: option.InstallPath,
			},
		)
	}

	if err := installCandidates(staged, installCommitMarkerPath(options[0])); err != nil {
		return nil, err
	}

	return results, nil
}

// stageSymlink writes symlink as a hidden candidate in binDir, named like a
// staged binary candidate for recoverInterruptedInstall.
func stageSymlink(binDir string, symlink InstallSymlink) (stagedCandidate, error) {
	targetPath := symlink.Target
	if !filepath.IsAbs(targetPath) {
		targetPath = filepath.Join(binDir, targetPath)
	}

	if _, err := os.Stat(targetPath); err != nil {
		slog.Warn(
			"release install symlink target missing",
			"name",
			symlink.Name,
			"target",
			symlink.Target,
			"err",
			err,
		)

		return stagedCandidate{}, fmt.Errorf(
			"install symlink %s target %s: %w",
			symlink.Name,
			symlink.Target,
			err,
		)
	}

	reserved, err := os.CreateTemp(binDir, "."+symlink.Name+"-candidate-*")
	if err != nil {
		slog.Warn("release install symlink candidate reserve failed", "dir", binDir, "err", err)

		return stagedCandidate{}, fmt.Errorf("reserve symlink candidate: %w", err)
	}

	candidatePath := reserved.Name()
	_ = reserved.Close()
	_ = os.Remove(candidatePath)
	if err := os.Symlink(symlink.Target, candidatePath); err != nil {
		slog.Warn(
			"release install symlink candidate create failed",
			"path",
			candidatePath,
			"err",
			err,
		)

		return stagedCandidate{}, fmt.Errorf("create symlink candidate: %w", err)
	}

	return stagedCandidate{
		binary:             symlink.Name,
		path:               candidatePath,
		installPath:        filepath.Join(binDir, symlink.Name),
		cleanup:            func() { _ = os.Remove(candidatePath) },
		launchCheckSkipped: false,
	}, nil
}

func resolveRequestedRelease(
	ctx context.Context,
	options Options,
	version string,
	channel ReleaseChannel,
) (release, error) {
	version = strings.TrimSpace(version)
	if version != "" {
		return fetchReleaseByTag(ctx, options, version)
	}

	resolvedOptions, err := optionsForReleaseChannel(options, channel)
	if err != nil {
		return release{}, err
	}

	return updateFetchLatestRelease(ctx, resolvedOptions)
}

func optionsForReleaseChannel(options Options, channel ReleaseChannel) (Options, error) {
	resolvedChannel, err := normalizeReleaseChannel(channel)
	if err != nil {
		return Options{}, err
	}

	allowPrerelease := resolvedChannel == ReleaseChannelRolling
	options.Config.AllowPrerelease = &allowPrerelease

	return options, nil
}

func normalizeReleaseChannel(channel ReleaseChannel) (ReleaseChannel, error) {
	if channel == "" {
		return ReleaseChannelRolling, nil
	}

	switch channel {
	case ReleaseChannelRolling, ReleaseChannelStable:
		return channel, nil
	default:
		return "", errInvalidReleaseChannel
	}
}

func validateInstallReleaseBinaryInput(cfg Config, binDir string) error {
	if strings.TrimSpace(cfg.Repo) == "" {
		return errUpdateRepoRequired
	}

	if strings.TrimSpace(cfg.Binary) == "" {
		return errUpdateBinaryRequired
	}

	if strings.TrimSpace(binDir) == "" {
		return errInstallBinDirRequired
	}

	return nil
}
