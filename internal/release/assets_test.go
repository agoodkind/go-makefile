package release

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCollectAdditionalAssetsExactNamesAndGlobs(t *testing.T) {
	t.Parallel()

	assetsDir := t.TempDir()
	writeArtifactFile(t, assetsDir, "deb-amd64", "app_1.0_amd64.deb")
	writeArtifactFile(t, assetsDir, "deb-arm64", "app_1.0_arm64.deb")
	writeArtifactFile(t, assetsDir, "rpm-amd64", "app-1.0.x86_64.rpm")
	writeArtifactFile(t, assetsDir, "unrelated-build", "ignore.txt")

	got, err := collectAdditionalAssets(assetsDir, []string{"deb-amd64", "deb-arm64", "rpm-*"})
	if err != nil {
		t.Fatalf("collectAdditionalAssets() error = %v", err)
	}

	want := []string{
		filepath.Join(assetsDir, "deb-amd64", "app_1.0_amd64.deb"),
		filepath.Join(assetsDir, "deb-arm64", "app_1.0_arm64.deb"),
		filepath.Join(assetsDir, "rpm-amd64", "app-1.0.x86_64.rpm"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("collectAdditionalAssets() = %#v, want %#v", got, want)
	}
}

func TestCollectAdditionalAssetsFailsOnMissingArtifact(t *testing.T) {
	t.Parallel()

	assetsDir := t.TempDir()
	writeArtifactFile(t, assetsDir, "deb-amd64", "app_1.0_amd64.deb")

	_, err := collectAdditionalAssets(assetsDir, []string{"deb-amd64", "deb-arm64"})
	if !errors.Is(err, errMissingArtifact) {
		t.Fatalf("collectAdditionalAssets() error = %v, want %v", err, errMissingArtifact)
	}
}

func TestCollectAdditionalAssetsRejectsDuplicateBasenames(t *testing.T) {
	t.Parallel()

	assetsDir := t.TempDir()
	writeArtifactFile(t, assetsDir, "pkg-a", "same.deb")
	writeArtifactFile(t, assetsDir, "pkg-b", "same.deb")

	_, err := collectAdditionalAssets(assetsDir, []string{"pkg-*"})
	if !errors.Is(err, errDuplicateAssetName) {
		t.Fatalf("collectAdditionalAssets() error = %v, want %v", err, errDuplicateAssetName)
	}
}

func TestModuleSuffixNormalizesWorkingDirectory(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"":            "",
		".":           "",
		"daemon":      "-daemon",
		"sub/module":  "-sub-module",
		"../pkg_one/": "-pkg-one",
	}

	for input, want := range cases {
		if got := moduleSuffix(input); got != want {
			t.Errorf("moduleSuffix(%q) = %q, want %q", input, got, want)
		}
	}
}

func writeArtifactFile(t *testing.T, assetsDir string, artifact string, name string) {
	t.Helper()

	dir := filepath.Join(assetsDir, artifact)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}

	if err := os.WriteFile(filepath.Join(dir, name), []byte("data"), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
