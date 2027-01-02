//go:build integration

package release

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

func TestDownloadedReleaseAssets(t *testing.T) {
	t.Parallel()

	files, err := distAdditionalAssets(releaseconfig.Config{})
	if err != nil {
		t.Fatal(err)
	}

	for index, path := range files {
		files[index] = filepath.Base(path)
	}

	slices.Sort(files)

	expected, ok := os.LookupEnv("EXPECTED_ASSETS")
	if !ok {
		t.Fatal("set EXPECTED_ASSETS")
	}

	if expected == "" {
		entries, readErr := os.ReadDir(os.Getenv(additionalAssetsDirEnv))
		if readErr != nil {
			t.Fatal(readErr)
		}

		if len(entries) != 0 {
			t.Fatalf("unexpected downloads: %v", entries)
		}
	}

	want := strings.Fields(expected)
	if !slices.Equal(files, want) {
		t.Fatalf("release assets = %q, want %q", files, want)
	}
}
