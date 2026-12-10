package gomakecmd_test

import (
	"debug/buildinfo"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/checkrun"
	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

// reuseHarness is a throwaway Go module driven through the real build entry
// point, so every assertion below is about what a consumer would observe from
// `make build`: whether the gate ran and whether a binary appeared.
type reuseHarness struct {
	t        *testing.T
	dir      string
	gateRuns int
	engine   string
	env      map[string]string
}

// newReuseHarness writes a one-package module, points the environment at it the
// way go-build.mk would. The real vet check and version report run without
// external lint tool installs or Go version lookups.
func newReuseHarness(t *testing.T, reuseFlag string) *reuseHarness {
	t.Helper()
	dir := t.TempDir()
	harness := &reuseHarness{
		t:      t,
		dir:    dir,
		engine: gomk.BuiltTestEngine(t),
		env:    make(map[string]string),
	}

	gomk.WriteFixtureFile(t, filepath.Join(dir, "go.mod"), "module example.com/tool\n\ngo 1.24\n")
	gomk.WriteFixtureFile(
		t,
		filepath.Join(dir, "main.go"),
		"package main\n\nfunc main() { println(greeting) }\n",
	)
	gomk.WriteFixtureFile(
		t,
		filepath.Join(dir, "greeting.go"),
		"package main\n\nconst greeting = \"one\"\n",
	)

	gomk.WriteFixtureFile(t, harness.path(".make/go-latest-version"), "1.26.4\n")
	harness.env["GO_MK_LOG"] = "debug"
	harness.env["LINT_GATES"] = " "
	harness.env["GITHUB_ACTIONS"] = ""
	harness.env["_GO_MK_NOTICES_FILE"] = ""
	harness.env["GO_MK_REUSE_OUTPUTS"] = reuseFlag
	harness.env["BINARY"] = "tool"
	harness.env["CMD"] = "."
	harness.env["DIST_DIR"] = "dist"
	harness.env["INSTALL_DIR"] = filepath.Join(dir, "bin")
	harness.env["INSTALL_BINS"] = ""
	harness.env["GO_BUILD_TAGS"] = ""
	harness.env["GO_BUILD_LDFLAGS"] = ""
	harness.env["GO_BUILD_EXTRA_FLAGS"] = ""
	harness.env["GOWORK"] = "off"
	harness.env["GOFLAGS"] = ""
	harness.env["GO_MK_PLATFORMS"] = ""
	if runtime.GOOS == "darwin" {
		// Ad-hoc signing needs no certificate, so the signing path still runs.
		harness.env["CODESIGN_IDENTITY"] = "-"
	}

	return harness
}

// build runs the actual build command and requires a successful exit.
func (harness *reuseHarness) build() {
	harness.t.Helper()
	harness.run("build", 0)
}

func (harness *reuseHarness) run(commandName string, wantStatus int) string {
	harness.t.Helper()
	command := exec.Command(harness.engine, commandName)
	command.Dir = harness.dir
	command.Env = gomk.TestTestProcessEnvironment(harness.env)
	output, err := command.CombinedOutput()
	status := 0
	if err != nil {
		var exitError *exec.ExitError
		if !errors.As(err, &exitError) {
			harness.t.Fatalf("start %s: %v", commandName, err)
		}

		status = exitError.ExitCode()
	}

	if status != wantStatus {
		harness.t.Fatalf("%s exited with %d, want %d:\n%s", commandName, status, wantStatus, output)
	}

	text := string(output)
	if strings.Contains(text, checkrun.GoVersionTitle) {
		harness.gateRuns++
	}

	return text
}

// expectGateRuns asserts how many times the expensive path has run so far,
// which is the observable difference between a reused build and a real one.
func (harness *reuseHarness) expectGateRuns(want int, context string) {
	harness.t.Helper()
	if harness.gateRuns != want {
		harness.t.Fatalf("%s: gate ran %d times, want %d", context, harness.gateRuns, want)
	}
}

func (harness *reuseHarness) path(name string) string {
	return filepath.Join(harness.dir, name)
}

func TestBuildReusesWhenNothingChanged(t *testing.T) {
	harness := newReuseHarness(t, "1")

	harness.build()
	harness.expectGateRuns(1, "first build")
	if _, err := os.Stat(harness.path("dist/tool")); err != nil {
		t.Fatalf("first build produced no binary: %v", err)
	}

	harness.build()
	harness.expectGateRuns(1, "second build with an unchanged tree")
}

func TestBuildRebuildsWhenASourceChanges(t *testing.T) {
	harness := newReuseHarness(t, "1")
	harness.build()
	harness.build()
	harness.expectGateRuns(1, "unchanged tree")

	gomk.WriteFixtureFile(
		t,
		harness.path("greeting.go"),
		"package main\n\nconst greeting = \"two\"\n",
	)

	harness.build()
	harness.expectGateRuns(2, "after editing a source file")
}

func TestBuildRebuildsWhenASourceIsDeleted(t *testing.T) {
	harness := newReuseHarness(t, "1")
	gomk.WriteFixtureFile(
		t,
		harness.path("extra.go"),
		"package main\n\nconst extra = 1\n\nvar _ = extra\n",
	)
	harness.build()
	harness.build()
	harness.expectGateRuns(1, "unchanged tree")

	// A deleted file leaves every surviving file untouched, so a modification
	// time cannot see this. The file set is part of the fingerprint, so it can.
	if err := os.Remove(harness.path("extra.go")); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	harness.build()
	harness.expectGateRuns(2, "after deleting a source file")
}

func TestBuildRebuildsWhenASourceIsAdded(t *testing.T) {
	harness := newReuseHarness(t, "1")
	harness.build()
	harness.build()
	harness.expectGateRuns(1, "unchanged tree")

	gomk.WriteFixtureFile(
		t,
		harness.path("added.go"),
		"package main\n\nconst added = 1\n\nvar _ = added\n",
	)

	harness.build()
	harness.expectGateRuns(2, "after adding a source file")
}

func TestBuildRebuildsWhenTheBinaryIsGone(t *testing.T) {
	harness := newReuseHarness(t, "1")
	harness.build()
	harness.build()
	harness.expectGateRuns(1, "unchanged tree")

	if err := os.Remove(harness.path("dist/tool")); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	harness.build()
	harness.expectGateRuns(2, "after deleting the built binary")
}

func TestBuildRebuildsWhenTheBinaryWasReplaced(t *testing.T) {
	harness := newReuseHarness(t, "1")
	harness.build()
	harness.build()
	harness.expectGateRuns(1, "unchanged tree")

	// Another real binary, so the Go toolchain still agrees to overwrite the
	// output. What changed is that this is not the file the recorded run left.
	replaceWithOtherBinary(t, harness.path("dist/tool"))

	harness.build()
	harness.expectGateRuns(2, "after replacing the built binary")
}

// replaceWithOtherBinary overwrites path with the running test binary, which is
// a genuine executable the Go toolchain will overwrite on the next build.
func replaceWithOtherBinary(t *testing.T, path string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("Executable: %v", err)
	}

	body, readErr := os.ReadFile(self)
	if readErr != nil {
		t.Fatalf("ReadFile %s: %v", self, readErr)
	}

	if writeErr := os.WriteFile(path, body, 0o755); writeErr != nil {
		t.Fatalf("WriteFile %s: %v", path, writeErr)
	}
}

func TestBuildRebuildsWhenABuildSettingChanges(t *testing.T) {
	harness := newReuseHarness(t, "1")
	harness.build()
	harness.build()
	harness.expectGateRuns(1, "unchanged tree")

	harness.env["GO_BUILD_TAGS"] = "extra"

	harness.build()
	harness.expectGateRuns(2, "after changing the build tags")
}

// TestSourceListRefusesAPackageThatDidNotLoad covers the case a whole-tree test
// cannot reach: go list -e reports a package it could not load rather than
// failing, and that package's file list is incomplete. Fingerprinting an
// incomplete list would let a later change to a missing file go unseen, so the
// decoder refuses the whole list instead.
func TestSourceListRefusesAPackageThatDidNotLoad(t *testing.T) {
	stream := `{"Dir":"/repo/a","GoFiles":["a.go"]}
{"Dir":"/repo/b","Error":{"Err":"no required module provides package example.com/missing"}}`

	if _, err := gomk.TestDecodeReuseSourceFiles([]byte(stream)); err == nil {
		t.Fatal("gomk.TestDecodeReuseSourceFiles accepted a package that did not load")
	}

	healthy := `{"Dir":"/repo/a","GoFiles":["a.go"]}`
	files, err := gomk.TestDecodeReuseSourceFiles([]byte(healthy))
	if err != nil {
		t.Fatalf("gomk.TestDecodeReuseSourceFiles on a clean list: %v", err)
	}

	if len(files) != 1 || files[0] != "/repo/a/a.go" {
		t.Fatalf("gomk.TestDecodeReuseSourceFiles = %v, want [/repo/a/a.go]", files)
	}
}

// TestLibraryGateReusesItsVerdict covers the library-mode path, where there is
// no artifact and the only thing worth reusing is the gate's verdict on a tree
// that has not changed.
func TestLibraryGateReusesItsVerdict(t *testing.T) {
	harness := newReuseHarness(t, "1")

	harness.run("build-gate", 0)

	harness.expectGateRuns(1, "first gate")

	harness.run("build-gate", 0)

	harness.expectGateRuns(1, "second gate on an unchanged tree")

	gomk.WriteFixtureFile(
		t,
		harness.path("greeting.go"),
		"package main\n\nconst greeting = \"two\"\n",
	)

	harness.run("build-gate", 0)

	harness.expectGateRuns(2, "after editing a source file")
}

// TestFailedGateIsNeverReused proves a failing run leaves no stamp, so the next
// run cannot inherit a verdict the gate never gave.
func TestFailedGateIsNeverReused(t *testing.T) {
	harness := newReuseHarness(t, "1")
	gomk.WriteFixtureFile(
		t,
		harness.path("invalid_format.go"),
		"package main\nimport \"fmt\"\nfunc invalidFormat() { fmt.Printf(\"%s\", 42) }\n",
	)

	for range 2 {
		output := harness.run("build-gate", 1)
		if !strings.Contains(output, "format %s has arg 42 of wrong type int") {
			t.Fatalf("build-gate did not report the vet finding:\n%s", output)
		}
	}

	harness.expectGateRuns(2, "two runs of a failing gate")
}

func TestBuildAlwaysRunsWhenReuseIsOff(t *testing.T) {
	harness := newReuseHarness(t, "")

	harness.build()
	harness.build()
	harness.build()
	harness.expectGateRuns(3, "three builds with reuse off")

	if _, err := os.Stat(harness.path(gomk.TestReuseStampFile)); err == nil {
		t.Fatal("reuse is off but the engine wrote a stamp")
	}
}

func TestBuildTimeStampDoesNotDefeatReuse(t *testing.T) {
	harness := newReuseHarness(t, "1")
	harness.env["VPKG"] = "example.com/tool"
	harness.env["GO_BUILD_LDFLAGS"] = "-X example.com/tool.BuildTime=2026-08-14T00:00:00Z"
	harness.build()
	harness.expectGateRuns(1, "first build")

	// The moment of the build is an output of the run, not an input to it, so a
	// later run whose only difference is that value must still reuse.
	harness.env["GO_BUILD_LDFLAGS"] = "-X example.com/tool.BuildTime=2026-08-14T09:30:00Z"

	harness.build()
	harness.expectGateRuns(1, "after only the build timestamp changed")
}

func TestNormalizeLdflagsKeepsEveryOtherStamp(t *testing.T) {
	got := gomk.TestNormalizeLdflags(
		"-X pkg.Commit=abc -X pkg.BuildTime=2026-08-14T00:00:00Z -X pkg.Version=v1",
	)
	want := "-X pkg.Commit=abc -X pkg.Version=v1"
	if got != want {
		t.Fatalf("gomk.TestNormalizeLdflags = %q, want %q", got, want)
	}

	if strings.Contains(got, "BuildTime") {
		t.Fatalf("gomk.TestNormalizeLdflags left the build timestamp in %q", got)
	}
}

func TestBuildHonorsGO_MK_PLATFORMSLinuxArm64(t *testing.T) {
	harness := newReuseHarness(t, "0")
	harness.env["GO_MK_PLATFORMS"] = "linux/arm64"

	harness.build()

	info, err := buildinfo.ReadFile(harness.path("dist/tool"))
	if err != nil {
		t.Fatalf("buildinfo.ReadFile: %v", err)
	}

	if goos, goarch := buildSetting(info, "GOOS"), buildSetting(info, "GOARCH"); goos != "linux" ||
		goarch != "arm64" {
		t.Fatalf("built %s/%s, want linux/arm64", goos, goarch)
	}
}

func TestBuildSignsHostBinaryWhenMatrixEmpty(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("codesign verify is Darwin-only")
	}

	harness := newReuseHarness(t, "0")

	harness.build()

	info, err := buildinfo.ReadFile(harness.path("dist/tool"))
	if err != nil {
		t.Fatalf("buildinfo.ReadFile: %v", err)
	}

	if goos := buildSetting(info, "GOOS"); goos != "darwin" {
		t.Fatalf("built GOOS %s, want darwin", goos)
	}

	verify := exec.Command("codesign", "--verify", harness.path("dist/tool"))
	if output, verifyErr := verify.CombinedOutput(); verifyErr != nil {
		t.Fatalf("codesign --verify: %v\n%s", verifyErr, output)
	}
}

func buildSetting(info *buildinfo.BuildInfo, key string) string {
	for _, setting := range info.Settings {
		if setting.Key == key {
			return setting.Value
		}
	}

	return ""
}
