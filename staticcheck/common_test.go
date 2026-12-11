package staticcheck_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
	"goodkind.io/go-makefile/staticcheck"
)

func TestMissingBoundaryLogReportsRealSourcePathForGoBuildDescriptorPosition(t *testing.T) {
	t.Parallel()

	userCacheDir, err := os.UserCacheDir()
	if err != nil {
		t.Fatalf("locate Go build cache: %v", err)
	}

	descriptorPath := filepath.ToSlash(filepath.Join(userCacheDir, "go-build", "ab", "abcdef-d"))
	source := "package sample\n\n//" + "line " + descriptorPath + ":42\nfunc main() {}\n"
	loaded := loadFixture(t, sampleModule, "sample.go", source, packages.LoadSyntax)
	pkg := loaded[0]
	file := pkg.Syntax[0]

	functionPosition := pkg.Fset.Position(file.Decls[0].Pos())
	if functionPosition.Filename != descriptorPath {
		t.Fatalf(
			"function path = %q, want cache descriptor %q",
			functionPosition.Filename,
			descriptorPath,
		)
	}

	diagnostics := analyzeFixture(t, staticcheck.MissingBoundaryLogAnalyzer, pkg, file)
	if len(diagnostics) != 1 {
		t.Fatalf("diagnostic count = %d, want 1", len(diagnostics))
	}

	reportedPath := pkg.Fset.Position(diagnostics[0].Pos).Filename
	wantPath := pkg.Fset.PositionFor(file.Package, false).Filename
	if reportedPath != wantPath {
		t.Fatalf("diagnostic path = %q, want %q", reportedPath, wantPath)
	}
}

func TestMissingBoundaryLogSkipsGeneratedGoTestMain(t *testing.T) {
	t.Parallel()

	const source = `package sample

import "testing"

func TestExample(t *testing.T) {
	t.Helper()
}
`

	loaded := loadFixture(t, sampleModule, "sample_test.go", source, packages.LoadSyntax)
	for _, pkg := range loaded {
		if !strings.HasSuffix(pkg.ID, ".test") {
			continue
		}

		for _, syntax := range pkg.Syntax {
			// Report diagnostics against an ordinary path so only the test
			// main signature exempts this file from boundary logging.
			file := pkg.Fset.File(syntax.Package)
			path := filepath.Join(t.TempDir(), "_testmain.go")
			file.AddLineInfo(0, path, 1)
			if actual := pkg.Fset.Position(syntax.Package).Filename; actual != path {
				t.Fatalf("generated test main path = %q, want %q", actual, path)
			}

			diagnostics := analyzeFixture(t, staticcheck.MissingBoundaryLogAnalyzer, pkg, syntax)
			if len(diagnostics) != 0 {
				t.Fatalf(
					"generated test main diagnostic count = %d, want 0: %v",
					len(diagnostics),
					diagnostics,
				)
			}

			return
		}
	}

	t.Fatal("Go did not generate a test main for the fixture")
}
