package release_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

func TestArchivePlatformsSkipsBinariesFilteredOffAPlatform(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	distDir := "dist"
	binaries := []releaseconfig.Binary{
		{Name: "mwan", MainPkg: "./cmd/mwan"},
		{Name: "mwan-wanconfig", MainPkg: "./cmd/mwan", CGO: true, Platforms: "linux/amd64"},
	}
	platforms := []string{"linux/amd64", "freebsd/amd64"}

	for _, binary := range binaries {
		for _, platform := range platforms {
			if !binary.BuildsFor(platform) {
				continue
			}

			osName, arch, _ := strings.Cut(platform, "/")

			outDir := filepath.Join(distDir, binary.Name+"_"+osName+"_"+arch)
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", outDir, err)
			}

			outPath := filepath.Join(outDir, binary.Name)
			if err := os.WriteFile(outPath, []byte(binary.Name), 0o755); err != nil {
				t.Fatalf("write %s: %v", outPath, err)
			}
		}
	}

	archives, err := release.Archives(releaseconfig.Config{
		Binary:    "mwan",
		Binaries:  binaries,
		Platforms: platforms,
		DistDir:   distDir,
	})
	if err != nil {
		t.Fatalf("release.Archives() error: %v", err)
	}

	wantArchives := []string{
		filepath.Join(distDir, "mwan_linux_amd64.tar.gz"),
		filepath.Join(distDir, "mwan-wanconfig_linux_amd64.tar.gz"),
		filepath.Join(distDir, "mwan_freebsd_amd64.tar.gz"),
	}
	if !slices.Equal(archives, wantArchives) {
		t.Fatalf("archives = %#v, want %#v", archives, wantArchives)
	}
}
