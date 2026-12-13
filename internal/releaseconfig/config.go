// Package releaseconfig reads the build and publication settings for a release.
package releaseconfig

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"goodkind.io/go-makefile/internal/clock"
)

// Config contains the inputs for building and publishing a release.
type Config struct {
	Library               bool
	Binary                string
	MainPkg               string
	Binaries              []Binary
	VersionPkg            string
	GKLogPkg              string
	Entitlements          string
	RequireDarwinCodesign bool
	Platforms             []string
	DistDir               string
	Tag                   string
	TagFormat             TagFormat
	ArchiveFormat         ArchiveFormat
	ArchiveIncludeVersion bool
	BinaryIncludeVersion  bool
	ChecksumsFile         string
	RequireGPGSign        bool
	Registry              RegistryConfig
	ShortSHA              string
	TargetSHA             string
	BuildTime             string
	Prerelease            bool
}

var errMissingReleaseBinary = errors.New("release: BINARY is not set")

// IsLibraryMode reports whether LIBRARY enables tag-only library mode.
//
// Truthy values such as "1" or "true" select library mode without binaries.
//
// With LIBRARY unset:
//
//	fmt.Println(releaseconfig.IsLibraryMode()) // false
func IsLibraryMode() bool {
	return envTruthy(os.Getenv("LIBRARY"))
}

// Load reads release settings and resolves the Git revision.
//
// It uses the declared platforms when the build omits RELEASE_PLATFORMS.
// The Git command supplies the short commit ID for generated release tags.
//
// Pass the resolved configuration to the release runner.
//
//	config, err := releaseconfig.Load(gitOutput, declaredPlatforms)
//	if err != nil {
//	    return err
//	}
//	return runner.Run("compile", config)
func Load(
	gitOutput func(...string) (string, error),
	declaredPlatforms func() []string,
) (Config, error) {
	library := IsLibraryMode()

	var (
		binary        string
		mainPkg       string
		binaries      []Binary
		platformsText string
	)

	if !library {
		var err error
		binary, mainPkg, binaries, platformsText, err = loadBinaryInputs(declaredPlatforms)
		if err != nil {
			return Config{}, err
		}
	}

	distDir := strings.TrimSpace(os.Getenv("DIST_DIR"))
	if distDir == "" {
		distDir = "dist"
	}

	shortSHA, err := gitOutput("rev-parse", "--short", "HEAD")
	if err != nil {
		return Config{}, err
	}

	targetSHA := strings.TrimSpace(os.Getenv("GITHUB_SHA"))
	if targetSHA == "" {
		targetSHA, err = gitOutput("rev-parse", "HEAD")
		if err != nil {
			return Config{}, err
		}
	}

	tagFormat, err := parseTagFormat(os.Getenv("RELEASE_TAG_FORMAT"), library)
	if err != nil {
		return Config{}, err
	}

	archiveFormat, err := parseArchiveFormat(os.Getenv("RELEASE_ARCHIVE_FORMAT"))
	if err != nil {
		return Config{}, err
	}

	now := clock.Now().UTC()
	tag, err := resolveReleaseTag(gitOutput, tagFormat, now, shortSHA)
	if err != nil {
		return Config{}, err
	}

	registry := loadRegistryConfig(tag)

	return Config{
		Library:               library,
		Binary:                binary,
		MainPkg:               mainPkg,
		Binaries:              binaries,
		VersionPkg:            strings.TrimSpace(os.Getenv("VPKG")),
		GKLogPkg:              strings.TrimSpace(os.Getenv("GKLOG_VPKG")),
		Entitlements:          strings.TrimSpace(os.Getenv("RELEASE_ENTITLEMENTS")),
		RequireDarwinCodesign: envTruthy(os.Getenv("REQUIRE_DARWIN_CODESIGN")),
		Platforms:             strings.Fields(platformsText),
		DistDir:               distDir,
		Tag:                   tag,
		TagFormat:             tagFormat,
		ArchiveFormat:         archiveFormat,
		ArchiveIncludeVersion: envTruthy(os.Getenv("RELEASE_ARCHIVE_INCLUDE_VERSION")),
		BinaryIncludeVersion:  envTruthy(os.Getenv("RELEASE_BINARY_INCLUDE_VERSION")),
		ChecksumsFile:         strings.TrimSpace(os.Getenv("RELEASE_CHECKSUMS_FILE")),
		RequireGPGSign:        envTruthy(os.Getenv("RELEASE_REQUIRE_GPG_SIGN")),
		Registry:              registry,
		ShortSHA:              shortSHA,
		TargetSHA:             targetSHA,
		BuildTime:             now.Format("2006-01-02T15:04:05Z"),
		Prerelease:            envTruthy(os.Getenv("RELEASE_PRERELEASE")),
	}, nil
}

func loadBinaryInputs(declaredPlatforms func() []string) (string, string, []Binary, string, error) {
	binary := strings.TrimSpace(os.Getenv("BINARY"))
	if binary == "" {
		return "", "", nil, "", errMissingReleaseBinary
	}

	mainPkg := strings.TrimSpace(os.Getenv("CMD"))
	if mainPkg == "" {
		mainPkg = "."
	}

	binaries, err := parseReleaseBinaries(binary, mainPkg, os.Getenv("RELEASE_BINS"))
	if err != nil {
		return "", "", nil, "", err
	}

	primaryBinary := binaries[0]
	platformsText := strings.TrimSpace(os.Getenv("RELEASE_PLATFORMS"))
	// A release job sets `RELEASE_PLATFORMS` to its one platform.
	if platformsText == "" {
		platformsText = strings.Join(declaredPlatforms(), " ")
	}

	return primaryBinary.Name, primaryBinary.MainPkg, binaries, platformsText, nil
}

func resolveReleaseTag(
	gitOutput func(...string) (string, error),
	tagFormat TagFormat,
	now time.Time,
	shortSHA string,
) (string, error) {
	// The tag job sets RELEASE_TAG for subsequent jobs in the build matrix.
	if forced := strings.TrimSpace(os.Getenv("RELEASE_TAG")); forced != "" {
		return forced, nil
	}

	refName := strings.TrimSpace(os.Getenv("GITHUB_REF_NAME"))
	gitRef := strings.TrimSpace(os.Getenv("GITHUB_REF"))
	if strings.HasPrefix(gitRef, "refs/tags/") && strings.HasPrefix(refName, "v") {
		return refName, nil
	}

	if tagFormat == TagFormatSemver {
		return nextSemverTag(gitOutput, os.Getenv("RELEASE_SEMVER_INITIAL"))
	}

	runNumber := strings.TrimSpace(os.Getenv("GITHUB_RUN_NUMBER"))
	if runNumber == "" {
		runNumber = "0"
	}

	hexRun := runNumber
	if parsed, convErr := strconv.ParseInt(runNumber, 10, 64); convErr == nil {
		hexRun = strconv.FormatInt(parsed, 16)
	}

	return fmt.Sprintf("%s-%s-%s", now.Format("200601021504"), hexRun, shortSHA), nil
}

func loadRegistryConfig(tag string) RegistryConfig {
	repo := strings.TrimSpace(os.Getenv("GITHUB_REPOSITORY"))

	downloadBaseURL := strings.TrimRight(
		strings.TrimSpace(os.Getenv("RELEASE_DOWNLOAD_BASE_URL")),
		"/",
	)
	if downloadBaseURL == "" && repo != "" && tag != "" {
		downloadBaseURL = fmt.Sprintf("https://github.com/%s/releases/download/%s", repo, tag)
	}

	source := strings.TrimSpace(os.Getenv("RELEASE_REGISTRY_SOURCE"))
	if source == "" {
		source = repo
	}

	sourceURL := strings.TrimSpace(os.Getenv("RELEASE_REGISTRY_SOURCE_URL"))
	if sourceURL == "" && repo != "" {
		sourceURL = "https://github.com/" + repo
	}

	return RegistryConfig{
		URL: strings.TrimRight(
			strings.TrimSpace(os.Getenv("RELEASE_REGISTRY_URL")),
			"/",
		),
		OrgID:              strings.TrimSpace(os.Getenv("RELEASE_REGISTRY_ORG_ID")),
		PackageName:        strings.TrimSpace(os.Getenv("RELEASE_REGISTRY_PACKAGE_NAME")),
		PackageDescription: strings.TrimSpace(os.Getenv("RELEASE_REGISTRY_PACKAGE_DESCRIPTION")),
		Protocols:          strings.TrimSpace(os.Getenv("RELEASE_REGISTRY_PROTOCOLS")),
		Token:              strings.TrimSpace(os.Getenv("RELEASE_REGISTRY_TOKEN")),
		DownloadBaseURL:    downloadBaseURL,
		Source:             source,
		SourceURL:          sourceURL,
		TrustSignature:     strings.TrimSpace(os.Getenv("RELEASE_REGISTRY_TRUST_SIGNATURE")),
	}
}
