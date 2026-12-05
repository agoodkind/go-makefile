// Package releaseconfig reads the build and publication settings for a release.
package releaseconfig

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"goodkind.io/go-makefile/internal/clock"
)

// Config contains the inputs for building and publishing a release.
type Config struct {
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
	ShortSHA              string
	TargetSHA             string
	BuildTime             string
	Prerelease            bool
}

// Load reads the release settings from the environment and resolves the Git revision.
//
// It uses the declared platforms when the build omits RELEASE_PLATFORMS.
// The Git command supplies the short commit ID for generated release tags.
//
// For example:
//
//	config, err := releaseconfig.Load(gitOutput, declaredPlatforms)
func Load(
	gitOutput func(...string) (string, error),
	declaredPlatforms func() []string,
) (Config, error) {
	binary := strings.TrimSpace(os.Getenv("BINARY"))
	if binary == "" {
		return Config{}, fmt.Errorf("release: BINARY is not set")
	}

	mainPkg := strings.TrimSpace(os.Getenv("CMD"))
	if mainPkg == "" {
		mainPkg = "."
	}

	binaries, err := parseReleaseBinaries(binary, mainPkg, os.Getenv("RELEASE_BINS"))
	if err != nil {
		return Config{}, err
	}

	primaryBinary := binaries[0]
	platformsText := strings.TrimSpace(os.Getenv("RELEASE_PLATFORMS"))
	// A release job sets `RELEASE_PLATFORMS` to its one platform.
	if platformsText == "" {
		platformsText = strings.Join(declaredPlatforms(), " ")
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

	now := clock.Now().UTC()
	runNumber := strings.TrimSpace(os.Getenv("GITHUB_RUN_NUMBER"))
	if runNumber == "" {
		runNumber = "0"
	}

	hexRun := runNumber
	if parsed, convErr := strconv.ParseInt(runNumber, 10, 64); convErr == nil {
		hexRun = strconv.FormatInt(parsed, 16)
	}

	refName := strings.TrimSpace(os.Getenv("GITHUB_REF_NAME"))
	gitRef := strings.TrimSpace(os.Getenv("GITHUB_REF"))
	tag := fmt.Sprintf("%s-%s-%s", now.Format("200601021504"), hexRun, shortSHA)
	if strings.HasPrefix(gitRef, "refs/tags/") && strings.HasPrefix(refName, "v") {
		tag = refName
	}

	// The tag job sets RELEASE_TAG for subsequent jobs in the build matrix.
	if forced := strings.TrimSpace(os.Getenv("RELEASE_TAG")); forced != "" {
		tag = forced
	}

	return Config{
		Binary:                primaryBinary.Name,
		MainPkg:               primaryBinary.MainPkg,
		Binaries:              binaries,
		VersionPkg:            strings.TrimSpace(os.Getenv("VPKG")),
		GKLogPkg:              strings.TrimSpace(os.Getenv("GKLOG_VPKG")),
		Entitlements:          strings.TrimSpace(os.Getenv("RELEASE_ENTITLEMENTS")),
		RequireDarwinCodesign: envTruthy(os.Getenv("REQUIRE_DARWIN_CODESIGN")),
		Platforms:             strings.Fields(platformsText),
		DistDir:               distDir,
		Tag:                   tag,
		ShortSHA:              shortSHA,
		TargetSHA:             targetSHA,
		BuildTime:             now.Format("2006-01-02T15:04:05Z"),
		Prerelease:            envTruthy(os.Getenv("RELEASE_PRERELEASE")),
	}, nil
}
