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

func parseTagFormat(raw string, library bool) (TagFormat, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		if library {
			return TagFormatSemver, nil
		}

		return TagFormatTimestamp, nil
	}

	if trimmed == string(TagFormatTimestamp) {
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
// The original tag in Config keeps its prefix.
//
//	cfg := Config{Tag: "v0.1.11"}
//	fmt.Println(cfg.Version()) // 0.1.11
func (cfg Config) Version() string {
	return strings.TrimPrefix(cfg.Tag, "v")
}

// ArchiveExt returns the file extension for the configured archive format.
//
// An empty archive format selects the extension for a compressed tar archive.
//
//	cfg := Config{}
//	fmt.Println(cfg.ArchiveExt()) // .tar.gz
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
// Include the version in the name of the Linux archive.
//
//	cfg := Config{Tag: "v0.1.11", ArchiveIncludeVersion: true}
//	fmt.Println(cfg.ArchiveBaseName("widget", "linux", "amd64")) // widget_0.1.11_linux_amd64
func (cfg Config) ArchiveBaseName(binaryName, osName, arch string) string {
	if cfg.ArchiveIncludeVersion && cfg.Version() != "" {
		return fmt.Sprintf("%s_%s_%s_%s", binaryName, cfg.Version(), osName, arch)
	}

	return fmt.Sprintf("%s_%s_%s", binaryName, osName, arch)
}

// ArchiveFileName returns the archive filename for one binary and platform.
//
// A zip release uses the extension selected by ArchiveExt.
//
//	cfg := Config{ArchiveFormat: ArchiveFormatZip}
//	fmt.Println(cfg.ArchiveFileName("widget", "linux", "amd64")) // widget_linux_amd64.zip
func (cfg Config) ArchiveFileName(binaryName, osName, arch string) string {
	return cfg.ArchiveBaseName(binaryName, osName, arch) + cfg.ArchiveExt()
}

// ArchiveMemberName returns the executable filename stored inside an archive.
//
// When BinaryIncludeVersion is true, the name ends with "_v<version>".
//
// Include the version in the executable filename.
//
//	cfg := Config{Tag: "v0.1.11", BinaryIncludeVersion: true}
//	fmt.Println(cfg.ArchiveMemberName("widget")) // widget_v0.1.11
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
// Include the binary and version in an explicitly configured filename.
//
//	cfg := Config{Binary: "widget", Tag: "v0.1.11", ChecksumsFile: "{binary}_{version}_SHA256SUMS"}
//	fmt.Println(cfg.ChecksumsFileName()) // widget_0.1.11_SHA256SUMS
func (cfg Config) ChecksumsFileName() string {
	pattern := strings.TrimSpace(cfg.ChecksumsFile)
	if pattern == "" {
		return defaultChecksumsFile
	}

	replacer := strings.NewReplacer("{binary}", cfg.Binary, "{version}", cfg.Version())

	return replacer.Replace(pattern)
}
