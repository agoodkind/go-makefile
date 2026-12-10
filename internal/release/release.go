// Package release builds, signs, archives and publishes Go binaries.
package release

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

var errUnsupportedArchiveFormat = errors.New("release: unsupported archive format")

// Runner executes release stages with the command's build and signing tools.
type Runner struct {
	checkReleaseCgoStub         func(releaseconfig.Config) error
	provisionCgoDeps            func(string, string) (string, error)
	buildPlatformEnv            func(string, string, string, string) []string
	resolveQuill                func() (string, error)
	signAndNotarizeDarwinBinary func(string, string, string) error
	runProcess                  func(string, []string, []string) error
	writeStdout                 func(string)
}

// New connects the release stages to the platform tools.
//
// The caller supplies the CGO build settings, signing tools, process runner and output.
//
// Use the runner to print a release tag before compiling the binaries.
//
//	runner := release.New(checkCGO, provisionCGO, buildEnv, quill, sign, run, write)
//	return runner.Run("tag", config)
func New(
	checkReleaseCgoStub func(releaseconfig.Config) error,
	provisionCgoDeps func(string, string) (string, error),
	buildPlatformEnv func(string, string, string, string) []string,
	resolveQuill func() (string, error),
	signAndNotarizeDarwinBinary func(string, string, string) error,
	runProcess func(string, []string, []string) error,
	writeStdout func(string),
) *Runner {
	return &Runner{
		checkReleaseCgoStub:         checkReleaseCgoStub,
		provisionCgoDeps:            provisionCgoDeps,
		buildPlatformEnv:            buildPlatformEnv,
		resolveQuill:                resolveQuill,
		signAndNotarizeDarwinBinary: signAndNotarizeDarwinBinary,
		runProcess:                  runProcess,
		writeStdout:                 writeStdout,
	}
}

// RunConfiguredStage executes the stage selected by RELEASE_STAGE.
//
// Make targets omit the variable to run every stage in one process.
//
// Return any configuration or stage error to the release command.
//
//	return runner.RunConfiguredStage(loadConfig)
func (runner *Runner) RunConfiguredStage(
	loadConfig func() (releaseconfig.Config, error),
) error {
	config, err := loadConfig()
	if err != nil {
		return err
	}

	return runner.Run(strings.TrimSpace(os.Getenv("RELEASE_STAGE")), config)
}

// Run executes the requested release stage.
//
// An empty stage runs the complete release. Each matrix job supplies its stage.
//
// The tag stage prints the configured version tag.
//
//	config := releaseconfig.Config{Tag: "v1.2.3"}
//	return runner.Run("tag", config) // Prints v1.2.3.
func (runner *Runner) Run(stage string, cfg releaseconfig.Config) error {
	switch releaseStage(stage) {
	case stageTag:
		return runner.emitReleaseTag(cfg)
	case stageCompile:
		return runner.compileStage(cfg)
	case stagePackage:
		return runner.packageStage(cfg)
	case stageBuild:
		return runner.buildStage(cfg)
	case stagePublish:
		return runner.publishStage(cfg)
	case stageAllInOne:
		return runner.executeRelease(cfg)
	default:
		return fmt.Errorf("release: unknown RELEASE_STAGE %q", stage)
	}
}

// releaseStage is the named enum of release stages the matrix workflow drives
// through RELEASE_STAGE. The empty value runs the single-runner all-in-one
// pipeline; every other unrecognized value is rejected in runRelease.
type releaseStage string

const (
	stageAllInOne releaseStage = ""
	stageTag      releaseStage = "tag"
	stageCompile  releaseStage = "compile"
	stagePackage  releaseStage = "package"
	// stageBuild is the fused compile-and-package stage the earlier single build
	// matrix drove. It is retained for the transition window while the shared
	// release workflows still reference the old component at @main, and is
	// retired once every caller has moved to the compile and package stages.
	stageBuild   releaseStage = "build"
	stagePublish releaseStage = "publish"
)

// emitReleaseTag prints the computed tag so the matrix workflow threads one
// consistent tag to every build and publish job. It writes the tag to stdout
// and, under GitHub Actions, appends `tag=<tag>` to GITHUB_OUTPUT so the calling
// step exposes it as an output.
func (runner *Runner) emitReleaseTag(cfg releaseconfig.Config) error {
	runner.writeStdout(cfg.Tag + "\n")
	outputPath := strings.TrimSpace(os.Getenv("GITHUB_OUTPUT"))
	if outputPath == "" {
		return nil
	}

	slog.Info("release emit tag", slog.String("tag", cfg.Tag))
	file, err := os.OpenFile(outputPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}

	defer func() { _ = file.Close() }()
	archiveFormat := cfg.ArchiveFormat
	if archiveFormat == "" {
		archiveFormat = releaseconfig.ArchiveFormatTarGz
	}

	output := fmt.Sprintf(
		"tag=%s\narchive_format=%s\nchecksums_file=%s\n",
		cfg.Tag,
		archiveFormat,
		cfg.ChecksumsFileName(),
	)
	if _, err = file.WriteString(output); err != nil {
		slog.Error("release write GITHUB_OUTPUT failed", slog.Any("error", err))

		return fmt.Errorf("release: write GITHUB_OUTPUT: %w", err)
	}

	return nil
}

// compileStage cross-compiles the configured platforms without signing,
// archiving, tagging, or publishing. Each native runner sets RELEASE_PLATFORMS
// to its own os/arch, so this compiles one platform with the runner's
// toolchain; cgo is honored through CGO_ENABLED and the system libraries the
// workflow installed. The compiled binaries land under
// dist/<name>_<os>_<arch>/<name> for the package stage to consume, which the
// build job uploads as this platform's artifact.
func (runner *Runner) compileStage(cfg releaseconfig.Config) error {
	if err := os.MkdirAll(cfg.DistDir, 0o755); err != nil {
		return err
	}

	if err := runner.checkReleaseCgoStub(cfg); err != nil {
		return err
	}

	for _, platform := range cfg.Platforms {
		if err := runner.buildPlatform(cfg, platform); err != nil {
			return err
		}
	}

	return nil
}

// packageStage signs, notarizes, and archives the binaries the compile stage
// produced, without recompiling, tagging, or publishing. The package job runs
// after the compile matrix and restores the compiled binaries into the dist
// directory, so this consumes dist/<name>_<os>_<arch>/<name> and writes one
// tar.gz per (binary, platform) pair for the publish stage. Signing is skipped
// when no signing material is present, so a dry run still archives.
func (runner *Runner) packageStage(cfg releaseconfig.Config) error {
	if err := os.MkdirAll(cfg.DistDir, 0o755); err != nil {
		return err
	}

	if err := runner.SignDarwin(cfg); err != nil {
		return err
	}

	_, err := Archives(cfg)

	return err
}

// buildStage is the fused compile-and-package stage the earlier single build
// matrix drove. It compiles, signs, and archives in one pass. It is retained
// for the transition window and is a plain composition of compileStage and
// packageStage, so it stays identical to running the two stages back to back.
func (runner *Runner) buildStage(cfg releaseconfig.Config) error {
	if err := runner.compileStage(cfg); err != nil {
		return err
	}

	return runner.packageStage(cfg)
}

// publishStage writes checksums over the archives the build jobs uploaded into
// the dist directory and publishes the GitHub release, which creates the tag. It
// runs once after the build matrix completes.
func (runner *Runner) publishStage(cfg releaseconfig.Config) error {
	archives, err := distArchives(cfg)
	if err != nil {
		return err
	}

	bundles, err := distProvenanceBundles(cfg)
	if err != nil {
		return err
	}

	checksums, err := writeChecksums(cfg, archives)
	if err != nil {
		return err
	}

	gpgSig, err := SignChecksumsGPG(context.Background(), cfg, checksums)
	if err != nil {
		return err
	}

	assets := slices.Concat(archives, bundles, []string{checksums})
	if gpgSig.SignaturePath != "" {
		assets = append(assets, gpgSig.SignaturePath)
	}

	if err := runner.publishRelease(cfg, assets); err != nil {
		return err
	}

	return PublishRegistry(context.Background(), nil, cfg, archives, checksums, gpgSig)
}

// distArchives returns sorted release archives matching the configured format.
func distArchives(cfg releaseconfig.Config) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(cfg.DistDir, "*"+cfg.ArchiveExt()))
	if err != nil {
		slog.Error("release glob archives failed", slog.Any("error", err))

		return nil, fmt.Errorf("release: glob archives: %w", err)
	}

	sort.Strings(matches)

	return matches, nil
}

func distProvenanceBundles(cfg releaseconfig.Config) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(cfg.DistDir, "*"+cfg.ArchiveExt()+".sigstore.json"))
	if err != nil {
		slog.Error("release glob provenance bundles failed", slog.Any("error", err))

		return nil, fmt.Errorf("release: glob provenance bundles: %w", err)
	}

	sort.Strings(matches)

	return matches, nil
}

// executeRelease runs the ordered release steps and stops on the first error.
func (runner *Runner) executeRelease(cfg releaseconfig.Config) error {
	if err := os.MkdirAll(cfg.DistDir, 0o755); err != nil {
		return err
	}

	if err := runner.checkReleaseCgoStub(cfg); err != nil {
		return err
	}

	for _, platform := range cfg.Platforms {
		if err := runner.buildPlatform(cfg, platform); err != nil {
			return err
		}
	}

	if err := runner.SignDarwin(cfg); err != nil {
		return err
	}

	archives, err := Archives(cfg)
	if err != nil {
		return err
	}

	checksums, err := writeChecksums(cfg, archives)
	if err != nil {
		return err
	}

	gpgSig, err := SignChecksumsGPG(context.Background(), cfg, checksums)
	if err != nil {
		return err
	}

	assets := slices.Concat(archives, []string{checksums})
	if gpgSig.SignaturePath != "" {
		assets = append(assets, gpgSig.SignaturePath)
	}

	if err := runner.publishRelease(cfg, assets); err != nil {
		return err
	}

	return PublishRegistry(context.Background(), nil, cfg, archives, checksums, gpgSig)
}

// buildPlatform compiles every configured release binary for one os/arch
// target with the stamped ldflags, writing each under
// dist/<name>_<os>_<arch>/<name>. When a consumer declared GO_MK_CGO_DEPS it
// first provisions that target's cgo dependencies once and threads the
// per-target pkg-config directory into every binary's build environment.
func (runner *Runner) buildPlatform(cfg releaseconfig.Config, platform string) error {
	osName, arch, ok := strings.Cut(platform, "/")
	if !ok {
		return fmt.Errorf("release: malformed platform %q (want os/arch)", platform)
	}

	pkgConfigDir, err := runner.provisionCgoDeps(osName, arch)
	if err != nil {
		return err
	}

	env := runner.buildPlatformEnv(osName, arch, pkgConfigDir, os.Getenv("PKG_CONFIG_PATH"))

	for _, binary := range cfg.ReleaseBinaries() {
		if !binary.BuildsFor(platform) {
			continue
		}

		if err := runner.buildReleaseBinary(
			cfg,
			binary,
			osName,
			arch,
			binary.BuildEnv(env),
		); err != nil {
			return err
		}
	}

	return nil
}

func (runner *Runner) buildReleaseBinary(
	cfg releaseconfig.Config,
	binary releaseconfig.Binary,
	osName string,
	arch string,
	env []string,
) error {
	outDir := filepath.Join(cfg.DistDir, fmt.Sprintf("%s_%s_%s", binary.Name, osName, arch))
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	outPath := filepath.Join(outDir, binary.Name)
	args := []string{
		"build",
		"-trimpath",
		"-ldflags",
		Ldflags(cfg),
		"-o",
		outPath,
		binary.MainPkg,
	}

	return runner.runProcess("go", args, env)
}

// Ldflags returns the linker flags for the compiled binaries.
//
// The version packages receive the release tag, commit and build time.
//
// A configuration without version packages produces these linker flags:
//
//	fmt.Println(release.Ldflags(releaseconfig.Config{})) // -s -w
func Ldflags(cfg releaseconfig.Config) string {
	parts := []string{"-s", "-w"}
	if cfg.VersionPkg != "" {
		parts = append(
			parts,
			"-X",
			cfg.VersionPkg+".Version="+cfg.Tag,
			"-X",
			cfg.VersionPkg+".Commit="+cfg.ShortSHA,
			"-X",
			cfg.VersionPkg+".Dirty=false",
			"-X",
			cfg.VersionPkg+".BuildTime="+cfg.BuildTime,
		)
	}

	if cfg.GKLogPkg != "" {
		parts = append(
			parts,
			"-X",
			cfg.GKLogPkg+".Version="+cfg.Tag,
			"-X",
			cfg.GKLogPkg+".Commit="+cfg.ShortSHA,
			"-X",
			cfg.GKLogPkg+".Dirty=false",
			"-X",
			cfg.GKLogPkg+".BuildTime="+cfg.BuildTime,
			"-X",
			cfg.GKLogPkg+".BinHash=",
		)
	}

	return strings.Join(parts, " ")
}

// hasDarwinPlatform reports whether any configured platform targets darwin, so
// a runner that built no darwin binary skips quill resolution entirely.
func hasDarwinPlatform(platforms []string) bool {
	for _, platform := range platforms {
		if osName, _, ok := strings.Cut(platform, "/"); ok && osName == "darwin" {
			return true
		}
	}

	return false
}

// SignDarwin signs and notarizes the configured Darwin binaries.
//
// Signing requires QUILL_SIGN_P12. RequireDarwinCodesign makes missing credentials an error.
//
// An exclusively Linux release skips signing even when the signing tools are unavailable.
//
//	config := releaseconfig.Config{Platforms: []string{"linux/amd64"}}
//	fmt.Println(runner.SignDarwin(config)) // <nil>
func (runner *Runner) SignDarwin(cfg releaseconfig.Config) error {
	if !hasDarwinPlatform(cfg.Platforms) {
		return nil
	}

	if strings.TrimSpace(os.Getenv("QUILL_SIGN_P12")) == "" {
		if cfg.RequireDarwinCodesign {
			return fmt.Errorf("release: darwin signing required but QUILL_SIGN_P12 is unset")
		}

		slog.Info("release skip signing", slog.String("reason", "QUILL_SIGN_P12 unset"))

		return nil
	}

	quill, err := runner.resolveQuill()
	if err != nil {
		return err
	}

	for _, platform := range cfg.Platforms {
		osName, arch, ok := strings.Cut(platform, "/")
		if !ok || osName != "darwin" {
			continue
		}

		for _, binary := range cfg.ReleaseBinaries() {
			if !binary.BuildsFor(platform) {
				continue
			}

			bin := filepath.Join(
				cfg.DistDir,
				fmt.Sprintf("%s_%s_%s", binary.Name, osName, arch),
				binary.Name,
			)
			if err := runner.signAndNotarizeDarwinBinary(quill, bin, cfg.Entitlements); err != nil {
				return err
			}
		}
	}

	return nil
}

// Archives writes an archive for each configured binary and platform in the
// configured archive format (tar.gz or zip).
//
// Each archive contains the executable and the project README when available.
//
// Use the paths to prepare checksums after creating the archives.
//
//	archives, err := Archives(config)
//	if err != nil {
//	    return "", err
//	}
//	return writeChecksums(config, archives)
func Archives(cfg releaseconfig.Config) ([]string, error) {
	readme := ""
	if _, err := os.Stat("README.md"); err == nil {
		readme = "README.md"
	}

	binaries := cfg.ReleaseBinaries()

	archives := make([]string, 0, len(cfg.Platforms)*len(binaries))
	for _, platform := range cfg.Platforms {
		osName, arch, ok := strings.Cut(platform, "/")
		if !ok {
			return nil, fmt.Errorf("release: malformed platform %q", platform)
		}

		for _, binary := range binaries {
			if !binary.BuildsFor(platform) {
				continue
			}

			buildDir := filepath.Join(
				cfg.DistDir,
				fmt.Sprintf("%s_%s_%s", binary.Name, osName, arch),
			)
			archivePath := filepath.Join(
				cfg.DistDir,
				cfg.ArchiveFileName(binary.Name, osName, arch),
			)
			members := []archiveMember{
				{
					source: filepath.Join(buildDir, binary.Name),
					name:   cfg.ArchiveMemberName(binary.Name),
					mode:   0o755,
				},
			}
			if readme != "" {
				members = append(
					members,
					archiveMember{source: readme, name: "README.md", mode: 0o644},
				)
			}

			if err := writeArchive(cfg.ArchiveFormat, archivePath, members); err != nil {
				return nil, err
			}

			archives = append(archives, archivePath)
		}
	}

	return archives, nil
}

// archiveMember sets a source file and target name inside an archive.
type archiveMember struct {
	source string
	name   string
	mode   fs.FileMode
}

func writeArchive(format releaseconfig.ArchiveFormat, path string, members []archiveMember) error {
	switch format {
	case releaseconfig.ArchiveFormatZip:
		return writeZip(path, members)
	case releaseconfig.ArchiveFormatTarGz, "":
		return writeTarGz(path, members)
	default:
		err := fmt.Errorf("%w %q", errUnsupportedArchiveFormat, format)
		slog.Error(
			"release unsupported archive format",
			slog.String("format", string(format)),
			slog.Any("err", err),
		)

		return err
	}
}

// writeTarGz writes the given members into a gzip-compressed tar at path.
func writeTarGz(path string, members []archiveMember) error {
	slog.Info("release archive", slog.String("path", path), slog.Int("members", len(members)))
	file, err := os.Create(path)
	if err != nil {
		slog.Error(
			"release create archive failed",
			slog.String("path", path),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: create archive %s: %w", path, err)
	}

	defer func() { _ = file.Close() }()
	gzipWriter := gzip.NewWriter(file)
	tarWriter := tar.NewWriter(gzipWriter)

	for _, member := range members {
		if err := writeTarMember(tarWriter, member); err != nil {
			return err
		}
	}

	if err := tarWriter.Close(); err != nil {
		slog.Error("release close tar failed", slog.String("path", path), slog.Any("error", err))

		return fmt.Errorf("release: close tar %s: %w", path, err)
	}

	if err := gzipWriter.Close(); err != nil {
		slog.Error("release close gzip failed", slog.String("path", path), slog.Any("error", err))

		return fmt.Errorf("release: close gzip %s: %w", path, err)
	}

	return nil
}

// writeTarMember copies one member file into the open tar writer.
func writeTarMember(tarWriter *tar.Writer, member archiveMember) error {
	content, err := os.ReadFile(member.source)
	if err != nil {
		slog.Error(
			"release read archive member failed",
			slog.String("source", member.source),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: read %s: %w", member.source, err)
	}

	header := &tar.Header{
		Name: member.name,
		Mode: int64(member.mode),
		Size: int64(len(content)),
	}
	if err := tarWriter.WriteHeader(header); err != nil {
		slog.Error(
			"release write tar header failed",
			slog.String("member", member.name),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: write tar header %s: %w", member.name, err)
	}

	if _, err := tarWriter.Write(content); err != nil {
		slog.Error(
			"release write tar member failed",
			slog.String("member", member.name),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: write tar member %s: %w", member.name, err)
	}

	return nil
}

// writeZip writes the given members into a zip archive at path.
func writeZip(path string, members []archiveMember) error {
	slog.Info("release archive", slog.String("path", path), slog.Int("members", len(members)))
	file, err := os.Create(path)
	if err != nil {
		slog.Error(
			"release create archive failed",
			slog.String("path", path),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: create archive %s: %w", path, err)
	}

	defer func() { _ = file.Close() }()
	zipWriter := zip.NewWriter(file)

	for _, member := range members {
		if err := writeZipMember(zipWriter, member); err != nil {
			return err
		}
	}

	if err := zipWriter.Close(); err != nil {
		slog.Error("release close zip failed", slog.String("path", path), slog.Any("error", err))

		return fmt.Errorf("release: close zip %s: %w", path, err)
	}

	return nil
}

// writeZipMember copies one member file into the open zip writer.
func writeZipMember(zipWriter *zip.Writer, member archiveMember) error {
	content, err := os.ReadFile(member.source)
	if err != nil {
		slog.Error(
			"release read archive member failed",
			slog.String("source", member.source),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: read %s: %w", member.source, err)
	}

	header := &zip.FileHeader{Name: member.name, Method: zip.Deflate}
	header.SetMode(member.mode)

	entryWriter, err := zipWriter.CreateHeader(header)
	if err != nil {
		slog.Error(
			"release create zip header failed",
			slog.String("member", member.name),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: create zip header %s: %w", member.name, err)
	}

	if _, err := entryWriter.Write(content); err != nil {
		slog.Error(
			"release write zip member failed",
			slog.String("member", member.name),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: write zip member %s: %w", member.name, err)
	}

	return nil
}

// writeChecksums writes a sha256 checksums file over the archives, formatted
// like sha256sum output, and returns its path.
func writeChecksums(cfg releaseconfig.Config, archives []string) (string, error) {
	checksumsPath := filepath.Join(cfg.DistDir, cfg.ChecksumsFileName())
	slog.Info(
		"release checksums",
		slog.String("path", checksumsPath),
		slog.Int("archives", len(archives)),
	)
	builder := strings.Builder{}

	for _, archive := range archives {
		sum, err := sha256File(archive)
		if err != nil {
			return "", err
		}

		fmt.Fprintf(&builder, "%s  %s\n", sum, filepath.Base(archive))
	}

	if err := os.WriteFile(checksumsPath, []byte(builder.String()), 0o644); err != nil {
		return "", err
	}

	return checksumsPath, nil
}

// sha256File returns the hex sha256 of the file at path.
func sha256File(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}

	defer func() { _ = file.Close() }()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}

	return hex.EncodeToString(digest.Sum(nil)), nil
}

// publishRelease creates the GitHub release with the given assets using gh.
// GitHub creates a missing tag at the target commit.
func (runner *Runner) publishRelease(cfg releaseconfig.Config, assets []string) error {
	args := []string{
		"release",
		"create",
		cfg.Tag,
		"--target",
		cfg.TargetSHA,
		"--title",
		cfg.Binary + " " + cfg.Tag,
		"--generate-notes",
	}
	if cfg.Prerelease {
		args = append(args, "--prerelease")
	}

	args = append(args, assets...)

	return runner.runProcess("gh", args, nil)
}
