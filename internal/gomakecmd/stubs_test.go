package gomakecmd_test

import (
	"os"
	"reflect"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
	"goodkind.io/go-makefile/internal/report"
)

func TestPlatformStubCheckStepMarksOnlyRuleViolations(t *testing.T) {
	const importPath = "example.com/app/store"
	stubDir := writeReleaseCgoStubGo(t, "darwin", importPath)
	t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GO_MK_PLATFORMS", "darwin/arm64 linux/amd64")
	t.Setenv("GO_MK_PLATFORM_STUB_OPTIONAL", "")

	result, exit, hint := captureStubRuleHelp(gomk.RunPlatformStubCheckStepForTest)
	if exit != 1 || result.Status != report.StatusFailed ||
		!strings.Contains(hint, "make help-examples") ||
		!strings.Contains(strings.Join(result.Findings, "\n"), importPath) {
		t.Fatalf("platform split produced result %v, exit %d, help %q", result, exit, hint)
	}

	t.Setenv("GO_MK_PLATFORM_STUB_OPTIONAL", importPath)

	result, exit, hint = captureStubRuleHelp(gomk.RunPlatformStubCheckStepForTest)
	if exit != 0 || result.Status != report.StatusOK || hint != "" {
		t.Fatalf("allowed platform split produced result %v, exit %d, help %q", result, exit, hint)
	}

	t.Setenv("GO_MK_PLATFORMS", "")
	t.Setenv("GO_MK_DEFAULT_PLATFORMS", "malformed darwin/arm64")

	result, exit, hint = captureStubRuleHelp(gomk.RunPlatformStubCheckStepForTest)
	if exit != 1 || result.Status != report.StatusFailed || hint != "" ||
		!strings.Contains(strings.Join(result.Findings, "\n"), "malformed platform") {
		t.Fatalf("invalid platform produced result %v, exit %d, help %q", result, exit, hint)
	}
}

// TestPlatformStubPlatformsHonorsDeclaredMatrix covers a consumer that ships a
// narrower set than the release default. Judging a platform it does not ship
// reports a stub no user can reach: mwan declares linux and freebsd and was
// failed for darwin, where its own comments record that sysrepo cannot exist
// because darwin has never shipped robust pthread mutexes.
func TestPlatformStubPlatformsHonorsDeclaredMatrix(t *testing.T) {
	t.Setenv("GO_MK_PLATFORMS", "linux/amd64 freebsd/amd64")

	got := gomk.TestPlatformStubPlatforms()

	want := []string{"linux/amd64", "freebsd/amd64"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gomk.TestPlatformStubPlatforms() = %v, want %v", got, want)
	}
}

// TestPlatformStubPlatformsFallsBackToReleaseMatrix keeps the behavior for a
// consumer that declares nothing, which is most of them.
func TestPlatformStubPlatformsFallsBackToReleaseMatrix(t *testing.T) {
	t.Setenv("GO_MK_PLATFORMS", "")

	got := gomk.TestPlatformStubPlatforms()

	want := strings.Fields(gomk.TestDefaultReleasePlatforms)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gomk.TestPlatformStubPlatforms() = %v, want the release matrix %v", got, want)
	}
}

func TestPlatformListEnvOverridesStalePlatform(t *testing.T) {
	// A parent environment that already pins GOOS/GOARCH/CGO_ENABLED must be
	// overridden, not duplicated, so every platform's go list resolves for its
	// own target and a real split is not hidden.
	base := []string{"PATH=/usr/bin", "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"}
	env := gomk.TestPlatformListEnv(base, "darwin", "arm64")

	want := map[string]string{"GOOS": "darwin", "GOARCH": "arm64", "CGO_ENABLED": "1"}
	for key, value := range want {
		prefix := key + "="
		count := 0
		var got string

		for _, entry := range env {
			if strings.HasPrefix(entry, prefix) {
				count++
				got = entry[len(prefix):]
			}
		}

		if count != 1 {
			t.Fatalf("%s appears %d times, want exactly 1 (no duplicates): %v", key, count, env)
		}

		if got != value {
			t.Fatalf("%s = %q, want %q", key, got, value)
		}
	}
}
