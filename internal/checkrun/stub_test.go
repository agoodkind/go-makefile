package checkrun_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/checkrun"
	"goodkind.io/go-makefile/internal/report"
)

const (
	stubModuleFile = "go.mod"
	stubModuleText = "module example.com/mod\n\ngo 1.23\n"
	stubLinux      = "linux/amd64"
	stubDarwin     = "darwin/amd64"
	stubCgoSource  = "package sample\nimport \"C\"\n"
	stubPureSource = "package sample\n"
	stubAllowEnv   = "GO_MK_PLATFORM_STUB_OPTIONAL"
)

func TestRecordPlatformPresence(t *testing.T) {
	stubFixture(
		t,
		map[string]string{
			"cbm/engine_darwin.go": stubCgoSource,
			"cbm/engine_linux.go":  stubPureSource,
			"util/util.go":         stubPureSource,
		},
	)

	step, status := runStubFixture()
	if step.Status != report.StatusFailed || status != 1 {
		t.Fatalf("platform check = (%v, %d), want a failing split", step, status)
	}

	output := strings.Join(step.Findings, "\n")
	hasSplit := strings.Contains(output, "example.com/mod/cbm")
	reportsPureGo := strings.Contains(output, "example.com/mod/util")
	reportsStandard := strings.Contains(output, "runtime/cgo")

	if !hasSplit || reportsPureGo || reportsStandard {
		t.Fatalf("findings = %q, want only the cbm package split", output)
	}
}

func TestRecordPlatformPresenceSkipsAbsentPackage(t *testing.T) {
	stubFixture(
		t,
		map[string]string{
			"darwinonly/engine_darwin.go": stubCgoSource,
		},
	)

	step, status := runStubFixture()
	if step.Status != report.StatusOK || status != 0 || len(step.Findings) != 0 {
		t.Fatalf("platform check = (%v, %d), want an absent package to pass", step, status)
	}
}

func TestFlagPlatformSplitPackages(t *testing.T) {
	stubFixture(
		t,
		map[string]string{
			"cbm/engine_darwin.go":     stubCgoSource,
			"cbm/engine_linux.go":      stubPureSource,
			"allcgo/engine.go":         stubCgoSource,
			"purego/engine.go":         stubPureSource,
			"allowed/engine_darwin.go": stubCgoSource,
			"allowed/engine_linux.go":  stubPureSource,
			"zlib/engine_darwin.go":    stubCgoSource,
			"zlib/engine_linux.go":     stubPureSource,
		},
	)
	t.Setenv(stubAllowEnv, "example.com/mod/allowed")

	step, status := runStubFixture()
	if step.Status != report.StatusFailed || status != 1 {
		t.Fatalf("platform check = (%v, %d), want a failing split", step, status)
	}

	output := strings.Join(step.Findings, "\n")
	if !strings.Contains(
		output,
		"example.com/mod/cbm, example.com/mod/zlib",
	) || strings.Contains(output, "example.com/mod/allowed") {
		t.Fatalf("findings = %q, want sorted violations excluding the allowlist", output)
	}
}

func TestPlatformStubAllowlist(t *testing.T) {
	stubFixture(
		t,
		map[string]string{
			"a/engine_darwin.go": stubCgoSource,
			"a/engine_linux.go":  stubPureSource,
			"b/engine_darwin.go": stubCgoSource,
			"b/engine_linux.go":  stubPureSource,
		},
	)
	t.Setenv(stubAllowEnv, "  example.com/mod/a   example.com/mod/b ")

	step, status := runStubFixture()
	if step.Status != report.StatusOK || status != 0 || len(step.Findings) != 0 {
		t.Fatalf("platform check = (%v, %d), want both allowlisted packages to pass", step, status)
	}
}

func stubFixture(t *testing.T, files map[string]string) {
	t.Helper()

	directory := t.TempDir()
	t.Chdir(directory)
	t.Setenv(stubAllowEnv, "")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	files[stubModuleFile] = stubModuleText

	for path, contents := range files {
		fullPath := filepath.Join(directory, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(fullPath, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func runStubFixture() (report.StepResult, int) {
	return checkrun.PlatformStub(
		[]string{stubDarwin, stubLinux},
		func(environment []string, goos, goarch string) []string {
			return append(
				slices.Clone(environment),
				"GOOS="+goos,
				"GOARCH="+goarch,
				"CGO_ENABLED=1",
			)
		},
	)
}
