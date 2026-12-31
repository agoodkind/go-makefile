package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const diskUtility = "/usr/bin/hdiutil"

var errInvalidMember = errors.New("expected a regular file at the root of the disk image")

type releaseFile struct {
	name  string
	path  string
	image bool
}

// Share a mount only across requests with identical verification requirements.
type imageKey struct {
	asset                     releaseAsset
	signer, commit, checksums string
	maxBytes                  int64
}

type releaseFiles struct {
	latest release
	verify releaseAttestationVerifier
	images map[imageKey]string
	run    func(context.Context, string, ...string) error
}

func newReleaseFiles(
	latest release,
	verify releaseAttestationVerifier,
) *releaseFiles {
	return &releaseFiles{
		latest: latest,
		verify: verify,
		images: make(map[imageKey]string),
		run:    runImageTool,
	}
}

func (files *releaseFiles) open(ctx context.Context, opts Options) (releaseFile, error) {
	asset, err := selectUpdateAsset(files.latest.Assets, opts.Config)
	if err != nil {
		return releaseFile{}, err
	}

	return files.prepare(ctx, opts, asset)
}

func (files *releaseFiles) prepare(ctx context.Context, opts Options, asset releaseAsset) (
	releaseFile,
	error,
) {
	if err := os.MkdirAll(opts.CacheDir, 0o700); err != nil {
		slog.WarnContext(ctx, "create update cache", "err", err)

		return releaseFile{}, fmt.Errorf("create update cache dir: %w", err)
	}

	if filepath.Ext(asset.Name) != ".dmg" {
		path := filepath.Join(opts.CacheDir, filepath.Base(asset.Name))
		if err := files.download(ctx, opts, asset, path); err != nil {
			return releaseFile{}, err
		}

		return releaseFile{name: asset.Name, path: path, image: false}, nil
	}

	key := imageKey{
		asset:     asset,
		signer:    opts.Config.SignerWorkflowURI,
		commit:    opts.ExpectedCommit,
		checksums: checksumsAssetNameFor(opts),
		maxBytes:  opts.Config.MaxDownloadBytes,
	}
	if mount, found := files.images[key]; found {
		return releaseFile{name: asset.Name, path: mount, image: true}, nil
	}

	dir, err := os.MkdirTemp(opts.CacheDir, "image-*")
	if err != nil {
		slog.WarnContext(ctx, "create disk image directory", "err", err)

		return releaseFile{}, fmt.Errorf("create disk image directory: %w", err)
	}

	mount := filepath.Join(dir, "volume")
	if err := files.attach(ctx, opts, asset, mount); err != nil {
		slog.WarnContext(ctx, "prepare update image", "asset", asset.Name, "err", err)
		if _, statErr := os.Lstat(mount); statErr == nil {
			files.images[key] = mount

			return releaseFile{}, err
		}

		return releaseFile{}, errors.Join(err, removeImageFiles(dir))
	}

	files.images[key] = mount

	return releaseFile{name: asset.Name, path: mount, image: true}, nil
}

func (files *releaseFiles) download(
	ctx context.Context,
	opts Options,
	asset releaseAsset,
	path string,
) error {
	if err := downloadReleaseAsset(ctx, opts, asset, path); err != nil {
		return err
	}

	if err := updateVerifyChecksum(ctx, opts, files.latest, asset, path); err != nil {
		return err
	}

	return files.verify(ctx, opts, files.latest, asset, path)
}

func (files *releaseFiles) attach(
	ctx context.Context,
	opts Options,
	asset releaseAsset,
	mount string,
) error {
	path := filepath.Join(filepath.Dir(mount), "release.dmg")
	if err := files.download(ctx, opts, asset, path); err != nil {
		return err
	}

	if err := files.run(ctx, "/usr/bin/codesign", "--verify", "--strict", path); err != nil {
		return err
	}

	// Gatekeeper reads the stapled ticket when it assesses the outer image.
	if err := files.run(
		ctx,
		"/usr/sbin/spctl",
		"--assess",
		"--type",
		"open",
		"--context",
		"context:primary-signature",
		path,
	); err != nil {
		return err
	}

	return files.run(
		ctx,
		diskUtility,
		"attach",
		"-readonly",
		"-nobrowse",
		"-mountpoint",
		mount,
		path,
	)
}

func runImageTool(ctx context.Context, command string, args ...string) error {
	output, err := exec.CommandContext(ctx, command, args...).CombinedOutput()
	if err != nil {
		slog.WarnContext(ctx, "run disk image tool", "tool", command, "err", err)

		return fmt.Errorf("%s %s: %w: %s", command, args[0], err, strings.TrimSpace(string(output)))
	}

	return nil
}

func removeImageFiles(dir string) error {
	path := filepath.Join(dir, "release.dmg")
	for _, file := range []string{path, path + provenanceBundleSuffix, dir} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remove update file", "path", file, "err", err)

			return fmt.Errorf("remove disk image file: %w", err)
		}
	}

	return nil
}

func (files *releaseFiles) close() error {
	var failures []error
	for key, mount := range files.images {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := files.run(ctx, diskUtility, "detach", mount)
		cancel()
		if err != nil {
			slog.Warn("detach update image", "mount", mount, "err", err)
			failures = append(failures, fmt.Errorf("detach %s: %w", mount, err))
			continue
		}

		delete(files.images, key)
		if err := removeImageFiles(filepath.Dir(mount)); err != nil {
			failures = append(failures, err)
		}
	}

	return errors.Join(failures...)
}

func (files *releaseFiles) cleanup() {
	if err := files.close(); err != nil {
		slog.Warn("clean up update images", "err", err)
	}
}

func (source releaseFile) extract(cfg Config, target string) (string, func(), error) {
	if !source.image {
		return updateExtractCandidate(source.path, cfg.Binary, cfg.MaxBinaryBytes, target)
	}

	member := cfg.DarwinMember
	if member == "" {
		member = cfg.Binary
	}

	if !filepath.IsLocal(member) || filepath.Base(member) != member {
		return "", nil, errInvalidMember
	}

	path := filepath.Join(source.path, member)
	info, err := os.Lstat(path)
	if err != nil {
		slog.Warn("read disk image member", "path", path, "err", err)

		return "", nil, fmt.Errorf("read disk image member: %w", err)
	}

	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s: %w", member, errInvalidMember)
	}

	if info.Size() <= 0 || info.Size() > cfg.MaxBinaryBytes {
		return "", nil, fmt.Errorf("%w %d outside allowed range", errCandidateSize, info.Size())
	}

	file, err := os.Open(path)
	if err != nil {
		slog.Warn("open disk image member", "path", path, "err", err)

		return "", nil, fmt.Errorf("open disk image member: %w", err)
	}
	defer func() { _ = file.Close() }()

	candidate, cleanup, err := reserveCandidate(target, cfg.Binary)
	if err != nil {
		return "", nil, err
	}

	// Copy the executable bytes without Finder metadata from the mounted volume.
	if err := writeCandidate(candidate, file, info.Size()); err != nil {
		cleanup()

		return "", nil, err
	}

	return candidate, cleanup, nil
}
