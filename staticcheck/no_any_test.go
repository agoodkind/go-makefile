package staticcheck_test

import (
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"
	"goodkind.io/go-makefile/staticcheck"
)

// TestNoAnyExemptsExternalNamedType verifies the module-boundary carve-out: a
// named type declared in the standard library (database/sql/driver.Value, whose
// underlying is `any`) is not flagged, because the consumer only named a type
// it did not author.
func TestNoAnyExemptsExternalNamedType(t *testing.T) {
	t.Parallel()

	source := `package consumerpkg

import "database/sql/driver"

func UsesExternal(v driver.Value) {}
`
	loaded := loadFixture(
		t,
		"example.com/app/consumerpkg",
		"consumer.go",
		source,
		packages.LoadAllSyntax,
	)
	diags := analyzeLoadedFixture(
		t,
		staticcheck.NoAnyOrEmptyInterfaceAnalyzer,
		"consumer.go",
		loaded,
	)
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics for external named type, got %d: %v", len(diags), diags)
	}
}

// TestNoAnyFlagsInRepoNamedType verifies that an in-repo named type that expands
// to an empty interface is still flagged when referenced by name in a signature.
func TestNoAnyFlagsInRepoNamedType(t *testing.T) {
	t.Parallel()

	source := `package consumerpkg

type LocalAny interface{}

func UsesLocal(v LocalAny) {}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.NoAnyOrEmptyInterfaceAnalyzer,
		"example.com/app/consumerpkg",
		"consumer.go",
		source,
	)
	wantDiagnostic(t, diags, "signature uses LocalAny")
	wantDiagnostic(t, diags, "type LocalAny expands to any")
}

// TestNoAnyFlagsLiteralAny verifies the literal-scan path is unaffected by the
// carve-out: a bare `any` parameter is still flagged.
func TestNoAnyFlagsLiteralAny(t *testing.T) {
	t.Parallel()

	source := `package consumerpkg

func UsesAny(v any) {}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.NoAnyOrEmptyInterfaceAnalyzer,
		"example.com/app/consumerpkg",
		"consumer.go",
		source,
	)
	wantDiagnostic(t, diags, "do not use any")
}

func wantDiagnostic(t *testing.T, diags []analysis.Diagnostic, substr string) {
	t.Helper()

	for _, d := range diags {
		if strings.Contains(d.Message, substr) {
			return
		}
	}

	t.Fatalf("expected a diagnostic containing %q, got %d: %v", substr, len(diags), diags)
}
