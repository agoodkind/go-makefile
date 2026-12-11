package staticcheck_test

import (
	"go/ast"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"
)

const sampleModule = "example.com/sample"

type analyzerFlag struct {
	name  string
	value string
}

var analyzerFlags sync.Mutex

func runAnalyzerOnSource(
	t *testing.T,
	analyzer *analysis.Analyzer,
	filename string,
	source string,
	flags ...analyzerFlag,
) []analysis.Diagnostic {
	t.Helper()

	return runAnalyzerOnFixture(t, analyzer, sampleModule, filename, source, flags...)
}

func runAnalyzerOnFixture(
	t *testing.T,
	analyzer *analysis.Analyzer,
	modulePath string,
	filename string,
	source string,
	flags ...analyzerFlag,
) []analysis.Diagnostic {
	t.Helper()

	loaded := loadFixture(t, modulePath, filename, source, packages.LoadSyntax)

	return analyzeLoadedFixture(t, analyzer, filename, loaded, flags...)
}

func analyzeLoadedFixture(
	t *testing.T,
	analyzer *analysis.Analyzer,
	filename string,
	loaded []*packages.Package,
	flags ...analyzerFlag,
) []analysis.Diagnostic {
	t.Helper()

	for _, pkg := range loaded {
		for _, syntax := range pkg.Syntax {
			path := pkg.Fset.PositionFor(syntax.Pos(), false).Filename
			if filepath.Base(path) == filename {
				return analyzeFixture(t, analyzer, pkg, syntax, flags...)
			}
		}
	}

	t.Fatalf("Go did not load fixture %q", filename)

	return nil
}

func loadFixture(
	t *testing.T,
	modulePath string,
	filename string,
	source string,
	mode packages.LoadMode,
) []*packages.Package {
	t.Helper()
	directory := t.TempDir()
	writeFixtureFile(t, filepath.Join(directory, "go.mod"), "module "+modulePath+"\n\ngo 1.27.3\n")
	writeFixtureFile(t, filepath.Join(directory, filename), source)

	config := &packages.Config{
		Mode:  mode,
		Dir:   directory,
		Env:   append(os.Environ(), "GOWORK=off", "GOPROXY=off"),
		Tests: strings.HasSuffix(filename, "_test.go"),
	}
	loaded, err := packages.Load(config, ".")
	if err != nil {
		t.Fatalf("load Go fixture: %v", err)
	}

	for _, pkg := range loaded {
		if len(pkg.Errors) != 0 {
			t.Fatalf("load Go package %s: %v", pkg.ID, pkg.Errors)
		}
	}

	return loaded
}

func writeFixtureFile(t *testing.T, path string, source string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatalf("write Go fixture %s: %v", path, err)
	}
}

func analyzeFixture(
	t *testing.T,
	analyzer *analysis.Analyzer,
	pkg *packages.Package,
	syntax *ast.File,
	flags ...analyzerFlag,
) []analysis.Diagnostic {
	t.Helper()
	analyzerFlags.Lock()
	defer analyzerFlags.Unlock()

	for _, option := range flags {
		existing := analyzer.Flags.Lookup(option.name)
		if existing == nil {
			t.Fatalf("analyzer %s does not define flag %s", analyzer.Name, option.name)
		}

		before := analyzerFlag{option.name, existing.Value.String()}
		defer setAnalyzerFlag(t, analyzer, before)
		setAnalyzerFlag(t, analyzer, option)
	}

	var diagnostics []analysis.Diagnostic
	pass := &analysis.Pass{
		Analyzer:   analyzer,
		Fset:       pkg.Fset,
		Files:      []*ast.File{syntax},
		Pkg:        pkg.Types,
		TypesInfo:  pkg.TypesInfo,
		TypesSizes: pkg.TypesSizes,
		Report: func(diagnostic analysis.Diagnostic) {
			diagnostics = append(diagnostics, diagnostic)
		},
	}
	if _, err := analyzer.Run(pass); err != nil {
		t.Fatalf("run %s analyzer: %v", analyzer.Name, err)
	}

	return diagnostics
}

func setAnalyzerFlag(t *testing.T, analyzer *analysis.Analyzer, flag analyzerFlag) {
	t.Helper()
	if err := analyzer.Flags.Set(flag.name, flag.value); err != nil {
		t.Fatalf("set %s.%s to %q: %v", analyzer.Name, flag.name, flag.value, err)
	}
}
