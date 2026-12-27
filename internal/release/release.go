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

	"goodkind.io/go-makefile/internal/cioutput"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

// releaseStage is the named enum of release stages the matrix workflow drives
// through RELEASE_STAGE. The empty value runs the single-runner all-in-one
// pipeline; every other unrecognized value is rejected in Runner.Run.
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

	releaseStageEnv   = "RELEASE_STAGE"
	quillSignP12Env   = "QUILL_SIGN_P12"
	githubOutputEnv   = "GITHUB_OUTPUT"
	pkgConfigPathEnv  = "PKG_CONFIG_PATH"
	darwinOSName      = "darwin"
	readmeFilename    = "README.md"
	checksumsFileMode = 0o644
)

var (
	errUnsupportedArchiveFormat = errors.New("release: unsupported archive format")
	errUnknownStage             = errors.New("release: unknown RELEASE_STAGE")
	errMalformedPlatform        = errors.New("release: malformed platform")
	errMissingMakeOutput        = errors.New(
		"release: the Make target did not write GO_MK_RELEASE_OUTPUT",
	)
	errDarwinCredentialsRequired = errors.New(
		"release: darwin signing required but QUILL_SIGN_P12 is unset",
	)
)

// Runner executes release stages with the command's build and signing tools.
type Runner struct {
	checkReleaseCgoStub         func(releaseconfig.Config) error
	provisionCgoDeps            func(string, string) (string, error)
	buildPlatformEnv            func(string, string, string, string) []string
	resolveQuill                func() (string, error)
	signAndNotarizeDarwinBinary func(string, string, string, string) error
	runProcess                  func(string, []string, []string) error
	writeStdout                 func(string)
}

// New connects the release stages to the platform tools.
//
// The caller supplies build settings, signing, and process execution.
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
	signAndNotarizeDarwinBinary func(string, string, string, string) error,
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

	return runner.Run(strings.TrimSpace(os.Getenv(releaseStageEnv)), config)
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
		slog.Error(
			"select release stage",
			slog.String("stage", stage),
			slog.Any("err", errUnknownStage),
		)

		return fmt.Errorf("%w %q", errUnknownStage, stage)
	}
}

// SignDarwin signs and notarizes the configured Darwin binaries.
//
// QUILL_SIGN_P12 supplies the signing credentials. A required signature
// makes missing credentials an error.
//
// For example:
//
//	config := releaseconfig.Config{Platforms: []string{"linux/amd64"}}
//	fmt.Println(runner.SignDarwin(config)) // <nil>
func (runner *Runner) SignDarwin(cfg releaseconfig.Config) error {
	if !hasDarwinPlatform(cfg.Platforms) {
		return nil
	}

	if strings.TrimSpace(os.Getenv(quillSignP12Env)) == "" {
		if cfg.RequireDarwinCodesign {
			return errDarwinCredentialsRequired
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
		if !ok || osName != darwinOSName {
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
			identity := cfg.SigningIdentity(binary.Name)
			if err := runner.signAndNotarizeDarwinBinary(
				quill,
				bin,
				identity,
				cfg.Entitlements,
			); err != nil {
				return err
			}
		}
	}

	return nil
}

// emitReleaseTag prints the tag that the build and publish jobs share.
// GitHub Actions also receives the tag and archive metadata as step outputs.
func (runner *Runner) emitReleaseTag(cfg releaseconfig.Config) error {
	runner.writeStdout(cfg.Tag + "\n")
	outputPath := strings.TrimSpace(os.Getenv(githubOutputEnv))
	if outputPath == "" {
		return nil
	}

	slog.Info("release emit tag", slog.String("tag", cfg.Tag))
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
	if err := cioutput.Write(outputPath, output); err != nil {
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
	if cfg.Library {
		slog.Info("release skip compile", slog.String("reason", "library mode"))

		return nil
	}

	if err := createReleaseDirectory(cfg.DistDir); err != nil {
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
	if cfg.Library {
		slog.Info("release skip package", slog.String("reason", "library mode"))

		return nil
	}

	if err := createReleaseDirectory(cfg.DistDir); err != nil {
		return err
	}

	if err := runner.SignDarwin(cfg); err != nil {
		return err
	}

	_, err := Archives(cfg)

	return err
}

func createReleaseDirectory(path string) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		slog.Error("create release directory", slog.String("path", path), slog.Any("err", err))

		return fmt.Errorf("create release directory: %w", err)
	}

	return nil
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

// publishStage writes archive checksums and publishes the GitHub release.
// It runs once after the build matrix completes.
func (runner *Runner) publishStage(cfg releaseconfig.Config) error {
	if cfg.Library {
		if err := runner.publishRelease(cfg, nil); err != nil {
			return err
		}

		return runner.emitReleaseTag(cfg)
	}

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
	if cfg.Library {
		if err := runner.publishRelease(cfg, nil); err != nil {
			return err
		}

		return runner.emitReleaseTag(cfg)
	}

	if err := createReleaseDirectory(cfg.DistDir); err != nil {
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
		slog.Error(
			"select release build platform",
			slog.String("platform", platform),
			slog.Any("err", errMalformedPlatform),
		)

		return fmt.Errorf("%w %q (want os/arch)", errMalformedPlatform, platform)
	}

	pkgConfigDir, err := runner.provisionCgoDeps(osName, arch)
	if err != nil {
		return err
	}

	env := runner.buildPlatformEnv(osName, arch, pkgConfigDir, os.Getenv(pkgConfigPathEnv))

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
	if err := createReleaseDirectory(outDir); err != nil {
		return err
	}

	outPath := filepath.Join(outDir, binary.Name)
	if binary.MakeTarget != "" {
		return runner.makeReleaseBinary(cfg, binary, osName, arch, outPath, env)
	}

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

// makeReleaseBinary runs the Make target of a binary. The target receives the
// platform as GO_MK_TARGET_GOOS and GO_MK_TARGET_GOARCH. It does not receive GOOS
// and GOARCH, because Make can first build tools for this computer.
func (runner *Runner) makeReleaseBinary(
	cfg releaseconfig.Config,
	binary releaseconfig.Binary,
	osName string,
	arch string,
	outPath string,
	env []string,
) error {
	output, err := filepath.Abs(outPath)
	if err != nil {
		slog.Error("resolve release output", slog.String("path", outPath), slog.Any("err", err))

		return fmt.Errorf("resolve release output: %w", err)
	}

	makeEnv := []string{
		"GO_MK_TARGET_GOOS=" + osName,
		"GO_MK_TARGET_GOARCH=" + arch,
		"GO_MK_RELEASE_OUTPUT=" + output,
		"GO_MK_RELEASE_VERSION=" + cfg.Tag,
	}

	for _, entry := range env {
		if strings.HasPrefix(entry, "CC=") || strings.HasPrefix(entry, "CXX=") {
			makeEnv = append(makeEnv, entry)
		}
	}

	if err := runner.runProcess("make", []string{binary.MakeTarget}, makeEnv); err != nil {
		return err
	}

	info, err := os.Stat(output)
	if err != nil || !info.Mode().IsRegular() {
		slog.Error(
			"find release output",
			slog.String("target", binary.MakeTarget),
			slog.Any("err", errMissingMakeOutput),
		)

		return fmt.Errorf("%w: make %s, %s", errMissingMakeOutput, binary.MakeTarget, output)
	}

	return nil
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
	if extra := strings.TrimSpace(cfg.ExtraLdflags); extra != "" {
		parts = append(parts, extra)
	}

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
		if osName, _, ok := strings.Cut(platform, "/"); ok && osName == darwinOSName {
			return true
		}
	}

	return false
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
	if _, err := os.Stat(readmeFilename); err == nil {
		readme = readmeFilename
	}

	binaries := cfg.ReleaseBinaries()

	archives := make([]string, 0, len(cfg.Platforms)*len(binaries))
	for _, platform := range cfg.Platforms {
		osName, arch, ok := strings.Cut(platform, "/")
		if !ok {
			slog.Error(
				"select release archive platform",
				slog.String("platform", platform),
				slog.Any("err", errMalformedPlatform),
			)

			return nil, fmt.Errorf("%w %q", errMalformedPlatform, platform)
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
					archiveMember{source: readme, name: readmeFilename, mode: 0o644},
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
	checksumsName := cfg.ChecksumsFileName()
	checksumsPath := filepath.Join(cfg.DistDir, checksumsName)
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

	root, err := os.OpenRoot(cfg.DistDir)
	if err != nil {
		slog.Error("open release directory", slog.String("path", cfg.DistDir), slog.Any("err", err))

		return "", fmt.Errorf("open release directory: %w", err)
	}

	defer func() { _ = root.Close() }()

	if err := root.WriteFile(checksumsName, []byte(builder.String()), 0o600); err != nil {
		slog.Error(
			"write release checksums",
			slog.String("path", checksumsPath),
			slog.Any("err", err),
		)

		return "", fmt.Errorf("write release checksums: %w", err)
	}

	// The checksums file is a public release asset. Set mode 0644 after
	// writing so non-root readers such as the GitHub Actions runner can open it.
	if err := root.Chmod(checksumsName, checksumsFileMode); err != nil {
		slog.Error(
			"set release checksums permissions",
			slog.String("path", checksumsPath),
			slog.Any("err", err),
		)

		return "", fmt.Errorf("set release checksums permissions: %w", err)
	}

	return checksumsPath, nil
}

// sha256File returns the hex sha256 of the file at path.
func sha256File(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		slog.Error("open release archive", slog.String("path", path), slog.Any("err", err))

		return "", fmt.Errorf("open release archive: %w", err)
	}

	defer func() { _ = file.Close() }()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		slog.Error("hash release archive", slog.String("path", path), slog.Any("err", err))

		return "", fmt.Errorf("hash release archive: %w", err)
	}

	return hex.EncodeToString(digest.Sum(nil)), nil
}

// publishRelease creates the GitHub release and uploads its assets through the
// GitHub REST API. GitHub creates a missing tag at the target commit.
func (runner *Runner) publishRelease(cfg releaseconfig.Config, assets []string) error {
	return publishGitHubRelease(context.Background(), cfg, assets)
}

func releaseTitle(cfg releaseconfig.Config) string {
	if cfg.Binary == "" {
		return cfg.Tag
	}

	return cfg.Binary + " " + cfg.Tag
}
