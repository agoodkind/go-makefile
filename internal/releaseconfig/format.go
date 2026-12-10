package releaseconfig

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

// TagFormat selects how release tags are generated when RELEASE_TAG is unset.
type TagFormat string

const (
	// TagFormatTimestamp generates a UTC timestamp, run number and commit tag.
	TagFormatTimestamp TagFormat = "timestamp"
	// TagFormatSemver increments the patch version of the latest vX.Y.Z tag.
	TagFormatSemver TagFormat = "semver"
)

// ArchiveFormat selects the archive container written for release binaries.
type ArchiveFormat string

const (
	// ArchiveFormatTarGz writes gzip-compressed tar archives.
	ArchiveFormatTarGz ArchiveFormat = "tar.gz"
	// ArchiveFormatZip writes standard zip archives.
	ArchiveFormatZip ArchiveFormat = "zip"
)

const (
	defaultChecksumsFile = "checksums.txt"
	defaultSemverInitial = "v0.1.0"
)

var (
	errUnknownTagFormat     = errors.New("release: unknown RELEASE_TAG_FORMAT")
	errUnknownArchiveFormat = errors.New("release: unknown RELEASE_ARCHIVE_FORMAT")
)

// RegistryConfig defines optional JSON:API v1 artifact registry settings.
type RegistryConfig struct {
	URL                string
	OrgID              string
	PackageName        string
	PackageDescription string
	Protocols          string
	Token              string
	DownloadBaseURL    string
	Source             string
	SourceURL          string
	TrustSignature     string
}

// Enabled reports whether artifact registry publication is configured.
//
// For example:
//
//	if cfg.Registry.Enabled() {
//		// publish release metadata to the registry
//	}
func (registry RegistryConfig) Enabled() bool {
	return registry.URL != ""
}

func parseTagFormat(raw string) (TagFormat, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || trimmed == string(TagFormatTimestamp) {
		return TagFormatTimestamp, nil
	}

	if trimmed == string(TagFormatSemver) {
		return TagFormatSemver, nil
	}

	err := fmt.Errorf(
		"%w %q (want %s or %s)",
		errUnknownTagFormat,
		raw,
		TagFormatTimestamp,
		TagFormatSemver,
	)
	slog.Error("release unknown tag format", slog.String("value", raw), slog.Any("err", err))

	return "", err
}

func parseArchiveFormat(raw string) (ArchiveFormat, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || trimmed == string(ArchiveFormatTarGz) {
		return ArchiveFormatTarGz, nil
	}

	if trimmed == string(ArchiveFormatZip) {
		return ArchiveFormatZip, nil
	}

	err := fmt.Errorf(
		"%w %q (want %s or %s)",
		errUnknownArchiveFormat,
		raw,
		ArchiveFormatTarGz,
		ArchiveFormatZip,
	)
	slog.Error("release unknown archive format", slog.String("value", raw), slog.Any("err", err))

	return "", err
}

// Version returns the release tag without a leading "v" prefix.
//
// For example:
//
//	version := cfg.Version() // "v0.1.11" -> "0.1.11"
func (cfg Config) Version() string {
	return strings.TrimPrefix(cfg.Tag, "v")
}

// ArchiveExt returns the file extension for the configured archive format.
//
// For example:
//
//	ext := cfg.ArchiveExt() // ".tar.gz" or ".zip"
func (cfg Config) ArchiveExt() string {
	switch cfg.ArchiveFormat {
	case ArchiveFormatZip:
		return ".zip"
	case ArchiveFormatTarGz, "":
		return ".tar.gz"
	default:
		return ".tar.gz"
	}
}

// ArchiveBaseName returns the archive stem without its file extension.
//
// When ArchiveIncludeVersion is true, the version appears between the binary
// name and target operating system.
//
// For example:
//
//	base := cfg.ArchiveBaseName("widget", "linux", "amd64")
func (cfg Config) ArchiveBaseName(binaryName, osName, arch string) string {
	if cfg.ArchiveIncludeVersion && cfg.Version() != "" {
		return fmt.Sprintf("%s_%s_%s_%s", binaryName, cfg.Version(), osName, arch)
	}

	return fmt.Sprintf("%s_%s_%s", binaryName, osName, arch)
}

// ArchiveFileName returns the archive filename for one binary and platform.
//
// For example:
//
//	filename := cfg.ArchiveFileName("widget", "linux", "amd64")
func (cfg Config) ArchiveFileName(binaryName, osName, arch string) string {
	return cfg.ArchiveBaseName(binaryName, osName, arch) + cfg.ArchiveExt()
}

// ArchiveMemberName returns the executable filename stored inside an archive.
//
// When BinaryIncludeVersion is true, the name ends with "_v<version>".
//
// For example:
//
//	member := cfg.ArchiveMemberName("widget")
func (cfg Config) ArchiveMemberName(binaryName string) string {
	if cfg.BinaryIncludeVersion && cfg.Version() != "" {
		return fmt.Sprintf("%s_v%s", binaryName, cfg.Version())
	}

	return binaryName
}

// ChecksumsFileName returns the expanded checksums filename for this release.
//
// Placeholders {binary} and {version} expand from the primary binary and tag.
//
// For example:
//
//	name := cfg.ChecksumsFileName() // "checksums.txt" or "widget_0.1.11_SHA256SUMS"
func (cfg Config) ChecksumsFileName() string {
	pattern := strings.TrimSpace(cfg.ChecksumsFile)
	if pattern == "" {
		return defaultChecksumsFile
	}

	replacer := strings.NewReplacer("{binary}", cfg.Binary, "{version}", cfg.Version())

	return replacer.Replace(pattern)
}
