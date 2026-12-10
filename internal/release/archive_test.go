package release_test

import (
	"archive/zip"
	"io"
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

func TestArchivesZipWithVersionedNames(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	distDir := "dist"
	binDir := filepath.Join(distDir, "widget_linux_amd64")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", binDir, err)
	}

	if err := os.WriteFile(
		filepath.Join(binDir, "widget"),
		[]byte("binary-data"),
		0o755,
	); err != nil {
		t.Fatalf("write binary: %v", err)
	}

	if err := os.WriteFile("README.md", []byte("readme"), 0o644); err != nil {
		t.Fatalf("write README.md: %v", err)
	}

	cfg := releaseconfig.Config{
		Binary:                "widget",
		Binaries:              []releaseconfig.Binary{{Name: "widget", MainPkg: "."}},
		Platforms:             []string{"linux/amd64"},
		DistDir:               distDir,
		Tag:                   "v0.1.11",
		ArchiveFormat:         releaseconfig.ArchiveFormatZip,
		ArchiveIncludeVersion: true,
		BinaryIncludeVersion:  true,
	}

	archives, err := release.Archives(cfg)
	if err != nil {
		t.Fatalf("release.Archives() error = %v", err)
	}

	wantArchive := filepath.Join(distDir, "widget_0.1.11_linux_amd64.zip")
	if !slices.Equal(archives, []string{wantArchive}) {
		t.Fatalf("archives = %#v, want [%q]", archives, wantArchive)
	}

	reader, err := zip.OpenReader(wantArchive)
	if err != nil {
		t.Fatalf("zip.OpenReader() error = %v", err)
	}

	defer func() { _ = reader.Close() }()

	if len(reader.File) != 2 {
		t.Fatalf("zip file count = %d, want 2", len(reader.File))
	}

	binFile := reader.File[0]
	if binFile.Name != "widget_v0.1.11" {
		t.Fatalf("zip member[0] = %q, want widget_v0.1.11", binFile.Name)
	}

	if binFile.Mode().Perm()&0o111 == 0 {
		t.Fatalf("zip member[0] mode = %o, want executable bits set", binFile.Mode().Perm())
	}

	opened, err := binFile.Open()
	if err != nil {
		t.Fatalf("open zip member: %v", err)
	}

	defer func() { _ = opened.Close() }()

	content, err := io.ReadAll(opened)
	if err != nil {
		t.Fatalf("read zip member: %v", err)
	}

	if string(content) != "binary-data" {
		t.Fatalf("zip member content = %q, want binary-data", string(content))
	}

	if reader.File[1].Name != "README.md" {
		t.Fatalf("zip member[1] = %q, want README.md", reader.File[1].Name)
	}
}
