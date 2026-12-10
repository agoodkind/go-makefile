package gomakecmd_test

import (
	"runtime"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

// TestPlatformMatrixParsesDeclaredTargets confirms GO_MK_PLATFORMS is split into
// goos/goarch targets and that malformed entries are dropped.
func TestPlatformMatrixParsesDeclaredTargets(t *testing.T) {
	t.Setenv("GO_MK_PLATFORMS", "linux/amd64 freebsd/amd64 badentry /amd64 linux/")
	got := gomk.TestPlatformMatrix()
	want := []gomk.TestPlatformTarget{
		gomk.PlatformTargetForTest("linux", "amd64"),
		gomk.PlatformTargetForTest("freebsd", "amd64"),
	}
	if len(got) != len(want) {
		t.Fatalf("gomk.TestPlatformMatrix() = %v, want %v", got, want)
	}

	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("gomk.TestPlatformMatrix()[%d] = %v, want %v", index, got[index], want[index])
		}
	}
}

// TestPlatformMatrixEmptyWhenUnset confirms an unset variable yields no targets,
// which keeps the host-platform behavior for consumers that do not opt in.
func TestPlatformMatrixEmptyWhenUnset(t *testing.T) {
	t.Setenv("GO_MK_PLATFORMS", "")
	if got := gomk.TestPlatformMatrix(); len(got) != 0 {
		t.Fatalf("gomk.TestPlatformMatrix() = %v, want empty", got)
	}
}

// TestRunAcrossPlatformsRunsEachTargetAndAggregates confirms the loop runs the
// function once per declared platform with the platform forced, fails the run
// when any platform fails, and clears the active platform afterward.
func TestRunAcrossPlatformsRunsEachTargetAndAggregates(t *testing.T) {
	t.Setenv("GO_MK_PLATFORMS", "linux/amd64 freebsd/amd64")
	seen := make([]gomk.TestPlatformTarget, 0, 2)
	status := gomk.TestRunAcrossPlatforms(func() int {
		seen = append(seen, gomk.ActivePlatformForTest())
		if gomk.PlatformOSForTest(gomk.ActivePlatformForTest()) == "freebsd" {
			return 2
		}

		return 0
	})
	if status != 2 {
		t.Fatalf("status = %d, want 2 (a failing platform fails the run)", status)
	}

	want := []gomk.TestPlatformTarget{
		gomk.PlatformTargetForTest("linux", "amd64"),
		gomk.PlatformTargetForTest("freebsd", "amd64"),
	}
	if len(seen) != len(want) || seen[0] != want[0] || seen[1] != want[1] {
		t.Fatalf("seen = %v, want %v", seen, want)
	}

	if gomk.ActivePlatformForTest() != (gomk.TestPlatformTarget{}) {
		t.Fatalf(
			"gomk.ActivePlatformForTest() = %v, want cleared after the run",
			gomk.ActivePlatformForTest(),
		)
	}
}

// TestRunAcrossPlatformsHostOnlyWhenUnset confirms the loop runs once on the host
// and leaves the active platform empty when no matrix is declared.
func TestRunAcrossPlatformsHostOnlyWhenUnset(t *testing.T) {
	t.Setenv("GO_MK_PLATFORMS", "")
	calls := 0
	status := gomk.TestRunAcrossPlatforms(func() int {
		calls++

		return 0
	})
	if calls != 1 || status != 0 {
		t.Fatalf("calls=%d status=%d, want 1/0", calls, status)
	}

	if gomk.ActivePlatformForTest() != (gomk.TestPlatformTarget{}) {
		t.Fatalf("gomk.ActivePlatformForTest() = %v, want empty", gomk.ActivePlatformForTest())
	}
}

// TestLintEnvForcesActivePlatform confirms gomk.TestLintEnvironment overrides GOOS/GOARCH from the
// active platform, which is what scopes a gate to the target build.
func TestLintEnvForcesActivePlatform(t *testing.T) {
	gomk.SetActivePlatformForTest(gomk.PlatformTargetForTest("freebsd", "amd64"))
	defer func() { gomk.SetActivePlatformForTest(gomk.TestPlatformTarget{}) }()
	env := gomk.TestLintEnvironment()
	if !envContains(env, "GOOS=freebsd") {
		t.Fatalf("gomk.TestLintEnvironment did not force GOOS=freebsd: %v", goEnvEntries(env))
	}

	if !envContains(env, "GOARCH=amd64") {
		t.Fatalf("gomk.TestLintEnvironment did not force GOARCH=amd64: %v", goEnvEntries(env))
	}
}

// TestLintEnvDisablesCgoForAForeignOperatingSystem confirms a cross pass does
// not inherit the host C toolchain. A cgo consumer's CI job exports CC for its
// native target, and with CC set Go would enable cgo for the foreign target and
// fail compiling runtime/cgo with the wrong compiler.
func TestLintEnvDisablesCgoForAForeignOperatingSystem(t *testing.T) {
	foreign := "freebsd"
	if runtime.GOOS == foreign {
		foreign = "linux"
	}

	t.Setenv("CC", "gcc")
	t.Setenv("CGO_ENABLED", "1")
	gomk.SetActivePlatformForTest(gomk.PlatformTargetForTest(foreign, "amd64"))
	defer func() { gomk.SetActivePlatformForTest(gomk.TestPlatformTarget{}) }()

	env := gomk.TestLintEnvironment()
	if !envContains(env, "CGO_ENABLED=0") {
		t.Fatalf(
			"gomk.TestLintEnvironment did not disable cgo for a %s pass on a %s host",
			foreign,
			runtime.GOOS,
		)
	}
}

// TestLintEnvDisablesCgoForAForeignArchitecture confirms architecture counts as
// much as operating system: an amd64 host has no arm64 C compiler either.
func TestLintEnvDisablesCgoForAForeignArchitecture(t *testing.T) {
	foreign := "arm64"
	if runtime.GOARCH == foreign {
		foreign = "amd64"
	}

	t.Setenv("CC", "gcc")
	t.Setenv("CGO_ENABLED", "1")
	gomk.SetActivePlatformForTest(gomk.PlatformTargetForTest(runtime.GOOS, foreign))
	defer func() { gomk.SetActivePlatformForTest(gomk.TestPlatformTarget{}) }()

	env := gomk.TestLintEnvironment()
	if !envContains(env, "CGO_ENABLED=0") {
		t.Fatalf(
			"gomk.TestLintEnvironment did not disable cgo for a %s pass on a %s host",
			foreign,
			runtime.GOARCH,
		)
	}
}

// TestLintEnvKeepsCgoForTheHostTarget confirms the native pass still analyzes
// the cgo build, which is where a consumer's cgo files must be checked.
func TestLintEnvKeepsCgoForTheHostTarget(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	gomk.SetActivePlatformForTest(gomk.PlatformTargetForTest(runtime.GOOS, runtime.GOARCH))
	defer func() { gomk.SetActivePlatformForTest(gomk.TestPlatformTarget{}) }()

	env := gomk.TestLintEnvironment()
	if envContains(env, "CGO_ENABLED=0") {
		t.Fatalf("gomk.TestLintEnvironment disabled cgo for the host pass: %v", goEnvEntries(env))
	}
}

// envContains reports whether env has the exact KEY=VALUE entry.
func envContains(env []string, entry string) bool {
	for _, current := range env {
		if current == entry {
			return true
		}
	}

	return false
}

// goEnvEntries returns the GOOS/GOARCH entries for a failure message.
func goEnvEntries(env []string) []string {
	out := make([]string, 0, 2)

	for _, current := range env {
		if strings.HasPrefix(current, "GOOS=") || strings.HasPrefix(current, "GOARCH=") {
			out = append(out, current)
		}
	}

	return out
}
