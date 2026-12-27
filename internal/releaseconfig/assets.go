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
// This configuration uses the module root as the main package.
//
//	cfg := Config{Binary: "widget"}
//	fmt.Println(cfg.ReleaseBinaries()[0].MainPkg) // .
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

	return []Binary{
		{Name: cfg.Binary, MainPkg: mainPackage, CGO: false, Platforms: "", MakeTarget: ""},
	}
}

// AssetNames lists the archives a release publishes.
//
// Each line identifies one binary and one supported platform.
//
// This release lists one Linux archive.
//
//	cfg := Config{Binary: "widget", Platforms: []string{"linux/arm64"}}
//	fmt.Print(cfg.AssetNames()) // widget_linux_arm64.tar.gz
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
