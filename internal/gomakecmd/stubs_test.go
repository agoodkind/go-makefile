package gomakecmd_test

import (
	"reflect"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestRecordPlatformPresence(t *testing.T) {
	presence := map[string]*gomk.TestPlatformCgoPresence{}
	// darwin/arm64: the real cgo engine plus a pure-Go package.
	gomk.TestRecordPlatformPresence(
		presence,
		[]gomk.TestPlatformListPackage{
			{ImportPath: "mod/cbm", CgoFiles: []string{"engine.go"}},
			{ImportPath: "mod/util", GoFiles: []string{"util.go"}},
			{ImportPath: "runtime/cgo", Standard: true, CgoFiles: []string{"cgo.go"}},
		},
	)
	// linux/amd64: the cbm package now resolves to its pure-Go stub sibling.
	gomk.TestRecordPlatformPresence(
		presence,
		[]gomk.TestPlatformListPackage{
			{ImportPath: "mod/cbm", GoFiles: []string{"engine_stub.go"}},
			{ImportPath: "mod/util", GoFiles: []string{"util.go"}},
		},
	)
	if observed := presence["mod/cbm"]; observed == nil ||
		*observed != *gomk.PlatformCgoPresenceForTest(true, true) {
		t.Fatalf(
			"cbm should be recorded present with and without cgo, got %+v",
			presence["mod/cbm"],
		)
	}

	if gomk.PlatformHasCgoForTest(presence["mod/util"]) {
		t.Fatalf("pure-Go util must never be recorded withCgo")
	}

	if _, ok := presence["runtime/cgo"]; ok {
		t.Fatalf("standard-library packages must be skipped")
	}
}

func TestRecordPlatformPresenceSkipsAbsentPackage(t *testing.T) {
	presence := map[string]*gomk.TestPlatformCgoPresence{}
	// A package with no matched files is absent on this platform and must not
	// register as present-without-cgo (which would be a false split).
	gomk.TestRecordPlatformPresence(
		presence,
		[]gomk.TestPlatformListPackage{
			{ImportPath: "mod/darwinonly"},
		},
	)
	if _, ok := presence["mod/darwinonly"]; ok {
		t.Fatalf("a package with no files must not be recorded")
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
		t.Fatalf("platformStubPlatforms() = %v, want %v", got, want)
	}
}

// TestPlatformStubPlatformsFallsBackToReleaseMatrix keeps the behavior for a
// consumer that declares nothing, which is most of them.
func TestPlatformStubPlatformsFallsBackToReleaseMatrix(t *testing.T) {
	t.Setenv("GO_MK_PLATFORMS", "")

	got := gomk.TestPlatformStubPlatforms()

	want := strings.Fields(gomk.TestDefaultReleasePlatforms)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("platformStubPlatforms() = %v, want the release matrix %v", got, want)
	}
}

func TestFlagPlatformSplitPackages(t *testing.T) {
	presence := map[string]*gomk.TestPlatformCgoPresence{
		"mod/cbm":     gomk.PlatformCgoPresenceForTest(true, true),  // the stub pattern
		"mod/allcgo":  gomk.PlatformCgoPresenceForTest(true, false), // cgo on every platform, fine
		"mod/purego":  gomk.PlatformCgoPresenceForTest(false, true), // never cgo, fine
		"mod/deliber": gomk.PlatformCgoPresenceForTest(true, true),  // stub pattern but allowlisted
	}
	got := gomk.TestFlagPlatformSplitPackages(presence, map[string]bool{"mod/deliber": true})
	want := []string{"mod/cbm"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("flagPlatformSplitPackages() = %v, want %v", got, want)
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

func TestPlatformStubAllowlist(t *testing.T) {
	t.Setenv("GO_MK_PLATFORM_STUB_OPTIONAL", "  mod/a   mod/b ")
	allow := gomk.TestPlatformStubAllowlist()
	if !allow["mod/a"] || !allow["mod/b"] {
		t.Fatalf("allowlist missing declared packages: %v", allow)
	}

	if allow["mod/c"] {
		t.Fatalf("allowlist contains undeclared package")
	}
}
