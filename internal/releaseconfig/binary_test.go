package releaseconfig_test

import (
	"slices"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

func TestLoadReleaseConfigParsesPerBinaryOptions(t *testing.T) {
	t.Setenv("BINARY", "mwan")
	t.Setenv("CMD", "./cmd/mwan")
	t.Setenv(
		"RELEASE_BINS",
		"mwan:./cmd/mwan mwan-wanconfig:./cmd/mwan:cgo=1,platforms=linux/amd64",
	)
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64 freebsd/amd64")

	cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err != nil {
		t.Fatalf("releaseconfig.Load(gitRevision, defaultPlatforms) error: %v", err)
	}

	wantBinaries := []releaseconfig.Binary{
		{Name: "mwan", MainPkg: "./cmd/mwan"},
		{Name: "mwan-wanconfig", MainPkg: "./cmd/mwan", CGO: true, Platforms: "linux/amd64"},
	}
	if !slices.Equal(cfg.Binaries, wantBinaries) {
		t.Fatalf("binaries = %#v, want %#v", cfg.Binaries, wantBinaries)
	}
}

func TestLoadReleaseConfigParsesRepeatedPlatformsOption(t *testing.T) {
	t.Setenv("BINARY", "tool")
	t.Setenv("CMD", "./cmd/tool")
	t.Setenv("RELEASE_BINS", "tool:./cmd/tool:platforms=linux/amd64,platforms=linux/arm64")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64 linux/arm64 darwin/arm64")

	cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err != nil {
		t.Fatalf("releaseconfig.Load(gitRevision, defaultPlatforms) error: %v", err)
	}

	if cfg.Binaries[0].Platforms != "linux/amd64 linux/arm64" {
		t.Fatalf("platforms = %q, want %q", cfg.Binaries[0].Platforms, "linux/amd64 linux/arm64")
	}
}

func TestLoadReleaseConfigRejectsUnknownBinaryOption(t *testing.T) {
	t.Setenv("BINARY", "tool")
	t.Setenv("CMD", "./cmd/tool")
	t.Setenv("RELEASE_BINS", "tool:./cmd/tool:static=1")

	_, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err == nil {
		t.Fatal(
			"releaseconfig.Load(gitRevision, defaultPlatforms) error = nil, want unknown option error",
		)
	}

	if !strings.Contains(err.Error(), `unknown RELEASE_BINS option "static"`) {
		t.Fatalf("releaseconfig.Load(gitRevision, defaultPlatforms) error = %v", err)
	}
}

func TestReleaseBinaryBuildsForHonorsPlatformFilter(t *testing.T) {
	filtered := releaseconfig.Binary{Name: "mwan-wanconfig", Platforms: "linux/amd64"}
	if !filtered.BuildsFor("linux/amd64") {
		t.Fatal("buildsFor(linux/amd64) = false, want true for a listed target")
	}

	if filtered.BuildsFor("freebsd/amd64") {
		t.Fatal("buildsFor(freebsd/amd64) = true, want false for an unlisted target")
	}

	unfiltered := releaseconfig.Binary{Name: "mwan"}
	if !unfiltered.BuildsFor("freebsd/amd64") {
		t.Fatal("buildsFor(freebsd/amd64) = false, want true when no filter is set")
	}
}

func TestReleaseBinaryBuildEnvForcesCgoWithoutDuplicateKey(t *testing.T) {
	platformEnv := []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64"}

	plain := releaseconfig.Binary{Name: "mwan"}.BuildEnv(platformEnv)
	if !slices.Equal(plain, platformEnv) {
		t.Fatalf("buildEnv without cgo = %#v, want the platform environment unchanged", plain)
	}

	forced := releaseconfig.Binary{Name: "mwan-wanconfig", CGO: true}.BuildEnv(platformEnv)

	wantForced := []string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=1"}
	if !slices.Equal(forced, wantForced) {
		t.Fatalf("buildEnv with cgo = %#v, want %#v", forced, wantForced)
	}
}

func TestLoadReleaseConfigParsesMakeBuilder(t *testing.T) {
	t.Setenv("BINARY", "tool")
	t.Setenv("CMD", "./cmd/tool")
	t.Setenv("RELEASE_BINS", "tool:./cmd/tool:builder=go helper:build-helper:builder=make")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")

	cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err != nil {
		t.Fatal(err)
	}

	want := []releaseconfig.Binary{
		{Name: "tool", MainPkg: "./cmd/tool"},
		{Name: "helper", MakeTarget: "build-helper"},
	}
	if !slices.Equal(cfg.Binaries, want) {
		t.Errorf("binaries = %#v, want %#v", cfg.Binaries, want)
	}

	t.Setenv("RELEASE_BINS", "tool:./cmd/tool:builder=cargo")

	_, err = releaseconfig.Load(gitRevision, defaultPlatforms)
	if err == nil || !strings.Contains(err.Error(), `unknown RELEASE_BINS builder "cargo"`) {
		t.Errorf("error = %v, want an unknown builder", err)
	}
}
