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

const (
	libraryEnv                      = "LIBRARY"
	binaryEnv                       = "BINARY"
	cmdEnv                          = "CMD"
	releaseBinsEnv                  = "RELEASE_BINS"
	releasePlatformsEnv             = "RELEASE_PLATFORMS"
	distDirEnv                      = "DIST_DIR"
	vpkgEnv                         = "VPKG"
	gklogVpkgEnv                    = "GKLOG_VPKG"
	bundleIDEnv                     = "BUNDLE_ID"
	goBuildCustomLdflagsEnv         = "GO_BUILD_CUSTOM_LDFLAGS"
	releaseLdflagsEnv               = "RELEASE_LDFLAGS"
	releaseEntitlementsEnv          = "RELEASE_ENTITLEMENTS"
	requireDarwinCodesignEnv        = "REQUIRE_DARWIN_CODESIGN"
	releaseTagFormatEnv             = "RELEASE_TAG_FORMAT"
	releaseArchiveFormatEnv         = "RELEASE_ARCHIVE_FORMAT"
	releaseArchiveIncludeVersionEnv = "RELEASE_ARCHIVE_INCLUDE_VERSION"
	releaseBinaryIncludeVersionEnv  = "RELEASE_BINARY_INCLUDE_VERSION"
	releaseChecksumsFileEnv         = "RELEASE_CHECKSUMS_FILE"
	releaseRequireGPGSignEnv        = "RELEASE_REQUIRE_GPG_SIGN"
	releasePrereleaseEnv            = "RELEASE_PRERELEASE"
	releaseTagEnv                   = "RELEASE_TAG"
	releaseSemverInitialEnv         = "RELEASE_SEMVER_INITIAL"
	githubSHAEnv                    = "GITHUB_SHA"
	githubRefNameEnv                = "GITHUB_REF_NAME"
	githubRefEnv                    = "GITHUB_REF"
	githubRunNumberEnv              = "GITHUB_RUN_NUMBER"
	githubRepositoryEnv             = "GITHUB_REPOSITORY"
	releaseDownloadBaseURLEnv       = "RELEASE_DOWNLOAD_BASE_URL"
	releaseRegistryURLEnv           = "RELEASE_REGISTRY_URL"
	releaseRegistryOrgIDEnv         = "RELEASE_REGISTRY_ORG_ID"
	releaseRegistryPackageNameEnv   = "RELEASE_REGISTRY_PACKAGE_NAME"
	releaseRegistryPackageDescEnv   = "RELEASE_REGISTRY_PACKAGE_DESCRIPTION"
	releaseRegistryProtocolsEnv     = "RELEASE_REGISTRY_PROTOCOLS"
	releaseRegistryTokenEnv         = "RELEASE_REGISTRY_TOKEN"
	releaseRegistrySourceEnv        = "RELEASE_REGISTRY_SOURCE"
	releaseRegistrySourceURLEnv     = "RELEASE_REGISTRY_SOURCE_URL"
	releaseRegistryTrustSigEnv      = "RELEASE_REGISTRY_TRUST_SIGNATURE"

	defaultDistDir        = "dist"
	defaultMainPkg        = "."
	defaultRunNumber      = "0"
	defaultBundleIDPrefix = "io.goodkind."
	buildTimeLayout       = "2006-01-02T15:04:05Z"
	tagRefPrefix          = "refs/tags/"
	tagVersionPrefix      = "v"
)

// Config contains the inputs for building and publishing a release.
type Config struct {
	Library               bool
	Binary                string
	MainPkg               string
	Binaries              []Binary
	VersionPkg            string
	GKLogPkg              string
	BundleID              string
	ExtraLdflags          string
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
	return envTruthy(os.Getenv(libraryEnv))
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

	distDir := strings.TrimSpace(os.Getenv(distDirEnv))
	if distDir == "" {
		distDir = defaultDistDir
	}

	shortSHA, err := gitOutput("rev-parse", "--short", "HEAD")
	if err != nil {
		return Config{}, err
	}

	targetSHA := strings.TrimSpace(os.Getenv(githubSHAEnv))
	if targetSHA == "" {
		targetSHA, err = gitOutput("rev-parse", "HEAD")
		if err != nil {
			return Config{}, err
		}
	}

	tagFormat, err := parseTagFormat(os.Getenv(releaseTagFormatEnv), library)
	if err != nil {
		return Config{}, err
	}

	archiveFormat, err := parseArchiveFormat(os.Getenv(releaseArchiveFormatEnv))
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
		Library:    library,
		Binary:     binary,
		MainPkg:    mainPkg,
		Binaries:   binaries,
		VersionPkg: strings.TrimSpace(os.Getenv(vpkgEnv)),
		GKLogPkg:   strings.TrimSpace(os.Getenv(gklogVpkgEnv)),
		BundleID:   resolveBundleID(os.Getenv(bundleIDEnv), binary),
		ExtraLdflags: combineLdflags(
			os.Getenv(goBuildCustomLdflagsEnv),
			os.Getenv(releaseLdflagsEnv),
		),
		Entitlements:          strings.TrimSpace(os.Getenv(releaseEntitlementsEnv)),
		RequireDarwinCodesign: envTruthy(os.Getenv(requireDarwinCodesignEnv)),
		Platforms:             strings.Fields(platformsText),
		DistDir:               distDir,
		Tag:                   tag,
		TagFormat:             tagFormat,
		ArchiveFormat:         archiveFormat,
		ArchiveIncludeVersion: envTruthy(os.Getenv(releaseArchiveIncludeVersionEnv)),
		BinaryIncludeVersion:  envTruthy(os.Getenv(releaseBinaryIncludeVersionEnv)),
		ChecksumsFile:         strings.TrimSpace(os.Getenv(releaseChecksumsFileEnv)),
		RequireGPGSign:        envTruthy(os.Getenv(releaseRequireGPGSignEnv)),
		Registry:              registry,
		ShortSHA:              shortSHA,
		TargetSHA:             targetSHA,
		BuildTime:             now.Format(buildTimeLayout),
		Prerelease:            envTruthy(os.Getenv(releasePrereleaseEnv)),
	}, nil
}

// SigningIdentity returns the macOS CodeDirectory signing identifier for one
// release binary.
//
// The primary binary uses BundleID. Additional binaries replace the trailing
// primary-binary segment of BundleID with their own binary name so each
// executable uses a distinct signing identifier.
//
// For binary "go-mk-install" under BundleID "io.goodkind.go-mk", it returns:
//
//	"io.goodkind.go-mk-install"
func (cfg Config) SigningIdentity(binaryName string) string {
	name := strings.TrimSpace(binaryName)
	if name == "" {
		return ""
	}

	bundleID := strings.TrimSpace(cfg.BundleID)
	if bundleID == "" {
		return defaultBundleIDPrefix + name
	}

	primary := strings.TrimSpace(cfg.Binary)
	if primary == "" || name == primary {
		return bundleID
	}

	primarySuffix := "." + primary
	if prefix, ok := strings.CutSuffix(bundleID, primarySuffix); ok && prefix != "" {
		return prefix + "." + name
	}

	if dot := strings.LastIndex(bundleID, "."); dot >= 0 {
		return bundleID[:dot+1] + name
	}

	return defaultBundleIDPrefix + name
}

func resolveBundleID(raw string, binary string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" {
		return trimmed
	}

	binary = strings.TrimSpace(binary)
	if binary == "" {
		return ""
	}

	return defaultBundleIDPrefix + binary
}

func combineLdflags(inputs ...string) string {
	parts := make([]string, 0, len(inputs))
	for _, input := range inputs {
		if trimmed := strings.TrimSpace(input); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}

	return strings.Join(parts, " ")
}

func loadBinaryInputs(declaredPlatforms func() []string) (string, string, []Binary, string, error) {
	binary := strings.TrimSpace(os.Getenv(binaryEnv))
	if binary == "" {
		return "", "", nil, "", errMissingReleaseBinary
	}

	mainPkg := strings.TrimSpace(os.Getenv(cmdEnv))
	if mainPkg == "" {
		mainPkg = defaultMainPkg
	}

	binaries, err := parseReleaseBinaries(binary, mainPkg, os.Getenv(releaseBinsEnv))
	if err != nil {
		return "", "", nil, "", err
	}

	primaryBinary := binaries[0]
	platformsText := strings.TrimSpace(os.Getenv(releasePlatformsEnv))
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
	if forced := strings.TrimSpace(os.Getenv(releaseTagEnv)); forced != "" {
		return forced, nil
	}

	refName := strings.TrimSpace(os.Getenv(githubRefNameEnv))
	gitRef := strings.TrimSpace(os.Getenv(githubRefEnv))
	if strings.HasPrefix(gitRef, tagRefPrefix) && strings.HasPrefix(refName, tagVersionPrefix) {
		return refName, nil
	}

	if tagFormat == TagFormatSemver {
		return nextSemverTag(gitOutput, os.Getenv(releaseSemverInitialEnv))
	}

	runNumber := strings.TrimSpace(os.Getenv(githubRunNumberEnv))
	if runNumber == "" {
		runNumber = defaultRunNumber
	}

	hexRun := runNumber
	if parsed, convErr := strconv.ParseInt(runNumber, 10, 64); convErr == nil {
		hexRun = strconv.FormatInt(parsed, 16)
	}

	return fmt.Sprintf("%s-%s-%s", now.Format("200601021504"), hexRun, shortSHA), nil
}

func loadRegistryConfig(tag string) RegistryConfig {
	repo := strings.TrimSpace(os.Getenv(githubRepositoryEnv))

	downloadBaseURL := strings.TrimRight(
		strings.TrimSpace(os.Getenv(releaseDownloadBaseURLEnv)),
		"/",
	)
	if downloadBaseURL == "" && repo != "" && tag != "" {
		downloadBaseURL = fmt.Sprintf("https://github.com/%s/releases/download/%s", repo, tag)
	}

	source := strings.TrimSpace(os.Getenv(releaseRegistrySourceEnv))
	if source == "" {
		source = repo
	}

	sourceURL := strings.TrimSpace(os.Getenv(releaseRegistrySourceURLEnv))
	if sourceURL == "" && repo != "" {
		sourceURL = "https://github.com/" + repo
	}

	return RegistryConfig{
		URL: strings.TrimRight(
			strings.TrimSpace(os.Getenv(releaseRegistryURLEnv)),
			"/",
		),
		OrgID:              strings.TrimSpace(os.Getenv(releaseRegistryOrgIDEnv)),
		PackageName:        strings.TrimSpace(os.Getenv(releaseRegistryPackageNameEnv)),
		PackageDescription: strings.TrimSpace(os.Getenv(releaseRegistryPackageDescEnv)),
		Protocols:          strings.TrimSpace(os.Getenv(releaseRegistryProtocolsEnv)),
		Token:              strings.TrimSpace(os.Getenv(releaseRegistryTokenEnv)),
		DownloadBaseURL:    downloadBaseURL,
		Source:             source,
		SourceURL:          sourceURL,
		TrustSignature:     strings.TrimSpace(os.Getenv(releaseRegistryTrustSigEnv)),
	}
}
