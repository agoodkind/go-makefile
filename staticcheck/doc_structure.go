package staticcheck

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"

	"goodkind.io/go-makefile/staticcheck/internal/docstructure"
)

// DocStructureAnalyzer checks the layout of exported function and
// method comments.
//
// The analyzer requires a summary paragraph, a separate explanation, and an
// illustrative example. Prefer a concrete prose scenario, a bulleted scenario
// list, a data or output layout, or a CLI command over a Go code block. A
// compact single-statement Go expression with concrete values and an observable
// outcome also qualifies.
//
// Run this check by itself with:
//
//	staticcheck-extra -doc_structure ./...
var DocStructureAnalyzer = &analysis.Analyzer{
	Name: "doc_structure",
	Doc:  "require an introduction, explanation, and an illustrative prose, list, layout, or single-expression example",
	Run:  runDocStructure,
}

func runDocStructure(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		path := fileName(pass, file.Pos())
		if isTestFile(path) || isGeneratedFile(file, path) {
			continue
		}

		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || !function.Name.IsExported() || function.Doc == nil {
				continue
			}

			if diagnostic := docstructure.Diagnostic(function); diagnostic != "" {
				pass.Reportf(function.Doc.Pos(), "doc_structure: %s", diagnostic)
			}
		}
	}

	return nil, nil
}
