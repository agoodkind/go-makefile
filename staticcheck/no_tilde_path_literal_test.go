package staticcheck_test

import (
	"testing"

	"golang.org/x/tools/go/analysis"
	"goodkind.io/go-makefile/staticcheck"
)

func TestNoTildeDisplayReturnNotFlagged(t *testing.T) {
	t.Parallel()

	source := `package service

func Path() string {
	return "~"
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.NoTildePathLiteralAnalyzer,
		"example.com/app/internal/service",
		"service.go",
		source,
	)
	wantNoDiagnostics(t, diags)
}

func TestNoTildeDisplayReturnSlashNotFlagged(t *testing.T) {
	t.Parallel()

	source := `package service

func ConfigPath() string {
	return "~/.config/app"
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.NoTildePathLiteralAnalyzer,
		"example.com/app/internal/service",
		"service.go",
		source,
	)
	wantNoDiagnostics(t, diags)
}

func TestNoTildeFlagsDirectPathArg(t *testing.T) {
	t.Parallel()

	source := `package service

import "os"

func Load() {
	_, _ = os.Open("~/.config/app")
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.NoTildePathLiteralAnalyzer,
		"example.com/app/internal/service",
		"service.go",
		source,
	)
	wantOnce(t, diags, `hardcoded home directory "~/.config/app"`)
}

func TestNoTildeFlagsFilepathJoinArg(t *testing.T) {
	t.Parallel()

	source := `package service

import "path/filepath"

func Build() string {
	return filepath.Join("~", "config")
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.NoTildePathLiteralAnalyzer,
		"example.com/app/internal/service",
		"service.go",
		source,
	)
	wantOnce(t, diags, `hardcoded home directory "~"`)
}

func TestNoTildeFlagsLocalAssignedThenPathArg(t *testing.T) {
	t.Parallel()

	source := `package service

import "os"

func Load() {
	home := "~/.config/app"
	_, _ = os.Open(home)
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.NoTildePathLiteralAnalyzer,
		"example.com/app/internal/service",
		"service.go",
		source,
	)
	wantOnce(t, diags, `hardcoded home directory "~/.config/app"`)
}

func TestNoTildeIgnoresLocalAssignedNotUsedInPath(t *testing.T) {
	t.Parallel()

	source := `package service

func Describe() string {
	label := "~/.config/app"
	return "configured at " + label
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.NoTildePathLiteralAnalyzer,
		"example.com/app/internal/service",
		"service.go",
		source,
	)
	wantNoDiagnostics(t, diags)
}

func TestNoTildeIgnoresMiddleTilde(t *testing.T) {
	t.Parallel()

	source := `package service

import "os"

func Token() {
	_, _ = os.Open("a~b")
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.NoTildePathLiteralAnalyzer,
		"example.com/app/internal/service",
		"service.go",
		source,
	)
	wantNoDiagnostics(t, diags)
}

func TestNoTildeSkipsTestFiles(t *testing.T) {
	t.Parallel()

	source := `package service

import "os"

func Load() {
	_, _ = os.Open("~/.config/app")
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.NoTildePathLiteralAnalyzer,
		"example.com/app/internal/service",
		"service_test.go",
		source,
	)
	wantNoDiagnostics(t, diags)
}

func wantNoDiagnostics(t *testing.T, diags []analysis.Diagnostic) {
	t.Helper()
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics, got %d: %v", len(diags), diags)
	}
}
