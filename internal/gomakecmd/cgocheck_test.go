package gomakecmd_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/checkrun"
	gomk "goodkind.io/go-makefile/internal/gomakecmd"
	"goodkind.io/go-makefile/internal/logsummary"
	"goodkind.io/go-makefile/internal/releaseconfig"
	"goodkind.io/go-makefile/internal/report"
)

func TestCgoDisabled(t *testing.T) {
	cases := []struct {
		name  string
		value string
		set   bool
		want  bool
	}{
		{name: "explicit zero disables", value: "0", set: true, want: true},
		{name: "explicit one enables", value: "1", set: true, want: false},
		{name: "unset keeps cgo default on", set: false, want: false},
		{name: "blank keeps cgo default on", value: "  ", set: true, want: false},
	}
	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				if testCase.set {
					t.Setenv("CGO_ENABLED", testCase.value)
				} else {
					t.Setenv("CGO_ENABLED", "")
				}

				if got := gomk.TestCgoDisabled(); got != testCase.want {
					t.Fatalf("cgoDisabled() = %v, want %v", got, testCase.want)
				}
			},
		)
	}
}

func TestCgoOptionalAllowlist(t *testing.T) {
	t.Setenv("GO_MK_CGO_OPTIONAL", "  example.com/a   example.com/b ")

	allow := gomk.TestCgoOptionalAllowlist()
	if !allow["example.com/a"] || !allow["example.com/b"] {
		t.Fatalf("allowlist missing declared packages: %v", allow)
	}

	if allow["example.com/c"] {
		t.Fatalf("allowlist contains undeclared package")
	}
}

func TestCgoStubTargetsPrefersCmd(t *testing.T) {
	t.Setenv("CMD", "./cmd/thing")

	if got := gomk.TestCgoStubTargets(); !reflect.DeepEqual(got, []string{"./cmd/thing"}) {
		t.Fatalf("cgoStubTargets() with CMD = %v", got)
	}

	t.Setenv("CMD", "")

	if got := gomk.TestCgoStubTargets(); !reflect.DeepEqual(got, []string{"./..."}) {
		t.Fatalf("cgoStubTargets() without CMD = %v", got)
	}
}

func TestFilterCgoRequiringPackages(t *testing.T) {
	packages := []gomk.TestCgoListPackage{
		{ImportPath: "net", Standard: true, CgoFiles: []string{"cgo_unix.go"}},
		{ImportPath: "os/user", Standard: true, CgoFiles: []string{"cgo_lookup.go"}},
		{
			ImportPath: "github.com/mattn/go-sqlite3",
			Standard:   false,
			CgoFiles:   []string{"sqlite3.go"},
		},
		{ImportPath: "example.com/optional", Standard: false, CgoFiles: []string{"x.go"}},
		{ImportPath: "example.com/purego", Standard: false, CgoFiles: nil},
	}
	allow := map[string]bool{"example.com/optional": true}
	got := gomk.TestFilterCgoRequiringPackages(packages, allow)

	want := []string{"github.com/mattn/go-sqlite3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filterCgoRequiringPackages() = %v, want %v", got, want)
	}
}

func TestDecodeGoListPackages(t *testing.T) {
	// go list -json emits concatenated top-level objects, not an array.
	stream := `{"ImportPath":"net","Standard":true,"CgoFiles":["cgo_unix.go"]}
{"ImportPath":"github.com/mattn/go-sqlite3","Standard":false,"CgoFiles":["sqlite3.go"]}
{"ImportPath":"example.com/pure","Standard":false}`

	packages, err := gomk.TestDecodeGoListPackages(strings.NewReader(stream))
	if err != nil {
		t.Fatalf("decodeGoListPackages returned error: %v", err)
	}

	if len(packages) != 3 {
		t.Fatalf("decoded %d packages, want 3 (the More loop must not stop early)", len(packages))
	}

	got := gomk.TestFilterCgoRequiringPackages(packages, nil)

	want := []string{"github.com/mattn/go-sqlite3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filter over decoded stream = %v, want %v", got, want)
	}
}

func TestDecodeGoListPackagesEmpty(t *testing.T) {
	packages, err := gomk.TestDecodeGoListPackages(strings.NewReader(""))
	if err != nil {
		t.Fatalf("decodeGoListPackages(empty) returned error: %v", err)
	}

	if len(packages) != 0 {
		t.Fatalf("decoded %d packages from empty stream, want 0", len(packages))
	}
}

func TestCgoStubCheckStepMarksOnlyRuleViolations(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stub go is a POSIX shell script")
	}

	dir := t.TempDir()
	stub := filepath.Join(dir, "go")

	script := "#!/bin/sh\n" +
		`printf '%s\n' '{"ImportPath":"github.com/mattn/go-sqlite3","Standard":false,"CgoFiles":["sqlite3.go"]}'` + "\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatalf("write stub go: %v", err)
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GO_MK_CGO_OPTIONAL", "")

	t.Setenv("CGO_ENABLED", "1")

	result, exit, hint := captureStubRuleHelp(gomk.RunCgoStubCheckStepForTest)
	if exit != 0 || result.Status != report.StatusOK || hint != "" {
		t.Fatalf("cgo enabled produced result %v, exit %d, help %q", result, exit, hint)
	}

	t.Setenv("CGO_ENABLED", "0")

	result, exit, hint = captureStubRuleHelp(gomk.RunCgoStubCheckStepForTest)
	if exit != 1 || result.Status != report.StatusFailed ||
		!strings.Contains(hint, "make help-examples") ||
		!strings.Contains(strings.Join(result.Findings, "\n"), "github.com/mattn/go-sqlite3") {
		t.Fatalf("cgo disabled produced result %v, exit %d, help %q", result, exit, hint)
	}

	t.Setenv("PATH", t.TempDir())

	result, exit, hint = captureStubRuleHelp(gomk.RunCgoStubCheckStepForTest)
	findings := strings.Join(result.Findings, "\n")
	if exit != 1 || result.Status != report.StatusFailed || hint != "" ||
		!strings.Contains(findings, "go list failed") {
		t.Fatalf("missing go produced result %v, exit %d, help %q", result, exit, hint)
	}
}

func captureStubRuleHelp(
	run func() (report.StepResult, int),
) (report.StepResult, int, string) {
	var result report.StepResult
	var hint string
	exit := checkrun.WithRuleHelp(
		func() int {
			var code int
			result, code = run()

			return code
		},
		func(text string) { hint += text },
	)

	return result, exit, hint
}

// TestCgoRequiringPackagesIgnoresStderrDownloadNoise guards the cold-cache fix:
// a stub `go` writes "go: downloading ..." progress to stderr while emitting the
// JSON package stream to stdout, mimicking a fresh release runner. Decoding must
// read stdout alone, so merging stdout and stderr back into one buffer would
// reintroduce the decode failure and fail this test.
func TestCgoRequiringPackagesIgnoresStderrDownloadNoise(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stub go is a POSIX shell script")
	}

	dir := t.TempDir()
	stub := filepath.Join(dir, "go")

	script := "#!/bin/sh\n" +
		"echo 'go: downloading github.com/mattn/go-sqlite3 v1.14.0' 1>&2\n" +
		"echo 'go: downloading example.com/pure v1.0.0' 1>&2\n" +
		`printf '%s\n' '{"ImportPath":"github.com/mattn/go-sqlite3","Standard":false,"CgoFiles":["sqlite3.go"]}'` + "\n" +
		`printf '%s\n' '{"ImportPath":"example.com/pure","Standard":false}'` + "\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatalf("write stub go: %v", err)
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	got, err := gomk.TestCgoRequiringPackages([]string{"./..."})
	if err != nil {
		t.Fatalf(
			"cgoRequiringPackages returned error (stderr noise must not corrupt the JSON decode): %v",
			err,
		)
	}

	want := []string{"github.com/mattn/go-sqlite3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cgoRequiringPackages() = %v, want %v", got, want)
	}
}

// TestReleaseCgoEnabled proves the effective per-binary cgo state a release
// pair builds with: the RELEASE_BINS cgo option always wins, and otherwise the
// pair follows the ambient CGO_ENABLED the release build environment resolves
// (cgoEnabledValue, which defaults to "0" when unset, unlike cgoDisabled).
func TestReleaseCgoEnabled(t *testing.T) {
	cases := []struct {
		name       string
		cgo        bool
		cgoEnabled string
		cgoSet     bool
		want       bool
	}{
		{
			name:       "forced binary stays enabled under ambient zero",
			cgo:        true,
			cgoEnabled: "0",
			cgoSet:     true,
			want:       true,
		},
		{
			name:   "forced binary stays enabled under unset ambient",
			cgo:    true,
			cgoSet: false,
			want:   true,
		},
		{
			name:       "unforced binary follows ambient zero",
			cgo:        false,
			cgoEnabled: "0",
			cgoSet:     true,
			want:       false,
		},
		{
			name:       "unforced binary follows ambient one",
			cgo:        false,
			cgoEnabled: "1",
			cgoSet:     true,
			want:       true,
		},
		{
			name:   "unforced binary defaults disabled when ambient unset",
			cgo:    false,
			cgoSet: false,
			want:   false,
		},
	}
	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				if testCase.cgoSet {
					t.Setenv("CGO_ENABLED", testCase.cgoEnabled)
				} else {
					t.Setenv("CGO_ENABLED", "")
				}

				binary := releaseconfig.Binary{
					Name:    "mwan",
					MainPkg: "./cmd/mwan",
					CGO:     testCase.cgo,
				}
				if got := binary.CGOEnabled(); got != testCase.want {
					t.Fatalf("CGOEnabled() = %v, want %v", got, testCase.want)
				}
			},
		)
	}
}

// writeReleaseCgoStubGo writes a stub `go` whose `list` subcommand reports
// CgoFiles for importPath only when its own GOOS environment variable equals
// cgoGoos, mimicking a package with a real `//go:build <goos> && cgo`
// implementation and a `//go:build !<goos> || !cgo` pure-Go sibling (the
// goodkind.io/mwan/internal/yangpub shape the bug report names). It returns the
// directory to prepend to PATH.
func writeReleaseCgoStubGo(t *testing.T, cgoGoos, importPath string) string {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("stub go is a POSIX shell script")
	}

	dir := t.TempDir()
	stub := filepath.Join(dir, "go")

	script := "#!/bin/sh\n" +
		"if [ \"$GOOS\" = \"" + cgoGoos + "\" ]; then\n" +
		"  printf '%s\\n' '{\"ImportPath\":\"" + importPath + "\",\"Standard\":false,\"CgoFiles\":[\"publisher_cgo.go\"]}'\n" +
		"else\n" +
		"  printf '%s\\n' '{\"ImportPath\":\"" + importPath + "\",\"Standard\":false,\"GoFiles\":[\"publisher_go.go\"]}'\n" +
		"fi\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatalf("write stub go: %v", err)
	}

	return dir
}

// TestCheckReleaseCgoStub proves the release-path check judges cgo per
// (binary, platform) pair instead of the single ambient CGO_ENABLED value the
// old checkCgoStub call read before the platform loop. The stub go reports cgo
// files for the "linux" GOOS only, so these cases reproduce the real defect:
// goodkind.io/mwan/internal/yangpub compiles cgo on linux/amd64 (a RELEASE_BINS
// cgo=1 binary) and pure Go on freebsd/amd64. The ambient GOOS is pinned to
// "linux" (the CI runner host) throughout, so a case that must pass only does
// so if releaseCgoRequiringPackages truly overrides GOOS/GOARCH per platform
// through platformListEnv rather than leaking the runner host's value.
func TestCheckReleaseCgoStub(t *testing.T) {
	const importPath = "goodkind.io/mwan/internal/yangpub"

	testCases := []struct {
		name         string
		binary       releaseconfig.Binary
		platform     string
		cgoOptional  string
		wantErr      bool
		wantContains []string
	}{
		{
			name:     "binary with cgo option is skipped even when the platform graph has cgo files",
			binary:   releaseconfig.Binary{Name: "mwan", MainPkg: "./cmd/mwan", CGO: true},
			platform: "linux/amd64",
			wantErr:  false,
		},
		{
			name:     "platform whose graph has no cgo files produces no finding",
			binary:   releaseconfig.Binary{Name: "mwan", MainPkg: "./cmd/mwan"},
			platform: "freebsd/amd64",
			wantErr:  false,
		},
		{
			name:         "platform whose graph has cgo files still flags the unforced binary",
			binary:       releaseconfig.Binary{Name: "mwan", MainPkg: "./cmd/mwan"},
			platform:     "linux/amd64",
			wantErr:      true,
			wantContains: []string{"mwan (linux/amd64)", importPath},
		},
		{
			name:        "GO_MK_CGO_OPTIONAL allowlist still suppresses the finding",
			binary:      releaseconfig.Binary{Name: "mwan", MainPkg: "./cmd/mwan"},
			platform:    "linux/amd64",
			cgoOptional: importPath,
			wantErr:     false,
		},
	}

	for _, testCase := range testCases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				t.Setenv("CGO_ENABLED", "0")
				t.Setenv("GO_MK_CGO_OPTIONAL", testCase.cgoOptional)
				t.Setenv("GOOS", "linux")
				stubDir := writeReleaseCgoStubGo(t, "linux", importPath)
				t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))

				cfg := releaseconfig.Config{
					Binaries:  []releaseconfig.Binary{testCase.binary},
					Platforms: []string{testCase.platform},
				}

				err := gomk.TestCheckReleaseCgoStub(cfg)
				if !testCase.wantErr {
					if err != nil {
						t.Fatalf("checkReleaseCgoStub() error = %v, want nil", err)
					}

					return
				}

				if err == nil {
					t.Fatal("checkReleaseCgoStub() = nil, want error")
				}

				for _, want := range testCase.wantContains {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf(
							"checkReleaseCgoStub() error = %q, want substring %q",
							err.Error(),
							want,
						)
					}
				}
			},
		)
	}
}

// TestCheckReleaseCgoStubToleratesOnlyDarwinAmd64 proves the one tolerated
// cgo-stub finding. goodkind.io does not support Intel Macs, so a darwin/amd64
// binary whose graph needs cgo is published with one warning line instead of
// failing the release, while the same graph on any other platform, darwin/arm64
// included, still fails. The stub go reports cgo files for every darwin target,
// so only the platform decides the outcome.
func TestCheckReleaseCgoStubToleratesOnlyDarwinAmd64(t *testing.T) {
	const importPath = "github.com/google/certificate-transparency-go/x509"

	testCases := []struct {
		name        string
		platform    string
		wantErr     bool
		wantWarning bool
	}{
		{
			name:        "darwin/amd64 logs one unsupported-platform line and continues",
			platform:    "darwin/amd64",
			wantErr:     false,
			wantWarning: true,
		},
		{
			name:        "darwin/arm64 with the same graph still fails",
			platform:    "darwin/arm64",
			wantErr:     true,
			wantWarning: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				t.Setenv("CGO_ENABLED", "0")
				t.Setenv("GO_MK_CGO_OPTIONAL", "")
				t.Setenv("GOOS", "linux")
				stubDir := writeReleaseCgoStubGo(t, "darwin", importPath)
				t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))

				cfg := releaseconfig.Config{
					Binaries: []releaseconfig.Binary{
						{
							Name:    "configsctl",
							MainPkg: "./cmd/configsctl",
						},
					},
					Platforms: []string{testCase.platform},
				}
				// Route slog through the same summary handler the go-mk binary installs
				// on stderr, so a record that would add a second visible line is
				// captured too.
				previousLogger := slog.Default()

				t.Cleanup(func() { slog.SetDefault(previousLogger) })

				var err error

				stderr := gomk.TestCaptureStderr(
					t,
					func() {
						slog.SetDefault(slog.New(logsummary.New(os.Stderr, logsummary.ModeSummary)))

						err = gomk.TestCheckReleaseCgoStub(cfg)
					},
				)

				visibleLines := 0
				warningLines := 0

				for _, line := range strings.Split(stderr, "\n") {
					if strings.TrimSpace(line) == "" {
						continue
					}

					visibleLines++

					if strings.Contains(line, "darwin/amd64 is unsupported") {
						warningLines++
					}
				}

				if testCase.wantWarning {
					if visibleLines != 1 || warningLines != 1 ||
						!strings.Contains(stderr, "configsctl") ||
						!strings.Contains(stderr, importPath) {
						t.Fatalf(
							"stderr = %q, want exactly one visible line, the darwin/amd64 unsupported line naming configsctl and %s",
							stderr,
							importPath,
						)
					}
				} else if warningLines != 0 {
					t.Fatalf(
						"stderr = %q, want no darwin/amd64 unsupported line for %s",
						stderr,
						testCase.platform,
					)
				}

				if testCase.wantErr {
					if err == nil ||
						!strings.Contains(err.Error(), "configsctl ("+testCase.platform+")") {
						t.Fatalf(
							"checkReleaseCgoStub() error = %v, want a finding for configsctl (%s)",
							err,
							testCase.platform,
						)
					}

					return
				}

				if err != nil {
					t.Fatalf("checkReleaseCgoStub() error = %v, want nil", err)
				}
			},
		)
	}
}
