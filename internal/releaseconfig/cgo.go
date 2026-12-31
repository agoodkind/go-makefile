package releaseconfig

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
)

const cgoEnabledEnv = "CGO_ENABLED"

const (
	unsupportedCgoPlatform = "darwin/amd64"
	cgoUnsupportedWarning  = "go-mk: " + unsupportedCgoPlatform +
		" is unsupported; publishing without the cgo its build graph requires, " +
		"so these binaries may not work there: "
)

var (
	errMalformedCGOPlatform = errors.New("cgo-stub: malformed platform")
	errReleaseCGORequired   = errors.New("CGO_ENABLED=0 but the build graph requires cgo")
)

// CGOEnabledValue returns the release build's CGO_ENABLED setting.
//
// Release builds default to "0" when the environment omits CGO_ENABLED.
//
// With CGO_ENABLED unset:
//
//	fmt.Println("CGO_ENABLED=" + CGOEnabledValue()) // CGO_ENABLED=0
func CGOEnabledValue() string {
	if value := strings.TrimSpace(os.Getenv(cgoEnabledEnv)); value != "" {
		return value
	}

	return "0"
}

// CGOEnabled reports whether a release build enables CGO for the binary.
//
// A binary can require CGO independently of the build environment.
//
// This binary enables CGO regardless of the release environment.
//
//	binary := Binary{CGO: true}
//	fmt.Println(binary.CGOEnabled()) // true
func (binary Binary) CGOEnabled() bool {
	return binary.CGO || CGOEnabledValue() != "0"
}

// CheckCGO checks the dependencies of each binary built with CGO disabled.
//
// Intel Mac dependencies that require CGO produce a warning. Dependencies that
// require CGO on other platforms cause the check to fail.
//
// Stop the build when a required dependency cannot work without CGO.
//
//	if err := cfg.CheckCGO(requiringPackages, writeWarning); err != nil {
//	    return err
//	}
func (cfg Config) CheckCGO(
	requiringPackages func(mainPkg, goos, goarch string) ([]string, error),
	writeWarning func(string),
) error {
	findings := make([]string, 0)
	tolerated := make([]string, 0)

	for _, platform := range cfg.Platforms {
		goos, goarch, ok := strings.Cut(platform, "/")
		if !ok {
			slog.Error(
				"check release CGO platform",
				slog.String("platform", platform),
				slog.Any("err", errMalformedCGOPlatform),
			)

			return fmt.Errorf("%w %q (want os/arch)", errMalformedCGOPlatform, platform)
		}

		for _, binary := range cfg.ReleaseBinaries() {
			if !binary.BuildsFor(platform) {
				continue
			}

			if binary.CGOEnabled() {
				continue
			}

			packages, err := requiringPackages(binary.MainPkg, goos, goarch)
			if err != nil {
				return err
			}

			if len(packages) == 0 {
				continue
			}

			finding := fmt.Sprintf(
				"%s (%s): %s",
				binary.Name,
				platform,
				strings.Join(packages, ", "),
			)
			if platform == unsupportedCgoPlatform {
				tolerated = append(tolerated, finding)

				continue
			}

			findings = append(findings, finding)
		}
	}

	if len(tolerated) > 0 {
		// INFO keeps this record in the .make/logs JSONL files without adding a
		// second stderr line next to the one warning below.
		slog.Info(
			"cgo-stub tolerated findings on an unsupported platform",
			slog.String("platform", unsupportedCgoPlatform),
			slog.Int("findings", len(tolerated)),
		)
		writeWarning(cgoUnsupportedWarning + strings.Join(tolerated, "; ") + "\n")
	}

	if len(findings) == 0 {
		return nil
	}

	slog.Error("check release CGO dependencies", slog.Any("err", errReleaseCGORequired))

	return fmt.Errorf(
		"%w: %s. "+
			"Building these with cgo disabled ships a stubbed or non-functional binary. "+
			"Enable cgo for the binary (a RELEASE_BINS cgo=1 option), for the platform (CGO_ENABLED=1), "+
			"or for the whole release (pass cgo: true to the release workflow), "+
			"or list a package in GO_MK_CGO_OPTIONAL when its pure-Go fallback is intended",
		errReleaseCGORequired,
		strings.Join(findings, "; "),
	)
}
