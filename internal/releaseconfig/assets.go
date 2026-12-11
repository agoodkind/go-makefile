package releaseconfig

import (
	"fmt"
	"strings"
)

// ReleaseBinaries lists the configured binaries.
//
// A configuration with only a primary binary uses its main package,
// which defaults to the current directory.
//
// For example, a Config with Binary "widget" and an empty MainPkg returns one
// Binary with Name "widget" and MainPkg ".".
func (cfg Config) ReleaseBinaries() []Binary {
	if len(cfg.Binaries) > 0 {
		return cfg.Binaries
	}

	if cfg.Binary == "" {
		return nil
	}

	mainPackage := cfg.MainPkg
	if mainPackage == "" {
		mainPackage = "."
	}

	return []Binary{{Name: cfg.Binary, MainPkg: mainPackage, CGO: false, Platforms: ""}}
}

// AssetNames lists the archives a release publishes.
//
// Each line identifies one binary and one supported platform.
//
// For example, Binary "widget" targeting "linux/arm64" with default tar.gz
// packaging returns "widget_linux_arm64.tar.gz\n".
func (cfg Config) AssetNames() string {
	var lines strings.Builder

	for _, binary := range cfg.ReleaseBinaries() {
		for _, platform := range cfg.Platforms {
			if !binary.BuildsFor(platform) {
				continue
			}

			osName, arch, ok := strings.Cut(platform, "/")
			if !ok {
				continue
			}

			fmt.Fprintf(&lines, "%s\n", cfg.ArchiveFileName(binary.Name, osName, arch))
		}
	}

	return lines.String()
}
