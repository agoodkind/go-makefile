package selfupdate_test

import (
	"strings"
	"testing"

	"goodkind.io/go-makefile/selfupdate"
)

// TestCheckDirtyBuildIsNeverUpdatable verifies that a dev or locally-built
// binary (CurrentDirty) is never reported as updatable, even when a newer
// release exists, while an otherwise identical clean build is.
func TestCheckDirtyBuildIsNeverUpdatable(t *testing.T) {
	release := newWebRelease(t, webTestRollingTag, webTestStableTag, nil)
	cleanOptions := webOptions(t, release, true)
	cleanResult, err := selfupdate.Check(t.Context(), cleanOptions)
	if err != nil {
		t.Fatalf("clean check: %v", err)
	}

	if !cleanResult.UpdateAvailable || cleanResult.DevBuild {
		t.Fatalf(
			"clean build UpdateAvailable=%v DevBuild=%v, want true/false",
			cleanResult.UpdateAvailable,
			cleanResult.DevBuild,
		)
	}

	dirtyOptions := webOptions(t, release, true)
	dirtyOptions.Config.CurrentDirty = true
	dirtyResult, err := selfupdate.Check(t.Context(), dirtyOptions)
	if err != nil {
		t.Fatalf("dirty check: %v", err)
	}

	if dirtyResult.UpdateAvailable || !dirtyResult.DevBuild {
		t.Fatalf(
			"dirty build UpdateAvailable=%v DevBuild=%v, want false/true",
			dirtyResult.UpdateAvailable,
			dirtyResult.DevBuild,
		)
	}
}

func TestApplyDirtyBuildInstallsNothing(t *testing.T) {
	release := newWebRelease(t, webTestRollingTag, webTestStableTag, nil)
	options := webOptions(t, release, true)
	options.Config.CurrentDirty = true
	result, err := selfupdate.Apply(t.Context(), options)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	if result.Applied || result.UpdateAvailable {
		t.Fatalf(
			"dirty build Applied=%v UpdateAvailable=%v, want false/false",
			result.Applied,
			result.UpdateAvailable,
		)
	}

	assertInstalledUnchanged(t, options)
	release.mutex.Lock()
	defer release.mutex.Unlock()

	for _, path := range release.paths {
		if strings.HasSuffix(path, "/"+webTestAssetName) {
			t.Fatalf("dirty build downloaded an archive at %q", path)
		}
	}
}
